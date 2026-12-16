package main

// Metadata capability tests, plus the two generic runServe-level dispatch
// tests (flag parsing / listener binding, not tied to any one capability)
// -- kept here since Metadata is the first capability runServeWith wires
// up. Split out of what was previously one 1,486-line main_test.go; see
// main_lifecycle_test.go's doc comment for the split's rationale.

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"cloudbench/internal/controlplane/k8sclient"
)

// The serve loop's own graceful-shutdown and fail-fast behavior is tested
// once, at its source, in internal/httpserver -- see
// TestServe_ShutsDownGracefullyOnContextCancel and
// TestServe_ReturnsPromptlyWhenServerFailsBeforeContextCancelled there.
// runServe's own responsibility (flag parsing, binding the listener) is
// covered by the two tests below.

func TestRunServe_RejectsTrailingArgs(t *testing.T) {
	err := runServe([]string{"--addr", ":0", "unexpected"})
	if err == nil {
		t.Fatal(`runServe(["--addr", ":0", "unexpected"]) error = nil, want an error for the trailing argument`)
	}
}

func TestRunServe_InvalidAddr(t *testing.T) {
	err := runServe([]string{"--addr", "not-a-valid-addr"})
	if err == nil {
		t.Fatal(`runServe(["--addr", "not-a-valid-addr"]) error = nil, want a listen error`)
	}
}

// TestRunServeWith_MetadataLoadFailurePreventsServe covers Story 3.2's
// fail-fast startup requirement: a loadMetadata failure (the Metadata
// ConfigMap missing or unparsable, per k8sclient.LoadMetadata) must make
// runServeWith return an error immediately, without ever reaching
// httpserver.Serve -- if it had, this test would hang waiting on
// signal.NotifyContext instead of returning. loadMetadata is a fake here
// (rather than the real k8sclient.LoadConfig/LoadMetadata composition
// loadServeMetadata wires up) so this needs no live/configured cluster.
func TestRunServeWith_MetadataLoadFailurePreventsServe(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}
	wantErr := errors.New("configmap %q not found")
	loadMetadata := func(ctx context.Context) (k8sclient.Metadata, error) {
		return k8sclient.Metadata{}, wantErr
	}

	err = runServeWith(ln, loadMetadata, "http://prometheus.test:9090", "http://frontend.test:8080")
	if err == nil {
		t.Fatal("runServeWith() error = nil, want an error when loadMetadata fails")
	}
	if !errors.Is(err, wantErr) {
		t.Fatalf("error = %v, want it to wrap %v", err, wantErr)
	}

	if _, dialErr := net.Dial("tcp", ln.Addr().String()); dialErr == nil {
		t.Fatal("dial to listener succeeded after runServeWith() returned an error, want the listener closed")
	}
}

// TestRunServeWith_ValidateFailurePreventsServe covers Story 3.3's
// fail-fast requirement: a loaded Metadata that fails Metadata.Validate()
// (AD-22) must make runServeWith return an error immediately, without ever
// reaching httpserver.Serve -- mirroring
// TestRunServeWith_MetadataLoadFailurePreventsServe's own shape, just with
// the failure moved one step later (a successful load of an invalid
// declaration, rather than a load failure itself).
func TestRunServeWith_ValidateFailurePreventsServe(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}
	// Two services sharing a name -- AD-22 rule 1 -- is enough on its own
	// to fail Validate(); which specific rule fails doesn't matter here,
	// only that a Validate failure reaches runServeWith and stops it before
	// Serve.
	invalid := k8sclient.Metadata{
		Services: []k8sclient.ServiceEntry{
			{Name: "frontend", SLO: &k8sclient.SLO{LatencyP99Ms: 200, ErrorRateMax: 0.01}, Resources: &k8sclient.Resources{CPUMillicores: 250, MemoryMiB: 128}},
			{Name: "frontend", SLO: &k8sclient.SLO{LatencyP99Ms: 200, ErrorRateMax: 0.01}, Resources: &k8sclient.Resources{CPUMillicores: 250, MemoryMiB: 128}},
		},
	}
	loadMetadata := func(ctx context.Context) (k8sclient.Metadata, error) {
		return invalid, nil
	}

	err = runServeWith(ln, loadMetadata, "http://prometheus.test:9090", "http://frontend.test:8080")
	if err == nil {
		t.Fatal("runServeWith() error = nil, want an error when the loaded metadata fails Validate()")
	}
	if !strings.Contains(err.Error(), "frontend") {
		t.Fatalf("error = %q, want it to surface Validate()'s own error naming %q", err.Error(), "frontend")
	}

	// The listener must have been closed on the Validate failure path (same
	// as the loadMetadata failure path): a further Accept/Dial against it
	// should fail, not hang waiting on a still-running Serve loop.
	if _, dialErr := net.Dial("tcp", ln.Addr().String()); dialErr == nil {
		t.Fatal("dial to listener succeeded after runServeWith() returned an error, want the listener closed")
	}
}

// TestRunServeWith_CyclicTopologyStartsAndIsReported is AD-22 rule 4's
// 2026-12-16 amendment at the level that actually matters: the control plane
// must come up and serve a cyclic declaration, not die on it. Before the
// amendment this exact declaration terminated the process, which made a
// cyclic topology undeclarable -- a benchmark could be built that way but
// could not say so, defeating Metadata's purpose as the ground truth measured
// behaviour is read against.
//
// The cycle itself is covered where it is computed
// (k8sclient.TestDependencyCycle_*); what is pinned here is that startup
// survives it and /api/metadata serves the declaration verbatim, cycle
// included, rather than a sanitized or partial copy.
func TestRunServeWith_CyclicTopologyStartsAndIsReported(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}

	slo := &k8sclient.SLO{LatencyP99Ms: 200, ErrorRateMax: 0.01}
	res := &k8sclient.Resources{CPUMillicores: 250, MemoryMiB: 128}
	cyclic := k8sclient.Metadata{
		Services: []k8sclient.ServiceEntry{
			{Name: "checkout", SLO: slo, Resources: res},
			{Name: "orders", SLO: slo, Resources: res},
		},
		Dependencies: []k8sclient.DependencyEdge{
			{From: "checkout", To: "orders", Kind: "async"},
			{From: "orders", To: "checkout", Kind: "sync"},
		},
	}
	if cyclic.DependencyCycle() == "" {
		t.Fatal("fixture is not cyclic -- this test would pass vacuously")
	}
	loadMetadata := func(ctx context.Context) (k8sclient.Metadata, error) {
		return cyclic, nil
	}

	done := make(chan error, 1)
	go func() {
		done <- runServeWith(ln, loadMetadata, "http://prometheus.test:9090", "http://frontend.test:8080")
	}()

	// Same poll as TestRunServeWith_ServesLoadedMetadata, and for the same
	// reason: Serve accepts concurrently with the load/validate/store, so an
	// early 503 is expected rather than a failure.
	var resp *http.Response
	deadline := time.Now().Add(5 * time.Second)
	for {
		var getErr error
		resp, getErr = http.Get("http://" + ln.Addr().String() + "/api/metadata")
		if getErr != nil {
			t.Fatalf("GET /api/metadata: %v -- a cyclic declaration must not stop the control plane from serving", getErr)
		}
		if resp.StatusCode == http.StatusOK {
			break
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("GET /api/metadata status = %d, want %d (not ready) or %d (ready)", resp.StatusCode, http.StatusServiceUnavailable, http.StatusOK)
		}
		if time.Now().After(deadline) {
			t.Fatal("GET /api/metadata never reached 200 within 5s -- the cyclic declaration appears to have stopped startup")
		}
	}
	defer resp.Body.Close()

	var got k8sclient.Metadata
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(got.Dependencies) != 2 {
		t.Fatalf("served %d dependency edges, want 2 -- the cyclic topology must be served verbatim", len(got.Dependencies))
	}
	if got.DependencyCycle() == "" {
		t.Error("the served declaration is acyclic, want the cycle preserved as declared")
	}

	_ = ln.Close()
	<-done
}

// TestRunServeWith_ServesLoadedMetadata covers the success path
// TestRunServeWith_MetadataLoadFailurePreventsServe can't reach: that a
// loadMetadata success actually wires the *loaded* value into
// /api/metadata, not a zero value or some other variable -- caught by
// issuing a real GET against the bound listener, mirroring
// TestServe_ShutsDownGracefullyOnContextCancel's pattern
// (internal/httpserver/httpserver_test.go) of creating the listener in the
// test so its address is known before calling in.
func TestRunServeWith_ServesLoadedMetadata(t *testing.T) {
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

	// Epic 3 retro Finding A's fix means Serve starts accepting connections
	// concurrently with the (here, instantaneous) fake load/validate/store,
	// not after -- so a request arriving in the first moment can legitimately
	// see 503 (api.NewMetadataHandler's not-ready response) before the store
	// lands. Poll rather than asserting the very first response is 200: that
	// race is real and expected, not a bug to paper over with a sleep.
	var resp *http.Response
	deadline := time.Now().Add(5 * time.Second)
	for {
		var getErr error
		resp, getErr = http.Get("http://" + ln.Addr().String() + "/api/metadata")
		if getErr != nil {
			t.Fatalf("GET /api/metadata: %v", getErr)
		}
		if resp.StatusCode == http.StatusOK {
			break
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("GET /api/metadata status = %d, want %d (not ready) or %d (ready)", resp.StatusCode, http.StatusServiceUnavailable, http.StatusOK)
		}
		if time.Now().After(deadline) {
			t.Fatal("GET /api/metadata never reached 200 within 5s of polling")
		}
	}
	defer resp.Body.Close()

	var got k8sclient.Metadata
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(got.Services) != 1 || got.Services[0].Name != "frontend" {
		t.Fatalf("served metadata = %+v, want the value loadMetadata returned (%+v)", got, want)
	}
	if got.Services[0].SLO == nil || got.Services[0].SLO.LatencyP99Ms != 200 {
		t.Fatalf("served metadata SLO = %+v, want LatencyP99Ms=200 (from the loaded value, not a zero value)", got.Services[0].SLO)
	}

	_ = ln.Close()
	<-done
}
