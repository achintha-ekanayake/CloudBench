// Package metricsmw implements the shared RED-metrics HTTP middleware every
// domain service wires into its own net/http.ServeMux (AD-4): exactly three
// metrics, no per-service variation --
// cloudbench_requests_offered_total/cloudbench_requests_served_total
// (Counters) and cloudbench_request_duration_seconds (Histogram), all
// labeled "service"/"route". The control-plane's future Metrics port
// (Stories 4.2/4.3) reads these values from Prometheus, never by calling a
// domain service directly.
package metricsmw

import (
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// excludedRoutes never count as offered/served traffic: they are the
// service's own probe/scrape surface, not domain traffic, and counting them
// would also make /metrics measure its own scrapes.
//
// Only frontend's wiring routes these through New's HandlerFunc at all (it
// wraps its whole mux); catalog/checkout/orders register /healthz, /readyz,
// and /metrics as siblings on withProbes' own mux, outside the handler New
// wraps, so for those three services this map is never actually consulted
// for those paths -- output is identical either way (the routes are simply
// never seen by New), this just documents that the map isn't load-bearing
// for every caller.
var excludedRoutes = map[string]bool{
	"/healthz": true,
	"/readyz":  true,
	"/metrics": true,
}

var (
	requestsOffered = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "cloudbench_requests_offered_total",
		Help: "Total number of requests offered to a domain service, labeled by service and route.",
	}, []string{"service", "route"})

	requestsServed = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "cloudbench_requests_served_total",
		Help: "Total number of requests a domain service served successfully (2xx/3xx only), labeled by service and route.",
	}, []string{"service", "route"})

	requestDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name: "cloudbench_request_duration_seconds",
		Help: "Observed request duration in seconds for a domain service, labeled by service and route.",
		// Default bucket boundaries (5ms-10s range, AD-4/ARCHITECTURE-SPINE.md
		// 2026-09-16 note) -- sufficient resolution for this benchmark's
		// millisecond-scale SLOs, no custom tuning needed.
	}, []string{"service", "route"})
)

// New returns HTTP middleware that instruments next with this service's RED
// metrics under the literal service name (hardcoded per call site --
// AD-4/Epic 3 retro Finding D: no canonical-service-list package here).
//
// next must concretely be a *http.ServeMux for route labeling to resolve to
// the matched registered pattern (e.g. "GET /catalog/{id}") rather than
// falling back to "unknown" -- see resolveRoute's doc comment for why.
func New(service string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			route := resolveRoute(next, r)
			if excludedRoutes[route] {
				next.ServeHTTP(w, r)
				return
			}

			requestsOffered.WithLabelValues(service, route).Inc()

			start := time.Now()
			rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			// A panicking next must not skip duration accounting (this is a
			// benchmark tool -- a lost sample for a slow, crashing request
			// would bias latency measurement exactly when it matters most),
			// nor must it be miscounted as served: rec.status defaults to
			// 200 (matching net/http's implicit-200-on-first-Write), which
			// is wrong for a handler that panicked before writing anything.
			// recover() distinguishes the two cases and re-panics afterward
			// so the panic still propagates to net/http's own per-request
			// recover/log/close behavior.
			defer func() {
				requestDuration.WithLabelValues(service, route).Observe(time.Since(start).Seconds())
				if p := recover(); p != nil {
					panic(p)
				}
				if rec.status >= 200 && rec.status < 400 {
					requestsServed.WithLabelValues(service, route).Inc()
				}
			}()
			next.ServeHTTP(rec, r)
		})
	}
}

// Handler returns the promhttp handler a domain service registers at
// GET /metrics for Prometheus to scrape.
func Handler() http.Handler {
	return promhttp.Handler()
}

// resolveRoute resolves r's registered ServeMux pattern (e.g.
// "GET /catalog/{id}") without dispatching the request -- r.Pattern is only
// populated *inside* the wrapped handler's own dispatch, so a naive outer
// wrapper can't read it until after the response has already been written.
// Calling next.(*http.ServeMux).Handler(r) resolves the matched pattern up
// front instead, so "offered" increments at true request start with the
// correct label.
//
// Every domain handler wrapped by New is concretely a *http.ServeMux today.
// If that type assertion ever fails, this falls back to "unknown" rather
// than panicking. An unmatched route (404 within next) resolves to the
// empty pattern, which is reported as "unmatched" instead of the raw
// (unbounded-cardinality) request path.
//
// This means next's own routing runs twice per request (once here via
// Handler, once again inside next.ServeHTTP). That's deliberate, not an
// oversight: Handler's own doc says it "does not populate named path
// wildcards", so calling the *http.Handler it returns directly -- instead
// of next.ServeHTTP -- would silently break r.PathValue for wildcard routes
// like catalog's "/catalog/{id}". Do not "optimize" this into a single
// resolution without re-populating wildcards some other way.
func resolveRoute(next http.Handler, r *http.Request) string {
	mux, ok := next.(*http.ServeMux)
	if !ok {
		return "unknown"
	}
	_, pattern := mux.Handler(r)
	if pattern == "" {
		return "unmatched"
	}
	return pattern
}

// statusRecorder captures the status code a handler writes, defaulting to
// 200 to match net/http's own behavior when a handler never calls
// WriteHeader explicitly (an implicit 200 on the first Write).
type statusRecorder struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

// WriteHeader never latches on a 1xx informational status (e.g. an explicit
// 103 Early Hints): HTTP always follows a 1xx with exactly one final status,
// and latching on the first call would otherwise pin r.status at the
// provisional code forever, wrongly excluding a legitimate final 2xx/3xx
// from requestsServed.
func (r *statusRecorder) WriteHeader(status int) {
	if !r.wroteHeader && status >= 200 {
		r.status = status
		r.wroteHeader = true
	}
	r.ResponseWriter.WriteHeader(status)
}
