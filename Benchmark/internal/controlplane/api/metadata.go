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
// closes over an already-loaded metadata value: per AD-12, Metadata is
// read exactly once, at `serve` startup (cmd/control-plane/main.go's
// runServe calls k8sclient.LoadMetadata before constructing the mux), and
// every request thereafter simply echoes that same in-memory value -- no
// live cluster read, no computation, no derived value (AD-16).
func NewMetadataHandler(metadata k8sclient.Metadata) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		if encErr := json.NewEncoder(w).Encode(metadata); encErr != nil {
			log.Printf("api: metadata: failed to encode response: %v", encErr)
		}
	})
}
