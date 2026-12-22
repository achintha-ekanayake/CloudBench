// Command scaleout-recorder measures how long a service's new pods take to
// become usable capacity (SPEC-autoscaler-readiness CAP-3).
//
// It records, per pod, when it was created, scheduled, had its containers
// started, became Ready and became warmed, writing one JSONL row per pod
// per event plus a raw per-pod sample series. "Warmed" is decided by
// internal/warmjudge -- the one implementation AD-24 requires, shared with
// the episode reset -- from the pod's own p95 latency and
// served-rate-per-CPU against the median warm pod, falling back to the
// threshold artifact's supplied baseline whenever fewer than two pods are
// warm.
//
// Like cmd/profile-runner this is an operator CLI, not part of the
// control-plane: it runs outside the cluster on the operator's kubeconfig
// and adds no HTTP endpoint (AD-1). It reads only -- no metric name, label
// or unit changes (AD-4, AD-15), and it derives no health classification
// from a stage (AD-16).
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"cloudbench/internal/metricsmw"
	"cloudbench/internal/scaleout"
	"cloudbench/internal/warmjudge"
)

// defaultInterval is the sampling cadence when --interval is not given:
// CAP-3's per-second rows, which are reachable because each pod is scraped
// directly rather than read from Prometheus.
const defaultInterval = "1s"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "scaleout-recorder: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	// flag.ContinueOnError with string flags only, the convention every
	// cmd in this module follows -- no flag.Bool/Duration/Float64 exists
	// anywhere in it, so --interval and --duration are parsed by hand
	// below rather than by the flag package.
	fs := flag.NewFlagSet("scaleout-recorder", flag.ContinueOnError)
	thresholdsPath := fs.String("thresholds", "", "path to the YAML threshold artifact (required; {window, warmSustainedFor, latencyEpsilon, ratePerCPUEpsilon, warmBaseline{p95LatencyMs, p95LatencyMsValid, servedRatePerCPU, recordedFrom, recordedAtPerPodRate}} -- there are no defaults, and no preset ships with this tool)")
	service := fs.String("service", "", "the service whose pods to record, matched on the app.kubernetes.io/name label (required)")
	duration := fs.String("duration", "", "how long to record, as a Go duration (required; e.g. 5m)")
	interval := fs.String("interval", defaultInterval, "sampling cadence as a Go duration")
	conditions := fs.String("conditions", "", "comma-separated condition names recorded verbatim into every row (e.g. image-cached,node-idle,one-pod-at-once) -- declared by the operator, since node load and image-cache state have no honest reading from inside this tool")
	outputDir := fs.String("output-dir", ".", "directory to write the two JSONL files into")
	scaleTo := fs.String("scale-to", "", "optionally scale --service to this replica count once the pre-scale baseline is recorded. For calibration runs only: the autoscaler-owned flag (`control-plane lifecycle autoscaler-owned`) refuses a scale with 409 autoscaler_owned during a real autoscaler run, which is expected")
	// A string rather than a flag.Bool, to keep this file's stated
	// convention that no flag.Bool exists anywhere in the module. Parsed
	// by hand below, like --interval and --duration.
	seedPreWindowWarm := fs.String("seed-prewindow-warm", "false", "true treats pods already Ready before the run starts as warm from the first tick, so they are the reference a scale-out verdict is judged against instead of the supplied single-pod baseline. Only sound when the caller warmed those pods itself (a warm-up ladder and a settle period); a bootstrap run must leave it false")
	kubeconfig := fs.String("kubeconfig", "", "path to the kubeconfig; defaults to the usual discovery (KUBECONFIG, then ~/.kube/config)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument(s) %q", fs.Args())
	}

	// Everything is validated client-side before a single cluster call,
	// the ordering cmd/profile-runner and k8sclient.ScaleWith both follow:
	// a malformed artifact or an unparseable duration must never reach the
	// apiserver, and must certainly never scale anything.
	if *thresholdsPath == "" {
		return errors.New("--thresholds is required")
	}
	if *service == "" {
		return errors.New("--service is required")
	}
	runFor, err := parsePositiveDuration("--duration", *duration)
	if err != nil {
		return err
	}
	tick, err := parsePositiveDuration("--interval", *interval)
	if err != nil {
		return err
	}

	thresholds, err := warmjudge.Load(*thresholdsPath)
	if err != nil {
		return err
	}
	if err := thresholds.Validate(); err != nil {
		return fmt.Errorf("thresholds %q: %w", *thresholdsPath, err)
	}
	window, err := thresholds.WindowDuration()
	if err != nil {
		return err
	}
	if tick > window {
		return fmt.Errorf("--interval %s is longer than the thresholds' window %s: no verdict would ever read a full window", tick, window)
	}

	var replicas int64
	if *scaleTo != "" {
		replicas, err = strconv.ParseInt(*scaleTo, 10, 32)
		if err != nil {
			return fmt.Errorf("--scale-to %q is not an integer: %w", *scaleTo, err)
		}
		if replicas < 0 {
			return fmt.Errorf("--scale-to %d must be >= 0", replicas)
		}
	}

	// A baseline that CLAIMS to be a measurement is verified against the
	// calibration records it names, here, where those records live. Validate
	// checks the block's shape and nothing more: a complete-looking block
	// proves nothing, and this is the check that resolves the run ids and
	// recomputes the sample count rather than trusting them.
	//
	// Placed after the flag validation above and before any cluster call,
	// deliberately. A records file that cannot be found IS a real refusal,
	// but it must not mask a typo in --interval or --scale-to, which the
	// caller can fix without ever reaching the calibration records -- the
	// same reason validateValidity runs last inside Thresholds.Validate.
	//
	// A baseline declaring itself invalid is not verified, because it makes
	// no claim -- so this is inert for every threshold file shipped today and
	// becomes load-bearing the moment Story 10.4 stamps one valid.
	if err := verifyBaselineEvidence(thresholds, *thresholdsPath); err != nil {
		return fmt.Errorf("thresholds %q: %w", *thresholdsPath, err)
	}

	// Installed before any slow work, so an interrupt is observable from
	// the first cluster call onward (the ordering profile-runner adopted
	// after its own Story 3 review).
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cluster, err := scaleout.NewCluster(*kubeconfig)
	if err != nil {
		return err
	}

	stamp := time.Now().UTC().Format("20060102T150405Z")
	eventsFile, err := createOutput(*outputDir, fmt.Sprintf("scaleout-events-%s-%s.jsonl", *service, stamp))
	if err != nil {
		return err
	}
	defer eventsFile.Close()
	samplesFile, err := createOutput(*outputDir, fmt.Sprintf("scaleout-samples-%s-%s.jsonl", *service, stamp))
	if err != nil {
		return err
	}
	defer samplesFile.Close()

	seedWarm, err := strconv.ParseBool(*seedPreWindowWarm)
	if err != nil {
		return fmt.Errorf("--seed-prewindow-warm %q: must be true or false", *seedPreWindowWarm)
	}

	opts := scaleout.Options{
		Service:           *service,
		Conditions:        splitConditions(*conditions),
		Interval:          tick,
		Window:            window,
		SeedPreWindowWarm: seedWarm,
	}
	if *scaleTo != "" {
		// Through the Cluster, so the kubeconfig is loaded once for the
		// whole run and the hook is the same code a test exercises.
		opts.AfterFirstTick = scaleout.ScaleHook(cluster, *service, int32(replicas))
		// Held until the pods already present have a full window behind
		// them, so the reference the newcomer is judged against is as
		// smooth as the artifact's own window figure assumes. See
		// Options.ScaleAfter.
		opts.ScaleAfter = window
		if runFor <= window {
			return fmt.Errorf("--duration %s must exceed the thresholds' window %s: the scale is held until the reference pods have a full window of history, so a shorter run would never scale at all", runFor, window)
		}
	}

	// Converted here rather than inside the Judge: the artifact states a
	// duration, because that is what an author reasons about, and only this
	// layer knows the sampling interval it has to be expressed in.
	sustainedRounds, err := thresholds.SustainedRounds(tick)
	if err != nil {
		return err
	}

	recorder := scaleout.New(cluster, warmjudge.New(thresholds, sustainedRounds), scaleout.NewWriter(eventsFile, samplesFile), opts)
	if err := recorder.Run(ctx, runFor); err != nil {
		return err
	}

	fmt.Printf("events:  %s\nsamples: %s\n", eventsFile.Name(), samplesFile.Name())
	return nil
}

// parsePositiveDuration mirrors cmd/profile-runner's helper of the same
// name, naming the flag being checked so one helper serves every duration
// flag here.
func parsePositiveDuration(field, value string) (time.Duration, error) {
	if value == "" {
		return 0, fmt.Errorf("%s is required", field)
	}
	dur, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("%s %q is not a valid duration: %w", field, value, err)
	}
	if dur <= 0 {
		return 0, fmt.Errorf("%s %q must be > 0", field, value)
	}
	return dur, nil
}

// splitConditions turns the comma-separated flag into the slice every row
// carries, dropping empty entries so a trailing comma is not recorded as a
// nameless condition.
func splitConditions(raw string) []string {
	var out []string
	for _, c := range strings.Split(raw, ",") {
		if trimmed := strings.TrimSpace(c); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// createOutput opens one JSONL file, failing rather than truncating an
// existing one: a run's measurements are not reproducible, so overwriting
// a previous run's file silently would destroy data that cannot be
// recovered.
func createOutput(dir, name string) (*os.File, error) {
	path := filepath.Join(dir, name)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return nil, fmt.Errorf("create %q: %w", path, err)
	}
	return f, nil
}

// verifyBaselineEvidence checks a valid baseline against the registered
// calibration record and the runs it names. The record is found beside the
// threshold file -- both live under calibration/ -- so a file moved away from
// its records is refused rather than silently unverified.
func verifyBaselineEvidence(th warmjudge.Thresholds, thresholdsPath string) error {
	b := th.WarmBaseline
	if b == nil || b.P95LatencyMsValid == nil || !*b.P95LatencyMsValid {
		return nil
	}
	calDir := filepath.Dir(filepath.Dir(thresholdsPath))
	recordPath := filepath.Join(calDir, "records.json")
	raw, err := os.ReadFile(recordPath)
	if err != nil {
		return fmt.Errorf("this baseline claims to be a measurement, and the registered calibration record it must be verified against could not be read at %s: %w. A claim nothing was compared to is refused rather than accepted", recordPath, err)
	}
	var rec struct {
		Registration struct {
			ContentSHA256 string `json:"content_sha256"`
		} `json:"registration"`
		ReferenceLoad struct {
			PerPodRate   float64 `json:"value_per_pod_requests_per_second"`
			ConditionSet struct {
				CPULimit    string `json:"cpu_limit"`
				MemoryLimit string `json:"memory_limit"`
			} `json:"condition_set"`
		} `json:"reference_load"`
		Selection struct {
			Rule struct {
				Fraction float64 `json:"fraction"`
			} `json:"rule"`
			Gate struct {
				Band struct {
					Resolved bool               `json:"resolved"`
					PerRun   map[string]float64 `json:"fitted_values_per_runtime"`
					PerRange map[string]float64 `json:"fitted_range_bounds_per_runtime"`
				} `json:"band"`
			} `json:"gate"`
			TuningRunBar struct {
				Barred []string `json:"barred_run_ids"`
			} `json:"tuning_run_bar"`
		} `json:"steady_state_selection"`
	}
	if err := json.Unmarshal(raw, &rec); err != nil {
		return fmt.Errorf("the registered calibration record at %s is unreadable: %w", recordPath, err)
	}
	// Every field the verifier needs comes from the record, and a shape
	// change that silently decoded to a zero value would turn into a
	// misleading blanket refusal naming the wrong cause. So the three that
	// cannot legitimately be zero are checked here, where the path is named.
	if rec.Registration.ContentSHA256 == "" || rec.ReferenceLoad.PerPodRate <= 0 ||
		rec.Selection.Rule.Fraction <= 0 || rec.ReferenceLoad.ConditionSet.CPULimit == "" {
		return fmt.Errorf("the registered calibration record at %s did not yield the fields a baseline is verified against (content hash, reference load, selection fraction, condition set). Its shape has changed: regenerate it with calibration/records.py and re-check this reader", recordPath)
	}
	return th.VerifyEvidence(warmjudge.EvidenceContext{
		RegisteredRecordSHA256: rec.Registration.ContentSHA256,
		HistogramBucketsSHA256: metricsmw.BucketBoundariesSHA256(),
		RatifiedPerPodRate:     rec.ReferenceLoad.PerPodRate,
		BarredTuningRuns:       rec.Selection.TuningRunBar.Barred,
		SelectionFraction:      rec.Selection.Rule.Fraction,
		SteadinessBandResolved: rec.Selection.Gate.Band.Resolved,
		BandsPerRuntime:        rec.Selection.Gate.Band.PerRun,
		RangeBoundsPerRuntime:  rec.Selection.Gate.Band.PerRange,
		RatifiedCPULimit:       rec.ReferenceLoad.ConditionSet.CPULimit,
		RatifiedMemoryLimit:    rec.ReferenceLoad.ConditionSet.MemoryLimit,
	}, warmjudge.DirRunResolver{Root: filepath.Join(calDir, "runs")})
}
