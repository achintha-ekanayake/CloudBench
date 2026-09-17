package orders

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

// fakeStore is an in-memory Store fake that mirrors real Postgres' "ON
// CONFLICT (id) DO NOTHING" semantics (AD-19): inserting an id already
// present is a no-op success, not an error and not a second row -- per
// this package's doc comment, no live Postgres instance needed to test the
// idempotency guarantee.
type fakeStore struct {
	rows  map[string]Order
	err   error
	calls int
}

func newFakeStore() *fakeStore {
	return &fakeStore{rows: map[string]Order{}}
}

func (s *fakeStore) InsertOrder(_ context.Context, order Order) error {
	s.calls++
	if s.err != nil {
		return s.err
	}
	if _, exists := s.rows[order.ID]; exists {
		return nil // ON CONFLICT DO NOTHING
	}
	s.rows[order.ID] = order
	return nil
}

func encodeEvent(t *testing.T, evt orderPlacedEvent) []byte {
	t.Helper()
	data, err := json.Marshal(evt)
	if err != nil {
		t.Fatalf("marshal event: %v", err)
	}
	return data
}

func TestHandleMessage_InsertsOrder(t *testing.T) {
	store := newFakeStore()
	payload := encodeEvent(t, orderPlacedEvent{OrderID: "order-1", ProductID: "widget-1", PlacedAt: "2026-09-17T00:00:00Z"})

	if err := HandleMessage(context.Background(), store, payload); err != nil {
		t.Fatalf("HandleMessage() error = %v, want nil", err)
	}

	row, ok := store.rows["order-1"]
	if !ok {
		t.Fatal("expected order-1 to be inserted")
	}
	if row.ProductID != "widget-1" {
		t.Errorf("row.ProductID = %q, want %q", row.ProductID, "widget-1")
	}
}

func TestHandleMessage_RedeliveryIsIdempotent(t *testing.T) {
	store := newFakeStore()
	payload := encodeEvent(t, orderPlacedEvent{OrderID: "order-1", ProductID: "widget-1", PlacedAt: "2026-09-17T00:00:00Z"})

	// Simulates JetStream redelivering the same message after a
	// crash-before-ack (AD-19): HandleMessage is called twice for the
	// identical event.
	if err := HandleMessage(context.Background(), store, payload); err != nil {
		t.Fatalf("first HandleMessage() error = %v", err)
	}
	if err := HandleMessage(context.Background(), store, payload); err != nil {
		t.Fatalf("second (redelivered) HandleMessage() error = %v, want nil", err)
	}

	if len(store.rows) != 1 {
		t.Fatalf("store has %d rows after redelivery, want exactly 1 (no duplicate)", len(store.rows))
	}
	if store.calls != 2 {
		t.Errorf("store.calls = %d, want 2 (both deliveries reach the store)", store.calls)
	}
}

func TestHandleMessage_InvalidPayload(t *testing.T) {
	store := newFakeStore()

	if err := HandleMessage(context.Background(), store, []byte("not json")); err == nil {
		t.Fatal("HandleMessage() error = nil, want a decode error for invalid JSON")
	}
	if store.calls != 0 {
		t.Errorf("store.calls = %d, want 0 (invalid payload must never reach the store)", store.calls)
	}
}

func TestHandleMessage_MissingOrderID(t *testing.T) {
	store := newFakeStore()
	payload := encodeEvent(t, orderPlacedEvent{ProductID: "widget-1", PlacedAt: "2026-09-17T00:00:00Z"})

	if err := HandleMessage(context.Background(), store, payload); err == nil {
		t.Fatal("HandleMessage() error = nil, want an error for a missing order_id")
	}
	if store.calls != 0 {
		t.Errorf("store.calls = %d, want 0", store.calls)
	}
}

func TestHandleMessage_MissingProductID(t *testing.T) {
	store := newFakeStore()
	payload := encodeEvent(t, orderPlacedEvent{OrderID: "order-1", PlacedAt: "2026-09-17T00:00:00Z"})

	if err := HandleMessage(context.Background(), store, payload); err == nil {
		t.Fatal("HandleMessage() error = nil, want an error for a missing product_id")
	}
	if store.calls != 0 {
		t.Errorf("store.calls = %d, want 0", store.calls)
	}
}

func TestHandleMessage_MissingPlacedAt(t *testing.T) {
	store := newFakeStore()
	payload := encodeEvent(t, orderPlacedEvent{OrderID: "order-1", ProductID: "widget-1"})

	if err := HandleMessage(context.Background(), store, payload); err == nil {
		t.Fatal("HandleMessage() error = nil, want an error for a missing placed_at")
	}
	if store.calls != 0 {
		t.Errorf("store.calls = %d, want 0", store.calls)
	}
}

func TestHandleMessage_StoreErrorPropagates(t *testing.T) {
	store := newFakeStore()
	store.err = errors.New("connection refused")
	payload := encodeEvent(t, orderPlacedEvent{OrderID: "order-1", ProductID: "widget-1", PlacedAt: "2026-09-17T00:00:00Z"})

	err := HandleMessage(context.Background(), store, payload)
	if err == nil {
		t.Fatal("HandleMessage() error = nil, want the store's error to propagate so the caller leaves the message unacked (AD-19)")
	}
}
