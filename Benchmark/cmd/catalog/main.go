// Command catalog is the `catalog` domain service. Per Story 2.1's
// service-structure decision, this file is a thin wiring entrypoint only:
// flag parsing and real Redis/Postgres client construction. The read-
// through business logic itself (Redis-then-Postgres, AD-7) lives in
// internal/domain/catalog, which this file wires the real clients into via
// the redisCache/pgProductStore adapters below.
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
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"cloudbench/internal/domain/catalog"
	"cloudbench/internal/httpserver"
	"cloudbench/internal/metricsmw"
	"cloudbench/internal/startup"
	"cloudbench/internal/warmup"
)

const (
	// shutdownTimeout bounds how long catalog waits for in-flight requests
	// to finish once asked to shut down.
	shutdownTimeout = 10 * time.Second
	// readinessCheckTimeout bounds each dependency ping /readyz performs
	// per request -- short, since a slow/unreachable dependency should
	// fail readiness quickly, not hang the probe.
	readinessCheckTimeout = 2 * time.Second

	// seedProductName/seedProductPriceCents seed catalog's Postgres
	// instance with the one product this thinnest-possible catalog serves
	// (the spec's minimal-business-semantics decision) -- just enough for
	// the read-through path to have something real to read on a fresh
	// deploy. The id itself is catalog.DefaultProductID, shared with
	// cmd/frontend so the two can't drift apart.
	seedProductName       = "Widget"
	seedProductPriceCents = 1999
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "catalog:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("catalog", flag.ContinueOnError)
	addr := fs.String("addr", ":8080", "address for the catalog HTTP server to listen on")
	redisAddr := fs.String("redis-addr", "redis:6379", "Redis host:port")
	postgresHost := fs.String("postgres-host", "postgres-catalog", "Postgres host")
	postgresPort := fs.String("postgres-port", "5432", "Postgres port")
	postgresUser := fs.String("postgres-user", "cloudbench", "Postgres user")
	postgresDB := fs.String("postgres-db", "catalog", "Postgres database name")
	// Enablement follows from the flag being set, not from a separate
	// boolean: no flag.Bool/Duration/Float64 exists anywhere in this
	// module -- every cmd uses string flags only -- and one path is also
	// one fewer way for "dial on" and "dial configured" to disagree.
	warmupConfig := fs.String("warmup-config", "", "path to the warm-up dial's YAML config, mounted by the Helm chart; empty (the default) means no dial at all")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument(s) %q", fs.Args())
	}

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return fmt.Errorf("catalog: listen on %q: %w", *addr, err)
	}

	// The password is deliberately not a flag: it's read from
	// POSTGRES_PASSWORD (injected via a Kubernetes Secret,
	// deploy/helm/.../postgres-catalog-secret.yaml), never a container
	// arg, so it never appears in this process's argv (kubectl get pod -o
	// yaml, ps) or shell history.
	dsn, err := buildPostgresDSN(*postgresHost, *postgresPort, *postgresUser, *postgresDB)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}

	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		return fmt.Errorf("catalog: connect to postgres: %w", err)
	}
	defer pool.Close()

	store := &pgProductStore{pool: pool}
	// postgres-catalog's pod can still be starting (image pull, initdb) at
	// the moment catalog's own pod comes up -- Kubernetes gives no
	// ordering guarantee between them. Retrying here, instead of failing
	// on the first attempt, avoids depending on catalog's container being
	// crash-looped and restarted by Kubernetes enough times to eventually
	// win that race before deploy()'s own Helm wait budget elapses. Each
	// step gets its own independent startup.StepTimeout budget (see
	// startup.Retry's doc comment) rather than sharing one, so a slow
	// schema-prepare can't eat into seed's own chance to succeed.
	if err := startup.Retry(context.Background(), "catalog: prepare postgres schema", store.ensureSchema); err != nil {
		return err
	}
	if err := startup.Retry(context.Background(), "catalog: seed product", store.seed); err != nil {
		return err
	}

	redisClient := redis.NewClient(&redis.Options{Addr: *redisAddr})
	defer redisClient.Close()
	cache := &redisCache{client: redisClient}

	// Installed ABOVE the warm-up dial, not below it: a configured
	// startup CPU burn blocks inside warmup.Middleware with nothing
	// answering the already-bound listener, so the context that stops it
	// has to exist first.
	//
	// **This ordering is NOT pinned by a test here.** cmd/frontend's
	// TestRun_SigtermInterruptsTheStartupBurn executes the invariant, but
	// it invokes frontend's run() only -- nothing invokes this run(),
	// which needs Postgres and Redis -- so the same mistake made here
	// would leave the whole suite green. Reordering these two statements
	// reinstates an un-interruptible burn silently.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Loaded and validated before the listener is served, so a bad
	// config (an unknown key, a table that cannot converge, a CPU ramp
	// that imposes no cost) exits this process naming the offending field
	// instead of quietly serving an unknown warm-up curve.
	dial, err := warmup.Middleware(ctx, "catalog", *warmupConfig)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}

	log.Printf("catalog: listening on %s", ln.Addr())

	err = httpserver.Serve(ctx, ln, newHandler(cache, store, pool, redisClient, dial...), shutdownTimeout)
	log.Printf("catalog: stopped (err=%v)", err)
	return err
}

// newHandler composes everything catalog serves, and is the one
// definition of that composition: run() serves exactly what
// TestWarmupDial_SlowsTheDomainRouteButNotTheProbes exercises. Before
// this existed the test rebuilt the same three layers by hand, so
// deleting `dial...` from run() left the whole suite green while shipping
// a service with no dial at all.
//
// The order of the three layers is load-bearing, and all three constraints
// bind at once:
//
//   - The dial goes INSIDE catalog.NewHandler's own mux, around the
//     GET /catalog/{id} route only. That puts it inside metricsmw's
//     measurement boundary, so its cost is measured (AD-25), while
//     leaving withProbes' /healthz, /readyz and /metrics clear of it.
//   - It cannot go between metricsmw.New and the domain handler:
//     metricsmw type-asserts what it wraps to *http.ServeMux to resolve
//     its AD-4 `route` label, so a dial there would silently relabel
//     every request "unknown".
//   - It cannot go outside metricsmw either, which would leave its cost
//     unmeasured.
//
// With no dial given this is byte-for-byte the composition catalog had
// before the dial existed.
func newHandler(cache catalog.CacheStore, store catalog.ProductStore, pg pgPinger, rdb redisPinger, dial ...func(http.Handler) http.Handler) http.Handler {
	return withProbes(metricsmw.New("catalog")(catalog.NewHandler(cache, store, dial...)), pg, rdb)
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

// withProbes composes catalog's read-through handler with two distinct
// checks, per the spec's health-checking decision: a static /healthz
// liveness endpoint (internal/httpserver -- "is the process up", the same
// simple check every service in this chart has always used) and a real
// /readyz readiness endpoint that pings catalog's actual dependencies. A
// pod whose Redis or Postgres has gone unreachable should be pulled out of
// its Service's endpoints (readiness) without being killed and restarted
// (liveness) for a problem restarting it won't fix.
func withProbes(handler http.Handler, pg pgPinger, rdb redisPinger) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/healthz", httpserver.NewHealthHandler())
	mux.Handle("/readyz", newReadinessHandler(pg, rdb))
	mux.Handle("/metrics", metricsmw.Handler())
	mux.Handle("/", handler)
	return mux
}

// pgPinger is the minimal *pgxpool.Pool surface the readiness handler
// needs, narrowed to an interface so it is unit-testable against a fake,
// with no live Postgres instance needed. *pgxpool.Pool already satisfies
// it.
type pgPinger interface {
	Ping(ctx context.Context) error
}

// redisPinger is the minimal *redis.Client surface the readiness handler
// needs, narrowed to an interface so it is unit-testable against a fake,
// with no live Redis needed. *redis.Client already satisfies it.
type redisPinger interface {
	Ping(ctx context.Context) *redis.StatusCmd
}

// newReadinessHandler returns the GET /readyz handler: catalog is only
// ready to serve traffic if both its cache (AD-7) and its own Postgres
// instance (AD-8) are actually reachable, not merely "the process is up"
// (that's /healthz's job). Either dependency failing reports 503, so
// Kubernetes pulls this pod out of the catalog Service's endpoints until
// it recovers, instead of leaving it accepting requests it can only 500.
func newReadinessHandler(pg pgPinger, rdb redisPinger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), readinessCheckTimeout)
		defer cancel()

		if err := pg.Ping(ctx); err != nil {
			http.Error(w, fmt.Sprintf("postgres not reachable: %v", err), http.StatusServiceUnavailable)
			return
		}
		if err := rdb.Ping(ctx).Err(); err != nil {
			http.Error(w, fmt.Sprintf("redis not reachable: %v", err), http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ready"))
	})
}

// redisClient is the minimal *redis.Client surface redisCache needs,
// narrowed to an interface so its Redis-Nil-to-catalog.ErrCacheMiss
// mapping is unit-testable against a fake, with no live Redis needed.
// *redis.Client already satisfies it.
type redisClient interface {
	Get(ctx context.Context, key string) *redis.StringCmd
	Set(ctx context.Context, key string, value interface{}, expiration time.Duration) *redis.StatusCmd
}

// redisCache adapts a real *redis.Client to catalog.CacheStore.
type redisCache struct {
	client redisClient
}

func (c *redisCache) Get(ctx context.Context, key string) (string, error) {
	val, err := c.client.Get(ctx, key).Result()
	if errors.Is(err, redis.Nil) {
		return "", catalog.ErrCacheMiss
	}
	return val, err
}

func (c *redisCache) Set(ctx context.Context, key, value string) error {
	return c.client.Set(ctx, key, value, 0).Err()
}

// pgQuerier is the minimal *pgxpool.Pool surface pgProductStore needs,
// narrowed to an interface so its pgx.ErrNoRows-to-catalog.
// ErrProductNotFound mapping (and ensureSchema/seed's already-exists
// tolerance) is unit-testable against a fake, with no live Postgres
// instance needed. *pgxpool.Pool already satisfies it.
type pgQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// pgProductStore adapts a real *pgxpool.Pool to catalog.ProductStore,
// against catalog's own Postgres instance (AD-8).
type pgProductStore struct {
	pool pgQuerier
}

func (s *pgProductStore) GetProduct(ctx context.Context, id string) (catalog.Product, error) {
	var p catalog.Product
	err := s.pool.QueryRow(ctx, `SELECT id, name, price_cents FROM products WHERE id = $1`, id).
		Scan(&p.ID, &p.Name, &p.PriceCents)
	if errors.Is(err, pgx.ErrNoRows) {
		return catalog.Product{}, catalog.ErrProductNotFound
	}
	if err != nil {
		return catalog.Product{}, err
	}
	return p, nil
}

func (s *pgProductStore) ensureSchema(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS products (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL,
		price_cents BIGINT NOT NULL
	)`)
	return ignoreAlreadyExists(err)
}

func (s *pgProductStore) seed(ctx context.Context) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO products (id, name, price_cents) VALUES ($1, $2, $3) ON CONFLICT (id) DO NOTHING`,
		catalog.DefaultProductID, seedProductName, seedProductPriceCents)
	return ignoreAlreadyExists(err)
}

// ignoreAlreadyExists tolerates Postgres' "already exists"/duplicate-object
// class of errors as a successful no-op.
//
// catalog can run with more than one replica (Story 2.2's scalableServices),
// so two pods can race this same startup code: ensureSchema/seed run
// unconditionally on every pod startup. CREATE TABLE IF NOT EXISTS/ON
// CONFLICT DO NOTHING are usually enough on
// their own, but Postgres can still surface a duplicate_table/
// unique_violation error from the losing side of a genuine race rather
// than silently no-op-ing, which is exactly what this tolerates.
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
