package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cloudbench/internal/controlplane/faultinject"
	"cloudbench/internal/controlplane/k8sclient"
)

// fakeFaultInjector implements faultInjector against a caller-supplied
// function, so NewInjectFaultHandler's every I/O Matrix row is testable
// without a live/reachable cluster or fault-daemon.
type fakeFaultInjector struct {
	injectFunc func(ctx context.Context, target, faultType string) error
	calls      int
}

func (f *fakeFaultInjector) Inject(ctx context.Context, target, faultType string) error {
	f.calls++
	return f.injectFunc(ctx, target, faultType)
}

func metadataReady() (k8sclient.Metadata, bool) { return testTopology(), true }

func TestNewInjectFaultHandler_RejectsNonPost(t *testing.T) {
	fake := &fakeFaultInjector{injectFunc: func(ctx context.Context, target, faultType string) error { return nil }}
	handler := NewInjectFaultHandler(metadataReady, fake)

	req := httptest.NewRequest(http.MethodGet, "/api/fault/inject", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}
	if fake.calls != 0 {
		t.Fatalf("Inject() called %d times, want 0 for a rejected method", fake.calls)
	}
}

func TestNewInjectFaultHandler_MetadataNotReadyReturns503(t *testing.T) {
	fake := &fakeFaultInjector{injectFunc: func(ctx context.Context, target, faultType string) error { return nil }}
	handler := NewInjectFaultHandler(func() (k8sclient.Metadata, bool) { return k8sclient.Metadata{}, false }, fake)

	req := httptest.NewRequest(http.MethodPost, "/api/fault/inject", strings.NewReader(`{"target":"catalog","fault_type":"latency"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
	if fake.calls != 0 {
		t.Fatalf("Inject() called %d times, want 0 while metadata isn't ready", fake.calls)
	}
}

func TestNewInjectFaultHandler_RejectsInvalidJSON(t *testing.T) {
	fake := &fakeFaultInjector{injectFunc: func(ctx context.Context, target, faultType string) error { return nil }}
	handler := NewInjectFaultHandler(metadataReady, fake)

	req := httptest.NewRequest(http.MethodPost, "/api/fault/inject", strings.NewReader(`{not json`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	assertInvalidRequestBody(t, rec)
	if fake.calls != 0 {
		t.Fatalf("Inject() called %d times, want 0 for invalid JSON", fake.calls)
	}
}

func TestNewInjectFaultHandler_RejectsTrailingData(t *testing.T) {
	fake := &fakeFaultInjector{injectFunc: func(ctx context.Context, target, faultType string) error { return nil }}
	handler := NewInjectFaultHandler(metadataReady, fake)

	req := httptest.NewRequest(http.MethodPost, "/api/fault/inject", strings.NewReader(`{"target":"catalog","fault_type":"latency"}garbage`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	assertInvalidRequestBody(t, rec)
	if fake.calls != 0 {
		t.Fatalf("Inject() called %d times, want 0 for trailing data", fake.calls)
	}
}

func TestNewInjectFaultHandler_RejectsMissingFields(t *testing.T) {
	fake := &fakeFaultInjector{injectFunc: func(ctx context.Context, target, faultType string) error { return nil }}
	handler := NewInjectFaultHandler(metadataReady, fake)

	for _, body := range []string{`{"fault_type":"latency"}`, `{"target":"catalog"}`, `{}`} {
		req := httptest.NewRequest(http.MethodPost, "/api/fault/inject", strings.NewReader(body))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assertInvalidRequestBody(t, rec)
	}
	if fake.calls != 0 {
		t.Fatalf("Inject() called %d times, want 0 for missing fields", fake.calls)
	}
}

func assertInvalidRequestBody(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d, body = %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Error.Code != "invalid_request_body" {
		t.Fatalf("Error.Code = %q, want %q", body.Error.Code, "invalid_request_body")
	}
}

// TestNewInjectFaultHandler_UnsupportedFaultTypeReturns400 covers the I/O
// Matrix's "unsupported fault_type" row at the handler level: the handler
// forwards target/fault_type unvalidated (beyond non-empty) and renders
// whatever *k8sclient.LifecycleError the injector returns.
func TestNewInjectFaultHandler_UnsupportedFaultTypeReturns400(t *testing.T) {
	fake := &fakeFaultInjector{
		injectFunc: func(ctx context.Context, target, faultType string) error {
			return k8sclient.NewInvalidFaultTypeError(faultType)
		},
	}
	handler := NewInjectFaultHandler(metadataReady, fake)

	req := httptest.NewRequest(http.MethodPost, "/api/fault/inject", strings.NewReader(`{"target":"catalog","fault_type":"disk-fill"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Error.Code != "invalid_fault_type" {
		t.Fatalf("Error.Code = %q, want %q", body.Error.Code, "invalid_fault_type")
	}
}

// TestNewInjectFaultHandler_UnknownTargetReturns404 covers the I/O
// Matrix's "unknown/non-domain target" row.
func TestNewInjectFaultHandler_UnknownTargetReturns404(t *testing.T) {
	fake := &fakeFaultInjector{
		injectFunc: func(ctx context.Context, target, faultType string) error {
			return k8sclient.NewUnknownFaultTargetError(target)
		},
	}
	handler := NewInjectFaultHandler(metadataReady, fake)

	req := httptest.NewRequest(http.MethodPost, "/api/fault/inject", strings.NewReader(`{"target":"postgres-catalog","fault_type":"latency"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

// TestNewInjectFaultHandler_AlreadyActiveReturns409 covers the I/O
// Matrix's "already-active fault on target" row.
func TestNewInjectFaultHandler_AlreadyActiveReturns409(t *testing.T) {
	fake := &fakeFaultInjector{
		injectFunc: func(ctx context.Context, target, faultType string) error {
			return k8sclient.NewFaultAlreadyActiveError(target)
		},
	}
	handler := NewInjectFaultHandler(metadataReady, fake)

	req := httptest.NewRequest(http.MethodPost, "/api/fault/inject", strings.NewReader(`{"target":"catalog","fault_type":"abort"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusConflict)
	}
}

// TestNewInjectFaultHandler_PartialApplicationFailureReturns502 covers the
// I/O Matrix's "partial application failure" row.
func TestNewInjectFaultHandler_PartialApplicationFailureReturns502(t *testing.T) {
	fake := &fakeFaultInjector{
		injectFunc: func(ctx context.Context, target, faultType string) error {
			return k8sclient.NewFaultApplicationError("daemon on node-b unreachable")
		},
	}
	handler := NewInjectFaultHandler(metadataReady, fake)

	req := httptest.NewRequest(http.MethodPost, "/api/fault/inject", strings.NewReader(`{"target":"catalog","fault_type":"packet-loss"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadGateway)
	}
}

// TestNewInjectFaultHandler_UnwrapsNonLifecycleErrorAs500 covers Epic 4
// retro Finding B's established defensive pattern: an injector
// implementation/fake that forgets to return a *k8sclient.LifecycleError
// must still render a well-formed AD-13 envelope (500 internal_error),
// never a bare/broken response.
func TestNewInjectFaultHandler_UnwrapsNonLifecycleErrorAs500(t *testing.T) {
	fake := &fakeFaultInjector{
		injectFunc: func(ctx context.Context, target, faultType string) error {
			return errUnwrapped
		},
	}
	handler := NewInjectFaultHandler(metadataReady, fake)

	req := httptest.NewRequest(http.MethodPost, "/api/fault/inject", strings.NewReader(`{"target":"catalog","fault_type":"latency"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Error.Code != "internal_error" {
		t.Fatalf("Error.Code = %q, want %q", body.Error.Code, "internal_error")
	}
}

// TestNewInjectFaultHandler_SuccessReturns200 covers the happy path: the
// handler forwards target/fault_type unchanged and renders a 200 with both
// echoed back.
func TestNewInjectFaultHandler_SuccessReturns200(t *testing.T) {
	var gotTarget, gotFaultType string
	fake := &fakeFaultInjector{
		injectFunc: func(ctx context.Context, target, faultType string) error {
			gotTarget, gotFaultType = target, faultType
			return nil
		},
	}
	handler := NewInjectFaultHandler(metadataReady, fake)

	req := httptest.NewRequest(http.MethodPost, "/api/fault/inject", strings.NewReader(`{"target":"catalog","fault_type":"latency"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if gotTarget != "catalog" || gotFaultType != "latency" {
		t.Fatalf("Inject() called with (%q, %q), want (catalog, latency)", gotTarget, gotFaultType)
	}

	var body injectFaultResponse
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Target != "catalog" || body.FaultType != "latency" || body.Status != "injected" {
		t.Fatalf("response = %+v, want {Target:catalog FaultType:latency Status:injected}", body)
	}
}

var errUnwrapped = &plainError{"boom"}

type plainError struct{ msg string }

func (e *plainError) Error() string { return e.msg }

// fakeFaultClearer implements faultClearer against a caller-supplied
// function, so NewClearFaultHandler's every I/O Matrix row is testable
// without a live/reachable cluster or fault-daemon -- mirrors
// fakeFaultInjector immediately above.
type fakeFaultClearer struct {
	clearFunc func(ctx context.Context, target string) error
	calls     int
}

func (f *fakeFaultClearer) Clear(ctx context.Context, target string) error {
	f.calls++
	return f.clearFunc(ctx, target)
}

func TestNewClearFaultHandler_RejectsNonPost(t *testing.T) {
	fake := &fakeFaultClearer{clearFunc: func(ctx context.Context, target string) error { return nil }}
	handler := NewClearFaultHandler(metadataReady, fake)

	req := httptest.NewRequest(http.MethodGet, "/api/fault/clear", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}
	if fake.calls != 0 {
		t.Fatalf("Clear() called %d times, want 0 for a rejected method", fake.calls)
	}
}

func TestNewClearFaultHandler_MetadataNotReadyReturns503(t *testing.T) {
	fake := &fakeFaultClearer{clearFunc: func(ctx context.Context, target string) error { return nil }}
	handler := NewClearFaultHandler(func() (k8sclient.Metadata, bool) { return k8sclient.Metadata{}, false }, fake)

	req := httptest.NewRequest(http.MethodPost, "/api/fault/clear", strings.NewReader(`{"target":"catalog"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
	if fake.calls != 0 {
		t.Fatalf("Clear() called %d times, want 0 while metadata isn't ready", fake.calls)
	}
}

func TestNewClearFaultHandler_RejectsInvalidJSON(t *testing.T) {
	fake := &fakeFaultClearer{clearFunc: func(ctx context.Context, target string) error { return nil }}
	handler := NewClearFaultHandler(metadataReady, fake)

	req := httptest.NewRequest(http.MethodPost, "/api/fault/clear", strings.NewReader(`{not json`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	assertInvalidRequestBody(t, rec)
	if fake.calls != 0 {
		t.Fatalf("Clear() called %d times, want 0 for invalid JSON", fake.calls)
	}
}

func TestNewClearFaultHandler_RejectsTrailingData(t *testing.T) {
	fake := &fakeFaultClearer{clearFunc: func(ctx context.Context, target string) error { return nil }}
	handler := NewClearFaultHandler(metadataReady, fake)

	req := httptest.NewRequest(http.MethodPost, "/api/fault/clear", strings.NewReader(`{"target":"catalog"}garbage`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	assertInvalidRequestBody(t, rec)
	if fake.calls != 0 {
		t.Fatalf("Clear() called %d times, want 0 for trailing data", fake.calls)
	}
}

func TestNewClearFaultHandler_RejectsMissingTarget(t *testing.T) {
	fake := &fakeFaultClearer{clearFunc: func(ctx context.Context, target string) error { return nil }}
	handler := NewClearFaultHandler(metadataReady, fake)

	req := httptest.NewRequest(http.MethodPost, "/api/fault/clear", strings.NewReader(`{}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	assertInvalidRequestBody(t, rec)
	if fake.calls != 0 {
		t.Fatalf("Clear() called %d times, want 0 for a missing target field", fake.calls)
	}
}

// TestNewClearFaultHandler_OversizedBodyReturnsInvalidRequestBody mirrors
// TestNewSetRateHandler_OversizedBodyReturnsInvalidRequestBody's own
// pattern (workload_test.go) -- clearFaultMaxBodyBytes's own request-body
// size cap must reject an oversized body with AD-13's 400
// invalid_request_body envelope before ever calling clearer.Clear.
func TestNewClearFaultHandler_OversizedBodyReturnsInvalidRequestBody(t *testing.T) {
	fake := &fakeFaultClearer{
		clearFunc: func(ctx context.Context, target string) error {
			t.Fatal("Clear() called with an oversized body, want the size cap to short-circuit before any call")
			return nil
		},
	}
	handler := NewClearFaultHandler(metadataReady, fake)

	oversized := `{"target":"catalog","padding":"` + strings.Repeat("x", clearFaultMaxBodyBytes+1) + `"}`
	req := httptest.NewRequest(http.MethodPost, "/api/fault/clear", strings.NewReader(oversized))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	assertInvalidRequestBody(t, rec)
	if fake.calls != 0 {
		t.Fatalf("Clear() called %d times, want 0 for an oversized body", fake.calls)
	}
}

// TestNewClearFaultHandler_UnknownTargetReturns404 covers the I/O Matrix's
// "unknown/non-domain target" row.
func TestNewClearFaultHandler_UnknownTargetReturns404(t *testing.T) {
	fake := &fakeFaultClearer{
		clearFunc: func(ctx context.Context, target string) error {
			return k8sclient.NewUnknownFaultTargetError(target)
		},
	}
	handler := NewClearFaultHandler(metadataReady, fake)

	req := httptest.NewRequest(http.MethodPost, "/api/fault/clear", strings.NewReader(`{"target":"postgres-catalog"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

// TestNewClearFaultHandler_ReversalFailureReturns502 covers the I/O
// Matrix's "reversal fails on a pod that still exists" row.
func TestNewClearFaultHandler_ReversalFailureReturns502(t *testing.T) {
	fake := &fakeFaultClearer{
		clearFunc: func(ctx context.Context, target string) error {
			return k8sclient.NewFaultApplicationError("daemon on node-b unreachable")
		},
	}
	handler := NewClearFaultHandler(metadataReady, fake)

	req := httptest.NewRequest(http.MethodPost, "/api/fault/clear", strings.NewReader(`{"target":"catalog"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadGateway)
	}
}

// TestNewClearFaultHandler_UnwrapsNonLifecycleErrorAs500 mirrors
// TestNewInjectFaultHandler_UnwrapsNonLifecycleErrorAs500's own coverage of
// Epic 4 retro Finding B's established defensive pattern.
func TestNewClearFaultHandler_UnwrapsNonLifecycleErrorAs500(t *testing.T) {
	fake := &fakeFaultClearer{
		clearFunc: func(ctx context.Context, target string) error {
			return errUnwrapped
		},
	}
	handler := NewClearFaultHandler(metadataReady, fake)

	req := httptest.NewRequest(http.MethodPost, "/api/fault/clear", strings.NewReader(`{"target":"catalog"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Error.Code != "internal_error" {
		t.Fatalf("Error.Code = %q, want %q", body.Error.Code, "internal_error")
	}
}

// TestNewClearFaultHandler_SuccessReturns200 covers the happy path,
// including the "no active fault" no-op (clearer.Clear returns nil either
// way, per the spec's I/O Matrix) -- the handler forwards target unchanged
// and renders a 200 with it echoed back plus status:cleared.
func TestNewClearFaultHandler_SuccessReturns200(t *testing.T) {
	var gotTarget string
	fake := &fakeFaultClearer{
		clearFunc: func(ctx context.Context, target string) error {
			gotTarget = target
			return nil
		},
	}
	handler := NewClearFaultHandler(metadataReady, fake)

	req := httptest.NewRequest(http.MethodPost, "/api/fault/clear", strings.NewReader(`{"target":"catalog"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if gotTarget != "catalog" {
		t.Fatalf("Clear() called with %q, want %q", gotTarget, "catalog")
	}

	var body clearFaultResponse
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Target != "catalog" || body.Status != "cleared" {
		t.Fatalf("response = %+v, want {Target:catalog Status:cleared}", body)
	}
}

// fakeFaultStatuser implements faultStatuser against a caller-supplied
// function, so NewStatusFaultHandler's every I/O Matrix row is testable
// without a live/reachable cluster -- mirrors fakeFaultInjector/
// fakeFaultClearer's own shape.
type fakeFaultStatuser struct {
	statusFunc func(ctx context.Context, target string) (faultinject.FaultStatus, error)
	calls      int
}

func (f *fakeFaultStatuser) Status(ctx context.Context, target string) (faultinject.FaultStatus, error) {
	f.calls++
	return f.statusFunc(ctx, target)
}

func newStatusRequest(target string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/api/fault/"+target+"/status", nil)
	req.SetPathValue("target", target)
	return req
}

func TestNewStatusFaultHandler_RejectsNonGet(t *testing.T) {
	fake := &fakeFaultStatuser{statusFunc: func(ctx context.Context, target string) (faultinject.FaultStatus, error) {
		return faultinject.FaultStatus{}, nil
	}}
	handler := NewStatusFaultHandler(metadataReady, fake)

	req := httptest.NewRequest(http.MethodPost, "/api/fault/catalog/status", nil)
	req.SetPathValue("target", "catalog")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}
	if fake.calls != 0 {
		t.Fatalf("Status() called %d times, want 0 for a rejected method", fake.calls)
	}
}

func TestNewStatusFaultHandler_MetadataNotReadyReturns503(t *testing.T) {
	fake := &fakeFaultStatuser{statusFunc: func(ctx context.Context, target string) (faultinject.FaultStatus, error) {
		return faultinject.FaultStatus{}, nil
	}}
	handler := NewStatusFaultHandler(func() (k8sclient.Metadata, bool) { return k8sclient.Metadata{}, false }, fake)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, newStatusRequest("catalog"))

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
	if fake.calls != 0 {
		t.Fatalf("Status() called %d times, want 0 while metadata isn't ready", fake.calls)
	}
}

// TestNewStatusFaultHandler_UnknownTargetReturns404 covers the I/O Matrix's
// "unknown/non-domain target" row: the handler's own isDomainService check
// rejects it before ever calling statuser.Status.
func TestNewStatusFaultHandler_UnknownTargetReturns404(t *testing.T) {
	fake := &fakeFaultStatuser{statusFunc: func(ctx context.Context, target string) (faultinject.FaultStatus, error) {
		t.Fatal("Status() called for a non-domain target, want the 404 to short-circuit first")
		return faultinject.FaultStatus{}, nil
	}}
	handler := NewStatusFaultHandler(metadataReady, fake)

	for _, target := range []string{"postgres-catalog", "does-not-exist"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, newStatusRequest(target))

		if rec.Code != http.StatusNotFound {
			t.Fatalf("target %q: status = %d, want %d", target, rec.Code, http.StatusNotFound)
		}
		var body struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if body.Error.Code != "unknown_fault_target" {
			t.Fatalf("target %q: Error.Code = %q, want %q", target, body.Error.Code, "unknown_fault_target")
		}
	}
	if fake.calls != 0 {
		t.Fatalf("Status() called %d times, want 0 for unknown targets", fake.calls)
	}
}

// TestNewStatusFaultHandler_NoActiveFaultReturns200EmptyResult covers the
// I/O Matrix's "no active fault" row: fault_type "" and pod_names:[]
// (never null) with a 200, not an error.
func TestNewStatusFaultHandler_NoActiveFaultReturns200EmptyResult(t *testing.T) {
	fake := &fakeFaultStatuser{statusFunc: func(ctx context.Context, target string) (faultinject.FaultStatus, error) {
		return faultinject.FaultStatus{PodNames: []string{}}, nil
	}}
	handler := NewStatusFaultHandler(metadataReady, fake)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, newStatusRequest("catalog"))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	// pod_names must render as "[]", never "null" -- asserted against the
	// raw JSON, since decoding into []string can't distinguish the two.
	if strings.Contains(rec.Body.String(), `"pod_names":null`) {
		t.Fatalf("response body = %s, want pod_names to render as [] not null", rec.Body.String())
	}

	var body statusFaultResponse
	if err := json.NewDecoder(strings.NewReader(rec.Body.String())).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Target != "catalog" || body.FaultType != "" || len(body.PodNames) != 0 {
		t.Fatalf("response = %+v, want {Target:catalog FaultType:\"\" PodNames:[]}", body)
	}
}

// TestNewStatusFaultHandler_ActiveFaultReturns200WithFaultTypeAndPods covers
// the I/O Matrix's "fault active" row: the handler forwards target
// unchanged and echoes the statuser's own fault_type/pod_names.
func TestNewStatusFaultHandler_ActiveFaultReturns200WithFaultTypeAndPods(t *testing.T) {
	var gotTarget string
	fake := &fakeFaultStatuser{statusFunc: func(ctx context.Context, target string) (faultinject.FaultStatus, error) {
		gotTarget = target
		return faultinject.FaultStatus{FaultType: "latency", PodNames: []string{"catalog-abc"}}, nil
	}}
	handler := NewStatusFaultHandler(metadataReady, fake)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, newStatusRequest("catalog"))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if gotTarget != "catalog" {
		t.Fatalf("Status() called with %q, want %q", gotTarget, "catalog")
	}

	var body statusFaultResponse
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Target != "catalog" || body.FaultType != "latency" || len(body.PodNames) != 1 || body.PodNames[0] != "catalog-abc" {
		t.Fatalf("response = %+v, want {Target:catalog FaultType:latency PodNames:[catalog-abc]}", body)
	}
}

// TestNewStatusFaultHandler_ApplicationFailureReturns502 covers the I/O
// Matrix's "pod Get transient error" row at the handler level.
func TestNewStatusFaultHandler_ApplicationFailureReturns502(t *testing.T) {
	fake := &fakeFaultStatuser{statusFunc: func(ctx context.Context, target string) (faultinject.FaultStatus, error) {
		return faultinject.FaultStatus{}, k8sclient.NewFaultApplicationError("transient get error")
	}}
	handler := NewStatusFaultHandler(metadataReady, fake)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, newStatusRequest("catalog"))

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadGateway)
	}
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Error.Code != "fault_application_failed" {
		t.Fatalf("Error.Code = %q, want %q", body.Error.Code, "fault_application_failed")
	}
}

// TestNewStatusFaultHandler_UnwrapsNonLifecycleErrorAs500 mirrors
// TestNewInjectFaultHandler_UnwrapsNonLifecycleErrorAs500's own coverage of
// Epic 4 retro Finding B's established defensive pattern.
func TestNewStatusFaultHandler_UnwrapsNonLifecycleErrorAs500(t *testing.T) {
	fake := &fakeFaultStatuser{statusFunc: func(ctx context.Context, target string) (faultinject.FaultStatus, error) {
		return faultinject.FaultStatus{}, errUnwrapped
	}}
	handler := NewStatusFaultHandler(metadataReady, fake)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, newStatusRequest("catalog"))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Error.Code != "internal_error" {
		t.Fatalf("Error.Code = %q, want %q", body.Error.Code, "internal_error")
	}
}
