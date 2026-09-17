package api

import (
	"encoding/json"
	"log"
	"net/http"

	"cloudbench/internal/controlplane/k8sclient"
)

// NewMetadataHandler returns an http.Handler serving GET /api/metadata:
// Metadata's declared service list, topology, SLOs, and resource
// requirements, rendered as JSON exactly as authored.
//
// Unlike NewLifecycleStatusHandler (status.go), which closes over a
// kubeconfig path and queries the live cluster on every request, this
// never touches the cluster per-request: per AD-12, Metadata is read
// exactly once, at `serve` startup, and every request thereafter simply
// echoes that same in-memory value -- no live cluster read, no
// computation, no derived value (AD-16).
//
// get is called on every request rather than closing over a fixed value.
// Epic 3 retro Finding A: `serve` now starts accepting connections (so its
// liveness probe's own GET /healthz can answer immediately -- see
// cmd/control-plane/main.go's runServeWith) concurrently with the Metadata
// load/validate that used to gate the whole mux, so a request can
// legitimately arrive before that load finishes. get's bool reports
// whether a value is ready yet; when it isn't, this handler returns 503
// rather than a zero-value Metadata, so a caller can tell "not loaded yet"
// apart from "the declaration really is empty" (which LoadMetadata/
// Validate wouldn't have allowed to start serving in the first place).
func NewMetadataHandler(get func() (k8sclient.Metadata, bool)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		metadata, ready := get()
		if !ready {
			http.Error(w, "metadata not yet loaded", http.StatusServiceUnavailable)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		if encErr := json.NewEncoder(w).Encode(metadata); encErr != nil {
			log.Printf("api: metadata: failed to encode response: %v", encErr)
		}
	})
}
