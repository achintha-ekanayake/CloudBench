package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cloudbench/internal/controlplane/k8sclient"
)

// TestNewMetadataHandler_RendersJSONOnGet covers the handler's success
// path: it echoes the already-loaded Metadata value directly as JSON,
// with the YAML schema's own field names verbatim (snake_case), not
// reshaped into Go/JSON convention.
func TestNewMetadataHandler_RendersJSONOnGet(t *testing.T) {
	want := k8sclient.Metadata{
		Services: []k8sclient.ServiceEntry{
			{
				Name:      "frontend",
				SLO:       &k8sclient.SLO{LatencyP99Ms: 200, ErrorRateMax: 0.01},
				Resources: &k8sclient.Resources{CPUMillicores: 250, MemoryMiB: 128},
			},
			{Name: "postgres-catalog", Kind: "datastore"},
		},
		Dependencies: []k8sclient.DependencyEdge{
			{From: "frontend", To: "postgres-catalog", Kind: "db"},
		},
	}
	handler := NewMetadataHandler(func() (k8sclient.Metadata, bool) { return want, true })

	req := httptest.NewRequest(http.MethodGet, "/api/metadata", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q, want %q", ct, "application/json")
	}

	// Field-name check against the raw body: the JSON must use the YAML
	// schema's own snake_case names (latency_p99_ms, cpu_millicores, ...),
	// per the spec's Intent -- not idiomatic Go/JSON camelCase.
	body := rec.Body.String()
	for _, field := range []string{`"services"`, `"dependencies"`, `"latency_p99_ms"`, `"error_rate_max"`, `"cpu_millicores"`, `"memory_mib"`, `"from"`, `"to"`, `"kind"`} {
		if !strings.Contains(body, field) {
			t.Errorf("response body missing expected field %s; body = %s", field, body)
		}
	}

	var got k8sclient.Metadata
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("failed to decode response body: %v", err)
	}
}

// TestNewMetadataHandler_RejectsNonGet covers the I/O matrix's "wrong HTTP
// method" row: any non-GET is rejected with 405 + Allow: GET, mirroring
// status.go's handler.
func TestNewMetadataHandler_RejectsNonGet(t *testing.T) {
	handler := NewMetadataHandler(func() (k8sclient.Metadata, bool) { return k8sclient.Metadata{}, true })

	req := httptest.NewRequest(http.MethodPost, "/api/metadata", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /api/metadata status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}
	if allow := rec.Header().Get("Allow"); allow != http.MethodGet {
		t.Fatalf("Allow header = %q, want %q", allow, http.MethodGet)
	}
}

// TestNewMetadataHandler_NotReadyYetReturns503 covers Epic 3 retro Finding
// A's fix: a GET arriving before Metadata has finished loading (get's bool
// is false) must not be treated as "the declaration is empty" -- it gets
// 503, distinct from a genuine empty-but-loaded value.
func TestNewMetadataHandler_NotReadyYetReturns503(t *testing.T) {
	handler := NewMetadataHandler(func() (k8sclient.Metadata, bool) { return k8sclient.Metadata{}, false })

	req := httptest.NewRequest(http.MethodGet, "/api/metadata", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET /api/metadata (not ready) status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
}
