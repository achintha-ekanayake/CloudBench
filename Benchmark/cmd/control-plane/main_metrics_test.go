package main

// Metrics capability tests. Split out of what was previously one
// 1,486-line main_test.go; see main_lifecycle_test.go's doc comment for
// the split's rationale.

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"cloudbench/internal/controlplane/k8sclient"
)

// TestRunServeWith_ResourceUsageRouteReturns404ForUnknownService covers
// Story 4.3's route registration end-to-end at the real mux: GET
// /api/metrics/{service}/resources is wired up and reachable (a 3-segment
// pattern that must not collide with GET /api/metrics/{service}'s own
// 2-segment wildcard, per runServeWith's own routing comment), rendering
// AD-13's 404 (unknown_metrics_target) for a service_id that isn't a
// domain service -- exercised without a live/configured cluster, since
// that 404 check short-circuits before k8sclient.GetResourceUsage is ever
// called.
func TestRunServeWith_ResourceUsageRouteReturns404ForUnknownService(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}

	want := k8sclient.Metadata{
		Services: []k8sclient.ServiceEntry{
			{Name: "frontend", SLO: &k8sclient.SLO{LatencyP99Ms: 200, ErrorRateMax: 0.01}, Resources: &k8sclient.Resources{CPUMillicores: 250, MemoryMiB: 128}},
		},
		Dependencies: []k8sclient.DependencyEdge{},
	}
	loadMetadata := func(ctx context.Context) (k8sclient.Metadata, error) {
		return want, nil
	}

	done := make(chan error, 1)
	go func() {
		done <- runServeWith(ln, loadMetadata, "http://prometheus.test:9090", "http://frontend.test:8080")
	}()

	var resp *http.Response
	deadline := time.Now().Add(5 * time.Second)
	for {
		var getErr error
		resp, getErr = http.Get("http://" + ln.Addr().String() + "/api/metrics/postgres-catalog/resources")
		if getErr != nil {
			t.Fatalf("GET /api/metrics/postgres-catalog/resources: %v", getErr)
		}
		if resp.StatusCode != http.StatusServiceUnavailable {
			break
		}
		resp.Body.Close()
		if time.Now().After(deadline) {
			t.Fatal("GET /api/metrics/postgres-catalog/resources never left 503 within 5s of polling")
		}
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusNotFound)
	}
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Error.Code != "unknown_metrics_target" {
		t.Fatalf("Error.Code = %q, want %q", body.Error.Code, "unknown_metrics_target")
	}

	_ = ln.Close()
	<-done
}

// TestRunServeWith_MetricsAndResourceUsageRoutesReachDistinctHandlers
// covers retrospective Finding C (epic-4-retro-2026-09-18.md):
// TestRunServeWith_ResourceUsageRouteReturns404ForUnknownService is the
// only test exercising GET /api/metrics/{service}/resources through the
// real mux, but it uses an *unknown* service_id -- both
// api.NewGetMetricsHandler and api.NewGetResourceUsageHandler render the
// byte-identical 404 for that case, so it would pass identically even if
// the two mux.Handle registrations in runServeWith were swapped. This test
// uses a *recognized* service_id for both routes and forces each
// registered handler's own distinct query failure (no live Prometheus, no
// live cluster/kubeconfig, in this test environment) to assert a
// response only the intended handler could produce: "metrics_query_failed"
// for /api/metrics/{service}, "resource_usage_query_failed" for
// /api/metrics/{service}/resources. A swap of the two registrations would
// fail this test.
func TestRunServeWith_MetricsAndResourceUsageRoutesReachDistinctHandlers(t *testing.T) {
	// Pin a missing kubeconfig so the resource-usage route fails the same way
	// on a machine that has a reachable cluster in ~/.kube/config.
	t.Setenv("KUBECONFIG", filepath.Join(t.TempDir(), "missing"))

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}

	want := k8sclient.Metadata{
		Services: []k8sclient.ServiceEntry{
			{Name: "frontend", SLO: &k8sclient.SLO{LatencyP99Ms: 200, ErrorRateMax: 0.01}, Resources: &k8sclient.Resources{CPUMillicores: 250, MemoryMiB: 128}},
		},
		Dependencies: []k8sclient.DependencyEdge{},
	}
	loadMetadata := func(ctx context.Context) (k8sclient.Metadata, error) {
		return want, nil
	}

	done := make(chan error, 1)
	go func() {
		done <- runServeWith(ln, loadMetadata, "http://prometheus.test:9090", "http://frontend.test:8080")
	}()

	waitReady := func(url string) *http.Response {
		var resp *http.Response
		deadline := time.Now().Add(15 * time.Second)
		for {
			var getErr error
			resp, getErr = http.Get(url)
			if getErr != nil {
				t.Fatalf("GET %s: %v", url, getErr)
			}
			if resp.StatusCode != http.StatusServiceUnavailable {
				return resp
			}
			resp.Body.Close()
			if time.Now().After(deadline) {
				t.Fatalf("GET %s never left 503 within 15s of polling", url)
			}
		}
	}

	errorCode := func(resp *http.Response) string {
		defer resp.Body.Close()
		var body struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		return body.Error.Code
	}

	metricsResp := waitReady("http://" + ln.Addr().String() + "/api/metrics/frontend")
	if metricsResp.StatusCode != http.StatusBadGateway {
		t.Fatalf("GET /api/metrics/frontend status = %d, want %d (unreachable Prometheus)", metricsResp.StatusCode, http.StatusBadGateway)
	}
	if code := errorCode(metricsResp); code != "metrics_query_failed" {
		t.Fatalf("GET /api/metrics/frontend Error.Code = %q, want %q -- got a resource-usage-shaped error, which would mean the two routes' handlers are swapped", code, "metrics_query_failed")
	}

	resourcesResp := waitReady("http://" + ln.Addr().String() + "/api/metrics/frontend/resources")
	if resourcesResp.StatusCode != http.StatusBadGateway {
		t.Fatalf("GET /api/metrics/frontend/resources status = %d, want %d (no live cluster/kubeconfig)", resourcesResp.StatusCode, http.StatusBadGateway)
	}
	if code := errorCode(resourcesResp); code != "resource_usage_query_failed" {
		t.Fatalf("GET /api/metrics/frontend/resources Error.Code = %q, want %q -- got a metrics-shaped error, which would mean the two routes' handlers are swapped", code, "resource_usage_query_failed")
	}

	_ = ln.Close()
	<-done
}

// TestRunServeWith_InvalidPrometheusAddrPreventsServe covers runServeWith's
// doc comment claim that a malformed prometheusAddr (metricsquery.NewClient/
// url.Parse failing) is reported as a startup configuration error -- the
// listener closed and an error returned before Serve is ever started --
// mirroring TestRunServeWith_MetadataLoadFailurePreventsServe's own shape,
// just with the failure moved to metricsquery.NewClient instead of
// loadMetadata. loadMetadata here would hang on signal.NotifyContext if
// runServeWith incorrectly reached it, so this also proves the check
// happens first.
func TestRunServeWith_InvalidPrometheusAddrPreventsServe(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}
	loadMetadata := func(ctx context.Context) (k8sclient.Metadata, error) {
		t.Fatal("loadMetadata called despite an invalid --prometheus-addr, want runServeWith to fail before it")
		return k8sclient.Metadata{}, nil
	}

	// A control character in the host is rejected by net/url.Parse itself
	// (net/url: invalid control character in URL), which is what
	// metricsquery.NewClient (api.NewClient) calls internally.
	err = runServeWith(ln, loadMetadata, "http://\x7f:9090", "http://frontend.test:8080")
	if err == nil {
		t.Fatal("runServeWith() error = nil, want an error for a malformed --prometheus-addr")
	}

	if _, dialErr := net.Dial("tcp", ln.Addr().String()); dialErr == nil {
		t.Fatal("dial to listener succeeded after runServeWith() returned an error, want the listener closed")
	}
}

// TestRunServeWith_InvalidFrontendAddrPreventsServe mirrors
// TestRunServeWith_InvalidPrometheusAddrPreventsServe's exact technique,
// just with the failure moved to workloadgen.New instead of
// metricsquery.NewClient: a malformed frontendAddr must be reported as a
// startup configuration error -- the listener closed and an error
// returned before Serve is ever started -- with loadMetadata never
// reached (it would hang on signal.NotifyContext if runServeWith
// incorrectly got that far), proving the check happens first.
func TestRunServeWith_InvalidFrontendAddrPreventsServe(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}
	loadMetadata := func(ctx context.Context) (k8sclient.Metadata, error) {
		t.Fatal("loadMetadata called despite an invalid --frontend-addr, want runServeWith to fail before it")
		return k8sclient.Metadata{}, nil
	}

	// A control character in the host is rejected by net/url.Parse itself
	// (net/url: invalid control character in URL), which is what
	// workloadgen.New calls internally.
	err = runServeWith(ln, loadMetadata, "http://prometheus.test:9090", "http://\x7f:8080")
	if err == nil {
		t.Fatal("runServeWith() error = nil, want an error for a malformed --frontend-addr")
	}

	if _, dialErr := net.Dial("tcp", ln.Addr().String()); dialErr == nil {
		t.Fatal("dial to listener succeeded after runServeWith() returned an error, want the listener closed")
	}
}

// TestRunServeWith_MetricsServicesRouteWinsOverWildcard covers the routing
// precedence runServeWith's own comment above the mux.Handle calls
// describes: that the literal "/api/metrics/services" pattern really does
// win over the wildcard "/api/metrics/{service}" pattern at the real
// net/http.ServeMux runServeWith builds -- not just in the two handlers'
// own isolated unit tests (internal/controlplane/api/metrics_test.go),
// which never exercise the mux itself. Mirrors
// TestRunServeWith_ServesLoadedMetadata's pattern of issuing a real HTTP
// request against the bound listener.
func TestRunServeWith_MetricsServicesRouteWinsOverWildcard(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}

	want := k8sclient.Metadata{
		Services: []k8sclient.ServiceEntry{
			{Name: "frontend", SLO: &k8sclient.SLO{LatencyP99Ms: 200, ErrorRateMax: 0.01}, Resources: &k8sclient.Resources{CPUMillicores: 250, MemoryMiB: 128}},
		},
		Dependencies: []k8sclient.DependencyEdge{},
	}
	loadMetadata := func(ctx context.Context) (k8sclient.Metadata, error) {
		return want, nil
	}

	done := make(chan error, 1)
	go func() {
		done <- runServeWith(ln, loadMetadata, "http://prometheus.test:9090", "http://frontend.test:8080")
	}()

	// Poll the same way TestRunServeWith_ServesLoadedMetadata does: Serve
	// starts accepting concurrently with the (here, instantaneous) fake
	// load/validate/store, so an early request can legitimately see 503
	// before the metadata store lands.
	var resp *http.Response
	deadline := time.Now().Add(5 * time.Second)
	for {
		var getErr error
		resp, getErr = http.Get("http://" + ln.Addr().String() + "/api/metrics/services")
		if getErr != nil {
			t.Fatalf("GET /api/metrics/services: %v", getErr)
		}
		if resp.StatusCode == http.StatusOK {
			break
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("GET /api/metrics/services status = %d, want %d (not ready) or %d (ready)", resp.StatusCode, http.StatusServiceUnavailable, http.StatusOK)
		}
		if time.Now().After(deadline) {
			t.Fatal("GET /api/metrics/services never reached 200 within 5s of polling")
		}
	}
	defer resp.Body.Close()

	var body struct {
		Services []string `json:"services"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v (want the services list, not get_metrics(\"services\")'s shape or a 404)", err)
	}
	if len(body.Services) != 1 || body.Services[0] != "frontend" {
		t.Fatalf("services = %v, want [\"frontend\"] -- proves the literal /api/metrics/services pattern won over the /api/metrics/{service} wildcard at the real mux", body.Services)
	}

	_ = ln.Close()
	<-done
}
