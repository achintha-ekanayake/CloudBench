package metricsmw

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

// newFakeMux returns a *http.ServeMux with one route ("GET /widgets/{id}")
// that responds with status, plus the probe/scrape routes every real domain
// service registers -- a stand-in for a real domain handler, exercising the
// same *http.ServeMux route-resolution path New relies on (Design Notes).
func newFakeMux(status int) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /widgets/{id}", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
	})
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.Handle("/metrics", Handler())
	return mux
}

// counterValue reads a single label combination's current Counter value.
func counterValue(t *testing.T, vec *prometheus.CounterVec, service, route string) float64 {
	t.Helper()
	var m dto.Metric
	if err := vec.WithLabelValues(service, route).Write(&m); err != nil {
		t.Fatalf("write counter metric: %v", err)
	}
	return m.GetCounter().GetValue()
}

// histogramSampleCount reads a single label combination's current Histogram
// observation count.
func histogramSampleCount(t *testing.T, vec *prometheus.HistogramVec, service, route string) uint64 {
	t.Helper()
	var m dto.Metric
	if err := vec.WithLabelValues(service, route).(prometheus.Metric).Write(&m); err != nil {
		t.Fatalf("write histogram metric: %v", err)
	}
	return m.GetHistogram().GetSampleCount()
}

func TestNew_2xxResponse(t *testing.T) {
	const service = "test-2xx"
	const route = "GET /widgets/{id}"

	mux := newFakeMux(http.StatusOK)
	handler := New(service)(mux)

	req := httptest.NewRequest(http.MethodGet, "/widgets/42", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if got := counterValue(t, requestsOffered, service, route); got != 1 {
		t.Errorf("requests_offered_total{%s,%s} = %v, want 1", service, route, got)
	}
	if got := counterValue(t, requestsServed, service, route); got != 1 {
		t.Errorf("requests_served_total{%s,%s} = %v, want 1", service, route, got)
	}
	if got := histogramSampleCount(t, requestDuration, service, route); got != 1 {
		t.Errorf("request_duration_seconds{%s,%s} sample count = %d, want 1", service, route, got)
	}
}

func TestNew_3xxResponse(t *testing.T) {
	const service = "test-3xx"
	const route = "GET /widgets/{id}"

	mux := newFakeMux(http.StatusFound)
	handler := New(service)(mux)

	req := httptest.NewRequest(http.MethodGet, "/widgets/42", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if got := counterValue(t, requestsOffered, service, route); got != 1 {
		t.Errorf("requests_offered_total{%s,%s} = %v, want 1", service, route, got)
	}
	if got := counterValue(t, requestsServed, service, route); got != 1 {
		t.Errorf("requests_served_total{%s,%s} = %v, want 1", service, route, got)
	}
}

func TestNew_5xxResponse(t *testing.T) {
	const service = "test-5xx"
	const route = "GET /widgets/{id}"

	mux := newFakeMux(http.StatusInternalServerError)
	handler := New(service)(mux)

	req := httptest.NewRequest(http.MethodGet, "/widgets/42", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
	if got := counterValue(t, requestsOffered, service, route); got != 1 {
		t.Errorf("requests_offered_total{%s,%s} = %v, want 1", service, route, got)
	}
	if got := counterValue(t, requestsServed, service, route); got != 0 {
		t.Errorf("requests_served_total{%s,%s} = %v, want 0 (5xx must not count as served)", service, route, got)
	}
	if got := histogramSampleCount(t, requestDuration, service, route); got != 1 {
		t.Errorf("request_duration_seconds{%s,%s} sample count = %d, want 1 (duration still observed)", service, route, got)
	}
}

func TestNew_UnmatchedRoute(t *testing.T) {
	const service = "test-unmatched"
	const route = "unmatched"

	mux := newFakeMux(http.StatusOK)
	handler := New(service)(mux)

	req := httptest.NewRequest(http.MethodGet, "/does-not-exist", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
	if got := counterValue(t, requestsOffered, service, route); got != 1 {
		t.Errorf("requests_offered_total{%s,%s} = %v, want 1", service, route, got)
	}
	if got := counterValue(t, requestsServed, service, route); got != 0 {
		t.Errorf("requests_served_total{%s,%s} = %v, want 0 (404 is not 2xx/3xx)", service, route, got)
	}
}

func TestNew_HealthzNotCounted(t *testing.T) {
	const service = "test-healthz"

	mux := newFakeMux(http.StatusOK)
	handler := New(service)(mux)

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if got := counterValue(t, requestsOffered, service, "/healthz"); got != 0 {
		t.Errorf("requests_offered_total{%s,/healthz} = %v, want 0", service, got)
	}
	if got := counterValue(t, requestsServed, service, "/healthz"); got != 0 {
		t.Errorf("requests_served_total{%s,/healthz} = %v, want 0", service, got)
	}
	if got := histogramSampleCount(t, requestDuration, service, "/healthz"); got != 0 {
		t.Errorf("request_duration_seconds{%s,/healthz} sample count = %d, want 0", service, got)
	}
}

func TestNew_ReadyzNotCounted(t *testing.T) {
	const service = "test-readyz"

	mux := newFakeMux(http.StatusOK)
	handler := New(service)(mux)

	req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if got := counterValue(t, requestsOffered, service, "/readyz"); got != 0 {
		t.Errorf("requests_offered_total{%s,/readyz} = %v, want 0", service, got)
	}
	if got := histogramSampleCount(t, requestDuration, service, "/readyz"); got != 0 {
		t.Errorf("request_duration_seconds{%s,/readyz} sample count = %d, want 0", service, got)
	}
}

func TestNew_MetricsNotCounted(t *testing.T) {
	const service = "test-metrics"

	mux := newFakeMux(http.StatusOK)
	handler := New(service)(mux)

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if got := counterValue(t, requestsOffered, service, "/metrics"); got != 0 {
		t.Errorf("requests_offered_total{%s,/metrics} = %v, want 0", service, got)
	}
	if got := histogramSampleCount(t, requestDuration, service, "/metrics"); got != 0 {
		t.Errorf("request_duration_seconds{%s,/metrics} sample count = %d, want 0", service, got)
	}
}

// TestResolveRoute_NonServeMuxFallsBackToUnknown proves the type-assertion
// fallback (Design Notes): a next handler that is not concretely a
// *http.ServeMux resolves to route "unknown" instead of panicking.
func TestResolveRoute_NonServeMuxFallsBackToUnknown(t *testing.T) {
	const service = "test-non-mux"
	const route = "unknown"

	plain := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	handler := New(service)(plain)

	req := httptest.NewRequest(http.MethodGet, "/anything", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if got := counterValue(t, requestsOffered, service, route); got != 1 {
		t.Errorf("requests_offered_total{%s,%s} = %v, want 1", service, route, got)
	}
}

// TestNew_PanicStillObservesDuration proves a panicking next still gets a
// duration observation (not a served increment) instead of silently losing
// the sample -- the panic itself still propagates to the caller.
func TestNew_PanicStillObservesDuration(t *testing.T) {
	const service = "test-panic"
	const route = "GET /widgets/{id}"

	mux := http.NewServeMux()
	mux.HandleFunc("GET /widgets/{id}", func(w http.ResponseWriter, r *http.Request) {
		panic("boom")
	})
	handler := New(service)(mux)

	req := httptest.NewRequest(http.MethodGet, "/widgets/42", nil)
	rec := httptest.NewRecorder()

	func() {
		defer func() {
			if v := recover(); v != "boom" {
				t.Fatalf("recover() = %v, want %q", v, "boom")
			}
		}()
		handler.ServeHTTP(rec, req)
	}()

	if got := counterValue(t, requestsOffered, service, route); got != 1 {
		t.Errorf("requests_offered_total{%s,%s} = %v, want 1", service, route, got)
	}
	if got := counterValue(t, requestsServed, service, route); got != 0 {
		t.Errorf("requests_served_total{%s,%s} = %v, want 0 (panic is not a served response)", service, route, got)
	}
	if got := histogramSampleCount(t, requestDuration, service, route); got != 1 {
		t.Errorf("request_duration_seconds{%s,%s} sample count = %d, want 1 (duration still observed despite panic)", service, route, got)
	}
}

// TestStatusRecorder_1xxDoesNotLatch proves an explicit 1xx informational
// WriteHeader call (e.g. 103 Early Hints) doesn't pin the recorded status,
// so the real final 2xx/3xx status is still counted as served.
func TestStatusRecorder_1xxDoesNotLatch(t *testing.T) {
	const service = "test-1xx"
	const route = "GET /widgets/{id}"

	mux := http.NewServeMux()
	mux.HandleFunc("GET /widgets/{id}", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusEarlyHints)
		w.WriteHeader(http.StatusOK)
	})
	handler := New(service)(mux)

	req := httptest.NewRequest(http.MethodGet, "/widgets/42", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if got := counterValue(t, requestsServed, service, route); got != 1 {
		t.Errorf("requests_served_total{%s,%s} = %v, want 1 (final 200 must count as served despite the preceding 103)", service, route, got)
	}
}

// TestHandler_ServesPrometheusExposition proves Handler() serves the
// Prometheus text-exposition format Prometheus itself scrapes.
func TestHandler_ServesPrometheusExposition(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()

	Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if rec.Body.Len() == 0 {
		t.Error("body is empty, want Prometheus text-exposition output")
	}
}
