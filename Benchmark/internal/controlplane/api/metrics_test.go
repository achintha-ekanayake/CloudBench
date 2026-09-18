package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"cloudbench/internal/controlplane/k8sclient"
	"cloudbench/internal/controlplane/metricsquery"
)

// testTopology mirrors the full benchmark's four-domain-service/one-
// datastore shape closely enough to exercise every I/O Matrix row: four
// domain services (declaration order matters for list_services()) plus one
// datastore, which must never appear in list_services() or resolve in
// get_metrics().
func testTopology() k8sclient.Metadata {
	return k8sclient.Metadata{
		Services: []k8sclient.ServiceEntry{
			{Name: "frontend", SLO: &k8sclient.SLO{LatencyP99Ms: 200, ErrorRateMax: 0.01}, Resources: &k8sclient.Resources{CPUMillicores: 250, MemoryMiB: 128}},
			{Name: "catalog", SLO: &k8sclient.SLO{LatencyP99Ms: 100, ErrorRateMax: 0.01}, Resources: &k8sclient.Resources{CPUMillicores: 250, MemoryMiB: 128}},
			{Name: "checkout", SLO: &k8sclient.SLO{LatencyP99Ms: 150, ErrorRateMax: 0.01}, Resources: &k8sclient.Resources{CPUMillicores: 250, MemoryMiB: 128}},
			{Name: "orders", SLO: &k8sclient.SLO{LatencyP99Ms: 150, ErrorRateMax: 0.01}, Resources: &k8sclient.Resources{CPUMillicores: 250, MemoryMiB: 128}},
			{Name: "postgres-catalog", Kind: "datastore"},
		},
	}
}

// fakeMetricsQuerier implements metricsQuerier against a caller-supplied
// function, so NewGetMetricsHandler's success/failure paths are testable
// without a live/reachable Prometheus.
type fakeMetricsQuerier struct {
	metricsFunc func(ctx context.Context, service string) (metricsquery.Metrics, error)
}

func (f *fakeMetricsQuerier) Metrics(ctx context.Context, service string) (metricsquery.Metrics, error) {
	return f.metricsFunc(ctx, service)
}

// -- NewListServicesHandler --

// TestNewListServicesHandler_ReturnsDomainServicesInDeclarationOrder covers
// the "list services" I/O Matrix row: all 4 domain service names, in
// Metadata's own declared order, with no datastore name present.
func TestNewListServicesHandler_ReturnsDomainServicesInDeclarationOrder(t *testing.T) {
	handler := NewListServicesHandler(func() (k8sclient.Metadata, bool) { return testTopology(), true })

	req := httptest.NewRequest(http.MethodGet, "/api/metrics/services", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q, want %q", ct, "application/json")
	}

	var body struct {
		Services []string `json:"services"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	want := []string{"frontend", "catalog", "checkout", "orders"}
	if len(body.Services) != len(want) {
		t.Fatalf("services = %v, want %v", body.Services, want)
	}
	for i, name := range want {
		if body.Services[i] != name {
			t.Fatalf("services = %v, want %v", body.Services, want)
		}
	}
	for _, name := range body.Services {
		if name == "postgres-catalog" {
			t.Fatalf("services = %v, want no datastore name present", body.Services)
		}
	}
}

func TestNewListServicesHandler_RejectsNonGet(t *testing.T) {
	handler := NewListServicesHandler(func() (k8sclient.Metadata, bool) { return testTopology(), true })

	req := httptest.NewRequest(http.MethodPost, "/api/metrics/services", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}
}

func TestNewListServicesHandler_NotReadyYetReturns503(t *testing.T) {
	handler := NewListServicesHandler(func() (k8sclient.Metadata, bool) { return k8sclient.Metadata{}, false })

	req := httptest.NewRequest(http.MethodGet, "/api/metrics/services", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
}

// -- NewGetMetricsHandler --

// TestNewGetMetricsHandler_ReturnsRealValues covers the "get metrics,
// service has traffic" I/O Matrix row: all 6 fields populated from the
// query result, offered_rate/served_throughput independently valued (never
// forced equal).
func TestNewGetMetricsHandler_ReturnsRealValues(t *testing.T) {
	want := metricsquery.Metrics{
		P50Ms: 12.5, P95Ms: 45, P99Ms: 80,
		ErrorRate: 0.02, OfferedRate: 100, ServedThroughput: 98,
	}
	fake := &fakeMetricsQuerier{
		metricsFunc: func(ctx context.Context, service string) (metricsquery.Metrics, error) {
			if service != "catalog" {
				t.Fatalf("service = %q, want %q", service, "catalog")
			}
			return want, nil
		},
	}
	handler := NewGetMetricsHandler(func() (k8sclient.Metadata, bool) { return testTopology(), true }, fake)

	req := httptest.NewRequest(http.MethodGet, "/api/metrics/catalog", nil)
	req.SetPathValue("service", "catalog")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var got metricsquery.Metrics
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got != want {
		t.Fatalf("Metrics = %+v, want %+v", got, want)
	}
}

// TestNewGetMetricsHandler_NoTrafficReturnsZeroedFields covers the "get
// metrics, no traffic yet" I/O Matrix row: all 6 fields 0, not an error and
// not NaN/null. metricsquery.Client itself is responsible for the NaN->0
// mapping (metricsquery_test.go); this only checks the handler passes a
// legitimately-zeroed Metrics value through as a 200, not an error.
func TestNewGetMetricsHandler_NoTrafficReturnsZeroedFields(t *testing.T) {
	fake := &fakeMetricsQuerier{
		metricsFunc: func(ctx context.Context, service string) (metricsquery.Metrics, error) {
			return metricsquery.Metrics{}, nil
		},
	}
	handler := NewGetMetricsHandler(func() (k8sclient.Metadata, bool) { return testTopology(), true }, fake)

	req := httptest.NewRequest(http.MethodGet, "/api/metrics/catalog", nil)
	req.SetPathValue("service", "catalog")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}

	var got metricsquery.Metrics
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got != (metricsquery.Metrics{}) {
		t.Fatalf("Metrics = %+v, want all-zero fields", got)
	}
}

// TestNewGetMetricsHandler_UnknownServiceReturns404 covers the "unknown
// service_id" I/O Matrix row.
func TestNewGetMetricsHandler_UnknownServiceReturns404(t *testing.T) {
	fake := &fakeMetricsQuerier{
		metricsFunc: func(ctx context.Context, service string) (metricsquery.Metrics, error) {
			t.Fatal("metricsClient.Metrics called for an unknown service_id, want the 404 check to short-circuit before any query")
			return metricsquery.Metrics{}, nil
		},
	}
	handler := NewGetMetricsHandler(func() (k8sclient.Metadata, bool) { return testTopology(), true }, fake)

	req := httptest.NewRequest(http.MethodGet, "/api/metrics/bogus", nil)
	req.SetPathValue("service", "bogus")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	assertUnknownMetricsTarget(t, rec)
}

// TestNewGetMetricsHandler_DatastoreTargetReturns404 covers the "datastore
// target" I/O Matrix row -- the same 404 as an unknown service_id.
func TestNewGetMetricsHandler_DatastoreTargetReturns404(t *testing.T) {
	fake := &fakeMetricsQuerier{
		metricsFunc: func(ctx context.Context, service string) (metricsquery.Metrics, error) {
			t.Fatal("metricsClient.Metrics called for a datastore target, want the 404 check to short-circuit before any query")
			return metricsquery.Metrics{}, nil
		},
	}
	handler := NewGetMetricsHandler(func() (k8sclient.Metadata, bool) { return testTopology(), true }, fake)

	req := httptest.NewRequest(http.MethodGet, "/api/metrics/postgres-catalog", nil)
	req.SetPathValue("service", "postgres-catalog")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	assertUnknownMetricsTarget(t, rec)
}

// TestNewGetMetricsHandler_ControlPlaneTargetReturns404 covers the
// "control-plane target" I/O Matrix row: control-plane is never a
// Services[] entry at all, so it falls through the same "not found" check
// as an unknown id -- no special-casing.
func TestNewGetMetricsHandler_ControlPlaneTargetReturns404(t *testing.T) {
	fake := &fakeMetricsQuerier{
		metricsFunc: func(ctx context.Context, service string) (metricsquery.Metrics, error) {
			t.Fatal("metricsClient.Metrics called for control-plane, want the 404 check to short-circuit before any query")
			return metricsquery.Metrics{}, nil
		},
	}
	handler := NewGetMetricsHandler(func() (k8sclient.Metadata, bool) { return testTopology(), true }, fake)

	req := httptest.NewRequest(http.MethodGet, "/api/metrics/control-plane", nil)
	req.SetPathValue("service", "control-plane")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	assertUnknownMetricsTarget(t, rec)
}

// TestNewGetMetricsHandler_PrometheusFailureReturns502 covers the
// "Prometheus unreachable" I/O Matrix row: a distinct error envelope from
// the 404 "not a domain service" case.
func TestNewGetMetricsHandler_PrometheusFailureReturns502(t *testing.T) {
	fake := &fakeMetricsQuerier{
		metricsFunc: func(ctx context.Context, service string) (metricsquery.Metrics, error) {
			return metricsquery.Metrics{}, errors.New("dial tcp 10.0.0.1:9090: connect: connection refused")
		},
	}
	handler := NewGetMetricsHandler(func() (k8sclient.Metadata, bool) { return testTopology(), true }, fake)

	req := httptest.NewRequest(http.MethodGet, "/api/metrics/catalog", nil)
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
	if body.Error.Code != "metrics_query_failed" {
		t.Fatalf("Error.Code = %q, want %q", body.Error.Code, "metrics_query_failed")
	}
}

func TestNewGetMetricsHandler_RejectsNonGet(t *testing.T) {
	fake := &fakeMetricsQuerier{
		metricsFunc: func(ctx context.Context, service string) (metricsquery.Metrics, error) {
			t.Fatal("metricsClient.Metrics called for a non-GET request")
			return metricsquery.Metrics{}, nil
		},
	}
	handler := NewGetMetricsHandler(func() (k8sclient.Metadata, bool) { return testTopology(), true }, fake)

	req := httptest.NewRequest(http.MethodPost, "/api/metrics/catalog", nil)
	req.SetPathValue("service", "catalog")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}
}

func TestNewGetMetricsHandler_NotReadyYetReturns503(t *testing.T) {
	fake := &fakeMetricsQuerier{
		metricsFunc: func(ctx context.Context, service string) (metricsquery.Metrics, error) {
			t.Fatal("metricsClient.Metrics called before metadata is ready")
			return metricsquery.Metrics{}, nil
		},
	}
	handler := NewGetMetricsHandler(func() (k8sclient.Metadata, bool) { return k8sclient.Metadata{}, false }, fake)

	req := httptest.NewRequest(http.MethodGet, "/api/metrics/catalog", nil)
	req.SetPathValue("service", "catalog")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
}

// assertUnknownMetricsTarget checks rec against AD-13's 404 envelope with
// code "unknown_metrics_target" -- the shared assertion for the "unknown",
// "datastore", and "control-plane" I/O Matrix rows, which must all render
// identically per the spec's Always section.
func assertUnknownMetricsTarget(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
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
	if body.Error.Code != "unknown_metrics_target" {
		t.Fatalf("Error.Code = %q, want %q", body.Error.Code, "unknown_metrics_target")
	}
}
