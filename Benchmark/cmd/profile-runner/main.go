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

// maxResponseBody caps how much of a control-plane response this runner will
// buffer, matching cmd/frontend's own 64 KiB cap on its downstream reads
// (epic-7 retro A17: every other HTTP client in this repo bounds its reads --
// frontend at 64 KiB, faultinject at 4 KiB, workloadgen drains without
// buffering -- and this was the one that opted out). Every documented
// Workload response is a few hundred bytes, so this only bounds a
// misbehaving or wrong endpoint, and a truncated read is handled exactly like
// a malformed body already is.
const maxResponseBody = 64 << 10

// workloadStateRunning is the literal "state" value GET
// /api/workload/status reports for a running generator (workloadgen's
// StateRunning). Declared here rather than imported: this binary is a pure
// client of the documented HTTP contract and never reaches into
// control-plane internals (the spec's Constraints).
const workloadStateRunning = "running"

// generatorWakePeriod is the generator's own maximum wake period
// (workloadgen's maxWakePeriod, 100ms): its pacing loop polls for a rate
// change at most this often, so a set_rate is noticed within one wake
// period. Duplicated by value for the same reason workloadStateRunning is,
// and used only to warn about stages shorter than it (see warnShortStages).
// If workloadgen's own constant changes, this warning threshold goes stale
// in the safe direction -- it never gates or alters a run.
const generatorWakePeriod = 100 * time.Millisecond

// generatorMinWakePeriod is the other end of the same clamp (workloadgen's
// minWakePeriod, 1ms). Both ends are needed to reproduce
// workloadgen.wakePeriod below, which is what the third floor turns on.
const generatorMinWakePeriod = 1 * time.Millisecond

// generatorWakePeriodFor mirrors workloadgen.wakePeriod: the pacer's ticker
// runs at the per-request interval clamped into [minWakePeriod,
// maxWakePeriod]. Duplicated by value for the same reason the two constants
// above are -- this binary is a pure client of the documented HTTP contract
// and never imports control-plane internals.
func generatorWakePeriodFor(interval time.Duration) time.Duration {
	switch {
	case interval < generatorMinWakePeriod:
		return generatorMinWakePeriod
	case interval > generatorWakePeriod:
		return generatorWakePeriod
	}
	return interval
}

// warnShortStages reports stages whose duration sits below one of the two
// floors the generator imposes on how briefly a rate can be held (epic-7
// retro A9/A48). Both were undocumented and unvalidated, and Epic 8's
// trace-replay story lands directly on them.
//
// Floor 1, the per-request interval: every set_rate restarts the pacer's
// epoch and issued count, so the first request of a stage is not due until a
// full 1/rate has elapsed. A stage shorter than that fires *zero* requests.
// A ramp is where this bites unannounced: "ramp: {from: 1, to: 10, duration:
// 10s}" is ten 1s sub-stages, and its first sub-stage (1 req/s, 1s) sits
// exactly on the floor, while "steps: 100" over 10s fires nothing at all
// below 10 req/s.
//
// Floor 2, the wake period: the pacing loop polls for a rate change at most
// every generatorWakePeriod, so a stage shorter than that may end before the
// generator ever notices its rate -- the stage runs at the previous stage's
// rate and the artifact still records it as if it ran at its own.
//
// Floor 3, the two composed -- MEASURED by Story 10's trace replay
// (spec-autoscaler-readiness CAP-9, 2026-10-30), which is what added this
// warning. Floor 1 alone under-warns: the pacer's epoch does not restart
// when SetRate lands, it restarts on the pacing loop's next wake-up, and
// until then the ticker is still running at the PREVIOUS rate's wake
// period. So the first request of a stage is not due until
// 1/rate + wakePeriod(previous interval) has elapsed, and a stage that
// clears 1/rate by less than that still fires ZERO requests. Measured on
// the run of record (Benchmark/trace-replay/runs/20261030T192237Z-trace-replay,
// whose report.json carries the per-run counts -- they are deliberately not
// quoted here, where they would go stale). The shape of it: 12 req/s for
// 149ms directly after a 1.1 req/s stage, where 1/12 = 83ms clears floor 1
// but the previous stage's 100ms wake period pushes the first due request
// past the stage's end. Figure 2 of that run (the achieved-rate series) is
// what exposed it.
//
// Reported only when NEITHER documented floor already fired. Floor 1
// already says the stage fires nothing, and floor 2 already says its rate
// may never take effect and the previous stage's may run instead -- which
// is the same pacer behaviour seen from the other side, and an author who
// has been told that learns nothing from a second line about it. On the
// retained trace that suppression is most of the difference: almost every
// composed-floor stage there is also below the wake period, so warning
// unconditionally would print a redundant line for each of them and bury
// the handful of stages that clear both documented floors -- which are the
// only ones this warning exists to catch.
//
// The previous stage's rate is known here for every stage but the first,
// because this function sees the whole ordered sequence. For the first
// stage it is not: Generator.Start() deliberately does not reset the
// interval, so whatever an earlier run left configured governs the first
// wake period. That case assumes the worst (generatorWakePeriod) and says
// so, which is why the wording is "may".
//
// Warnings, not errors, deliberately: a very short stage is legitimate (a
// replayed trace is made of them), the thresholds are approximate, and
// rejecting them would make this runner refuse profiles the Workload API
// itself accepts. The run proceeds exactly as before.
func warnShortStages(w io.Writer, stages []parsedStage) {
	for i, stage := range stages {
		interval := time.Duration(float64(time.Second) / stage.Rate)
		belowInterval := interval > 0 && stage.Duration < interval
		belowWake := stage.Duration < generatorWakePeriod
		if belowInterval {
			fmt.Fprintf(w, "profile-runner: warning: stage %d (%s) holds %v req/s for %v, shorter than one request interval (%v) -- it will fire no requests at all\n", i+1, stage.origin(), stage.Rate, stage.Duration, interval)
		}
		if belowWake {
			fmt.Fprintf(w, "profile-runner: warning: stage %d (%s) lasts %v, shorter than the generator's %v wake period -- its rate may never take effect, and the preceding stage's rate may run instead\n", i+1, stage.origin(), stage.Duration, generatorWakePeriod)
		}
		// Floor 3, reported only when NEITHER documented floor fired --
		// see the doc comment above for why floor 2 suppresses it too.
		if interval <= 0 || belowInterval || belowWake {
			continue
		}
		prevWake := generatorWakePeriod
		prevKnown := false
		if i > 0 && stages[i-1].Rate > 0 {
			prevWake = generatorWakePeriodFor(time.Duration(float64(time.Second) / stages[i-1].Rate))
			prevKnown = true
		}
		if stage.Duration < interval+prevWake {
			because := fmt.Sprintf("the preceding stage's %v wake period", prevWake)
			if !prevKnown {
				because = fmt.Sprintf("up to a %v wake period (the rate in effect before this run is unknown to this runner, so the worst case is assumed)", prevWake)
			}
			fmt.Fprintf(w, "profile-runner: warning: stage %d (%s) holds %v req/s for %v, which clears one request interval (%v) but not that plus %s -- the pacer's epoch restarts only on its next wake-up, so this stage may fire no requests at all (measured, Story 10/CAP-9)\n", i+1, stage.origin(), stage.Rate, stage.Duration, interval, because)
		}
	}
}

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
		for i := range fileStages {
			fileStages[i].SourceFile = path
		}
		stages = append(stages, fileStages...)
	}

	// Reported once, for the whole chained run, after every file is parsed
	// and before the first HTTP call -- so an operator sees it alongside the
	// validation errors rather than interleaved with the run's own output.
	warnShortStages(os.Stderr, stages)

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
	// SourceFile and SourceEntry locate the profile entry this stage came
	// from, so one numbering scheme can answer both questions (epic-7 retro
	// A41). Load-time errors number profile *entries* while runtime errors
	// and the results artifact number *expanded* stages, and one ramp entry
	// becomes many stages -- so after any ramp a runtime "stage 13" matched
	// no line in any file. SourceEntry is 1-based within its own file and is
	// shared by every sub-stage a ramp entry expands to; SourceFile is
	// stamped by run() once the file is known (validateProfile is handed one
	// already-parsed profile and has no name for it).
	SourceFile  string
	SourceEntry int
}

// origin renders a stage's source position for an error message or the
// results artifact: "profile.yaml entry 3". Degrades rather than lying when
// either half is unset, which is the case for a parsedStage built directly
// in a test.
func (s parsedStage) origin() string {
	switch {
	case s.SourceFile != "" && s.SourceEntry > 0:
		return fmt.Sprintf("%s entry %d", s.SourceFile, s.SourceEntry)
	case s.SourceEntry > 0:
		return fmt.Sprintf("entry %d", s.SourceEntry)
	case s.SourceFile != "":
		return s.SourceFile
	}
	return "origin unrecorded"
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
			for j := range expanded {
				expanded[j].SourceEntry = i + 1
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
			parsed.SourceEntry = i + 1
			stages = append(stages, parsed)
		default:
			parsed, err := parseRateDuration(s.Rate, s.Duration)
			if err != nil {
				return nil, fmt.Errorf("stage %d: %w", i+1, err)
			}
			parsed.SourceEntry = i + 1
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
	if err := validatePositiveRate("rate", rate); err != nil {
		return parsedStage{}, err
	}
	dur, err := parsePositiveDuration(duration)
	if err != nil {
		return parsedStage{}, err
	}
	return parsedStage{Rate: rate, Duration: dur}, nil
}

// validatePositiveRate and parsePositiveDuration are the single copies of
// the two rules every stage shape shares (epic-7 retro A14): rate > 0 (AD-23
// rejects only <= 0 -- there is deliberately no upper bound) and a duration
// that parses to > 0. field names which rate is being checked ("rate",
// "from", "to") so one helper serves a raw stage, hold, spike and a ramp's
// two endpoints; callers prefix the error with the primitive it belongs to.
// Before this, expandRamp repeated both rules verbatim and "rate <= 0"
// appeared three times in this file.
func validatePositiveRate(field string, rate float64) error {
	if rate <= 0 {
		return fmt.Errorf("%s %v must be > 0", field, rate)
	}
	return nil
}

func parsePositiveDuration(duration string) (time.Duration, error) {
	dur, err := time.ParseDuration(duration)
	if err != nil {
		return 0, fmt.Errorf("duration %q is not a valid duration: %w", duration, err)
	}
	if dur <= 0 {
		return 0, fmt.Errorf("duration %q must be > 0", duration)
	}
	return dur, nil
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
	if err := validatePositiveRate("from", r.From); err != nil {
		return nil, fmt.Errorf("ramp: %w", err)
	}
	if err := validatePositiveRate("to", r.To); err != nil {
		return nil, fmt.Errorf("ramp: %w", err)
	}
	dur, err := parsePositiveDuration(r.Duration)
	if err != nil {
		return nil, fmt.Errorf("ramp: %w", err)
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
	// SourceFile and SourceEntry carry the stage's origin through to the
	// artifact (epic-7 retro A41), so an expanded stage can be traced back to
	// the profile entry that produced it -- a ramp's ten sub-stages all name
	// the one entry they came from. Omitted when unrecorded rather than
	// written as ""/0, so an artifact from a directly-constructed stage does
	// not claim a position it never had.
	SourceFile  string `json:"source_file,omitempty"`
	SourceEntry int    `json:"source_entry,omitempty"`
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
// The first stage's rate reaches the generator just after start(), never
// before it (epic-7 retro A40): set_rate is rejected while the generator is
// stopped -- it never queues a rate or auto-starts (AD-23) -- so the call
// order cannot be swapped. Generator.Start() also deliberately does not
// reset the interval (the decision epic-5-retro-item-31 settled), so a
// second run against a control-plane left configured by an earlier run
// briefly offers that earlier rate: from start() until the first set_rate
// lands, and longer if that set_rate fails. The window is one request
// interval at the old rate in practice, and the per-stage status sample
// above surfaces it when it is wider (its target_rate check). Closing it
// properly would need a rate argument on start(), which the Workload
// contract does not have.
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
				stageErr = fmt.Errorf("stage %d (%s): encode rate: %w", i+1, stage.origin(), err)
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
				stageErr = fmt.Errorf("stage %d (%s): set_rate: %w", i+1, stage.origin(), err)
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
				status, sampleErr := getWorkloadStatus(sampleCtx, client, baseURL)
				sampleCancel()
				achieved = status.AchievedRate
				// The two cross-checks the snapshot makes possible (epic-7
				// retro A31). Both are warnings, never failures: CAP-5's
				// sampling is a correlation aid layered on CAP-1's run
				// semantics, and a sample that disagrees still describes
				// what the generator reported. What they rule out is the
				// silent case -- a generator stopped or re-rated
				// out-of-band whose frozen numbers would otherwise be
				// filed as this stage's own achieved rate with nothing
				// said.
				if sampleErr == nil {
					if status.State != workloadStateRunning {
						fmt.Fprintf(os.Stderr, "profile-runner: stage %d (%s): generator state is %q, not %q -- this stage's achieved rate may not describe it\n", i+1, stage.origin(), status.State, workloadStateRunning)
					}
					if status.TargetRate != stage.Rate {
						fmt.Fprintf(os.Stderr, "profile-runner: stage %d (%s): generator target_rate is %v, not the %v this stage set -- something else re-rated it mid-stage\n", i+1, stage.origin(), status.TargetRate, stage.Rate)
					}
				}
				if sampleErr != nil {
					// Best-effort: CAP-5 is a correlation aid layered on
					// top of CAP-1's own run semantics, not a new failure
					// mode -- a failed sample never fails the run or
					// drops the stage from the results dump. achieved is
					// left at its zero value and the failure is only
					// logged.
					fmt.Fprintf(os.Stderr, "profile-runner: stage %d (%s): failed to sample achieved rate: %v\n", i+1, stage.origin(), sampleErr)
				}
			}
			results = append(results, stageResult{
				ConfiguredRate: stage.Rate,
				AchievedRate:   achieved,
				StartTime:      stageStart,
				EndTime:        stageEnd,
				SourceFile:     stage.SourceFile,
				SourceEntry:    stage.SourceEntry,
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

// workloadStatus is GET /api/workload/status's whole response: the coherent
// snapshot internal/controlplane/workloadgen's Generator.Status() exists to
// produce. All three fields are read, not just achieved_rate (epic-7 retro
// A31): state tells us whether the generator was still running when the
// sample was taken, and target_rate tells us whether it was still running at
// the rate this stage set. Reading one field in isolation meant a generator
// stopped out-of-band mid-run recorded its frozen post-stop rate as that
// stage's achieved rate, with nothing noticing.
type workloadStatus struct {
	State        string  `json:"state"`
	TargetRate   float64 `json:"target_rate"`
	AchievedRate float64 `json:"achieved_rate"`
}

// getWorkloadStatus issues GET /api/workload/status and returns the decoded
// snapshot.
func getWorkloadStatus(ctx context.Context, client *http.Client, baseURL string) (workloadStatus, error) {
	respBody, err := callWorkload(ctx, client, http.MethodGet, baseURL+"/api/workload/status", nil)
	if err != nil {
		return workloadStatus{}, err
	}

	var status workloadStatus
	if err := json.Unmarshal(respBody, &status); err != nil {
		return workloadStatus{}, fmt.Errorf("decode status response: %w", err)
	}
	return status, nil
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
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody))
		return respBody, nil
	}

	respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody))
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
