package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/redis/go-redis/v9"

	"cloudbench/internal/domain/catalog"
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
