package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// fakeCache is an in-memory CacheStore fake, per this package's doc
// comment: no live Redis needed to test the cache hit/miss logic.
type fakeCache struct {
	values map[string]string
}

func newFakeCache() *fakeCache {
	return &fakeCache{values: map[string]string{}}
}

func (c *fakeCache) Get(_ context.Context, key string) (string, error) {
	v, ok := c.values[key]
	if !ok {
		return "", ErrCacheMiss
	}
	return v, nil
}

func (c *fakeCache) Set(_ context.Context, key, value string) error {
	c.values[key] = value
	return nil
}

// fakeStore is an in-memory ProductStore fake that counts how many times
// GetProduct was called, so tests can assert a cache hit never falls
// through to it.
type fakeStore struct {
	products map[string]Product
	calls    int
}

func (s *fakeStore) GetProduct(_ context.Context, id string) (Product, error) {
	s.calls++
	p, ok := s.products[id]
	if !ok {
		return Product{}, ErrProductNotFound
	}
	return p, nil
}

func TestHandleGet_CacheHitNeverQueriesStore(t *testing.T) {
	cache := newFakeCache()
	store := &fakeStore{products: map[string]Product{}}

	widget := Product{ID: "widget-1", Name: "Widget", PriceCents: 1999}
	encoded, err := json.Marshal(widget)
	if err != nil {
		t.Fatalf("marshal widget: %v", err)
	}
	cache.values[CacheKey("widget-1")] = string(encoded)

	rec := doGet(t, cache, store, "widget-1")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if got := rec.Header().Get("X-Cache"); got != "hit" {
		t.Errorf("X-Cache = %q, want %q", got, "hit")
	}
	if store.calls != 0 {
		t.Errorf("store.calls = %d, want 0 (cache hit must not fall through to Postgres, AD-7)", store.calls)
	}

	var got Product
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if got != widget {
		t.Errorf("response product = %+v, want %+v", got, widget)
	}
}

func TestHandleGet_CacheMissFallsBackToStoreAndPopulatesCache(t *testing.T) {
	cache := newFakeCache()
	widget := Product{ID: "widget-1", Name: "Widget", PriceCents: 1999}
	store := &fakeStore{products: map[string]Product{"widget-1": widget}}

	rec := doGet(t, cache, store, "widget-1")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if got := rec.Header().Get("X-Cache"); got != "miss" {
		t.Errorf("X-Cache = %q, want %q", got, "miss")
	}
	if store.calls != 1 {
		t.Errorf("store.calls = %d, want 1", store.calls)
	}

	cached, err := cache.Get(context.Background(), CacheKey("widget-1"))
	if err != nil {
		t.Fatalf("cache.Get after miss: %v", err)
	}
	var got Product
	if err := json.Unmarshal([]byte(cached), &got); err != nil {
		t.Fatalf("unmarshal cached value: %v", err)
	}
	if got != widget {
		t.Errorf("cached product = %+v, want %+v (cache must be populated on miss)", got, widget)
	}

	// A second read for the same id must now be served from the cache
	// alone.
	store.calls = 0
	rec2 := doGet(t, cache, store, "widget-1")
	if got := rec2.Header().Get("X-Cache"); got != "hit" {
		t.Errorf("second read X-Cache = %q, want %q", got, "hit")
	}
	if store.calls != 0 {
		t.Errorf("second read store.calls = %d, want 0", store.calls)
	}
}

func TestHandleGet_NotFound(t *testing.T) {
	cache := newFakeCache()
	store := &fakeStore{products: map[string]Product{}}

	rec := doGet(t, cache, store, "does-not-exist")

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestHandleGet_CacheReadError(t *testing.T) {
	cache := &erroringCache{err: errors.New("boom")}
	store := &fakeStore{products: map[string]Product{}}

	rec := doGet(t, cache, store, "widget-1")

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

type erroringCache struct {
	err error
}

func (c *erroringCache) Get(context.Context, string) (string, error) { return "", c.err }
func (c *erroringCache) Set(context.Context, string, string) error   { return nil }

func doGet(t *testing.T, cache CacheStore, store ProductStore, id string) *httptest.ResponseRecorder {
	t.Helper()
	handler := NewHandler(cache, store)
	req := httptest.NewRequest(http.MethodGet, "/catalog/"+id, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}
