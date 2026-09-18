package api

import (
	"context"
	"encoding/json"
	"log"
	"net/http"

	"cloudbench/internal/controlplane/k8sclient"
	"cloudbench/internal/controlplane/metricsquery"
)

// metricsQuerier is the seam NewGetMetricsHandler queries a domain
// service's RED metrics through -- *metricsquery.Client satisfies it in
// production (cmd/control-plane/main.go). It's an interface (not the
// concrete type) so the handler's success/failure paths are testable
// against a fake, without a live/reachable Prometheus, mirroring
// status.go's statusFunc seam.
type metricsQuerier interface {
	Metrics(ctx context.Context, service string) (metricsquery.Metrics, error)
}

// NewListServicesHandler returns an http.Handler serving
// GET /api/metrics/services: list_services() -- the declared domain
// service names (Metadata.Services entries with Kind == "", i.e. anything
// that isn't kind:datastore), in Metadata's own declaration order. Like
// NewMetadataHandler, this never queries Prometheus or the live cluster
// per-request: it only reads the same already-loaded Metadata value
// (spec's Approach: "list_services() reads the already-loaded Metadata --
// no Prometheus round-trip").
func NewListServicesHandler(getMetadata func() (k8sclient.Metadata, bool)) http.Handler {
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

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		body := struct {
			Services []string `json:"services"`
		}{Services: domainServiceNames(metadata)}
		if encErr := json.NewEncoder(w).Encode(body); encErr != nil {
			log.Printf("api: metrics: list_services: failed to encode response: %v", encErr)
		}
	})
}

// NewGetMetricsHandler returns an http.Handler serving
// GET /api/metrics/{service}: get_metrics(service_id). It resolves
// service_id against the same already-loaded Metadata NewListServicesHandler
// reads, 404s (AD-13, code "unknown_metrics_target") anything that isn't a
// domain service -- unknown, kind:datastore, or the control-plane itself,
// which has no Services[] entry at all -- with one check, no
// special-casing (spec's Always section), and otherwise issues exactly one
// metricsClient.Metrics call. A Prometheus query failure is rendered as a
// distinct 502 envelope (code "metrics_query_failed"), never conflated with
// the 404 "not a domain service" case.
//
// Known limitation (retrospective Finding A, epic-4-retro-2026-09-18.md):
// "orders" is a valid domain service_id here, but it has no domain HTTP
// handler (internal/metricsmw is never wired into cmd/orders/main.go,
// since it only consumes NATS) -- so its RED series never exist, and
// get_metrics("orders") always returns all six fields 0, forever. That is
// the identical wire shape used for "no traffic yet" on the other three
// services; nothing here distinguishes the two. See epic-4-context.md's
// Requirements & Constraints for the accepted rationale.
func NewGetMetricsHandler(getMetadata func() (k8sclient.Metadata, bool), metricsClient metricsQuerier) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serviceID, ok := resolveDomainService(w, r, getMetadata)
		if !ok {
			return
		}

		metrics, err := metricsClient.Metrics(r.Context(), serviceID)
		if err != nil {
			writeLifecycleError(w, k8sclient.NewMetricsQueryError(err.Error()))
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		if encErr := json.NewEncoder(w).Encode(metrics); encErr != nil {
			log.Printf("api: metrics: get_metrics: failed to encode response: %v", encErr)
		}
	})
}

// domainServiceNames returns metadata's declared domain service names, in
// declaration order -- never nil, so list_services() always renders as a
// JSON array ("[]", not "null") even for a topology with no domain
// services declared.
func domainServiceNames(metadata k8sclient.Metadata) []string {
	names := make([]string, 0, len(metadata.Services))
	for _, svc := range metadata.Services {
		if svc.IsDomainService() {
			names = append(names, svc.Name)
		}
	}
	return names
}

// isDomainService reports whether serviceID names a declared domain
// service. It's the one check NewGetMetricsHandler/NewGetResourceUsageHandler
// use to 404 an unknown id, a kind:datastore id, and the control-plane
// (which never appears in Services[] at all) alike -- an id that doesn't
// match any entry falls through the loop to false, exactly like one that
// matches a non-domain entry.
func isDomainService(metadata k8sclient.Metadata, serviceID string) bool {
	for _, svc := range metadata.Services {
		if svc.Name == serviceID {
			return svc.IsDomainService()
		}
	}
	return false
}

// resolveDomainService runs the method/ready/isDomainService preamble
// every /api/metrics/{service}* handler shares (GET-only, metadata-gated,
// domain-service-scoped), writing the appropriate response itself on any
// failure. Callers proceed with serviceID only when ok is true -- shared so
// NewGetMetricsHandler and NewGetResourceUsageHandler can't drift on this
// ordering as more handlers join this family.
func resolveDomainService(w http.ResponseWriter, r *http.Request, getMetadata func() (k8sclient.Metadata, bool)) (serviceID string, ok bool) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return "", false
	}

	metadata, ready := getMetadata()
	if !ready {
		http.Error(w, "metadata not yet loaded", http.StatusServiceUnavailable)
		return "", false
	}

	serviceID = r.PathValue("service")
	if !isDomainService(metadata, serviceID) {
		writeLifecycleError(w, k8sclient.NewUnknownMetricsTargetError(serviceID))
		return "", false
	}

	return serviceID, true
}
