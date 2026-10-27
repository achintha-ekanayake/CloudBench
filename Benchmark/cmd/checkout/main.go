// Command checkout is the `checkout` domain service. Per Story 2.1's
// service-structure decision, this file is a thin wiring entrypoint only:
// flag parsing and real NATS/JetStream client construction. The publish
// logic itself (AD-9, AD-19) lives in internal/domain/checkout, which this
// file wires the real JetStream client into via the jetstreamPublisher
// adapter below.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"cloudbench/internal/domain/checkout"
	"cloudbench/internal/httpserver"
	"cloudbench/internal/metricsmw"
	"cloudbench/internal/startup"
	"cloudbench/internal/warmup"
)

// shutdownTimeout bounds how long checkout waits for in-flight requests to
// finish once asked to shut down.
const shutdownTimeout = 10 * time.Second

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "checkout:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("checkout", flag.ContinueOnError)
	addr := fs.String("addr", ":8080", "address for the checkout HTTP server to listen on")
	natsURL := fs.String("nats-url", "nats://nats:4222", "NATS server URL")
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
		return fmt.Errorf("checkout: listen on %q: %w", *addr, err)
	}

	// See startup.Retry's doc comment: nats can still be starting when
	// checkout's own pod comes up, with no ordering guarantee between them.
	var nc *nats.Conn
	if err := startup.Retry(context.Background(), "checkout: connect to nats", func(context.Context) error {
		conn, connErr := nats.Connect(*natsURL)
		if connErr != nil {
			return connErr
		}
		nc = conn
		return nil
	}); err != nil {
		return err
	}
	defer nc.Close()

	js, err := jetstream.New(nc)
	if err != nil {
		return fmt.Errorf("checkout: init jetstream: %w", err)
	}

	if err := startup.Retry(context.Background(), "checkout: ensure jetstream stream", func(ctx context.Context) error {
		_, streamErr := js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
			Name:     checkout.StreamName,
			Subjects: []string{checkout.SubjectOrderPlaced},
			Storage:  jetstream.FileStorage,
		})
		return streamErr
	}); err != nil {
		return err
	}

	// Installed ABOVE the warm-up dial -- see cmd/catalog/main.go for
	// why the order of these two is load-bearing, and for the fact that
	// it is NOT pinned by a test in either of these two binaries: only
	// cmd/frontend's run() is invoked under test, so reordering these two
	// statements here reinstates an un-interruptible burn with the whole
	// suite green.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Validated before the listener is served -- see cmd/catalog/main.go
	// for why, and for why the dial goes inside checkout.NewHandler's own
	// mux (inside metricsmw's measurement boundary, around the
	// POST /checkout route only, clear of the probe and scrape routes).
	dial, err := warmup.Middleware(ctx, "checkout", *warmupConfig)
	if err != nil {
		return fmt.Errorf("checkout: %w", err)
	}

	publisher := &jetstreamPublisher{js: js}

	log.Printf("checkout: listening on %s", ln.Addr())

	err = httpserver.Serve(ctx, ln, newHandler(publisher, nc, dial...), shutdownTimeout)
	log.Printf("checkout: stopped (err=%v)", err)
	return err
}

// newHandler composes everything checkout serves, and is the one
// definition of that composition, so run() serves exactly what
// TestWarmupDial_SlowsTheDomainRouteButNotTheProbes exercises -- see
// cmd/catalog/main.go's own newHandler for why the order of the three
// layers is load-bearing and why a hand-rebuilt copy in the test let
// `dial...` be deleted from run() with the suite still green.
func newHandler(publisher checkout.Publisher, nc natsPinger, dial ...func(http.Handler) http.Handler) http.Handler {
	return withProbes(metricsmw.New("checkout")(checkout.NewHandler(publisher, dial...)), nc)
}

// withProbes composes checkout's publish handler with two distinct
// checks, per the spec's health-checking decision: a static /healthz
// liveness endpoint (internal/httpserver -- "is the process up", the same
// simple check every service in this chart has always used) and a real
// /readyz readiness endpoint that pings checkout's actual dependency
// (NATS). A pod whose NATS connection has dropped should be pulled out of
// its Service's endpoints (readiness) without being killed and restarted
// (liveness) for a problem restarting it won't fix.
func withProbes(handler http.Handler, nc natsPinger) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/healthz", httpserver.NewHealthHandler())
	mux.Handle("/readyz", newReadinessHandler(nc))
	mux.Handle("/metrics", metricsmw.Handler())
	mux.Handle("/", handler)
	return mux
}

// natsPinger is the minimal *nats.Conn surface the readiness handler
// needs, narrowed to an interface so it is unit-testable against a fake,
// with no live NATS broker needed. *nats.Conn already satisfies it.
type natsPinger interface {
	IsConnected() bool
}

// newReadinessHandler returns the GET /readyz handler: checkout is only
// ready if its NATS connection (AD-9) is actually up, not merely "the
// process is up" (that's /healthz's job). IsConnected() reads the
// connection's own in-memory state (no I/O), so unlike catalog's/orders'
// readiness checks this needs no request timeout. Kubernetes pulls this
// pod out of the checkout Service's endpoints until it recovers, instead
// of leaving it accepting requests it can only fail to publish.
func newReadinessHandler(nc natsPinger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !nc.IsConnected() {
			http.Error(w, "nats not connected", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ready"))
	})
}

// jetStreamPublisher is the minimal jetstream.JetStream surface
// jetstreamPublisher needs, narrowed to an interface so its Publish
// wiring is unit-testable against a fake, with no live NATS/JetStream
// broker needed. jetstream.JetStream already satisfies it.
type jetStreamPublisher interface {
	Publish(ctx context.Context, subject string, payload []byte, opts ...jetstream.PublishOpt) (*jetstream.PubAck, error)
}

// jetstreamPublisher adapts a real jetstream.JetStream to
// checkout.Publisher: a synchronous publish that waits for the server's
// ack, so a checkout response only ever reports success once the event is
// durably stored (AD-19).
type jetstreamPublisher struct {
	js jetStreamPublisher
}

func (p *jetstreamPublisher) Publish(ctx context.Context, subject string, data []byte) error {
	_, err := p.js.Publish(ctx, subject, data)
	return err
}
