package metricsquery

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	v1 "github.com/prometheus/client_golang/api/prometheus/v1"
	"github.com/prometheus/common/model"
)

// fakeQueryAPI implements queryAPI against a caller-supplied function, so
// Client's query logic is exercised without a live/reachable Prometheus.
type fakeQueryAPI struct {
	queryFunc func(ctx context.Context, query string, ts time.Time, opts ...v1.Option) (model.Value, v1.Warnings, error)
}

func (f *fakeQueryAPI) Query(ctx context.Context, query string, ts time.Time, opts ...v1.Option) (model.Value, v1.Warnings, error) {
	return f.queryFunc(ctx, query, ts, opts...)
}

// vectorOf builds a single-sample model.Vector, the shape every one of this
// package's own (fully-aggregated) PromQL patterns produces on success.
func vectorOf(value float64) model.Vector {
	return model.Vector{{Value: model.SampleValue(value)}}
}

// TestClient_Metrics_ExtractsSingleSampleValues covers the success path:
// each of the 6 queries resolves to its own single-sample vector, and
// Metrics assembles them into the right fields without mixing them up --
// distinguished here by dispatching on a distinctive substring of each
// query's own PromQL text.
func TestClient_Metrics_ExtractsSingleSampleValues(t *testing.T) {
	fake := &fakeQueryAPI{
		queryFunc: func(ctx context.Context, query string, ts time.Time, opts ...v1.Option) (model.Value, v1.Warnings, error) {
			switch {
			case strings.Contains(query, "histogram_quantile(0.50"):
				return vectorOf(12.5), nil, nil
			case strings.Contains(query, "histogram_quantile(0.95"):
				return vectorOf(45.0), nil, nil
			case strings.Contains(query, "histogram_quantile(0.99"):
				return vectorOf(80.0), nil, nil
			case strings.Contains(query, "1 - "):
				return vectorOf(0.02), nil, nil
			case strings.Contains(query, "cloudbench_requests_offered_total"):
				return vectorOf(100.0), nil, nil
			case strings.Contains(query, "cloudbench_requests_served_total"):
				return vectorOf(98.0), nil, nil
			default:
				t.Fatalf("unexpected query: %s", query)
				return nil, nil, nil
			}
		},
	}
	client := &Client{api: fake}

	got, err := client.Metrics(context.Background(), "catalog")
	if err != nil {
		t.Fatalf("Metrics() error = %v, want nil", err)
	}

	want := Metrics{
		P50Ms:            12.5,
		P95Ms:            45.0,
		P99Ms:            80.0,
		ErrorRate:        0.02,
		OfferedRate:      100.0,
		ServedThroughput: 98.0,
	}
	if got != want {
		t.Fatalf("Metrics() = %+v, want %+v", got, want)
	}
}

// TestClient_Metrics_QueryErrorPropagates covers a Prometheus-unreachable
// (or otherwise failing) query surfacing as an error from Metrics, distinct
// from the "no data" success case -- api/metrics.go maps this to a 502
// envelope, never a 200 with zeroed fields.
func TestClient_Metrics_QueryErrorPropagates(t *testing.T) {
	wantErr := errors.New("dial tcp: connection refused")
	fake := &fakeQueryAPI{
		queryFunc: func(ctx context.Context, query string, ts time.Time, opts ...v1.Option) (model.Value, v1.Warnings, error) {
			return nil, nil, wantErr
		},
	}
	client := &Client{api: fake}

	_, err := client.Metrics(context.Background(), "catalog")
	if err == nil {
		t.Fatal("Metrics() error = nil, want an error when the underlying query fails")
	}
	if !errors.Is(err, wantErr) {
		t.Fatalf("Metrics() error = %v, want it to wrap %v", err, wantErr)
	}
}

// TestScalarQuery_NaNMapsToZero covers histogram_quantile/the error-rate
// ratio's own NaN result on an empty window mapping to 0, not NaN/an error
// (spec's Always section).
func TestScalarQuery_NaNMapsToZero(t *testing.T) {
	fake := &fakeQueryAPI{
		queryFunc: func(ctx context.Context, query string, ts time.Time, opts ...v1.Option) (model.Value, v1.Warnings, error) {
			return vectorOf(math.NaN()), nil, nil
		},
	}
	client := &Client{api: fake}

	got, err := client.scalarQuery(context.Background(), "irrelevant")
	if err != nil {
		t.Fatalf("scalarQuery() error = %v, want nil", err)
	}
	if got != 0 {
		t.Fatalf("scalarQuery() = %v, want 0 for a NaN sample", got)
	}
}

// TestScalarQuery_EmptyVectorMapsToZero covers a query whose series doesn't
// exist yet at all (e.g. a counter never incremented) -- an empty
// model.Vector, not a NaN scalar -- also mapping to 0.
func TestScalarQuery_EmptyVectorMapsToZero(t *testing.T) {
	fake := &fakeQueryAPI{
		queryFunc: func(ctx context.Context, query string, ts time.Time, opts ...v1.Option) (model.Value, v1.Warnings, error) {
			return model.Vector{}, nil, nil
		},
	}
	client := &Client{api: fake}

	got, err := client.scalarQuery(context.Background(), "irrelevant")
	if err != nil {
		t.Fatalf("scalarQuery() error = %v, want nil", err)
	}
	if got != 0 {
		t.Fatalf("scalarQuery() = %v, want 0 for an empty vector", got)
	}
}

// TestScalarQuery_SingleSampleExtractsValue covers the ordinary success
// path: a well-formed single-sample vector's value is returned as-is.
func TestScalarQuery_SingleSampleExtractsValue(t *testing.T) {
	fake := &fakeQueryAPI{
		queryFunc: func(ctx context.Context, query string, ts time.Time, opts ...v1.Option) (model.Value, v1.Warnings, error) {
			return vectorOf(42.5), nil, nil
		},
	}
	client := &Client{api: fake}

	got, err := client.scalarQuery(context.Background(), "irrelevant")
	if err != nil {
		t.Fatalf("scalarQuery() error = %v, want nil", err)
	}
	if got != 42.5 {
		t.Fatalf("scalarQuery() = %v, want 42.5", got)
	}
}

// TestScalarQuery_NonVectorResultMapsToZero covers a result type this
// package's own queries can't actually produce (a bare model.Scalar rather
// than a model.Vector) still being handled gracefully rather than panicking
// on a failed type assertion.
func TestScalarQuery_NonVectorResultMapsToZero(t *testing.T) {
	fake := &fakeQueryAPI{
		queryFunc: func(ctx context.Context, query string, ts time.Time, opts ...v1.Option) (model.Value, v1.Warnings, error) {
			return &model.Scalar{Value: 7}, nil, nil
		},
	}
	client := &Client{api: fake}

	got, err := client.scalarQuery(context.Background(), "irrelevant")
	if err != nil {
		t.Fatalf("scalarQuery() error = %v, want nil", err)
	}
	if got != 0 {
		t.Fatalf("scalarQuery() = %v, want 0 for a non-Vector result", got)
	}
}

// TestWindow_Is10Seconds pins window's value: it must stay comfortably
// above 2x whatever the chart's Prometheus scrape_interval is (currently
// 5s, pinned separately in chart_test.go) for rate()/histogram_quantile to
// see at least 2 samples. A silent change to either value without the
// other would reintroduce the under-sampling bug window's own doc comment
// describes.
func TestWindow_Is10Seconds(t *testing.T) {
	if window != "10s" {
		t.Fatalf("window = %q, want %q", window, "10s")
	}
}

// TestNewClient_BuildsWithoutNetworkCall covers NewClient's own contract:
// it only parses addr and configures a round tripper, making no network
// call -- so it succeeds even against an address nothing is listening on.
func TestNewClient_BuildsWithoutNetworkCall(t *testing.T) {
	client, err := NewClient("http://127.0.0.1:0")
	if err != nil {
		t.Fatalf("NewClient() error = %v, want nil", err)
	}
	if client == nil {
		t.Fatal("NewClient() returned a nil *Client")
	}
}

// TestErrorRateQuery_IsFlooredAtZero pins that the error-rate expression
// cannot go negative. offered_total counts a request when it starts and
// served_total when it completes successfully, so a request that started
// before the window and completed inside it raises served without raising
// offered; while in-flight requests drain (load falling, recovery, a
// stopped generator) served exceeds offered and a bare 1 - served/offered
// is below zero. An error rate is a 0-1 fraction, never negative.
func TestErrorRateQuery_IsFlooredAtZero(t *testing.T) {
	q := errorRateQuery("frontend")

	if !strings.HasPrefix(q, "clamp_min(") || !strings.HasSuffix(q, ", 0)") {
		t.Fatalf("errorRateQuery() = %q, want the whole expression wrapped in clamp_min(..., 0)", q)
	}
	if !strings.Contains(q, "1 - (") {
		t.Fatalf("errorRateQuery() = %q, want it to still compute 1 - served/offered", q)
	}
	// A string-shape check cannot tell whether the PromQL parses; balanced
	// parentheses is the cheap way to catch the mistake it would otherwise
	// miss (an unbalanced clamp_min was rejected by Prometheus as a parse
	// error while every other assertion here still passed).
	if opens, closes := strings.Count(q, "("), strings.Count(q, ")"); opens != closes {
		t.Fatalf("errorRateQuery() = %q has %d '(' and %d ')', want them balanced", q, opens, closes)
	}
}
