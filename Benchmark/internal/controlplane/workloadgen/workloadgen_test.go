package workloadgen

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cloudbench/internal/controlplane/k8sclient"
	"cloudbench/internal/httpclient"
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

			// A rate this low must saturate the interval, not overflow it
			// into something the pacer reads as "fire constantly". Once
			// requests already in flight from before the SetRate call have
			// landed (the 50ms above), the target must see nothing more.
			if tc.rate == 1e-15 {
				settled := count()
				time.Sleep(100 * time.Millisecond)
				if got := count(); got != settled {
					t.Fatalf("target saw %d more requests at SetRate(%v), want 0 -- the generator is flooding instead of effectively never firing", got-settled, tc.rate)
				}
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

// TestNew_ConfiguresAD3ConnectionRecycling pins New's http.Client to the
// shared internal/httpclient implementation with AD-3's amended values
// (SPEC.md CAP-8): a short connection lifetime, a short IdleConnTimeout, an
// unlimited total idle pool, and a per-host idle pool sized to the
// generator's in-flight cap (well above the old rule's 2, which forced a dial
// per request under load). No other test asserts these exact values against
// the constructed transport, so an accidental future change would otherwise
// go uncaught.
func TestNew_ConfiguresAD3ConnectionRecycling(t *testing.T) {
	g := newTestGenerator(t, "http://frontend.invalid:8080")

	transport, ok := g.client.Transport.(*httpclient.Transport)
	if !ok {
		t.Fatalf("client.Transport = %T, want *httpclient.Transport", g.client.Transport)
	}
	if got := transport.Lifetime(); got != httpclient.DefaultConnLifetime || got > 5*time.Second {
		t.Errorf("connection lifetime = %s, want %s and at most 5s (AD-3)", got, httpclient.DefaultConnLifetime)
	}
	if got := transport.Base.IdleConnTimeout; got != httpclient.DefaultIdleConnTimeout || got > 5*time.Second {
		t.Errorf("IdleConnTimeout = %s, want %s and at most 5s (AD-3)", got, httpclient.DefaultIdleConnTimeout)
	}
	if got := transport.Base.MaxIdleConns; got != 0 {
		t.Errorf("MaxIdleConns = %d, want 0 (unlimited)", got)
	}
	if got := transport.Base.MaxIdleConnsPerHost; got != inFlightCapacity() || got <= 2 {
		t.Errorf("MaxIdleConnsPerHost = %d, want the in-flight cap %d (> 2)", got, inFlightCapacity())
	}
	if got := g.client.Timeout; got != requestTimeout {
		t.Errorf("client Timeout = %s, want %s", got, requestTimeout)
	}
}

// TestGenerator_DialsFreshConnectionAfterIdleTimeout proves AD-3's
// pooled-connection and IdleConnTimeout settings actually cause a pooled
// connection to be reused within the idle window, and then let go and a
// fresh one dialed once that window elapses -- the client-side
// prerequisite that lets Kubernetes' per-connection Service load
// balancing route a new connection to a newly-scaled pod after a
// scale-up (Story 5.3). TestNew_ConfiguresAD3ConnectionRecycling already
// independently pins the real production IdleConnTimeout value, so
// this test's job is only to prove the eviction-then-redial *mechanism*:
// it overrides the shared client's underlying *http.Transport's own
// IdleConnTimeout to a short test-only value (the same white-box field-override pattern this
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

	shared, ok := g.client.Transport.(*httpclient.Transport)
	if !ok {
		t.Fatalf("client.Transport = %T, want *httpclient.Transport", g.client.Transport)
	}
	transport := shared.Base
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
// measurement window -- both halves of it, firedCount back to 0 and
// windowStart to now -- not blend ticks fired under the previous rate
// into the new window's average. Asserted as a white-box check on the
// two fields themselves (same package), which SetRate() resets
// synchronously under mu before returning, avoiding any timing
// dependence on ticks actually having fired yet.
//
// windowStart is the half that matters in a profile run and the half no
// test used to cover: firedCount alone leaves the denominator running
// from the start of the whole run, so stage 1 reads correctly and every
// later stage under-reports progressively (epic-7 retrospective, finding
// A46 -- deleting SetRate's windowStart line passed this entire package).
func TestGenerator_AchievedRateResetsOnSetRate(t *testing.T) {
	srv, count := countingServer(t)
	g := newTestGenerator(t, srv.URL)
	g.interval = testRate

	g.Start()
	defer g.Stop()
	waitForCount(t, count, 5, 2*time.Second)

	g.mu.Lock()
	firedBefore := g.firedCount
	windowStartBefore := g.windowStart
	g.mu.Unlock()
	if firedBefore == 0 {
		t.Fatal("firedCount = 0 before SetRate, want > 0 -- test setup issue: no ticks fired yet")
	}

	if err := g.SetRate(500); err != nil {
		t.Fatalf("SetRate(500) error = %v, want nil", err)
	}

	g.mu.Lock()
	firedAfter := g.firedCount
	windowStartAfter := g.windowStart
	g.mu.Unlock()
	if firedAfter != 0 {
		t.Fatalf("firedCount immediately after SetRate = %d, want 0 (the measurement window must reset, not carry over ticks fired under the previous rate)", firedAfter)
	}
	if !windowStartAfter.After(windowStartBefore) {
		t.Fatalf("windowStart after SetRate = %v, want it advanced past %v (the window's denominator must restart too, or every later stage of a profile under-reports its achieved rate)", windowStartAfter, windowStartBefore)
	}
}

// TestGenerator_AchievedRateMeasuresOnlyTheCurrentRateWindow is
// TestGenerator_AchievedRateResetsOnSetRate's behavioural counterpart:
// the white-box check above proves the two window fields are reset, this
// proves the reset is the one AchievedRate() actually reads. A slow rate
// held long enough to build a low average, then a rate 10x faster held
// briefly, must report roughly the fast rate -- a stale windowStart
// would divide the fast window's sends by the whole run's elapsed time
// and report a blend well below it (epic-7 retrospective, finding A46).
func TestGenerator_AchievedRateMeasuresOnlyTheCurrentRateWindow(t *testing.T) {
	if testing.Short() {
		t.Skip("runs ~900ms")
	}
	srv, _ := countingServer(t)
	g := newTestGenerator(t, srv.URL)

	g.Start()
	defer g.Stop()

	// A slow first window, long enough that carrying its elapsed time
	// into the second window would halve the reported rate or worse.
	if err := g.SetRate(20); err != nil {
		t.Fatalf("SetRate(20) error = %v, want nil", err)
	}
	time.Sleep(600 * time.Millisecond)

	if err := g.SetRate(200); err != nil {
		t.Fatalf("SetRate(200) error = %v, want nil", err)
	}
	time.Sleep(300 * time.Millisecond)

	// Deliberately loose: this test is about which window is measured,
	// not about pacing accuracy (TestGenerator_HoldsRateBelowOldCeiling
	// owns that). Carrying the first window's 600ms would report about
	// 70/s here, far below the floor.
	achieved := g.AchievedRate()
	if achieved < 120 {
		t.Fatalf("AchievedRate() = %.0f after SetRate(200), want >= 120 -- the measurement window did not restart at the rate change, so the new rate is being averaged against time spent at the old one", achieved)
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

// -- clock-based pacer --

// TestGenerator_ReachesRequestedRateAboveTickerCeiling checks that rates
// above what a Go time.Ticker can deliver (about 1000 ticks/s regardless of
// the interval asked for) are still reached: against a fast local target,
// 3000 and 6000 req/s must both achieve at least 85% of the target. Each
// rate runs on its own Generator for ~2s, so the achieved-rate window (reset
// by SetRate) covers a steady state rather than a blend of rates.
func TestGenerator_ReachesRequestedRateAboveTickerCeiling(t *testing.T) {
	if testing.Short() {
		t.Skip("runs ~2s per rate")
	}
	for _, rate := range []float64{3000, 6000} {
		rate := rate
		t.Run(fmt.Sprintf("%.0f_per_second", rate), func(t *testing.T) {
			srv, count := countingServer(t)
			g := newTestGenerator(t, srv.URL)

			g.Start()
			defer g.Stop()
			if err := g.SetRate(rate); err != nil {
				t.Fatalf("SetRate(%v) error = %v, want nil", rate, err)
			}
			time.Sleep(2 * time.Second)

			achieved := g.AchievedRate()
			if want := 0.85 * rate; achieved < want {
				t.Fatalf("AchievedRate() = %.0f at a target of %.0f, want >= %.0f (85%% of target) -- the pacer is limited by timer ticks instead of the clock", achieved, rate, want)
			}
			if got := g.TargetRate(); got != rate {
				t.Fatalf("TargetRate() = %v, want %v", got, rate)
			}
			// The target itself must have seen roughly what the generator
			// claims it sent (some requests are still in flight, so this is a
			// loose lower bound, not an equality).
			if seen, want := float64(count())/2, 0.7*rate; seen < want {
				t.Fatalf("target saw %.0f req/s, want >= %.0f -- AchievedRate() must reflect requests genuinely sent", seen, want)
			}
		})
	}
}

// TestGenerator_HoldsRateBelowOldCeiling pins that the new pacer does not
// overshoot at a rate the per-tick loop already handled: 100 req/s for ~1s
// must land close to 100, neither short nor bursting well above it.
func TestGenerator_HoldsRateBelowOldCeiling(t *testing.T) {
	if testing.Short() {
		t.Skip("runs ~1s")
	}
	srv, count := countingServer(t)
	g := newTestGenerator(t, srv.URL)

	g.Start()
	defer g.Stop()
	if err := g.SetRate(100); err != nil {
		t.Fatalf("SetRate(100) error = %v, want nil", err)
	}
	time.Sleep(time.Second)

	achieved := g.AchievedRate()
	if achieved < 80 || achieved > 120 {
		t.Fatalf("AchievedRate() = %.1f at a target of 100, want within [80, 120]", achieved)
	}
	if got := count(); got < 70 || got > 125 {
		t.Fatalf("target saw %d requests in ~1s at 100/s, want within [70, 125]", got)
	}
}

// blockedServer returns an httptest.Server whose handler holds every request
// until the returned release func is called (safe to call more than once),
// plus a snapshot of how many handler invocations have started. release is
// also registered with t.Cleanup ahead of srv.Close so a failing test cannot
// hang Close() on parked handlers.
func blockedServer(t *testing.T) (srv *httptest.Server, started func() int64, release func()) {
	t.Helper()
	gate := make(chan struct{})
	var once sync.Once
	release = func() { once.Do(func() { close(gate) }) }
	var n atomic.Int64
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		<-gate
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(release) // LIFO: runs before srv.Close
	return srv, n.Load, release
}

// TestGenerator_SaturatedBoundDropsDueSendsAtHighRate covers the "saturated
// bound" I/O row at a rate the clock-based pacer really can over-issue
// (5000/s against a bound of 5): every due send beyond the free slots is
// dropped -- never queued, never counted as achieved -- so the target sees
// exactly the bound, firedCount stops at the bound, and nothing is dispatched
// later when the held requests finish.
func TestGenerator_SaturatedBoundDropsDueSendsAtHighRate(t *testing.T) {
	orig := maxInFlightRequests
	const bound = 5
	maxInFlightRequests = bound
	t.Cleanup(func() { maxInFlightRequests = orig })

	srv, started, release := blockedServer(t)
	g := newTestGenerator(t, srv.URL)

	g.Start()
	defer g.Stop() // Stop is idempotent; this covers an early t.Fatalf
	if err := g.SetRate(5000); err != nil {
		t.Fatalf("SetRate(5000) error = %v, want nil", err)
	}
	time.Sleep(300 * time.Millisecond)

	if got := started(); got != bound {
		t.Fatalf("target saw %d requests while saturated, want exactly %d (the in-flight bound)", got, bound)
	}
	g.mu.Lock()
	fired := g.firedCount
	g.mu.Unlock()
	if fired != bound {
		t.Fatalf("firedCount = %d while saturated, want %d -- a dropped send must not count as fired", fired, bound)
	}
	if achieved, target := g.AchievedRate(), g.TargetRate(); achieved >= target {
		t.Fatalf("AchievedRate() = %v, want it below TargetRate() = %v while saturated", achieved, target)
	}

	// Release the held requests while the generator is still running: the
	// slots become reusable, and over the next ~20ms the target must not see
	// more requests than a generous multiple of the paced rate allows.
	before := started()
	release()
	time.Sleep(20 * time.Millisecond)
	g.Stop()
	after := started()
	if after-before > 5000*30/1000+5*bound {
		t.Fatalf("%d requests started in the ~20ms after release at 5000/s, want no more than about 5000/s plus one in-flight batch", after-before)
	}
}

// TestGenerator_SlowRateToFastRateTakesEffectPromptly covers the "very slow
// to fast" I/O row: SetRate(0.0001) leaves a ~10000s interval, and a
// following SetRate(1000) must take effect within about one bounded wake
// period (100ms), not after the old interval.
func TestGenerator_SlowRateToFastRateTakesEffectPromptly(t *testing.T) {
	srv, count := countingServer(t)
	g := newTestGenerator(t, srv.URL)

	g.Start()
	defer g.Stop()
	if err := g.SetRate(0.0001); err != nil {
		t.Fatalf("SetRate(0.0001) error = %v, want nil", err)
	}
	time.Sleep(30 * time.Millisecond)
	if got := count(); got != 0 {
		t.Fatalf("count = %d at a rate of 0.0001/s, want 0", got)
	}

	if err := g.SetRate(1000); err != nil {
		t.Fatalf("SetRate(1000) error = %v, want nil", err)
	}
	waitForCount(t, count, 50, time.Second)
}

// TestGenerator_ExtremeHighRateStaysWithinInFlightBound covers the "extreme
// high rate" I/O row: SetRate(2e9) is accepted, and against a target that
// never answers the sends per wake-up (and in total) are capped by the
// in-flight bound -- the bound protects the generator, the rate stays
// unbounded.
func TestGenerator_ExtremeHighRateStaysWithinInFlightBound(t *testing.T) {
	orig := maxInFlightRequests
	const bound = 7
	maxInFlightRequests = bound
	t.Cleanup(func() { maxInFlightRequests = orig })

	srv, started, _ := blockedServer(t)
	g := newTestGenerator(t, srv.URL)

	g.Start()
	defer g.Stop()
	if err := g.SetRate(2e9); err != nil {
		t.Fatalf("SetRate(2e9) error = %v, want nil", err)
	}
	// The first wake-up can be up to ~100ms away, and the requests it sends
	// still have to reach the handler; wait for them, then give any request
	// beyond the bound a chance to (wrongly) show up.
	waitForCount(t, started, bound, time.Second)
	time.Sleep(50 * time.Millisecond)

	if got := started(); got != bound {
		t.Fatalf("target saw %d requests at 2e9/s against a blocked target, want exactly %d", got, bound)
	}
	g.mu.Lock()
	fired := g.firedCount
	g.mu.Unlock()
	if fired != bound {
		t.Fatalf("firedCount = %d, want %d", fired, bound)
	}
	if got := g.TargetRate(); got != 2e9 {
		t.Fatalf("TargetRate() = %v, want 2e9", got)
	}
}

// TestGenerator_StopFreezesFiredCount checks that once Stop() has returned,
// firedCount (and so AchievedRate()) no longer changes, even though the
// generator was firing multi-request batches right up to the Stop() call.
// The running gate inside addFired is what keeps a wake-up that raced Stop()
// from counting after windowEnd froze; TestGenerator_AddFiredOnlyWhileRunning
// pins that gate directly.
func TestGenerator_StopFreezesFiredCount(t *testing.T) {
	srv, _ := countingServer(t)
	for i := 0; i < 20; i++ {
		g := newTestGenerator(t, srv.URL)
		g.interval = 200 * time.Microsecond
		g.Start()
		defer g.Stop() // Stop is idempotent; this covers an early t.Fatalf

		// Wait until batches have actually been counted, so Stop() lands
		// while the generator is genuinely firing.
		deadline := time.Now().Add(2 * time.Second)
		for {
			g.mu.Lock()
			n := g.firedCount
			g.mu.Unlock()
			if n > 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("iteration %d: firedCount still 0 after 2s", i)
			}
			time.Sleep(time.Millisecond)
		}
		g.Stop()

		g.mu.Lock()
		first := g.firedCount
		g.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
		g.mu.Lock()
		second := g.firedCount
		g.mu.Unlock()
		if first != second {
			t.Fatalf("iteration %d: firedCount grew after Stop() (%d -> %d)", i, first, second)
		}
	}
}

// TestGenerator_AddFiredOnlyWhileRunning pins the gate that keeps a wake-up
// which raced Stop() from growing firedCount after windowEnd froze: addFired
// adds nothing while g.running is false and adds n while it is true.
func TestGenerator_AddFiredOnlyWhileRunning(t *testing.T) {
	g := newTestGenerator(t, "http://frontend.invalid:8080")

	gen := make(chan struct{})

	g.addFired(gen, 5) // not running
	g.mu.Lock()
	got := g.firedCount
	g.mu.Unlock()
	if got != 0 {
		t.Fatalf("firedCount = %d after addFired(5) while stopped, want 0", got)
	}

	g.mu.Lock()
	g.running = true
	g.stop = gen
	g.mu.Unlock()
	g.addFired(gen, 5)
	g.addFired(gen, 3)
	g.mu.Lock()
	got = g.firedCount
	g.running = false
	g.stop = nil
	g.mu.Unlock()
	if got != 8 {
		t.Fatalf("firedCount = %d after addFired(5) and addFired(3) while running, want 8", got)
	}
}

// TestGenerator_AddFiredIgnoresAStaleGeneration covers the Stop()-then-
// Start() window: Stop() releases mu before waiting for run() to exit, so a
// new generation can already be running while the old run() is still
// finishing a batch. That stale batch must not be credited to the new
// generation's firedCount, which would push AchievedRate() above the target.
func TestGenerator_AddFiredIgnoresAStaleGeneration(t *testing.T) {
	g := newTestGenerator(t, "http://frontend.invalid:8080")
	oldGen := make(chan struct{})
	newGen := make(chan struct{})

	g.mu.Lock()
	g.running = true
	g.stop = newGen
	g.mu.Unlock()

	g.addFired(oldGen, 500) // the previous generation's straggling batch
	g.addFired(newGen, 3)   // the current generation's own batch

	g.mu.Lock()
	got := g.firedCount
	g.running = false
	g.stop = nil
	g.mu.Unlock()
	if got != 3 {
		t.Fatalf("firedCount = %d, want 3 -- a batch from the previous generation must not be credited to the new one", got)
	}
}

// TestRateToInterval covers rateToInterval's saturation: a rate so low that
// 1s/rate exceeds time.Duration's range must saturate to the maximum
// duration (never overflow to a negative or tiny value the pacer would read
// as "fire constantly"), while ordinary and very high rates are unchanged.
func TestRateToInterval(t *testing.T) {
	const maxDuration = time.Duration(math.MaxInt64)
	for _, tc := range []struct {
		name string
		rate float64
		want time.Duration
	}{
		{"one per second", 1, time.Second},
		{"one thousand per second", 1000, time.Millisecond},
		{"truncates below 1ns", 2e9, 0},
		{"overflows int64 nanoseconds", 1e-15, maxDuration},
		{"smallest normal float", math.SmallestNonzeroFloat64, maxDuration},
		{"just past the boundary", 1e9 / 9.3e18, maxDuration},
	} {
		if got := rateToInterval(tc.rate); got != tc.want {
			t.Errorf("%s: rateToInterval(%v) = %v, want %v", tc.name, tc.rate, got, tc.want)
		}
	}
}

// TestGenerator_StallProducesOneBoundedCatchUpBatch covers the "stall" I/O
// row: if the pacing loop is held up (here by holding g.mu, which every
// wake-up needs), the sends that fell due meanwhile are not all dispatched
// afterwards. One catch-up batch, capped at the in-flight capacity, fires
// and the rest is dropped -- no unbounded burst.
func TestGenerator_StallProducesOneBoundedCatchUpBatch(t *testing.T) {
	orig := maxInFlightRequests
	const bound = 50
	maxInFlightRequests = bound
	t.Cleanup(func() { maxInFlightRequests = orig })

	// An in-process transport that answers instantly, so in-flight slots free
	// up immediately: a pacer that kept a backlog would then be limited only
	// by its own logic, not by how fast a real server can accept connections.
	var sent atomic.Int64
	g := newTestGenerator(t, "http://frontend.invalid:8080")
	g.client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		sent.Add(1)
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
	})}
	// 5000/s, set directly so the loop wakes every ~1ms from the start and
	// has a real epoch established before the stall, instead of a SetRate
	// that is only noticed at the first ~100ms wake-up.
	g.interval = 200 * time.Microsecond

	g.Start()
	defer g.Stop()
	waitForCount(t, sent.Load, 1, 2*time.Second)

	// ~300ms at 5000/s is ~1500 sends that fall due while the loop is stuck.
	g.mu.Lock()
	time.Sleep(300 * time.Millisecond)
	g.mu.Unlock()

	before := sent.Load()
	time.Sleep(40 * time.Millisecond)
	delta := sent.Load() - before

	// Correct behavior: one batch of at most `bound` (50) plus ordinary
	// pacing for ~40ms (~200 sends at 5000/s), so roughly 250. Carrying the
	// dropped ~1500 forward as a backlog would keep firing a full batch on
	// every wake-up, roughly 1500 in this window.
	if delta > 600 {
		t.Fatalf("%d requests in the ~40ms after a 300ms stall at 5000/s, want a bounded catch-up plus ordinary pacing (<= 600, expected ~250); a carried-forward backlog would be ~1500", delta)
	}
}

// roundTripFunc adapts a function to http.RoundTripper.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestGenerator_FastToSlowRateChangeResumesAtNewRate covers the other
// direction of the "rate change" row: after running fast, a SetRate to a
// much slower rate must resume at that slower rate promptly. If the pacer's
// issued count were not reset with the epoch, the large count issued at the
// old rate would exceed what the new, slower interval says is due, and
// nothing would fire for as long as it takes the clock to catch up.
func TestGenerator_FastToSlowRateChangeResumesAtNewRate(t *testing.T) {
	srv, count := countingServer(t)
	g := newTestGenerator(t, srv.URL)

	g.Start()
	defer g.Stop()
	if err := g.SetRate(2000); err != nil {
		t.Fatalf("SetRate(2000) error = %v, want nil", err)
	}
	time.Sleep(300 * time.Millisecond)

	if err := g.SetRate(50); err != nil {
		t.Fatalf("SetRate(50) error = %v, want nil", err)
	}
	time.Sleep(50 * time.Millisecond) // let sends already in flight land
	settled := count()
	waitForCount(t, count, settled+5, time.Second)
}

// TestGenerator_RateChangeRestartsPacerEpoch checks that a SetRate after a
// long run is paced against a fresh epoch. The generator runs at the default
// 1s interval for 500ms, then SetRate(20) (50ms interval): if the pacer kept
// its old epoch, the ~600ms elapsed would make ~12 requests due at once at
// the new interval, so the count 150ms later would be well above the handful
// (about 1-3) that fresh pacing produces.
func TestGenerator_RateChangeRestartsPacerEpoch(t *testing.T) {
	srv, count := countingServer(t)
	g := newTestGenerator(t, srv.URL)

	g.Start()
	defer g.Stop()
	time.Sleep(500 * time.Millisecond)
	if err := g.SetRate(20); err != nil {
		t.Fatalf("SetRate(20) error = %v, want nil", err)
	}
	time.Sleep(150 * time.Millisecond)

	if got := count(); got > 5 {
		t.Fatalf("count = %d, 150ms after SetRate(20) following a 500ms run, want <= 5 (a stale epoch would dump ~12 at once)", got)
	}
}

// TestWakePeriod pins the clamp of the wake period to [1ms, 100ms]: the
// floor is what stops the loop busy-spinning at extreme rates, the ceiling is
// what lets a SetRate from a very slow rate take effect promptly.
func TestWakePeriod(t *testing.T) {
	for _, tc := range []struct {
		in, want time.Duration
	}{
		{0, time.Millisecond},
		{time.Nanosecond, time.Millisecond},
		{time.Millisecond, time.Millisecond},
		{5 * time.Millisecond, 5 * time.Millisecond},
		{100 * time.Millisecond, 100 * time.Millisecond},
		{time.Hour, 100 * time.Millisecond},
	} {
		if got := wakePeriod(tc.in); got != tc.want {
			t.Errorf("wakePeriod(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

// TestGenerator_RampSubStagesFireOnlyWhenLongerThanOneInterval drives a real
// multi-stage ramp through the generator -- the test epic-7 retro A9 found
// missing, and the reason that finding "most justifies the retro": Story 6
// tested only that a ramp expands into the right stage list, Story 7 tested
// only high rates, and neither saw that the two interact.
//
// Every SetRate restarts the pacer's epoch and issued count, so a stage's
// first request is not due until a full 1/rate has elapsed. A sub-stage
// shorter than its own request interval therefore fires nothing at all, which
// is what the ramp defaults walk straight into: ramp 1 -> 10 over 10s expands
// to ten 1s sub-stages, and the first of them asks 1 req/s for 1s. Both
// halves are pinned here -- a sub-stage below the floor fires zero, and one
// comfortably above it fires on every step of a real ramp -- so a change to
// either the epoch reset or the default granularity has to come past a test.
func TestGenerator_RampSubStagesFireOnlyWhenLongerThanOneInterval(t *testing.T) {
	if testing.Short() {
		t.Skip("runs ~900ms of real ramp stages")
	}
	srv, served := countingServer(t)
	g := newTestGenerator(t, srv.URL)

	g.Start()
	t.Cleanup(g.Stop)

	// Below the floor: 5 req/s is a 200ms interval, held for 60ms. The first
	// request is not due until 200ms after the SetRate, so this sub-stage
	// cannot fire even once.
	if err := g.SetRate(5); err != nil {
		t.Fatalf("SetRate(5) error = %v, want nil", err)
	}
	before := served()
	time.Sleep(60 * time.Millisecond)
	if fired := served() - before; fired != 0 {
		t.Errorf("a 60ms sub-stage at 5 req/s (200ms interval) fired %d requests, want 0 -- the per-request interval is a real floor on how briefly a rate can be held", fired)
	}

	// Above the floor: a 4-step ramp from 50 to 200 req/s, each step held
	// 150ms, every interval (20ms down to 5ms) far shorter than its step.
	// Every step must actually fire, which is what makes a ramp a ramp.
	for i, rate := range []float64{50, 100, 150, 200} {
		if err := g.SetRate(rate); err != nil {
			t.Fatalf("ramp step %d: SetRate(%v) error = %v, want nil", i+1, rate, err)
		}
		stepStart := served()
		time.Sleep(150 * time.Millisecond)
		if fired := served() - stepStart; fired < 2 {
			t.Errorf("ramp step %d (%v req/s for 150ms) fired %d requests, want at least 2", i+1, rate, fired)
		}
	}
}

// TestNew_TrimsEveryTrailingSlash pins epic-7 retro A13's fix: an address
// ending in more than one slash must not leave a stray one behind, which
// would double up in every request URL built from it ("http://host//orders").
// cmd/profile-runner's copy of this validation already used TrimRight for
// exactly this reason while this one still used TrimSuffix, so the two
// binaries disagreed on the same input.
func TestNew_TrimsEveryTrailingSlash(t *testing.T) {
	srv, served := countingServer(t)

	for _, addr := range []string{srv.URL, srv.URL + "/", srv.URL + "//", srv.URL + "///"} {
		g, err := New(addr)
		if err != nil {
			t.Fatalf("New(%q) error = %v, want nil", addr, err)
		}
		if g.frontendAddr != srv.URL {
			t.Errorf("New(%q).frontendAddr = %q, want %q", addr, g.frontendAddr, srv.URL)
		}

		// The counting server fails the test on any path other than
		// "/orders", so a stray slash is caught as a real request too, not
		// only as a field comparison.
		before := served()
		g.interval = testRate
		g.Start()
		time.Sleep(50 * time.Millisecond)
		g.Stop()
		if served() == before {
			t.Errorf("New(%q): no request reached the target, want at least one", addr)
		}
	}
}

// TestNew_CapturesInFlightCapacityOnce pins epic-7 retro A25/A43: the
// connection pool and each generation's in-flight semaphore must both be
// sized from one read of maxInFlightRequests, taken in New. When the value
// was read twice, raising the package var between New and Start grew the
// semaphore while the pool stayed at the old size -- a generator that dials
// per request under load, which is the AD-3 collapse internal/httpclient
// exists to prevent. Both halves are asserted: the transport's pool size,
// and the semaphore's actual behavior against a blocked handler.
func TestNew_CapturesInFlightCapacityOnce(t *testing.T) {
	orig := maxInFlightRequests
	const atConstruction = 3
	maxInFlightRequests = atConstruction
	t.Cleanup(func() { maxInFlightRequests = orig })

	srv, started, release := blockedServer(t)
	g := newTestGenerator(t, srv.URL)

	// Any second read of the package var would see this larger value.
	maxInFlightRequests = atConstruction + 20

	if g.inFlightCap != atConstruction {
		t.Errorf("inFlightCap = %d, want %d captured in New", g.inFlightCap, atConstruction)
	}
	transport, ok := g.client.Transport.(*httpclient.Transport)
	if !ok {
		t.Fatalf("client.Transport = %T, want *httpclient.Transport", g.client.Transport)
	}
	if got := transport.Base.MaxIdleConnsPerHost; got != atConstruction {
		t.Errorf("MaxIdleConnsPerHost = %d, want %d (the same single read)", got, atConstruction)
	}

	g.Start()
	defer g.Stop() // idempotent; covers an early t.Fatalf
	if err := g.SetRate(5000); err != nil {
		t.Fatalf("SetRate(5000) error = %v, want nil", err)
	}
	time.Sleep(300 * time.Millisecond)

	if got := started(); got != atConstruction {
		t.Fatalf("target saw %d requests against a blocked handler, want exactly %d -- the semaphore must come from New's read, not the later, larger one", got, atConstruction)
	}
	release()
}

// TestGenerator_StatusReportsCoherentSnapshot is Status()'s first direct test
// (epic-7 retro A32). The method exists to return state, target rate and
// achieved rate as one atomic snapshot, yet it was exercised only through the
// api package's fake, so a wrong field order or a dropped field would have
// shipped green here. Covers all three reportable situations -- never
// started, running, stopped -- and checks each field against the individual
// accessor Status() replaces.
func TestGenerator_StatusReportsCoherentSnapshot(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	g := newTestGenerator(t, srv.URL)

	// Never started: stopped, New's default target rate, nothing achieved.
	state, target, achieved := g.Status()
	if state != StateStopped {
		t.Errorf("Status() state = %q, want %q before Start", state, StateStopped)
	}
	if want := 1 / defaultRate.Seconds(); target != want {
		t.Errorf("Status() targetRate = %v, want %v (New's default)", target, want)
	}
	if achieved != 0 {
		t.Errorf("Status() achievedRate = %v, want 0 before any request fires", achieved)
	}

	// Running, after a SetRate: every field moves, and each agrees with the
	// accessor it stands in for. SetRate must follow Start -- it rejects a
	// rate change while stopped rather than queueing one (AD-23).
	const wantTarget = 100
	g.Start()
	if err := g.SetRate(wantTarget); err != nil {
		t.Fatalf("SetRate(%d) error = %v, want nil", wantTarget, err)
	}
	time.Sleep(150 * time.Millisecond)

	state, target, achieved = g.Status()
	if state != StateRunning {
		t.Errorf("Status() state = %q, want %q while running", state, StateRunning)
	}
	if target != wantTarget {
		t.Errorf("Status() targetRate = %v, want %v (the rate SetRate took)", target, wantTarget)
	}
	if achieved <= 0 {
		t.Errorf("Status() achievedRate = %v, want > 0 after ~150ms at %d req/s", achieved, wantTarget)
	}
	if got := g.State(); got != state {
		t.Errorf("Status() state = %q, but State() = %q -- the snapshot must not disagree with the accessor", state, got)
	}
	if got := g.TargetRate(); got != target {
		t.Errorf("Status() targetRate = %v, but TargetRate() = %v", target, got)
	}

	// Stopped: the target rate survives (Start deliberately does not reset
	// it, epic-5-retro Finding B) and the achieved rate freezes at the
	// window's end rather than decaying toward zero as wall time passes.
	g.Stop()
	state, target, frozen := g.Status()
	if state != StateStopped {
		t.Errorf("Status() state = %q, want %q after Stop", state, StateStopped)
	}
	if target != wantTarget {
		t.Errorf("Status() targetRate = %v after Stop, want %v preserved", target, wantTarget)
	}
	if frozen <= 0 {
		t.Fatalf("Status() achievedRate = %v after Stop, want the frozen window value > 0", frozen)
	}
	time.Sleep(50 * time.Millisecond)
	if _, _, again := g.Status(); again != frozen {
		t.Errorf("Status() achievedRate = %v, want it frozen at %v once stopped", again, frozen)
	}
}

// TestGenerator_StatusRacesStartStopAndSetRateWithoutPanicOrDeadlock drives
// Status() against concurrent Start, Stop and SetRate under -race. Every
// other concurrency-sensitive path here has a targeted race test
// (SetRateRacesStop, SetRateRacesStart, RapidStartStop); the one method whose
// entire reason for existing is an atomicity invariant had none (epic-7 retro
// A32). Beyond the race detector, it asserts the snapshot is never internally
// impossible: the state is always one of the two real states, and the target
// rate is always a rate someone actually set -- never zero, which would mean
// Status() had read a half-updated Generator.
func TestGenerator_StatusRacesStartStopAndSetRateWithoutPanicOrDeadlock(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	g := newTestGenerator(t, srv.URL)
	g.interval = testRate
	t.Cleanup(g.Stop)

	done := make(chan struct{})
	var wg sync.WaitGroup
	for _, work := range []func(){
		func() {
			for {
				select {
				case <-done:
					return
				default:
					g.Start()
					g.Stop()
				}
			}
		},
		func() {
			rate := 1.0
			for {
				select {
				case <-done:
					return
				default:
					rate++
					// A SetRate that loses the race against the
					// Start/Stop goroutine returns
					// workload_not_running, which is correct
					// behavior, not a failure -- same as
					// TestGenerator_SetRateRacesStopWithoutPanicOrDeadlock.
					_ = g.SetRate(rate)
				}
			}
		},
		func() {
			for {
				select {
				case <-done:
					return
				default:
					state, target, achieved := g.Status()
					if state != StateRunning && state != StateStopped {
						t.Errorf("Status() state = %q, want %q or %q", state, StateRunning, StateStopped)
						return
					}
					if target <= 0 {
						t.Errorf("Status() targetRate = %v, want > 0 -- a rate was always set", target)
						return
					}
					if achieved < 0 {
						t.Errorf("Status() achievedRate = %v, want >= 0", achieved)
						return
					}
				}
			}
		},
	} {
		wg.Add(1)
		go func(fn func()) {
			defer wg.Done()
			fn()
		}(work)
	}

	time.Sleep(200 * time.Millisecond)
	close(done)
	wg.Wait()
}
