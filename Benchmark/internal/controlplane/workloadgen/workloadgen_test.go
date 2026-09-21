package workloadgen

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cloudbench/internal/controlplane/k8sclient"
)

// httpUnreachableAddr returns "http://<addr>" for a TCP address that is
// guaranteed to refuse connections: it briefly binds a real listener (so
// the address is genuinely free on this machine) and closes it again
// immediately, before returning.
func httpUnreachableAddr(t *testing.T) (string, error) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		return "", err
	}
	return "http://" + addr, nil
}

// newTestGenerator calls New and fails the test immediately on error --
// every call site in this file passes an address New's own validation
// accepts, so a failure here would mean the test's own setup is broken,
// not the behavior under test.
func newTestGenerator(t *testing.T, frontendAddr string) *Generator {
	t.Helper()
	g, err := New(frontendAddr)
	if err != nil {
		t.Fatalf("New(%q) error = %v, want nil", frontendAddr, err)
	}
	return g
}

// testRate is far shorter than defaultRate so tests observe several ticks
// within a fraction of a second rather than needing to wait a full second
// (or more) per tick -- set directly on the Generator's interval field (a
// white-box test, same package) before Start, for tests that don't
// exercise SetRate itself.
const testRate = 10 * time.Millisecond

// countingServer returns an httptest.Server that records every request's
// method/path and counts total requests received, plus a snapshot func.
func countingServer(t *testing.T) (*httptest.Server, func() int64) {
	t.Helper()
	var count atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("received request with method = %q, want %q", r.Method, http.MethodPost)
		}
		if r.URL.Path != "/orders" {
			t.Errorf("received request with path = %q, want %q", r.URL.Path, "/orders")
		}
		count.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	return srv, count.Load
}

// waitForCount polls snapshot until it reaches at least min, or fails the
// test after deadline.
func waitForCount(t *testing.T, snapshot func() int64, min int64, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if snapshot() >= min {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("count = %d after %s, want >= %d", snapshot(), timeout, min)
		}
		time.Sleep(time.Millisecond)
	}
}

// TestNew_RejectsMalformedFrontendAddr covers New's own fail-fast
// validation (cmd/control-plane/main.go's runServeWith relies on this to
// reject a malformed --frontend-addr at startup, mirroring
// metricsquery.NewClient's validation of --prometheus-addr).
func TestNew_RejectsMalformedFrontendAddr(t *testing.T) {
	cases := []string{
		"http://\x7f:8080", // control character: rejected by net/url.Parse
		"not-a-url",        // parses, but has no scheme/host
		"",
	}
	for _, addr := range cases {
		if _, err := New(addr); err == nil {
			t.Errorf("New(%q) error = nil, want a validation error", addr)
		}
	}
}

// TestGenerator_InitialStateIsStopped covers a fresh Generator's state
// before Start is ever called.
func TestGenerator_InitialStateIsStopped(t *testing.T) {
	g := newTestGenerator(t, "http://frontend.invalid:8080")
	if got := g.State(); got != StateStopped {
		t.Fatalf("State() = %q, want %q", got, StateStopped)
	}
}

// TestGenerator_StartBeginsIssuingRequests covers the "start while
// stopped" I/O Matrix row: Start transitions to StateRunning and begins
// issuing POST /orders requests to frontend, asserted against a real
// httptest.Server.
func TestGenerator_StartBeginsIssuingRequests(t *testing.T) {
	srv, count := countingServer(t)
	g := newTestGenerator(t, srv.URL)
	g.interval = testRate

	g.Start()
	defer g.Stop()

	if got := g.State(); got != StateRunning {
		t.Fatalf("State() after Start() = %q, want %q", got, StateRunning)
	}
	waitForCount(t, count, 1, 2*time.Second)
}

// TestGenerator_StartWhileRunningIsIdempotent covers the "start while
// already running" I/O Matrix row: a second Start() call spins up no
// second request loop. This is proven behaviorally rather than by
// counting ticks (which would be timing-sensitive): if Start incorrectly
// spun up a second loop on the second call, its own stop channel
// reference would overwrite the first loop's in g.stop, orphaning the
// first loop -- a single Stop() call would then close only the second
// loop's channel, leaving the first running forever and requests would
// keep arriving after Stop() returns. Asserting quiescence after Stop()
// catches that regardless of exact timing.
func TestGenerator_StartWhileRunningIsIdempotent(t *testing.T) {
	srv, count := countingServer(t)
	g := newTestGenerator(t, srv.URL)
	g.interval = testRate

	g.Start()
	g.Start() // second call: must not spin up a second loop
	if got := g.State(); got != StateRunning {
		t.Fatalf("State() after two Start() calls = %q, want %q", got, StateRunning)
	}

	waitForCount(t, count, 1, 2*time.Second)
	g.Stop()

	stopped := count()
	// If a second, orphaned loop exists, it keeps ticking at testRate
	// indefinitely; waiting many multiples of testRate with no further
	// requests arriving is strong evidence there is exactly one loop.
	time.Sleep(30 * testRate)
	if got := count(); got != stopped {
		t.Fatalf("count kept increasing after Stop() (%d -> %d), want it to stay at %d -- indicates a second, orphaned request loop from the idempotent Start() call", stopped, got, stopped)
	}
}

// TestGenerator_StopCeasesRequests covers the "stop while running" I/O
// Matrix row: Stop transitions to StateStopped and request generation
// ceases.
func TestGenerator_StopCeasesRequests(t *testing.T) {
	srv, count := countingServer(t)
	g := newTestGenerator(t, srv.URL)
	g.interval = testRate

	g.Start()
	waitForCount(t, count, 1, 2*time.Second)

	g.Stop()
	if got := g.State(); got != StateStopped {
		t.Fatalf("State() after Stop() = %q, want %q", got, StateStopped)
	}

	stopped := count()
	time.Sleep(30 * testRate)
	if got := count(); got != stopped {
		t.Fatalf("count kept increasing after Stop() (%d -> %d), want request generation to have ceased", stopped, got)
	}
}

// TestGenerator_StopWhileStoppedIsNoop covers the "stop while already
// stopped" I/O Matrix row: Stop on a Generator that was never started (or
// already stopped) is a no-op -- no panic (e.g. closing a nil/already-
// closed channel) and no error.
func TestGenerator_StopWhileStoppedIsNoop(t *testing.T) {
	g := newTestGenerator(t, "http://frontend.invalid:8080")

	g.Stop() // never started
	if got := g.State(); got != StateStopped {
		t.Fatalf("State() = %q, want %q", got, StateStopped)
	}

	srv, count := countingServer(t)
	g2 := newTestGenerator(t, srv.URL)
	g2.interval = testRate
	g2.Start()
	waitForCount(t, count, 1, 2*time.Second)
	g2.Stop()
	g2.Stop() // already stopped: must not panic or error
	if got := g2.State(); got != StateStopped {
		t.Fatalf("State() = %q, want %q", got, StateStopped)
	}
}

// TestGenerator_UnreachableFrontendKeepsRunning covers the "frontend
// unreachable while running" I/O Matrix row (AD-23): a target that
// refuses every connection never stops the generator, and State() still
// reports running.
func TestGenerator_UnreachableFrontendKeepsRunning(t *testing.T) {
	// A closed listener's address: connections to it are refused
	// immediately, simulating an unreachable frontend without a live
	// server.
	ln, err := httpUnreachableAddr(t)
	if err != nil {
		t.Fatalf("failed to allocate an unreachable address: %v", err)
	}

	g := newTestGenerator(t, ln)
	g.interval = testRate

	g.Start()
	time.Sleep(10 * testRate)

	if got := g.State(); got != StateRunning {
		t.Fatalf("State() with an unreachable frontend = %q, want %q (AD-23: failures don't stop the generator)", got, StateRunning)
	}
	g.Stop()
	if got := g.State(); got != StateStopped {
		t.Fatalf("State() after Stop() = %q, want %q", got, StateStopped)
	}
}

// TestGenerator_SetRateWhileRunningChangesTickFrequency covers the "set
// rate while running" I/O Matrix row (Story 5.2): SetRate on a running
// generator re-targets the tick interval so the observed request
// frequency converges toward the new rate, asserted against a
// countingServer the same way TestGenerator_StartBeginsIssuingRequests
// is -- start slow (testRate), confirm the initial trickle, then call
// SetRate with a much faster rate and confirm the count climbs much
// faster afterward.
func TestGenerator_SetRateWhileRunningChangesTickFrequency(t *testing.T) {
	srv, count := countingServer(t)
	g := newTestGenerator(t, srv.URL)
	g.interval = 200 * time.Millisecond

	g.Start()
	defer g.Stop()

	// Confirm it's genuinely ticking slowly at first: no more than one or
	// two requests within a window well short of a second tick.
	time.Sleep(50 * time.Millisecond)
	before := count()
	if before > 1 {
		t.Fatalf("count = %d after 50ms at a 200ms interval, want <= 1", before)
	}

	// 500 requests/second -> a 2ms interval, far faster than the initial
	// 200ms one.
	if err := g.SetRate(500); err != nil {
		t.Fatalf("SetRate(500) error = %v, want nil", err)
	}

	waitForCount(t, count, before+20, 2*time.Second)
}

// TestGenerator_SetRateWhileStoppedReturnsWorkloadNotRunningError covers
// the "set rate while stopped" I/O Matrix row: rejected with AD-13's 400
// envelope, code workload_not_running, distinct from the invalid-rate
// case -- and the generator remains stopped/never auto-starts.
func TestGenerator_SetRateWhileStoppedReturnsWorkloadNotRunningError(t *testing.T) {
	g := newTestGenerator(t, "http://frontend.invalid:8080")

	err := g.SetRate(50)
	if err == nil {
		t.Fatal("SetRate(50) on a stopped generator error = nil, want a workload_not_running error")
	}
	var lifecycleErr *k8sclient.LifecycleError
	if !errors.As(err, &lifecycleErr) {
		t.Fatalf("error = %v, want a *k8sclient.LifecycleError", err)
	}
	if lifecycleErr.HTTPStatus != 400 {
		t.Fatalf("HTTPStatus = %d, want 400", lifecycleErr.HTTPStatus)
	}
	if lifecycleErr.Code != "workload_not_running" {
		t.Fatalf("Code = %q, want %q", lifecycleErr.Code, "workload_not_running")
	}
	if got := g.State(); got != StateStopped {
		t.Fatalf("State() after a rejected SetRate = %q, want %q (never silently auto-started)", got, StateStopped)
	}
}

// TestGenerator_SetRateWithNonPositiveRateReturnsInvalidRateError covers
// the "rate <= 0" I/O Matrix row: rejected with AD-13's 400 envelope, code
// invalid_rate, regardless of generator state -- checked before the
// not-running case per this story's own Design Notes.
func TestGenerator_SetRateWithNonPositiveRateReturnsInvalidRateError(t *testing.T) {
	for _, tc := range []struct {
		name    string
		rate    float64
		running bool
	}{
		{"zero, stopped", 0, false},
		{"negative, stopped", -10, false},
		{"zero, running", 0, true},
		{"negative, running", -10, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := countingServer(t)
			g := newTestGenerator(t, srv.URL)
			g.interval = testRate
			if tc.running {
				g.Start()
				defer g.Stop()
			}

			err := g.SetRate(tc.rate)
			if err == nil {
				t.Fatalf("SetRate(%v) error = nil, want an invalid_rate error", tc.rate)
			}
			var lifecycleErr *k8sclient.LifecycleError
			if !errors.As(err, &lifecycleErr) {
				t.Fatalf("error = %v, want a *k8sclient.LifecycleError", err)
			}
			if lifecycleErr.HTTPStatus != 400 {
				t.Fatalf("HTTPStatus = %d, want 400", lifecycleErr.HTTPStatus)
			}
			if lifecycleErr.Code != "invalid_rate" {
				t.Fatalf("Code = %q, want %q -- a rate <= 0 must be invalid_rate even while stopped, never conflated with workload_not_running", lifecycleErr.Code, "invalid_rate")
			}
		})
	}
}

// TestGenerator_SetRateWithVeryLargeRateIsAcceptedUnchanged covers the "no
// upper bound" I/O Matrix row: a very large rate is accepted as-is, no
// artificial cap (AD-23) -- asserted by observing SetRate succeed and the
// generator keep issuing requests afterward, not by asserting any
// particular upper-bound rejection (there is none to assert).
func TestGenerator_SetRateWithVeryLargeRateIsAcceptedUnchanged(t *testing.T) {
	srv, count := countingServer(t)
	g := newTestGenerator(t, srv.URL)
	g.interval = testRate

	g.Start()
	defer g.Stop()
	waitForCount(t, count, 1, 2*time.Second)

	if err := g.SetRate(100000); err != nil {
		t.Fatalf("SetRate(100000) error = %v, want nil (no artificial upper bound)", err)
	}
	if got := g.State(); got != StateRunning {
		t.Fatalf("State() after SetRate(100000) = %q, want %q", got, StateRunning)
	}

	// Confirm the generator is still alive and issuing requests afterward
	// (a botched interval computation for a very large rate -- e.g.
	// overflow/rounding to zero or negative -- could otherwise panic
	// time.NewTicker/ticker.Reset instead of just running very fast).
	after := count()
	waitForCount(t, count, after+1, 2*time.Second)
}

// TestGenerator_SetRateExtremeValuesDoNotCrashTicker covers a review
// finding on this story: rateToInterval's float64 division has no bound
// in either direction (AD-23's "no upper bound" applies to the *rate*
// SetRate accepts, not to the interval that arithmetic produces). A rate
// around 2e9 truncates 1s/rate below 1ns to a non-positive
// time.Duration, and a rate around 1e-15 makes 1s/rate overflow
// time.Duration's int64 range during the float64->int64 conversion. Both
// would panic inside time.NewTicker/ticker.Reset -- in run()'s own bare
// goroutine, with no recover() anywhere in this package -- if fed to the
// ticker unguarded. This asserts the generator keeps running (no panic,
// State() still reports running, and Stop() still completes cleanly)
// for both extremes.
func TestGenerator_SetRateExtremeValuesDoNotCrashTicker(t *testing.T) {
	for _, tc := range []struct {
		name string
		rate float64
	}{
		{"rate truncates interval to <=1ns", 2e9},
		{"rate overflows interval's int64 range", 1e-15},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, count := countingServer(t)
			g := newTestGenerator(t, srv.URL)
			g.interval = testRate

			g.Start()
			defer g.Stop()
			waitForCount(t, count, 1, 2*time.Second)

			if err := g.SetRate(tc.rate); err != nil {
				t.Fatalf("SetRate(%v) error = %v, want nil (no upper/lower bound on the accepted rate)", tc.rate, err)
			}
			// TargetRate() must report the exact configured extreme value,
			// never 0 (review finding, this story): deriving it back from
			// g.interval would collapse both of this table's cases to a
			// reported 0 -- rateToInterval's own doc comment documents that
			// 2e9 truncates the interval to <=1ns and 1e-15 overflows it --
			// indistinguishable from "nothing configured yet." Storing the
			// raw rate directly (g.targetRate) sidesteps that entirely.
			if got := g.TargetRate(); got != tc.rate {
				t.Fatalf("TargetRate() after SetRate(%v) = %v, want %v (the exact configured value, not a lossy round-trip through interval)", tc.rate, got, tc.rate)
			}

			// Give run()'s poll loop a chance to observe the new interval
			// and call ticker.Reset -- a panic there would crash this
			// goroutine (and, in production, the whole process); if the
			// test process is still alive and State() still answers, no
			// panic occurred.
			time.Sleep(50 * time.Millisecond)
			if got := g.State(); got != StateRunning {
				t.Fatalf("State() after SetRate(%v) = %q, want %q (generator survived)", tc.rate, got, StateRunning)
			}
		})
	}
}

// TestGenerator_SetRateRacesStopWithoutPanicOrDeadlock stress-tests the
// exact race window this story's own spec Design Notes reason about to
// justify polling g.interval under mu instead of a channel-based signal:
// SetRate and Stop called concurrently must never panic or deadlock, and
// must always leave the generator in StateStopped once both settle. Run
// with -race to also catch any data race on the shared interval field.
func TestGenerator_SetRateRacesStopWithoutPanicOrDeadlock(t *testing.T) {
	srv, _ := countingServer(t)

	for i := 0; i < 50; i++ {
		g := newTestGenerator(t, srv.URL)
		g.interval = testRate
		g.Start()

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			_ = g.SetRate(50)
		}()
		go func() {
			defer wg.Done()
			g.Stop()
		}()
		wg.Wait()

		// SetRate may have raced Stop and lost (returning
		// workload_not_running) or won (returning nil) -- both are valid
		// outcomes of the race; what matters is Stop() itself always
		// completes (no deadlock) and the generator always ends up
		// stopped (no lingering running state from a SetRate that somehow
		// "revived" it).
		if got := g.State(); got != StateStopped {
			t.Fatalf("iteration %d: State() after concurrent SetRate/Stop = %q, want %q", i, got, StateStopped)
		}
	}
}

// TestNew_ConfiguresAD3ConnectionRecycling pins New's http.Client's
// *http.Transport connection-recycling settings to AD-3's exact values --
// MaxIdleConnsPerHost=2 and IdleConnTimeout=5s -- mirroring cmd/frontend/
// main.go's own newDownstreamClient exactly (Story 5.3). No existing test
// (in this package or cmd/frontend) previously asserted these exact
// values directly against the constructed *http.Transport, so an
// accidental future change would go uncaught without this test.
func TestNew_ConfiguresAD3ConnectionRecycling(t *testing.T) {
	g := newTestGenerator(t, "http://frontend.invalid:8080")

	transport, ok := g.client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("client.Transport = %T, want *http.Transport", g.client.Transport)
	}
	if got := transport.MaxIdleConnsPerHost; got != 2 {
		t.Errorf("MaxIdleConnsPerHost = %d, want 2 (AD-3)", got)
	}
	if got := transport.IdleConnTimeout; got != 5*time.Second {
		t.Errorf("IdleConnTimeout = %s, want 5s (AD-3)", got)
	}
}

// TestGenerator_DialsFreshConnectionAfterIdleTimeout proves AD-3's
// MaxIdleConnsPerHost/IdleConnTimeout settings actually cause a stale
// connection to be reused within the idle window, and then let go and a
// fresh one dialed once that window elapses -- the client-side
// prerequisite that lets Kubernetes' per-connection Service load
// balancing route a new connection to a newly-scaled pod after a
// scale-up (Story 5.3). TestNew_ConfiguresAD3ConnectionRecycling already
// independently pins the real production IdleConnTimeout=5s value, so
// this test's job is only to prove the eviction-then-redial *mechanism*:
// it overrides the constructed *http.Transport's own IdleConnTimeout to a
// short test-only value (the same white-box field-override pattern this
// file already uses for interval), wraps DialContext to count real dial
// calls against a countingServer, fires a request, fires a second
// request immediately after (proving reuse -- a client that never pools
// connections at all would defeat AD-3's whole purpose and must not pass
// this test), waits past the short idle timeout, then fires a third
// request and asserts a second dial occurred (proving eviction-then-
// redial). Runs in milliseconds rather than holding the real ~5s
// duration.
func TestGenerator_DialsFreshConnectionAfterIdleTimeout(t *testing.T) {
	srv, _ := countingServer(t)
	g := newTestGenerator(t, srv.URL)

	transport, ok := g.client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("client.Transport = %T, want *http.Transport", g.client.Transport)
	}
	const testIdleTimeout = 20 * time.Millisecond
	transport.IdleConnTimeout = testIdleTimeout

	var dials atomic.Int64
	baseDial := transport.DialContext
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		dials.Add(1)
		return baseDial(ctx, network, addr)
	}

	g.fireRequest()
	if got := dials.Load(); got != 1 {
		t.Fatalf("dial count after first request = %d, want 1", got)
	}

	// Fire a second request immediately, well within the idle window:
	// proves the connection is actually pooled and reused, not dialed
	// fresh every time.
	g.fireRequest()
	if got := dials.Load(); got != 1 {
		t.Fatalf("dial count after second request (within idle window) = %d, want 1 -- the idle connection should have been reused", got)
	}

	// Wait past the (now short) IdleConnTimeout, with margin, so the
	// idle connection left behind is actually closed and evicted from
	// the pool by the transport's own timer.
	time.Sleep(10 * testIdleTimeout)

	g.fireRequest()
	if got := dials.Load(); got != 2 {
		t.Fatalf("dial count after third request (sent past IdleConnTimeout) = %d, want 2 -- the idle connection was reused instead of a fresh one being dialed", got)
	}
}

// TestGenerator_RapidStartStopDoesNotPanic is epic-5-retro-2026-09-18.md
// Finding A's regression test: before this fix, Generator held a single
// long-lived sync.WaitGroup reused across every Start/Stop generation,
// so a concurrent Start() could call Add(1) on it while a previous
// Stop()'s Wait() was still draining -- empirically confirmed to panic
// with "sync: WaitGroup is reused before previous Wait has returned"
// under exactly this hammering pattern. Each Start() now allocates its
// own *sync.WaitGroup, making that reuse structurally impossible: Add
// and a given Wait call are never on the same object across two
// different generations. Run with -race.
func TestGenerator_RapidStartStopDoesNotPanic(t *testing.T) {
	srv, _ := countingServer(t)
	g := newTestGenerator(t, srv.URL)
	g.interval = testRate

	var wg sync.WaitGroup
	for i := 0; i < 500; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			g.Stop()
		}()
		go func() {
			defer wg.Done()
			g.Start()
		}()
	}
	wg.Wait()
	g.Stop()

	if got := g.State(); got != StateStopped {
		t.Fatalf("State() after the hammering loop settles = %q, want %q", got, StateStopped)
	}
}

// TestGenerator_SetRateRacesStartWithoutPanicOrDeadlock mirrors
// TestGenerator_SetRateRacesStopWithoutPanicOrDeadlock for the other half
// of the interleaving epic-5-retro-2026-09-18.md Finding D calls out:
// SetRate racing Start (rather than Stop). SetRate must never panic or
// deadlock regardless of whether it observes the generator as running or
// not-yet-running, and Start must always leave the generator running once
// both settle. Run with -race.
func TestGenerator_SetRateRacesStartWithoutPanicOrDeadlock(t *testing.T) {
	srv, _ := countingServer(t)

	for i := 0; i < 50; i++ {
		g := newTestGenerator(t, srv.URL)
		g.interval = testRate

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			_ = g.SetRate(50)
		}()
		go func() {
			defer wg.Done()
			g.Start()
		}()
		wg.Wait()

		// SetRate may have raced Start and lost (observing not-yet-running,
		// returning workload_not_running) or won (observing running,
		// returning nil) -- both are valid outcomes; what matters is
		// neither call panics/deadlocks and Start's own effect always
		// wins: the generator is running once both goroutines return.
		if got := g.State(); got != StateRunning {
			t.Fatalf("iteration %d: State() after concurrent SetRate/Start = %q, want %q", i, got, StateRunning)
		}
		g.Stop()
	}
}

// TestGenerator_BoundsConcurrentInFlightRequests is this story's own
// regression test (epic-5-retro-2026-09-18.md Finding E / spec-load-
// profile-driver SPEC.md CAP-2): an extreme tick rate against a target
// that never responds must never grow concurrent in-flight requests past
// maxInFlightRequests -- excess ticks are silently dropped instead, never
// queued for later dispatch. It overrides the package-level
// maxInFlightRequests to a small value (a white-box override, same
// package, restored via t.Cleanup -- mirrors faultinject's own
// faultDaemonPort test-only override convention) before starting the
// Generator, since Start now sizes its per-generation inFlight channel
// from that var. The target handler blocks on an unbuffered channel until
// the test releases it, so every accepted request stays in flight
// simultaneously; a background goroutine tracks the concurrent handler
// count and its observed peak via a mutex-protected int rather than an
// atomic max, since "increment, compare, update" must be a single atomic
// step to avoid under-counting the true peak. release is closed through a
// sync.Once-guarded helper, deferred immediately: that guards against the
// handlers (and thus httptest.Server.Close() in t.Cleanup) hanging forever
// if any assertion below fails and returns early via t.Fatalf, while still
// letting the test close it explicitly mid-test to observe post-release
// behavior.
func TestGenerator_BoundsConcurrentInFlightRequests(t *testing.T) {
	orig := maxInFlightRequests
	const testMaxInFlight = 5
	maxInFlightRequests = testMaxInFlight
	t.Cleanup(func() { maxInFlightRequests = orig })

	release := make(chan struct{})
	var releaseOnce sync.Once
	closeRelease := func() { releaseOnce.Do(func() { close(release) }) }
	defer closeRelease()

	var mu sync.Mutex
	current, peak := 0, 0
	var totalStarted atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		totalStarted.Add(1)
		mu.Lock()
		current++
		if current > peak {
			peak = current
		}
		mu.Unlock()

		<-release // block until the test lets it go

		mu.Lock()
		current--
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	g := newTestGenerator(t, srv.URL)
	g.interval = testRate // fast tick rate against a target that never responds in time

	g.Start()

	// Let many ticks fire -- far more than testMaxInFlight -- while every
	// handler invocation stays blocked on release, so any concurrency
	// bound violation would show up as peak exceeding testMaxInFlight.
	time.Sleep(50 * testRate)

	mu.Lock()
	gotPeak := peak
	mu.Unlock()
	if gotPeak > testMaxInFlight {
		t.Fatalf("peak concurrent in-flight requests = %d, want <= %d (maxInFlightRequests)", gotPeak, testMaxInFlight)
	}
	if gotPeak == 0 {
		t.Fatalf("peak concurrent in-flight requests = 0, want > 0 -- test setup issue: no requests were observed at all")
	}
	atPeak := totalStarted.Load()

	// Stop() must return promptly even while the semaphore is fully
	// saturated (this story's own Always section) -- assert with a
	// generous deadline rather than hanging the test suite if it doesn't.
	stopped := make(chan struct{})
	go func() {
		g.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop() did not return promptly while the semaphore was saturated")
	}

	// Prove excess ticks were genuinely dropped, not queued for later
	// dispatch: unblock the handlers holding the testMaxInFlight slots that
	// were actually acquired, then give any hypothetical backlog of queued
	// ticks a generous window to fire before checking. A peak-only
	// assertion above can't distinguish dropping from a (spec-forbidden)
	// queueing implementation that also caps concurrent dispatch at the
	// bound -- both would show the same peak while the target stays
	// blocked. Only after release, a queueing implementation would let its
	// backlog drain into new handler invocations once slots free up, while
	// a dropping implementation never sees totalStarted grow past atPeak,
	// since Stop() already halted new ticks before release was closed.
	closeRelease()
	time.Sleep(20 * testRate)
	if got := totalStarted.Load(); got != atPeak {
		t.Fatalf("handler invocations after unblocking = %d, want %d (unchanged) -- excess ticks beyond the bound must be dropped, never queued for later dispatch", got, atPeak)
	}
}

// TestGenerator_RateSurvivesStopStartCycle pins epic-5-retro-2026-09-18.md
// Finding B's decided behavior: a rate configured via SetRate persists
// across a Stop()/Start() cycle on the same Generator, rather than
// silently resetting to defaultRate. cmd/control-plane/main.go builds
// exactly one Generator for the whole process lifetime and reuses it
// across every request, so this is the real, reachable scenario an
// operator hits stopping one experiment and starting a fresh one.
func TestGenerator_RateSurvivesStopStartCycle(t *testing.T) {
	srv, count := countingServer(t)
	g := newTestGenerator(t, srv.URL)
	g.interval = testRate
	g.Start()

	if err := g.SetRate(1.0 / (2 * testRate).Seconds()); err != nil {
		t.Fatalf("SetRate() error = %v, want nil", err)
	}
	waitForCount(t, count, 1, 2*time.Second)

	g.Stop()
	g.Start()
	defer g.Stop()

	g.mu.Lock()
	got := g.interval
	g.mu.Unlock()
	want := rateToInterval(1.0 / (2 * testRate).Seconds())
	if got != want {
		t.Fatalf("interval after Stop()/Start() = %s, want %s (the rate configured before Stop() should survive the restart, not reset to defaultRate)", got, want)
	}
}

// -- CAP-3: TargetRate()/AchievedRate() (this story) --

// TestGenerator_TargetRateReflectsConfiguredRate covers TargetRate()'s own
// contract: it reports whatever rate is currently configured (defaultRate
// initially, then whatever SetRate() was last called with), readable
// whether running or stopped.
func TestGenerator_TargetRateReflectsConfiguredRate(t *testing.T) {
	g := newTestGenerator(t, "http://frontend.invalid:8080")

	if got, want := g.TargetRate(), 1/defaultRate.Seconds(); got != want {
		t.Fatalf("TargetRate() before any SetRate = %v, want %v (defaultRate's own equivalent rate)", got, want)
	}

	g.Start()
	defer g.Stop()
	if err := g.SetRate(250); err != nil {
		t.Fatalf("SetRate(250) error = %v, want nil", err)
	}
	if got := g.TargetRate(); got != 250 {
		t.Fatalf("TargetRate() after SetRate(250) = %v, want 250", got)
	}
}

// TestGenerator_AchievedRateZeroBeforeAnyFire covers AchievedRate()'s own
// zero-value contract: a Generator that has never been started has no
// measurement window yet, so it must report 0, not a division artifact.
func TestGenerator_AchievedRateZeroBeforeAnyFire(t *testing.T) {
	g := newTestGenerator(t, "http://frontend.invalid:8080")

	if got := g.AchievedRate(); got != 0 {
		t.Fatalf("AchievedRate() before Start() = %v, want 0", got)
	}
}

// TestGenerator_AchievedRateZeroAfterStopWithoutEverStarting covers a
// combination distinct from the never-started case above: Stop() called
// on a Generator that was never started at all is Stop()'s own documented
// no-op (TestGenerator_StopWhileStoppedIsNoop already covers State()'s
// side of this), but that no-op path returns before touching windowEnd --
// this proves AchievedRate() still correctly reports 0 rather than a
// division artifact from windowEnd's zero value being compared against
// windowStart's own zero value (review finding, this story).
func TestGenerator_AchievedRateZeroAfterStopWithoutEverStarting(t *testing.T) {
	g := newTestGenerator(t, "http://frontend.invalid:8080")

	g.Stop() // never started: Stop()'s own no-op path

	if got := g.AchievedRate(); got != 0 {
		t.Fatalf("AchievedRate() after Stop() without ever starting = %v, want 0", got)
	}
	if got, want := g.TargetRate(), 1/defaultRate.Seconds(); got != want {
		t.Fatalf("TargetRate() after Stop() without ever starting = %v, want %v (defaultRate's own equivalent rate, untouched)", got, want)
	}
}

// TestGenerator_AchievedRateTracksFiredTicksAgainstHealthyTarget covers
// the "healthy target" side of CAP-3's own contrast: against a fast
// server with no concurrency saturation, AchievedRate() should climb
// above zero and stay in the same ballpark as TargetRate() -- not an
// exact-equality assertion (timing-sensitive), just proof the counter is
// live and roughly tracking reality rather than staying pinned at 0 or
// wildly exceeding the configured rate.
func TestGenerator_AchievedRateTracksFiredTicksAgainstHealthyTarget(t *testing.T) {
	srv, count := countingServer(t)
	g := newTestGenerator(t, srv.URL)
	g.interval = testRate
	// g.targetRate must track g.interval's own white-box override here --
	// New's own defaultRate-derived value would otherwise leave TargetRate()
	// stale/inconsistent with the interval run() actually ticks at, since
	// targetRate is no longer derived back from interval (this story's own
	// review finding fix).
	g.targetRate = 1 / testRate.Seconds()

	g.Start()
	defer g.Stop()
	waitForCount(t, count, 20, 2*time.Second)

	got := g.AchievedRate()
	target := g.TargetRate()
	if got <= 0 {
		t.Fatalf("AchievedRate() = %v, want > 0 after firing against a healthy target", got)
	}
	if got > target*1.5 {
		t.Fatalf("AchievedRate() = %v, want it not to meaningfully exceed TargetRate() = %v", got, target)
	}
}

// TestGenerator_AchievedRateBelowTargetWhenSaturated is this story's own
// regression test for CAP-3's stated success criterion: once CAP-2's
// concurrency bound (Story 1) is saturated, AchievedRate() must read
// visibly below TargetRate() -- the whole point of the two-number
// contrast. Mirrors TestGenerator_BoundsConcurrentInFlightRequests'
// blocked-target technique: override maxInFlightRequests small, drive a
// fast tick rate against a target that never responds, so almost every
// tick past the first few is dropped by the bound rather than fired.
func TestGenerator_AchievedRateBelowTargetWhenSaturated(t *testing.T) {
	orig := maxInFlightRequests
	maxInFlightRequests = 2
	t.Cleanup(func() { maxInFlightRequests = orig })

	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	// Registered after srv's own t.Cleanup(srv.Close) above, so LIFO
	// ordering runs this one FIRST: release must be closed before
	// srv.Close() ever runs, or Close() would block forever waiting for
	// the handlers still parked on <-release to finish (the exact
	// t.Cleanup-ordering hang Story 2's own review caught).
	t.Cleanup(func() { close(release) })

	g := newTestGenerator(t, srv.URL)
	g.interval = testRate
	// See TestGenerator_AchievedRateTracksFiredTicksAgainstHealthyTarget's
	// own comment: g.targetRate must track this white-box interval override.
	g.targetRate = 1 / testRate.Seconds()

	g.Start()
	defer g.Stop()
	// Let many ticks fire while every handler invocation stays blocked --
	// far more ticks than the tiny bound can ever actually fire.
	time.Sleep(50 * testRate)

	achieved := g.AchievedRate()
	target := g.TargetRate()
	if achieved >= target {
		t.Fatalf("AchievedRate() = %v, want it measurably below TargetRate() = %v once the concurrency bound is saturated", achieved, target)
	}
}

// TestGenerator_AchievedRateResetsOnSetRate covers this story's own
// windowing decision: a successful SetRate() call must reset the
// measurement window (firedCount back to 0), not blend ticks fired under
// the previous rate into the new window's average -- asserted as a
// white-box check on firedCount itself (same package), which SetRate()
// resets synchronously under mu before returning, avoiding any timing
// dependence on ticks actually having fired yet.
func TestGenerator_AchievedRateResetsOnSetRate(t *testing.T) {
	srv, count := countingServer(t)
	g := newTestGenerator(t, srv.URL)
	g.interval = testRate

	g.Start()
	defer g.Stop()
	waitForCount(t, count, 5, 2*time.Second)

	g.mu.Lock()
	firedBefore := g.firedCount
	g.mu.Unlock()
	if firedBefore == 0 {
		t.Fatal("firedCount = 0 before SetRate, want > 0 -- test setup issue: no ticks fired yet")
	}

	if err := g.SetRate(500); err != nil {
		t.Fatalf("SetRate(500) error = %v, want nil", err)
	}

	g.mu.Lock()
	firedAfter := g.firedCount
	g.mu.Unlock()
	if firedAfter != 0 {
		t.Fatalf("firedCount immediately after SetRate = %d, want 0 (the measurement window must reset, not carry over ticks fired under the previous rate)", firedAfter)
	}
}

// TestGenerator_AchievedRateFreezesAfterStop covers windowEnd's own
// purpose: once Stop() returns, AchievedRate() must report the run's last
// real measurement, not a value that keeps decaying toward zero as
// wall-clock time passes with the generator no longer firing anything.
func TestGenerator_AchievedRateFreezesAfterStop(t *testing.T) {
	srv, count := countingServer(t)
	g := newTestGenerator(t, srv.URL)
	g.interval = testRate

	g.Start()
	waitForCount(t, count, 5, 2*time.Second)
	g.Stop()

	first := g.AchievedRate()
	if first <= 0 {
		t.Fatalf("AchievedRate() immediately after Stop() = %v, want > 0", first)
	}

	time.Sleep(20 * testRate)
	second := g.AchievedRate()
	if second != first {
		t.Fatalf("AchievedRate() = %v after waiting past Stop(), want it unchanged from %v (the window must freeze at Stop(), not keep decaying)", second, first)
	}
}
