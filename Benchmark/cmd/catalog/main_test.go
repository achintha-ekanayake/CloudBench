package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/redis/go-redis/v9"

	"cloudbench/internal/domain/catalog"
	"cloudbench/internal/warmup"
)

func TestBuildPostgresDSN_RequiresPasswordEnvVar(t *testing.T) {
	t.Setenv("POSTGRES_PASSWORD", "")

	if _, err := buildPostgresDSN("postgres-catalog", "5432", "cloudbench", "catalog"); err == nil {
		t.Fatal("buildPostgresDSN() error = nil, want an error when POSTGRES_PASSWORD is unset")
	}
}

func TestBuildPostgresDSN_BuildsExpectedDSN(t *testing.T) {
	t.Setenv("POSTGRES_PASSWORD", "s3cret")

	dsn, err := buildPostgresDSN("postgres-catalog", "5432", "cloudbench", "catalog")
	if err != nil {
		t.Fatalf("buildPostgresDSN() error = %v, want nil", err)
	}
	if !strings.Contains(dsn, "cloudbench:s3cret@postgres-catalog:5432/catalog") {
		t.Errorf("buildPostgresDSN() = %q, want it to contain the host/port/user/db/password", dsn)
	}
	if !strings.HasPrefix(dsn, "postgres://") {
		t.Errorf("buildPostgresDSN() = %q, want a postgres:// scheme", dsn)
	}
}

func TestBuildPostgresDSN_EscapesReservedCharactersInPassword(t *testing.T) {
	// A password containing characters reserved in a URL (":", "/", "@")
	// must not corrupt the DSN's own host/path parsing.
	t.Setenv("POSTGRES_PASSWORD", "p@ss:word/withslash")

	dsn, err := buildPostgresDSN("postgres-catalog", "5432", "cloudbench", "catalog")
	if err != nil {
		t.Fatalf("buildPostgresDSN() error = %v, want nil", err)
	}
	if strings.Contains(dsn, "p@ss:word/withslash") {
		t.Errorf("buildPostgresDSN() = %q, want the reserved characters percent-escaped, not literal", dsn)
	}
}

// fakePgPinger and fakeRedisPinger are minimal pgPinger/redisPinger fakes,
// so newReadinessHandler's readiness logic is unit-testable with no live
// Postgres/Redis needed.
type fakePgPinger struct {
	err error
}

func (f *fakePgPinger) Ping(context.Context) error { return f.err }

type fakeRedisPinger struct {
	result *redis.StatusCmd
}

func (f *fakeRedisPinger) Ping(context.Context) *redis.StatusCmd { return f.result }

func TestReadinessHandler_OKWhenBothDependenciesReachable(t *testing.T) {
	handler := newReadinessHandler(&fakePgPinger{}, &fakeRedisPinger{result: redis.NewStatusResult("PONG", nil)})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
}

func TestReadinessHandler_ServiceUnavailableWhenPostgresUnreachable(t *testing.T) {
	handler := newReadinessHandler(&fakePgPinger{err: errors.New("connection refused")}, &fakeRedisPinger{result: redis.NewStatusResult("PONG", nil)})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
}

func TestReadinessHandler_ServiceUnavailableWhenRedisUnreachable(t *testing.T) {
	handler := newReadinessHandler(&fakePgPinger{}, &fakeRedisPinger{result: redis.NewStatusResult("", errors.New("connection refused"))})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
}

// fakeRedisClient is a minimal redisClient fake, so redisCache's
// redis.Nil-to-catalog.ErrCacheMiss mapping can be tested with no live
// Redis needed.
type fakeRedisClient struct {
	getResult *redis.StringCmd
	setResult *redis.StatusCmd
	setCalled bool
	setKey    string
	setValue  interface{}
}

func (f *fakeRedisClient) Get(context.Context, string) *redis.StringCmd {
	return f.getResult
}

func (f *fakeRedisClient) Set(_ context.Context, key string, value interface{}, _ time.Duration) *redis.StatusCmd {
	f.setCalled = true
	f.setKey = key
	f.setValue = value
	return f.setResult
}

func TestRedisCache_Get_MapsRedisNilToCacheMiss(t *testing.T) {
	fake := &fakeRedisClient{getResult: redis.NewStringResult("", redis.Nil)}
	cache := &redisCache{client: fake}

	_, err := cache.Get(context.Background(), "some-key")
	if !errors.Is(err, catalog.ErrCacheMiss) {
		t.Fatalf("Get() error = %v, want catalog.ErrCacheMiss", err)
	}
}

func TestRedisCache_Get_ReturnsValueOnHit(t *testing.T) {
	fake := &fakeRedisClient{getResult: redis.NewStringResult(`{"id":"widget-1"}`, nil)}
	cache := &redisCache{client: fake}

	val, err := cache.Get(context.Background(), "some-key")
	if err != nil {
		t.Fatalf("Get() error = %v, want nil", err)
	}
	if val != `{"id":"widget-1"}` {
		t.Errorf("Get() = %q, want %q", val, `{"id":"widget-1"}`)
	}
}

func TestRedisCache_Get_PropagatesOtherErrors(t *testing.T) {
	wantErr := errors.New("connection refused")
	fake := &fakeRedisClient{getResult: redis.NewStringResult("", wantErr)}
	cache := &redisCache{client: fake}

	_, err := cache.Get(context.Background(), "some-key")
	if !errors.Is(err, wantErr) {
		t.Fatalf("Get() error = %v, want it to wrap %v (not be silently mapped to ErrCacheMiss)", err, wantErr)
	}
}

func TestRedisCache_Set_ForwardsKeyAndValue(t *testing.T) {
	fake := &fakeRedisClient{setResult: redis.NewStatusResult("OK", nil)}
	cache := &redisCache{client: fake}

	if err := cache.Set(context.Background(), "some-key", "some-value"); err != nil {
		t.Fatalf("Set() error = %v, want nil", err)
	}
	if !fake.setCalled {
		t.Fatal("Set() did not call the underlying client")
	}
	if fake.setKey != "some-key" || fake.setValue != "some-value" {
		t.Errorf("Set() forwarded (%q, %v), want (%q, %q)", fake.setKey, fake.setValue, "some-key", "some-value")
	}
}

func TestRedisCache_Set_PropagatesError(t *testing.T) {
	wantErr := errors.New("write failed")
	fake := &fakeRedisClient{setResult: redis.NewStatusResult("", wantErr)}
	cache := &redisCache{client: fake}

	if err := cache.Set(context.Background(), "k", "v"); !errors.Is(err, wantErr) {
		t.Fatalf("Set() error = %v, want it to wrap %v", err, wantErr)
	}
}

// fakeRow is a minimal pgx.Row fake.
type fakeRow struct {
	id, name   string
	priceCents int64
	err        error
}

func (r fakeRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	*(dest[0].(*string)) = r.id
	*(dest[1].(*string)) = r.name
	*(dest[2].(*int64)) = r.priceCents
	return nil
}

// fakePgQuerier is a minimal pgQuerier fake, so pgProductStore's
// pgx.ErrNoRows-to-catalog.ErrProductNotFound mapping and ensureSchema/
// seed's already-exists tolerance are unit-testable with no live Postgres
// instance needed.
type fakePgQuerier struct {
	row      fakeRow
	execErr  error
	execSQL  string
	execArgs []any
}

func (f *fakePgQuerier) QueryRow(context.Context, string, ...any) pgx.Row {
	return f.row
}

func (f *fakePgQuerier) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	f.execSQL = sql
	f.execArgs = args
	return pgconn.NewCommandTag(""), f.execErr
}

func TestPgProductStore_GetProduct_MapsNoRowsToProductNotFound(t *testing.T) {
	fake := &fakePgQuerier{row: fakeRow{err: pgx.ErrNoRows}}
	store := &pgProductStore{pool: fake}

	_, err := store.GetProduct(context.Background(), "does-not-exist")
	if !errors.Is(err, catalog.ErrProductNotFound) {
		t.Fatalf("GetProduct() error = %v, want catalog.ErrProductNotFound", err)
	}
}

func TestPgProductStore_GetProduct_ReturnsScannedProduct(t *testing.T) {
	fake := &fakePgQuerier{row: fakeRow{id: "widget-1", name: "Widget", priceCents: 1999}}
	store := &pgProductStore{pool: fake}

	p, err := store.GetProduct(context.Background(), "widget-1")
	if err != nil {
		t.Fatalf("GetProduct() error = %v, want nil", err)
	}
	want := catalog.Product{ID: "widget-1", Name: "Widget", PriceCents: 1999}
	if p != want {
		t.Errorf("GetProduct() = %+v, want %+v", p, want)
	}
}

func TestPgProductStore_GetProduct_PropagatesOtherErrors(t *testing.T) {
	wantErr := errors.New("connection refused")
	fake := &fakePgQuerier{row: fakeRow{err: wantErr}}
	store := &pgProductStore{pool: fake}

	_, err := store.GetProduct(context.Background(), "widget-1")
	if !errors.Is(err, wantErr) {
		t.Fatalf("GetProduct() error = %v, want it to wrap %v", err, wantErr)
	}
}

func TestPgProductStore_EnsureSchema_TreatsAlreadyExistsAsSuccess(t *testing.T) {
	fake := &fakePgQuerier{execErr: &pgconn.PgError{Code: "42P07", Message: "relation already exists"}}
	store := &pgProductStore{pool: fake}

	if err := store.ensureSchema(context.Background()); err != nil {
		t.Fatalf("ensureSchema() error = %v, want nil (duplicate_table tolerated as a race, Story 2.2)", err)
	}
}

func TestPgProductStore_EnsureSchema_PropagatesOtherErrors(t *testing.T) {
	fake := &fakePgQuerier{execErr: errors.New("connection refused")}
	store := &pgProductStore{pool: fake}

	if err := store.ensureSchema(context.Background()); err == nil {
		t.Fatal("ensureSchema() error = nil, want a non-duplicate-object error to propagate")
	}
}

func TestPgProductStore_Seed_TreatsUniqueViolationAsSuccess(t *testing.T) {
	fake := &fakePgQuerier{execErr: &pgconn.PgError{Code: "23505", Message: "duplicate key value"}}
	store := &pgProductStore{pool: fake}

	if err := store.seed(context.Background()); err != nil {
		t.Fatalf("seed() error = %v, want nil (unique_violation tolerated as a race, Story 2.2)", err)
	}
}

func TestPgProductStore_Seed_UsesSharedDefaultProductID(t *testing.T) {
	fake := &fakePgQuerier{}
	store := &pgProductStore{pool: fake}

	if err := store.seed(context.Background()); err != nil {
		t.Fatalf("seed() error = %v, want nil", err)
	}
	if len(fake.execArgs) == 0 || fake.execArgs[0] != catalog.DefaultProductID {
		t.Errorf("seed() args[0] = %v, want %q (catalog.DefaultProductID)", fake.execArgs, catalog.DefaultProductID)
	}
}

// --- warm-up dial wiring (SPEC-autoscaler-readiness CAP-2) ---------------
//
// withProbes has no test anywhere else in this module and no cmd test
// exercises mux wiring at all, which is exactly why the dial needs one
// here: a swapped wrapping order is otherwise completely invisible. Three
// things have to hold at once and only this test holds them together --
// the dial slows the domain route, it does NOT slow /healthz, /readyz or
// /metrics, and metricsmw still resolves its AD-4 `route` label (which it
// does by type-asserting what it wraps to *http.ServeMux, so a dial
// placed between metricsmw and the domain mux would silently relabel
// every request "unknown").

// slowCache/slowStore give the inner handler a known, deliberately
// unrealistic duration. The dial's cost is a multiple of the pod's own
// EWMA of that duration, so a measurable inner handler is what makes the
// added cost measurable too.
const dialTestHandlerDelay = 10 * time.Millisecond

type slowCache struct{}

func (slowCache) Get(context.Context, string) (string, error) {
	time.Sleep(dialTestHandlerDelay)
	return "", catalog.ErrCacheMiss
}

func (slowCache) Set(context.Context, string, string) error { return nil }

type slowStore struct{}

func (slowStore) GetProduct(_ context.Context, id string) (catalog.Product, error) {
	return catalog.Product{ID: id, Name: "Widget", PriceCents: 1999}, nil
}

// writeDialConfig renders the on-disk shape the Helm chart's
// warmup-configmap.yaml mounts, with a capacity low enough that the added
// cost dominates the handler's own duration, and a last point far enough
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

// timeRequest serves one request through h and returns how long it took.
func timeRequest(h http.Handler, method, target string) (time.Duration, int) {
	req := httptest.NewRequest(method, target, nil)
	rec := httptest.NewRecorder()
	start := time.Now()
	h.ServeHTTP(rec, req)
	return time.Since(start), rec.Code
}

// durationSum reads cloudbench_request_duration_seconds_sum for route out
// of the service's own /metrics output. metricsmw's histogram is package
// private, so this reads it the way Prometheus does -- which is also the
// only path that proves the value a scrape would carry.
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

func TestWarmupDial_SlowsTheDomainRouteButNotTheProbes(t *testing.T) {
	const route = "GET /catalog/{id}"

	dial, err := warmup.Middleware(context.Background(), "catalog", writeDialConfig(t))
	if err != nil {
		t.Fatalf("warmup.Middleware() error = %v, want nil", err)
	}
	if len(dial) != 1 {
		t.Fatalf("warmup.Middleware() returned %d middleware, want 1", len(dial))
	}

	// Both muxes come from run()'s own composition, so the test cannot
	// drift from what the binary serves. The undialled one is the
	// baseline every assertion below is relative to: an absolute
	// millisecond ceiling would fail under machine load rather than for
	// the wiring being wrong, and a /metrics gather can take longer than
	// this handler's own delay on a busy box.
	pg, rdb := &fakePgPinger{}, &fakeRedisPinger{result: redis.NewStatusResult("PONG", nil)}
	plain := newHandler(slowCache{}, slowStore{}, pg, rdb)
	dialled := newHandler(slowCache{}, slowStore{}, pg, rdb, dial...)

	// The dial's first request pays nothing -- it is the sample later
	// requests are scaled by -- so both muxes get one warm-up request
	// before anything is timed.
	for _, h := range []http.Handler{plain, dialled} {
		if _, code := timeRequest(h, http.MethodGet, "/catalog/widget-1"); code != http.StatusOK {
			t.Fatalf("warm-up request status = %d, want 200", code)
		}
	}

	undialledDomain, code := timeRequest(plain, http.MethodGet, "/catalog/widget-1")
	if code != http.StatusOK {
		t.Fatalf("undialled domain request status = %d, want 200", code)
	}

	beforeSum := durationSum(t, dialled, route)
	dialledDomain, code := timeRequest(dialled, http.MethodGet, "/catalog/widget-1")
	if code != http.StatusOK {
		t.Fatalf("dialled domain request status = %d, want 200 -- the dial must never change a status code", code)
	}
	afterSum := durationSum(t, dialled, route)

	extra := dialledDomain - undialledDomain
	if extra < dialTestHandlerDelay {
		t.Fatalf("the dial added %s (dialled %s vs undialled %s), want at least %s at capacity 0.1", extra, dialledDomain, undialledDomain, dialTestHandlerDelay)
	}

	// AD-25's one requirement of the placement: the dial sits inside
	// metricsmw, so its cost is measured. Nothing else in the suite looks
	// at this -- a dial moved outside metricsmw would slow the route by
	// exactly as much and every wall-clock assertion would still pass,
	// while the histogram would record only the inner handler and
	// get_metrics would report a cold pod as fast as a warm one.
	observed := afterSum - beforeSum
	if want := undialledDomain.Seconds() + extra.Seconds()/2; observed < want {
		t.Errorf("metricsmw observed %.4fs for the dialled request, want at least %.4fs: the dial's cost must fall inside metricsmw's measurement, not outside it", observed, want)
	}

	// Probe and scrape routes never pass through the dial: each must stay
	// within half the dial's added cost of its own undialled baseline.
	for _, probe := range []string{"/healthz", "/readyz", "/metrics"} {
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

	// And metricsmw's AD-4 route label still resolves to the registered
	// pattern. "unknown" here would mean the dial had been placed around
	// the domain mux rather than inside it.
	rec := httptest.NewRecorder()
	dialled.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := rec.Body.String()
	if !strings.Contains(body, `route="GET /catalog/{id}",service="catalog"`) {
		t.Errorf("/metrics does not carry the resolved AD-4 route label for the dialled route; a dial outside the domain mux would relabel it \"unknown\"")
	}
	if strings.Contains(body, `route="unknown"`) {
		t.Errorf("/metrics carries route=\"unknown\": metricsmw could not resolve the pattern, so the dial is wrapping the mux instead of the route")
	}
}
