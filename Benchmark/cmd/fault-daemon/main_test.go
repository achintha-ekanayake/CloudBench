package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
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

// TestRun_RejectsMalformedLatencyDelay pins the ordering as much as the
// check: --latency-delay is validated before checkRequiredHostTools and
// before net.Listen, so a misconfigured daemon fails on the thing that is
// actually wrong and does so on any machine, with or without crictl/tc
// installed.
func TestRun_RejectsMalformedLatencyDelay(t *testing.T) {
	cases := []struct {
		name  string
		delay string
	}{
		{"not a duration", "garbage"},
		{"a bare number", "250"},
		{"negative", "-10ms"},
		// netem accepts `delay 0ms` as a legal no-op qdisc, so this one is
		// the dangerous case: it would report a fault applied while leaving
		// the request path untouched.
		{"zero", "0s"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := run([]string{"--addr", ":0", "--latency-delay", tc.delay})
			if err == nil {
				t.Fatalf("run(--latency-delay %q) error = nil, want a refusal", tc.delay)
			}
			if !strings.Contains(err.Error(), "--latency-delay") {
				t.Errorf("error = %q, want it to name the flag that is wrong", err.Error())
			}
			if !strings.Contains(err.Error(), tc.delay) {
				t.Errorf("error = %q, want it to quote the rejected value %q", err.Error(), tc.delay)
			}
		})
	}
}

// TestValidateLatencyDelay_AcceptsUsableDurations is the other direction:
// every spelling the chart can render has to get through, including the
// shipped placeholder and the ceiling the render-time guard allows.
func TestValidateLatencyDelay_AcceptsUsableDurations(t *testing.T) {
	for _, raw := range []string{defaultLatencyDelay, "1ms", "166ms", "250ms", "1s", "1500ms"} {
		if err := validateLatencyDelay(raw); err != nil {
			t.Errorf("validateLatencyDelay(%q) error = %v, want nil", raw, err)
		}
	}
}

// TestRun_RejectsSpellingsTcCannotRead covers the gap between Go's duration
// parser and iproute2's: every value here is a valid Go duration that `tc`
// itself rejects (ns, micro-seconds spelled with a mu) or that is too small
// to be detectable against the 4.75ms healthy p95 this benchmark measures.
// Without this check they reach `netem delay` and fail per-request, inside
// a fault window somebody is already measuring.
func TestRun_RejectsSpellingsTcCannotRead(t *testing.T) {
	for _, delay := range []string{"1000ns", "500\u00b5s", "500us", "1m", "1h", "1m30s"} {
		t.Run(delay, func(t *testing.T) {
			err := run([]string{"--addr", ":0", "--latency-delay", delay})
			if err == nil {
				t.Fatalf("run(--latency-delay %q) error = nil, want a refusal", delay)
			}
			if !strings.Contains(err.Error(), "spelling tc can read") {
				t.Errorf("error = %q, want it to explain which spellings tc accepts", err.Error())
			}
		})
	}
}

// TestDefaultLatencyDelay_MatchesTheChart ties the daemon's own default to
// the chart value, which is the only thing stopping the two drifting: the
// chart passes --latency-delay explicitly on every render, so a default
// raised past the bound templates/_fault.tpl enforces would pass `make
// verify` untouched and only show up on a daemon run by hand. Story 2
// replaces one measured value here; this test is what makes it one edit
// that cannot be half-done.
func TestDefaultLatencyDelay_MatchesTheChart(t *testing.T) {
	const valuesPath = "../../deploy/helm/cloudbench-benchmark/values.yaml"
	body, err := os.ReadFile(valuesPath)
	if err != nil {
		t.Fatalf("read %s: %v", valuesPath, err)
	}
	// A line scan rather than a YAML dependency: the one key is uniquely
	// named in this file, and the assertion is about two literals agreeing.
	var found string
	for _, line := range strings.Split(string(body), "\n") {
		trimmed := strings.TrimSpace(line)
		if after, ok := strings.CutPrefix(trimmed, "latencyDelay:"); ok {
			found = strings.Trim(strings.TrimSpace(after), `"'`)
			break
		}
	}
	if found == "" {
		t.Fatalf("%s carries no latencyDelay key; if it was renamed, this test and defaultLatencyDelay both need updating", valuesPath)
	}
	if found != defaultLatencyDelay {
		t.Errorf("chart faultDaemon.latencyDelay = %q, defaultLatencyDelay = %q -- the two must agree, or a daemon run by hand applies a magnitude no render ever bounded", found, defaultLatencyDelay)
	}
	if err := validateLatencyDelay(defaultLatencyDelay); err != nil {
		t.Errorf("defaultLatencyDelay = %q does not pass this daemon's own check: %v", defaultLatencyDelay, err)
	}
}

// TestRun_RejectsDelaysBelowTheFloor covers the hole the spelling rule does
// NOT close: a fractional millisecond is a legal ms spelling, so "0.5ms"
// parses, matches, and would reach tc as a delay nothing can measure --
// while inject() reports a fault active. An earlier version of this check
// claimed the spelling rule floored the value; it does not.
func TestRun_RejectsDelaysBelowTheFloor(t *testing.T) {
	for _, delay := range []string{"0.5ms", "0.001ms", "0.0001s"} {
		t.Run(delay, func(t *testing.T) {
			err := run([]string{"--addr", ":0", "--latency-delay", delay})
			if err == nil {
				t.Fatalf("run(--latency-delay %q) error = nil, want a refusal", delay)
			}
			if !strings.Contains(err.Error(), "below the 1ms floor") {
				t.Errorf("error = %q, want it to name the floor", err.Error())
			}
		})
	}
}
