package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"cloudbench/internal/domain/orders"
)

func TestBuildPostgresDSN_RequiresPasswordEnvVar(t *testing.T) {
	t.Setenv("POSTGRES_PASSWORD", "")

	if _, err := buildPostgresDSN("postgres-orders", "5432", "cloudbench", "orders"); err == nil {
		t.Fatal("buildPostgresDSN() error = nil, want an error when POSTGRES_PASSWORD is unset")
	}
}

func TestBuildPostgresDSN_BuildsExpectedDSN(t *testing.T) {
	t.Setenv("POSTGRES_PASSWORD", "s3cret")

	dsn, err := buildPostgresDSN("postgres-orders", "5432", "cloudbench", "orders")
	if err != nil {
		t.Fatalf("buildPostgresDSN() error = %v, want nil", err)
	}
	if !strings.Contains(dsn, "cloudbench:s3cret@postgres-orders:5432/orders") {
		t.Errorf("buildPostgresDSN() = %q, want it to contain the host/port/user/db/password", dsn)
	}
}

// fakePgPinger and fakeNatsPinger are minimal pgPinger/natsPinger fakes,
// so newReadinessHandler's readiness logic is unit-testable with no live
// Postgres/NATS needed.
type fakePgPinger struct {
	err error
}

func (f *fakePgPinger) Ping(context.Context) error { return f.err }

type fakeNatsPinger struct {
	connected bool
}

func (f *fakeNatsPinger) IsConnected() bool { return f.connected }

func TestReadinessHandler_OKWhenBothDependenciesReachable(t *testing.T) {
	handler := newReadinessHandler(&fakePgPinger{}, &fakeNatsPinger{connected: true})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
}

func TestReadinessHandler_ServiceUnavailableWhenPostgresUnreachable(t *testing.T) {
	handler := newReadinessHandler(&fakePgPinger{err: errors.New("connection refused")}, &fakeNatsPinger{connected: true})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
}

func TestReadinessHandler_ServiceUnavailableWhenNatsDisconnected(t *testing.T) {
	handler := newReadinessHandler(&fakePgPinger{}, &fakeNatsPinger{connected: false})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
}

// fakePgExecutor is a minimal pgExecutor fake, so pgOrderStore's wiring
// (the SQL/args it sends, and how it forwards errors) is unit-testable
// with no live Postgres instance needed.
type fakePgExecutor struct {
	sql  string
	args []any
	err  error
}

func (f *fakePgExecutor) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	f.sql = sql
	f.args = args
	return pgconn.NewCommandTag(""), f.err
}

func TestPgOrderStore_InsertOrder_ForwardsOrderFields(t *testing.T) {
	fake := &fakePgExecutor{}
	store := &pgOrderStore{pool: fake}

	order := orders.Order{ID: "order-1", ProductID: "widget-1", PlacedAt: "2026-09-17T00:00:00Z"}
	if err := store.InsertOrder(context.Background(), order); err != nil {
		t.Fatalf("InsertOrder() error = %v, want nil", err)
	}

	if len(fake.args) != 3 {
		t.Fatalf("InsertOrder() args = %v, want 3 values", fake.args)
	}
	if fake.args[0] != order.ID || fake.args[1] != order.ProductID || fake.args[2] != order.PlacedAt {
		t.Errorf("InsertOrder() args = %v, want (%q, %q, %q)", fake.args, order.ID, order.ProductID, order.PlacedAt)
	}
}

func TestPgOrderStore_InsertOrder_PropagatesError(t *testing.T) {
	wantErr := errors.New("connection refused")
	fake := &fakePgExecutor{err: wantErr}
	store := &pgOrderStore{pool: fake}

	err := store.InsertOrder(context.Background(), orders.Order{ID: "order-1"})
	if !errors.Is(err, wantErr) {
		t.Fatalf("InsertOrder() error = %v, want it to wrap %v (so the caller leaves the message unacked, AD-19)", err, wantErr)
	}
}

func TestPgOrderStore_EnsureSchema_PropagatesError(t *testing.T) {
	wantErr := errors.New("connection refused")
	fake := &fakePgExecutor{err: wantErr}
	store := &pgOrderStore{pool: fake}

	if err := store.ensureSchema(context.Background()); !errors.Is(err, wantErr) {
		t.Fatalf("ensureSchema() error = %v, want it to wrap %v", err, wantErr)
	}
}

func TestPgOrderStore_EnsureSchema_TreatsAlreadyExistsAsSuccess(t *testing.T) {
	fake := &fakePgExecutor{err: &pgconn.PgError{Code: "42P07", Message: "relation already exists"}}
	store := &pgOrderStore{pool: fake}

	if err := store.ensureSchema(context.Background()); err != nil {
		t.Fatalf("ensureSchema() error = %v, want nil (duplicate_table tolerated as a race, mirrors catalog's Story 2.2 fix, epic-2 retro Finding B)", err)
	}
}
