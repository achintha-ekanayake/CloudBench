// Package orders implements the `orders` domain service's business logic:
// decoding one checkout.OrderPlacedEvent-shaped message and idempotently
// inserting it into orders' own Postgres instance (AD-8), keyed on order id
// (AD-19) so that at-least-once JetStream redelivery after a
// crash-before-ack never produces a duplicate row. It is deliberately
// thin: exactly enough logic to make the consume half of the async
// dependency edge live and observable (the spec's minimal-business-
// semantics decision).
//
// HandleMessage depends only on the Store interface below, never on a
// concrete Postgres client or the NATS/JetStream consumer machinery
// (durable consumer, queue group, ack/nak) -- those are wired in
// cmd/orders/main.go (the spec's service-structure decision), so this
// package's decode-and-insert logic, including the idempotency guarantee,
// is unit-testable against a fake, with no live broker/database needed.
package orders

import (
	"context"
	"encoding/json"
	"fmt"
)

// Order is the one row orders writes to its own Postgres instance per
// received order-placed event.
//
// orderPlacedEvent below mirrors checkout.OrderPlacedEvent's JSON shape
// directly rather than importing internal/domain/checkout: the wire
// payload is the only thing shared between the two services, and keeping
// each domain package independent of the other's Go types avoids a
// cross-domain-package dependency for what is otherwise just a schema
// detail (the spec's Design Notes leave exact payloads unfixed).
type Order struct {
	ID        string
	ProductID string
	PlacedAt  string
}

type orderPlacedEvent struct {
	OrderID   string `json:"order_id"`
	ProductID string `json:"product_id"`
	PlacedAt  string `json:"placed_at"`
}

// Store is orders' own-Postgres-instance seam (AD-8). InsertOrder must be
// idempotent, keyed on Order.ID (AD-19: "ON CONFLICT DO NOTHING keyed on
// order ID") -- inserting the same order id more than once must succeed
// every time without creating a duplicate row, since at-least-once
// JetStream delivery means HandleMessage can be called more than once for
// the same event (e.g. a crash between the Postgres write and the message
// ack).
type Store interface {
	InsertOrder(ctx context.Context, order Order) error
}

// HandleMessage decodes one NATS message payload and idempotently inserts
// the order it describes. Callers (cmd/orders/main.go's JetStream consumer
// loop) must ack the message only when HandleMessage returns nil (AD-19)
// -- a non-nil error must leave the message unacked so JetStream
// redelivers it.
func HandleMessage(ctx context.Context, store Store, data []byte) error {
	var evt orderPlacedEvent
	if err := json.Unmarshal(data, &evt); err != nil {
		return fmt.Errorf("orders: decode order-placed event: %w", err)
	}
	if evt.OrderID == "" {
		return fmt.Errorf("orders: order-placed event missing order_id")
	}
	if evt.ProductID == "" {
		return fmt.Errorf("orders: order-placed event missing product_id")
	}
	if evt.PlacedAt == "" {
		return fmt.Errorf("orders: order-placed event missing placed_at")
	}

	order := Order{ID: evt.OrderID, ProductID: evt.ProductID, PlacedAt: evt.PlacedAt}
	if err := store.InsertOrder(ctx, order); err != nil {
		return fmt.Errorf("orders: insert order %q: %w", evt.OrderID, err)
	}
	return nil
}
