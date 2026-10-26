// Package checkout implements the `checkout` domain service's business
// logic: a single POST endpoint that accepts a product id and publishes an
// order-placed event for `orders` to durably consume (AD-9, AD-19).
// checkout itself never touches a database -- it is deliberately thin,
// exactly enough logic to make the publish half of the async dependency
// edge live and observable (the spec's minimal-business-semantics
// decision).
//
// The HTTP handler here depends only on the Publisher interface below,
// never on a concrete NATS/JetStream client -- the real client is
// constructed and wired in cmd/checkout/main.go (the spec's
// service-structure decision), so this package's publish logic is
// unit-testable against a fake, with no live broker needed.
package checkout

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"
)

// maxRequestBodyBytes caps how much of the POST /checkout request body is
// read, so an oversized/malicious body can't force an unbounded read into
// memory -- generous for the tiny {"product_id":"..."} shape this endpoint
// actually expects.
const maxRequestBodyBytes = 4 << 10 // 4 KiB

// SubjectOrderPlaced is the NATS JetStream subject checkout publishes to
// and orders durably consumes from, in queue-group mode (AD-19).
const SubjectOrderPlaced = "cloudbench.checkout.order-placed"

// StreamName is the JetStream stream name backing SubjectOrderPlaced.
// Exported so cmd/checkout and cmd/orders -- either of which may create
// the stream first, since Kubernetes gives no start-order guarantee
// between them -- both reference this one literal rather than each
// declaring an independent copy that a future one-sided edit could
// silently let drift out of sync (a stream-name mismatch would silently
// and permanently drop every order, with no error anywhere).
const StreamName = "CLOUDBENCH_CHECKOUT"

// OrderPlacedEvent is the payload published to SubjectOrderPlaced and
// decoded by internal/domain/orders. Its exact schema is an
// implementation-time detail (the spec's Design Notes) -- just enough
// fields for orders' insert to be idempotent (OrderID) and meaningful
// (ProductID, PlacedAt).
type OrderPlacedEvent struct {
	OrderID   string    `json:"order_id"`
	ProductID string    `json:"product_id"`
	PlacedAt  time.Time `json:"placed_at"`
}

// Publisher is checkout's NATS JetStream-facing seam. The real
// implementation (cmd/checkout/main.go) publishes onto a JetStream stream
// bound to SubjectOrderPlaced, so the message persists until orders'
// durable consumer acknowledges it (AD-19).
type Publisher interface {
	Publish(ctx context.Context, subject string, data []byte) error
}

// checkoutRequest is the minimal request body frontend sends: which
// product is being purchased. An empty/missing body is accepted -- the
// resulting event simply carries an empty ProductID.
type checkoutRequest struct {
	ProductID string `json:"product_id"`
}

type checkoutResponse struct {
	OrderID string `json:"order_id"`
	Status  string `json:"status"`
}

// NewHandler returns the POST /checkout handler.
//
// middleware, if given, wraps the domain route's own handler --
// outermost-first -- and nothing else; see catalog.NewHandler's comment
// for why that exact placement is what cmd/checkout's warm-up dial needs
// (the returned handler must stay a *http.ServeMux for metricsmw's AD-4
// route label to resolve). With no middleware given this returns exactly
// the handler it always did.
func NewHandler(publisher Publisher, middleware ...func(http.Handler) http.Handler) http.Handler {
	mux := http.NewServeMux()
	var route http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handlePost(w, r, publisher)
	})
	for i := len(middleware) - 1; i >= 0; i-- {
		route = middleware[i](route)
	}
	mux.Handle("POST /checkout", route)
	return mux
}

func handlePost(w http.ResponseWriter, r *http.Request, publisher Publisher) {
	var req checkoutRequest
	if r.Body != nil {
		r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
		defer r.Body.Close()
		// A missing/malformed body is tolerated -- ProductID simply stays
		// "" -- since exact payload shape is explicitly not fixed by the
		// spec (Design Notes). It's still logged (rather than silently
		// discarded) so a genuinely broken caller is visible somewhere;
		// io.EOF just means "no body at all", which is the expected empty
		// case, not a decode failure worth logging.
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			log.Printf("checkout: failed to decode request body (ignoring, product_id stays empty): %v", err)
		}
	}

	orderID, err := newOrderID()
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("generate order id: %v", err))
		return
	}

	event := OrderPlacedEvent{
		OrderID:   orderID,
		ProductID: req.ProductID,
		PlacedAt:  time.Now().UTC(),
	}
	payload, err := json.Marshal(event)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("encode order-placed event: %v", err))
		return
	}

	if err := publisher.Publish(r.Context(), SubjectOrderPlaced, payload); err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("publish order-placed event: %v", err))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(checkoutResponse{OrderID: orderID, Status: "accepted"})
}

func newOrderID() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func writeError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}
