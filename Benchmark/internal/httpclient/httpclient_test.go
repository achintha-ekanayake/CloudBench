package httpclient

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// trackedServer is an httptest.Server that records, from the server's side,
// how many TCP connections it accepted, how many requests it served, and how
// old each request's connection was when the request arrived -- the
// observable facts CAP-8's success criteria are stated in.
type trackedServer struct {
	*httptest.Server

	mu       sync.Mutex
	born     map[string]time.Time // RemoteAddr -> time the connection was accepted
	conns    int
	requests int
	maxAge   time.Duration
	addrs    []string // RemoteAddr of the connection that served each request, in arrival order
}

// newTrackedServer starts a tracked server. inner, if non-nil, writes the
// response; the default is a bare 200. Every request body is drained so a
// POST body never keeps a connection from being reusable.
func newTrackedServer(t *testing.T, inner http.HandlerFunc) *trackedServer {
	t.Helper()
	ts := &trackedServer{born: map[string]time.Time{}}
	ts.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ts.mu.Lock()
		ts.requests++
		ts.addrs = append(ts.addrs, r.RemoteAddr)
		if b, ok := ts.born[r.RemoteAddr]; ok {
			if age := time.Since(b); age > ts.maxAge {
				ts.maxAge = age
			}
		}
		ts.mu.Unlock()

		_, _ = io.Copy(io.Discard, r.Body)
		if inner != nil {
			inner(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	ts.Config.ConnState = func(c net.Conn, s http.ConnState) {
		if s != http.StateNew {
			return
		}
		ts.mu.Lock()
		ts.conns++
		ts.born[c.RemoteAddr().String()] = time.Now()
		ts.mu.Unlock()
	}
	ts.Start()
	t.Cleanup(ts.Close)
	return ts
}

func (ts *trackedServer) connCount() int {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return ts.conns
}

func (ts *trackedServer) requestCount() int {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return ts.requests
}

func (ts *trackedServer) maxConnAge() time.Duration {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return ts.maxAge
}

func (ts *trackedServer) requestAddrs() []string {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return append([]string(nil), ts.addrs...)
}

// newTestClient builds a client from cfg and registers its idle-connection
// cleanup.
func newTestClient(t *testing.T, cfg Config) (*http.Client, *Transport) {
	t.Helper()
	client := New(cfg)
	tr, ok := client.Transport.(*Transport)
	if !ok {
		t.Fatalf("client.Transport = %T, want *Transport", client.Transport)
	}
	t.Cleanup(client.CloseIdleConnections)
	return client, tr
}

// do issues one request, with or without a body, and drains and closes the
// response so its connection is eligible for reuse. A request error or a
// non-200 status fails the test.
func do(t *testing.T, client *http.Client, url string, withBody bool) {
	t.Helper()
	if err := doErr(client, url, withBody); err != nil {
		t.Fatalf("request failed: %v", err)
	}
}

func doErr(client *http.Client, url string, withBody bool) error {
	var req *http.Request
	var err error
	if withBody {
		req, err = http.NewRequest(http.MethodPost, url, bytes.NewReader([]byte("payload")))
	} else {
		req, err = http.NewRequest(http.MethodGet, url, nil)
	}
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusOK {
		return &statusError{resp.StatusCode}
	}
	return nil
}

type statusError struct{ code int }

func (e *statusError) Error() string { return "unexpected status " + strconv.Itoa(e.code) }

// TestSustainedLoad_BoundsDialsAndConnectionAge is CAP-8's core claim, at a
// scaled-down lifetime: ~20 concurrent workers hammering a local server for
// ~3s with a 500ms lifetime dial far fewer than one connection per request
// (at most 5%), yet dial at least once per lifetime window (recycling really
// happens), and no connection carries a request that arrives later than the
// lifetime + IdleConnTimeout + a small tolerance after it was accepted. (A
// connection is checked against its lifetime only when a request picks it, so
// one idle in the pool can carry one more request; the transport's own idle
// timer bounds that, which is why the bound includes IdleConnTimeout.)
// This handler answers immediately, so connections here are idle between
// requests and the idle timer really does bound their age. That is the
// sustained-load regime AD-3 cares about, and it is the only regime this
// bound holds in -- a request slower than IdleConnTimeout keeps its
// connection busy rather than idle, and the next request can pick it older
// than this; see DefaultIdleConnTimeout's own comment.
// Requests without a
// body (GET) and with one (POST) retire through different mechanisms, so
// each kind runs against its own server -- a shared server would share one
// connection pool, and the kind that retires correctly would mask the other.
func TestSustainedLoad_BoundsDialsAndConnectionAge(t *testing.T) {
	if testing.Short() {
		t.Skip("runs ~3s of sustained load")
	}
	const (
		lifetime  = 500 * time.Millisecond
		idle      = 100 * time.Millisecond
		tolerance = 250 * time.Millisecond
		workers   = 20
		duration  = 3 * time.Second
	)
	client, _ := newTestClient(t, Config{
		ConnLifetime:        lifetime,
		IdleConnTimeout:     idle,
		MaxIdleConnsPerHost: 100,
		Timeout:             5 * time.Second,
	})

	kinds := []struct {
		name     string
		withBody bool
		srv      *trackedServer
		sent     atomic.Int64
		failed   atomic.Int64
		firstErr atomic.Pointer[errBox]
	}{
		{name: "no body (GET)", withBody: false, srv: newTrackedServer(t, nil)},
		{name: "with body (POST)", withBody: true, srv: newTrackedServer(t, nil)},
	}

	deadline := time.Now().Add(duration)
	start := time.Now()
	var wg sync.WaitGroup
	for i := range kinds {
		k := &kinds[i]
		for w := 0; w < workers/len(kinds); w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for time.Now().Before(deadline) {
					k.sent.Add(1)
					if err := doErr(client, k.srv.URL, k.withBody); err != nil {
						k.failed.Add(1)
						k.firstErr.CompareAndSwap(nil, &errBox{err})
					}
				}
			}()
		}
	}
	wg.Wait()
	elapsed := time.Since(start)

	for i := range kinds {
		k := &kinds[i]
		requests := int(k.sent.Load())
		conns := k.srv.connCount()
		if requests < 2000 {
			t.Errorf("%s: only %d requests sent in %s, want >= 2000 for a meaningful ratio", k.name, requests, elapsed)
			continue
		}
		if got := k.failed.Load(); got != 0 {
			t.Errorf("%s: %d of %d requests failed, want 0 (first: %v)", k.name, got, requests, k.firstErr.Load().err)
		}
		if got := k.srv.requestCount(); got != requests {
			t.Errorf("%s: server saw %d requests, client sent %d -- a request was lost or duplicated", k.name, got, requests)
		}
		if maxConns := requests / 20; conns > maxConns { // 5%
			t.Errorf("%s: dialed %d connections for %d requests, want <= %d (5%%)", k.name, conns, requests, maxConns)
		}
		if minConns := int(elapsed / lifetime); conns < minConns {
			t.Errorf("%s: dialed only %d connections in %s with a %s lifetime, want >= %d -- connections are not being recycled", k.name, conns, elapsed, lifetime, minConns)
		}
		if got := k.srv.maxConnAge(); got > lifetime+idle+tolerance {
			t.Errorf("%s: a connection served a request %s after it was accepted, want <= %s (lifetime %s + idle timeout %s + tolerance %s)", k.name, got, lifetime+idle+tolerance, lifetime, idle, tolerance)
		}
	}
}

// TestReuseWithinWindow proves the client pools connections at all: two
// back-to-back requests well inside both windows share one connection. A
// client that dialed per request would defeat the point of this whole
// package.
func TestReuseWithinWindow(t *testing.T) {
	for _, withBody := range []bool{false, true} {
		srv := newTrackedServer(t, nil)
		client, _ := newTestClient(t, Config{
			ConnLifetime:        10 * time.Second,
			IdleConnTimeout:     10 * time.Second,
			MaxIdleConnsPerHost: 10,
		})

		do(t, client, srv.URL, withBody)
		do(t, client, srv.URL, withBody)

		if got := srv.connCount(); got != 1 {
			t.Errorf("withBody=%v: connections after two back-to-back requests = %d, want 1 (reuse)", withBody, got)
		}
	}
}

// TestIdleExpiry proves IdleConnTimeout still applies: after a pause longer
// than it, the next request dials a fresh connection.
func TestIdleExpiry(t *testing.T) {
	const idle = 20 * time.Millisecond
	srv := newTrackedServer(t, nil)
	client, _ := newTestClient(t, Config{
		ConnLifetime:        10 * time.Second,
		IdleConnTimeout:     idle,
		MaxIdleConnsPerHost: 10,
	})

	do(t, client, srv.URL, false)
	time.Sleep(10 * idle)
	do(t, client, srv.URL, false)

	if got := srv.connCount(); got != 2 {
		t.Fatalf("connections after a pause longer than IdleConnTimeout = %d, want 2 (a fresh dial)", got)
	}
}

// TestRetireAfterLifetime proves a connection that reaches its lifetime while
// it is being used completes the request it was picked for -- normally,
// exactly once, no error -- and is then not reused. It runs for a
// request without a body (retired through Request.Close) and with one (POST;
// retired through a Connection: close header, because the transport snapshots
// Request.Close before the connection is chosen whenever a body is present).
func TestRetireAfterLifetime(t *testing.T) {
	const lifetime = 50 * time.Millisecond
	for _, tc := range []struct {
		name     string
		withBody bool
	}{
		{"no body (GET)", false},
		{"with body (POST)", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newTrackedServer(t, nil)
			client, _ := newTestClient(t, Config{
				ConnLifetime:        lifetime,
				IdleConnTimeout:     10 * time.Second,
				MaxIdleConnsPerHost: 10,
			})

			do(t, client, srv.URL, tc.withBody) // dials connection A
			time.Sleep(3 * lifetime)            // A is now past its lifetime, but idle and pooled
			do(t, client, srv.URL, tc.withBody) // picks A: must complete normally, then retire A
			if got := srv.connCount(); got != 1 {
				t.Fatalf("connections after the request on the aged connection = %d, want 1 (it was still the one picked)", got)
			}
			do(t, client, srv.URL, tc.withBody) // must not reuse A

			if got := srv.connCount(); got != 2 {
				t.Errorf("connections after the third request = %d, want 2 (the aged connection must not be reused)", got)
			}
			if got := srv.requestCount(); got != 3 {
				t.Errorf("server saw %d requests, want exactly 3 (no retry, no duplicate)", got)
			}
			addrs := srv.requestAddrs()
			if len(addrs) == 3 && (addrs[0] != addrs[1] || addrs[1] == addrs[2]) {
				t.Errorf("connections per request = %v, want the first two on one connection and the third on another", addrs)
			}
		})
	}
}

// TestCallerRequestIsNotMutated proves RoundTrip works on a copy: after a
// request that triggered retirement, the caller's *http.Request still has
// Close == false, an untouched Header, and its original context, and the
// response's Request is the caller's. The aged connection is idle and
// pooled, so it is the one picked and the retire-on-use path (the one that
// writes a header or sets Close) actually runs.
func TestCallerRequestIsNotMutated(t *testing.T) {
	const lifetime = 30 * time.Millisecond
	type ctxKey struct{}
	for _, withBody := range []bool{false, true} {
		srv := newTrackedServer(t, nil)
		client, _ := newTestClient(t, Config{
			ConnLifetime:        lifetime,
			IdleConnTimeout:     10 * time.Second,
			MaxIdleConnsPerHost: 10,
		})
		do(t, client, srv.URL, withBody) // dial the connection
		time.Sleep(4 * lifetime)         // age it past the lifetime

		ctx := context.WithValue(context.Background(), ctxKey{}, "v")
		var body io.Reader
		method := http.MethodGet
		if withBody {
			body = bytes.NewReader([]byte("payload"))
			method = http.MethodPost
		}
		req, err := http.NewRequestWithContext(ctx, method, srv.URL, body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Test", "1")
		wantHeader := req.Header.Clone()

		resp, err := client.Transport.RoundTrip(req) // straight to the transport: no http.Client copy of req in between
		if err != nil {
			t.Fatalf("withBody=%v: RoundTrip: %v", withBody, err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()

		if srv.connCount() != 1 {
			t.Fatalf("withBody=%v: the aged connection was not the one used (conns=%d), so this test did not exercise retirement", withBody, srv.connCount())
		}
		if req.Close {
			t.Errorf("withBody=%v: caller's req.Close = true, want false", withBody)
		}
		if !reflect.DeepEqual(req.Header, wantHeader) {
			t.Errorf("withBody=%v: caller's req.Header = %v, want unchanged %v", withBody, req.Header, wantHeader)
		}
		if req.Context() != ctx {
			t.Errorf("withBody=%v: caller's req context was replaced", withBody)
		}
		if resp.Request != req {
			t.Errorf("withBody=%v: resp.Request is not the caller's request", withBody)
		}
	}
}

// TestUnknownAgeConnection proves a connection this package's dialer did not
// produce (here: the transport's DialContext replaced with a bare dialer, as
// a test or a future custom transport might) never panics and is simply
// recycled by IdleConnTimeout alone -- it is reused even far past the
// lifetime, because its age is unknown.
func TestUnknownAgeConnection(t *testing.T) {
	const lifetime = 10 * time.Millisecond
	for _, withBody := range []bool{false, true} {
		srv := newTrackedServer(t, nil)
		client, tr := newTestClient(t, Config{
			ConnLifetime:        lifetime,
			IdleConnTimeout:     10 * time.Second,
			MaxIdleConnsPerHost: 10,
		})
		tr.Base.DialContext = (&net.Dialer{}).DialContext

		do(t, client, srv.URL, withBody)
		time.Sleep(5 * lifetime)
		do(t, client, srv.URL, withBody)
		time.Sleep(5 * lifetime)
		do(t, client, srv.URL, withBody)

		if got := srv.connCount(); got != 1 {
			t.Errorf("withBody=%v: connections = %d, want 1 -- an unknown-age connection falls back to idle-timeout recycling", withBody, got)
		}
	}
}

// TestServerClosesFirst proves a server that ends every connection itself
// (Connection: close) is handled normally: every request succeeds, and each
// dials exactly one connection -- no extra dial, no error.
func TestServerClosesFirst(t *testing.T) {
	for _, withBody := range []bool{false, true} {
		srv := newTrackedServer(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Connection", "close")
			w.WriteHeader(http.StatusOK)
		})
		client, _ := newTestClient(t, Config{
			ConnLifetime:        10 * time.Second,
			IdleConnTimeout:     10 * time.Second,
			MaxIdleConnsPerHost: 10,
		})

		const n = 4
		for i := 0; i < n; i++ {
			do(t, client, srv.URL, withBody)
		}
		if got := srv.connCount(); got != n {
			t.Errorf("withBody=%v: connections for %d requests to a closing server = %d, want %d", withBody, n, got, n)
		}
		if got := srv.requestCount(); got != n {
			t.Errorf("withBody=%v: server saw %d requests, want %d", withBody, got, n)
		}
	}
}

// TestNew_AppliesConfig pins the transport settings New derives from its
// Config, including the AD-3-relevant ones: a bounded idle lifetime, an
// unbounded total idle pool, and the caller's per-host pool size.
func TestNew_AppliesConfig(t *testing.T) {
	client, tr := newTestClient(t, Config{
		ConnLifetime:        7 * time.Second,
		IdleConnTimeout:     3 * time.Second,
		MaxIdleConnsPerHost: 42,
		Timeout:             9 * time.Second,
	})
	if client.Timeout != 9*time.Second {
		t.Errorf("Timeout = %s, want 9s", client.Timeout)
	}
	if tr.Lifetime() != 7*time.Second {
		t.Errorf("Lifetime() = %s, want 7s", tr.Lifetime())
	}
	if tr.Base.IdleConnTimeout != 3*time.Second {
		t.Errorf("IdleConnTimeout = %s, want 3s", tr.Base.IdleConnTimeout)
	}
	if tr.Base.MaxIdleConnsPerHost != 42 {
		t.Errorf("MaxIdleConnsPerHost = %d, want 42", tr.Base.MaxIdleConnsPerHost)
	}
	if tr.Base.MaxIdleConns != 0 {
		t.Errorf("MaxIdleConns = %d, want 0 (unlimited)", tr.Base.MaxIdleConns)
	}
}

// TestNew_DefaultsUnsetFields proves a zero Config gets the production
// defaults rather than a zero lifetime (which would retire every connection
// after one request) or http.Transport's implicit per-host pool of 2.
func TestNew_DefaultsUnsetFields(t *testing.T) {
	_, tr := newTestClient(t, Config{})
	if tr.Lifetime() != DefaultConnLifetime {
		t.Errorf("Lifetime() = %s, want %s", tr.Lifetime(), DefaultConnLifetime)
	}
	if tr.Base.IdleConnTimeout != DefaultIdleConnTimeout {
		t.Errorf("IdleConnTimeout = %s, want %s", tr.Base.IdleConnTimeout, DefaultIdleConnTimeout)
	}
	if tr.Base.MaxIdleConnsPerHost <= 2 {
		t.Errorf("MaxIdleConnsPerHost = %d, want > 2", tr.Base.MaxIdleConnsPerHost)
	}
}

// TestDefaultConnLifetime_IsTheMeasuredSecond pins DefaultConnLifetime by
// value rather than against itself. Every other assertion on it compares some
// transport's lifetime to this same constant, so reverting the constant to the
// old 5s satisfies all of them -- AD-3's ceiling is <= 5s, so even the "> 5s"
// guards in cmd/frontend's and workloadgen's tests let 5s through -- and would
// silently undo a measured improvement: the worst per-pod imbalance 20s after
// a frontend 1->3 scale at 1200 req/s fell from 6.9x at a 5s lifetime to 2.3x
// at 1s (Story 8, spec-load-profile-driver), which is what AD-3's amendment
// cites. If a later capacity run measures a better value, this test is meant
// to fail: change it deliberately and record the new measurement with it.
func TestDefaultConnLifetime_IsTheMeasuredSecond(t *testing.T) {
	if DefaultConnLifetime != 1*time.Second {
		t.Errorf("DefaultConnLifetime = %s, want 1s (measured; see this test's comment)", DefaultConnLifetime)
	}
}

type errBox struct{ err error }

// TestNilHeaderRequestWithBodyIsStillRetired proves a hand-built request that
// arrives with a nil Header (a direct RoundTrip caller, not http.NewRequest)
// and a body still retires an aged connection: the mark is a header, so it
// needs a map to be written into.
func TestNilHeaderRequestWithBodyIsStillRetired(t *testing.T) {
	const lifetime = 50 * time.Millisecond
	srv := newTrackedServer(t, nil)
	client, _ := newTestClient(t, Config{
		ConnLifetime:        lifetime,
		IdleConnTimeout:     10 * time.Second,
		MaxIdleConnsPerHost: 10,
	})
	target, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	send := func() {
		req := &http.Request{
			Method:        http.MethodPost,
			URL:           target,
			Body:          io.NopCloser(bytes.NewReader([]byte("payload"))),
			ContentLength: int64(len("payload")),
			// Header deliberately nil.
		}
		resp, err := client.Transport.RoundTrip(req)
		if err != nil {
			t.Fatalf("RoundTrip: %v", err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}

	send()                   // dials connection A
	time.Sleep(3 * lifetime) // A is past its lifetime, idle and pooled
	send()                   // picks A: must complete, then retire A
	if got := srv.connCount(); got != 1 {
		t.Fatalf("connections after the request on the aged connection = %d, want 1", got)
	}
	send() // must not reuse A
	if got := srv.connCount(); got != 2 {
		t.Errorf("connections after the third request = %d, want 2 (the aged connection was not retired: a nil Header defeated the mark)", got)
	}
}

// balancer is a minimal per-connection TCP load balancer, standing in for
// Kubernetes' ClusterIP behavior: each accepted connection is pinned to one
// backend, chosen round-robin from the current list, for its whole life.
type balancer struct {
	ln       net.Listener
	mu       sync.Mutex
	backends []string
	next     int
}

func newBalancer(t *testing.T, backends ...string) *balancer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	b := &balancer{ln: ln, backends: backends}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go b.pipe(c)
		}
	}()
	return b
}

func (b *balancer) set(backends ...string) {
	b.mu.Lock()
	b.backends = backends
	b.mu.Unlock()
}

func (b *balancer) pick() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	addr := b.backends[b.next%len(b.backends)]
	b.next++
	return addr
}

func (b *balancer) pipe(client net.Conn) {
	backend, err := net.Dial("tcp", b.pick())
	if err != nil {
		client.Close()
		return
	}
	done := make(chan struct{}, 2)
	cp := func(dst, src net.Conn) { _, _ = io.Copy(dst, src); done <- struct{}{} }
	go cp(backend, client)
	go cp(client, backend)
	<-done
	client.Close()
	backend.Close()
}

// TestScaleUpReachesNewBackendWithinLifetime proves AD-3's actual purpose,
// which every other test here only proxies: when a backend is added behind a
// per-connection load balancer while a client is under steady load, the new
// backend starts receiving traffic within about one lifetime (plus the idle
// timeout), because the client's connections are replaced. The control run
// shows the failure this guards against: with no lifetime bound and a large
// idle pool, the same load never opens a new connection, so the new backend
// gets nothing.
func TestScaleUpReachesNewBackendWithinLifetime(t *testing.T) {
	if testing.Short() {
		t.Skip("runs ~2s per case")
	}
	const (
		lifetime = 200 * time.Millisecond
		idle     = 50 * time.Millisecond
		workers  = 5
	)
	host := func(u string) string { return strings.TrimPrefix(u, "http://") }

	run := func(t *testing.T, connLifetime time.Duration) (newBackendRequests int64) {
		oldSrv := newTrackedServer(t, nil)
		newSrv := newTrackedServer(t, nil)
		lb := newBalancer(t, host(oldSrv.URL))
		client, _ := newTestClient(t, Config{
			ConnLifetime:        connLifetime,
			IdleConnTimeout:     idle,
			MaxIdleConnsPerHost: 50,
			Timeout:             5 * time.Second,
		})
		// Idle timeout must not be the thing that rotates connections in the
		// control run, so keep them busy: the workers never pause.
		stop := make(chan struct{})
		var wg sync.WaitGroup
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					select {
					case <-stop:
						return
					default:
					}
					req, err := http.NewRequest(http.MethodGet, "http://"+lb.ln.Addr().String(), nil)
					if err != nil {
						return
					}
					resp, err := client.Do(req)
					if err != nil {
						continue
					}
					_, _ = io.Copy(io.Discard, resp.Body)
					resp.Body.Close()
				}
			}()
		}
		time.Sleep(4 * lifetime) // steady state: every connection is pinned to the old backend
		lb.set(host(oldSrv.URL), host(newSrv.URL))
		time.Sleep(lifetime + idle + 600*time.Millisecond)
		close(stop)
		wg.Wait()
		return int64(newSrv.requestCount())
	}

	t.Run("with a lifetime bound the new backend receives traffic", func(t *testing.T) {
		if got := run(t, lifetime); got < 50 {
			t.Errorf("new backend received %d requests after the scale event, want traffic within about one lifetime (>= 50)", got)
		}
	})
	t.Run("control: without a lifetime bound the new backend is starved", func(t *testing.T) {
		if got := run(t, time.Hour); got > 5 {
			t.Fatalf("control invalid: the new backend received %d requests with no lifetime bound; the test cannot show what the lifetime bound fixes", got)
		}
	})
}
