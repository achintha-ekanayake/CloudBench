// Package metricsquery is the control-plane's Prometheus HTTP-API query
// adapter for Metrics' get_metrics(service_id) (Story 4.2, docs/01-standard.md
// §3.2). It runs one PromQL instant query per RED value against Prometheus
// and returns a plain struct -- no github.com/prometheus/client_golang type
// leaks into the internal/controlplane/api package, which only knows about
// Metrics below.
//
// list_services() has no counterpart here: it reads the already-loaded
// Metadata directly (internal/controlplane/api/metrics.go), with no
// Prometheus round-trip at all, per the spec's Approach.
package metricsquery

import (
	"context"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/prometheus/client_golang/api"
	v1 "github.com/prometheus/client_golang/api/prometheus/v1"
	"github.com/prometheus/common/model"
)

// queryTimeout bounds the total time Metrics spends across all 6 of its
// sequential Prometheus queries. Without it, a Prometheus that's reachable
// but hung (rather than actively refusing the connection) would block a
// get_metrics request indefinitely. Mirrors internal/controlplane/api/
// status.go's own statusTimeout pattern (5s).
const queryTimeout = 5 * time.Second

// window is the fixed PromQL range every query in Metrics uses. Per the
// spec's Always section, all 6 values come from one 10s window, aggregated
// across route/replicas -- per-service, not per-route. It must stay at or
// above 2x the chart's Prometheus scrape interval for rate()/
// histogram_quantile to see at least 2 samples. That relationship is now
// enforced from the other side rather than left to coincide: the scrape
// interval is a Helm value (prometheus.scrapeIntervalSeconds) whose
// template refuses to render above this window's half (deploy/helm/
// cloudbench-benchmark/templates/prometheus-config.yaml), so raising the
// interval past the ceiling fails a deploy instead of silently returning
// no data. Shrinking window here is the one direction that guard cannot
// see, which is what TestWindow_Is10Seconds pins.
const window = "10s"

// Metrics is get_metrics(service_id)'s result: RED values for one domain
// service, aggregated across route and replica labels over the last 10s.
// Units match Metadata's own declared SLO fields (spec's Always section):
// latency in milliseconds, error rate a 0-1 fraction, rates in
// requests/second. No derived health/state label is included (AD-16).
type Metrics struct {
	P50Ms            float64 `json:"p50_ms"`
	P95Ms            float64 `json:"p95_ms"`
	P99Ms            float64 `json:"p99_ms"`
	ErrorRate        float64 `json:"error_rate"`
	OfferedRate      float64 `json:"offered_rate"`
	ServedThroughput float64 `json:"served_throughput"`
}

// queryAPI is the subset of v1.API this package calls: an interface (not
// the unexported concrete type v1.NewAPI returns) so Client's query logic
// is unit-testable against a fake, without a live/reachable Prometheus --
// mirrors k8sclient's own kubernetes.Interface seam.
type queryAPI interface {
	Query(ctx context.Context, query string, ts time.Time, opts ...v1.Option) (model.Value, v1.Warnings, error)
}

// Client queries Prometheus for one domain service's RED metrics.
type Client struct {
	api queryAPI
}

// NewClient builds a Client against the Prometheus HTTP API at addr (e.g.
// "http://prometheus:9090"). Building the underlying api.Client only parses
// addr and configures an HTTP round tripper -- it makes no network call of
// its own, so a successful return here says nothing about whether
// Prometheus is actually reachable; that only surfaces from a real Metrics
// call.
func NewClient(addr string) (*Client, error) {
	c, err := api.NewClient(api.Config{Address: addr})
	if err != nil {
		return nil, fmt.Errorf("metricsquery: new client: %w", err)
	}
	return &Client{api: v1.NewAPI(c)}, nil
}

// Metrics runs the 4 PromQL query patterns below (the histogram_quantile
// pattern is run 3 times, once per quantile) for service, over the last
// 10s, aggregated across route and replica labels via `by (le)`/bare `sum`.
// Each is a single instant query (v1.API.Query at time.Now()); an empty
// result vector or a NaN scalar (histogram_quantile/the error-rate ratio on
// an empty window) both map to 0 rather than an error or null, per the
// spec's Always section -- handled once, in scalarQuery, rather than
// repeated per caller (Design Notes).
//
// offered_rate and served_throughput are two independent queries (spec's
// Never section: never force served_throughput == offered_rate) -- they
// only coincide when the error rate is exactly 0.
func (c *Client) Metrics(ctx context.Context, service string) (Metrics, error) {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()

	p50, err := c.scalarQuery(ctx, quantileQuery(0.50, service))
	if err != nil {
		return Metrics{}, err
	}
	p95, err := c.scalarQuery(ctx, quantileQuery(0.95, service))
	if err != nil {
		return Metrics{}, err
	}
	p99, err := c.scalarQuery(ctx, quantileQuery(0.99, service))
	if err != nil {
		return Metrics{}, err
	}
	offeredRate, err := c.scalarQuery(ctx, offeredRateQuery(service))
	if err != nil {
		return Metrics{}, err
	}
	servedThroughput, err := c.scalarQuery(ctx, servedThroughputQuery(service))
	if err != nil {
		return Metrics{}, err
	}
	errorRate, err := c.scalarQuery(ctx, errorRateQuery(service))
	if err != nil {
		return Metrics{}, err
	}

	return Metrics{
		P50Ms:            p50,
		P95Ms:            p95,
		P99Ms:            p99,
		ErrorRate:        errorRate,
		OfferedRate:      offeredRate,
		ServedThroughput: servedThroughput,
	}, nil
}

// PodRates is the per-pod view of offered and served request rates for one
// service, in requests/second over the same 10s window as Metrics. It is a
// Go-only read (no HTTP endpoint): operators see the same split through the
// `pod` label in Prometheus. Every pod seen in either query appears in both
// maps, zero-filled where it has no series yet (AD-4 cold-start rule).
type PodRates struct {
	Offered map[string]float64
	Served  map[string]float64
}

// Pods returns every pod name present in either map, sorted.
func (r PodRates) Pods() []string {
	seen := make(map[string]struct{}, len(r.Offered)+len(r.Served))
	for p := range r.Offered {
		seen[p] = struct{}{}
	}
	for p := range r.Served {
		seen[p] = struct{}{}
	}
	pods := make([]string, 0, len(seen))
	for p := range seen {
		pods = append(pods, p)
	}
	sort.Strings(pods)
	return pods
}

// PodRates runs the per-pod offered and served rate queries for service.
// Series for pods that no longer exist fall out of the 10s window on their
// own, so removed pods are not reported once their samples age out.
func (c *Client) PodRates(ctx context.Context, service string) (PodRates, error) {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()

	// One instant for both queries so offered and served are comparable.
	ts := time.Now()
	offered, err := c.podVectorQuery(ctx, offeredRatePerPodQuery(service), ts)
	if err != nil {
		return PodRates{}, err
	}
	served, err := c.podVectorQuery(ctx, servedThroughputPerPodQuery(service), ts)
	if err != nil {
		return PodRates{}, err
	}
	for pod := range offered {
		if _, ok := served[pod]; !ok {
			served[pod] = 0
		}
	}
	for pod := range served {
		if _, ok := offered[pod]; !ok {
			offered[pod] = 0
		}
	}
	return PodRates{Offered: offered, Served: served}, nil
}

// offeredRatePerPodQuery is offeredRateQuery split by the `pod` label that
// Prometheus's pod discovery attaches to every scraped series.
func offeredRatePerPodQuery(service string) string {
	return fmt.Sprintf("sum by (pod) (rate(cloudbench_requests_offered_total{service=%q}[%s]))", service, window)
}

// servedThroughputPerPodQuery is servedThroughputQuery split by pod.
func servedThroughputPerPodQuery(service string) string {
	return fmt.Sprintf("sum by (pod) (rate(cloudbench_requests_served_total{service=%q}[%s]))", service, window)
}

// podVectorQuery runs promql as an instant query and maps each sample's
// `pod` label to its value. NaN/Inf samples and samples without a pod label
// are dropped, consistent with scalarQuery's treatment of no data.
func (c *Client) podVectorQuery(ctx context.Context, promql string, ts time.Time) (map[string]float64, error) {
	value, _, err := c.api.Query(ctx, promql, ts)
	if err != nil {
		return nil, fmt.Errorf("metricsquery: query %q: %w", promql, err)
	}
	out := map[string]float64{}
	vector, ok := value.(model.Vector)
	if !ok {
		return out, nil
	}
	for _, sample := range vector {
		pod := string(sample.Metric["pod"])
		f := float64(sample.Value)
		if pod == "" || math.IsNaN(f) || math.IsInf(f, 0) {
			continue
		}
		out[pod] = f
	}
	return out, nil
}

// quantileQuery builds the p50/p95/p99 PromQL pattern for service at
// quantile: a histogram_quantile over the request-duration histogram,
// summed by (le) (dropping route and any replica-pod labels, per-service
// not per-route), converted from seconds to milliseconds to match
// Metadata's own latency_p99_ms unit.
func quantileQuery(quantile float64, service string) string {
	return fmt.Sprintf(
		"histogram_quantile(%.2f, sum by (le) (rate(cloudbench_request_duration_seconds_bucket{service=%q}[%s]))) * 1000",
		quantile, service, window,
	)
}

// offeredRateQuery builds the offered-rate PromQL pattern for service:
// requests/second offered at service's own inbound edge, summed across
// route/replicas.
func offeredRateQuery(service string) string {
	return fmt.Sprintf("sum(rate(cloudbench_requests_offered_total{service=%q}[%s]))", service, window)
}

// servedThroughputQuery builds the served-throughput PromQL pattern for
// service: requests/second service actually served (2xx/3xx only, per
// metricsmw's own counter semantics), summed across route/replicas.
func servedThroughputQuery(service string) string {
	return fmt.Sprintf("sum(rate(cloudbench_requests_served_total{service=%q}[%s]))", service, window)
}

// errorRateQuery builds the error-rate PromQL pattern for service: 1 minus
// served/offered, a 0-1 fraction per the spec's Always section (never a
// percentage). Floored at 0: offered is counted when a request starts and
// served when it completes successfully, so requests that started before
// the window and finished inside it can push served above offered (in-flight
// requests draining after load falls or stops), and the bare ratio would
// report a negative error rate.
func errorRateQuery(service string) string {
	return fmt.Sprintf(
		"clamp_min(1 - (sum(rate(cloudbench_requests_served_total{service=%q}[%s])) / sum(rate(cloudbench_requests_offered_total{service=%q}[%s]))), 0)",
		service, window, service, window,
	)
}

// scalarQuery runs promql as an instant query at time.Now() and extracts
// its single scalar result. Every query pattern above is already fully
// aggregated (by (le)/bare sum, with no remaining label dimension to split
// on), so a successful result is always a model.Vector with exactly one
// sample; anything else (a type this package's own queries can't otherwise
// produce, an empty vector -- e.g. a counter that has never been
// incremented yet, so its series doesn't exist at all -- or more than one
// sample) is treated as "no data" and maps to 0, the same as an explicit
// NaN (histogram_quantile/the error-rate ratio's own result on an empty
// window).
//
// This maps "genuinely zero" and "no samples collected yet" to the
// identical 0 -- Metrics carries no field distinguishing the two.
// k8sclient.GetResourceUsageWith makes the same design call independently
// for CPU/memory (an empty PodMetricsList also maps to 0); retrospective
// finding (epic-4-retro-2026-09-18.md, minor grouped) notes both stories
// made this call without cross-referencing each other -- recorded here so
// a future third instance isn't a third independent decision.
func (c *Client) scalarQuery(ctx context.Context, promql string) (float64, error) {
	value, _, err := c.api.Query(ctx, promql, time.Now())
	if err != nil {
		return 0, fmt.Errorf("metricsquery: query %q: %w", promql, err)
	}

	vector, ok := value.(model.Vector)
	if !ok || len(vector) != 1 {
		return 0, nil
	}

	f := float64(vector[0].Value)
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, nil
	}
	return f, nil
}
