package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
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
// 0). Any request to a path other than the four documented Workload
// endpoints (start/rate/stop, plus status -- sampled once per stage,
// Story 5/CAP-5) fails the test outright, per the spec's Code Map
// ("a request to any path other than the documented endpoints fails the
// test").
func newRecordingWorkloadServer(t *testing.T, statusFor func(path string) int) (*httptest.Server, *[]recordedRequest, *sync.Mutex) {
	t.Helper()

	var mu sync.Mutex
	var requests []recordedRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/workload/start", "/api/workload/rate", "/api/workload/stop", "/api/workload/status":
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
			if r.URL.Path == "/api/workload/status" {
				_, _ = w.Write([]byte(`{"state":"running","target_rate":10,"achieved_rate":9.5}`))
				return
			}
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
// profile, healthy control-plane" I/O Matrix row: exactly 1 start, then
// per stage a set_rate call followed by a status sample (Story 5/CAP-5),
// then 1 stop -- and no other endpoint is ever called. It also covers
// CAP-5's own results-dump success criterion: the returned per-stage
// results match the stages actually executed.
func TestRunProfile_ValidProfileHealthyControlPlane(t *testing.T) {
	srv, requests, mu := newRecordingWorkloadServer(t, nil)
	defer srv.Close()

	stages := []parsedStage{
		{Rate: 10, Duration: 5 * time.Millisecond},
		{Rate: 50, Duration: 5 * time.Millisecond},
		{Rate: 100, Duration: 5 * time.Millisecond},
	}

	results, err := runProfile(context.Background(), srv.Client(), srv.URL, stages)
	if err != nil {
		t.Fatalf("runProfile() error = %v, want nil", err)
	}

	if len(results) != len(stages) {
		t.Fatalf("got %d stage results, want %d", len(results), len(stages))
	}
	for i, stage := range stages {
		r := results[i]
		if r.ConfiguredRate != stage.Rate {
			t.Fatalf("results[%d].ConfiguredRate = %v, want %v", i, r.ConfiguredRate, stage.Rate)
		}
		if r.AchievedRate != 9.5 {
			t.Fatalf("results[%d].AchievedRate = %v, want 9.5 (from the fake status response)", i, r.AchievedRate)
		}
		if r.StartTime.After(r.EndTime) {
			t.Fatalf("results[%d] StartTime %v is after EndTime %v", i, r.StartTime, r.EndTime)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	got := *requests
	wantCount := 1 + 2*len(stages) + 1
	if len(got) != wantCount {
		t.Fatalf("got %d requests, want %d (1 start + %d set_rate/status pairs + 1 stop): %+v", len(got), wantCount, len(stages), got)
	}

	if got[0].Method != http.MethodPost || got[0].Path != "/api/workload/start" {
		t.Fatalf("request[0] = %+v, want POST /api/workload/start", got[0])
	}
	for i, stage := range stages {
		rateReq := got[1+2*i]
		if rateReq.Method != http.MethodPost || rateReq.Path != "/api/workload/rate" {
			t.Fatalf("request[%d] = %+v, want POST /api/workload/rate", 1+2*i, rateReq)
		}
		var body struct {
			Rate float64 `json:"rate"`
		}
		if err := json.Unmarshal([]byte(rateReq.Body), &body); err != nil {
			t.Fatalf("request[%d]: decode body %q: %v", 1+2*i, rateReq.Body, err)
		}
		if body.Rate != stage.Rate {
			t.Fatalf("request[%d] rate = %v, want %v", 1+2*i, body.Rate, stage.Rate)
		}

		statusReq := got[2+2*i]
		if statusReq.Method != http.MethodGet || statusReq.Path != "/api/workload/status" {
			t.Fatalf("request[%d] = %+v, want GET /api/workload/status", 2+2*i, statusReq)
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

	results, err := runProfile(context.Background(), srv.Client(), srv.URL, stages)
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
	if len(results) != 0 {
		t.Fatalf("got %d stage results, want 0 (start never succeeded, so no stage ever ran)", len(results))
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

	results, err := runProfile(context.Background(), srv.Client(), srv.URL, stages)
	if err == nil {
		t.Fatal("runProfile() error = nil, want non-nil")
	}
	var apiErr *apiError
	if !errors.As(err, &apiErr) {
		t.Fatalf("runProfile() error = %v, want it to wrap *apiError", err)
	}
	if len(results) != 0 {
		t.Fatalf("got %d stage results, want 0 (stage 1's set_rate failed before its wait/sample point)", len(results))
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

	type outcome struct {
		results []stageResult
		err     error
	}
	done := make(chan outcome, 1)
	start := time.Now()
	go func() {
		results, err := runProfile(ctx, srv.Client(), srv.URL, stages)
		done <- outcome{results: results, err: err}
	}()

	// Give runProfile a moment to get underway (at minimum issue start()),
	// then interrupt it. This deliberately does not assume set_rate() has
	// also been sent by the time cancel() fires -- under load, ctx could
	// just as well be canceled racing start() itself or the set_rate()
	// call, and every one of those points must still end in stop() being
	// attempted and a clean return, so the assertions below tolerate a
	// slower interrupt rather than requiring an exact request count.
	time.Sleep(50 * time.Millisecond)
	cancel()

	var got outcome
	select {
	case got = <-done:
		if got.err != nil {
			t.Fatalf("runProfile() error = %v, want nil after an interrupt", got.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("runProfile() did not return within 5s of ctx being canceled, want it to stop waiting and return promptly")
	}
	// The interrupt must not have been delayed by a status sample (review
	// finding, Story 5): stop() should follow within roughly the test's
	// own poll interval, not statusSampleTimeout's own 10s.
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("runProfile() took %v to return after an interrupt, want well under statusSampleTimeout -- an interrupted stage must skip its achieved-rate sample rather than delay stop()", elapsed)
	}

	// If the interrupted stage's set_rate reached the control-plane before
	// cancel() fired, it must still get a stageResult entry (CAP-5's own
	// "matching the stages actually executed") -- with a skipped
	// achieved-rate sample (AchievedRate left at 0, not sampled) per the
	// latency fix above.
	if len(got.results) > 0 {
		r := got.results[0]
		if r.ConfiguredRate != stages[0].Rate {
			t.Fatalf("results[0].ConfiguredRate = %v, want %v", r.ConfiguredRate, stages[0].Rate)
		}
		if r.StartTime.After(r.EndTime) {
			t.Fatalf("results[0] StartTime %v is after EndTime %v", r.StartTime, r.EndTime)
		}
		if r.AchievedRate != 0 {
			t.Fatalf("results[0].AchievedRate = %v, want 0 (an interrupted stage must skip its achieved-rate sample)", r.AchievedRate)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	reqs := *requests
	if len(reqs) == 0 || reqs[0].Path != "/api/workload/start" {
		t.Fatalf("requests = %+v, want the first request to be POST /api/workload/start", reqs)
	}
	if last := reqs[len(reqs)-1]; last.Path != "/api/workload/stop" {
		t.Fatalf("requests = %+v, want the last request to be POST /api/workload/stop (stop must still be attempted after an interrupt)", reqs)
	}
	for _, req := range reqs {
		if req.Path == "/api/workload/status" {
			t.Fatalf("requests = %+v, want no GET /api/workload/status call for an interrupted stage (it must skip sampling, not delay stop())", reqs)
		}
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

	_, err := runProfile(context.Background(), srv.Client(), srv.URL, stages)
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
	if len(got) != 4 {
		t.Fatalf("got %d requests, want exactly 4 (start, set_rate, status, stop): %+v", len(got), got)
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

	_, runErr := runProfile(context.Background(), srv.Client(), srv.URL, stages)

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

// TestDefaultResultsPath_FormatIsFilesystemSafe covers CAP-5's default
// --output naming (used when the flag is omitted): a UTC timestamp with no
// colons, so the name is safe on filesystems (e.g. Windows) that reject
// them.
func TestDefaultResultsPath_FormatIsFilesystemSafe(t *testing.T) {
	got := defaultResultsPath(time.Date(2026, 9, 21, 8, 2, 4, 0, time.UTC))
	want := "profile-result-20260921T080204Z.json"
	if got != want {
		t.Fatalf("defaultResultsPath() = %q, want %q", got, want)
	}
	if strings.Contains(got, ":") {
		t.Fatalf("defaultResultsPath() = %q, contains a colon (unsafe on some filesystems)", got)
	}
}

// TestRun_WritesResultsArtifactForSuccessfulProfile covers CAP-5's own
// success criterion end to end through run(): after a completed profile,
// the --output artifact names the profile file and, per stage, its
// configured-vs-achieved rate and a start time before its end time.
func TestRun_WritesResultsArtifactForSuccessfulProfile(t *testing.T) {
	srv, _, _ := newRecordingWorkloadServer(t, nil)
	defer srv.Close()

	dir := t.TempDir()
	profilePath := filepath.Join(dir, "profile.yaml")
	if err := os.WriteFile(profilePath, []byte("stages:\n  - rate: 10\n    duration: 1ms\n  - rate: 20\n    duration: 1ms\n"), 0o644); err != nil {
		t.Fatalf("write profile: %v", err)
	}
	outPath := filepath.Join(dir, "results.json")

	if err := run([]string{"--control-plane-addr", srv.URL, "--profile", profilePath, "--output", outPath}); err != nil {
		t.Fatalf("run() error = %v, want nil", err)
	}

	data, readErr := os.ReadFile(outPath)
	if readErr != nil {
		t.Fatalf("read results artifact %q: %v", outPath, readErr)
	}
	var result runResult
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatalf("decode results artifact: %v", err)
	}

	if len(result.ProfileFiles) != 1 || result.ProfileFiles[0] != profilePath {
		t.Fatalf("result.ProfileFiles = %v, want [%q]", result.ProfileFiles, profilePath)
	}
	wantRates := []float64{10, 20}
	if len(result.Stages) != len(wantRates) {
		t.Fatalf("got %d stage(s), want %d", len(result.Stages), len(wantRates))
	}
	for i, want := range wantRates {
		s := result.Stages[i]
		if s.ConfiguredRate != want {
			t.Fatalf("result.Stages[%d].ConfiguredRate = %v, want %v", i, s.ConfiguredRate, want)
		}
		if s.AchievedRate != 9.5 {
			t.Fatalf("result.Stages[%d].AchievedRate = %v, want 9.5 (from the fake status response)", i, s.AchievedRate)
		}
		if !s.StartTime.Before(s.EndTime) && !s.StartTime.Equal(s.EndTime) {
			t.Fatalf("result.Stages[%d] StartTime %v is after EndTime %v", i, s.StartTime, s.EndTime)
		}
	}
}

// TestRun_ResultsArtifactUsesDocumentedJSONKeys pins the artifact's own
// wire names. Every other test here decodes the file back into runResult
// -- the production struct -- so the tags sit on both sides of the round
// trip and a rename would keep them green while silently breaking every
// consumer written against README.md's documented schema (epic-7
// retrospective, finding A45). The artifact is CAP-5's deliverable for
// correlating a run against Metrics afterward, so its key names are the
// contract, not an implementation detail.
func TestRun_ResultsArtifactUsesDocumentedJSONKeys(t *testing.T) {
	srv, _, _ := newRecordingWorkloadServer(t, nil)
	defer srv.Close()

	dir := t.TempDir()
	profilePath := filepath.Join(dir, "profile.yaml")
	if err := os.WriteFile(profilePath, []byte("stages:\n  - rate: 10\n    duration: 1ms\n"), 0o644); err != nil {
		t.Fatalf("write profile: %v", err)
	}
	outPath := filepath.Join(dir, "results.json")

	if err := run([]string{"--control-plane-addr", srv.URL, "--profile", profilePath, "--output", outPath}); err != nil {
		t.Fatalf("run() error = %v, want nil", err)
	}

	data, readErr := os.ReadFile(outPath)
	if readErr != nil {
		t.Fatalf("read results artifact %q: %v", outPath, readErr)
	}

	var raw struct {
		ProfileFiles []string         `json:"profile_files"`
		Stages       []map[string]any `json:"stages"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("decode results artifact as a bare JSON object: %v", err)
	}
	if len(raw.ProfileFiles) != 1 {
		t.Fatalf("profile_files holds %d entry/entries, want 1 -- the documented key is \"profile_files\"", len(raw.ProfileFiles))
	}
	if len(raw.Stages) != 1 {
		t.Fatalf("stages holds %d entry/entries, want 1 -- the documented key is \"stages\"", len(raw.Stages))
	}

	// README.md documents these four per-stage keys literally; a reader of
	// the artifact has nothing else to go on.
	for _, key := range []string{"configured_rate", "achieved_rate", "start_time", "end_time"} {
		if _, ok := raw.Stages[0][key]; !ok {
			t.Errorf("stage has no %q key, want one -- the documented wire name changed", key)
		}
	}
	if got := raw.Stages[0]["configured_rate"]; got != 10.0 {
		t.Errorf("stage configured_rate = %v, want 10", got)
	}
	if got := raw.Stages[0]["achieved_rate"]; got != 9.5 {
		t.Errorf("stage achieved_rate = %v, want 9.5 (from the fake status response) -- a value of 0 here means getWorkloadAchievedRate no longer agrees with the status endpoint's wire name", got)
	}
}

// TestRun_WritesPartialResultsArtifactOnMidProfileFailure covers CAP-5's
// "matching the stages actually executed" success criterion for a run
// that does not complete: the second stage's set_rate fails, so the
// artifact must contain exactly the one stage that did complete, not a
// placeholder for the one that never did.
func TestRun_WritesPartialResultsArtifactOnMidProfileFailure(t *testing.T) {
	var mu sync.Mutex
	var rateCalls int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/workload/rate":
			mu.Lock()
			rateCalls++
			n := rateCalls
			mu.Unlock()
			if n == 2 {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"code":"test_failure","message":"synthetic failure for test"}}`))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"state":"running"}`))
		case "/api/workload/status":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"state":"running","target_rate":10,"achieved_rate":9.5}`))
		case "/api/workload/start", "/api/workload/stop":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"state":"running"}`))
		default:
			t.Errorf("unexpected request to undocumented path %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	profilePath := filepath.Join(dir, "profile.yaml")
	if err := os.WriteFile(profilePath, []byte("stages:\n  - rate: 10\n    duration: 1ms\n  - rate: 20\n    duration: 1ms\n"), 0o644); err != nil {
		t.Fatalf("write profile: %v", err)
	}
	outPath := filepath.Join(dir, "results.json")

	err := run([]string{"--control-plane-addr", srv.URL, "--profile", profilePath, "--output", outPath})
	if err == nil {
		t.Fatal("run() error = nil, want non-nil (stage 2's set_rate fails)")
	}

	data, readErr := os.ReadFile(outPath)
	if readErr != nil {
		t.Fatalf("read results artifact %q: %v", outPath, readErr)
	}
	var result runResult
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatalf("decode results artifact: %v", err)
	}
	if len(result.Stages) != 1 {
		t.Fatalf("got %d stage(s) in results artifact, want exactly 1 (only stage 1 completed before stage 2's set_rate failed)", len(result.Stages))
	}
	if result.Stages[0].ConfiguredRate != 10 {
		t.Fatalf("result.Stages[0].ConfiguredRate = %v, want 10", result.Stages[0].ConfiguredRate)
	}
}

// TestRun_NoResultsArtifactWrittenWhenStartFails covers
// writeResultsArtifact's own no-op case: a run that never gets past
// start() has no stages to correlate, so it must not write an empty,
// misleading artifact file at all.
func TestRun_NoResultsArtifactWrittenWhenStartFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":{"code":"test_failure","message":"synthetic failure for test"}}`))
	}))
	defer srv.Close()

	dir := t.TempDir()
	profilePath := filepath.Join(dir, "profile.yaml")
	if err := os.WriteFile(profilePath, []byte("stages:\n  - rate: 10\n    duration: 1ms\n"), 0o644); err != nil {
		t.Fatalf("write profile: %v", err)
	}
	outPath := filepath.Join(dir, "results.json")

	if err := run([]string{"--control-plane-addr", srv.URL, "--profile", profilePath, "--output", outPath}); err == nil {
		t.Fatal("run() error = nil, want non-nil when start() fails")
	}

	if _, statErr := os.Stat(outPath); !os.IsNotExist(statErr) {
		t.Fatalf("results artifact exists at %q, want none written when start() never succeeded", outPath)
	}
}

// TestRunProfile_TruncatedStartResponseBodyStillCallsStop covers a 2xx
// start() response whose body read fails (review finding, PR #2): the
// already-successful status code must still count as success, and the
// tail's guaranteed stop() call must still be reached -- previously a
// truncated-but-2xx response turned into a reported "start: read response
// body: ..." failure that returned before ever calling stop(), leaving the
// generator running with no stop attempted.
func TestRunProfile_TruncatedStartResponseBodyStillCallsStop(t *testing.T) {
	var mu sync.Mutex
	var stopCalled bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/workload/start":
			// A Content-Length that overstates the actual body causes the
			// client's body read to fail with io.ErrUnexpectedEOF even
			// though the status line/headers already reported success --
			// the exact "2xx but the body read fails" condition.
			w.Header().Set("Content-Length", "100")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"state":"running"}`))
		case "/api/workload/rate", "/api/workload/status":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"state":"running","achieved_rate":9.5}`))
		case "/api/workload/stop":
			mu.Lock()
			stopCalled = true
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"state":"stopped"}`))
		default:
			t.Errorf("unexpected request to undocumented path %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	stages := []parsedStage{{Rate: 10, Duration: 5 * time.Millisecond}}

	results, err := runProfile(context.Background(), srv.Client(), srv.URL, stages)
	if err != nil {
		t.Fatalf("runProfile() error = %v, want nil (a truncated-but-2xx start() response must not abort the run)", err)
	}
	if len(results) != 1 {
		t.Fatalf("got %d stage results, want 1", len(results))
	}

	mu.Lock()
	defer mu.Unlock()
	if !stopCalled {
		t.Fatal("stop() was never called -- a truncated start() response body must not skip the guaranteed stop() call")
	}
}

// TestRunProfile_InterruptDuringStatusSampleIsNotDelayed covers a
// SIGINT/SIGTERM (ctx cancellation) arriving while a per-stage achieved-rate
// sample is already in flight (review finding, PR #2): the sample's own
// context must be derived from ctx, not context.Background(), so the
// in-flight GET /api/workload/status call is aborted immediately rather
// than blocking runProfile from reaching stop() for up to
// statusSampleTimeout (10s). This targets a different window than
// TestRunProfile_InterruptedMidProfile: here the stage's wait has already
// completed normally, and the interrupt lands during the sample itself.
func TestRunProfile_InterruptDuringStatusSampleIsNotDelayed(t *testing.T) {
	var mu sync.Mutex
	var statusCalled bool
	statusHandlerEntered := make(chan struct{}, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/workload/start", "/api/workload/rate", "/api/workload/stop":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"state":"running"}`))
		case "/api/workload/status":
			mu.Lock()
			statusCalled = true
			mu.Unlock()
			select {
			case statusHandlerEntered <- struct{}{}:
			default:
			}
			// Hangs until the client cancels (proving cancellation, not a
			// timer, ended the wait) or a generous safety cap, simulating
			// an unresponsive control-plane during the sample -- the same
			// condition that would plausibly prompt an operator to
			// interrupt in the first place.
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"achieved_rate":1}`))
			}
		default:
			t.Errorf("unexpected request to undocumented path %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	stages := []parsedStage{{Rate: 10, Duration: 5 * time.Millisecond}}

	type outcome struct {
		results []stageResult
		err     error
	}
	done := make(chan outcome, 1)
	start := time.Now()
	go func() {
		results, err := runProfile(ctx, srv.Client(), srv.URL, stages)
		done <- outcome{results: results, err: err}
	}()

	select {
	case <-statusHandlerEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("status handler was never entered -- test setup did not reach the intended window")
	}
	cancel()

	var got outcome
	select {
	case got = <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("runProfile() did not return within 3s of ctx being canceled during an in-flight status sample")
	}
	if got.err != nil {
		t.Fatalf("runProfile() error = %v, want nil after an interrupt", got.err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("runProfile() took %v to return, want well under statusSampleTimeout (10s) -- an interrupt during an in-flight status sample must cancel it promptly, not block until the timeout", elapsed)
	}

	mu.Lock()
	defer mu.Unlock()
	if !statusCalled {
		t.Fatal("status handler was never called, want the test to actually exercise an in-flight sample")
	}
}

// TestRunProfile_FailedAchievedRateSampleDoesNotFailStage covers the
// best-effort GET /api/workload/status sample failing (a non-2xx status):
// the run must still succeed, the stage must still get a results-dump
// entry (with AchievedRate left at its zero value, not sampled), and the
// failure must be logged to stderr rather than silently dropped.
func TestRunProfile_FailedAchievedRateSampleDoesNotFailStage(t *testing.T) {
	srv, _, _ := newRecordingWorkloadServer(t, func(path string) int {
		if path == "/api/workload/status" {
			return http.StatusInternalServerError
		}
		return 0
	})
	defer srv.Close()

	stages := []parsedStage{{Rate: 10, Duration: 5 * time.Millisecond}}

	r, w, pipeErr := os.Pipe()
	if pipeErr != nil {
		t.Fatalf("create stderr pipe: %v", pipeErr)
	}
	origStderr := os.Stderr
	os.Stderr = w

	results, runErr := runProfile(context.Background(), srv.Client(), srv.URL, stages)

	os.Stderr = origStderr
	if err := w.Close(); err != nil {
		t.Fatalf("close stderr pipe writer: %v", err)
	}
	stderrOut, readErr := io.ReadAll(r)
	if readErr != nil {
		t.Fatalf("read captured stderr: %v", readErr)
	}

	if runErr != nil {
		t.Fatalf("runProfile() error = %v, want nil (a failed achieved-rate sample must not fail the run)", runErr)
	}
	if len(results) != 1 {
		t.Fatalf("got %d stage results, want exactly 1 (the stage must still get an entry despite the failed sample)", len(results))
	}
	if results[0].AchievedRate != 0 {
		t.Fatalf("results[0].AchievedRate = %v, want 0 (unsampled, since the status call failed)", results[0].AchievedRate)
	}
	if !strings.Contains(string(stderrOut), "failed to sample achieved rate") {
		t.Fatalf("stderr = %q, want it to log the failed achieved-rate sample", stderrOut)
	}
}

// TestRun_ResultsArtifactWriteFailureSurfacesAsRunError covers
// writeResultsArtifact's own failure path (an --output path whose parent
// directory doesn't exist) surfacing through run(): reported as an error,
// logged to stderr, and never silently swallowed.
func TestRun_ResultsArtifactWriteFailureSurfacesAsRunError(t *testing.T) {
	srv, _, _ := newRecordingWorkloadServer(t, nil)
	defer srv.Close()

	dir := t.TempDir()
	profilePath := filepath.Join(dir, "profile.yaml")
	if err := os.WriteFile(profilePath, []byte("stages:\n  - rate: 10\n    duration: 1ms\n"), 0o644); err != nil {
		t.Fatalf("write profile: %v", err)
	}
	outPath := filepath.Join(dir, "no-such-subdir", "results.json")

	r, w, pipeErr := os.Pipe()
	if pipeErr != nil {
		t.Fatalf("create stderr pipe: %v", pipeErr)
	}
	origStderr := os.Stderr
	os.Stderr = w

	err := run([]string{"--control-plane-addr", srv.URL, "--profile", profilePath, "--output", outPath})

	os.Stderr = origStderr
	if closeErr := w.Close(); closeErr != nil {
		t.Fatalf("close stderr pipe writer: %v", closeErr)
	}
	stderrOut, readErr := io.ReadAll(r)
	if readErr != nil {
		t.Fatalf("read captured stderr: %v", readErr)
	}

	if err == nil {
		t.Fatal("run() error = nil, want non-nil when the results artifact can't be written")
	}
	if !strings.Contains(string(stderrOut), "failed to write results artifact") {
		t.Fatalf("stderr = %q, want it to log the write failure", stderrOut)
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

// TestValidateProfile_HoldExpandsToSingleStage covers CAP-4's hold
// primitive: structurally and behaviorally identical to a raw {rate,
// duration} stage, expanding to exactly one parsedStage.
func TestValidateProfile_HoldExpandsToSingleStage(t *testing.T) {
	profile := Profile{Stages: []Stage{{Hold: &NamedStage{Rate: 42, Duration: "30s"}}}}

	got, err := validateProfile(profile)
	if err != nil {
		t.Fatalf("validateProfile() error = %v, want nil", err)
	}
	want := []parsedStage{{Rate: 42, Duration: 30 * time.Second, SourceEntry: 1}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("validateProfile() = %+v, want %+v", got, want)
	}
}

// TestValidateProfile_SpikeExpandsToSingleStage covers CAP-4's spike
// primitive: same shape and expansion as hold, distinct only in name.
func TestValidateProfile_SpikeExpandsToSingleStage(t *testing.T) {
	profile := Profile{Stages: []Stage{{Spike: &NamedStage{Rate: 500, Duration: "10s"}}}}

	got, err := validateProfile(profile)
	if err != nil {
		t.Fatalf("validateProfile() error = %v, want nil", err)
	}
	want := []parsedStage{{Rate: 500, Duration: 10 * time.Second, SourceEntry: 1}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("validateProfile() = %+v, want %+v", got, want)
	}
}

// TestValidateProfile_RampExpandsToEvenlySpacedSteps covers CAP-4's ramp
// primitive with its default step count: rampDefaultSteps sub-stages,
// each of equal duration (dur/steps), linearly interpolating from "from"
// (exactly, on the first sub-stage) to "to" (exactly, on the last), with
// the sub-stages' durations summing to exactly the ramp's own total
// duration.
func TestValidateProfile_RampExpandsToEvenlySpacedSteps(t *testing.T) {
	profile := Profile{Stages: []Stage{{Ramp: &RampStage{From: 10, To: 100, Duration: "10s"}}}}

	got, err := validateProfile(profile)
	if err != nil {
		t.Fatalf("validateProfile() error = %v, want nil", err)
	}
	if len(got) != rampDefaultSteps {
		t.Fatalf("got %d sub-stages, want rampDefaultSteps (%d)", len(got), rampDefaultSteps)
	}
	if got[0].Rate != 10 {
		t.Fatalf("got[0].Rate = %v, want 10 (the ramp's own \"from\")", got[0].Rate)
	}
	if got[len(got)-1].Rate != 100 {
		t.Fatalf("got[%d].Rate = %v, want 100 (the ramp's own \"to\")", len(got)-1, got[len(got)-1].Rate)
	}
	var total time.Duration
	for i, s := range got {
		total += s.Duration
		if i > 0 && got[i-1].Rate > s.Rate {
			t.Fatalf("got[%d].Rate (%v) < got[%d].Rate (%v), want a monotonically non-decreasing ramp from 10 to 100", i-1, got[i-1].Rate, i, s.Rate)
		}
	}
	if total != 10*time.Second {
		t.Fatalf("sub-stage durations sum to %v, want exactly the ramp's own 10s duration", total)
	}
}

// TestValidateProfile_RampWithExplicitSteps covers overriding the default
// step count via the ramp's own optional "steps" field.
func TestValidateProfile_RampWithExplicitSteps(t *testing.T) {
	profile := Profile{Stages: []Stage{{Ramp: &RampStage{From: 100, To: 400, Duration: "4s", Steps: 4}}}}

	got, err := validateProfile(profile)
	if err != nil {
		t.Fatalf("validateProfile() error = %v, want nil", err)
	}
	if len(got) != 4 {
		t.Fatalf("got %d sub-stages, want 4 (the ramp's own explicit \"steps\")", len(got))
	}
	wantRates := []float64{100, 200, 300, 400}
	for i, want := range wantRates {
		if got[i].Rate != want {
			t.Fatalf("got[%d].Rate = %v, want %v", i, got[i].Rate, want)
		}
		if got[i].Duration != time.Second {
			t.Fatalf("got[%d].Duration = %v, want 1s (4s / 4 steps)", i, got[i].Duration)
		}
	}
}

// TestValidateProfile_RampInvalid covers CAP-4's ramp-specific validation
// rules: from/to must be > 0, duration must parse to a value > 0, steps
// (when given) must be >= 2, and a duration too short to divide into the
// requested step count is rejected rather than silently producing
// zero-duration sub-stages.
func TestValidateProfile_RampInvalid(t *testing.T) {
	tests := []struct {
		name string
		ramp RampStage
	}{
		{"zero from", RampStage{From: 0, To: 100, Duration: "10s"}},
		{"negative from", RampStage{From: -5, To: 100, Duration: "10s"}},
		{"zero to", RampStage{From: 10, To: 0, Duration: "10s"}},
		{"negative to", RampStage{From: 10, To: -5, Duration: "10s"}},
		{"unparseable duration", RampStage{From: 10, To: 100, Duration: "not-a-duration"}},
		{"zero duration", RampStage{From: 10, To: 100, Duration: "0s"}},
		{"negative duration", RampStage{From: 10, To: 100, Duration: "-5s"}},
		{"steps too low", RampStage{From: 10, To: 100, Duration: "10s", Steps: 1}},
		{"duration too short for step count", RampStage{From: 10, To: 100, Duration: "5ns", Steps: 10}},
		{"steps above the cap", RampStage{From: 10, To: 100, Duration: "10h", Steps: maxRampSteps + 1}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			profile := Profile{Stages: []Stage{{Ramp: &tt.ramp}}}
			if _, err := validateProfile(profile); err == nil {
				t.Fatalf("validateProfile(%+v) error = nil, want non-nil", tt.ramp)
			}
		})
	}
}

// TestValidateProfile_HoldAndSpikeInvalid covers hold's and spike's shared
// validation (parseRateDuration): rate must be > 0 and duration must parse
// to a value > 0, for each of the two primitive names.
func TestValidateProfile_HoldAndSpikeInvalid(t *testing.T) {
	bad := []struct {
		name  string
		stage NamedStage
	}{
		{"zero rate", NamedStage{Rate: 0, Duration: "10s"}},
		{"negative rate", NamedStage{Rate: -5, Duration: "10s"}},
		{"unparseable duration", NamedStage{Rate: 10, Duration: "not-a-duration"}},
		{"zero duration", NamedStage{Rate: 10, Duration: "0s"}},
		{"negative duration", NamedStage{Rate: 10, Duration: "-5s"}},
	}

	for _, primitive := range []string{"hold", "spike"} {
		for _, tt := range bad {
			t.Run(primitive+"/"+tt.name, func(t *testing.T) {
				stage := tt.stage
				var s Stage
				if primitive == "hold" {
					s = Stage{Hold: &stage}
				} else {
					s = Stage{Spike: &stage}
				}
				if _, err := validateProfile(Profile{Stages: []Stage{s}}); err == nil {
					t.Fatalf("validateProfile(%s %+v) error = nil, want non-nil", primitive, tt.stage)
				}
			})
		}
	}
}

// TestValidateProfile_StageShapeRules covers CAP-4's "exactly one shape"
// invariant: an entry with none of raw/ramp/hold/spike set is invalid (an
// empty stage), and an entry mixing more than one shape (e.g. a raw rate
// alongside a ramp block) is also invalid, rather than silently picking
// one.
func TestValidateProfile_StageShapeRules(t *testing.T) {
	tests := []struct {
		name  string
		stage Stage
	}{
		{"no shape at all", Stage{}},
		{"raw and ramp both set", Stage{Rate: 10, Duration: "5s", Ramp: &RampStage{From: 10, To: 100, Duration: "10s"}}},
		{"hold and spike both set", Stage{Hold: &NamedStage{Rate: 10, Duration: "5s"}, Spike: &NamedStage{Rate: 100, Duration: "1s"}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			profile := Profile{Stages: []Stage{tt.stage}}
			if _, err := validateProfile(profile); err == nil {
				t.Fatalf("validateProfile(%+v) error = nil, want non-nil", tt.stage)
			}
		})
	}
}

// TestRun_CanonicalRampHoldRampScenarioMatchesHandWrittenStages covers
// CAP-4's own success criterion verbatim: "a profile expressed via
// ramp/hold/spike primitives resolves to the identical underlying stage
// sequence an equivalent hand-written raw array would, demonstrated on a
// canonical ramp-up -> hold -> ramp-down scenario." Two profile files --
// one using ramp/hold primitives, one hand-written as raw stages -- must
// produce the exact same sequence of set_rate calls end to end through
// run().
func TestRun_CanonicalRampHoldRampScenarioMatchesHandWrittenStages(t *testing.T) {
	primitiveYAML := `stages:
  - ramp:
      from: 10
      to: 100
      duration: 4ms
      steps: 4
  - hold:
      rate: 100
      duration: 2ms
  - ramp:
      from: 100
      to: 10
      duration: 4ms
      steps: 4
`
	handWrittenYAML := `stages:
  - rate: 10
    duration: 1ms
  - rate: 40
    duration: 1ms
  - rate: 70
    duration: 1ms
  - rate: 100
    duration: 1ms
  - rate: 100
    duration: 2ms
  - rate: 100
    duration: 1ms
  - rate: 70
    duration: 1ms
  - rate: 40
    duration: 1ms
  - rate: 10
    duration: 1ms
`

	runAndCollectRates := func(t *testing.T, yamlContent string) []float64 {
		t.Helper()
		srv, requests, mu := newRecordingWorkloadServer(t, nil)
		defer srv.Close()

		dir := t.TempDir()
		path := filepath.Join(dir, "profile.yaml")
		if err := os.WriteFile(path, []byte(yamlContent), 0o644); err != nil {
			t.Fatalf("write profile: %v", err)
		}
		outPath := filepath.Join(dir, "results.json")

		if err := run([]string{"--control-plane-addr", srv.URL, "--profile", path, "--output", outPath}); err != nil {
			t.Fatalf("run() error = %v, want nil", err)
		}

		mu.Lock()
		defer mu.Unlock()
		var rates []float64
		for _, req := range *requests {
			if req.Path != "/api/workload/rate" {
				continue
			}
			var body struct {
				Rate float64 `json:"rate"`
			}
			if err := json.Unmarshal([]byte(req.Body), &body); err != nil {
				t.Fatalf("decode body %q: %v", req.Body, err)
			}
			rates = append(rates, body.Rate)
		}
		return rates
	}

	// The parsed stage sequences themselves (rate AND duration) must match,
	// not just the rates sent -- a wrong duration split in ramp expansion
	// would otherwise pass unnoticed (review finding, Story 6).
	parseStages := func(t *testing.T, yamlContent string) []parsedStage {
		t.Helper()
		path := filepath.Join(t.TempDir(), "profile.yaml")
		if err := os.WriteFile(path, []byte(yamlContent), 0o644); err != nil {
			t.Fatalf("write profile: %v", err)
		}
		profile, err := loadProfile(path)
		if err != nil {
			t.Fatalf("loadProfile() error = %v", err)
		}
		stages, err := validateProfile(profile)
		if err != nil {
			t.Fatalf("validateProfile() error = %v", err)
		}
		return stages
	}
	// Compared on rate and duration only, which is what CAP-4's equivalence
	// claims. Since epic-7 retro A41, a parsedStage also records the profile
	// entry it came from, and that differs by construction: a ramp's four
	// sub-stages all name the one ramp entry, while the hand-written profile
	// spells them as four separate entries. Including that in the comparison
	// would assert the two profiles were written the same way, not that they
	// run the same way.
	rateDurations := func(stages []parsedStage) []parsedStage {
		out := make([]parsedStage, len(stages))
		for i, st := range stages {
			out[i] = parsedStage{Rate: st.Rate, Duration: st.Duration}
		}
		return out
	}
	if got, want := rateDurations(parseStages(t, primitiveYAML)), rateDurations(parseStages(t, handWrittenYAML)); !reflect.DeepEqual(got, want) {
		t.Fatalf("primitive-expressed profile parsed to %+v, want the identical stages (rate and duration) of the hand-written profile: %+v", got, want)
	}

	primitiveRates := runAndCollectRates(t, primitiveYAML)
	handWrittenRates := runAndCollectRates(t, handWrittenYAML)

	if !reflect.DeepEqual(primitiveRates, handWrittenRates) {
		t.Fatalf("primitive-expressed profile produced rates %v, want the identical sequence the hand-written raw profile produced: %v", primitiveRates, handWrittenRates)
	}
}

// TestLoadProfile_RejectsUnknownKeys covers strict YAML decoding: a
// misspelled key (here "step" for a ramp's optional "steps") must be
// rejected rather than silently ignored, which would quietly run a
// different schedule than the author wrote.
func TestLoadProfile_RejectsUnknownKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profile.yaml")
	content := "stages:\n  - ramp:\n      from: 5\n      to: 10\n      duration: 5s\n      step: 3\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write profile: %v", err)
	}
	if _, err := loadProfile(path); err == nil {
		t.Fatal("loadProfile() error = nil, want non-nil for an unknown key")
	}
}

// TestValidateProfile_RampEndpointsAreExact covers the documented
// guarantee that a ramp's first sub-stage is exactly "from" and its last
// exactly "to", including fractional endpoints where floating-point
// interpolation alone can land one ulp off.
func TestValidateProfile_RampEndpointsAreExact(t *testing.T) {
	for steps := 2; steps <= 21; steps++ {
		for _, to := range []float64{4.3, 0.7, 7.7, 12.9, 33.3} {
			got, err := validateProfile(Profile{Stages: []Stage{{Ramp: &RampStage{From: 1.1, To: to, Duration: "1h", Steps: steps}}}})
			if err != nil {
				t.Fatalf("steps=%d to=%v: validateProfile() error = %v", steps, to, err)
			}
			if got[0].Rate != 1.1 || got[len(got)-1].Rate != to {
				t.Fatalf("steps=%d to=%v: first/last rates = %v/%v, want exactly 1.1/%v", steps, to, got[0].Rate, got[len(got)-1].Rate, to)
			}
		}
	}
}

// TestRun_ProfileFilePositionCountsEntriesNotExpandedStages covers the
// "starts at overall stage N" error position: file A's single ramp entry
// expands to many stages, but the operator's frame of reference is file
// entries, so the second file must be reported as starting at overall
// stage 2, not at expanded stage 11.
func TestRun_ProfileFilePositionCountsEntriesNotExpandedStages(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected HTTP call to %s %s -- a malformed profile file must be caught before any HTTP call", r.Method, r.URL.Path)
	}))
	defer srv.Close()

	dir := t.TempDir()
	pathA := filepath.Join(dir, "a.yaml")
	pathB := filepath.Join(dir, "b.yaml")
	if err := os.WriteFile(pathA, []byte("stages:\n  - ramp:\n      from: 1\n      to: 10\n      duration: 1s\n"), 0o644); err != nil {
		t.Fatalf("write profile A: %v", err)
	}
	if err := os.WriteFile(pathB, []byte("stages:\n  - rate: -1\n    duration: 1ms\n"), 0o644); err != nil {
		t.Fatalf("write profile B: %v", err)
	}

	err := run([]string{"--control-plane-addr", srv.URL, "--profile", pathA, "--profile", pathB})
	if err == nil {
		t.Fatal("run() error = nil, want non-nil for a malformed second profile file")
	}
	if !strings.Contains(err.Error(), "overall stage 2)") {
		t.Fatalf("run() error = %q, want it to report the second file as starting at overall stage 2 (one entry in file A), not the expanded stage count", err.Error())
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

	outPath := filepath.Join(dir, "results.json")
	if err := run([]string{"--control-plane-addr", srv.URL, "--profile", pathA, "--profile", pathB, "--output", outPath}); err != nil {
		t.Fatalf("run() error = %v, want nil", err)
	}

	mu.Lock()
	defer mu.Unlock()
	got := *requests
	// 1 start + 3 set_rate/status pairs (2 from A, 1 from B) + 1 stop = 8 --
	// no restart between files.
	if len(got) != 8 {
		t.Fatalf("got %d requests, want 8 (1 start + 3 set_rate/status pairs + 1 stop): %+v", len(got), got)
	}
	if got[0].Path != "/api/workload/start" {
		t.Fatalf("request[0] = %+v, want POST /api/workload/start", got[0])
	}
	wantRates := []float64{10, 20, 30}
	for i, want := range wantRates {
		req := got[1+2*i]
		if req.Path != "/api/workload/rate" {
			t.Fatalf("request[%d] = %+v, want POST /api/workload/rate", 1+2*i, req)
		}
		var body struct {
			Rate float64 `json:"rate"`
		}
		if err := json.Unmarshal([]byte(req.Body), &body); err != nil {
			t.Fatalf("request[%d]: decode body %q: %v", 1+2*i, req.Body, err)
		}
		if body.Rate != want {
			t.Fatalf("request[%d] rate = %v, want %v (stages must run in file order: all of A's stages, then all of B's)", 1+2*i, body.Rate, want)
		}
		if statusReq := got[2+2*i]; statusReq.Path != "/api/workload/status" {
			t.Fatalf("request[%d] = %+v, want GET /api/workload/status", 2+2*i, statusReq)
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

	outPath := filepath.Join(dir, "results.json")
	if err := run([]string{"--control-plane-addr", srv.URL, "--profile", pathA, "--profile", pathB, "--profile", pathC, "--output", outPath}); err != nil {
		t.Fatalf("run() error = %v, want nil", err)
	}

	mu.Lock()
	defer mu.Unlock()
	got := *requests
	// 1 start + 4 set_rate/status pairs (1 from A, 2 from B, 1 from C) + 1
	// stop = 10.
	if len(got) != 10 {
		t.Fatalf("got %d requests, want 10 (1 start + 4 set_rate/status pairs + 1 stop): %+v", len(got), got)
	}
	wantRates := []float64{1, 2, 3, 4}
	for i, want := range wantRates {
		req := got[1+2*i]
		var body struct {
			Rate float64 `json:"rate"`
		}
		if err := json.Unmarshal([]byte(req.Body), &body); err != nil {
			t.Fatalf("request[%d]: decode body %q: %v", 1+2*i, req.Body, err)
		}
		if body.Rate != want {
			t.Fatalf("request[%d] rate = %v, want %v (stages must run in file order across all three files)", 1+2*i, body.Rate, want)
		}
		if statusReq := got[2+2*i]; statusReq.Path != "/api/workload/status" {
			t.Fatalf("request[%d] = %+v, want GET /api/workload/status", 2+2*i, statusReq)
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

// TestRunProfile_FilesEachStagesOwnAchievedRateSample closes epic-7 retro
// A47: per-stage attribution of the achieved-rate sample could not be
// verified by any test, because every fake answered every stage with the same
// constant (9.5). Filing stage N's sample under N-1, reusing the first
// sample for every stage, or sampling before the stage wait instead of after
// would all have shipped green.
//
// This fake answers each status call with a distinct value derived from the
// call's own position -- stage i's sample is i+1 -- and echoes back the rate
// it was last told, so the target_rate cross-check (A31) is exercised on its
// agreeing path too. Each stage's result must carry its own sample, and the
// source position A41 added must travel with it.
func TestRunProfile_FilesEachStagesOwnAchievedRateSample(t *testing.T) {
	var mu sync.Mutex
	statusCalls := 0
	lastRate := 0.0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/workload/rate":
			var req setRateRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode set_rate body: %v", err)
			}
			mu.Lock()
			lastRate = req.Rate
			mu.Unlock()
			_, _ = w.Write([]byte(`{"state":"running"}`))
		case "/api/workload/status":
			mu.Lock()
			statusCalls++
			sample, target := float64(statusCalls), lastRate
			mu.Unlock()
			_, _ = fmt.Fprintf(w, `{"state":"running","target_rate":%v,"achieved_rate":%v}`, target, sample)
		default:
			_, _ = w.Write([]byte(`{"state":"running"}`))
		}
	}))
	t.Cleanup(srv.Close)

	stages := []parsedStage{
		{Rate: 10, Duration: time.Millisecond, SourceFile: "a.yaml", SourceEntry: 1},
		{Rate: 20, Duration: time.Millisecond, SourceFile: "a.yaml", SourceEntry: 2},
		{Rate: 30, Duration: time.Millisecond, SourceFile: "b.yaml", SourceEntry: 1},
	}
	results, err := runProfile(context.Background(), srv.Client(), srv.URL, stages)
	if err != nil {
		t.Fatalf("runProfile() error = %v, want nil", err)
	}
	if len(results) != len(stages) {
		t.Fatalf("runProfile() returned %d results, want %d", len(results), len(stages))
	}

	for i, got := range results {
		if want := float64(i + 1); got.AchievedRate != want {
			t.Errorf("results[%d].AchievedRate = %v, want %v -- each stage must record the sample taken for that stage, in order", i, got.AchievedRate, want)
		}
		if got.ConfiguredRate != stages[i].Rate {
			t.Errorf("results[%d].ConfiguredRate = %v, want %v", i, got.ConfiguredRate, stages[i].Rate)
		}
		if got.SourceFile != stages[i].SourceFile || got.SourceEntry != stages[i].SourceEntry {
			t.Errorf("results[%d] origin = %q entry %d, want %q entry %d", i, got.SourceFile, got.SourceEntry, stages[i].SourceFile, stages[i].SourceEntry)
		}
	}
}

// TestWarnShortStages covers epic-7 retro A9/A48's two duration floors: a
// stage shorter than its own request interval fires nothing, and one shorter
// than the generator's wake period may never take effect. Both are warnings
// only -- a replayed trace is made of very short stages -- so what is pinned
// is that each floor is reported, that a comfortable stage is silent, and
// that the warning names where the stage came from.
func TestWarnShortStages(t *testing.T) {
	tests := []struct {
		name      string
		stage     parsedStage
		wantFires bool // "will fire no requests at all"
		wantWake  bool // "shorter than the generator's ... wake period"
	}{
		{
			name:      "comfortably above both floors",
			stage:     parsedStage{Rate: 100, Duration: time.Second, SourceFile: "p.yaml", SourceEntry: 1},
			wantFires: false,
			wantWake:  false,
		},
		{
			name:      "below one request interval",
			stage:     parsedStage{Rate: 1, Duration: 500 * time.Millisecond, SourceFile: "p.yaml", SourceEntry: 2},
			wantFires: true,
			wantWake:  false,
		},
		{
			name:      "below the wake period only",
			stage:     parsedStage{Rate: 1000, Duration: 50 * time.Millisecond, SourceFile: "p.yaml", SourceEntry: 3},
			wantFires: false,
			wantWake:  true,
		},
		{
			name:      "below both floors, as a default ramp's first sub-stage is",
			stage:     parsedStage{Rate: 1, Duration: time.Millisecond, SourceFile: "p.yaml", SourceEntry: 4},
			wantFires: true,
			wantWake:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out strings.Builder
			warnShortStages(&out, []parsedStage{tt.stage})
			got := out.String()

			if fires := strings.Contains(got, "will fire no requests at all"); fires != tt.wantFires {
				t.Errorf("interval-floor warning present = %v, want %v; output:\n%s", fires, tt.wantFires, got)
			}
			if wake := strings.Contains(got, "wake period"); wake != tt.wantWake {
				t.Errorf("wake-period warning present = %v, want %v; output:\n%s", wake, tt.wantWake, got)
			}
			if got != "" && !strings.Contains(got, tt.stage.origin()) {
				t.Errorf("warning does not name the stage's origin %q; output:\n%s", tt.stage.origin(), got)
			}
		})
	}
}

// TestWarnShortStages_ComposedFloor covers the third floor, which Story 10's
// trace replay measured (spec-autoscaler-readiness CAP-9, 2026-10-30) and
// which floor 1 alone misses: the pacer's epoch restarts on the pacing
// loop's next wake-up, not when SetRate lands, and until then the ticker is
// still running at the PREVIOUS rate's wake period -- so the first request
// of a stage is not due until 1/rate + wakePeriod(previous interval), and a
// stage that clears 1/rate by less than that fires zero requests anyway. In
// the retained run 2 of the 3 stages meeting this condition fired nothing
// while being above both documented floors, so before this warning existed
// nothing told the profile's author.
//
// Written against the ordered SEQUENCE, not a single stage: the previous
// stage's rate is the input, so a per-stage table (as TestWarnShortStages
// above uses) structurally cannot exercise it.
func TestWarnShortStages_ComposedFloor(t *testing.T) {
	const composed = "but not that plus"

	tests := []struct {
		name string
		// stages is the ordered sequence; the assertion is about the LAST one.
		stages       []parsedStage
		wantComposed bool
		wantFires    bool
	}{
		{
			// The exact shape the retained run caught: 12 req/s for 149ms
			// after a 1.1 req/s stage. 1/12 = 83ms clears floor 1, but the
			// previous stage's wake period is clamped to 100ms, so the
			// first request is not due until ~183ms -- past the end.
			// The setup stage is held 2s, comfortably above its own 909ms
			// interval, so the only warnings in the output belong to the
			// stage under test.
			name: "clears one interval but not the previous stage's wake period",
			stages: []parsedStage{
				{Rate: 1.1, Duration: 2 * time.Second, SourceFile: "p.yaml", SourceEntry: 1},
				{Rate: 12, Duration: 149 * time.Millisecond, SourceFile: "p.yaml", SourceEntry: 2},
			},
			wantComposed: true,
			wantFires:    false,
		},
		{
			// Same stage, but after a FAST stage: the previous wake period
			// is ~6.7ms, so 149ms clears 83ms + 6.7ms comfortably. This is
			// the case that proves the warning reads the previous rate
			// rather than always assuming the 100ms worst case.
			name: "the same stage after a fast stage is fine",
			stages: []parsedStage{
				{Rate: 150, Duration: 300 * time.Millisecond, SourceFile: "p.yaml", SourceEntry: 1},
				{Rate: 12, Duration: 149 * time.Millisecond, SourceFile: "p.yaml", SourceEntry: 2},
			},
			wantComposed: false,
			wantFires:    false,
		},
		{
			// Floor 1 already says this one fires nothing. Saying it twice
			// would bury the cases floor 1 misses, which is the whole
			// point of the third warning.
			name: "a stage below one interval is not warned about twice",
			stages: []parsedStage{
				{Rate: 100, Duration: 300 * time.Millisecond, SourceFile: "p.yaml", SourceEntry: 1},
				{Rate: 1, Duration: 500 * time.Millisecond, SourceFile: "p.yaml", SourceEntry: 2},
			},
			wantComposed: false,
			wantFires:    true,
		},
		{
			// The first stage has no predecessor in the profile, and
			// Generator.Start() does not reset the interval, so the rate in
			// effect before the run is unknown here. The worst case is
			// assumed and the warning has to say so.
			name: "the first stage assumes the worst case and says so",
			stages: []parsedStage{
				{Rate: 12, Duration: 149 * time.Millisecond, SourceFile: "p.yaml", SourceEntry: 1},
			},
			wantComposed: true,
			wantFires:    false,
		},
		{
			// Floor 2 already says this stage's rate may never take
			// effect and the preceding stage's may run instead, which is
			// the same pacer behaviour seen from the other side. Almost
			// every composed-floor stage on the retained trace is also
			// below the wake period, so warning here as well would print
			// a redundant line for each of them and bury the stages that
			// clear both documented floors -- the only ones this warning
			// exists to catch.
			name: "a stage below the wake period is not warned about twice either",
			stages: []parsedStage{
				{Rate: 1.1, Duration: 2 * time.Second, SourceFile: "p.yaml", SourceEntry: 1},
				{Rate: 140, Duration: 50 * time.Millisecond, SourceFile: "p.yaml", SourceEntry: 2},
			},
			wantComposed: false,
			wantFires:    false,
		},
		{
			name: "a comfortable stage after a slow one stays silent",
			stages: []parsedStage{
				{Rate: 1, Duration: 2 * time.Second, SourceFile: "p.yaml", SourceEntry: 1},
				{Rate: 100, Duration: time.Second, SourceFile: "p.yaml", SourceEntry: 2},
			},
			wantComposed: false,
			wantFires:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out strings.Builder
			warnShortStages(&out, tt.stages)
			got := out.String()
			last := tt.stages[len(tt.stages)-1]

			if has := strings.Contains(got, composed); has != tt.wantComposed {
				t.Errorf("composed-floor warning present = %v, want %v; output:\n%s", has, tt.wantComposed, got)
			}
			if fires := strings.Contains(got, "will fire no requests at all"); fires != tt.wantFires {
				t.Errorf("interval-floor warning present = %v, want %v; output:\n%s", fires, tt.wantFires, got)
			}
			if tt.wantComposed {
				if !strings.Contains(got, last.origin()) {
					t.Errorf("composed-floor warning does not name the stage's origin %q; output:\n%s", last.origin(), got)
				}
				// The warning has to name which wake period it used, or an
				// author cannot tell a measured predecessor from the
				// assumed worst case.
				wantUnknown := len(tt.stages) == 1
				if unknown := strings.Contains(got, "unknown to this runner"); unknown != wantUnknown {
					t.Errorf("worst-case wording present = %v, want %v; output:\n%s", unknown, wantUnknown, got)
				}
			}
		})
	}
}

// TestGeneratorWakePeriodFor pins the clamp against workloadgen's own
// minWakePeriod/maxWakePeriod. It is duplicated by value across the package
// boundary (this binary never imports control-plane internals), so nothing
// else would notice it drifting -- and the composed floor above is computed
// from it.
func TestGeneratorWakePeriodFor(t *testing.T) {
	tests := []struct {
		interval time.Duration
		want     time.Duration
	}{
		{interval: time.Second, want: 100 * time.Millisecond}, // clamped high
		{interval: 150 * time.Millisecond, want: 100 * time.Millisecond},
		{interval: 50 * time.Millisecond, want: 50 * time.Millisecond}, // inside
		{interval: 500 * time.Microsecond, want: time.Millisecond},     // clamped low
		{interval: 0, want: time.Millisecond},
	}
	for _, tt := range tests {
		if got := generatorWakePeriodFor(tt.interval); got != tt.want {
			t.Errorf("generatorWakePeriodFor(%v) = %v, want %v", tt.interval, got, tt.want)
		}
	}
	if generatorWakePeriod != 100*time.Millisecond || generatorMinWakePeriod != time.Millisecond {
		t.Errorf("the duplicated clamp bounds moved: [%v, %v], want [1ms, 100ms] (workloadgen's own)", generatorMinWakePeriod, generatorWakePeriod)
	}
}
