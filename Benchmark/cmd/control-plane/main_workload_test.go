package main

// Workload capability tests. Split out of what was previously one
// 1,486-line main_test.go; see main_lifecycle_test.go's doc comment for
// the split's rationale.

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cloudbench/internal/controlplane/k8sclient"
)

// TestRunServeWith_WorkloadRoutesReachDistinctHandlersAndDriveOneGenerator
// covers Story 5.1's route registration end-to-end at the real mux,
// mirroring the epic-4-retro's Finding C pattern (also applied above by
// TestRunServeWith_MetricsAndResourceUsageRoutesReachDistinctHandlers):
// it asserts a response/state transition only the intended handler could
// produce, not just a 200. GET /api/workload/status must report stopped
// before any start, POST /api/workload/start must flip it to running and
// actually drive the one workloadgen.Generator runServeWith constructs --
// proven by a real fake-frontend httptest.Server actually receiving a
// POST /orders request, not just the literal string a handler could
// return on its own -- and POST /api/workload/stop must flip it back,
// with the fake frontend receiving no further requests afterward.
func TestRunServeWith_WorkloadRoutesReachDistinctHandlersAndDriveOneGenerator(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}

	var ordersReceived atomic.Int64
	fakeFrontend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/orders" {
			ordersReceived.Add(1)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer fakeFrontend.Close()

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
	go func() { done <- runServeWith(ln, loadMetadata, "http://prometheus.test:9090", fakeFrontend.URL) }()

	statusURL := "http://" + ln.Addr().String() + "/api/workload/status"
	startURL := "http://" + ln.Addr().String() + "/api/workload/start"
	stopURL := "http://" + ln.Addr().String() + "/api/workload/stop"

	decodeState := func(resp *http.Response) string {
		defer resp.Body.Close()
		var body struct {
			State string `json:"state"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		return body.State
	}

	// Poll GET /api/workload/status until Serve is actually up (mirrors
	// TestRunServeWith_ServesLoadedMetadata's own polling pattern) -- this
	// route needs no metadata, so it never returns 503, only a connection
	// error before Serve's accept loop is running.
	var statusResp *http.Response
	deadline := time.Now().Add(5 * time.Second)
	for {
		var getErr error
		statusResp, getErr = http.Get(statusURL)
		if getErr == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("GET /api/workload/status never succeeded within 5s of polling: %v", getErr)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if statusResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/workload/status status = %d, want %d", statusResp.StatusCode, http.StatusOK)
	}
	if got := decodeState(statusResp); got != "stopped" {
		t.Fatalf("GET /api/workload/status state = %q, want %q before any start", got, "stopped")
	}

	startResp, err := http.Post(startURL, "", nil)
	if err != nil {
		t.Fatalf("POST /api/workload/start: %v", err)
	}
	if startResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/workload/start status = %d, want %d", startResp.StatusCode, http.StatusOK)
	}
	if got := decodeState(startResp); got != "running" {
		t.Fatalf("POST /api/workload/start state = %q, want %q", got, "running")
	}

	// Proves runServeWith wired the real Generator (constructed against
	// fakeFrontend.URL) into these routes, not a fake/no-op: only the
	// actual generator issuing requests can make this counter move.
	deadline = time.Now().Add(5 * time.Second)
	for ordersReceived.Load() < 1 {
		if time.Now().After(deadline) {
			t.Fatal("fake frontend received no POST /orders within 5s of starting the workload, want the real generator to be driving it")
		}
		time.Sleep(10 * time.Millisecond)
	}

	statusResp2, err := http.Get(statusURL)
	if err != nil {
		t.Fatalf("GET /api/workload/status: %v", err)
	}
	if got := decodeState(statusResp2); got != "running" {
		t.Fatalf("GET /api/workload/status state = %q, want %q while the generator is running", got, "running")
	}

	stopResp, err := http.Post(stopURL, "", nil)
	if err != nil {
		t.Fatalf("POST /api/workload/stop: %v", err)
	}
	if stopResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/workload/stop status = %d, want %d", stopResp.StatusCode, http.StatusOK)
	}
	if got := decodeState(stopResp); got != "stopped" {
		t.Fatalf("POST /api/workload/stop state = %q, want %q", got, "stopped")
	}

	afterStop := ordersReceived.Load()
	time.Sleep(200 * time.Millisecond)
	if got := ordersReceived.Load(); got != afterStop {
		t.Fatalf("fake frontend kept receiving requests after stop (%d -> %d), want request generation to have ceased", afterStop, got)
	}

	statusResp3, err := http.Get(statusURL)
	if err != nil {
		t.Fatalf("GET /api/workload/status: %v", err)
	}
	if got := decodeState(statusResp3); got != "stopped" {
		t.Fatalf("GET /api/workload/status state = %q, want %q after stop", got, "stopped")
	}

	_ = ln.Close()
	<-done
}

// TestRunServeWith_SetRateRouteStoppedReturns400 covers Story 5.2's route
// registration end-to-end at the real mux: POST /api/workload/rate is
// wired up and reachable, rendering AD-13's 400 envelope (code
// workload_not_running) when called while the real Generator is still
// stopped -- proving the route is wired to the real Generator's own
// SetRate, not a stub that would otherwise report a different failure
// (or succeed).
func TestRunServeWith_SetRateRouteStoppedReturns400(t *testing.T) {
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

	rateURL := "http://" + ln.Addr().String() + "/api/workload/rate"

	var resp *http.Response
	deadline := time.Now().Add(5 * time.Second)
	for {
		var postErr error
		resp, postErr = http.Post(rateURL, "application/json", strings.NewReader(`{"rate":50}`))
		if postErr == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("POST /api/workload/rate never succeeded within 5s of polling: %v", postErr)
		}
		time.Sleep(10 * time.Millisecond)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusBadRequest)
	}
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Error.Code != "workload_not_running" {
		t.Fatalf("Error.Code = %q, want %q", body.Error.Code, "workload_not_running")
	}

	_ = ln.Close()
	<-done
}

// TestRunServeWith_SetRateRouteRunningChangesRequestFrequency covers
// Story 5.2's route registration end-to-end at the real mux for the
// success path: starting the real Generator against a fake frontend, then
// POSTing a fast rate to /api/workload/rate, must measurably speed up the
// rate the fake frontend receives POST /orders requests at -- proving the
// route actually reaches the real Generator's SetRate and mutates its
// live tick interval, not just a handler that returns 200 without effect.
func TestRunServeWith_SetRateRouteRunningChangesRequestFrequency(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}

	var ordersReceived atomic.Int64
	fakeFrontend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/orders" {
			ordersReceived.Add(1)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer fakeFrontend.Close()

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
	go func() { done <- runServeWith(ln, loadMetadata, "http://prometheus.test:9090", fakeFrontend.URL) }()

	startURL := "http://" + ln.Addr().String() + "/api/workload/start"
	rateURL := "http://" + ln.Addr().String() + "/api/workload/rate"

	var startResp *http.Response
	deadline := time.Now().Add(5 * time.Second)
	for {
		var postErr error
		startResp, postErr = http.Post(startURL, "", nil)
		if postErr == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("POST /api/workload/start never succeeded within 5s of polling: %v", postErr)
		}
		time.Sleep(10 * time.Millisecond)
	}
	startResp.Body.Close()
	if startResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/workload/start status = %d, want %d", startResp.StatusCode, http.StatusOK)
	}

	// defaultRate (1 request/second) means very little would arrive in a
	// short window before the rate change -- this only needs to observe
	// the *after* count climbing quickly, not measure the *before* count
	// precisely.
	before := ordersReceived.Load()

	rateResp, err := http.Post(rateURL, "application/json", strings.NewReader(`{"rate":100}`))
	if err != nil {
		t.Fatalf("POST /api/workload/rate: %v", err)
	}
	defer rateResp.Body.Close()
	if rateResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/workload/rate status = %d, want %d, body = ?", rateResp.StatusCode, http.StatusOK)
	}
	var rateBody struct {
		State string  `json:"state"`
		Rate  float64 `json:"rate"`
	}
	if err := json.NewDecoder(rateResp.Body).Decode(&rateBody); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if rateBody.State != "running" || rateBody.Rate != 100 {
		t.Fatalf("response = %+v, want state=running rate=100", rateBody)
	}

	// At 100 req/s, well over 10 requests should arrive within 2 seconds
	// if the real generator's interval genuinely changed; at the original
	// 1 req/s it would take >10s to reach that count.
	deadline = time.Now().Add(2 * time.Second)
	for ordersReceived.Load() < before+10 {
		if time.Now().After(deadline) {
			t.Fatalf("fake frontend received only %d requests within 2s of a 100req/s SetRate, want the tick interval to have genuinely sped up", ordersReceived.Load()-before)
		}
		time.Sleep(10 * time.Millisecond)
	}

	stopResp, err := http.Post("http://"+ln.Addr().String()+"/api/workload/stop", "", nil)
	if err != nil {
		t.Fatalf("POST /api/workload/stop: %v", err)
	}
	stopResp.Body.Close()

	_ = ln.Close()
	<-done
}
