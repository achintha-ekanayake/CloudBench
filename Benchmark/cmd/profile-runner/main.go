// Command profile-runner is a standalone CLI that drives a declared
// multi-stage load profile (a sequence of {rate, duration} stages), read
// from one or more YAML files chained in the given order (repeat --profile
// for more than one, Story 3/CAP-6), against an already-deployed
// benchmark's control-plane, purely through the existing Workload HTTP
// API: one POST /api/workload/start, then one POST /api/workload/rate per
// stage across every file in order (sleeping for that stage's duration in
// between), then one POST /api/workload/stop -- so chaining several files
// is seamless, with no restart in between. It is a pure HTTP client of
// the control-plane -- it never imports workloadgen, k8sclient, or any
// other control-plane-internal package (spec-load-profile-driver
// Story 2's Constraints) -- so it declares its own minimal copies of the
// wire shapes it needs (setRateRequest, errorEnvelope) below rather than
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
	controlPlaneAddr := fs.String("control-plane-addr", "http://localhost:8080", "base URL of the control-plane's HTTP API (the Workload interface's start/set_rate/stop endpoints)")
	var profilePaths profileFlagValue
	fs.Var(&profilePaths, "profile", "path to a YAML load-profile file; repeat --profile for multiple files, chained in the given order with no restart in between (required at least once; {stages: [{rate: <number>, duration: <duration string>}, ...]})")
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
			// it in the full run (review finding, Story 3).
			return fmt.Errorf("profile %q (starts at overall stage %d): %w", path, len(stages)+1, err)
		}
		stages = append(stages, fileStages...)
	}

	client := &http.Client{Timeout: httpClientTimeout}

	if err := runProfile(ctx, client, baseURL, stages); err != nil {
		return err
	}

	fmt.Printf("profile-runner: completed %d stage(s) across %d profile file(s) against %s\n", len(stages), len(profilePaths), baseURL)
	return nil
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

// Stage is one {rate, duration} step in a Profile's flat stages array --
// this remains the only supported per-file stage format: no named
// ramp/hold/spike primitives (CAP-4), a separate, later story per the
// spec's Never section. (Multi-file chaining, CAP-6, is now supported --
// see profileFlagValue and run's own loop over profilePaths below --
// achieved by concatenating each file's own Stage list, not by changing
// this type.) Duration is the raw time.ParseDuration-compatible string as
// authored in the file (e.g. "30s", "2m"); validateProfile below is what
// turns it into a real time.Duration.
type Stage struct {
	Rate     float64 `json:"rate"`
	Duration string  `json:"duration"`
}

// Profile is the profile file's root shape, decoded via sigs.k8s.io/yaml --
// mirroring internal/controlplane/k8sclient/metadata.go's own convention
// for a human-authored declarative config file (same library, same
// json-tag-on-struct pattern, per the spec's Always section).
type Profile struct {
	Stages []Stage `json:"stages"`
}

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

	var profile Profile
	if err := yaml.Unmarshal(raw, &profile); err != nil {
		return Profile{}, fmt.Errorf("parse profile %q: %w", path, err)
	}
	return profile, nil
}

// validateProfile checks every client-side validation rule the spec's I/O
// Matrix requires -- a non-empty stage list, every rate > 0, and every
// duration parsing via time.ParseDuration to a value > 0 -- before any HTTP
// call is ever made, naming the first offending stage/field on failure. It
// returns the parsed, ready-to-run stage sequence in file order.
func validateProfile(p Profile) ([]parsedStage, error) {
	if len(p.Stages) == 0 {
		return nil, errors.New("profile has no stages (stages must be a non-empty list)")
	}

	stages := make([]parsedStage, len(p.Stages))
	for i, s := range p.Stages {
		if s.Rate <= 0 {
			return nil, fmt.Errorf("stage %d: rate %v must be > 0", i+1, s.Rate)
		}
		dur, err := time.ParseDuration(s.Duration)
		if err != nil {
			return nil, fmt.Errorf("stage %d: duration %q is not a valid duration: %w", i+1, s.Duration, err)
		}
		if dur <= 0 {
			return nil, fmt.Errorf("stage %d: duration %q must be > 0", i+1, s.Duration)
		}
		stages[i] = parsedStage{Rate: s.Rate, Duration: dur}
	}
	return stages, nil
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

// runProfile is the testable seam issuing start()/set_rate()-per-stage/
// stop() against baseURL's three documented Workload endpoints only -- no
// other path, matching internal/controlplane/api/workload.go's exact
// request/response shapes.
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
func runProfile(ctx context.Context, client *http.Client, baseURL string, stages []parsedStage) error {
	var stageErr error

	startErr := callWorkload(ctx, client, http.MethodPost, baseURL+"/api/workload/start", nil)
	switch {
	case startErr != nil && errors.Is(startErr, context.Canceled):
		// ctx was canceled (a signal arrived) racing the start() call
		// itself, not a rejection by the control-plane -- treated the same
		// as every other cancellation point below: skip straight to the
		// stop() attempt in the tail below (harmless regardless of whether
		// start() actually reached the control-plane before ctx gave out)
		// rather than reporting a failure.
	case startErr != nil:
		return fmt.Errorf("start: %w", startErr)
	default:
	stageLoop:
		for i, stage := range stages {
			body, err := json.Marshal(setRateRequest{Rate: stage.Rate})
			if err != nil {
				stageErr = fmt.Errorf("stage %d: encode rate: %w", i+1, err)
				break
			}

			if err := callWorkload(ctx, client, http.MethodPost, baseURL+"/api/workload/rate", body); err != nil {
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

			timer := time.NewTimer(stage.Duration)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				break stageLoop
			}
		}
	}

	// stopCtx is always fresh, never ctx itself -- see stopCallTimeout's
	// own doc comment for why: ctx may already be canceled (the interrupt
	// path above), and stop() must still go out regardless.
	stopCtx, cancel := context.WithTimeout(context.Background(), stopCallTimeout)
	defer cancel()
	if err := callWorkload(stopCtx, client, http.MethodPost, baseURL+"/api/workload/stop", nil); err != nil {
		if stageErr == nil {
			return fmt.Errorf("stop: %w", err)
		}
		// stageErr already explains the run's outcome; stop's own failure
		// is surfaced too (not silently dropped) but doesn't replace it.
		fmt.Fprintf(os.Stderr, "profile-runner: stop also failed: %v\n", err)
	}

	return stageErr
}

// callWorkload issues one request against a single documented Workload
// endpoint. A 2xx status is success; any other status is decoded as AD-13's
// {"error":{"code":...,"message":...}} envelope (or, failing that, reported
// with the response body's raw text) and returned as an *apiError.
func callWorkload(ctx context.Context, client *http.Client, method, url string, body []byte) error {
	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}

	req, err := http.NewRequestWithContext(ctx, method, url, bodyReader)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}

	respBody, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		// Report the read failure itself, not a partial/empty respBody --
		// silently falling through to treat a truncated read as "the
		// response body" would misreport what actually went wrong.
		return &apiError{StatusCode: resp.StatusCode, Message: fmt.Sprintf("read response body: %v", readErr)}
	}

	var envelope errorEnvelope
	// Either field alone (not just Code) is enough to treat this as a
	// genuine, if unusually shaped, AD-13 envelope -- a valid envelope with
	// an empty code and non-empty message must not fall through to
	// reporting the raw JSON blob as the message instead.
	if json.Unmarshal(respBody, &envelope) == nil && (envelope.Error.Code != "" || envelope.Error.Message != "") {
		return &apiError{StatusCode: resp.StatusCode, Code: envelope.Error.Code, Message: envelope.Error.Message}
	}
	return &apiError{StatusCode: resp.StatusCode, Message: strings.TrimSpace(string(respBody))}
}
