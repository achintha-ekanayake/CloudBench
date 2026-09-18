package api

import (
	"context"
	"encoding/json"
	"errors"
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
		serviceID, ok := resolveDomainService(w, r, getMetadata)
		if !ok {
			return
		}

		usageResult, err := usage.GetResourceUsage(r.Context(), serviceID)
		if err != nil {
			// The production querier (k8sclient.GetResourceUsage) already
			// returns a *k8sclient.LifecycleError on every internal
			// failure path, so a well-behaved implementation passes
			// through unchanged here. But nothing at this interface's
			// type level enforces that -- writeLifecycleError falls back
			// to a bare 500 "internal_error" for anything else, silently
			// breaking the documented 502 "resource_usage_query_failed"
			// contract for a future querier (or test fake) that forgets
			// to pre-wrap. Guarantee the 502 here instead of trusting the
			// caller, mirroring metrics.go's own querier seam, without
			// double-wrapping a *LifecycleError that already arrived
			// correct.
			var lifecycleErr *k8sclient.LifecycleError
			if !errors.As(err, &lifecycleErr) {
				err = k8sclient.NewResourceUsageQueryError(err.Error())
			}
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
