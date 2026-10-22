package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"cloudbench/internal/controlplane/k8sclient"
	"cloudbench/internal/controlplane/workloadgen"
)

// fakeWorkloadStarter implements workloadStarter, counting calls without
// a real generator/network -- so NewStartWorkloadHandler is testable
// without workloadgen.Generator actually issuing any HTTP requests.
type fakeWorkloadStarter struct {
	calls int
}

func (f *fakeWorkloadStarter) Start() { f.calls++ }

// fakeWorkloadStopper is fakeWorkloadStarter's analogue for
// NewStopWorkloadHandler.
type fakeWorkloadStopper struct {
	calls int
}

func (f *fakeWorkloadStopper) Stop() { f.calls++ }

// fakeWorkloadStatusReporter implements workloadStatusReporter against
// caller-set state/rates, for NewWorkloadStatusHandler.
type fakeWorkloadStatusReporter struct {
	state        workloadgen.State
	targetRate   float64
	achievedRate float64
}

func (f *fakeWorkloadStatusReporter) Status() (workloadgen.State, float64, float64) {
	return f.state, f.targetRate, f.achievedRate
}

func decodeWorkloadState(t *testing.T, rec *httptest.ResponseRecorder) workloadStateResponse {
	t.Helper()
	var body workloadStateResponse
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	return body
}

func decodeWorkloadStatus(t *testing.T, rec *httptest.ResponseRecorder) workloadStatusResponse {
	t.Helper()
	var body workloadStatusResponse
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	return body
}

// -- NewStartWorkloadHandler --

// TestNewStartWorkloadHandler_StartsAndReturnsRunning covers the "start
// while stopped" I/O Matrix row, and, by calling the handler twice, the
// "start while already running" row too: the handler itself never
// branches on prior state -- it just forwards every call to Start() and
// renders the literal post-condition state -- so two calls must produce
// two Start() calls and running both times. (Idempotency itself -- that a
// second real Start() call spins up no second request loop -- is
// workloadgen.Generator's own guarantee, covered by
// TestGenerator_StartWhileRunningIsIdempotent.)
func TestNewStartWorkloadHandler_StartsAndReturnsRunning(t *testing.T) {
	fake := &fakeWorkloadStarter{}
	handler := NewStartWorkloadHandler(fake)

	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/workload/start", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("call %d: status = %d, want %d", i+1, rec.Code, http.StatusOK)
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
			t.Fatalf("call %d: Content-Type = %q, want %q", i+1, ct, "application/json")
		}
		if body := decodeWorkloadState(t, rec); body.State != workloadgen.StateRunning {
			t.Fatalf("call %d: state = %q, want %q", i+1, body.State, workloadgen.StateRunning)
		}
	}
	if fake.calls != 2 {
		t.Fatalf("Start() called %d times, want 2 (the handler forwards every call, it doesn't dedupe)", fake.calls)
	}
}

func TestNewStartWorkloadHandler_RejectsNonPost(t *testing.T) {
	fake := &fakeWorkloadStarter{}
	handler := NewStartWorkloadHandler(fake)

	req := httptest.NewRequest(http.MethodGet, "/api/workload/start", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}
	if allow := rec.Header().Get("Allow"); allow != http.MethodPost {
		t.Fatalf("Allow header = %q, want %q", allow, http.MethodPost)
	}
	if fake.calls != 0 {
		t.Fatalf("Start() called %d times, want 0 for a rejected method", fake.calls)
	}
}

// -- NewStopWorkloadHandler --

// TestNewStopWorkloadHandler_StopsAndReturnsStopped covers the "stop
// while running" I/O Matrix row (and, symmetrically with the start
// handler's test above, the "stop while already stopped" row too).
func TestNewStopWorkloadHandler_StopsAndReturnsStopped(t *testing.T) {
	fake := &fakeWorkloadStopper{}
	handler := NewStopWorkloadHandler(fake)

	req := httptest.NewRequest(http.MethodPost, "/api/workload/stop", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if fake.calls != 1 {
		t.Fatalf("Stop() called %d times, want 1", fake.calls)
	}
	if body := decodeWorkloadState(t, rec); body.State != workloadgen.StateStopped {
		t.Fatalf("state = %q, want %q", body.State, workloadgen.StateStopped)
	}
}

func TestNewStopWorkloadHandler_RejectsNonPost(t *testing.T) {
	fake := &fakeWorkloadStopper{}
	handler := NewStopWorkloadHandler(fake)

	req := httptest.NewRequest(http.MethodGet, "/api/workload/stop", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}
	if allow := rec.Header().Get("Allow"); allow != http.MethodPost {
		t.Fatalf("Allow header = %q, want %q", allow, http.MethodPost)
	}
	if fake.calls != 0 {
		t.Fatalf("Stop() called %d times, want 0 for a rejected method", fake.calls)
	}
}

// -- NewWorkloadStatusHandler --

// TestNewWorkloadStatusHandler_ReportsRunning and
// TestNewWorkloadStatusHandler_ReportsStopped together cover the "status
// query" I/O Matrix row for both real states: get_status() reports the
// generator's real current state, never a derived label.
func TestNewWorkloadStatusHandler_ReportsRunning(t *testing.T) {
	fake := &fakeWorkloadStatusReporter{state: workloadgen.StateRunning}
	handler := NewWorkloadStatusHandler(fake)

	req := httptest.NewRequest(http.MethodGet, "/api/workload/status", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if body := decodeWorkloadStatus(t, rec); body.State != workloadgen.StateRunning {
		t.Fatalf("state = %q, want %q", body.State, workloadgen.StateRunning)
	}
}

func TestNewWorkloadStatusHandler_ReportsStopped(t *testing.T) {
	fake := &fakeWorkloadStatusReporter{state: workloadgen.StateStopped}
	handler := NewWorkloadStatusHandler(fake)

	req := httptest.NewRequest(http.MethodGet, "/api/workload/status", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if body := decodeWorkloadStatus(t, rec); body.State != workloadgen.StateStopped {
		t.Fatalf("state = %q, want %q", body.State, workloadgen.StateStopped)
	}
}

// TestNewWorkloadStatusHandler_ReportsTargetAndAchievedRate covers CAP-3
// (spec-load-profile-driver SPEC.md): status() renders both rates
// alongside state, exactly as the underlying Generator reports them --
// the handler itself does no computation, just forwards both values.
func TestNewWorkloadStatusHandler_ReportsTargetAndAchievedRate(t *testing.T) {
	fake := &fakeWorkloadStatusReporter{state: workloadgen.StateRunning, targetRate: 100, achievedRate: 37.5}
	handler := NewWorkloadStatusHandler(fake)

	req := httptest.NewRequest(http.MethodGet, "/api/workload/status", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	body := decodeWorkloadStatus(t, rec)
	if body.TargetRate != 100 {
		t.Errorf("target_rate = %v, want 100", body.TargetRate)
	}
	if body.AchievedRate != 37.5 {
		t.Errorf("achieved_rate = %v, want 37.5", body.AchievedRate)
	}
}

// TestNewWorkloadStatusHandler_RendersDocumentedJSONKeys pins the wire
// names themselves, not just the values behind them: get_status()'s
// response is a published contract that cmd/profile-runner reads with its
// own separately-declared struct, and an unknown JSON field is not a
// decode error in Go. Every other test here decodes with
// workloadStatusResponse -- the production struct -- so the tag sits on
// both sides of the round trip and renaming it would keep them all green
// while cmd/profile-runner silently read 0 for every stage of every run
// (epic-7 retrospective, finding A45). Asserting against the raw body is
// what makes a rename fail here, where it is cheap to notice.
func TestNewWorkloadStatusHandler_RendersDocumentedJSONKeys(t *testing.T) {
	fake := &fakeWorkloadStatusReporter{state: workloadgen.StateRunning, targetRate: 100, achievedRate: 37.5}
	handler := NewWorkloadStatusHandler(fake)

	req := httptest.NewRequest(http.MethodGet, "/api/workload/status", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode response body as a bare JSON object: %v", err)
	}

	want := map[string]any{
		"state":         "running",
		"target_rate":   100.0,
		"achieved_rate": 37.5,
	}
	for key, wantValue := range want {
		got, ok := raw[key]
		if !ok {
			t.Errorf("response has no %q key, want one -- the documented wire name changed (keys present: %v)", key, sortedKeys(raw))
			continue
		}
		if got != wantValue {
			t.Errorf("response[%q] = %v, want %v", key, got, wantValue)
		}
	}
	if len(raw) != len(want) {
		t.Errorf("response has %d key(s) (%v), want exactly %d -- an added field is part of the contract too", len(raw), sortedKeys(raw), len(want))
	}
}

// sortedKeys returns m's keys in a stable order, so a failure message
// naming them reads the same on every run.
func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func TestNewWorkloadStatusHandler_RejectsNonGet(t *testing.T) {
	fake := &fakeWorkloadStatusReporter{state: workloadgen.StateRunning}
	handler := NewWorkloadStatusHandler(fake)

	req := httptest.NewRequest(http.MethodPost, "/api/workload/status", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}
	if allow := rec.Header().Get("Allow"); allow != http.MethodGet {
		t.Fatalf("Allow header = %q, want %q", allow, http.MethodGet)
	}
}

// -- NewSetRateHandler --

// fakeWorkloadRateSetter implements workloadRateSetter against a
// caller-supplied function, so NewSetRateHandler's success/failure paths
// are testable without a real generator.
type fakeWorkloadRateSetter struct {
	setRateFunc func(ratePerSecond float64) error
	calls       []float64
}

func (f *fakeWorkloadRateSetter) SetRate(ratePerSecond float64) error {
	f.calls = append(f.calls, ratePerSecond)
	return f.setRateFunc(ratePerSecond)
}

func decodeSetRateResponse(t *testing.T, rec *httptest.ResponseRecorder) setRateResponse {
	t.Helper()
	var body setRateResponse
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	return body
}

func decodeLifecycleErrorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	return body.Error.Code
}

// TestNewSetRateHandler_RunningAcceptsRateAndReturns200 covers the "set
// rate while running" I/O Matrix row: a rate forwarded to a setter that
// accepts it renders 200 {"state":"running","rate":<n>}.
func TestNewSetRateHandler_RunningAcceptsRateAndReturns200(t *testing.T) {
	fake := &fakeWorkloadRateSetter{setRateFunc: func(ratePerSecond float64) error { return nil }}
	handler := NewSetRateHandler(fake)

	req := httptest.NewRequest(http.MethodPost, "/api/workload/rate", strings.NewReader(`{"rate":50}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q, want %q", ct, "application/json")
	}
	body := decodeSetRateResponse(t, rec)
	if body.State != workloadgen.StateRunning {
		t.Fatalf("state = %q, want %q", body.State, workloadgen.StateRunning)
	}
	if body.Rate != 50 {
		t.Fatalf("rate = %v, want %v", body.Rate, 50.0)
	}
	if len(fake.calls) != 1 || fake.calls[0] != 50 {
		t.Fatalf("SetRate calls = %v, want [50]", fake.calls)
	}
}

// TestNewSetRateHandler_StoppedReturnsWorkloadNotRunning covers the "set
// rate while stopped" I/O Matrix row: the setter's workload_not_running
// error (workloadgen.Generator.SetRate's own real behavior while stopped)
// renders as AD-13's 400 envelope, distinct from the invalid-rate case.
func TestNewSetRateHandler_StoppedReturnsWorkloadNotRunning(t *testing.T) {
	fake := &fakeWorkloadRateSetter{
		setRateFunc: func(ratePerSecond float64) error { return k8sclient.NewWorkloadNotRunningError() },
	}
	handler := NewSetRateHandler(fake)

	req := httptest.NewRequest(http.MethodPost, "/api/workload/rate", strings.NewReader(`{"rate":50}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
	if code := decodeLifecycleErrorCode(t, rec); code != "workload_not_running" {
		t.Fatalf("Error.Code = %q, want %q", code, "workload_not_running")
	}
}

// TestNewSetRateHandler_NonPositiveRateReturnsInvalidRate covers the
// "rate <= 0" I/O Matrix row: a rate the setter rejects as invalid renders
// AD-13's 400 envelope with code invalid_rate, distinct from
// workload_not_running -- checked regardless of the fake's own state,
// mirroring SetRate's own validation-order contract.
func TestNewSetRateHandler_NonPositiveRateReturnsInvalidRate(t *testing.T) {
	for _, rate := range []float64{0, -10} {
		t.Run(fmt.Sprintf("rate=%v", rate), func(t *testing.T) {
			fake := &fakeWorkloadRateSetter{
				setRateFunc: func(ratePerSecond float64) error { return k8sclient.NewInvalidRateError(ratePerSecond) },
			}
			handler := NewSetRateHandler(fake)

			req := httptest.NewRequest(http.MethodPost, "/api/workload/rate", strings.NewReader(fmt.Sprintf(`{"rate":%v}`, rate)))
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
			}
			if code := decodeLifecycleErrorCode(t, rec); code != "invalid_rate" {
				t.Fatalf("Error.Code = %q, want %q", code, "invalid_rate")
			}
		})
	}
}

// TestNewSetRateHandler_VeryLargeRateIsForwardedUnchanged covers the "no
// upper bound" I/O Matrix row: a very large rate reaches the setter
// unmodified and, accepted, renders 200 -- the handler itself imposes no
// cap of its own.
func TestNewSetRateHandler_VeryLargeRateIsForwardedUnchanged(t *testing.T) {
	fake := &fakeWorkloadRateSetter{setRateFunc: func(ratePerSecond float64) error { return nil }}
	handler := NewSetRateHandler(fake)

	req := httptest.NewRequest(http.MethodPost, "/api/workload/rate", strings.NewReader(`{"rate":100000}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if len(fake.calls) != 1 || fake.calls[0] != 100000 {
		t.Fatalf("SetRate calls = %v, want [100000] (no artificial cap)", fake.calls)
	}
	if body := decodeSetRateResponse(t, rec); body.Rate != 100000 {
		t.Fatalf("rate = %v, want %v", body.Rate, 100000.0)
	}
}

// TestNewSetRateHandler_MalformedBodyReturnsInvalidRequestBody covers the
// "malformed request body" I/O Matrix row: non-JSON and a JSON body
// missing the rate field entirely both render AD-13's 400 envelope with
// code invalid_request_body, distinct from invalid_rate -- the body never
// parses far enough to reach SetRate at all, so the fake must never be
// called.
func TestNewSetRateHandler_MalformedBodyReturnsInvalidRequestBody(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
	}{
		{"non-JSON", "not json"},
		{"missing rate field", `{}`},
		{"empty body", ``},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeWorkloadRateSetter{
				setRateFunc: func(ratePerSecond float64) error {
					t.Fatalf("SetRate called with a malformed body %q, want the decode failure to short-circuit before any call", tc.body)
					return nil
				},
			}
			handler := NewSetRateHandler(fake)

			req := httptest.NewRequest(http.MethodPost, "/api/workload/rate", strings.NewReader(tc.body))
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d, body = %s", rec.Code, http.StatusBadRequest, rec.Body.String())
			}
			if code := decodeLifecycleErrorCode(t, rec); code != "invalid_request_body" {
				t.Fatalf("Error.Code = %q, want %q", code, "invalid_request_body")
			}
		})
	}
}

// TestNewSetRateHandler_TrailingDataAfterValidJSONReturnsInvalidRequestBody
// pins epic-5-retro-2026-09-18.md Finding I: json.Decoder.Decode only
// reads the first JSON value and, unlike json.Unmarshal, never rejects
// trailing input on its own -- {"rate":50}garbage would otherwise decode
// cleanly as rate=50, silently accepting a malformed body as if it were
// clean. The dec.More() check after a successful Decode closes that gap.
func TestNewSetRateHandler_TrailingDataAfterValidJSONReturnsInvalidRequestBody(t *testing.T) {
	fake := &fakeWorkloadRateSetter{
		setRateFunc: func(ratePerSecond float64) error {
			t.Fatalf("SetRate called with trailing garbage after the JSON value, want the trailing-data check to short-circuit before any call")
			return nil
		},
	}
	handler := NewSetRateHandler(fake)

	req := httptest.NewRequest(http.MethodPost, "/api/workload/rate", strings.NewReader(`{"rate":50}garbage trailing bytes`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d, body = %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
	if code := decodeLifecycleErrorCode(t, rec); code != "invalid_request_body" {
		t.Fatalf("Error.Code = %q, want %q", code, "invalid_request_body")
	}
}

func TestNewSetRateHandler_RejectsNonPost(t *testing.T) {
	fake := &fakeWorkloadRateSetter{
		setRateFunc: func(ratePerSecond float64) error {
			t.Fatal("SetRate called for a non-POST request")
			return nil
		},
	}
	handler := NewSetRateHandler(fake)

	req := httptest.NewRequest(http.MethodGet, "/api/workload/rate", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}
	if allow := rec.Header().Get("Allow"); allow != http.MethodPost {
		t.Fatalf("Allow header = %q, want %q", allow, http.MethodPost)
	}
	if len(fake.calls) != 0 {
		t.Fatalf("SetRate called %d times, want 0 for a rejected method", len(fake.calls))
	}
}

// TestNewSetRateHandler_UnwrappedSetterErrorStillRendersEnvelope pins the
// fallback behavior for a workloadRateSetter that forgets to pre-wrap its
// failure in a *k8sclient.LifecycleError (mirrors
// resource_usage_test.go's TestNewGetResourceUsageHandler_
// UnwrappedQuerierErrorStillReturns502, applied to this handler's own
// seam per the same Epic 4 retro Finding B pattern): the handler must
// still render a proper AD-13 JSON error envelope, not fall through to a
// bare/unstructured response.
func TestNewSetRateHandler_UnwrappedSetterErrorStillRendersEnvelope(t *testing.T) {
	fake := &fakeWorkloadRateSetter{
		setRateFunc: func(ratePerSecond float64) error { return errors.New("boom") },
	}
	handler := NewSetRateHandler(fake)

	req := httptest.NewRequest(http.MethodPost, "/api/workload/rate", strings.NewReader(`{"rate":50}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code < 400 {
		t.Fatalf("status = %d, want a 4xx/5xx (a plain, unwrapped setter error must still render as an error), body = %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q, want %q", ct, "application/json")
	}
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v, want a proper AD-13 JSON error envelope", err)
	}
	if body.Error.Code == "" {
		t.Fatalf("Error.Code = %q, want a non-empty code", body.Error.Code)
	}
}

// TestNewSetRateHandler_OversizedBodyReturnsInvalidRequestBody covers the
// request-body size cap: a body larger than setRateMaxBodyBytes must be
// rejected with AD-13's 400 invalid_request_body envelope rather than
// being read into memory in full -- this is the first handler in this
// package to decode a client-supplied body at all.
func TestNewSetRateHandler_OversizedBodyReturnsInvalidRequestBody(t *testing.T) {
	fake := &fakeWorkloadRateSetter{
		setRateFunc: func(ratePerSecond float64) error {
			t.Fatal("SetRate called with an oversized body, want the size cap to short-circuit before any call")
			return nil
		},
	}
	handler := NewSetRateHandler(fake)

	oversized := `{"rate":50,"padding":"` + strings.Repeat("x", setRateMaxBodyBytes+1) + `"}`
	req := httptest.NewRequest(http.MethodPost, "/api/workload/rate", strings.NewReader(oversized))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d, body = %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
	if code := decodeLifecycleErrorCode(t, rec); code != "invalid_request_body" {
		t.Fatalf("Error.Code = %q, want %q", code, "invalid_request_body")
	}
}
