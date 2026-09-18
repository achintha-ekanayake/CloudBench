package api

import (
	"context"
	"encoding/json"
	"log"
	"net/http"

	"cloudbench/internal/controlplane/k8sclient"
)

// resourceUsageQuerier is the seam NewGetResourceUsageHandler queries a
// domain service's resource usage through -- a closure over
// k8sclient.GetResourceUsageWith (built once at startup against a live
// cluster + metrics-server, cmd/control-plane/main.go's runServeWith)
// satisfies it in production. It's an interface (not the concrete
// function) so the handler's success/failure paths are testable against a
// fake, without a live/reachable cluster or metrics-server, mirroring
// metrics.go's metricsQuerier seam.
type resourceUsageQuerier interface {
	GetResourceUsage(ctx context.Context, service string) (k8sclient.ResourceUsage, error)
}

// NewGetResourceUsageHandler returns an http.Handler serving
// GET /api/metrics/{service}/resources: get_resource_usage(service_id)
// (Story 4.3). It resolves service_id against the same already-loaded
// Metadata NewGetMetricsHandler reads, 404s (AD-13, code
// "unknown_metrics_target") anything that isn't a domain service --
// unknown, kind:datastore, or the control-plane itself -- reusing
// isDomainService unchanged from Story 4.2, with no new 404 logic. A
// query failure (the target's Deployment missing, or metrics-server
// itself unreachable) is rendered as a distinct 502 envelope (code
// "resource_usage_query_failed", from usage.GetResourceUsage itself),
// never conflated with the 404 "not a domain service" case.
func NewGetResourceUsageHandler(getMetadata func() (k8sclient.Metadata, bool), usage resourceUsageQuerier) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		metadata, ready := getMetadata()
		if !ready {
			http.Error(w, "metadata not yet loaded", http.StatusServiceUnavailable)
			return
		}

		serviceID := r.PathValue("service")
		if !isDomainService(metadata, serviceID) {
			writeLifecycleError(w, k8sclient.NewUnknownMetricsTargetError(serviceID))
			return
		}

		usageResult, err := usage.GetResourceUsage(r.Context(), serviceID)
		if err != nil {
			writeLifecycleError(w, err)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		if encErr := json.NewEncoder(w).Encode(usageResult); encErr != nil {
			log.Printf("api: resource usage: get_resource_usage: failed to encode response: %v", encErr)
		}
	})
}
