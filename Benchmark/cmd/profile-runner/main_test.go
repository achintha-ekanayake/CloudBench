package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// recordedRequest captures one request's method/path/body, exactly what
// the spec's Code Map asks main_test.go to assert on: the exact sequence
// of start/set_rate/stop calls a run produces.
type recordedRequest struct {
	Method string
	Path   string
	Body   string
}

// newRecordingWorkloadServer returns an httptest.Server that records every
// request it receives (method/path/body) and answers with statusFor's
// per-path status code (defaulting to 200 if statusFor is nil or returns
// 0). Any request to a path other than the three documented Workload
// endpoints fails the test outright, per the spec's Code Map
// ("a request to any path other than the three documented endpoints fails
// the test").
func newRecordingWorkloadServer(t *testing.T, statusFor func(path string) int) (*httptest.Server, *[]recordedRequest, *sync.Mutex) {
	t.Helper()

	var mu sync.Mutex
	var requests []recordedRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/workload/start", "/api/workload/rate", "/api/workload/stop":
		default:
			t.Errorf("unexpected request to undocumented path %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}

		body := readAndCloseBody(t, r)

		mu.Lock()
		requests = append(requests, recordedRequest{Method: r.Method, Path: r.URL.Path, Body: body})
		mu.Unlock()

		status := http.StatusOK
		if statusFor != nil {
			if s := statusFor(r.URL.Path); s != 0 {
				status = s
			}
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status >= 200 && status < 300 {
			_, _ = w.Write([]byte(`{"state":"running"}`))
			return
		}
		_, _ = w.Write([]byte(`{"error":{"code":"test_failure","message":"synthetic failure for test"}}`))
	}))

	return srv, &requests, &mu
}

func readAndCloseBody(t *testing.T, r *http.Request) string {
	t.Helper()
	defer r.Body.Close()
	buf, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatalf("read request body: %v", err)
	}
	return string(buf)
}

// TestRunProfile_ValidProfileHealthyControlPlane covers the "Valid N-stage
// profile, healthy control-plane" I/O Matrix row: exactly 1 start, N
// set_rate calls in stage order with correct values, then 1 stop -- and no
// other endpoint is ever called.
func TestRunProfile_ValidProfileHealthyControlPlane(t *testing.T) {
	srv, requests, mu := newRecordingWorkloadServer(t, nil)
	defer srv.Close()

	stages := []parsedStage{
		{Rate: 10, Duration: 5 * time.Millisecond},
		{Rate: 50, Duration: 5 * time.Millisecond},
		{Rate: 100, Duration: 5 * time.Millisecond},
	}

	if err := runProfile(context.Background(), srv.Client(), srv.URL, stages); err != nil {
		t.Fatalf("runProfile() error = %v, want nil", err)
	}

	mu.Lock()
	defer mu.Unlock()
	got := *requests
	if len(got) != 1+len(stages)+1 {
		t.Fatalf("got %d requests, want %d (1 start + %d set_rate + 1 stop): %+v", len(got), 1+len(stages)+1, len(stages), got)
	}

	if got[0].Method != http.MethodPost || got[0].Path != "/api/workload/start" {
		t.Fatalf("request[0] = %+v, want POST /api/workload/start", got[0])
	}
	for i, stage := range stages {
		req := got[1+i]
		if req.Method != http.MethodPost || req.Path != "/api/workload/rate" {
			t.Fatalf("request[%d] = %+v, want POST /api/workload/rate", 1+i, req)
		}
		var body struct {
			Rate float64 `json:"rate"`
		}
		if err := json.Unmarshal([]byte(req.Body), &body); err != nil {
			t.Fatalf("request[%d]: decode body %q: %v", 1+i, req.Body, err)
		}
		if body.Rate != stage.Rate {
			t.Fatalf("request[%d] rate = %v, want %v", 1+i, body.Rate, stage.Rate)
		}
	}
	last := got[len(got)-1]
	if last.Method != http.MethodPost || last.Path != "/api/workload/stop" {
		t.Fatalf("last request = %+v, want POST /api/workload/stop", last)
	}
}

// TestRunProfile_StartFails covers the "start call fails (non-200)" I/O
// Matrix row: the runner exits (returns) a non-nil error reporting the
// parsed AD-13 error, and no set_rate/stop calls are made at all.
func TestRunProfile_StartFails(t *testing.T) {
	srv, requests, mu := newRecordingWorkloadServer(t, func(path string) int {
		if path == "/api/workload/start" {
			return http.StatusInternalServerError
		}
		return 0
	})
	defer srv.Close()

	stages := []parsedStage{{Rate: 10, Duration: 5 * time.Millisecond}}

	err := runProfile(context.Background(), srv.Client(), srv.URL, stages)
	if err == nil {
		t.Fatal("runProfile() error = nil, want non-nil")
	}
	var apiErr *apiError
	if !errors.As(err, &apiErr) {
		t.Fatalf("runProfile() error = %v, want it to wrap *apiError", err)
	}
	if apiErr.Code != "test_failure" || apiErr.Message != "synthetic failure for test" {
		t.Fatalf("apiErr = %+v, want code/message parsed from the AD-13 envelope", apiErr)
	}

	mu.Lock()
	defer mu.Unlock()
	got := *requests
	if len(got) != 1 {
		t.Fatalf("got %d requests, want exactly 1 (start only): %+v", len(got), got)
	}
	if got[0].Path != "/api/workload/start" {
		t.Fatalf("request[0] = %+v, want POST /api/workload/start", got[0])
	}
}

// TestRunProfile_SetRateFailsMidProfile covers the "set_rate call fails
// mid-profile" I/O Matrix row: stop is still attempted, and the error is
// reported.
func TestRunProfile_SetRateFailsMidProfile(t *testing.T) {
	srv, requests, mu := newRecordingWorkloadServer(t, func(path string) int {
		if path == "/api/workload/rate" {
			return http.StatusBadRequest
		}
		return 0
	})
	defer srv.Close()

	stages := []parsedStage{
		{Rate: 10, Duration: 5 * time.Millisecond},
		{Rate: 20, Duration: 5 * time.Millisecond},
	}

	err := runProfile(context.Background(), srv.Client(), srv.URL, stages)
	if err == nil {
		t.Fatal("runProfile() error = nil, want non-nil")
	}
	var apiErr *apiError
	if !errors.As(err, &apiErr) {
		t.Fatalf("runProfile() error = %v, want it to wrap *apiError", err)
	}

	mu.Lock()
	defer mu.Unlock()
	got := *requests
	// Exactly 3 requests: start, the one (failing) set_rate for stage 1,
	// then stop -- the second stage's set_rate must never be reached, and
	// stop must still have been attempted despite the failure.
	if len(got) != 3 {
		t.Fatalf("got %d requests, want exactly 3 (start, 1 failing set_rate, stop): %+v", len(got), got)
	}
	if got[0].Path != "/api/workload/start" {
		t.Fatalf("request[0] = %+v, want POST /api/workload/start", got[0])
	}
	if got[1].Path != "/api/workload/rate" {
		t.Fatalf("request[1] = %+v, want POST /api/workload/rate", got[1])
	}
	if got[2].Path != "/api/workload/stop" {
		t.Fatalf("request[2] = %+v, want POST /api/workload/stop (stop must still be attempted after a mid-profile failure)", got[2])
	}
}

// TestRunProfile_InterruptedMidProfile covers the "Interrupted (SIGINT)
// mid-profile" I/O Matrix row: canceling ctx (runProfile's own stand-in for
// a SIGINT/SIGTERM-derived context, mirroring signal.NotifyContext's
// contract in run()) during a stage's wait makes the runner stop waiting,
// call stop, and return nil (a clean, zero-exit-code shutdown) without
// hanging.
func TestRunProfile_InterruptedMidProfile(t *testing.T) {
	srv, requests, mu := newRecordingWorkloadServer(t, nil)
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())

	stages := []parsedStage{
		// A long duration: the test cancels ctx well before this would
		// ever fire on its own, proving the cancellation (not the timer)
		// is what ends the wait.
		{Rate: 10, Duration: time.Hour},
	}

	done := make(chan error, 1)
	go func() { done <- runProfile(ctx, srv.Client(), srv.URL, stages) }()

	// Give runProfile a moment to get underway (at minimum issue start()),
	// then interrupt it. This deliberately does not assume set_rate() has
	// also been sent by the time cancel() fires -- under load, ctx could
	// just as well be canceled racing start() itself or the set_rate()
	// call, and every one of those points must still end in stop() being
	// attempted and a clean return, so the assertions below tolerate a
	// slower interrupt rather than requiring an exact request count.
	time.Sleep(50 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("runProfile() error = %v, want nil after an interrupt", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("runProfile() did not return within 5s of ctx being canceled, want it to stop waiting and return promptly")
	}

	mu.Lock()
	defer mu.Unlock()
	got := *requests
	if len(got) == 0 || got[0].Path != "/api/workload/start" {
		t.Fatalf("requests = %+v, want the first request to be POST /api/workload/start", got)
	}
	if last := got[len(got)-1]; last.Path != "/api/workload/stop" {
		t.Fatalf("requests = %+v, want the last request to be POST /api/workload/stop (stop must still be attempted after an interrupt)", got)
	}
}

// TestRunProfile_StopFailsOtherwiseHealthyRun covers stop()'s own failure
// path when nothing else in the run failed: the returned error must wrap
// the stop() failure itself.
func TestRunProfile_StopFailsOtherwiseHealthyRun(t *testing.T) {
	srv, requests, mu := newRecordingWorkloadServer(t, func(path string) int {
		if path == "/api/workload/stop" {
			return http.StatusInternalServerError
		}
		return 0
	})
	defer srv.Close()

	stages := []parsedStage{{Rate: 10, Duration: 5 * time.Millisecond}}

	err := runProfile(context.Background(), srv.Client(), srv.URL, stages)
	if err == nil {
		t.Fatal("runProfile() error = nil, want non-nil when stop() fails")
	}
	var apiErr *apiError
	if !errors.As(err, &apiErr) {
		t.Fatalf("runProfile() error = %v, want it to wrap *apiError", err)
	}
	if !strings.Contains(err.Error(), "stop:") {
		t.Fatalf("runProfile() error = %q, want it to report the stop() failure", err.Error())
	}

	mu.Lock()
	defer mu.Unlock()
	got := *requests
	if len(got) != 3 {
		t.Fatalf("got %d requests, want exactly 3 (start, set_rate, stop): %+v", len(got), got)
	}
	if last := got[len(got)-1]; last.Path != "/api/workload/stop" {
		t.Fatalf("last request = %+v, want POST /api/workload/stop", last)
	}
}

// TestRunProfile_StopFailsAfterStageFailure covers stop()'s own failure
// racing a genuine, earlier stage failure: the original stage error must
// still be what's returned (it must "win"), with stop()'s own failure only
// logged to stderr, never silently dropped and never allowed to replace
// the primary error.
func TestRunProfile_StopFailsAfterStageFailure(t *testing.T) {
	srv, _, _ := newRecordingWorkloadServer(t, func(path string) int {
		switch path {
		case "/api/workload/rate", "/api/workload/stop":
			return http.StatusInternalServerError
		default:
			return 0
		}
	})
	defer srv.Close()

	stages := []parsedStage{{Rate: 10, Duration: 5 * time.Millisecond}}

	r, w, pipeErr := os.Pipe()
	if pipeErr != nil {
		t.Fatalf("create stderr pipe: %v", pipeErr)
	}
	origStderr := os.Stderr
	os.Stderr = w

	runErr := runProfile(context.Background(), srv.Client(), srv.URL, stages)

	os.Stderr = origStderr
	if err := w.Close(); err != nil {
		t.Fatalf("close stderr pipe writer: %v", err)
	}
	stderrOut, readErr := io.ReadAll(r)
	if readErr != nil {
		t.Fatalf("read captured stderr: %v", readErr)
	}

	if runErr == nil {
		t.Fatal("runProfile() error = nil, want non-nil (the stage's set_rate failure)")
	}
	if !strings.Contains(runErr.Error(), "set_rate") {
		t.Fatalf("runProfile() error = %q, want the original stage error to win over stop()'s own failure", runErr.Error())
	}
	if strings.Contains(runErr.Error(), "stop") {
		t.Fatalf("runProfile() error = %q, want stop()'s own failure to not appear in the returned error", runErr.Error())
	}
	if !strings.Contains(string(stderrOut), "stop also failed") {
		t.Fatalf("stderr = %q, want it to log stop()'s own failure", stderrOut)
	}
}

// TestRun_EmptyControlPlaneAddr covers --control-plane-addr's URL
// validation (mirrors workloadgen.New's own): an empty address must be
// rejected before any HTTP call.
func TestRun_EmptyControlPlaneAddr(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "profile.yaml")
	if err := os.WriteFile(path, []byte("stages:\n  - rate: 10\n    duration: 1s\n"), 0o644); err != nil {
		t.Fatalf("write test profile: %v", err)
	}

	if err := run([]string{"--control-plane-addr", "", "--profile", path}); err == nil {
		t.Fatal("run() error = nil, want non-nil for an empty --control-plane-addr")
	}
}

// TestRun_MalformedControlPlaneAddr covers the same validation for an
// address that isn't an absolute URL (no scheme/host).
func TestRun_MalformedControlPlaneAddr(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "profile.yaml")
	if err := os.WriteFile(path, []byte("stages:\n  - rate: 10\n    duration: 1s\n"), 0o644); err != nil {
		t.Fatalf("write test profile: %v", err)
	}

	if err := run([]string{"--control-plane-addr", "not-an-absolute-url", "--profile", path}); err == nil {
		t.Fatal("run() error = nil, want non-nil for a malformed --control-plane-addr")
	}
}

// TestValidateProfile_MalformedProfile covers the "Malformed profile file"
// I/O Matrix row's field-level validation cases directly against
// validateProfile -- the seam run() calls strictly before any HTTP call is
// made.
func TestValidateProfile_MalformedProfile(t *testing.T) {
	tests := []struct {
		name    string
		profile Profile
	}{
		{"no stages", Profile{Stages: nil}},
		{"zero rate", Profile{Stages: []Stage{{Rate: 0, Duration: "10s"}}}},
		{"negative rate", Profile{Stages: []Stage{{Rate: -5, Duration: "10s"}}}},
		{"unparseable duration", Profile{Stages: []Stage{{Rate: 10, Duration: "not-a-duration"}}}},
		{"zero duration", Profile{Stages: []Stage{{Rate: 10, Duration: "0s"}}}},
		{"negative duration", Profile{Stages: []Stage{{Rate: 10, Duration: "-5s"}}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := validateProfile(tt.profile); err == nil {
				t.Fatalf("validateProfile(%+v) error = nil, want non-nil", tt.profile)
			}
		})
	}
}

// TestLoadProfile_BadYAML covers the "bad YAML" case of the same I/O Matrix
// row against loadProfile, the file-reading half of profile loading.
func TestLoadProfile_BadYAML(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "profile.yaml")
	if err := os.WriteFile(path, []byte("stages: [this is not valid yaml: ["), 0o644); err != nil {
		t.Fatalf("write test profile: %v", err)
	}

	if _, err := loadProfile(path); err == nil {
		t.Fatal("loadProfile() error = nil, want non-nil for malformed YAML")
	}
}

// TestRun_MalformedProfileMakesNoHTTPCall covers the full "Malformed
// profile file" I/O Matrix row end-to-end through run(): the runner exits
// non-zero (run returns a non-nil error) before making any HTTP call at
// all -- proven by pointing --control-plane-addr at a server that fails
// the test if it ever receives a request.
func TestRun_MalformedProfileMakesNoHTTPCall(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected HTTP call to %s %s for a malformed profile file", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	dir := t.TempDir()
	path := filepath.Join(dir, "profile.yaml")
	if err := os.WriteFile(path, []byte("stages:\n  - rate: -1\n    duration: 10s\n"), 0o644); err != nil {
		t.Fatalf("write test profile: %v", err)
	}

	err := run([]string{"--control-plane-addr", srv.URL, "--profile", path})
	if err == nil {
		t.Fatal("run() error = nil, want non-nil for an invalid rate")
	}
}

// TestRun_MissingProfileFlag covers the CLI's own argument validation:
// --profile is required.
func TestRun_MissingProfileFlag(t *testing.T) {
	if err := run([]string{"--control-plane-addr", "http://localhost:8080"}); err == nil {
		t.Fatal("run() error = nil, want non-nil when --profile is omitted")
	}
}

// TestRun_RejectsTrailingArgs mirrors every other cmd/*/main.go's own
// fs.NArg() > 0 rejection.
func TestRun_RejectsTrailingArgs(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "profile.yaml")
	if err := os.WriteFile(path, []byte("stages:\n  - rate: 10\n    duration: 1s\n"), 0o644); err != nil {
		t.Fatalf("write test profile: %v", err)
	}

	if err := run([]string{"--profile", path, "unexpected-trailing-arg"}); err == nil {
		t.Fatal("run() error = nil, want non-nil for a trailing positional argument")
	}
}

// TestRun_MultipleProfileFilesChainSeamlessly covers Story 3/CAP-6:
// repeating --profile chains files back-to-back as one continuous run --
// exactly one start, then every stage across every file in file order
// (all of A's stages, then all of B's), then exactly one stop, with no
// extra start/stop calls in between the two files.
func TestRun_MultipleProfileFilesChainSeamlessly(t *testing.T) {
	srv, requests, mu := newRecordingWorkloadServer(t, nil)
	defer srv.Close()

	dir := t.TempDir()
	pathA := filepath.Join(dir, "a.yaml")
	pathB := filepath.Join(dir, "b.yaml")
	if err := os.WriteFile(pathA, []byte("stages:\n  - rate: 10\n    duration: 1ms\n  - rate: 20\n    duration: 1ms\n"), 0o644); err != nil {
		t.Fatalf("write profile A: %v", err)
	}
	if err := os.WriteFile(pathB, []byte("stages:\n  - rate: 30\n    duration: 1ms\n"), 0o644); err != nil {
		t.Fatalf("write profile B: %v", err)
	}

	if err := run([]string{"--control-plane-addr", srv.URL, "--profile", pathA, "--profile", pathB}); err != nil {
		t.Fatalf("run() error = %v, want nil", err)
	}

	mu.Lock()
	defer mu.Unlock()
	got := *requests
	// 1 start + 3 set_rate (2 from A, 1 from B) + 1 stop = 5 -- no restart
	// between files.
	if len(got) != 5 {
		t.Fatalf("got %d requests, want 5 (1 start + 3 set_rate + 1 stop): %+v", len(got), got)
	}
	if got[0].Path != "/api/workload/start" {
		t.Fatalf("request[0] = %+v, want POST /api/workload/start", got[0])
	}
	wantRates := []float64{10, 20, 30}
	for i, want := range wantRates {
		req := got[1+i]
		if req.Path != "/api/workload/rate" {
			t.Fatalf("request[%d] = %+v, want POST /api/workload/rate", 1+i, req)
		}
		var body struct {
			Rate float64 `json:"rate"`
		}
		if err := json.Unmarshal([]byte(req.Body), &body); err != nil {
			t.Fatalf("request[%d]: decode body %q: %v", 1+i, req.Body, err)
		}
		if body.Rate != want {
			t.Fatalf("request[%d] rate = %v, want %v (stages must run in file order: all of A's stages, then all of B's)", 1+i, body.Rate, want)
		}
	}
	if last := got[len(got)-1]; last.Path != "/api/workload/stop" {
		t.Fatalf("last request = %+v, want POST /api/workload/stop (exactly one stop for the whole chained run)", last)
	}
}

// TestRun_SecondProfileFileValidationErrorNamesThatFile covers a malformed
// non-first file in the chain: the error must be caught before any HTTP
// call (mirrors the single-file "malformed profile makes no HTTP call"
// guarantee) and must name the actually-offending file, not just a bare
// "stage N" that would otherwise be ambiguous across multiple files.
func TestRun_SecondProfileFileValidationErrorNamesThatFile(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected HTTP call to %s %s -- a malformed second profile file must be caught before any HTTP call", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	dir := t.TempDir()
	pathA := filepath.Join(dir, "a.yaml")
	pathB := filepath.Join(dir, "b.yaml")
	if err := os.WriteFile(pathA, []byte("stages:\n  - rate: 10\n    duration: 1ms\n"), 0o644); err != nil {
		t.Fatalf("write profile A: %v", err)
	}
	if err := os.WriteFile(pathB, []byte("stages:\n  - rate: -1\n    duration: 1ms\n"), 0o644); err != nil {
		t.Fatalf("write profile B: %v", err)
	}

	err := run([]string{"--control-plane-addr", srv.URL, "--profile", pathA, "--profile", pathB})
	if err == nil {
		t.Fatal("run() error = nil, want non-nil for a malformed second profile file")
	}
	if !strings.Contains(err.Error(), pathB) {
		t.Fatalf("run() error = %q, want it to name the offending file %q", err.Error(), pathB)
	}
}

// TestRun_ThreeProfileFilesChainInOrder extends the two-file chaining
// proof to three files, distinguishing "each file's own stage numbering
// resets" from an off-the-shelf off-by-one that a two-file case alone
// can't rule out (review finding, Story 3): each file here has a
// different stage count, so a miscounted concatenation would show up as
// wrong rates or a wrong total, not just a wrong file attribution.
func TestRun_ThreeProfileFilesChainInOrder(t *testing.T) {
	srv, requests, mu := newRecordingWorkloadServer(t, nil)
	defer srv.Close()

	dir := t.TempDir()
	pathA := filepath.Join(dir, "a.yaml")
	pathB := filepath.Join(dir, "b.yaml")
	pathC := filepath.Join(dir, "c.yaml")
	if err := os.WriteFile(pathA, []byte("stages:\n  - rate: 1\n    duration: 1ms\n"), 0o644); err != nil {
		t.Fatalf("write profile A: %v", err)
	}
	if err := os.WriteFile(pathB, []byte("stages:\n  - rate: 2\n    duration: 1ms\n  - rate: 3\n    duration: 1ms\n"), 0o644); err != nil {
		t.Fatalf("write profile B: %v", err)
	}
	if err := os.WriteFile(pathC, []byte("stages:\n  - rate: 4\n    duration: 1ms\n"), 0o644); err != nil {
		t.Fatalf("write profile C: %v", err)
	}

	if err := run([]string{"--control-plane-addr", srv.URL, "--profile", pathA, "--profile", pathB, "--profile", pathC}); err != nil {
		t.Fatalf("run() error = %v, want nil", err)
	}

	mu.Lock()
	defer mu.Unlock()
	got := *requests
	// 1 start + 4 set_rate (1 from A, 2 from B, 1 from C) + 1 stop = 6.
	if len(got) != 6 {
		t.Fatalf("got %d requests, want 6 (1 start + 4 set_rate + 1 stop): %+v", len(got), got)
	}
	wantRates := []float64{1, 2, 3, 4}
	for i, want := range wantRates {
		req := got[1+i]
		var body struct {
			Rate float64 `json:"rate"`
		}
		if err := json.Unmarshal([]byte(req.Body), &body); err != nil {
			t.Fatalf("request[%d]: decode body %q: %v", 1+i, req.Body, err)
		}
		if body.Rate != want {
			t.Fatalf("request[%d] rate = %v, want %v (stages must run in file order across all three files)", 1+i, body.Rate, want)
		}
	}
}

// TestRun_ThirdProfileFileValidationErrorReportsOverallStagePosition
// covers the review finding that a wrapped validateProfile error only
// named the offending file, leaving the operator to manually add up every
// earlier file's stage count to find the failure's position in the whole
// chain. The third file's own first stage is invalid; since files one and
// two together contribute 2 stages, the failure must be reported as
// starting at overall stage 3.
func TestRun_ThirdProfileFileValidationErrorReportsOverallStagePosition(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected HTTP call to %s %s -- a malformed third profile file must be caught before any HTTP call", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	dir := t.TempDir()
	pathA := filepath.Join(dir, "a.yaml")
	pathB := filepath.Join(dir, "b.yaml")
	pathC := filepath.Join(dir, "c.yaml")
	if err := os.WriteFile(pathA, []byte("stages:\n  - rate: 1\n    duration: 1ms\n"), 0o644); err != nil {
		t.Fatalf("write profile A: %v", err)
	}
	if err := os.WriteFile(pathB, []byte("stages:\n  - rate: 2\n    duration: 1ms\n"), 0o644); err != nil {
		t.Fatalf("write profile B: %v", err)
	}
	if err := os.WriteFile(pathC, []byte("stages:\n  - rate: -1\n    duration: 1ms\n"), 0o644); err != nil {
		t.Fatalf("write profile C: %v", err)
	}

	err := run([]string{"--control-plane-addr", srv.URL, "--profile", pathA, "--profile", pathB, "--profile", pathC})
	if err == nil {
		t.Fatal("run() error = nil, want non-nil for a malformed third profile file")
	}
	if !strings.Contains(err.Error(), pathC) {
		t.Fatalf("run() error = %q, want it to name the offending file %q", err.Error(), pathC)
	}
	if !strings.Contains(err.Error(), "overall stage 3") {
		t.Fatalf("run() error = %q, want it to report the overall chain position (files A+B contribute 2 stages, so C starts at overall stage 3)", err.Error())
	}
}
