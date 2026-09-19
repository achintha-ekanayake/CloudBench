// Command orders is the `orders` domain service. Per Story 2.1's
// service-structure decision, this file is a thin wiring entrypoint only:
// flag parsing and real Postgres/NATS-JetStream client construction. The
// decode-and-insert business logic itself (idempotent on order id, AD-19)
// lives in internal/domain/orders; this file wires the real JetStream
// durable consumer (queue group "orders-workers") and Postgres client into
// it via the pgOrderStore adapter below, acking a message only once
// orders.HandleMessage succeeds.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"cloudbench/internal/domain/checkout"
	"cloudbench/internal/domain/orders"
	"cloudbench/internal/httpserver"
	"cloudbench/internal/metricsmw"
	"cloudbench/internal/startup"
)

const (
	// shutdownTimeout bounds how long orders waits for in-flight requests
	// (its HTTP probe server) to finish once asked to shut down.
	shutdownTimeout = 10 * time.Second
	// readinessCheckTimeout bounds each dependency check /readyz performs
	// per request -- short, since a slow/unreachable dependency should
	// fail readiness quickly, not hang the probe.
	readinessCheckTimeout = 2 * time.Second

	// consumerName is the durable JetStream consumer orders subscribes
	// through, in queue-group mode ("orders-workers", AD-19), so scaling
	// orders shares the queue instead of duplicate-processing every
	// message into its Postgres instance.
	consumerName = "orders-workers"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "orders:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("orders", flag.ContinueOnError)
	addr := fs.String("addr", ":8080", "address for the orders HTTP server to listen on")
	natsURL := fs.String("nats-url", "nats://nats:4222", "NATS server URL")
	postgresHost := fs.String("postgres-host", "postgres-orders", "Postgres host")
	postgresPort := fs.String("postgres-port", "5432", "Postgres port")
	postgresUser := fs.String("postgres-user", "cloudbench", "Postgres user")
	postgresDB := fs.String("postgres-db", "orders", "Postgres database name")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument(s) %q", fs.Args())
	}

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return fmt.Errorf("orders: listen on %q: %w", *addr, err)
	}

	// The password is deliberately not a flag: it's read from
	// POSTGRES_PASSWORD (injected via a Kubernetes Secret,
	// deploy/helm/.../postgres-orders-secret.yaml), never a container arg,
	// so it never appears in this process's argv (kubectl get pod -o yaml,
	// ps) or shell history.
	dsn, err := buildPostgresDSN(*postgresHost, *postgresPort, *postgresUser, *postgresDB)
	if err != nil {
		return fmt.Errorf("orders: %w", err)
	}

	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		return fmt.Errorf("orders: connect to postgres: %w", err)
	}
	defer pool.Close()

	store := &pgOrderStore{pool: pool}
	// See startup.Retry's doc comment: postgres-orders/nats can still be
	// starting when orders' own pod comes up, with no ordering guarantee
	// between them. Each step below gets its own independent budget rather
	// than sharing one, so a slow step can't starve a later one.
	if err := startup.Retry(context.Background(), "orders: prepare postgres schema", store.ensureSchema); err != nil {
		return err
	}

	var nc *nats.Conn
	if err := startup.Retry(context.Background(), "orders: connect to nats", func(context.Context) error {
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
		return fmt.Errorf("orders: init jetstream: %w", err)
	}

	if err := startup.Retry(context.Background(), "orders: ensure jetstream stream", func(ctx context.Context) error {
		_, streamErr := js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
			Name:     checkout.StreamName,
			Subjects: []string{checkout.SubjectOrderPlaced},
			Storage:  jetstream.FileStorage,
		})
		return streamErr
	}); err != nil {
		return err
	}

	var consumer jetstream.Consumer
	if err := startup.Retry(context.Background(), "orders: ensure jetstream consumer", func(ctx context.Context) error {
		c, consErr := js.CreateOrUpdateConsumer(ctx, checkout.StreamName, jetstream.ConsumerConfig{
			Durable:       consumerName,
			AckPolicy:     jetstream.AckExplicitPolicy,
			DeliverPolicy: jetstream.DeliverAllPolicy,
		})
		if consErr != nil {
			return consErr
		}
		consumer = c
		return nil
	}); err != nil {
		return err
	}

	// inFlight tracks message callbacks currently executing, so shutdown
	// can wait for them to finish their Postgres write/ack before closing
	// the NATS connection or Postgres pool out from under them --
	// consumeCtx.Stop() only stops *future* dispatch, it does not wait for
	// a callback already running to return.
	var inFlight sync.WaitGroup

	// Consume runs its own background goroutines internally and delivers
	// each message to this callback; it is not tied to ctx below, so it is
	// explicitly Stop()ed on the way out instead.
	consumeCtx, err := consumer.Consume(func(msg jetstream.Msg) {
		inFlight.Add(1)
		defer inFlight.Done()

		// A fresh background context per message, not ctx (which is
		// cancelled on shutdown): a message already being processed when
		// shutdown begins should still get a chance to complete its
		// Postgres write and ack, rather than having it cut short and
		// redelivered unnecessarily.
		if err := orders.HandleMessage(context.Background(), store, msg.Data()); err != nil {
			log.Printf("orders: failed to handle message, leaving unacked for redelivery (AD-19): %v", err)
			return
		}
		if err := msg.Ack(); err != nil {
			log.Printf("orders: failed to ack message after successful insert: %v", err)
		}
	})
	if err != nil {
		return fmt.Errorf("orders: start consuming: %w", err)
	}
	// Registered before nc.Close()/pool.Close() above, so by LIFO defer
	// ordering this runs first: stop dispatching new messages, then wait
	// for any callback already in flight to finish, before the NATS
	// connection/Postgres pool it depends on are torn down.
	defer func() {
		consumeCtx.Stop()
		inFlight.Wait()
	}()

	log.Printf("orders: listening on %s, consuming %q via durable consumer %q", ln.Addr(), checkout.SubjectOrderPlaced, consumerName)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	err = httpserver.Serve(ctx, ln, withProbes(pool, nc), shutdownTimeout)
	log.Printf("orders: stopped (err=%v)", err)
	return err
}

// buildPostgresDSN assembles a postgres:// connection string from
// individually-flagged, non-secret parts (host/port/user/db) plus the
// password read from the POSTGRES_PASSWORD environment variable.
// url.UserPassword handles escaping, so a password containing reserved
// URL characters can't corrupt the resulting DSN.
func buildPostgresDSN(host, port, user, db string) (string, error) {
	password := os.Getenv("POSTGRES_PASSWORD")
	if password == "" {
		return "", errors.New("POSTGRES_PASSWORD environment variable is required")
	}
	dsn := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(user, password),
		Host:     net.JoinHostPort(host, port),
		Path:     "/" + db,
		RawQuery: "sslmode=disable",
	}
	return dsn.String(), nil
}

// withProbes composes two distinct checks, per the spec's health-checking
// decision: a static /healthz liveness endpoint (internal/httpserver --
// "is the process up", the same simple check every service in this chart
// has always used) and a real /readyz readiness endpoint that pings
// orders' actual dependencies. A pod whose Postgres or NATS has gone
// unreachable should be pulled out of its Service's endpoints (readiness)
// without being killed and restarted (liveness) for a problem restarting
// it won't fix. orders has no other HTTP traffic (its real work is
// consuming NATS in the background), so these two probes are this
// server's entire surface.
func withProbes(pg pgPinger, nc natsPinger) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/healthz", httpserver.NewHealthHandler())
	mux.Handle("/readyz", newReadinessHandler(pg, nc))
	mux.Handle("/metrics", metricsmw.Handler())
	return mux
}

// pgPinger is the minimal *pgxpool.Pool surface the readiness handler
// needs, narrowed to an interface so it is unit-testable against a fake,
// with no live Postgres instance needed. *pgxpool.Pool already satisfies
// it.
type pgPinger interface {
	Ping(ctx context.Context) error
}

// natsPinger is the minimal *nats.Conn surface the readiness handler
// needs, narrowed to an interface so it is unit-testable against a fake,
// with no live NATS broker needed. *nats.Conn already satisfies it.
type natsPinger interface {
	IsConnected() bool
}

// newReadinessHandler returns the GET /readyz handler: orders is only
// ready if its own Postgres instance (AD-8) and its NATS connection
// (AD-9) are actually reachable, not merely "the process is up" (that's
// /healthz's job). Either dependency failing reports 503, so Kubernetes
// pulls this pod out of the orders Service's endpoints until it recovers.
func newReadinessHandler(pg pgPinger, nc natsPinger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), readinessCheckTimeout)
		defer cancel()

		if err := pg.Ping(ctx); err != nil {
			http.Error(w, fmt.Sprintf("postgres not reachable: %v", err), http.StatusServiceUnavailable)
			return
		}
		if !nc.IsConnected() {
			http.Error(w, "nats not connected", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ready"))
	})
}

// pgExecutor is the minimal *pgxpool.Pool surface pgOrderStore needs,
// narrowed to an interface so its wiring is unit-testable against a fake,
// with no live Postgres instance needed. *pgxpool.Pool already satisfies
// it.
type pgExecutor interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// pgOrderStore adapts a real *pgxpool.Pool to orders.Store, against
// orders' own Postgres instance (AD-8). InsertOrder uses ON CONFLICT DO
// NOTHING keyed on order id (AD-19) so a JetStream redelivery after a
// crash-before-ack never creates a duplicate row.
type pgOrderStore struct {
	pool pgExecutor
}

func (s *pgOrderStore) InsertOrder(ctx context.Context, order orders.Order) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO orders (id, product_id, placed_at) VALUES ($1, $2, $3) ON CONFLICT (id) DO NOTHING`,
		order.ID, order.ProductID, order.PlacedAt)
	return err
}

func (s *pgOrderStore) ensureSchema(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS orders (
		id TEXT PRIMARY KEY,
		product_id TEXT NOT NULL,
		placed_at TEXT NOT NULL
	)`)
	return ignoreAlreadyExists(err)
}

// ignoreAlreadyExists tolerates Postgres' "already exists"/duplicate-object
// class of errors as a successful no-op -- mirrors cmd/catalog/main.go's
// identical helper exactly. orders can run with more than one replica
// (Story 2.2's scalableServices), so two pods can race this same startup
// code; CREATE TABLE IF NOT EXISTS is usually enough on its own, but
// Postgres can still surface a duplicate_table error from the losing side
// of a genuine race rather than silently no-op-ing, which is exactly what
// this tolerates. catalog received this same fix in Story 2.1 (with an
// explicit note that orders would need it too, once scalable); orders never
// got it until now (epic-2 retro Finding B).
func ignoreAlreadyExists(err error) error {
	if err == nil {
		return nil
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "42P07", // duplicate_table
			"23505": // unique_violation
			return nil
		}
	}
	return err
}
