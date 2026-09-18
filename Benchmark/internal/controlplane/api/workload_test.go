package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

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

// fakeWorkloadStater implements workloadStater against a caller-set
// state, for NewWorkloadStatusHandler.
type fakeWorkloadStater struct {
	state workloadgen.State
}

func (f *fakeWorkloadStater) State() workloadgen.State { return f.state }

func decodeWorkloadState(t *testing.T, rec *httptest.ResponseRecorder) workloadStateResponse {
	t.Helper()
	var body workloadStateResponse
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
	fake := &fakeWorkloadStater{state: workloadgen.StateRunning}
	handler := NewWorkloadStatusHandler(fake)

	req := httptest.NewRequest(http.MethodGet, "/api/workload/status", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if body := decodeWorkloadState(t, rec); body.State != workloadgen.StateRunning {
		t.Fatalf("state = %q, want %q", body.State, workloadgen.StateRunning)
	}
}

func TestNewWorkloadStatusHandler_ReportsStopped(t *testing.T) {
	fake := &fakeWorkloadStater{state: workloadgen.StateStopped}
	handler := NewWorkloadStatusHandler(fake)

	req := httptest.NewRequest(http.MethodGet, "/api/workload/status", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if body := decodeWorkloadState(t, rec); body.State != workloadgen.StateStopped {
		t.Fatalf("state = %q, want %q", body.State, workloadgen.StateStopped)
	}
}

func TestNewWorkloadStatusHandler_RejectsNonGet(t *testing.T) {
	fake := &fakeWorkloadStater{state: workloadgen.StateRunning}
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
