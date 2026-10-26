// Package catalog implements the `catalog` domain service's business
// logic: a single read-through GET endpoint backed by Redis, falling back
// to catalog's own Postgres instance on a cache miss (AD-7), populating
// the cache before responding so a subsequent read for the same id is
// served from Redis. It is deliberately thin: exactly enough logic to make
// the cache-then-database dependency edge live and observable (the spec's
// minimal-business-semantics decision), not a realistic product catalog.
//
// The HTTP handler here depends only on the CacheStore/ProductStore
// interfaces below, never on a concrete Redis or Postgres client -- real
// clients are constructed and wired in cmd/catalog/main.go (the spec's
// service-structure decision), so this package's cache hit/miss logic is
// unit-testable against fakes, with no live cluster/database needed.
package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
)

// DefaultProductID is the one product this thinnest-possible catalog seeds
// and serves (cmd/catalog/main.go). Exported so cmd/frontend can reference
// the exact same id when it defaults its own request, rather than each
// carrying an independent literal that could silently drift apart.
const DefaultProductID = "widget-1"

// ErrCacheMiss is returned by CacheStore.Get when key has nothing cached.
var ErrCacheMiss = errors.New("catalog: cache miss")

// ErrProductNotFound is returned by ProductStore.GetProduct when id does
// not exist.
var ErrProductNotFound = errors.New("catalog: product not found")

// Product is the one piece of data this thinnest-possible catalog serves.
type Product struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	PriceCents int64  `json:"price_cents"`
}

// CacheStore is the Redis-facing seam the handler reads through before
// falling back to ProductStore (AD-7).
type CacheStore interface {
	// Get returns the cached JSON-encoded Product for key, or ErrCacheMiss
	// if nothing is cached for it.
	Get(ctx context.Context, key string) (string, error)
	// Set caches value (a JSON-encoded Product) for key.
	Set(ctx context.Context, key, value string) error
}

// ProductStore is catalog's own-Postgres-instance seam (AD-8): no other
// service may query it directly.
type ProductStore interface {
	// GetProduct returns id's Product, or ErrProductNotFound if it does not
	// exist.
	GetProduct(ctx context.Context, id string) (Product, error)
}

// CacheKey is the Redis key a given product id is cached under.
func CacheKey(id string) string {
	return "catalog:product:" + id
}

// NewHandler returns the GET /catalog/{id} read-through handler.
//
// middleware, if given, wraps the domain route's own handler --
// outermost-first -- and nothing else. That placement is load-bearing for
// cmd/catalog's warm-up dial (SPEC-autoscaler-readiness CAP-2): the
// returned handler has to stay concretely a *http.ServeMux, because
// metricsmw resolves its `route` label by type-asserting what it wraps
// (metricsmw.resolveRoute), so a middleware inserted around this mux
// instead of inside it would silently relabel every request "unknown" --
// an AD-4 label change nothing is allowed to make. Wrapping the route
// handler also keeps /healthz, /readyz and /metrics clear of it, and
// leaves r.PathValue intact, since the mux has already matched and
// populated the wildcard before it calls whatever is registered here.
//
// With no middleware given this returns exactly the handler it always
// did: the parameter is variadic so the dial-off path is not merely
// equivalent to today's but identical to it.
func NewHandler(cache CacheStore, store ProductStore, middleware ...func(http.Handler) http.Handler) http.Handler {
	mux := http.NewServeMux()
	var route http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handleGet(w, r, cache, store)
	})
	for i := len(middleware) - 1; i >= 0; i-- {
		route = middleware[i](route)
	}
	mux.Handle("GET /catalog/{id}", route)
	return mux
}

func handleGet(w http.ResponseWriter, r *http.Request, cache CacheStore, store ProductStore) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "id is required")
		return
	}

	ctx := r.Context()
	key := CacheKey(id)

	cached, err := cache.Get(ctx, key)
	switch {
	case err == nil:
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Cache", "hit")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(cached))
		return
	case errors.Is(err, ErrCacheMiss):
		// Fall through to the Postgres read below.
	default:
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("cache read failed: %v", err))
		return
	}

	product, err := store.GetProduct(ctx, id)
	if err != nil {
		if errors.Is(err, ErrProductNotFound) {
			writeError(w, http.StatusNotFound, fmt.Sprintf("product %q not found", id))
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("store read failed: %v", err))
		return
	}

	encoded, err := json.Marshal(product)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("encode product: %v", err))
		return
	}

	// A cache-populate failure doesn't fail the request: the read-through
	// contract (AD-7) only requires Redis be checked before Postgres, not
	// that every miss successfully populate it.
	_ = cache.Set(ctx, key, string(encoded))

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Cache", "miss")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(encoded)
}

func writeError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}
