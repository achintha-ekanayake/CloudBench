package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeResolver/fakeAction let newApplyHandler/newRevertHandler be tested
// without a real containerd socket, nsenter, tc, or iptables -- none of
// which are available (or safe to run unprivileged) in a normal test
// environment. This mirrors the rest of the codebase's established *Func
// seam convention (e.g. api/status.go's statusFunc).

// testToken is every test's own expected bearer token, unless a test is
// specifically exercising the missing/wrong-token 401 path.
const testToken = "test-token"

func fakeResolver(pid int, err error) pidResolverFunc {
	return func(ctx context.Context, criSocket, containerID string) (int, error) {
		return pid, err
	}
}

func fakeAction(err error) faultActionFunc {
	return func(ctx context.Context, pid int, faultType string) error {
		return err
	}
}

// recordingAction wraps fakeAction's shape but also records every call it
// received, so a test can assert the resolved pid/fault_type actually
// reached the action func.
type recordingAction struct {
	err   error
	calls []struct {
		pid       int
		faultType string
	}
}

func (r *recordingAction) fn() faultActionFunc {
	return func(ctx context.Context, pid int, faultType string) error {
		r.calls = append(r.calls, struct {
			pid       int
			faultType string
		}{pid, faultType})
		return r.err
	}
}

// doRequest issues a request carrying the correct bearer token (testToken)
// by default -- every test below except the auth-specific ones cares about
// behavior *past* the auth check, so they'd otherwise all uniformly (and
// uninterestingly) 401. doRequestRaw is the auth tests' own lower-level
// helper that controls the Authorization header directly.
func doRequest(t *testing.T, handler http.HandlerFunc, method, body string) *httptest.ResponseRecorder {
	t.Helper()
	return doRequestRaw(t, handler, method, body, "Bearer "+testToken)
}

func doRequestRaw(t *testing.T, handler http.HandlerFunc, method, body, authHeader string) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, "/apply", nil)
	} else {
		req = httptest.NewRequest(method, "/apply", strings.NewReader(body))
	}
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestApplyHandler_RejectsNonPost(t *testing.T) {
	handler := newApplyHandler("unix:///dev/null", testToken, fakeResolver(1, nil), fakeAction(nil))
	rec := doRequest(t, handler, http.MethodGet, "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}
}

// -- authentication (missing/wrong bearer token) --

// TestApplyHandler_RejectsMissingToken and TestApplyHandler_RejectsWrongToken
// cover the "no authentication at all" security fix: fault-daemon is
// privileged and hostPID, so an unauthenticated /apply must be rejected
// with 401 before resolve/action are ever called -- proven here by a
// resolver/action that fails the test outright if invoked.
func TestApplyHandler_RejectsMissingToken(t *testing.T) {
	failIfCalled := func(t *testing.T) (pidResolverFunc, faultActionFunc) {
		return func(ctx context.Context, criSocket, containerID string) (int, error) {
				t.Fatal("resolve called despite a missing bearer token")
				return 0, nil
			}, func(ctx context.Context, pid int, faultType string) error {
				t.Fatal("action called despite a missing bearer token")
				return nil
			}
	}
	resolve, action := failIfCalled(t)
	handler := newApplyHandler("unix:///dev/null", testToken, resolve, action)

	rec := doRequestRaw(t, handler, http.MethodPost, `{"container_id":"abc","fault_type":"latency"}`, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

func TestApplyHandler_RejectsWrongToken(t *testing.T) {
	failIfCalled := func(t *testing.T) (pidResolverFunc, faultActionFunc) {
		return func(ctx context.Context, criSocket, containerID string) (int, error) {
				t.Fatal("resolve called despite a wrong bearer token")
				return 0, nil
			}, func(ctx context.Context, pid int, faultType string) error {
				t.Fatal("action called despite a wrong bearer token")
				return nil
			}
	}
	resolve, action := failIfCalled(t)
	handler := newApplyHandler("unix:///dev/null", testToken, resolve, action)

	rec := doRequestRaw(t, handler, http.MethodPost, `{"container_id":"abc","fault_type":"latency"}`, "Bearer wrong-token")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

// TestApplyHandler_EmptyExpectedTokenAlwaysRejects covers authorized's own
// fail-closed guarantee: a misconfigured/unset FAULT_DAEMON_TOKEN
// (expected token == "") must never be treated as "no auth required".
func TestApplyHandler_EmptyExpectedTokenAlwaysRejects(t *testing.T) {
	handler := newApplyHandler("unix:///dev/null", "", fakeResolver(1, nil), fakeAction(nil))
	rec := doRequestRaw(t, handler, http.MethodPost, `{"container_id":"abc","fault_type":"latency"}`, "Bearer ")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

func TestApplyHandler_RejectsInvalidJSON(t *testing.T) {
	handler := newApplyHandler("unix:///dev/null", testToken, fakeResolver(1, nil), fakeAction(nil))
	rec := doRequest(t, handler, http.MethodPost, `{not json`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

func TestApplyHandler_RejectsTrailingData(t *testing.T) {
	handler := newApplyHandler("unix:///dev/null", testToken, fakeResolver(1, nil), fakeAction(nil))
	rec := doRequest(t, handler, http.MethodPost, `{"container_id":"abc","fault_type":"latency"}garbage`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

func TestApplyHandler_RejectsMissingContainerID(t *testing.T) {
	handler := newApplyHandler("unix:///dev/null", testToken, fakeResolver(1, nil), fakeAction(nil))
	rec := doRequest(t, handler, http.MethodPost, `{"fault_type":"latency"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

func TestApplyHandler_RejectsUnsupportedFaultType(t *testing.T) {
	handler := newApplyHandler("unix:///dev/null", testToken, fakeResolver(1, nil), fakeAction(nil))

	for _, ft := range []string{"cpu-stress", "disk-fill", ""} {
		rec := doRequest(t, handler, http.MethodPost, `{"container_id":"abc","fault_type":"`+ft+`"}`)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("fault_type=%q: status = %d, want %d", ft, rec.Code, http.StatusBadRequest)
		}
	}
}

func TestApplyHandler_ResolveFailureReturns500(t *testing.T) {
	handler := newApplyHandler("unix:///dev/null", testToken, fakeResolver(0, errors.New("crictl: not found")), fakeAction(nil))
	rec := doRequest(t, handler, http.MethodPost, `{"container_id":"abc","fault_type":"latency"}`)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

func TestApplyHandler_ActionFailureReturns500(t *testing.T) {
	handler := newApplyHandler("unix:///dev/null", testToken, fakeResolver(1234, nil), fakeAction(errors.New("tc: permission denied")))
	rec := doRequest(t, handler, http.MethodPost, `{"container_id":"abc","fault_type":"latency"}`)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

func TestApplyHandler_SuccessDispatchesResolvedPIDAndFaultType(t *testing.T) {
	rec2 := &recordingAction{}
	handler := newApplyHandler("unix:///dev/null", testToken, fakeResolver(4321, nil), rec2.fn())

	rec := doRequest(t, handler, http.MethodPost, `{"container_id":"abc123","fault_type":"packet-loss"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	var body struct {
		Status string `json:"status"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Status != "applied" {
		t.Fatalf("status field = %q, want %q", body.Status, "applied")
	}

	if len(rec2.calls) != 1 {
		t.Fatalf("action called %d times, want 1", len(rec2.calls))
	}
	if rec2.calls[0].pid != 4321 || rec2.calls[0].faultType != "packet-loss" {
		t.Fatalf("action called with %+v, want pid=4321 faultType=packet-loss", rec2.calls[0])
	}
}

func TestRevertHandler_SuccessReportsReverted(t *testing.T) {
	handler := newRevertHandler("unix:///dev/null", testToken, fakeResolver(1, nil), fakeAction(nil))
	rec := doRequest(t, handler, http.MethodPost, `{"container_id":"abc","fault_type":"abort"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	var body struct {
		Status string `json:"status"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Status != "reverted" {
		t.Fatalf("status field = %q, want %q", body.Status, "reverted")
	}
}

// -- run()/main.go's own flag handling --

func TestRun_RejectsTrailingArgs(t *testing.T) {
	err := run([]string{"--addr", ":0", "unexpected"})
	if err == nil {
		t.Fatal("run() error = nil, want an error for the trailing argument")
	}
}

func TestRun_InvalidAddr(t *testing.T) {
	err := run([]string{"--addr", "not-a-valid-addr"})
	if err == nil {
		t.Fatal("run() error = nil, want a listen error")
	}
}
