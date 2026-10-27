package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"cloudbench/internal/httpclient"
	"cloudbench/internal/metricsmw"
	"cloudbench/internal/warmup"
)

// The health handler and serve loop themselves are tested once, at their
// source, in internal/httpserver -- see TestHealthHandler_Get,
// TestServe_ShutsDownGracefullyOnContextCancel, and
// TestServe_ReturnsPromptlyWhenServerFailsBeforeContextCancelled there.
// run's own responsibility (flag parsing, binding the listener) is
// covered by the two tests below.
//
// handlePlaceOrder's catalog-then-checkout chaining is covered by the
// tests further down, using httptest servers standing in for the real
// catalog/checkout services -- frontend's logic lives inline in this
// file (Story 1.2's decision, kept for frontend in Story 2.1), so it's
// tested here rather than in internal/domain/*.

func TestRun_RejectsTrailingArgs(t *testing.T) {
	err := run([]string{"--addr", ":0", "unexpected"})
	if err == nil {
		t.Fatal(`run(["--addr", ":0", "unexpected"]) error = nil, want an error for the trailing argument`)
	}
}

func TestRun_InvalidAddr(t *testing.T) {
	err := run([]string{"--addr", "not-a-valid-addr"})
	if err == nil {
		t.Fatal(`run(["--addr", "not-a-valid-addr"]) error = nil, want a listen error`)
	}
}

func TestHandlePlaceOrder_CallsCatalogThenCheckout(t *testing.T) {
	var catalogPath string
	catalog := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		catalogPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"widget-1","name":"Widget","price_cents":1999}`))
	}))
	defer catalog.Close()

	var checkoutBody map[string]string
	checkout := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&checkoutBody)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"order_id":"abc123","status":"accepted"}`))
	}))
	defer checkout.Close()

	handler := handlePlaceOrder(newDownstreamClient(), catalog.URL, checkout.URL)
	req := httptest.NewRequest(http.MethodPost, "/orders", nil)
	rec := httptest.NewRecorder()
	handler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body=%s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	if catalogPath != "/catalog/"+defaultProductID {
		t.Errorf("catalog request path = %q, want %q", catalogPath, "/catalog/"+defaultProductID)
	}
	if checkoutBody["product_id"] != defaultProductID {
		t.Errorf("checkout request product_id = %q, want %q", checkoutBody["product_id"], defaultProductID)
	}

	var resp placeOrderResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if len(resp.Product) == 0 || len(resp.Order) == 0 {
		t.Errorf("response = %+v, want both product and order populated", resp)
	}
}

func TestHandlePlaceOrder_EscapesUntrustedProductIDInCatalogPath(t *testing.T) {
	var catalogEscapedPath string
	catalog := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// EscapedPath(), not Path: Path is what the request decodes to
		// (net/http always unescapes %2F back to "/" there); EscapedPath is
		// what actually went out on the wire, which is what proves whether
		// getProduct's url.PathEscape did its job.
		catalogEscapedPath = r.URL.EscapedPath()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"widget-1"}`))
	}))
	defer catalog.Close()
	checkout := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"order_id":"abc123"}`))
	}))
	defer checkout.Close()

	handler := handlePlaceOrder(newDownstreamClient(), catalog.URL, checkout.URL)
	req := httptest.NewRequest(http.MethodPost, "/orders?product_id=..%2f..%2fsecret", nil)
	rec := httptest.NewRecorder()
	handler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body=%s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	// The untrusted product_id ("../../secret" once query-unescaped) must
	// go out on the wire with its "/" characters percent-encoded -- a
	// single literal path segment under /catalog/, not extra "/" path
	// separators against the catalog service's own routing.
	if catalogEscapedPath != "/catalog/..%2F..%2Fsecret" {
		t.Errorf("catalog request escaped path = %q, want the product_id percent-escaped as one path segment (%q)", catalogEscapedPath, "/catalog/..%2F..%2Fsecret")
	}
}

func TestHandlePlaceOrder_CatalogFailurePropagates(t *testing.T) {
	catalog := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer catalog.Close()
	checkoutCalled := false
	checkout := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		checkoutCalled = true
	}))
	defer checkout.Close()

	handler := handlePlaceOrder(newDownstreamClient(), catalog.URL, checkout.URL)
	req := httptest.NewRequest(http.MethodPost, "/orders", nil)
	rec := httptest.NewRecorder()
	handler(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadGateway)
	}
	if checkoutCalled {
		t.Error("checkout must not be called when the preceding catalog call fails")
	}
}

func TestHandlePlaceOrder_CheckoutFailurePropagates(t *testing.T) {
	catalog := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"widget-1"}`))
	}))
	defer catalog.Close()
	checkout := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer checkout.Close()

	handler := handlePlaceOrder(newDownstreamClient(), catalog.URL, checkout.URL)
	req := httptest.NewRequest(http.MethodPost, "/orders", nil)
	rec := httptest.NewRecorder()
	handler(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadGateway)
	}
}

// TestNewDownstreamClient_UsesSharedAD3Client pins frontend's downstream
// client to internal/httpclient's shared implementation with AD-3's amended
// values (SPEC.md CAP-8): a short connection lifetime, a short IdleConnTimeout
// (at most 5s), an unlimited total idle pool, and a per-host idle pool well above the old
// rule's 2 (which forced a dial per request under load).
func TestNewDownstreamClient_UsesSharedAD3Client(t *testing.T) {
	client := newDownstreamClient()

	transport, ok := client.Transport.(*httpclient.Transport)
	if !ok {
		t.Fatalf("client.Transport = %T, want *httpclient.Transport", client.Transport)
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
	if got := transport.Base.MaxIdleConnsPerHost; got != downstreamMaxIdleConnsPerHost || got <= 2 {
		t.Errorf("MaxIdleConnsPerHost = %d, want %d (> 2)", got, downstreamMaxIdleConnsPerHost)
	}
	if client.Timeout != requestTimeout {
		t.Errorf("client Timeout = %s, want %s", client.Timeout, requestTimeout)
	}
}

// --- warm-up dial wiring (SPEC-autoscaler-readiness CAP-2) ---------------
//
// frontend is the awkward one of the three dialled services: it has no
// withProbes helper and no /readyz, and metricsmw.New wraps its whole
// mux, so POST /orders is the only placement that both measures the dial
// (AD-25) and keeps the kubelet's own probes clear of it. Nothing else in
// this module tests mux wiring, so without this test a swapped wrapping
// order -- a dial around the mux, or outside metricsmw -- would be
// invisible.

// dialTestDownstreamDelay is what each downstream stand-in costs, giving
// the inner handler a known duration for the dial to scale its cost by.
const dialTestDownstreamDelay = 5 * time.Millisecond

// writeDialConfig renders the on-disk shape the chart's
// warmup-configmap.yaml mounts, with a capacity low enough that the added
// cost dominates the handler's own duration and a last point far enough
// out that the ramp cannot converge mid-test.
func writeDialConfig(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "warmup.yaml")
	body := strings.Join([]string{
		"enabled: true",
		"cpu:",
		"  rampByTime:",
		"  - at: 0s",
		"    capacity: 0.1",
		"  - at: 1h",
		"    capacity: 1",
		"",
	}, "\n")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write warm-up config: %v", err)
	}
	return path
}

func timeRequest(h http.Handler, method, target string) (time.Duration, int) {
	req := httptest.NewRequest(method, target, nil)
	rec := httptest.NewRecorder()
	start := time.Now()
	h.ServeHTTP(rec, req)
	return time.Since(start), rec.Code
}

// durationSum reads cloudbench_request_duration_seconds_sum for route out
// of the service's own /metrics output -- see cmd/catalog/main_test.go's
// copy for why this reads the histogram the way Prometheus does.
func durationSum(t *testing.T, h http.Handler, route string) float64 {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	for _, line := range strings.Split(rec.Body.String(), "\n") {
		if !strings.HasPrefix(line, "cloudbench_request_duration_seconds_sum{") {
			continue
		}
		if !strings.Contains(line, `route="`+route+`"`) {
			continue
		}
		fields := strings.Fields(line)
		v, err := strconv.ParseFloat(fields[len(fields)-1], 64)
		if err != nil {
			t.Fatalf("parse %q: %v", line, err)
		}
		return v
	}
	return 0
}

func TestWarmupDial_SlowsOnlyTheOrdersRoute(t *testing.T) {
	const route = "POST /orders"

	slow := func(status int, body string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(dialTestDownstreamDelay)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}))
	}
	catalogSrv := slow(http.StatusOK, `{"id":"widget-1","name":"Widget","price_cents":1999}`)
	defer catalogSrv.Close()
	checkoutSrv := slow(http.StatusAccepted, `{"order_id":"abc123","status":"accepted"}`)
	defer checkoutSrv.Close()

	dial, err := warmup.Middleware(context.Background(), "frontend", writeDialConfig(t))
	if err != nil {
		t.Fatalf("warmup.Middleware() error = %v, want nil", err)
	}
	if len(dial) != 1 {
		t.Fatalf("warmup.Middleware() returned %d middleware, want 1", len(dial))
	}

	// Exactly run()'s own wiring, twice: the dial on POST /orders only,
	// the mux whole inside metricsmw. The undialled mux is the baseline
	// every assertion below is relative to -- an absolute millisecond
	// ceiling would fail under machine load rather than for the wiring
	// being wrong, and a /metrics gather can take longer than this
	// handler's own downstream delay on a busy box.
	plain := metricsmw.New("frontend")(newMux(newDownstreamClient(), catalogSrv.URL, checkoutSrv.URL))
	dialled := metricsmw.New("frontend")(newMux(newDownstreamClient(), catalogSrv.URL, checkoutSrv.URL, dial...))

	// The dial's first request pays nothing -- it is the sample later
	// requests are scaled by.
	for _, h := range []http.Handler{plain, dialled} {
		if _, code := timeRequest(h, http.MethodPost, "/orders"); code != http.StatusOK {
			t.Fatalf("warm-up request status = %d, want 200", code)
		}
	}

	undialledDomain, code := timeRequest(plain, http.MethodPost, "/orders")
	if code != http.StatusOK {
		t.Fatalf("undialled domain request status = %d, want 200", code)
	}

	beforeSum := durationSum(t, dialled, route)
	dialledDomain, code := timeRequest(dialled, http.MethodPost, "/orders")
	if code != http.StatusOK {
		t.Fatalf("dialled domain request status = %d, want 200 -- the dial must never change a status code", code)
	}
	afterSum := durationSum(t, dialled, route)

	// The handler's own cost is two downstream calls in sequence, which is
	// also what the dial's EWMA measures -- frontend's `s` includes its
	// downstream time, not just its own work.
	inner := 2 * dialTestDownstreamDelay
	extra := dialledDomain - undialledDomain
	if extra < inner {
		t.Fatalf("the dial added %s (dialled %s vs undialled %s), want at least %s at capacity 0.1", extra, dialledDomain, undialledDomain, inner)
	}

	// AD-25's one requirement of the placement: the dial sits inside
	// metricsmw, so its cost is measured. A dial moved outside metricsmw
	// would slow the route by exactly as much and every wall-clock
	// assertion would still pass, while the histogram recorded only the
	// inner handler.
	observed := afterSum - beforeSum
	if want := undialledDomain.Seconds() + extra.Seconds()/2; observed < want {
		t.Errorf("metricsmw observed %.4fs for the dialled request, want at least %.4fs: the dial's cost must fall inside metricsmw's measurement, not outside it", observed, want)
	}

	// frontend registers /healthz and /metrics on this same mux and has
	// no /readyz at all (its chart readiness probe targets /healthz),
	// which is why only these two are checked here.
	for _, probe := range []string{"/healthz", "/metrics"} {
		base, code := timeRequest(plain, http.MethodGet, probe)
		if code != http.StatusOK {
			t.Errorf("undialled %s status = %d, want 200", probe, code)
		}
		got, code := timeRequest(dialled, http.MethodGet, probe)
		if code != http.StatusOK {
			t.Errorf("dialled %s status = %d, want 200", probe, code)
		}
		if limit := base + extra/2; got > limit {
			t.Errorf("%s took %s on the dialled mux against %s undialled (limit %s), want it clear of the dial: probe and scrape routes must not pass through it", probe, got, base, limit)
		}
	}

	// And metricsmw's AD-4 route label still resolves. "unknown" here
	// would mean the dial had been wrapped around the mux rather than
	// around the one route.
	rec := httptest.NewRecorder()
	dialled.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := rec.Body.String()
	if !strings.Contains(body, `route="POST /orders",service="frontend"`) {
		t.Errorf("/metrics does not carry the resolved AD-4 route label for the dialled route; a dial around the mux would relabel it \"unknown\"")
	}
	if strings.Contains(body, `route="unknown"`) {
		t.Errorf("/metrics carries route=\"unknown\": metricsmw could not resolve the pattern, so the dial is wrapping the mux instead of the route")
	}
}

// TestRun_SigtermInterruptsTheStartupBurn pins the ordering invariant
// that makes the warm-up dial's startup CPU burn interruptible:
// signal.NotifyContext must be installed ABOVE run()'s
// warmup.Middleware call, because a configured burn blocks inside that
// call with the listener already bound and nothing answering it.
//
// It is asserted here, and only here, for all three dialled binaries:
// cmd/frontend is the only one whose run() needs no Postgres, Redis or
// NATS. Without this test, passing context.Background() at any of the
// three call sites builds, vets and leaves every other test green --
// warmup's own cancellation tests construct their own contexts, and no
// test invokes catalog's or checkout's run() at all -- so a later
// reordering would reinstate an un-interruptible burn with a clean
// `make verify`.
func TestRun_SigtermInterruptsTheStartupBurn(t *testing.T) {
	// Installed first and for the whole test: once anything in this
	// process handles SIGTERM the runtime catches it rather than letting
	// the default disposition kill the test binary, which removes the
	// race between signalling and run()'s own NotifyContext.
	guard := make(chan os.Signal, 1)
	signal.Notify(guard, syscall.SIGTERM)
	defer signal.Stop(guard)

	// A burn no machine finishes inside this test's patience, so a prompt
	// return can only come from the signal reaching it.
	path := filepath.Join(t.TempDir(), "warmup.yaml")
	body := strings.Join([]string{
		"enabled: true",
		"startupBurn: 120s",
		"cpu:",
		"  rampByTime:",
		"  - at: 0s",
		"    capacity: 0.1",
		"  - at: 1h",
		"    capacity: 1",
		"",
	}, "\n")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write warm-up config: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		done <- run([]string{"--addr", "127.0.0.1:0", "--warmup-config", path})
	}()

	// Signalled repeatedly rather than once: the burn starts a little
	// after run() does, and a SIGTERM delivered before run()'s own
	// handler is installed would otherwise be absorbed by the guard
	// above and never reach it.
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.After(20 * time.Second)
	for {
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("run() error = %v, want nil after a graceful SIGTERM shutdown", err)
			}
			return
		case <-ticker.C:
			if err := syscall.Kill(syscall.Getpid(), syscall.SIGTERM); err != nil {
				t.Fatalf("send SIGTERM: %v", err)
			}
		case <-deadline:
			t.Fatal("run() did not return within 20s of a SIGTERM delivered mid-burn: the burn is not interruptible, which means the signal context is installed below warmup.Middleware instead of above it")
		}
	}
}
