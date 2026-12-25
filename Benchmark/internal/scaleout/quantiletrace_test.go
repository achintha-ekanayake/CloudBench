package scaleout

import (
	"context"
	"encoding/json"
	"math"
	"sort"
	"strings"
	"testing"
	"time"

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

// TestTheWrapperReturnsTheTracesOwnValue checks DELEGATION only. It cannot
// detect arithmetic drift, because the wrapper IS the trace's Value -- an
// adversarial review pointed out the original form asserted f(x) == f(x).
// The guard against drift is the golden table in recorder_test.go plus
// TestAGoldenWindowStillComputesTheSameFigure below.
func TestAGoldenWindowStillComputesTheSameFigure(t *testing.T) {
	// Independently computed: 100 observations, 90 at or below 0.25 ms and
	// 10 above. target = 95; the crossing bucket is (0.25, 0.5] ms with
	// counts 90 -> 100, so frac = (95-90)/10 = 0.5 and the figure is
	// 0.25 + (0.5-0.25)*0.5 = 0.375 ms.
	tr := quantileTraceFromBucketDeltas(boundaryCounts(t, nil),
		cumulative([]float64{0, 0, 90, 10}), 0.95)
	const want = 0.375
	if math.Abs(tr.Value-want) > 1e-12 {
		t.Fatalf("golden window: got %.12f ms, want %.12f ms", tr.Value, want)
	}
	if tr.Fraction == nil || math.Abs(*tr.Fraction-0.5) > 1e-12 {
		t.Fatalf("golden fraction: got %v, want 0.5", tr.Fraction)
	}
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
	if trace.LowerBoundS == nil || trace.UpperBoundS == nil {
		t.Fatal("an interpolated quantile must record both finite bounds")
	}
	lo, hi := *trace.LowerBoundS, *trace.UpperBoundS
	span := trace.UpperCount - trace.LowerCount
	frac := (trace.Target - trace.LowerCount) / span
	want := (lo + (hi-lo)*frac) * 1000
	if math.Abs(want-trace.Value) > 1e-12 {
		t.Fatalf("offline reconstruction %.12f != recorded %.12f", want, trace.Value)
	}
	if trace.Fraction == nil || math.Abs(frac-*trace.Fraction) > 1e-12 {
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
	// By VALUE: the bounds and the fraction are pointers, so comparing the
	// fields directly would compare addresses and always differ.
	same := func(a, b *float64) bool {
		if a == nil || b == nil {
			return a == b
		}
		return *a == *b
	}
	if back.P95Trace.Value != trace.Value ||
		!same(back.P95Trace.Fraction, trace.Fraction) ||
		!same(back.P95Trace.LowerBoundS, trace.LowerBoundS) ||
		!same(back.P95Trace.UpperBoundS, trace.UpperBoundS) ||
		back.P95Trace.LowerCount != trace.LowerCount ||
		back.P95Trace.UpperCount != trace.UpperCount ||
		back.P95Trace.Total != trace.Total ||
		back.P95Trace.Method != trace.Method {
		t.Fatalf("round trip changed the trace: %+v vs %+v", back.P95Trace, &trace)
	}
	for k, v := range trace.Buckets {
		if back.P95Trace.Buckets[k] != v {
			t.Fatalf("bucket %q: %v became %v", k, v, back.P95Trace.Buckets[k])
		}
	}
	// And the figure the row carries is still the one the trace explains.
	if back.P95LatencyMs != back.P95Trace.Value {
		t.Fatalf("row figure %v disagrees with its own trace %v",
			back.P95LatencyMs, back.P95Trace.Value)
	}
}

// bucketise turns raw latencies (seconds) into cumulative counts over the
// shipped boundaries -- the same thing the service's histogram does.
func bucketise(t *testing.T, raw []float64) map[float64]float64 {
	t.Helper()
	out := map[float64]float64{}
	for _, b := range metricsmw.BucketBoundaries() {
		var n float64
		for _, v := range raw {
			if v <= b {
				n++
			}
		}
		out[b] = n
	}
	out[math.Inf(1)] = float64(len(raw))
	return out
}

// trueQuantile is the real quantile of the raw values, nearest-rank.
func trueQuantile(raw []float64, q float64) float64 {
	s := append([]float64(nil), raw...)
	sort.Float64s(s)
	i := int(math.Ceil(q*float64(len(s)))) - 1
	if i < 0 {
		i = 0
	}
	return s[i] * 1000
}

func TestCumulativeCountsCannotRecoverTheWithinBucketShape(t *testing.T) {
	// The limitation, ASSERTED. The earlier version of this test compared
	// one expression with itself and checked nothing; an adversarial review
	// caught it. The real assertion needs raw populations, because that is
	// the information the counts destroy.
	//
	// Two populations, identical outside (0.1, 0.25] ms and differing only
	// WITHIN it: one packed at the bottom of that bucket, one at the top.
	// They share every boundary count, so they produce an identical trace,
	// while their true p95 differs by a factor of two. This is why python's
	// shift -- entirely inside (0.5, 1.0] ms -- cannot be resolved by this
	// instrument however many runs Phase 2a collects.
	var low, high []float64
	// 970 inside the bucket and 30 in the tail, so the 95th percentile falls
	// INSIDE the differing bucket. The first attempt used 940/60, which put
	// it in the SHARED tail and made both true quantiles equal -- the very
	// thing the fixture exists to rule out.
	for i := 0; i < 970; i++ {
		low = append(low, 0.000102)   // just above the 0.1 ms edge
		high = append(high, 0.000249) // just below the 0.25 ms edge
	}
	for i := 0; i < 30; i++ { // identical tail in both
		low = append(low, 0.0004)
		high = append(high, 0.0004)
	}

	zero := bucketise(t, nil)
	ta := quantileTraceFromBucketDeltas(zero, bucketise(t, low), 0.95)
	tb := quantileTraceFromBucketDeltas(zero, bucketise(t, high), 0.95)

	// 1. The counts really are identical.
	if len(ta.Buckets) != len(tb.Buckets) {
		t.Fatalf("bucket key sets differ: %d vs %d", len(ta.Buckets), len(tb.Buckets))
	}
	for k, v := range ta.Buckets {
		if tb.Buckets[k] != v {
			t.Fatalf("bucket %q differs (%v vs %v) -- these populations were "+
				"meant to be indistinguishable to the histogram", k, v, tb.Buckets[k])
		}
	}
	// 2. So the reported figure is identical.
	if ta.Value != tb.Value {
		t.Fatalf("identical counts gave different figures: %v vs %v", ta.Value, tb.Value)
	}
	// 3. But the TRUE quantiles differ materially. This is the assertion the
	//    old test was missing.
	qa, qb := trueQuantile(low, 0.95), trueQuantile(high, 0.95)
	if math.Abs(qa-qb) < 0.05 {
		t.Fatalf("the two populations must differ materially; got %v and %v", qa, qb)
	}
	t.Logf("identical trace (%.6f ms) over true p95 of %.6f and %.6f ms "+
		"-- a %.1fx real difference the counts cannot see",
		ta.Value, qa, qb, qb/qa)
}

// --- Defect fixes: every branch must produce an encodable row ------------

// allBranches returns one window per code path of the trace function, keyed
// by the method it is expected to reach.
func allBranches(t *testing.T) map[string]QuantileTrace {
	t.Helper()
	base := boundaryCounts(t, nil)
	out := map[string]QuantileTrace{}
	// Interpolated: mass straddles a finite boundary.
	out["interpolated"] = quantileTraceFromBucketDeltas(base,
		cumulative([]float64{0, 0, 90, 10}), 0.95)
	// Last finite bound: the 95th percentile falls in the +Inf bucket.
	out["inf"] = quantileTraceFromBucketDeltas(base,
		cumulative([]float64{10, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 90}), 0.95)
	// Underivable: an empty window.
	out["empty"] = quantileTraceFromBucketDeltas(base, base, 0.95)
	// All mass in the first bucket. NOTE: this reaches the INTERPOLATED
	// branch, not bucket-upper -- an earlier comment here claimed otherwise
	// and nothing checked it.
	out["first-bucket"] = quantileTraceFromBucketDeltas(base,
		cumulative([]float64{100}), 0.95)
	// A non-finite bound, which only the guards make encodable.
	out["nan-bound"] = quantileTraceFromBucketDeltas(
		map[float64]float64{0.001: 0, math.NaN(): 0},
		map[float64]float64{0.001: 10, math.NaN(): 100}, 0.95)
	return out
}

// TestTheBranchMethodsAreWhatTheyClaim pins which branch each window of
// allBranches actually reaches, so a mislabelled fixture cannot pass again.
func TestTheBranchMethodsAreWhatTheyClaim(t *testing.T) {
	want := map[string]string{
		"interpolated": QuantileInterpolated,
		"inf":          QuantileLastFiniteBound,
		"empty":        QuantileUnderivable,
		"first-bucket": QuantileInterpolated,
	}
	got := allBranches(t)
	for name, method := range want {
		if got[name].Method != method {
			t.Errorf("%s: reached %q, expected %q", name, got[name].Method, method)
		}
	}
	// QuantileBucketUpper is UNREACHABLE from any exposition: the loop body
	// runs only when b.count >= target while prevCount < target, so the
	// span is always positive and the interpolation always wins. It is kept
	// as defence, and this records that it is defence rather than a path
	// any test could cover.
	if QuantileBucketUpper == "" {
		t.Fatal("the constant must still exist")
	}
}

func TestNoBranchProducesAnUnencodableRow(t *testing.T) {
	// The defect this pins: UpperBoundS carried +Inf for any window whose
	// p95 fell in the top bucket, encoding/json REFUSES +Inf, and
	// WriteSample propagates the error -- so the whole recording aborted on
	// exactly the latency excursions this campaign exists to capture.
	for name, trace := range allBranches(t) {
		tr := trace
		row := SampleRow{Pod: "p", P95LatencyMs: tr.Value, P95Trace: &tr}
		if _, err := json.Marshal(row); err != nil {
			t.Fatalf("%s: a sample row carrying this trace does not encode: %v", name, err)
		}
	}
}

func TestNoBranchPublishesANonFiniteFigure(t *testing.T) {
	for name, trace := range allBranches(t) {
		for field, v := range map[string]float64{
			"value": trace.Value, "total": trace.Total,
			"target":      trace.Target,
			"lower_count": trace.LowerCount, "upper_count": trace.UpperCount,
		} {
			if math.IsInf(v, 0) || math.IsNaN(v) {
				t.Fatalf("%s: %s is %v, which is not a measurement", name, field, v)
			}
		}
		for field, p := range map[string]*float64{
			"lower_bound_s": trace.LowerBoundS,
			"upper_bound_s": trace.UpperBoundS,
			"fraction":      trace.Fraction,
		} {
			if p != nil && (math.IsInf(*p, 0) || math.IsNaN(*p)) {
				t.Fatalf("%s: %s is %v", name, field, *p)
			}
		}
	}
}

func TestAnInfiniteBoundIsRecordedAsNullNotAsZero(t *testing.T) {
	// A zero would be indistinguishable from a measured bound at zero
	// seconds; null says the bucket has no finite upper edge.
	trace := allBranches(t)["inf"]
	if trace.Method != QuantileLastFiniteBound {
		t.Fatalf("expected the last-finite-bound branch, got %q", trace.Method)
	}
	if trace.UpperBoundS != nil {
		t.Fatalf("the +Inf bound must be nil, got %v", *trace.UpperBoundS)
	}
	if trace.LowerBoundS == nil {
		t.Fatal("the lower bound is finite and must still be recorded")
	}
	b, err := json.Marshal(trace)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if !strings.Contains(string(b), `"upper_bound_s":null`) {
		t.Fatalf("expected a null upper bound in %s", b)
	}
	if strings.Contains(string(b), `"upper_bound_s":0`) {
		t.Fatalf("an absent bound must not read as zero: %s", b)
	}
}

func TestAnUncomputedFractionIsNullNotZero(t *testing.T) {
	// Only the interpolated branch computes one. A `0` would be
	// indistinguishable from a measured fraction of zero, which is reachable
	// when the target sits exactly on the lower count -- the same reason the
	// bounds are pointers.
	for name, trace := range allBranches(t) {
		tr := trace
		b, err := json.Marshal(&tr)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if tr.Method == QuantileInterpolated {
			if tr.Fraction == nil {
				t.Errorf("%s: the interpolated branch must record one", name)
			}
			continue
		}
		if tr.Fraction != nil {
			t.Errorf("%s: method %q computed no fraction yet recorded %v",
				name, tr.Method, *tr.Fraction)
		}
		if !strings.Contains(string(b), `"fraction":null`) {
			t.Errorf("%s: expected a null fraction in %s", name, b)
		}
	}
}

// The trace must reach DISK, not merely exist in the derived struct. No test
// drove Recorder.Tick for this until review finding I4; a live run was the
// only evidence, which is not a regression test.
func TestTheTraceReachesTheSampleFileThroughTick(t *testing.T) {
	base := time.Date(2026, 12, 25, 16, 0, 0, 0, time.UTC)
	h := newHarness(t, []PodState{warmPod("catalog-1", base.Add(-time.Minute))},
		map[string][]Scrape{"catalog-1": {
			{At: base, ServedTotal: 100, CPUSeconds: 1, Buckets: buckets(100)},
			{At: base.Add(10 * time.Second), ServedTotal: 200, CPUSeconds: 2,
				Buckets: buckets(200)},
		}}, nil)

	for i := 0; i < 2; i++ {
		if err := h.rec.Tick(context.Background()); err != nil {
			t.Fatalf("Tick() = %v", err)
		}
	}

	rows := h.sampleRows(t)
	var withTrace int
	for _, r := range rows {
		if r.P95Trace == nil {
			continue
		}
		withTrace++
		if r.P95Trace.Total <= 0 {
			t.Errorf("a written trace carries total %v, want the window's own count",
				r.P95Trace.Total)
		}
		if r.P95Trace.Value != r.P95LatencyMs {
			t.Errorf("the written trace reports %v but the row reports %v -- "+
				"the figure and its provenance must agree",
				r.P95Trace.Value, r.P95LatencyMs)
		}
	}
	if withTrace == 0 {
		t.Fatalf("%d rows written, none carrying a trace -- the trace never "+
			"reached the sample file", len(rows))
	}
}

// I4: `derive` returns ok=false for a window with no derivable p95 while
// still carrying that window's counts, and the caller read the trace only
// inside `if ok`. So the windows whose counts EXPLAIN the absence were the
// ones written without them.
func TestAnUnderivableWindowStillRecordsItsCounts(t *testing.T) {
	base := time.Date(2026, 12, 25, 16, 0, 0, 0, time.UTC)
	// Identical counts across the window: no observations in it, so the
	// p95 is underivable and derive returns ok=false.
	h := newHarness(t, []PodState{warmPod("catalog-1", base.Add(-time.Minute))},
		map[string][]Scrape{"catalog-1": {
			{At: base, ServedTotal: 100, CPUSeconds: 1, Buckets: buckets(100)},
			{At: base.Add(10 * time.Second), ServedTotal: 100, CPUSeconds: 1,
				Buckets: buckets(100)},
		}}, nil)

	for i := 0; i < 2; i++ {
		if err := h.rec.Tick(context.Background()); err != nil {
			t.Fatalf("Tick() = %v", err)
		}
	}

	rows := h.sampleRows(t)
	if len(rows) < 2 {
		t.Fatalf("%d rows written, want at least 2", len(rows))
	}
	last := rows[len(rows)-1]
	if last.P95LatencyMs >= 0 {
		t.Fatalf("p95 = %v, want the underivable sentinel -- the fixture no "+
			"longer exercises the branch", last.P95LatencyMs)
	}
	if last.P95Trace == nil {
		t.Fatal("an underivable window was written with NO trace; its counts " +
			"are exactly what explain why no figure could be derived")
	}
	if last.P95Trace.Method != QuantileUnderivable {
		t.Errorf("method = %q, want %q", last.P95Trace.Method, QuantileUnderivable)
	}
}

// The complement: a tick that never reached the trace computation at all
// (no history to difference against) must not invent an empty one.
func TestATickWithNoWindowCarriesNoTrace(t *testing.T) {
	base := time.Date(2026, 12, 25, 16, 0, 0, 0, time.UTC)
	h := newHarness(t, []PodState{warmPod("catalog-1", base.Add(-time.Minute))},
		map[string][]Scrape{"catalog-1": {
			{At: base, ServedTotal: 100, CPUSeconds: 1, Buckets: buckets(100)},
		}}, nil)

	if err := h.rec.Tick(context.Background()); err != nil {
		t.Fatalf("Tick() = %v", err)
	}
	for _, r := range h.sampleRows(t) {
		if r.P95Trace != nil {
			t.Errorf("the first tick has no window to difference against, so "+
				"no trace was computed; got %+v", r.P95Trace)
		}
	}
}
