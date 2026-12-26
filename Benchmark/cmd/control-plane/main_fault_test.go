package main

// Fault capability tests. Split out of what was previously one 1,486-line
// main_test.go; see main_lifecycle_test.go's doc comment for the split's
// rationale.

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cloudbench/internal/controlplane/faultinject"
	"cloudbench/internal/controlplane/k8sclient"
)

// offlineKubeconfig pins KUBECONFIG to a syntactically valid kubeconfig in
// this test's own temp directory, whose server is a closed loopback port.
//
// Four fault-route tests need k8sclient.LoadConfig to SUCCEED -- they assert
// a decision faultinject reaches before any pod Get (an unknown target's
// 404, or clear()/status()'s no-active-fault no-op) -- and each one's doc
// comment already says it makes no Kubernetes API network call. They took
// that config from the ambient environment until 2026-12-26, so they failed
// on any machine with no kubeconfig (502 fault_application_failed from the
// LoadConfig the wrapper does before delegating) and silently depended on a
// real cluster's config file otherwise.
//
// The server address is deliberately unreachable rather than a live or
// recorded one: these tests must not reach a cluster, and if a future change
// moved a pod Get ahead of the short-circuit the call would fail fast here
// instead of quietly succeeding against whatever cluster the developer
// happened to have. LoadConfig parses files only and
// kubernetes.NewForConfig contacts nothing, so no connection to port 1 is
// ever attempted on these paths.
//
// It does NOT relax any assertion: each test still asserts the same status
// and the same response shape that only the real faultinject wiring
// produces.
func offlineKubeconfig(t *testing.T) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kubeconfig")
	const cfg = `apiVersion: v1
kind: Config
clusters:
- name: offline
  cluster:
    server: https://127.0.0.1:1
contexts:
- name: offline
  context:
    cluster: offline
    namespace: cloudbench
    user: offline
current-context: offline
users:
- name: offline
  user:
    token: offline-test-token
`
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatalf("write offline kubeconfig: %v", err)
	}
	t.Setenv("KUBECONFIG", path)
}

// TestRunServeWith_FaultInjectRouteReachesRealFaultinjectWiring covers
// Story 6.1's route registration end-to-end at the real mux, mirroring the
// epic-4-retro's Finding C pattern (also applied by
// TestRunServeWith_MetricsAndResourceUsageRoutesReachDistinctHandlers
// above): it asserts a response shape only the real faultinject wiring
// could produce. The test PINS a missing kubeconfig rather than assuming
// the host has no cluster -- it asserted the latter until 2026-12-26 and
// failed on any machine with a reachable context (a kind cluster in
// ~/.kube/config was enough) -- so faultinject.Inject's own
// k8sclient.LoadConfig("") call fails immediately, proving the route
// reaches the real faultinject
// package (wrapped as AD-13's 502 fault_application_failed, per Inject's
// own doc comment) rather than a stub that would otherwise report a
// different failure shape (or succeed with no cluster at all).
func TestRunServeWith_FaultInjectRouteReachesRealFaultinjectWiring(t *testing.T) {
	// Pin a missing kubeconfig so Inject fails on config load the same way on
	// a machine that has a reachable cluster in ~/.kube/config -- the same
	// isolation TestRunServeWith_MetricsAndResourceUsageRoutesReachDistinctHandlers
	// applies, and for the same reason. t.Setenv also bars t.Parallel, which
	// this test does not use.
	t.Setenv("KUBECONFIG", filepath.Join(t.TempDir(), "missing"))

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}

	want := k8sclient.Metadata{
		Services: []k8sclient.ServiceEntry{
			{Name: "catalog", SLO: &k8sclient.SLO{LatencyP99Ms: 150, ErrorRateMax: 0.01}, Resources: &k8sclient.Resources{CPUMillicores: 250, MemoryMiB: 128}},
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

	injectURL := "http://" + ln.Addr().String() + "/api/fault/inject"

	var resp *http.Response
	deadline := time.Now().Add(5 * time.Second)
	for {
		var postErr error
		resp, postErr = http.Post(injectURL, "application/json", strings.NewReader(`{"target":"catalog","fault_type":"latency"}`))
		if postErr == nil && resp.StatusCode != http.StatusServiceUnavailable {
			break
		}
		if postErr == nil {
			resp.Body.Close()
		}
		if time.Now().After(deadline) {
			t.Fatalf("POST /api/fault/inject never left 503/failed within 5s of polling: %v", postErr)
		}
		time.Sleep(10 * time.Millisecond)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d (KUBECONFIG is pinned to a missing file, so Inject must fail on config load)", resp.StatusCode, http.StatusBadGateway)
	}
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Error.Code != "fault_application_failed" {
		t.Fatalf("Error.Code = %q, want %q -- a different code would mean the route isn't reaching the real faultinject.Inject wiring", body.Error.Code, "fault_application_failed")
	}

	_ = ln.Close()
	<-done
}

// TestRunServeWith_FaultInjectRouteRejectsUnknownTarget covers the I/O
// Matrix's "unknown/non-domain target" row through the real mux -- this
// check happens entirely inside faultinject.InjectWith, before any
// kubeconfig/cluster call, so (unlike the happy-path test above) it
// succeeds deterministically even with no live cluster configured.
func TestRunServeWith_FaultInjectRouteRejectsUnknownTarget(t *testing.T) {
	// An unknown target is a 404 decided inside InjectWith before any pod
	// Get, but the Inject wrapper loads the kubeconfig first, so this needs a
	// loadable config to reach the check at all.
	offlineKubeconfig(t)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}

	want := k8sclient.Metadata{
		Services: []k8sclient.ServiceEntry{
			{Name: "catalog", SLO: &k8sclient.SLO{LatencyP99Ms: 150, ErrorRateMax: 0.01}, Resources: &k8sclient.Resources{CPUMillicores: 250, MemoryMiB: 128}},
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

	injectURL := "http://" + ln.Addr().String() + "/api/fault/inject"

	var resp *http.Response
	deadline := time.Now().Add(5 * time.Second)
	for {
		var postErr error
		resp, postErr = http.Post(injectURL, "application/json", strings.NewReader(`{"target":"postgres-catalog","fault_type":"latency"}`))
		if postErr == nil && resp.StatusCode != http.StatusServiceUnavailable {
			break
		}
		if postErr == nil {
			resp.Body.Close()
		}
		if time.Now().After(deadline) {
			t.Fatalf("POST /api/fault/inject never left 503 within 5s of polling: %v", postErr)
		}
		time.Sleep(10 * time.Millisecond)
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
	if body.Error.Code != "unknown_fault_target" {
		t.Fatalf("Error.Code = %q, want %q", body.Error.Code, "unknown_fault_target")
	}

	_ = ln.Close()
	<-done
}

// TestRunServeWith_FaultClearRouteReachesRealFaultinjectWiring covers Story
// 6.2's route registration end-to-end at the real mux. Unlike
// TestRunServeWith_FaultInjectRouteReachesRealFaultinjectWiring (which
// forces a 502 to prove it reached the real package -- InjectWith always
// makes a network call), clear() against a target with no active fault
// recorded is a no-op success by design (the spec's I/O Matrix) and never
// touches the cluster at all -- so there is no live-cluster-dependent
// failure to force here. Instead, this asserts the exact 200 response
// shape (target echoed back, status:cleared) only the real
// faultinject.ClearWith produces, reached via a real domain-service target
// name resolved from the real, already-loaded Metadata (proving
// isDomainServiceTarget's own real check ran, not a stub that always
// succeeds).
func TestRunServeWith_FaultClearRouteReachesRealFaultinjectWiring(t *testing.T) {
	// clear() with no active fault recorded is a no-op success that touches
	// no pod, but the Clear wrapper loads the kubeconfig before delegating.
	offlineKubeconfig(t)

	// This test asserts the real no-active-fault no-op response shape for
	// "catalog" -- reset first so it never implicitly depends on no other
	// test in this same binary having left "catalog" recorded (mirrors
	// every test in faultinject_test.go's own resetActiveFaults(t) call).
	faultinject.ResetActiveFaultsForTest()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}

	want := k8sclient.Metadata{
		Services: []k8sclient.ServiceEntry{
			{Name: "catalog", SLO: &k8sclient.SLO{LatencyP99Ms: 150, ErrorRateMax: 0.01}, Resources: &k8sclient.Resources{CPUMillicores: 250, MemoryMiB: 128}},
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

	clearURL := "http://" + ln.Addr().String() + "/api/fault/clear"

	var resp *http.Response
	deadline := time.Now().Add(5 * time.Second)
	for {
		var postErr error
		resp, postErr = http.Post(clearURL, "application/json", strings.NewReader(`{"target":"catalog"}`))
		if postErr == nil && resp.StatusCode != http.StatusServiceUnavailable {
			break
		}
		if postErr == nil {
			resp.Body.Close()
		}
		if time.Now().After(deadline) {
			t.Fatalf("POST /api/fault/clear never left 503/failed within 5s of polling: %v", postErr)
		}
		time.Sleep(10 * time.Millisecond)
	}
	defer resp.Body.Close()

	var body struct {
		Target string `json:"target"`
		Status string `json:"status"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v (status = %d)", err, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d, body = %+v", resp.StatusCode, http.StatusOK, body)
	}
	if body.Target != "catalog" || body.Status != "cleared" {
		t.Fatalf("response = %+v, want {Target:catalog Status:cleared} -- a different shape would mean the route isn't reaching the real faultinject.Clear wiring", body)
	}

	_ = ln.Close()
	<-done
}

// TestRunServeWith_FaultClearRouteRejectsUnknownTarget covers the I/O
// Matrix's "unknown/non-domain target" row through the real mux for
// clear() -- mirrors TestRunServeWith_FaultInjectRouteRejectsUnknownTarget:
// this check happens entirely inside faultinject.ClearWith, before any
// kubeconfig/cluster call, so it succeeds deterministically even with no
// live cluster configured.
func TestRunServeWith_FaultClearRouteRejectsUnknownTarget(t *testing.T) {
	// Same as the inject unknown-target case: the 404 is decided before any
	// pod Get, behind a wrapper that loads the kubeconfig first.
	offlineKubeconfig(t)

	faultinject.ResetActiveFaultsForTest()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}

	want := k8sclient.Metadata{
		Services: []k8sclient.ServiceEntry{
			{Name: "catalog", SLO: &k8sclient.SLO{LatencyP99Ms: 150, ErrorRateMax: 0.01}, Resources: &k8sclient.Resources{CPUMillicores: 250, MemoryMiB: 128}},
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

	clearURL := "http://" + ln.Addr().String() + "/api/fault/clear"

	var resp *http.Response
	deadline := time.Now().Add(5 * time.Second)
	for {
		var postErr error
		resp, postErr = http.Post(clearURL, "application/json", strings.NewReader(`{"target":"postgres-catalog"}`))
		if postErr == nil && resp.StatusCode != http.StatusServiceUnavailable {
			break
		}
		if postErr == nil {
			resp.Body.Close()
		}
		if time.Now().After(deadline) {
			t.Fatalf("POST /api/fault/clear never left 503 within 5s of polling: %v", postErr)
		}
		time.Sleep(10 * time.Millisecond)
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
	if body.Error.Code != "unknown_fault_target" {
		t.Fatalf("Error.Code = %q, want %q", body.Error.Code, "unknown_fault_target")
	}

	_ = ln.Close()
	<-done
}

// TestRunServeWith_FaultStatusRouteReachesRealFaultinjectWiring covers Story
// 6.3's route registration end-to-end at the real mux, mirroring
// TestRunServeWith_FaultClearRouteReachesRealFaultinjectWiring's own shape:
// status() against a target with no active fault recorded is a no-op
// success by design (the spec's I/O Matrix) and never makes a Kubernetes
// API network call (LoadConfig is a local, non-network read; StatusWith's
// own no-active-fault short-circuit returns before any pod Get), so there
// is no live-cluster-dependent failure to force here. Instead, this asserts
// the exact 200 response shape (target echoed back, fault_type "",
// pod_names []) only the real faultinject.StatusWith produces, reached via
// a real domain-service target name resolved from the real, already-loaded
// Metadata (proving isDomainService's own real check ran, not a stub that
// always succeeds).
func TestRunServeWith_FaultStatusRouteReachesRealFaultinjectWiring(t *testing.T) {
	// status() with no active fault recorded short-circuits before any pod
	// Get, but the Status wrapper loads the kubeconfig before delegating.
	offlineKubeconfig(t)

	// This test asserts the real no-active-fault response shape for
	// "catalog" -- reset first so it never implicitly depends on no other
	// test in this same binary having left "catalog" recorded (mirrors
	// TestRunServeWith_FaultClearRouteReachesRealFaultinjectWiring's own
	// reset).
	faultinject.ResetActiveFaultsForTest()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}

	want := k8sclient.Metadata{
		Services: []k8sclient.ServiceEntry{
			{Name: "catalog", SLO: &k8sclient.SLO{LatencyP99Ms: 150, ErrorRateMax: 0.01}, Resources: &k8sclient.Resources{CPUMillicores: 250, MemoryMiB: 128}},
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

	statusURL := "http://" + ln.Addr().String() + "/api/fault/catalog/status"

	var resp *http.Response
	deadline := time.Now().Add(5 * time.Second)
	for {
		var getErr error
		resp, getErr = http.Get(statusURL)
		if getErr == nil && resp.StatusCode != http.StatusServiceUnavailable {
			break
		}
		if getErr == nil {
			resp.Body.Close()
		}
		if time.Now().After(deadline) {
			t.Fatalf("GET /api/fault/catalog/status never left 503/failed within 5s of polling: %v", getErr)
		}
		time.Sleep(10 * time.Millisecond)
	}
	defer resp.Body.Close()

	rawBody, _ := io.ReadAll(resp.Body)
	var body struct {
		Target    string   `json:"target"`
		FaultType string   `json:"fault_type"`
		PodNames  []string `json:"pod_names"`
	}
	if err := json.Unmarshal(rawBody, &body); err != nil {
		t.Fatalf("decode response: %v (status = %d, body = %s)", err, resp.StatusCode, rawBody)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d, body = %s", resp.StatusCode, http.StatusOK, rawBody)
	}
	if body.Target != "catalog" || body.FaultType != "" || len(body.PodNames) != 0 {
		t.Fatalf("response = %+v, want {Target:catalog FaultType:\"\" PodNames:[]} -- a different shape would mean the route isn't reaching the real faultinject.Status wiring", body)
	}
	if strings.Contains(string(rawBody), `"pod_names":null`) {
		t.Fatalf("response body = %s, want pod_names to render as [] not null", rawBody)
	}

	_ = ln.Close()
	<-done
}

// TestRunServeWith_FaultStatusRouteRejectsUnknownTarget covers the I/O
// Matrix's "unknown/non-domain target" row through the real mux for
// status() -- mirrors TestRunServeWith_FaultClearRouteRejectsUnknownTarget:
// this check happens entirely inside the handler's own isDomainService
// call, before any kubeconfig/cluster call, so it succeeds deterministically
// even with no live cluster configured.
func TestRunServeWith_FaultStatusRouteRejectsUnknownTarget(t *testing.T) {
	faultinject.ResetActiveFaultsForTest()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}

	want := k8sclient.Metadata{
		Services: []k8sclient.ServiceEntry{
			{Name: "catalog", SLO: &k8sclient.SLO{LatencyP99Ms: 150, ErrorRateMax: 0.01}, Resources: &k8sclient.Resources{CPUMillicores: 250, MemoryMiB: 128}},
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

	statusURL := "http://" + ln.Addr().String() + "/api/fault/postgres-catalog/status"

	var resp *http.Response
	deadline := time.Now().Add(5 * time.Second)
	for {
		var getErr error
		resp, getErr = http.Get(statusURL)
		if getErr == nil && resp.StatusCode != http.StatusServiceUnavailable {
			break
		}
		if getErr == nil {
			resp.Body.Close()
		}
		if time.Now().After(deadline) {
			t.Fatalf("GET /api/fault/postgres-catalog/status never left 503 within 5s of polling: %v", getErr)
		}
		time.Sleep(10 * time.Millisecond)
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
	if body.Error.Code != "unknown_fault_target" {
		t.Fatalf("Error.Code = %q, want %q", body.Error.Code, "unknown_fault_target")
	}

	_ = ln.Close()
	<-done
}
