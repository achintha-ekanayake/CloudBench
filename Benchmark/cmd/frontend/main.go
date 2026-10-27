// Command frontend is the `frontend` domain service. Per Story 1.2's
// service-structure decision (kept for frontend even after Story 2.1 gives
// it real logic, unlike the three new services which split business logic
// into internal/domain/*), frontend's logic stays inline in this file: a
// health endpoint plus, as of Story 2.1, one endpoint that calls `catalog`
// (GET) then `checkout` (POST) in sequence, exercising both of the
// topology's synchronous dependency edges (AD-6).
//
// It is deliberately self-contained rather than importing anything from
// cloudbench/internal/controlplane/*: the control-plane / data-plane split
// (control-plane owns all Kubernetes/Helm access; domain services carry no
// control logic) means frontend should not depend on control-plane
// internals even where a handler happens to look similar. The generic
// health handler and serve loop it does use, internal/httpserver, is a
// neutral package outside internal/controlplane for exactly this reason.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	"cloudbench/internal/domain/catalog"
	"cloudbench/internal/httpclient"
	"cloudbench/internal/httpserver"
	"cloudbench/internal/metricsmw"
	"cloudbench/internal/warmup"
)

const (
	// shutdownTimeout bounds how long frontend waits for in-flight
	// requests to finish once asked to shut down.
	shutdownTimeout = 10 * time.Second
	// requestTimeout bounds each outbound call frontend makes to catalog/
	// checkout, so a hung dependency can't hang frontend's own handler
	// forever.
	requestTimeout = 5 * time.Second
	// defaultProductID is the one product this thinnest-possible
	// topology's catalog seeds and serves, used when the caller doesn't
	// specify one. Sourced from catalog.DefaultProductID (rather than an
	// independent literal here) so the two can't silently drift apart.
	defaultProductID = catalog.DefaultProductID
	// maxDownstreamResponseBytes caps how much of catalog's/checkout's
	// response bodies frontend reads, so a misbehaving downstream (or one
	// compromised/faulted, AD-5) can't force an unbounded read into memory.
	maxDownstreamResponseBytes = 64 << 10 // 64 KiB
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "frontend:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("frontend", flag.ContinueOnError)
	addr := fs.String("addr", ":8080", "address for the frontend HTTP server to listen on")
	catalogAddr := fs.String("catalog-addr", "http://catalog:8080", "base URL for the catalog service")
	checkoutAddr := fs.String("checkout-addr", "http://checkout:8080", "base URL for the checkout service")
	// See cmd/catalog/main.go's comment on this flag: string flags only
	// (this module has no flag.Bool anywhere), and enablement follows
	// from the flag being set.
	warmupConfig := fs.String("warmup-config", "", "path to the warm-up dial's YAML config, mounted by the Helm chart; empty (the default) means no dial at all")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument(s) %q", fs.Args())
	}

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return fmt.Errorf("frontend: listen on %q: %w", *addr, err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Loaded and validated before the listener is served, so a bad
	// config exits this process naming the offending field instead of
	// quietly serving an unknown warm-up curve.
	//
	// The ORDER of these two statements is load-bearing and asserted by
	// TestRun_SigtermInterruptsTheStartupBurn: a configured startup burn
	// BLOCKS inside this call, with nothing answering the already-bound
	// listener, so the signal context has to exist above it. Move the
	// signal.NotifyContext call below this one and a SIGTERM arriving
	// mid-burn reaches nothing until the burn finishes on its own.
	dial, err := warmup.Middleware(ctx, "frontend", *warmupConfig)
	if err != nil {
		return fmt.Errorf("frontend: %w", err)
	}

	// Logged AFTER the dial, as in cmd/catalog and cmd/checkout: a
	// configured startup CPU burn blocks inside warmup.Middleware above
	// with nothing answering this already-bound listener, so a
	// "listening on" line printed before it would be false for the whole
	// deaf window. warmup itself logs that it is burning.
	log.Printf("frontend: listening on %s", ln.Addr())

	client := newDownstreamClient()
	mux := newMux(client, *catalogAddr, *checkoutAddr, dial...)

	err = httpserver.Serve(ctx, ln, metricsmw.New("frontend")(mux), shutdownTimeout)
	log.Printf("frontend: stopped (err=%v)", err)
	return err
}

// newMux builds frontend's one flat mux. Unlike catalog/checkout,
// frontend has no withProbes helper and no /readyz: its probe surface is
// registered on this same mux, and metricsmw.New wraps the mux whole --
// which is why frontend's chart readiness probe targets /healthz.
//
// middleware, if given, wraps POST /orders and nothing else. That is the
// only placement that both measures the warm-up dial and keeps it off the
// probe and scrape routes (AD-25): metricsmw wraps this whole mux, so a
// dial outside it would not be measured, a dial around the mux would
// break metricsmw's *http.ServeMux route-label assertion, and a dial on
// the mux's other routes would dial the kubelet's own probes. With no
// middleware given the three registrations are exactly today's.
func newMux(client *http.Client, catalogAddr, checkoutAddr string, middleware ...func(http.Handler) http.Handler) *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("/healthz", httpserver.NewHealthHandler())
	mux.Handle("/metrics", metricsmw.Handler())

	var orders http.Handler = handlePlaceOrder(client, catalogAddr, checkoutAddr)
	for i := len(middleware) - 1; i >= 0; i-- {
		orders = middleware[i](orders)
	}
	mux.Handle("POST /orders", orders)
	return mux
}

// downstreamMaxIdleConnsPerHost sizes frontend's idle connection pool per
// downstream host (catalog, checkout). Each inbound request makes its two
// downstream calls one after the other, so it holds at most one connection to
// any one host at a time; frontend's inbound concurrency is in turn bounded
// by the load generator's in-flight cap (workloadgen.maxInFlightRequests,
// 1000), which frontend cannot import (data-plane services stay independent
// of control-plane internals). 1000 is therefore the most connections frontend
// can need open to one host, spread across all its replicas -- so per pod it
// is a ceiling, not an expected value. A smaller pool would force a dial per
// request under load (the AD-3 collapse this client's lifetime-based design
// exists to avoid).
const downstreamMaxIdleConnsPerHost = 1000

// newDownstreamClient builds the http.Client frontend uses for every call
// to catalog/checkout: internal/httpclient's shared AD-3 client. Connections
// are pooled so steady load reuses them, but each is retired once it is old
// (httpclient.DefaultConnLifetime -- 1s in production, within AD-3's 5s
// ceiling), so Kubernetes' per-connection ClusterIP load balancing picks up pods
// added or removed by a scale() call within a few seconds instead of every
// request sticking to whichever pods happened to be up when the connection
// was first opened (SPEC.md CAP-8). No component may use http.DefaultClient
// unmodified (AD-3) -- this is frontend's own dedicated client, never the
// default.
func newDownstreamClient() *http.Client {
	return httpclient.New(httpclient.Config{
		ConnLifetime:        httpclient.DefaultConnLifetime,
		IdleConnTimeout:     httpclient.DefaultIdleConnTimeout,
		MaxIdleConnsPerHost: downstreamMaxIdleConnsPerHost,
		Timeout:             requestTimeout,
	})
}

// placeOrderResponse wraps catalog's and checkout's own JSON responses
// as-is, rather than re-modeling their shapes here -- frontend's job is
// only to prove the two calls chain together (the spec's minimal-
// business-semantics decision), not to own a combined schema.
type placeOrderResponse struct {
	Product json.RawMessage `json:"product"`
	Order   json.RawMessage `json:"order"`
}

// handlePlaceOrder is frontend's one endpoint exercising both sync edges of
// the topology (AD-6): it calls catalog (GET) then checkout (POST) in
// sequence, per the spec's minimal-business-semantics decision.
func handlePlaceOrder(client *http.Client, catalogAddr, checkoutAddr string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		productID := r.URL.Query().Get("product_id")
		if productID == "" {
			productID = defaultProductID
		}

		product, err := getProduct(r.Context(), client, catalogAddr, productID)
		if err != nil {
			writeError(w, http.StatusBadGateway, fmt.Sprintf("catalog call failed: %v", err))
			return
		}

		order, err := placeCheckout(r.Context(), client, checkoutAddr, productID)
		if err != nil {
			writeError(w, http.StatusBadGateway, fmt.Sprintf("checkout call failed: %v", err))
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(placeOrderResponse{Product: product, Order: order})
	}
}

func getProduct(ctx context.Context, client *http.Client, catalogAddr, productID string) (json.RawMessage, error) {
	// productID comes from an untrusted query parameter (handlePlaceOrder)
	// and is appended directly into a URL path segment -- url.PathEscape
	// keeps a value containing "/", "?", or other reserved characters from
	// being interpreted as a path/query separator rather than a literal id.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, catalogAddr+"/catalog/"+url.PathEscape(productID), nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxDownstreamResponseBytes))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("catalog returned %d: %s", resp.StatusCode, body)
	}
	return json.RawMessage(body), nil
}

func placeCheckout(ctx context.Context, client *http.Client, checkoutAddr, productID string) (json.RawMessage, error) {
	payload, err := json.Marshal(map[string]string{"product_id": productID})
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, checkoutAddr+"/checkout", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxDownstreamResponseBytes))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("checkout returned %d: %s", resp.StatusCode, body)
	}
	return json.RawMessage(body), nil
}

func writeError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}
