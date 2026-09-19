package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"cloudbench/internal/controlplane/faultinject"
	"cloudbench/internal/controlplane/k8sclient"
)

// breakClient makes every "create" call against the given resource on a
// fake clientset fail, simulating an unreachable cluster / broken
// connection (mirrors k8sclient's lifecycle_test.go helper).
func breakClient(client *fake.Clientset, resource string) {
	client.PrependReactor("create", resource, func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("dial tcp 127.0.0.1:6443: connect: connection refused")
	})
}

func TestInstallWith_Success(t *testing.T) {
	client := fake.NewSimpleClientset()

	if err := installWith(context.Background(), client); err != nil {
		t.Fatalf("installWith() error = %v, want nil", err)
	}
}

func TestInstallWith_StopsOnFirstFailure(t *testing.T) {
	client := fake.NewSimpleClientset()
	// Break the namespace step only; if the sequencing is correct, the
	// secret/pvc steps are never attempted, so breaking those resources
	// too would never be exercised.
	breakClient(client, "namespaces")

	err := installWith(context.Background(), client)
	if err == nil {
		t.Fatal("installWith() error = nil, want non-nil when the namespace step fails")
	}
	if !strings.Contains(err.Error(), "connection refused") {
		t.Fatalf("error = %q, want it to name the underlying cause", err.Error())
	}

	// The secret must not have been created, confirming the sequence
	// stopped instead of continuing past the namespace failure.
	secrets, listErr := client.CoreV1().Secrets("cloudbench").List(context.Background(), metav1.ListOptions{})
	if listErr != nil {
		t.Fatalf("unexpected error listing secrets: %v", listErr)
	}
	if len(secrets.Items) != 0 {
		t.Fatalf("expected no secrets to be created, got %d", len(secrets.Items))
	}
}

// TestInstallWith_LockHeldReturns409AndSkipsInstall mirrors
// k8sclient's TestDeployWith_LockHeldReturns409AndSkipsHelm: the frozen
// spec states the lifecycle lock covers install()/deploy() "now", so a
// concurrent install() attempt while something else holds the lock must
// be rejected with AD-13's 409, without creating the Secret/PVC.
//
// The namespace is the one exception: it must be created (idempotently)
// before the lock is even acquired, because AcquireLock's Lease lives
// inside that namespace — a brand-new cluster has no namespace yet for the
// Lease to be created in. That ordering is safe unguarded: two concurrent
// EnsureNamespace calls just race on the API server's own atomic
// create-or-AlreadyExists handling, never corrupting anything.
func TestInstallWith_LockHeldReturns409AndSkipsInstall(t *testing.T) {
	client := fake.NewSimpleClientset()

	release, err := k8sclient.AcquireLock(context.Background(), client, "someone-else", k8sclient.OperationInstall)
	if err != nil {
		t.Fatalf("failed to seed a held lock: %v", err)
	}
	defer func() { _ = release(context.Background()) }()

	err = installWith(context.Background(), client)
	if err == nil {
		t.Fatal("installWith() error = nil, want AD-13's 409 conflict")
	}
	var lifecycleErr *k8sclient.LifecycleError
	if !errors.As(err, &lifecycleErr) {
		t.Fatalf("error = %v, want a *k8sclient.LifecycleError", err)
	}
	if lifecycleErr.HTTPStatus != 409 {
		t.Fatalf("HTTPStatus = %d, want 409", lifecycleErr.HTTPStatus)
	}

	// The namespace is created regardless (see doc comment above)...
	ns, listErr := client.CoreV1().Namespaces().List(context.Background(), metav1.ListOptions{})
	if listErr != nil {
		t.Fatalf("unexpected error listing namespaces: %v", listErr)
	}
	if len(ns.Items) != 1 {
		t.Fatalf("expected the namespace to still be created even while the lock is held, got %d", len(ns.Items))
	}

	// ...but the lock-gated Secret/PVC steps must not have run.
	secrets, listErr := client.CoreV1().Secrets("cloudbench").List(context.Background(), metav1.ListOptions{})
	if listErr != nil {
		t.Fatalf("unexpected error listing secrets: %v", listErr)
	}
	if len(secrets.Items) != 0 {
		t.Fatalf("expected no secret to be created while the lock is held, got %d", len(secrets.Items))
	}
}

func TestRun_NoArgs(t *testing.T) {
	err := run(nil)
	if err == nil {
		t.Fatal("run(nil) error = nil, want a usage error")
	}
}

func TestRun_UnknownCommand(t *testing.T) {
	err := run([]string{"bogus"})
	if err == nil {
		t.Fatal(`run([]string{"bogus"}) error = nil, want an unknown-command error`)
	}
	if !strings.Contains(err.Error(), `"bogus"`) {
		t.Fatalf("error = %q, want it to name the unknown command", err.Error())
	}
}

func TestRun_LifecycleWithoutInstall(t *testing.T) {
	err := run([]string{"lifecycle"})
	if err == nil {
		t.Fatal(`run([]string{"lifecycle"}) error = nil, want a usage error`)
	}
	if !strings.Contains(err.Error(), "usage") {
		t.Fatalf("error = %q, want a usage message", err.Error())
	}
}

func TestRun_LifecycleUnknownSubcommand(t *testing.T) {
	err := run([]string{"lifecycle", "bogus"})
	if err == nil {
		t.Fatal(`run([]string{"lifecycle", "bogus"}) error = nil, want a usage error`)
	}
}

func TestRunLifecycle_RejectsTrailingArgs(t *testing.T) {
	err := runLifecycle([]string{"install", "unexpected"})
	if err == nil {
		t.Fatal(`runLifecycle([]string{"install", "unexpected"}) error = nil, want an error for the trailing argument`)
	}
}

func TestRunLifecycle_UnknownDeploySubcommandArgs(t *testing.T) {
	err := runLifecycle([]string{"deploy", "unexpected"})
	if err == nil {
		t.Fatal(`runLifecycle([]string{"deploy", "unexpected"}) error = nil, want an error for the trailing argument`)
	}
}

func TestRunLifecycle_UnknownStatusSubcommandArgs(t *testing.T) {
	err := runLifecycle([]string{"status", "unexpected"})
	if err == nil {
		t.Fatal(`runLifecycle([]string{"status", "unexpected"}) error = nil, want an error for the trailing argument`)
	}
}

func TestRunLifecycle_UnknownTeardownSubcommandArgs(t *testing.T) {
	err := runLifecycle([]string{"teardown", "unexpected"})
	if err == nil {
		t.Fatal(`runLifecycle([]string{"teardown", "unexpected"}) error = nil, want an error for the trailing argument`)
	}
}

// TestRunLifecycle_TeardownDispatchRejectsUnknownFlag confirms "teardown" is
// wired into runLifecycle's dispatch (it reaches runLifecycleTeardown's own
// flag.FlagSet, rather than falling into the "unknown subcommand" default
// case) without needing a live/configured cluster: an unrecognized flag
// fails during flag.Parse, before teardown() would ever be called.
func TestRunLifecycle_TeardownDispatchRejectsUnknownFlag(t *testing.T) {
	err := runLifecycle([]string{"teardown", "--bogus-flag"})
	if err == nil {
		t.Fatal(`runLifecycle([]string{"teardown", "--bogus-flag"}) error = nil, want a flag-parsing error`)
	}
	if strings.Contains(err.Error(), "usage: control-plane lifecycle") {
		t.Fatalf("error = %q, want a flag-parsing error from runLifecycleTeardown, not the unknown-subcommand usage message", err.Error())
	}
}

// TestRunLifecycle_StatusDispatchRejectsUnknownFlag confirms "status" is
// wired into runLifecycle's dispatch (it reaches runLifecycleStatus's own
// flag.FlagSet, rather than falling into the "unknown subcommand" default
// case) without needing a live/configured cluster: an unrecognized flag
// fails during flag.Parse, before status() would ever be called.
func TestRunLifecycle_StatusDispatchRejectsUnknownFlag(t *testing.T) {
	err := runLifecycle([]string{"status", "--bogus-flag"})
	if err == nil {
		t.Fatal(`runLifecycle([]string{"status", "--bogus-flag"}) error = nil, want a flag-parsing error`)
	}
	if strings.Contains(err.Error(), "usage: control-plane lifecycle") {
		t.Fatalf("error = %q, want a flag-parsing error from runLifecycleStatus, not the unknown-subcommand usage message", err.Error())
	}
}

func TestRunLifecycle_UnknownScaleSubcommandArgs(t *testing.T) {
	err := runLifecycle([]string{"scale", "--service", "catalog", "--replicas", "3", "unexpected"})
	if err == nil {
		t.Fatal(`runLifecycle([]string{"scale", ...trailing arg}) error = nil, want an error for the trailing argument`)
	}
}

// TestRunLifecycle_ScaleDispatchRejectsUnknownFlag confirms "scale" is wired
// into runLifecycle's dispatch (it reaches runLifecycleScale's own
// flag.FlagSet, rather than falling into the "unknown subcommand" default
// case) without needing a live/configured cluster: an unrecognized flag
// fails during flag.Parse, before scale() would ever be called. Mirrors
// TestRunLifecycle_TeardownDispatchRejectsUnknownFlag/
// TestRunLifecycle_StatusDispatchRejectsUnknownFlag above.
func TestRunLifecycle_ScaleDispatchRejectsUnknownFlag(t *testing.T) {
	err := runLifecycle([]string{"scale", "--bogus-flag"})
	if err == nil {
		t.Fatal(`runLifecycle([]string{"scale", "--bogus-flag"}) error = nil, want a flag-parsing error`)
	}
	if strings.Contains(err.Error(), "usage: control-plane lifecycle") {
		t.Fatalf("error = %q, want a flag-parsing error from runLifecycleScale, not the unknown-subcommand usage message", err.Error())
	}
}

// TestRunLifecycleScale_RequiresService confirms --service is required: a
// scale() call with no target service_id must be rejected by CLI-level flag
// validation, before scale() (and its own cluster call) is ever attempted.
func TestRunLifecycleScale_RequiresService(t *testing.T) {
	err := runLifecycleScale([]string{"--replicas", "3"})
	if err == nil {
		t.Fatal("runLifecycleScale() error = nil, want an error when --service is missing")
	}
	if !strings.Contains(err.Error(), "--service") {
		t.Fatalf("error = %q, want it to name the missing --service flag", err.Error())
	}
}

// TestRunLifecycleScale_RequiresReplicas confirms --replicas is required.
// This must be a "flag not passed" check (via fs.Visit), not a bare
// *replicas == 0 check: 0 is itself a valid replica count (AD-13) that must
// reach scale() unrejected by the CLI.
func TestRunLifecycleScale_RequiresReplicas(t *testing.T) {
	err := runLifecycleScale([]string{"--service", "catalog"})
	if err == nil {
		t.Fatal("runLifecycleScale() error = nil, want an error when --replicas is missing")
	}
	if !strings.Contains(err.Error(), "--replicas") {
		t.Fatalf("error = %q, want it to name the missing --replicas flag", err.Error())
	}
}

// TestRunLifecycleScale_NegativeReplicasReachesScale confirms the CLI layer
// does NOT itself reject a negative --replicas value -- that 400 belongs to
// k8sclient.ScaleWith (per the spec's Always constraint), so a negative
// value passed here must reach scale() (and fail on the cluster call, since
// there's no real cluster in this test), not be intercepted by CLI-level
// validation with a different error shape.
func TestRunLifecycleScale_NegativeReplicasReachesScale(t *testing.T) {
	err := runLifecycleScale([]string{"--service", "catalog", "--replicas", "-1", "--kubeconfig", "/nonexistent/kubeconfig"})
	if err == nil {
		t.Fatal("runLifecycleScale() error = nil, want an error (no real cluster configured)")
	}
	if strings.Contains(err.Error(), "--replicas") {
		t.Fatalf("error = %q, want the CLI to pass -1 through to scale() rather than rejecting it itself", err.Error())
	}
}

// TestRunLifecycleScale_OutOfRangeReplicasIsRejected confirms a --replicas
// value outside int32's range is rejected with a clear CLI error, rather
// than silently narrowing/wrapping via the int32(*replicas) conversion
// runLifecycleScale performs before calling scale(). On a 64-bit build this
// value survives fs.Parse (int is 64-bit) and is caught by the explicit
// int32 bounds check; on a 32-bit build (int and int32 the same width)
// fs.Parse itself rejects it first, with flag's own "-replicas" (single
// dash) wording rather than ours -- the assertion checks for "replicas"
// alone so it holds either way, without asserting which layer caught it.
func TestRunLifecycleScale_OutOfRangeReplicasIsRejected(t *testing.T) {
	err := runLifecycleScale([]string{"--service", "catalog", "--replicas", "99999999999"})
	if err == nil {
		t.Fatal("runLifecycleScale() error = nil, want an error for a --replicas value outside int32's range")
	}
	if !strings.Contains(err.Error(), "replicas") {
		t.Fatalf("error = %q, want it to name the out-of-range replicas flag", err.Error())
	}
}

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

// TestRunServeWith_FaultInjectRouteReachesRealFaultinjectWiring covers
// Story 6.1's route registration end-to-end at the real mux, mirroring the
// epic-4-retro's Finding C pattern (also applied by
// TestRunServeWith_MetricsAndResourceUsageRoutesReachDistinctHandlers
// above): it asserts a response shape only the real faultinject wiring
// could produce. There is no live/configured cluster in this test
// environment, so faultinject.Inject's own k8sclient.LoadConfig("") call
// fails immediately -- proving the route reaches the real faultinject
// package (wrapped as AD-13's 502 fault_application_failed, per Inject's
// own doc comment) rather than a stub that would otherwise report a
// different failure shape (or succeed with no cluster at all).
func TestRunServeWith_FaultInjectRouteReachesRealFaultinjectWiring(t *testing.T) {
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
		t.Fatalf("status = %d, want %d (no live cluster/kubeconfig in this test environment)", resp.StatusCode, http.StatusBadGateway)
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
