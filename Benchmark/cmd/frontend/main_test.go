package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"cloudbench/internal/httpclient"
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
