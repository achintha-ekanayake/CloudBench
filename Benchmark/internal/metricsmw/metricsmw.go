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
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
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
		// Bucket boundaries: the Prometheus default decade pattern (1, 2.5, 5)
		// extended TWO DECADES DOWN, from a 5ms floor to a 0.05ms floor. Every
		// default boundary is preserved, so a figure recorded under the old
		// buckets stays directly comparable at its own resolution -- which is
		// what lets Story 10.2 compare old and new rather than restart.
		//
		// WHY THIS CHANGED (Story 10.1, spec-calibration-records, 2026-12-22).
		// The previous comment claimed the defaults gave "sufficient resolution
		// for this benchmark's millisecond-scale SLOs". Two measurements
		// falsified that and a third quantified it:
		//
		//   - Calibration, 2026-10-27: 94,594 of 94,597 observations fell in
		//     the first (le=0.005) bucket, so histogram_quantile interpolated
		//     and p95 read ~4.75ms whatever the service did. All four runtimes
		//     recorded a p95 pinned to that edge, agreeing to three decimals
		//     because none of them was measured.
		//   - Conformance, 2026-12-14: p95_ms read 4.75 -> 4.75 -> 4.75 across
		//     an injected cpu-stress fault and its clear.
		//   - This story, measured on the live kind cluster at the ratified
		//     200 req/s reference load, reading sum/count (which carries no
		//     bucket quantization) per route:
		//         catalog  GET /catalog/{id}   mean 0.1294 ms  (n=15,990)
		//         checkout POST /checkout      mean 0.2340 ms  (n=16,808)
		//         frontend POST /orders        mean 0.7965 ms  (n=18,445)
		//     Every one of catalog's 12,199 observations sat in the first
		//     bucket. Latency here is SUB-MILLISECOND -- the mean is ~39x below
		//     the old floor -- so "millisecond-scale" was wrong about the
		//     benchmark's own behaviour, not merely about the buckets.
		//
		// The boundaries below bracket all three measured means with several
		// buckets each and put five boundaries across the 0.25-5ms band where
		// p95 is expected to land. AD-25 derives the SLO threshold from this
		// histogram's normal RANGE, which is why a floor above the whole
		// distribution blocked AD-29 step 2 and everything behind it.
		//
		// Cardinality, measured rather than estimated (same cluster, same load):
		// 12 le values x 3 (service, route) pairs = 36 of 62 total TSDB series.
		// At 18 le values that becomes 54 of 80, +29% on a Prometheus observed
		// at 4m CPU / 31Mi, and the ingestion allowlist in prometheus-config
		// already bounds what is kept. Revisit if the route cardinality grows:
		// the series count is linear in boundaries x routes x scrape targets.
		Buckets: bucketBoundaries,
	}, []string{"service", "route"})
)

// bucketBoundaries is the single declaration of this histogram's boundaries.
// It is exported through BucketBoundaries and hashed by BucketBoundariesSHA256
// so that a calibration baseline can bind to the monitoring configuration it
// was measured under: Story 10.1's defect was a figure outliving the
// configuration that produced it, and a baseline that records this hash is
// invalidated automatically by the next resolution change rather than relying
// on somebody remembering to re-check.
//
// The three ported calibration runtimes carry the same list in their own
// sources, held to it by calibration/test_calibration.py's
// HistogramBucketsAgreeAcrossEveryRuntime. That parity is why ONE recorded
// hash is sufficient for all four runtimes.
var bucketBoundaries = []float64{
	0.00005, 0.0001, 0.00025, 0.0005, 0.001, 0.0025, // 0.05ms - 2.5ms, new
	0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, // the defaults, unchanged
}

// BucketBoundaries returns a copy of the boundaries this service's
// request-duration histogram uses. A copy, because a caller that mutated the
// slice would silently change what every later hash is taken over.
func BucketBoundaries() []float64 {
	out := make([]float64, len(bucketBoundaries))
	copy(out, bucketBoundaries)
	return out
}

// BucketBoundariesSHA256 is the canonical hash of those boundaries.
//
// The canonical form is the boundaries in WHOLE MICROSECONDS, ascending,
// joined by commas -- integers, deliberately. Go's 'f' verb at precision -1
// and Python's repr disagree on the shortest round-tripping form of 5e-05,
// which is the very first boundary here, and a hash that depends on which
// language rendered it is not a hash of the configuration. The calibration
// tooling recomputes this same string in Python, so the two must agree byte
// for byte. A boundary that is not a whole number of microseconds panics
// rather than rounding: rounding one would make two different configurations
// hash the same, which is precisely the confusion this hash exists to stop.
func BucketBoundariesSHA256() string {
	sum := sha256.Sum256([]byte(canonicalBoundaries(bucketBoundaries)))
	return hex.EncodeToString(sum[:])
}

// canonicalBoundaries is the canonical form itself, split out from the hash
// so its two guards can be exercised directly. They were unreachable from a
// test while this read the package-level slice, and an unexercised guard is
// one nobody has seen fire.
func canonicalBoundaries(boundaries []float64) string {
	parts := make([]string, 0, len(boundaries))
	prev := int64(-1)
	for _, v := range boundaries {
		scaled := v * 1e6
		rounded := math.Round(scaled)
		if math.Abs(scaled-rounded) > 1e-6 {
			panic(fmt.Sprintf(
				"metricsmw: bucket boundary %v is %v microseconds, not a "+
					"whole number; rounding it would make two different "+
					"configurations hash the same", v, scaled))
		}
		micros := int64(rounded)
		if micros <= prev {
			panic(fmt.Sprintf(
				"metricsmw: bucket boundaries are not strictly ascending at %v",
				v))
		}
		prev = micros
		parts = append(parts, strconv.FormatInt(micros, 10))
	}
	return strings.Join(parts, ",")
}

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
