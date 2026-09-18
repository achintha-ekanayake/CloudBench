package workloadgen

import (
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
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
// (or more) per tick -- set directly on the Generator (a white-box test,
// same package), never through any exported API, since Story 5.2's
// set_rate is explicitly out of scope for this story.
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
	g.rate = testRate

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
	g.rate = testRate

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
	g.rate = testRate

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
	g2.rate = testRate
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
	g.rate = testRate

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
