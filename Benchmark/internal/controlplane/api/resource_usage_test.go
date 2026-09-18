package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"cloudbench/internal/controlplane/k8sclient"
)

// fakeResourceUsageQuerier implements resourceUsageQuerier against a
// caller-supplied function, so NewGetResourceUsageHandler's success/
// failure paths are testable without a live/reachable cluster or
// metrics-server.
type fakeResourceUsageQuerier struct {
	usageFunc func(ctx context.Context, service string) (k8sclient.ResourceUsage, error)
}

func (f *fakeResourceUsageQuerier) GetResourceUsage(ctx context.Context, service string) (k8sclient.ResourceUsage, error) {
	return f.usageFunc(ctx, service)
}

// TestNewGetResourceUsageHandler_ReturnsAllFourFields covers the "normal,
// 1 replica" I/O Matrix row: all 4 fields populated straight from the
// query result.
func TestNewGetResourceUsageHandler_ReturnsAllFourFields(t *testing.T) {
	want := k8sclient.ResourceUsage{CPUMillicores: 120, MemoryMiB: 64, ReplicasDesired: 1, ReplicasReady: 1}
	fake := &fakeResourceUsageQuerier{
		usageFunc: func(ctx context.Context, service string) (k8sclient.ResourceUsage, error) {
			if service != "catalog" {
				t.Fatalf("service = %q, want %q", service, "catalog")
			}
			return want, nil
		},
	}
	handler := NewGetResourceUsageHandler(func() (k8sclient.Metadata, bool) { return testTopology(), true }, fake)

	req := httptest.NewRequest(http.MethodGet, "/api/metrics/catalog/resources", nil)
	req.SetPathValue("service", "catalog")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q, want %q", ct, "application/json")
	}

	var got k8sclient.ResourceUsage
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got != want {
		t.Fatalf("ResourceUsage = %+v, want %+v", got, want)
	}
}

// TestNewGetResourceUsageHandler_ScaledReplicasReflectN covers the "scaled
// to N replicas" I/O Matrix row at the handler level: whatever
// GetResourceUsage returns for replicas/usage passes through unchanged.
func TestNewGetResourceUsageHandler_ScaledReplicasReflectN(t *testing.T) {
	want := k8sclient.ResourceUsage{CPUMillicores: 300, MemoryMiB: 192, ReplicasDesired: 3, ReplicasReady: 3}
	fake := &fakeResourceUsageQuerier{
		usageFunc: func(ctx context.Context, service string) (k8sclient.ResourceUsage, error) {
			return want, nil
		},
	}
	handler := NewGetResourceUsageHandler(func() (k8sclient.Metadata, bool) { return testTopology(), true }, fake)

	req := httptest.NewRequest(http.MethodGet, "/api/metrics/catalog/resources", nil)
	req.SetPathValue("service", "catalog")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	var got k8sclient.ResourceUsage
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got != want {
		t.Fatalf("ResourceUsage = %+v, want %+v", got, want)
	}
}

// TestNewGetResourceUsageHandler_ZeroSamplesReturnsZeroNotError covers the
// "metrics-server hasn't scraped yet" I/O Matrix row: a legitimately
// all-zero-usage ResourceUsage (real replica counts, zeroed CPU/memory)
// still renders as a 200, not an error.
func TestNewGetResourceUsageHandler_ZeroSamplesReturnsZeroNotError(t *testing.T) {
	want := k8sclient.ResourceUsage{ReplicasDesired: 1, ReplicasReady: 1}
	fake := &fakeResourceUsageQuerier{
		usageFunc: func(ctx context.Context, service string) (k8sclient.ResourceUsage, error) {
			return want, nil
		},
	}
	handler := NewGetResourceUsageHandler(func() (k8sclient.Metadata, bool) { return testTopology(), true }, fake)

	req := httptest.NewRequest(http.MethodGet, "/api/metrics/catalog/resources", nil)
	req.SetPathValue("service", "catalog")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	var got k8sclient.ResourceUsage
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got != want {
		t.Fatalf("ResourceUsage = %+v, want %+v", got, want)
	}
}

// TestNewGetResourceUsageHandler_UnknownServiceReturns404 covers the
// "unknown/datastore/control-plane target" I/O Matrix row: the same 404
// get_metrics already returns, reusing isDomainService unchanged.
func TestNewGetResourceUsageHandler_UnknownServiceReturns404(t *testing.T) {
	for _, tc := range []struct {
		name      string
		serviceID string
	}{
		{"unknown", "bogus"},
		{"datastore", "postgres-catalog"},
		{"control-plane", "control-plane"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeResourceUsageQuerier{
				usageFunc: func(ctx context.Context, service string) (k8sclient.ResourceUsage, error) {
					t.Fatalf("GetResourceUsage called for %q, want the 404 check to short-circuit before any query", tc.serviceID)
					return k8sclient.ResourceUsage{}, nil
				},
			}
			handler := NewGetResourceUsageHandler(func() (k8sclient.Metadata, bool) { return testTopology(), true }, fake)

			req := httptest.NewRequest(http.MethodGet, "/api/metrics/"+tc.serviceID+"/resources", nil)
			req.SetPathValue("service", tc.serviceID)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			assertUnknownMetricsTarget(t, rec)
		})
	}
}

// TestNewGetResourceUsageHandler_QueryFailureReturns502 covers both the
// "deployment missing entirely" and "metrics-server unreachable" I/O
// Matrix rows: a *k8sclient.LifecycleError returned by the querier (as
// k8sclient.GetResourceUsageWith itself produces for both cases) renders
// as a distinct 502 envelope, never conflated with the 404 "not a domain
// service" case.
func TestNewGetResourceUsageHandler_QueryFailureReturns502(t *testing.T) {
	fake := &fakeResourceUsageQuerier{
		usageFunc: func(ctx context.Context, service string) (k8sclient.ResourceUsage, error) {
			return k8sclient.ResourceUsage{}, k8sclient.NewResourceUsageQueryError(`deployment "catalog" not found`)
		},
	}
	handler := NewGetResourceUsageHandler(func() (k8sclient.Metadata, bool) { return testTopology(), true }, fake)

	req := httptest.NewRequest(http.MethodGet, "/api/metrics/catalog/resources", nil)
	req.SetPathValue("service", "catalog")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadGateway)
	}

	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Error.Code != "resource_usage_query_failed" {
		t.Fatalf("Error.Code = %q, want %q", body.Error.Code, "resource_usage_query_failed")
	}
}

// TestNewGetResourceUsageHandler_UnwrappedQuerierErrorStillReturns502 pins
// the fallback behavior for a resourceUsageQuerier that forgets to
// pre-wrap its failure in a *k8sclient.LifecycleError (retrospective
// Finding B, epic-4-retro-2026-09-18.md): the handler must still render
// the documented 502 "resource_usage_query_failed" envelope, not silently
// fall through to writeLifecycleError's generic 500 "internal_error".
func TestNewGetResourceUsageHandler_UnwrappedQuerierErrorStillReturns502(t *testing.T) {
	fake := &fakeResourceUsageQuerier{
		usageFunc: func(ctx context.Context, service string) (k8sclient.ResourceUsage, error) {
			return k8sclient.ResourceUsage{}, errors.New("dial tcp: connection refused")
		},
	}
	handler := NewGetResourceUsageHandler(func() (k8sclient.Metadata, bool) { return testTopology(), true }, fake)

	req := httptest.NewRequest(http.MethodGet, "/api/metrics/catalog/resources", nil)
	req.SetPathValue("service", "catalog")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d (a plain, unwrapped querier error must still render as 502)", rec.Code, http.StatusBadGateway)
	}

	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Error.Code != "resource_usage_query_failed" {
		t.Fatalf("Error.Code = %q, want %q", body.Error.Code, "resource_usage_query_failed")
	}
}

func TestNewGetResourceUsageHandler_RejectsNonGet(t *testing.T) {
	fake := &fakeResourceUsageQuerier{
		usageFunc: func(ctx context.Context, service string) (k8sclient.ResourceUsage, error) {
			t.Fatal("GetResourceUsage called for a non-GET request")
			return k8sclient.ResourceUsage{}, nil
		},
	}
	handler := NewGetResourceUsageHandler(func() (k8sclient.Metadata, bool) { return testTopology(), true }, fake)

	req := httptest.NewRequest(http.MethodPost, "/api/metrics/catalog/resources", nil)
	req.SetPathValue("service", "catalog")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}
}

func TestNewGetResourceUsageHandler_NotReadyYetReturns503(t *testing.T) {
	fake := &fakeResourceUsageQuerier{
		usageFunc: func(ctx context.Context, service string) (k8sclient.ResourceUsage, error) {
			t.Fatal("GetResourceUsage called before metadata is ready")
			return k8sclient.ResourceUsage{}, nil
		},
	}
	handler := NewGetResourceUsageHandler(func() (k8sclient.Metadata, bool) { return k8sclient.Metadata{}, false }, fake)

	req := httptest.NewRequest(http.MethodGet, "/api/metrics/catalog/resources", nil)
	req.SetPathValue("service", "catalog")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
}
