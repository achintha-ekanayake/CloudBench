// Command profile-runner is a standalone CLI that drives a declared
// multi-stage load profile (a sequence of {rate, duration} stages), read
// from one or more YAML files chained in the given order (repeat --profile
// for more than one, Story 3/CAP-6), against an already-deployed
// benchmark's control-plane, purely through the existing Workload HTTP
// API: one POST /api/workload/start, then one POST /api/workload/rate per
// stage across every file in order (sleeping for that stage's duration in
// between, then sampling GET /api/workload/status for that stage's
// achieved rate, Story 5/CAP-5), then one POST /api/workload/stop -- so
// chaining several files is seamless, with no restart in between. Once
// the run ends, it writes a JSON results-dump artifact naming the profile
// file(s) and, per stage actually executed, its start/end time and
// configured-vs-achieved rate, for correlating against Metrics afterward
// (Story 5/CAP-5; deliberately excludes latency/error-rate/throughput --
// that stays Metrics' job). A profile's stages may also be written as
// named ramp/hold/spike primitives (Story 6/CAP-4), expanded client-side
// into the same raw {rate, duration} stage sequence -- pure syntax sugar,
// never a new call shape. It is a pure HTTP client of the control-plane
// -- it never imports workloadgen, k8sclient, or any other
// control-plane-internal package (spec-load-profile-driver Story 2's
// Constraints) -- so it declares its own minimal copies of the wire
// shapes it needs (setRateRequest, errorEnvelope) below rather than
// importing internal/controlplane/api's.
//
// It is never deployed into the cluster (no Helm chart entry, no
// Dockerfile, no Makefile image-build entry): it is an external tool an
// operator runs against an already-reachable control-plane URL. Per the
// spec's Design Notes, it is "a minimal, reusable prototype of the future
// Evaluator's load-ramp driver" (docs/02-evaluator.md) -- a separate
// concern from control-plane's own lifecycle CLI, which manages the
// benchmark's own install/deploy/teardown/scale, not load driven against
// an already-running one.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"sigs.k8s.io/yaml"
)

// httpClientTimeout bounds each individual start/set_rate/stop HTTP call.
// All three are single, quick request/response round trips against an
// already-reachable control-plane (no long-poll, no streaming), so a
// generous fixed timeout is enough to catch a genuinely unresponsive
// control-plane without needing to be tuned per call.
const httpClientTimeout = 30 * time.Second

// stopCallTimeout bounds the final stop() call specifically. It is issued
// against a fresh context.Background(), never the run's own (possibly
// already-canceled-by-SIGINT/SIGTERM) context -- otherwise an interrupted
// run's own stop attempt would fail immediately against an already-done
// context, defeating the "stop is always attempted" guarantee.
const stopCallTimeout = 10 * time.Second

// statusSampleTimeout bounds each per-stage GET /api/workload/status call
// (Story 5/CAP-5) on top of whatever runProfile's own ctx already allows.
// The sample is derived from ctx itself (not context.Background(), unlike
// stopCtx/stopCallTimeout below) and is only ever attempted once a stage's
// wait completes without being interrupted -- see the "Skipped entirely on
// interrupt" comment in runProfile. Deriving from ctx means a
// SIGINT/SIGTERM arriving while a sample is already in flight cancels it
// immediately, rather than leaving runProfile unable to reach the tail's
// stop() call for up to this duration (review finding, PR #2).
const statusSampleTimeout = 10 * time.Second

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "profile-runner:", err)
		os.Exit(1)
	}
}

// run mirrors every other cmd/*/main.go's own func run(args []string) error
// split from main, so the CLI's argument handling is testable without
// exercising os.Exit.
func run(args []string) error {
	fs := flag.NewFlagSet("profile-runner", flag.ContinueOnError)
	controlPlaneAddr := fs.String("control-plane-addr", "http://localhost:8080", "base URL of the control-plane's HTTP API (the Workload interface's start/set_rate/stop/status endpoints)")
	var profilePaths profileFlagValue
	fs.Var(&profilePaths, "profile", "path to a YAML load-profile file; repeat --profile for multiple files, chained in the given order with no restart in between (required at least once; {stages: [...]}, each entry exactly one of: {rate: <number>, duration: <duration string>} | {ramp: {from, to, duration, steps?}} | {hold: {rate, duration}} | {spike: {rate, duration}})")
	outputPath := fs.String("output", "", "path to write the run's JSON results-dump artifact (Story 5/CAP-5); defaults to profile-result-<UTC timestamp>.json in the current directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument(s) %q", fs.Args())
	}
	if len(profilePaths) == 0 {
		return errors.New("--profile is required (may be repeated for multiple files)")
	}

	// Mirrors workloadgen.New's own URL validation (internal/controlplane/
	// workloadgen/workloadgen.go): trim a trailing slash (TrimRight, not
	// TrimSuffix -- a slash-only or multi-slash-terminated address must not
	// leave a stray "/" that would double up in every constructed endpoint
	// URL below), then require an absolute URL (non-empty scheme and host).
	// This catches both an empty --control-plane-addr and a malformed one
	// before any HTTP call is made.
	baseURL := strings.TrimRight(*controlPlaneAddr, "/")
	parsedAddr, err := url.Parse(baseURL)
	if err != nil {
		return fmt.Errorf("--control-plane-addr %q: %w", *controlPlaneAddr, err)
	}
	if parsedAddr.Scheme == "" || parsedAddr.Host == "" {
		return fmt.Errorf("--control-plane-addr %q: must be an absolute URL with scheme and host", *controlPlaneAddr)
	}

	// Installed before the load/validate loop below (review finding,
	// Story 3): loading/parsing each chained file is local, fast work, but
	// there is no reason to leave even that brief window unable to observe
	// an interrupt, and installing it here costs nothing.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Every file's stages are loaded and validated entirely client-side,
	// before any HTTP call is made (mirrors k8sclient.ScaleWith's own
	// validate-before-any-cluster-call ordering) -- a malformed profile
	// file, wherever it sits in the chain, must never reach even the
	// start() call. Concatenating each file's own validated stage sequence
	// in command-line order, then handing the combined sequence to
	// runProfile unmodified, is what makes chaining seamless: runProfile
	// itself has no notion of "files" at all, only one ordered stage list
	// (Story 3/CAP-6's own Design Notes).
	var stages []parsedStage
	entriesBefore := 0
	for _, path := range profilePaths {
		profile, err := loadProfile(path)
		if err != nil {
			return err
		}
		fileStages, err := validateProfile(profile)
		if err != nil {
			// Names both the offending file (validateProfile's own "stage
			// N" is only relative to that one file) and this file's
			// starting position in the overall chained sequence, so a
			// failure in, say, the third file doesn't require the operator
			// to manually add up every earlier file's stage count to find
			// it in the full run (review finding, Story 3). Counted in
			// profile *entries*, not expanded stages: validateProfile's own
			// "stage N" numbers entries too, and a ramp entry expands to
			// many stages that appear nowhere in any file (review finding,
			// Story 6).
			return fmt.Errorf("profile %q (starts at overall stage %d): %w", path, entriesBefore+1, err)
		}
		entriesBefore += len(profile.Stages)
		stages = append(stages, fileStages...)
	}

	client := &http.Client{Timeout: httpClientTimeout}

	resultsPath := *outputPath
	if resultsPath == "" {
		resultsPath = defaultResultsPath(time.Now())
	}

	results, runErr := runProfile(ctx, client, baseURL, stages)

	// Attempted regardless of runErr -- and regardless of whether the run
	// was interrupted -- so a failed or interrupted run still leaves a
	// results dump for whatever stages did complete (CAP-5's own success
	// criterion: "matching the stages actually executed", not "a full
	// run"). writeResultsArtifact itself is a no-op when results is empty
	// (e.g. start() never succeeded), so no empty/misleading file is
	// written in that case.
	if writeErr := writeResultsArtifact(resultsPath, profilePaths, results); writeErr != nil {
		fmt.Fprintf(os.Stderr, "profile-runner: failed to write results artifact: %v\n", writeErr)
		if runErr == nil {
			runErr = writeErr
		}
	} else if len(results) > 0 {
		fmt.Printf("profile-runner: wrote results for %d stage(s) to %s\n", len(results), resultsPath)
	}

	if runErr != nil {
		return runErr
	}

	// len(results), not len(stages): on a clean interrupt runErr is nil but
	// fewer stages may have actually run than were configured (review
	// finding, Story 5) -- reporting the configured count here would
	// contradict the "wrote results for N stage(s)" line printed just
	// above it for the same run.
	fmt.Printf("profile-runner: ran %d of %d configured stage(s) across %d profile file(s) against %s\n", len(results), len(stages), len(profilePaths), baseURL)
	return nil
}

// defaultResultsPath names the results-dump artifact when --output is not
// given: a UTC timestamp (colon-free, so the name is filesystem-safe
// everywhere) in the current directory.
func defaultResultsPath(now time.Time) string {
	return fmt.Sprintf("profile-result-%s.json", now.UTC().Format("20060102T150405Z"))
}

// profileFlagValue collects one or more --profile occurrences, in the
// order given on the command line -- flag.Value's Set is called once per
// occurrence, the standard library's own documented pattern for a
// repeatable flag (Story 3/CAP-6).
type profileFlagValue []string

func (p *profileFlagValue) String() string {
	return strings.Join(*p, ",")
}

func (p *profileFlagValue) Set(value string) error {
	*p = append(*p, value)
	return nil
}

// Stage is one entry in a Profile's flat stages array -- either a raw
// {rate, duration} step (Rate/Duration set directly, Ramp/Hold/Spike all
// nil), or exactly one named primitive (CAP-4, Story 6): Ramp, Hold, or
// Spike. validateProfile below enforces "exactly one shape populated" and
// expands whichever shape is present into the flat parsedStage sequence
// runProfile actually executes -- named primitives are pure syntax sugar
// over the same raw stage list a hand-written profile would produce
// (spec's own CAP-4 framing), never a new execution concept. (Multi-file
// chaining, CAP-6, is unaffected -- see profileFlagValue and run's own
// loop over profilePaths below -- achieved by concatenating each file's
// own expanded stage list, not by changing this type.) Every Duration
// field across Stage/NamedStage/RampStage is the raw
// time.ParseDuration-compatible string as authored in the file (e.g.
// "30s", "2m"); validateProfile is what turns it into a real
// time.Duration.
type Stage struct {
	Rate     float64     `json:"rate,omitempty"`
	Duration string      `json:"duration,omitempty"`
	Ramp     *RampStage  `json:"ramp,omitempty"`
	Hold     *NamedStage `json:"hold,omitempty"`
	Spike    *NamedStage `json:"spike,omitempty"`
}

// NamedStage is hold's and spike's shared shape: structurally identical to
// a raw {rate, duration} stage -- both expand to exactly one parsedStage.
// The two names exist purely for a profile author's own readability
// (signaling "this is a steady hold" vs. "this is a deliberate brief
// burst"); nothing in runProfile or the Workload HTTP API distinguishes
// them at all.
type NamedStage struct {
	Rate     float64 `json:"rate"`
	Duration string  `json:"duration"`
}

// RampStage describes a linear rate change from From to To over Duration,
// expanded into Steps evenly-spaced raw sub-stages (rampDefaultSteps when
// Steps is omitted/zero) -- the one primitive that expands to more than a
// single parsedStage, since the underlying Workload API only supports
// discrete set_rate calls, never a continuous rate function.
type RampStage struct {
	From     float64 `json:"from"`
	To       float64 `json:"to"`
	Duration string  `json:"duration"`
	Steps    int     `json:"steps,omitempty"`
}

// Profile is the profile file's root shape, decoded via sigs.k8s.io/yaml --
// mirroring internal/controlplane/k8sclient/metadata.go's own convention
// for a human-authored declarative config file (same library, same
// json-tag-on-struct pattern, per the spec's Always section).
type Profile struct {
	Stages []Stage `json:"stages"`
}

// rampDefaultSteps is how many evenly-spaced raw sub-stages a ramp
// primitive expands into when its own "steps" field is omitted (or 0).
// 10 is a readable, moderate default: fine-grained enough to look like a
// genuine ramp in Metrics rather than a couple of coarse jumps, without
// generating an unbounded number of set_rate calls for a long-duration
// ramp the way a fixed step *duration* (e.g. "one stage per second")
// would (SPEC.md leaves the exact primitive syntax/defaults as an
// implementation decision for this story, not a spec-kernel commitment).
const rampDefaultSteps = 10

// maxRampSteps caps a ramp's explicit "steps" so a typo'd step count
// (e.g. an extra zero or three) can't silently expand into a huge stage
// list and a matching flood of set_rate calls (review finding, Story 6).
// Generous enough for a fine-grained ramp over hours (one step per second
// for 2h+); it bounds the number of stages, never the rate any stage may
// request (AD-23's no-upper-bound-on-rate rule is unaffected).
const maxRampSteps = 10000

// parsedStage is a Stage after validateProfile has checked and parsed it:
// Duration is a real time.Duration, ready for runProfile to sleep on
// directly.
type parsedStage struct {
	Rate     float64
	Duration time.Duration
}

// loadProfile reads and unmarshals the profile file at path. A missing
// file or malformed YAML is reported as-is here; field-level validation
// (non-empty stage list, rate > 0, a parseable positive duration) is
// validateProfile's separate job below -- mirrors k8sclient.LoadMetadata
// leaving its own Validate() as a distinct, later step.
func loadProfile(path string) (Profile, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Profile{}, fmt.Errorf("read profile %q: %w", path, err)
	}

	// Strict, so a misspelled key (e.g. "step" for a ramp's optional
	// "steps") is rejected rather than silently ignored and quietly
	// running a different schedule than the author wrote (review finding,
	// Story 6).
	var profile Profile
	if err := yaml.UnmarshalStrict(raw, &profile); err != nil {
		return Profile{}, fmt.Errorf("parse profile %q: %w", path, err)
	}
	return profile, nil
}

// validateProfile checks every client-side validation rule the spec's I/O
// Matrix requires -- a non-empty stage list, every rate > 0, and every
// duration parsing via time.ParseDuration to a value > 0 -- before any HTTP
// call is ever made, naming the first offending stage/field on failure. It
// returns the parsed, ready-to-run stage sequence in file order, expanding
// any ramp/hold/spike primitive (CAP-4) into its own underlying raw
// stage(s) along the way.
func validateProfile(p Profile) ([]parsedStage, error) {
	if len(p.Stages) == 0 {
		return nil, errors.New("profile has no stages (stages must be a non-empty list)")
	}

	var stages []parsedStage
	for i, s := range p.Stages {
		// Exactly one shape per entry -- a raw {rate, duration}, or
		// exactly one of ramp/hold/spike -- never zero (an empty entry)
		// and never more than one (an author-side copy/paste mistake
		// mixing e.g. a raw "rate" alongside a "ramp" block).
		rawSet := s.Duration != "" || s.Rate != 0
		shapes := 0
		if rawSet {
			shapes++
		}
		if s.Ramp != nil {
			shapes++
		}
		if s.Hold != nil {
			shapes++
		}
		if s.Spike != nil {
			shapes++
		}
		switch {
		case shapes == 0:
			return nil, fmt.Errorf("stage %d: specify a raw {rate > 0, duration}, or exactly one of ramp/hold/spike", i+1)
		case shapes > 1:
			return nil, fmt.Errorf("stage %d: specify only one of a raw {rate, duration}, ramp, hold, or spike -- not more than one", i+1)
		}

		switch {
		case s.Ramp != nil:
			expanded, err := expandRamp(s.Ramp)
			if err != nil {
				return nil, fmt.Errorf("stage %d: %w", i+1, err)
			}
			stages = append(stages, expanded...)
		case s.Hold != nil || s.Spike != nil:
			// hold and spike are identical in shape and behavior; at most
			// one is set here (the shapes check above rejects both).
			name, named := "hold", s.Hold
			if named == nil {
				name, named = "spike", s.Spike
			}
			parsed, err := parseRateDuration(named.Rate, named.Duration)
			if err != nil {
				return nil, fmt.Errorf("stage %d: %s: %w", i+1, name, err)
			}
			stages = append(stages, parsed)
		default:
			parsed, err := parseRateDuration(s.Rate, s.Duration)
			if err != nil {
				return nil, fmt.Errorf("stage %d: %w", i+1, err)
			}
			stages = append(stages, parsed)
		}
	}
	return stages, nil
}

// parseRateDuration validates and parses one {rate, duration} pair -- the
// rule shared by a raw stage, hold, and spike: rate > 0 and duration
// parsing via time.ParseDuration to a value > 0. Callers prefix the
// returned error with the stage/primitive it belongs to.
func parseRateDuration(rate float64, duration string) (parsedStage, error) {
	if rate <= 0 {
		return parsedStage{}, fmt.Errorf("rate %v must be > 0", rate)
	}
	dur, err := time.ParseDuration(duration)
	if err != nil {
		return parsedStage{}, fmt.Errorf("duration %q is not a valid duration: %w", duration, err)
	}
	if dur <= 0 {
		return parsedStage{}, fmt.Errorf("duration %q must be > 0", duration)
	}
	return parsedStage{Rate: rate, Duration: dur}, nil
}

// expandRamp validates a ramp primitive and expands it into Steps (or
// rampDefaultSteps, when Steps is 0) evenly-spaced raw sub-stages, each
// stepDur = Duration/Steps long (the last sub-stage absorbs whatever
// integer-division remainder is left, so the sub-stages' durations always
// sum to exactly Duration) and linearly interpolating rate from From
// (step 0, exactly) to To (the last step, exactly): rate_i = From +
// (To-From)*i/(Steps-1). Steps must be >= 2 -- a 1-step "ramp" cannot
// represent a change from From to To at all and is really just a hold, so
// it is rejected rather than silently accepted as a degenerate case.
func expandRamp(r *RampStage) ([]parsedStage, error) {
	if r.From <= 0 {
		return nil, fmt.Errorf("ramp: from %v must be > 0", r.From)
	}
	if r.To <= 0 {
		return nil, fmt.Errorf("ramp: to %v must be > 0", r.To)
	}
	dur, err := time.ParseDuration(r.Duration)
	if err != nil {
		return nil, fmt.Errorf("ramp: duration %q is not a valid duration: %w", r.Duration, err)
	}
	if dur <= 0 {
		return nil, fmt.Errorf("ramp: duration %q must be > 0", r.Duration)
	}

	steps := r.Steps
	if steps == 0 {
		steps = rampDefaultSteps
	}
	if steps < 2 {
		return nil, fmt.Errorf("ramp: steps %d must be >= 2 (a ramp needs at least 2 steps to represent a change from \"from\" to \"to\")", steps)
	}

	if steps > maxRampSteps {
		return nil, fmt.Errorf("ramp: steps %d must be <= %d", steps, maxRampSteps)
	}

	stepDur := dur / time.Duration(steps)
	if stepDur <= 0 {
		return nil, fmt.Errorf("ramp: duration %q is too short to divide into %d steps", r.Duration, steps)
	}

	sub := make([]parsedStage, steps)
	var allocated time.Duration
	for i := 0; i < steps; i++ {
		d := stepDur
		if i == steps-1 {
			// Absorbs the integer-division remainder, so the sub-stages'
			// durations always sum to exactly dur rather than drifting
			// short by up to steps-1 nanoseconds.
			d = dur - allocated
		}
		allocated += d
		rate := r.From + (r.To-r.From)*float64(i)/float64(steps-1)
		if i == steps-1 {
			// Floating-point interpolation can land one ulp off To; the
			// last sub-stage is documented as exactly To, so pin it (review
			// finding, Story 6).
			rate = r.To
		}
		sub[i] = parsedStage{Rate: rate, Duration: d}
	}
	return sub, nil
}

// setRateRequest produces the same JSON wire shape
// ({"rate":<number>}) internal/controlplane/api/workload.go's own
// setRateRequest decodes, for every value this runner ever sends -- always
// a concrete, already-validated rate > 0, never an absent field (that
// type's Rate is a *float64 specifically to distinguish a missing field
// from an explicit 0 on the server's decode side, a distinction this
// runner's own client-side validation makes moot: it never sends a request
// without a rate at all). This package declares its own copy rather than
// importing that package -- it is a pure HTTP client of the documented
// endpoints only, per the spec's Constraints.
type setRateRequest struct {
	Rate float64 `json:"rate"`
}

// errorEnvelope mirrors AD-13's error envelope shape
// ({"error":{"code":...,"message":...}}) that k8sclient.LifecycleError's
// MarshalJSON renders on every Workload endpoint failure. Declared locally
// for the same reason as setRateRequest above: this package never imports
// k8sclient.
type errorEnvelope struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// apiError reports a Workload endpoint call that returned a non-2xx
// status, carrying the parsed AD-13 error.code/error.message (or, if the
// body doesn't parse as that envelope, its raw text) alongside the HTTP
// status itself.
type apiError struct {
	StatusCode int
	Code       string
	Message    string
}

func (e *apiError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("control-plane returned %d %s: %s", e.StatusCode, e.Code, e.Message)
	}
	return fmt.Sprintf("control-plane returned %d: %s", e.StatusCode, e.Message)
}

// stageResult is one CAP-5 results-dump entry: what actually ran for one
// stage, correlating its configured rate against workloadgen's own
// self-reported achieved rate for that stage's window (CAP-3, Story 4).
type stageResult struct {
	ConfiguredRate float64   `json:"configured_rate"`
	AchievedRate   float64   `json:"achieved_rate"`
	StartTime      time.Time `json:"start_time"`
	EndTime        time.Time `json:"end_time"`
}

// runResult is CAP-5's whole results-dump artifact: every profile file
// that contributed to the run, in file order (CAP-6), and every stage
// actually executed, in execution order.
type runResult struct {
	ProfileFiles []string      `json:"profile_files"`
	Stages       []stageResult `json:"stages"`
}

// writeResultsArtifact encodes result as CAP-5's JSON results-dump
// artifact and writes it to path. A no-op when result has no stages (the
// run never got past start(), so there is nothing to correlate) --
// avoids writing an empty, misleading artifact for a run that never
// really started.
func writeResultsArtifact(path string, profileFiles []string, results []stageResult) error {
	if len(results) == 0 {
		return nil
	}

	data, err := json.MarshalIndent(runResult{ProfileFiles: profileFiles, Stages: results}, "", "  ")
	if err != nil {
		return fmt.Errorf("encode results artifact: %w", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write results artifact %q: %w", path, err)
	}
	return nil
}

// runProfile is the testable seam issuing start()/set_rate()-per-stage/
// stop() against baseURL's documented Workload endpoints, matching
// internal/controlplane/api/workload.go's exact request/response shapes.
// It also samples GET /api/workload/status once per stage (Story 5/CAP-5)
// and returns the resulting per-stage results -- every stage actually
// executed, whether or not the run as a whole succeeded.
//
// Exactly one start() call precedes the first stage, and one stop() call
// is always attempted at the end -- including when a stage's set_rate()
// call fails, or ctx is canceled (SIGINT/SIGTERM) at any point in the run
// (racing start() itself, a stage's set_rate() call, or a stage's wait) --
// so a failed or interrupted run never leaves the generator running. A
// ctx-cancellation-caused failure at any of those three points is treated
// as a clean interrupt: the run stops immediately, still calls stop(), and
// returns nil (a zero-exit-code shutdown) rather than reporting it as a
// failure. A genuine set_rate() failure (one callWorkload's own returned
// error doesn't attribute to ctx cancellation via errors.Is) is reported
// after stop() is attempted regardless of stop()'s own outcome.
func runProfile(ctx context.Context, client *http.Client, baseURL string, stages []parsedStage) ([]stageResult, error) {
	var stageErr error
	results := make([]stageResult, 0, len(stages))

	_, startErr := callWorkload(ctx, client, http.MethodPost, baseURL+"/api/workload/start", nil)
	switch {
	case startErr != nil && errors.Is(startErr, context.Canceled):
		// ctx was canceled (a signal arrived) racing the start() call
		// itself, not a rejection by the control-plane -- treated the same
		// as every other cancellation point below: skip straight to the
		// stop() attempt in the tail below (harmless regardless of whether
		// start() actually reached the control-plane before ctx gave out)
		// rather than reporting a failure.
	case startErr != nil:
		return results, fmt.Errorf("start: %w", startErr)
	default:
	stageLoop:
		for i, stage := range stages {
			body, err := json.Marshal(setRateRequest{Rate: stage.Rate})
			if err != nil {
				stageErr = fmt.Errorf("stage %d: encode rate: %w", i+1, err)
				break
			}

			if _, err := callWorkload(ctx, client, http.MethodPost, baseURL+"/api/workload/rate", body); err != nil {
				// errors.Is(err, context.Canceled) -- rather than the
				// ambient ctx.Err() != nil -- pins the cancellation to
				// this call's own outcome: callWorkload wraps
				// context.Canceled via %w whenever cancellation is what
				// actually aborted the request. Checking ctx.Err()
				// instead would misclassify a genuine, already-in-flight
				// rejection as a clean interrupt whenever an unrelated
				// SIGINT/SIGTERM happens to land at nearly the same
				// instant, silently discarding a real failure.
				if errors.Is(err, context.Canceled) {
					break stageLoop
				}
				stageErr = fmt.Errorf("stage %d: set_rate: %w", i+1, err)
				break
			}
			stageStart := time.Now()

			timer := time.NewTimer(stage.Duration)
			interrupted := false
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				interrupted = true
			}
			stageEnd := time.Now()

			// Skipped entirely on interrupt (review finding, Story 5):
			// sampling here -- even on a fresh context, up to
			// statusSampleTimeout -- runs serially before the tail's
			// stop() call, working against runProfile's own "stop must
			// still go out regardless, promptly" guarantee precisely when
			// the control-plane may already be unresponsive (a plausible
			// reason for the interrupt in the first place). An
			// interrupted stage's own achieved rate is a best-effort
			// nicety, never worth delaying shutdown for; it is recorded
			// below with AchievedRate left at its zero value.
			var achieved float64
			if !interrupted {
				sampleCtx, sampleCancel := context.WithTimeout(ctx, statusSampleTimeout)
				var sampleErr error
				achieved, sampleErr = getWorkloadAchievedRate(sampleCtx, client, baseURL)
				sampleCancel()
				if sampleErr != nil {
					// Best-effort: CAP-5 is a correlation aid layered on
					// top of CAP-1's own run semantics, not a new failure
					// mode -- a failed sample never fails the run or
					// drops the stage from the results dump. achieved is
					// left at its zero value and the failure is only
					// logged.
					fmt.Fprintf(os.Stderr, "profile-runner: stage %d: failed to sample achieved rate: %v\n", i+1, sampleErr)
				}
			}
			results = append(results, stageResult{
				ConfiguredRate: stage.Rate,
				AchievedRate:   achieved,
				StartTime:      stageStart,
				EndTime:        stageEnd,
			})

			if interrupted {
				break stageLoop
			}
		}
	}

	// stopCtx is always fresh, never ctx itself -- see stopCallTimeout's
	// own doc comment for why: ctx may already be canceled (the interrupt
	// path above), and stop() must still go out regardless.
	stopCtx, cancel := context.WithTimeout(context.Background(), stopCallTimeout)
	defer cancel()
	if _, err := callWorkload(stopCtx, client, http.MethodPost, baseURL+"/api/workload/stop", nil); err != nil {
		if stageErr == nil {
			return results, fmt.Errorf("stop: %w", err)
		}
		// stageErr already explains the run's outcome; stop's own failure
		// is surfaced too (not silently dropped) but doesn't replace it.
		fmt.Fprintf(os.Stderr, "profile-runner: stop also failed: %v\n", err)
	}

	return results, stageErr
}

// getWorkloadAchievedRate issues GET /api/workload/status and returns just
// achieved_rate -- the only field the results dump needs from it, since a
// stage's configured rate is already known locally (the value runProfile
// itself just sent via set_rate).
func getWorkloadAchievedRate(ctx context.Context, client *http.Client, baseURL string) (float64, error) {
	respBody, err := callWorkload(ctx, client, http.MethodGet, baseURL+"/api/workload/status", nil)
	if err != nil {
		return 0, err
	}

	var status struct {
		AchievedRate float64 `json:"achieved_rate"`
	}
	if err := json.Unmarshal(respBody, &status); err != nil {
		return 0, fmt.Errorf("decode status response: %w", err)
	}
	return status.AchievedRate, nil
}

// callWorkload issues one request against a single documented Workload
// endpoint. A 2xx status is success, returning the response body's raw
// bytes (getWorkloadAchievedRate is the one caller that reads them;
// start/set_rate/stop callers discard them); any other status is decoded
// as AD-13's {"error":{"code":...,"message":...}} envelope (or, failing
// that, reported with the response body's raw text) and returned as an
// *apiError.
func callWorkload(ctx context.Context, client *http.Client, method, url string, body []byte) ([]byte, error) {
	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}

	req, err := http.NewRequestWithContext(ctx, method, url, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		// A body-read failure here does not invalidate the
		// already-successful status code (review finding, PR #2):
		// start/rate/stop never look at the body at all, and
		// getWorkloadAchievedRate -- the one caller that does -- already
		// treats an empty/malformed body as its own best-effort, non-fatal
		// failure via its own json.Unmarshal error path. Failing the call
		// itself on a truncated read would instead turn an
		// already-succeeded start()/set_rate()/stop() into a reported
		// failure -- for start() specifically, aborting before the tail's
		// guaranteed stop() call is ever reached.
		respBody, _ := io.ReadAll(resp.Body)
		return respBody, nil
	}

	respBody, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		// Report the read failure itself, not a partial/empty respBody --
		// silently falling through to treat a truncated read as "the
		// response body" would misreport what actually went wrong.
		return nil, &apiError{StatusCode: resp.StatusCode, Message: fmt.Sprintf("read response body: %v", readErr)}
	}

	var envelope errorEnvelope
	// Either field alone (not just Code) is enough to treat this as a
	// genuine, if unusually shaped, AD-13 envelope -- a valid envelope with
	// an empty code and non-empty message must not fall through to
	// reporting the raw JSON blob as the message instead.
	if json.Unmarshal(respBody, &envelope) == nil && (envelope.Error.Code != "" || envelope.Error.Message != "") {
		return nil, &apiError{StatusCode: resp.StatusCode, Code: envelope.Error.Code, Message: envelope.Error.Message}
	}
	return nil, &apiError{StatusCode: resp.StatusCode, Message: strings.TrimSpace(string(respBody))}
}
