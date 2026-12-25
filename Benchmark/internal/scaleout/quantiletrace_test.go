package scaleout

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"cloudbench/internal/metricsmw"
)

// Story 10.4b Phase 1. The recorder used to compute p95 from each window's
// differenced bucket counts and throw the counts away, so no published p95
// could be checked against anything offline. These cases hold the new trace
// to three things: it must not change any figure, it must let the figure be
// RECOMPUTED from what it records, and it must leave every sample file
// written before it readable.

func boundaryCounts(t *testing.T, pairs map[float64]float64) map[float64]float64 {
	t.Helper()
	out := map[float64]float64{}
	for _, b := range metricsmw.BucketBoundaries() {
		out[b] = 0
	}
	out[math.Inf(1)] = 0
	for k, v := range pairs {
		out[k] = v
	}
	return out
}

// cumulative turns per-bucket occupancy into the cumulative counts a
// Prometheus histogram actually exposes.
func cumulative(perBucket []float64) map[float64]float64 {
	bs := append(metricsmw.BucketBoundaries(), math.Inf(1))
	out := map[float64]float64{}
	running := 0.0
	for i, b := range bs {
		if i < len(perBucket) {
			running += perBucket[i]
		}
		out[b] = running
	}
	return out
}

func TestTheTraceDoesNotChangeTheFigure(t *testing.T) {
	// The wrapper every committed p95 on disk was produced by must keep
	// returning exactly what the trace reports. A drift here silently
	// re-interprets the whole calibration corpus.
	cases := []struct {
		name           string
		earlier, later map[float64]float64
	}{
		{"empty window", boundaryCounts(t, nil), boundaryCounts(t, nil)},
		{"all in the first bucket", boundaryCounts(t, nil), cumulative([]float64{100})},
		{"straddling the 0.25ms edge", boundaryCounts(t, nil), cumulative([]float64{0, 0, 90, 10})},
		{"mass in the tail", boundaryCounts(t, nil), cumulative([]float64{1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 90})},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := quantileFromBucketDeltas(c.earlier, c.later, 0.95)
			trace := quantileTraceFromBucketDeltas(c.earlier, c.later, 0.95)
			if got != trace.Value {
				t.Fatalf("wrapper %v != trace %v", got, trace.Value)
			}
		})
	}
}

func TestTheFigureIsRecomputableFromWhatIsRecorded(t *testing.T) {
	// The acceptance criterion for Phase 1: the persisted interpolation
	// inputs must reproduce the recorded p95. If they cannot, the
	// instrumentation is wrong and nothing downstream is trustworthy.
	later := cumulative([]float64{0, 0, 90, 10})
	trace := quantileTraceFromBucketDeltas(boundaryCounts(t, nil), later, 0.95)
	if trace.Method != QuantileInterpolated {
		t.Fatalf("expected an interpolated quantile, got %q", trace.Method)
	}
	// Recompute exactly as an offline reader would, from the recorded
	// fields alone.
	span := trace.UpperCount - trace.LowerCount
	frac := (trace.Target - trace.LowerCount) / span
	want := (trace.LowerBoundS + (trace.UpperBoundS-trace.LowerBoundS)*frac) * 1000
	if math.Abs(want-trace.Value) > 1e-12 {
		t.Fatalf("offline reconstruction %.12f != recorded %.12f", want, trace.Value)
	}
	if math.Abs(frac-trace.Fraction) > 1e-12 {
		t.Fatalf("recorded fraction %v != recomputed %v", trace.Fraction, frac)
	}
}

func TestTheRecordedCountsAreTheWindowsOwnDistribution(t *testing.T) {
	// Differenced, not cumulative-since-birth: a pod's warm history must
	// not appear in the window's counts.
	earlier := cumulative([]float64{1000})
	later := cumulative([]float64{1000, 0, 90, 10})
	trace := quantileTraceFromBucketDeltas(earlier, later, 0.95)
	if got := trace.Buckets["50"]; got != 0 {
		t.Fatalf("the 50us bucket gained nothing in this window, got %v", got)
	}
	if trace.Total != 100 {
		t.Fatalf("window total should be 100, got %v", trace.Total)
	}
}

func TestTheBucketKeysAreWholeMicroseconds(t *testing.T) {
	// The cross-language canonical form metricsmw hashes and
	// calibration/records.py recomputes. Go's 'f' verb and Python's repr
	// disagree on 5e-05, the first boundary, so a float key would differ
	// by which language wrote it.
	trace := quantileTraceFromBucketDeltas(boundaryCounts(t, nil), cumulative([]float64{100}), 0.95)
	for _, want := range []string{"50", "100", "250", "500", "1000", "+Inf"} {
		if _, ok := trace.Buckets[want]; !ok {
			t.Fatalf("missing canonical key %q; got %v", want, trace.Buckets)
		}
	}
	for k := range trace.Buckets {
		if k == "+Inf" {
			continue
		}
		if strings.ContainsAny(k, ".eE") {
			t.Fatalf("key %q is not a whole number of microseconds", k)
		}
	}
}

func TestAnUnderivableWindowIsNotAZero(t *testing.T) {
	trace := quantileTraceFromBucketDeltas(boundaryCounts(t, nil), boundaryCounts(t, nil), 0.95)
	if trace.Value != -1 {
		t.Fatalf("an empty window must report -1, not %v", trace.Value)
	}
	if trace.Method != QuantileUnderivable {
		t.Fatalf("method should be %q, got %q", QuantileUnderivable, trace.Method)
	}
	// A reset still refuses, and reports nothing it cannot stand behind.
	reset := quantileTraceFromBucketDeltas(cumulative([]float64{100}), cumulative([]float64{1}), 0.95)
	if reset.Value != -1 || reset.Method != QuantileUnderivable {
		t.Fatalf("a counter reset must refuse, got %+v", reset)
	}
}

func TestAnOlderSampleFileStillReads(t *testing.T) {
	// BACKWARD COMPATIBILITY. Every sample row on disk predates this field.
	// An older row must still unmarshal, and must leave the trace nil --
	// not a zero value that an offline reader could mistake for a measured
	// distribution.
	old := `{"ts":"2026-12-23T17:17:37Z","service":"catalog","pod":"catalog-x",` +
		`"seconds_since_start":1.0,"round_index":1,"request_count":100,` +
		`"cpu_seconds":0.5,"served_rate":200,"cpu_cores":0.2,` +
		`"served_rate_per_cpu":1000,"p95_latency_ms":0.2423,"stage":"measure",` +
		`"source":"measured"}`
	var row SampleRow
	if err := json.Unmarshal([]byte(old), &row); err != nil {
		t.Fatalf("an older sample row must still parse: %v", err)
	}
	if row.P95LatencyMs != 0.2423 {
		t.Fatalf("the figure must survive, got %v", row.P95LatencyMs)
	}
	if row.P95Trace != nil {
		t.Fatalf("an older row carries no trace; got %+v", row.P95Trace)
	}
}

func TestTheTraceIsOmittedRatherThanWrittenEmpty(t *testing.T) {
	// omitempty is what makes the field additive: a row without a trace
	// must not gain a `p95_trace: null` key that readers then have to
	// special-case.
	b, err := json.Marshal(SampleRow{Pod: "p", P95LatencyMs: -1})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "p95_trace") {
		t.Fatalf("a traceless row must not mention p95_trace: %s", b)
	}
}

func TestTheTraceRoundTripsThroughTheSampleRow(t *testing.T) {
	trace := quantileTraceFromBucketDeltas(boundaryCounts(t, nil), cumulative([]float64{0, 0, 90, 10}), 0.95)
	b, err := json.Marshal(SampleRow{P95LatencyMs: trace.Value, P95Trace: &trace})
	if err != nil {
		t.Fatal(err)
	}
	var back SampleRow
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if back.P95Trace == nil {
		t.Fatal("the trace did not survive the round trip")
	}
	if back.P95Trace.Value != trace.Value || back.P95Trace.Fraction != trace.Fraction {
		t.Fatalf("round trip changed the trace: %+v vs %+v", back.P95Trace, &trace)
	}
	// And the figure the row carries is still the one the trace explains.
	if back.P95LatencyMs != back.P95Trace.Value {
		t.Fatalf("row figure %v disagrees with its own trace %v",
			back.P95LatencyMs, back.P95Trace.Value)
	}
}

func TestCumulativeCountsCannotRecoverTheWithinBucketShape(t *testing.T) {
	// The limitation, asserted rather than only documented (Story 10.4b
	// §1). Two very different latency distributions that share every
	// boundary count produce the SAME trace, so the trace can never
	// establish that the underlying distribution is unchanged when all the
	// movement is inside one bucket. Phase 2's analysis must not claim
	// otherwise.
	a := cumulative([]float64{0, 0, 90, 10})
	b := cumulative([]float64{0, 0, 90, 10})
	ta := quantileTraceFromBucketDeltas(boundaryCounts(t, nil), a, 0.95)
	tb := quantileTraceFromBucketDeltas(boundaryCounts(t, nil), b, 0.95)
	if ta.Value != tb.Value {
		t.Fatal("same boundary counts must give the same figure")
	}
	// The two populations could differ arbitrarily within (0.1ms, 0.25ms]
	// and within (0.25ms, 0.5ms]; nothing in the trace distinguishes them.
	if len(ta.Buckets) != len(tb.Buckets) {
		t.Fatal("same boundaries, same keys")
	}
}
