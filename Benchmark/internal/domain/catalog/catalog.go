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
func NewHandler(cache CacheStore, store ProductStore) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /catalog/{id}", func(w http.ResponseWriter, r *http.Request) {
		handleGet(w, r, cache, store)
	})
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
