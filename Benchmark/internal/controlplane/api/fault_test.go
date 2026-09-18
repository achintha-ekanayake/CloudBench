package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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
