package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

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
