package warmup

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// fakeClock drives the ramps' clock, which is the only reason the dial
// carries an injectable `now` at all: a real-time test of a 45s ramp
// would be unusable. It is mutex-guarded because the concurrency test
// advances it while requests are in flight.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// syncBuffer collects the stage lines. The dial guards its own writes,
// but a test reading while a request-path goroutine might still be
// writing needs its own lock too.
type syncBuffer struct {
	mu    sync.Mutex
	lines []string
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.lines = append(b.lines, strings.TrimSuffix(string(p), "\n"))
	return len(p), nil
}

func (b *syncBuffer) snapshot() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.lines...)
}

// timeRamp/requestRamp build a table without repeating the literal shape
// in every case below.
func timeRamp(pairs ...any) []TimePoint {
	out := make([]TimePoint, 0, len(pairs)/2)
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, TimePoint{At: pairs[i].(string), Capacity: pairs[i+1].(float64)})
	}
	return out
}

func requestRamp(pairs ...any) []RequestPoint {
	out := make([]RequestPoint, 0, len(pairs)/2)
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, RequestPoint{At: int64(pairs[i].(int)), Capacity: pairs[i+1].(float64)})
	}
	return out
}

// cpuOnly is the minimal valid config: the mandatory primary knob with a
// point below 1 (AD-25) and nothing else.
func cpuOnly(points ...any) Config {
	return Config{Enabled: true, CPU: &Ramp{RampByTime: timeRamp(points...)}}
}

func newTestDial(t *testing.T, cfg Config, clk *fakeClock) (*dial, *syncBuffer) {
	t.Helper()
	out := &syncBuffer{}
	d, err := newDial(context.Background(), "catalog", cfg, clk.now, out)
	if err != nil {
		t.Fatalf("newDial() error = %v, want nil", err)
	}
	return d, out
}

// okHandler records that it ran and returns 200 -- the "inner handler"
// whose own duration the dial measures.
func okHandler(ran *int32) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ran != nil {
			*ran++
		}
		w.WriteHeader(http.StatusOK)
	})
}

func do(h http.Handler) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/catalog/widget-1", nil))
	return rec
}

// approx compares two interpolated factors. Only the endpoints of a table
// are pinned exactly (axis.at returns them verbatim, so a converged ramp
// is never decided by float error); a mid-segment value is genuine
// floating-point arithmetic and is compared with a tolerance.
func approx(got, want float64) bool {
	const eps = 1e-9
	d := got - want
	return d < eps && d > -eps
}

// --- interpolation -------------------------------------------------------

// TestAxisAt_EndpointsPinnedAndMidSegmentInterpolated covers the
// before-first hold, both endpoints and a mid-segment value. The
// endpoints are pinned exactly rather than computed, so float error can
// never be what decides whether a ramp has converged -- the lesson
// cmd/profile-runner's expandRamp records at its own endpoint-pinning.
func TestAxisAt_EndpointsPinnedAndMidSegmentInterpolated(t *testing.T) {
	r, err := compileRamp(knobCPU, &Ramp{RampByTime: timeRamp("10s", 0.2, "20s", 0.6, "30s", 1.0)})
	if err != nil {
		t.Fatalf("compileRamp() error = %v, want nil", err)
	}
	a := r.byTime

	cases := []struct {
		name string
		at   float64
		want float64
	}{
		{"long before the first point", -100, 0.2},
		{"at the first point exactly", 10, 0.2},
		{"mid first segment", 15, 0.4},
		{"at an interior point exactly", 20, 0.6},
		{"mid last segment", 25, 0.8},
		{"at the last point exactly", 30, 1},
		{"long after the last point", 10000, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := a.at(tc.at); got != tc.want {
				t.Errorf("at(%v) = %v, want %v", tc.at, got, tc.want)
			}
		})
	}
}

// TestRampFactor_BothAxesTakeTheLower pins AD-25's rule that within one
// ramp a pod is only as warm as its less-advanced axis, and that the
// request axis may only ever lower the factor.
func TestRampFactor_BothAxesTakeTheLower(t *testing.T) {
	r, err := compileRamp(knobCPU, &Ramp{
		RampByTime:     timeRamp("0s", 0.5, "10s", 1.0),
		RampByRequests: requestRamp(0, 0.25, 100, 1.0),
	})
	if err != nil {
		t.Fatalf("compileRamp() error = %v, want nil", err)
	}

	// Time axis fully elapsed, request axis barely started: the request
	// axis holds the factor down.
	if got, want := r.factor(10*time.Second, 0), 0.25; got != want {
		t.Errorf("factor(elapsed=10s, handled=0) = %v, want %v (the request axis is the lower)", got, want)
	}
	// Request axis complete, time axis barely started: the time axis holds.
	if got, want := r.factor(0, 100), 0.5; got != want {
		t.Errorf("factor(elapsed=0, handled=100) = %v, want %v (the time axis is the lower)", got, want)
	}
	// Both complete.
	if got, want := r.factor(10*time.Second, 100), 1.0; got != want {
		t.Errorf("factor(elapsed=10s, handled=100) = %v, want %v", got, want)
	}
	if r.complete(10*time.Second, 99) {
		t.Error("complete(elapsed=10s, handled=99) = true, want false: the request axis has not reached its last point")
	}
	if !r.complete(10*time.Second, 100) {
		t.Error("complete(elapsed=10s, handled=100) = false, want true")
	}
}

// TestFactorsAt_KnobsAreIndependent pins the human's decision on Open
// Question 1: each knob carries its own ramp, because a cold cache and a
// cold JIT warm on separate clocks. At 10s the CPU ramp is done while the
// request-time ramp is still at 0.6.
func TestFactorsAt_KnobsAreIndependent(t *testing.T) {
	p, err := Config{
		Enabled:     true,
		CPU:         &Ramp{RampByTime: timeRamp("0s", 0.25, "10s", 1.0)},
		RequestTime: &Ramp{RampByTime: timeRamp("0s", 0.2, "20s", 1.0)},
	}.compile()
	if err != nil {
		t.Fatalf("compile() error = %v, want nil", err)
	}

	f := p.factorsAt(10*time.Second, 0)
	if f.cpu != 1 {
		t.Errorf("cpu factor at 10s = %v, want 1", f.cpu)
	}
	if !f.hasRequestTime || !approx(f.requestTime, 0.6) {
		t.Errorf("requestTime factor at 10s = %v (configured=%v), want 0.6", f.requestTime, f.hasRequestTime)
	}

	// The declared warm is the LATEST of the configured ramps, so a
	// completed CPU ramp is not enough on its own.
	if p.complete(10*time.Second, 0) {
		t.Error("complete at 10s = true, want false: the request-time ramp is still at 0.6")
	}
	if !p.complete(20*time.Second, 0) {
		t.Error("complete at 20s = false, want true: every ramp has reached capacity 1")
	}
}

// TestFactorsAt_StartupDelayHoldsEveryRampAtItsFirstPoint covers the
// matrix's startup-delay row: for the first 10s every ramp holds at its
// first point, then the ramps' clock starts.
func TestFactorsAt_StartupDelayHoldsEveryRampAtItsFirstPoint(t *testing.T) {
	cfg := Config{
		Enabled:      true,
		StartupDelay: "10s",
		CPU:          &Ramp{RampByTime: timeRamp("0s", 0.25, "20s", 1.0)},
	}
	p, err := cfg.compile()
	if err != nil {
		t.Fatalf("compile() error = %v, want nil", err)
	}

	clk := newFakeClock()
	d, _ := newTestDial(t, cfg, clk)

	for _, at := range []time.Duration{0, 5 * time.Second, 10 * time.Second} {
		clk.mu.Lock()
		clk.t = d.start.Add(at)
		clk.mu.Unlock()
		if got := p.factorsAt(d.elapsed(), 0).cpu; got != 0.25 {
			t.Errorf("cpu factor %s after start = %v, want 0.25 (held by the startup delay)", at, got)
		}
	}

	// The clock starts only after the delay: 10s of delay plus half the
	// 20s ramp is the ramp's midpoint, not its end.
	clk.mu.Lock()
	clk.t = d.start.Add(20 * time.Second)
	clk.mu.Unlock()
	if got, want := p.factorsAt(d.elapsed(), 0).cpu, 0.625; !approx(got, want) {
		t.Errorf("cpu factor 20s after start = %v, want %v (10s delay + 10s of a 20s ramp)", got, want)
	}
	if p.complete(d.elapsed(), 0) {
		t.Error("complete 20s after start = true, want false: the delay pushed the ramp's end to 30s")
	}
	clk.mu.Lock()
	clk.t = d.start.Add(30 * time.Second)
	clk.mu.Unlock()
	if !p.complete(d.elapsed(), 0) {
		t.Error("complete 30s after start = false, want true")
	}
}

// --- cost ----------------------------------------------------------------

// TestMiddleware_FirstRequestPaysNothingAndRecordsItsSample covers the
// matrix's first-request row: the cost is scaled by the pod's own EWMA of
// its inner handler, so with no sample yet there is nothing to scale.
func TestMiddleware_FirstRequestPaysNothingAndRecordsItsSample(t *testing.T) {
	clk := newFakeClock()
	d, _ := newTestDial(t, cpuOnly("0s", 0.01, "60s", 1.0), clk)

	var ran int32
	h := d.middleware(okHandler(&ran))

	start := time.Now()
	if rec := do(h); rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
	// At capacity 0.01 a scaled cost would be ~99x the handler's own
	// duration; a generous ceiling still catches a burn that happened.
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Errorf("first request took %s, want it to pay no warm-up cost at all", elapsed)
	}
	if ran != 1 {
		t.Errorf("inner handler ran %d times, want 1", ran)
	}
	if d.handlerCost() <= 0 {
		t.Error("handlerCost() = 0 after one request, want the sample to have been recorded for the next request")
	}
}

// TestMiddleware_BurnsExtraCPUScaledByTheCPUFactor asserts the burn's
// wall-clock floor directly. That the cost is CPU rather than sleep is
// proven by the mechanism (burnCPU busy-loops), not by a timing
// assertion, which is why only a lower bound is asserted here -- an upper
// bound would be flaky under load.
func TestMiddleware_BurnsExtraCPUScaledByTheCPUFactor(t *testing.T) {
	clk := newFakeClock()
	d, _ := newTestDial(t, cpuOnly("0s", 0.5, "60s", 1.0), clk)

	// Seed the EWMA directly: s is the pod's own measurement, and a test
	// that waited for it to converge from real handler durations would be
	// measuring the test harness.
	const seed = 20 * time.Millisecond
	d.observe(seed)

	h := d.middleware(okHandler(nil))

	start := time.Now()
	do(h)
	elapsed := time.Since(start)

	// f = 0.5 => (1/f - 1) * s = 1 * s.
	if want := seed; elapsed < want {
		t.Errorf("request took %s, want at least %s of extra CPU cost at capacity 0.5", elapsed, want)
	}
}

// TestMiddleware_RequestTimeKnobAddsItsOwnWait covers the matrix's
// request-time row: the wait is derived from that knob's own factor
// alone, never from the CPU factor. Here the CPU ramp is already at 1 and
// the request-time ramp is at 0.5, so the only cost is the wait.
func TestMiddleware_RequestTimeKnobAddsItsOwnWait(t *testing.T) {
	clk := newFakeClock()
	cfg := Config{
		Enabled:     true,
		CPU:         &Ramp{RampByTime: timeRamp("0s", 0.5, "1s", 1.0)},
		RequestTime: &Ramp{RampByTime: timeRamp("0s", 0.5, "60s", 1.0)},
	}
	d, _ := newTestDial(t, cfg, clk)
	clk.advance(2 * time.Second) // past the CPU ramp, inside the request-time ramp

	const seed = 20 * time.Millisecond
	d.observe(seed)

	f := d.plan.factorsAt(d.elapsed(), 0)
	if f.cpu != 1 {
		t.Fatalf("cpu factor = %v, want 1 (its ramp is complete, so it must impose no cost here)", f.cpu)
	}
	if f.requestTime >= 1 {
		t.Fatalf("requestTime factor = %v, want below 1", f.requestTime)
	}

	// The wait comes from the request-time factor alone. Deriving the
	// expectation from that factor, rather than from the CPU factor of 1,
	// is the whole assertion: a dial that reused the CPU factor would add
	// no wait at all here.
	want := extraCost(f.requestTime, seed)
	if want <= 0 {
		t.Fatalf("expected request-time cost = %s, want a positive wait", want)
	}

	h := d.middleware(okHandler(nil))
	start := time.Now()
	do(h)
	if elapsed := time.Since(start); elapsed < want {
		t.Errorf("request took %s, want at least %s of request-time cost at capacity %v", elapsed, want, f.requestTime)
	}
}

// TestMiddleware_CostStopsWhenTheClientGivesUp covers the matrix's
// cancellation row: a client that gives up mid-cost stops paying
// promptly, and the handler still runs as it would today.
func TestMiddleware_CostStopsWhenTheClientGivesUp(t *testing.T) {
	clk := newFakeClock()
	cfg := Config{
		Enabled:     true,
		CPU:         &Ramp{RampByTime: timeRamp("0s", 0.5, "60s", 1.0)},
		RequestTime: &Ramp{RampByTime: timeRamp("0s", 0.5, "60s", 1.0)},
	}
	d, _ := newTestDial(t, cfg, clk)

	// A seed large enough that paying the full cost (a 5s burn plus a 5s
	// wait) would blow any sane bound.
	d.observe(5 * time.Second)

	var ran int32
	h := d.middleware(okHandler(&ran))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodGet, "/catalog/widget-1", nil).WithContext(ctx)

	done := make(chan time.Duration, 1)
	go func() {
		start := time.Now()
		h.ServeHTTP(httptest.NewRecorder(), req)
		done <- time.Since(start)
	}()

	select {
	case elapsed := <-done:
		if elapsed > 2*time.Second {
			t.Errorf("cancelled request took %s, want the burn and wait to stop promptly", elapsed)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancelled request did not return: the burn or the wait ignored the cancelled context")
	}
	if ran != 1 {
		t.Errorf("inner handler ran %d times, want 1 -- cancelling the cost must not change whether the handler runs", ran)
	}
}

// --- warm ----------------------------------------------------------------

// TestMiddleware_DeclaresWarmOnceAndThenShortCircuits covers two matrix
// rows at once: `warm` is logged exactly once, and afterwards the dial
// short-circuits on one atomic read rather than re-reading the ramps. The
// clock is wound back after the transition, which only a latched
// short-circuit survives.
func TestMiddleware_DeclaresWarmOnceAndThenShortCircuits(t *testing.T) {
	clk := newFakeClock()
	d, out := newTestDial(t, cpuOnly("0s", 0.01, "30s", 1.0), clk)
	d.observe(50 * time.Millisecond)

	h := d.middleware(okHandler(nil))

	clk.advance(30 * time.Second)
	do(h)
	if !d.warm.Load() {
		t.Fatal("warm = false after a request past the ramp's last point, want true")
	}

	lines := out.snapshot()
	if len(lines) != 2 {
		t.Fatalf("stage lines = %d (%v), want 2: one ready-warming and one warm", len(lines), lines)
	}

	// Wind the clock back to the start of the ramp. A dial that re-read
	// its tables would burn ~99x the seeded 50ms here; the latch must
	// make this request free.
	clk.mu.Lock()
	clk.t = d.start
	clk.mu.Unlock()

	start := time.Now()
	for i := 0; i < 20; i++ {
		do(h)
	}
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Errorf("20 requests after warm took %s, want the atomic short-circuit to make them free", elapsed)
	}
	if got := out.snapshot(); len(got) != 2 {
		t.Errorf("stage lines = %d (%v), want warm logged exactly once", len(got), got)
	}
}

// TestMiddleware_WarmWaitsForTheLatestRamp covers the matrix's
// one-ramp-still-warming row: with the CPU ramp complete and the
// request-time ramp at 0.6 the pod is not yet warm.
func TestMiddleware_WarmWaitsForTheLatestRamp(t *testing.T) {
	clk := newFakeClock()
	cfg := Config{
		Enabled:     true,
		CPU:         &Ramp{RampByTime: timeRamp("0s", 0.5, "10s", 1.0)},
		RequestTime: &Ramp{RampByTime: timeRamp("0s", 0.2, "20s", 1.0)},
	}
	d, out := newTestDial(t, cfg, clk)
	d.observe(time.Millisecond)
	h := d.middleware(okHandler(nil))

	clk.advance(10 * time.Second)
	do(h)
	if d.warm.Load() {
		t.Error("warm = true with the request-time ramp still at 0.6, want false")
	}

	clk.advance(10 * time.Second)
	do(h)
	if !d.warm.Load() {
		t.Error("warm = false once every ramp has reached capacity 1, want true")
	}
	if got := out.snapshot(); len(got) != 2 {
		t.Fatalf("stage lines = %d (%v), want 2", len(got), got)
	}
}

// TestMiddleware_WarmWaitsForTheRequestAxis covers the request axis
// driving the declaration: the time axis is done, but until the
// configured number of requests has been handled the ramp is not
// complete.
func TestMiddleware_WarmWaitsForTheRequestAxis(t *testing.T) {
	clk := newFakeClock()
	cfg := Config{
		Enabled: true,
		CPU: &Ramp{
			RampByTime:     timeRamp("0s", 0.5, "1s", 1.0),
			RampByRequests: requestRamp(0, 0.5, 5, 1.0),
		},
	}
	d, _ := newTestDial(t, cfg, clk)
	d.observe(time.Millisecond)
	h := d.middleware(okHandler(nil))

	clk.advance(time.Second)
	for i := 0; i < 4; i++ {
		do(h)
		if d.warm.Load() {
			t.Fatalf("warm = true after %d request(s), want false until 5 have been handled", i+1)
		}
	}
	do(h)
	if !d.warm.Load() {
		t.Error("warm = false after 5 requests with the time axis complete, want true")
	}
}

// --- stage logs ----------------------------------------------------------

// TestStageLines_AreJSONInTheSharedVocabulary pins the wire contract
// Story 5's parser reads: one JSON line per stage change, `stage` spelled
// exactly from AD-24's four-stage vocabulary, `capacity_factor` carrying
// one entry per configured knob, and the dial's claim marked declared
// rather than measured.
func TestStageLines_AreJSONInTheSharedVocabulary(t *testing.T) {
	clk := newFakeClock()
	cfg := Config{
		Enabled:      true,
		StartupDelay: "5s",
		CPU:          &Ramp{RampByTime: timeRamp("0s", 0.25, "10s", 1.0)},
		RequestTime:  &Ramp{RampByTime: timeRamp("0s", 0.5, "10s", 1.0)},
	}
	d, out := newTestDial(t, cfg, clk)
	d.observe(time.Millisecond)
	h := d.middleware(okHandler(nil))

	clk.advance(15 * time.Second)
	do(h)

	lines := out.snapshot()
	if len(lines) != 2 {
		t.Fatalf("stage lines = %d (%v), want 2", len(lines), lines)
	}

	type parsed struct {
		TS       string             `json:"ts"`
		Service  string             `json:"service"`
		Pod      string             `json:"pod"`
		Stage    string             `json:"stage"`
		Source   string             `json:"source"`
		Capacity map[string]float64 `json:"capacity_factor"`
		Detail   string             `json:"detail"`
	}

	wantStages := []string{StageReadyWarming, StageWarm}
	for i, line := range lines {
		var got parsed
		if err := json.Unmarshal([]byte(line), &got); err != nil {
			t.Fatalf("line %d is not JSON (%q): %v", i, line, err)
		}
		if got.Stage != wantStages[i] {
			t.Errorf("line %d stage = %q, want %q", i, got.Stage, wantStages[i])
		}
		if got.Service != "catalog" {
			t.Errorf("line %d service = %q, want %q", i, got.Service, "catalog")
		}
		if got.Pod == "" {
			t.Errorf("line %d has no pod", i)
		}
		if got.Source != SourceDeclared {
			t.Errorf("line %d source = %q, want %q -- measurement is the sole authority on warm", i, got.Source, SourceDeclared)
		}
		if _, err := time.Parse(time.RFC3339Nano, got.TS); err != nil {
			t.Errorf("line %d ts = %q, want an RFC3339 timestamp: %v", i, got.TS, err)
		}
		if !strings.HasSuffix(got.TS, "Z") {
			t.Errorf("line %d ts = %q, want UTC", i, got.TS)
		}
		if len(got.Capacity) != 2 {
			t.Errorf("line %d capacity_factor = %v, want one entry per configured knob", i, got.Capacity)
		}
		if got.Detail == "" {
			t.Errorf("line %d has no detail: the dial's own sub-detail belongs beside the stage, not as a stage of its own", i)
		}
	}

	// The startup delay holds every ramp at its first point, so the
	// opening line reports the first points rather than 1.
	var first parsed
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil {
		t.Fatalf("unmarshal first line: %v", err)
	}
	if first.Capacity[knobCPU] != 0.25 || first.Capacity[knobRequestTime] != 0.5 {
		t.Errorf("ready-warming capacity_factor = %v, want cpu 0.25 / requestTime 0.5", first.Capacity)
	}
	if !strings.Contains(first.Detail, "5s") {
		t.Errorf("ready-warming detail = %q, want it to name the startup delay", first.Detail)
	}

	var last parsed
	if err := json.Unmarshal([]byte(lines[1]), &last); err != nil {
		t.Fatalf("unmarshal second line: %v", err)
	}
	if last.Capacity[knobCPU] != 1 || last.Capacity[knobRequestTime] != 1 {
		t.Errorf("warm capacity_factor = %v, want both knobs at 1", last.Capacity)
	}
}

// TestStageVocabulary_SpelledExactlyOnce guards the spellings themselves:
// Story 5's parser and CAP-3's report read these strings, and a typo in
// one of them is a silent mismatch between two components that both
// believe they share one vocabulary (AD-24).
func TestStageVocabulary_SpelledExactlyOnce(t *testing.T) {
	want := map[string]string{
		StagePending:      "pending",
		StageStarting:     "starting",
		StageReadyWarming: "ready-warming",
		StageWarm:         "warm",
	}
	for got, exact := range want {
		if got != exact {
			t.Errorf("stage constant = %q, want %q", got, exact)
		}
	}
	if len(want) != 4 {
		t.Errorf("stage vocabulary has %d distinct spellings, want exactly 4", len(want))
	}
}

// --- load and validate ---------------------------------------------------

// TestLoad_RejectsUnknownKeys covers the matrix's bad-config-in-the-pod
// row for the half the guards cannot see: a misspelled key must be
// rejected, not ignored, or the pod runs a different curve than the one
// written with nothing saying so.
func TestLoad_RejectsUnknownKeys(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "warmup.yaml")
	body := "enabled: true\ncpu:\n  rampByTimes:\n    - {at: 0s, capacity: 0.5}\n    - {at: 10s, capacity: 1.0}\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	_, err := Load(path)
	if err == nil {
		t.Fatal("Load() error = nil, want a strict-parse rejection of the misspelled key")
	}
	if !strings.Contains(err.Error(), "rampByTimes") {
		t.Errorf("Load() error = %v, want it to name the unknown key", err)
	}
}

func TestLoad_MissingFile(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "absent.yaml")); err == nil {
		t.Fatal("Load() error = nil, want an error for a missing file")
	}
}

// TestLoad_RoundTripsAValidConfig proves the on-disk shape the chart
// renders is the shape this package reads.
func TestLoad_RoundTripsAValidConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "warmup.yaml")
	body := strings.Join([]string{
		"enabled: true",
		"startupDelay: 5s",
		"startupBurn: 2s",
		"cpu:",
		"  rampByTime:",
		"  - at: 0s",
		"    capacity: 0.25",
		"  - at: 45s",
		"    capacity: 1",
		"  rampByRequests:",
		"  - at: 0",
		"    capacity: 0.25",
		"  - at: 500",
		"    capacity: 1",
		"requestTime:",
		"  rampByTime:",
		"  - at: 0s",
		"    capacity: 0.5",
		"  - at: 20s",
		"    capacity: 1",
		"",
	}, "\n")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v, want nil", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error = %v, want nil", err)
	}
	if cfg.StartupDelay != "5s" || cfg.StartupBurn != "2s" || len(cfg.CPU.RampByTime) != 2 || len(cfg.CPU.RampByRequests) != 2 || len(cfg.RequestTime.RampByTime) != 2 {
		t.Errorf("Load() = %+v, want the full shape preserved", cfg)
	}
}

// TestValidate_Rejections is the load-time half of AD-25's doubly-
// enforced rules, and the counterpart to chart_test.go's guard cases:
// every row here is a configuration that renders or parses cleanly and
// then defeats the dial's purpose silently.
func TestValidate_Rejections(t *testing.T) {
	cases := []struct {
		name     string
		cfg      Config
		wantText string
	}{
		{
			name:     "disabled",
			cfg:      Config{CPU: &Ramp{RampByTime: timeRamp("0s", 0.5, "10s", 1.0)}},
			wantText: "enabled",
		},
		{
			name:     "no cpu ramp at all",
			cfg:      Config{Enabled: true},
			wantText: "cpu",
		},
		{
			name:     "request-time knob alone",
			cfg:      Config{Enabled: true, RequestTime: &Ramp{RampByTime: timeRamp("0s", 0.5, "10s", 1.0)}},
			wantText: "cpu",
		},
		{
			name: "cpu table is a legal no-op",
			cfg: Config{
				Enabled:     true,
				CPU:         &Ramp{RampByTime: timeRamp("0s", 1.0, "10s", 1.0)},
				RequestTime: &Ramp{RampByTime: timeRamp("0s", 0.5, "10s", 1.0)},
			},
			wantText: "no-op",
		},
		{
			name:     "capacity zero",
			cfg:      cpuOnly("0s", 0.0, "10s", 1.0),
			wantText: "cpu.rampByTime[0].capacity",
		},
		{
			name:     "capacity above one",
			cfg:      cpuOnly("0s", 1.5, "10s", 1.0),
			wantText: "cpu.rampByTime[0].capacity",
		},
		{
			name:     "fewer than two points",
			cfg:      cpuOnly("0s", 0.5),
			wantText: "at least 2",
		},
		{
			name:     "points out of order",
			cfg:      cpuOnly("10s", 0.5, "5s", 1.0),
			wantText: "strictly increasing",
		},
		{
			name:     "capacity goes backwards",
			cfg:      cpuOnly("0s", 0.9, "5s", 0.5, "10s", 1.0),
			wantText: "out of order",
		},
		{
			name:     "ramp never reaches warm",
			cfg:      cpuOnly("0s", 0.5, "10s", 0.8),
			wantText: "converge to warm",
		},
		{
			name: "request axis without a time axis",
			cfg: Config{
				Enabled: true,
				CPU:     &Ramp{RampByRequests: requestRamp(0, 0.5, 100, 1.0)},
			},
			wantText: "rampByTime",
		},
		{
			name:     "unparseable point",
			cfg:      cpuOnly("soon", 0.5, "10s", 1.0),
			wantText: "not a valid duration",
		},
		{
			name:     "negative startup delay",
			cfg:      Config{Enabled: true, StartupDelay: "-5s", CPU: &Ramp{RampByTime: timeRamp("0s", 0.5, "10s", 1.0)}},
			wantText: "startupDelay",
		},
		{
			name:     "unparseable startup delay",
			cfg:      Config{Enabled: true, StartupDelay: "soon", CPU: &Ramp{RampByTime: timeRamp("0s", 0.5, "10s", 1.0)}},
			wantText: "startupDelay",
		},
		{
			name:     "negative startup burn",
			cfg:      Config{Enabled: true, StartupBurn: "-5s", CPU: &Ramp{RampByTime: timeRamp("0s", 0.5, "10s", 1.0)}},
			wantText: "startupBurn",
		},
		{
			name:     "unparseable startup burn",
			cfg:      Config{Enabled: true, StartupBurn: "soon", CPU: &Ramp{RampByTime: timeRamp("0s", 0.5, "10s", 1.0)}},
			wantText: "startupBurn",
		},
		{
			name: "request-time ramp is a cost-free no-op",
			cfg: Config{
				Enabled:     true,
				CPU:         &Ramp{RampByTime: timeRamp("0s", 0.5, "10s", 1.0)},
				RequestTime: &Ramp{RampByTime: timeRamp("0s", 1.0, "60s", 1.0)},
			},
			wantText: "requestTime",
		},
		{
			name: "request-time ramp never reaches warm",
			cfg: Config{
				Enabled:     true,
				CPU:         &Ramp{RampByTime: timeRamp("0s", 0.5, "10s", 1.0)},
				RequestTime: &Ramp{RampByTime: timeRamp("0s", 0.5, "10s", 0.9)},
			},
			wantText: "requestTime.rampByTime",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.cfg.Validate()
			if err == nil {
				t.Fatalf("Validate() error = nil, want a rejection naming %q", tc.wantText)
			}
			if !strings.Contains(err.Error(), tc.wantText) {
				t.Errorf("Validate() error = %v, want it to name %q", err, tc.wantText)
			}
			// And New must refuse the same config, so a bad file cannot
			// reach a served listener.
			if _, nerr := New(context.Background(), "catalog", tc.cfg); nerr == nil {
				t.Error("New() error = nil, want the same rejection Validate gives")
			}
		})
	}
}

// TestValidate_AcceptsACPUTableWhoseCostComesFromTheRequestAxis pins the
// one subtlety of the no-op rule: where both axes are configured the
// factor is their minimum, so a time axis of all 1s is fine as long as
// the request axis imposes real cost.
func TestValidate_AcceptsACPUTableWhoseCostComesFromTheRequestAxis(t *testing.T) {
	cfg := Config{
		Enabled: true,
		CPU: &Ramp{
			RampByTime:     timeRamp("0s", 1.0, "45s", 1.0),
			RampByRequests: requestRamp(0, 0.25, 500, 1.0),
		},
	}
	if err := cfg.Validate(); err != nil {
		t.Errorf("Validate() error = %v, want nil: the request axis supplies the cost", err)
	}
}

// TestMiddleware_NotInstalledWhenTheFlagIsEmpty pins the dial-off
// contract at its single source: an empty --warmup-config means the
// middleware is not installed at all, not installed as a pass-through.
func TestMiddleware_NotInstalledWhenTheFlagIsEmpty(t *testing.T) {
	mw, err := Middleware(context.Background(), "catalog", "")
	if err != nil {
		t.Fatalf("Middleware() error = %v, want nil", err)
	}
	if len(mw) != 0 {
		t.Errorf("Middleware() returned %d middleware for an empty path, want none", len(mw))
	}
}

func TestMiddleware_ReportsABadFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "warmup.yaml")
	if err := os.WriteFile(path, []byte("enabled: true\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	if _, err := Middleware(context.Background(), "catalog", path); err == nil {
		t.Fatal("Middleware() error = nil, want the missing mandatory CPU ramp to fail fast at startup")
	}
}

// --- concurrency ---------------------------------------------------------

// TestMiddleware_ConcurrentRequestsWhileTheClockAdvances is the -race
// case. The dial carries four pieces of shared mutable state (the warm
// latch, the request counter, the EWMA and the log writer) and crosses
// the warm boundary under concurrency, which is exactly the shape of the
// WaitGroup-reuse and ticker panics this project's own history records as
// only -race plus a stress case having caught.
func TestMiddleware_ConcurrentRequestsWhileTheClockAdvances(t *testing.T) {
	clk := newFakeClock()
	cfg := Config{
		Enabled: true,
		CPU: &Ramp{
			RampByTime:     timeRamp("0s", 0.5, "100ms", 1.0),
			RampByRequests: requestRamp(0, 0.5, 200, 1.0),
		},
		RequestTime: &Ramp{RampByTime: timeRamp("0s", 0.9, "100ms", 1.0)},
	}
	d, out := newTestDial(t, cfg, clk)
	// A tiny seed keeps the cost real but the test fast.
	d.observe(50 * time.Microsecond)

	h := d.middleware(okHandler(nil))

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 40; j++ {
				do(h)
			}
		}()
	}
	// Advance the ramps' clock underneath the in-flight requests, so the
	// warm boundary is crossed concurrently rather than between requests.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for j := 0; j < 50; j++ {
			clk.advance(5 * time.Millisecond)
		}
	}()
	wg.Wait()

	if !d.warm.Load() {
		t.Error("warm = false after 640 requests past both ramps, want true")
	}
	if got := out.snapshot(); len(got) != 2 {
		t.Errorf("stage lines = %d (%v), want exactly 2 however many requests crossed the boundary together", len(got), got)
	}
}

// TestStageLines_OpeningLineReportsTheFirstPointExactly runs against the
// real clock on purpose: with a frozen fake clock the opening line lands
// at the ramps' clock zero whatever the code does, so only a real clock
// catches the drift this pins. The line is emitted a few hundred
// nanoseconds after the dial's start, and reading the factor at "now"
// rather than at the ramps' own zero turned a configured 0.05 into
// 0.0500000081 in the live check's logs -- noise in a record a tool
// parses and a report overlays against a measured curve.
func TestStageLines_OpeningLineReportsTheFirstPointExactly(t *testing.T) {
	out := &syncBuffer{}
	if _, err := newDial(context.Background(), "catalog", cpuOnly("0s", 0.05, "600s", 1.0), time.Now, out); err != nil {
		t.Fatalf("newDial() error = %v, want nil", err)
	}

	lines := out.snapshot()
	if len(lines) != 1 {
		t.Fatalf("stage lines = %d (%v), want 1", len(lines), lines)
	}
	var got struct {
		Capacity map[string]float64 `json:"capacity_factor"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &got); err != nil {
		t.Fatalf("line is not JSON (%q): %v", lines[0], err)
	}
	if got.Capacity[knobCPU] != 0.05 {
		t.Errorf("ready-warming capacity_factor[cpu] = %v, want exactly 0.05 (the table's own first point)", got.Capacity[knobCPU])
	}
}

// cpuSeconds reads this process's own consumed CPU time (user + system).
// Used as a lower bound only, which is this package's convention for any
// assertion about the burn: an upper bound would be flaky under load.
func cpuSeconds(t *testing.T) float64 {
	t.Helper()
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		t.Fatalf("getrusage: %v", err)
	}
	return float64(ru.Utime.Sec) + float64(ru.Utime.Usec)/1e6 +
		float64(ru.Stime.Sec) + float64(ru.Stime.Usec)/1e6
}

// TestMiddleware_BurnActuallyConsumesCPU is the only assertion in the
// suite that can tell the mandatory primary knob from a sleep. Every
// other test about the cost measures wall-clock, so replacing burnCPU's
// loop with waitFor(ctx, budget) passes all of them -- and that
// substitution is precisely the mechanism AD-25 rejects, because a wait
// raises latency without raising CPU use, so served-rate-per-CPU rises
// and a cold pod reads as warm.
//
// Lower bound only, and a loose one: the test process is doing other
// work, the burn's budget is wall-clock rather than CPU-seconds (see
// burnCPU), and a descheduled or throttled goroutine legitimately
// consumes less than its budget. A sleep would consume approximately
// none of it, which is the gap this is sized to catch.
func TestMiddleware_BurnActuallyConsumesCPU(t *testing.T) {
	clk := newFakeClock()
	d, _ := newTestDial(t, cpuOnly("0s", 0.5, "600s", 1.0), clk)

	const seed = 200 * time.Millisecond
	d.observe(seed)

	h := d.middleware(okHandler(nil))

	before := cpuSeconds(t)
	wall := time.Now()
	do(h)
	elapsed := time.Since(wall)
	spent := cpuSeconds(t) - before

	// f = 0.5 => the budget is one seed's worth of CPU.
	if elapsed < seed {
		t.Fatalf("request took %s of wall clock, want at least %s -- the cost did not happen at all", elapsed, seed)
	}
	if want := seed.Seconds() / 4; spent < want {
		t.Errorf("the request consumed %.3fs of process CPU, want at least %.3fs: the cost must be CPU the pod actually burns, not a wait (a wait would consume ~0 and still pass every wall-clock assertion in this file)", spent, want)
	}
}

// TestMiddleware_HandlerCostDoesNotCompound pins the invariant that makes
// the cost model stable: the EWMA measures the inner handler ONLY, with
// this request's own burn excluded, because `inner` is taken after the
// cost block. Move that line above the cost block and every other test
// still passes, while the estimate becomes a recurrence in its own
// output -- at capacity f and alpha a, e' = e * (1 + a*(1/f - 2)), which
// grows for any f below 0.5 and leaves a pod's per-request cost climbing
// without bound for as long as it is warming.
//
// Capacity 0.25 is chosen for that reason. The concurrency test above
// runs at 0.5, which is the recurrence's fixed point, so it cannot see
// this at all: at 0.5 a compounding estimate is merely wrong, not
// divergent.
func TestMiddleware_HandlerCostDoesNotCompound(t *testing.T) {
	clk := newFakeClock()
	d, _ := newTestDial(t, cpuOnly("0s", 0.25, "600s", 1.0), clk)

	const seed = time.Millisecond
	d.observe(seed)

	h := d.middleware(okHandler(nil))
	for i := 0; i < 20; i++ {
		do(h)
	}

	// The handler itself does nothing measurable, so a correct EWMA
	// decays toward zero from the seed. The bound is generous -- this
	// asserts "bounded", not a particular value -- but a compounding
	// estimate is ~86x the seed by request 20.
	if got, limit := d.handlerCost(), 4*seed; got > limit {
		t.Errorf("handlerCost() = %s after 20 requests at capacity 0.25, want at most %s: the estimate is compounding on the dial's own cost instead of measuring the inner handler", got, limit)
	}
}

// --- startup CPU burn ----------------------------------------------------

// burnFigures pulls the two figures the ready-warming line reports about
// the startup burn apart. They are deliberately two different
// measurements -- the CPU-seconds CONFIGURED (what the chart's guard
// divided by the CPU limit) and the wall clock the burn actually SPENT --
// so a record that prints either of them twice, or swaps them, must fail
// rather than look plausible.
//
// The unit alternation spells the microsecond both ways Go and the chart
// accept (`µs`, which Duration.String() prints, and `us`), so the two
// halves of this story agree on one set of spellings.
var burnFigures = regexp.MustCompile(`([0-9.]+(?:ns|µs|us|ms|h|m|s)) of CPU time configured, ([0-9.]+(?:ns|µs|us|ms|h|m|s)) of wall clock spent`)

// abandonedFigures is the same for a cancelled burn, whose line carries
// the configured figure plus TWO measured ones.
var abandonedFigures = regexp.MustCompile(`([0-9.]+(?:ns|µs|us|ms|h|m|s)) of CPU time consumed, ([0-9.]+(?:ns|µs|us|ms|h|m|s)) of wall clock spent`)

// burnConfig is cpuOnly plus a startup burn. The ramp's last point is far
// out so the dial cannot converge while a burn test is running.
func burnConfig(burn string) Config {
	cfg := cpuOnly("0s", 0.25, "600s", 1.0)
	cfg.StartupBurn = burn
	return cfg
}

// TestStartupBurn_RunsOnceBeforeServingAndConsumesRealCPU is the burn's
// core behavioural assertion: newDial blocks for it, it consumes real
// process CPU rather than waiting, it is over before any request is
// served, and it is recorded once in the ready-warming line with both of
// its figures.
//
// What the CPU lower bound can and cannot catch: on a completely idle
// machine a WALL-CLOCK-bounded loop handed the same figure would also
// consume about that much CPU and pass. Under any contention or CFS
// throttling it would not -- it would return having consumed a fraction
// of the figure -- while the metered loop still delivers the whole
// budget. That is the regression this guards, and it is why the figure is
// CPU-seconds in the first place: the chart's probe-budget guard converts
// it to wall clock by dividing by the rendered CPU limit (AD-26), which
// is only the true conversion against a metered burn.
func TestStartupBurn_RunsOnceBeforeServingAndConsumesRealCPU(t *testing.T) {
	const budget = 200 * time.Millisecond
	clk := newFakeClock()

	before := cpuSeconds(t)
	wallStart := time.Now()
	d, out := newTestDial(t, burnConfig(budget.String()), clk)
	wall := time.Since(wallStart)
	spent := cpuSeconds(t) - before

	// The kernel's CPU accounting is tick-granular, so the bound is the
	// budget less one generous tick rather than the budget exactly.
	if want := (budget - 20*time.Millisecond).Seconds(); spent < want {
		t.Errorf("the startup burn consumed %.3fs of process CPU, want at least %.3fs: the burn must be CPU the pod actually burns, not a wait", spent, want)
	}
	// One goroutine cannot consume more CPU than wall clock, so a burn
	// that really consumed its budget must have taken at least that long.
	if wall < budget-20*time.Millisecond {
		t.Errorf("newDial() returned after %s, want at least about %s: the burn must block before the caller has a handler to serve with", wall, budget)
	}

	lines := out.snapshot()
	if len(lines) != 1 {
		t.Fatalf("stage lines = %d (%v), want exactly 1 (ready-warming)", len(lines), lines)
	}
	var first struct {
		Stage  string `json:"stage"`
		Detail string `json:"detail"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil {
		t.Fatalf("line is not JSON (%q): %v", lines[0], err)
	}
	if first.Stage != StageReadyWarming {
		t.Errorf("stage = %q, want %q", first.Stage, StageReadyWarming)
	}
	if strings.Contains(first.Detail, "ABANDONED") {
		t.Errorf("detail = %q, want a completed burn reported as completed", first.Detail)
	}
	m := burnFigures.FindStringSubmatch(first.Detail)
	if m == nil {
		t.Fatalf("detail = %q, want it to report the burn's configured CPU-seconds and the wall clock it took", first.Detail)
	}
	if m[1] != budget.String() {
		t.Errorf("detail reports %q as the configured CPU-seconds, want %q", m[1], budget)
	}
	if m[1] == m[2] {
		t.Errorf("detail reports the same figure (%q) as both the configured CPU-seconds and the measured wall clock; the two are different measurements and printing one of them twice hides the conversion the chart's guard assumes", m[1])
	}
	gotWall, err := time.ParseDuration(m[2])
	if err != nil {
		t.Fatalf("detail's wall-clock figure %q is not a duration: %v", m[2], err)
	}
	// One goroutine's wall clock is never below the CPU time it burned,
	// up to the kernel's tick-granular accounting -- so a figure well
	// below the budget means the two were swapped or mismeasured.
	if gotWall < budget-20*time.Millisecond {
		t.Errorf("detail reports %s of wall clock for a %s CPU burn, want at least about the CPU time -- the two figures look swapped", gotWall, budget)
	}

	// And the burn ran ONCE, at startup: it is not on the request path,
	// so no request pays it again and no further line reports it.
	h := d.middleware(okHandler(nil))
	for i := 0; i < 3; i++ {
		start := time.Now()
		do(h)
		if took := time.Since(start); took > budget/2 {
			t.Fatalf("request %d took %s, want well under the %s burn: the startup burn must run once at startup, never per request", i, took, budget)
		}
	}
	for _, line := range out.snapshot()[1:] {
		if strings.Contains(line, "CPU time configured") {
			t.Errorf("a later stage line reports the startup burn again: %q", line)
		}
	}
}

// TestStartupBurn_StopsWhenItsContextIsCancelled is the invariant that
// keeps a long burn from outliving its process. The burn blocks with the
// listener already bound and nothing answering it, so a SIGTERM that
// reached nothing would hold the pod for the whole budget -- and an
// abandoned burn must never be recorded as a finished one, because that
// stage line is the record Story 5's parser reads.
func TestStartupBurn_StopsWhenItsContextIsCancelled(t *testing.T) {
	// A budget no machine finishes inside this test's patience, so a
	// prompt return can only come from cancellation.
	const budget = 120 * time.Second

	t.Run("cancelled before it starts", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		out := &syncBuffer{}
		start := time.Now()
		d, err := newDial(ctx, "catalog", burnConfig(budget.String()), newFakeClock().now, out)
		took := time.Since(start)
		if err != nil {
			t.Fatalf("newDial() error = %v, want nil: a cancelled burn still yields a usable dial", err)
		}
		if d == nil {
			t.Fatal("newDial() returned no dial")
		}
		if took > 5*time.Second {
			t.Errorf("newDial() took %s with an already-cancelled context, want a prompt return", took)
		}
		assertAbandonedBurn(t, out, budget)
	})

	t.Run("cancelled mid-burn", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			time.Sleep(100 * time.Millisecond)
			cancel()
		}()

		out := &syncBuffer{}
		start := time.Now()
		if _, err := newDial(ctx, "catalog", burnConfig(budget.String()), newFakeClock().now, out); err != nil {
			t.Fatalf("newDial() error = %v, want nil", err)
		}
		if took := time.Since(start); took > 10*time.Second {
			t.Errorf("newDial() took %s after its context was cancelled 100ms in, want a prompt stop", took)
		}
		assertAbandonedBurn(t, out, budget)
	})
}

// assertAbandonedBurn checks the one thing a cancelled burn must not do:
// claim it finished.
func assertAbandonedBurn(t *testing.T, out *syncBuffer, configured time.Duration) {
	t.Helper()
	lines := out.snapshot()
	if len(lines) != 1 {
		t.Fatalf("stage lines = %d (%v), want exactly 1", len(lines), lines)
	}
	var got struct {
		Detail string `json:"detail"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &got); err != nil {
		t.Fatalf("line is not JSON (%q): %v", lines[0], err)
	}
	if strings.Contains(got.Detail, "ran to completion") {
		t.Errorf("detail = %q, want an abandoned burn NOT reported as a completed one", got.Detail)
	}
	if !strings.Contains(got.Detail, "ABANDONED") {
		t.Errorf("detail = %q, want it to say the burn was abandoned", got.Detail)
	}
	if !strings.Contains(got.Detail, configured.String()) {
		t.Errorf("detail = %q, want it to name the %s configured", got.Detail, configured)
	}

	// An abandoned burn reports three figures, and the two MEASURED ones
	// have to be told apart: swapping burn.consumed and burn.wall in the
	// Sprintf would otherwise pass every assertion above.
	m := abandonedFigures.FindStringSubmatch(got.Detail)
	if m == nil {
		t.Fatalf("detail = %q, want it to report the CPU time consumed and the wall clock spent", got.Detail)
	}
	consumed, err := time.ParseDuration(m[1])
	if err != nil {
		t.Fatalf("detail's consumed-CPU figure %q is not a duration: %v", m[1], err)
	}
	wall, err := time.ParseDuration(m[2])
	if err != nil {
		t.Fatalf("detail's wall-clock figure %q is not a duration: %v", m[2], err)
	}
	if m[1] == m[2] {
		t.Errorf("detail reports the same figure (%q) as both the CPU time consumed and the wall clock spent; they are different measurements", m[1])
	}
	// One goroutine's wall clock is never below the CPU time it burned,
	// up to the kernel's tick-granular accounting -- so a wall figure
	// materially under the consumed figure means the two were swapped.
	if wall < consumed-20*time.Millisecond {
		t.Errorf("detail reports %s of wall clock against %s of CPU time consumed; wall clock cannot be below CPU time for one goroutine, so the two look swapped", wall, consumed)
	}
}

// TestStartupBurn_AbsentWhenUnconfiguredOrZero pins the off position of
// this knob at both of its spellings: no key at all, and an explicit 0s.
// Neither may burn anything, and neither may add a word to the
// ready-warming line -- with no burn configured, startup is today's.
func TestStartupBurn_AbsentWhenUnconfiguredOrZero(t *testing.T) {
	for _, burn := range []string{"", "0s"} {
		name := burn
		if name == "" {
			name = "absent"
		}
		t.Run(name, func(t *testing.T) {
			out := &syncBuffer{}
			start := time.Now()
			if _, err := newDial(context.Background(), "catalog", burnConfig(burn), newFakeClock().now, out); err != nil {
				t.Fatalf("newDial() error = %v, want nil", err)
			}
			if took := time.Since(start); took > 500*time.Millisecond {
				t.Errorf("newDial() took %s with no burn configured, want today's startup", took)
			}
			lines := out.snapshot()
			if len(lines) != 1 {
				t.Fatalf("stage lines = %d (%v), want exactly 1", len(lines), lines)
			}
			if strings.Contains(lines[0], "CPU burn") {
				t.Errorf("ready-warming line mentions a burn with none configured: %q", lines[0])
			}
		})
	}
}

// TestStartupBurn_RampsClockStartsAfterIt pins the ordering the ramps
// depend on. The burn is boot cost, not warm-up progress: a pod that
// spent its burn has made no progress down a ramp that describes how fast
// it serves, so starting the ramps' clock before the burn would silently
// spend part of every configured ramp on work the ramp does not describe
// -- and CAP-8 overlays the dial's configured curve on measured ones, so
// the offset would land in a preset.
//
// It uses the real clock rather than the fake one, because the thing
// being asserted is exactly that d.start is taken after real time has
// passed.
func TestStartupBurn_RampsClockStartsAfterIt(t *testing.T) {
	const budget = 200 * time.Millisecond

	before := time.Now()
	d, err := newDial(context.Background(), "catalog", burnConfig(budget.String()), time.Now, &syncBuffer{})
	if err != nil {
		t.Fatalf("newDial() error = %v, want nil", err)
	}

	if gap := d.start.Sub(before); gap < budget-20*time.Millisecond {
		t.Errorf("the ramps' clock started %s after newDial was entered, want at least the burn's own wall clock (~%s): the clock must start AFTER the burn, not before it", gap, budget)
	}
	// And the ramps are therefore still at their first point, not already
	// part-way down.
	if elapsed := d.elapsed(); elapsed > budget/2 {
		t.Errorf("elapsed() = %s immediately after the burn, want ~0: the burn must not consume ramp time", elapsed)
	}
}

// TestBurnCPUTime_IsMeteredInCPUTimeNotWallClock is the one assertion in
// the suite that fails if burnCPUTime's body is replaced by the
// wall-clock burnCPU this story's first implementation shipped. Every
// other CPU assertion here is a lower bound, and on an idle machine a
// wall-clock loop handed the same figure satisfies all of them.
//
// How it discriminates: burnCPUTime's budget is the PROCESS's consumed
// CPU time (RUSAGE_SELF), so while other goroutines are also burning
// CPU in parallel the process accrues several CPU-seconds per wall-clock
// second and the burn reaches its budget in a FRACTION of the budget's
// wall clock. A wall-clock-bounded loop handed the same figure returns
// after the whole of it, whatever else is running. So "consumed at least
// the budget, in materially less wall clock than the budget" is a pair
// only a CPU-metered loop can satisfy.
//
// **The direction is deliberately the opposite of the intuitive one.** A
// metered burn's wall clock can only EXCEED its budget when its
// goroutine is starved by work outside this process (an oversubscribed
// node, CFS throttling the cgroup) -- which is the real regime AD-26
// cares about, and which cannot be produced from inside one Go test,
// because any in-process competitor's CPU is itself counted by
// RUSAGE_SELF. Contention from inside the process therefore shortens the
// burn rather than lengthening it. That is a true and now-documented
// property of process-wide metering (see burnCPUTime), and it is what
// makes it a usable discriminator here.
func TestBurnCPUTime_IsMeteredInCPUTimeNotWallClock(t *testing.T) {
	const spinners = 3
	if runtime.NumCPU() < spinners+1 {
		t.Skipf("needs at least %d CPUs to create parallel CPU contention, have %d", spinners+1, runtime.NumCPU())
	}

	const budget = 300 * time.Millisecond

	var stop atomic.Bool
	var running sync.WaitGroup
	var started sync.WaitGroup
	running.Add(spinners)
	started.Add(spinners)
	for i := 0; i < spinners; i++ {
		go func() {
			defer running.Done()
			started.Done()
			var acc uint64
			for !stop.Load() {
				for j := 0; j < burnSlabIterations; j++ {
					acc = acc*6364136223846793005 + 1442695040888963407
				}
			}
			burnSink.Add(acc)
		}()
	}
	started.Wait()
	defer func() {
		stop.Store(true)
		running.Wait()
	}()

	res, err := burnCPUTime(context.Background(), budget)
	if err != nil {
		t.Fatalf("burnCPUTime() error = %v, want nil", err)
	}
	if !res.completed {
		t.Fatalf("burnCPUTime() reported an incomplete burn with no cancellation: %+v", res)
	}
	if res.consumed < budget {
		t.Errorf("burnCPUTime() consumed = %s, want at least the %s budget: the burn's budget is consumed CPU time, so it may not return below it", res.consumed, budget)
	}
	// With `spinners` other goroutines burning CPU in parallel the
	// process accrues well over one CPU-second per wall-clock second, so
	// a CPU-metered burn reaches a 300ms CPU budget in roughly
	// 300ms/(spinners+1). A wall-clock-bounded loop would take the whole
	// 300ms regardless; half the budget is a 2x margin over the expected
	// quarter.
	if limit := budget / 2; res.wall > limit {
		t.Errorf("burnCPUTime() spent %s of wall clock for a %s CPU budget under %d-way parallel contention, want under %s: the budget is being measured as wall clock rather than as this process's consumed CPU time", res.wall, budget, spinners, limit)
	}
}
