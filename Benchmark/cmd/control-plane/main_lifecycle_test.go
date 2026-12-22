package main

// Lifecycle capability tests: install(), the CLI dispatcher's generic
// run()/runLifecycle() parsing, and the deploy/status/teardown/scale
// subcommand dispatch layer (the Deployment patch logic itself lives in
// internal/controlplane/k8sclient; these tests cover this package's own
// flag-parsing/wiring responsibility). Split out of what was previously
// one 1,486-line main_test.go, grouped by Standard interface to mirror
// this package's own runServe/runServeWith route-registration comments
// (epic-6 retro, carrying forward epic-5-retro-item-37 and
// epic-4-retro's identical chart_test.go finding).

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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

// -- lifecycle autoscaler-owned (CAP-5, Story 8.8) --

// TestRunLifecycle_AutoscalerOwnedRequiresAVerb confirms the subcommand
// takes a positional verb, matching `lifecycle <install|deploy|...>`'s own
// shape rather than introducing a flag-only spelling.
func TestRunLifecycle_AutoscalerOwnedRequiresAVerb(t *testing.T) {
	err := runLifecycle([]string{"autoscaler-owned"})
	if err == nil {
		t.Fatal(`runLifecycle([]string{"autoscaler-owned"}) error = nil, want a usage error naming the verbs`)
	}
	for _, want := range []string{"set", "clear", "status"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to name the %q verb", err.Error(), want)
		}
	}
}

func TestRunLifecycle_AutoscalerOwnedRejectsAnUnknownVerb(t *testing.T) {
	err := runLifecycle([]string{"autoscaler-owned", "toggle"})
	if err == nil {
		t.Fatal(`runLifecycle([]string{"autoscaler-owned", "toggle"}) error = nil, want a usage error`)
	}
	if !strings.Contains(err.Error(), `"toggle"`) {
		t.Fatalf("error = %q, want it to name the unknown verb", err.Error())
	}
}

// TestRunLifecycle_AutoscalerOwnedDispatchRejectsUnknownFlag confirms
// "autoscaler-owned" is wired into runLifecycle's dispatch (it reaches its
// own flag.FlagSet rather than the unknown-subcommand default) without a
// live cluster: an unrecognized flag fails during flag.Parse, before any
// cluster call. Mirrors the teardown/status/scale dispatch tests above.
func TestRunLifecycle_AutoscalerOwnedDispatchRejectsUnknownFlag(t *testing.T) {
	err := runLifecycle([]string{"autoscaler-owned", "status", "--bogus-flag"})
	if err == nil {
		t.Fatal(`runLifecycle([]string{"autoscaler-owned", "status", "--bogus-flag"}) error = nil, want a flag-parsing error`)
	}
	if strings.Contains(err.Error(), "usage: control-plane lifecycle autoscaler-owned") {
		t.Fatalf("error = %q, want a flag-parsing error, not the usage message", err.Error())
	}
}

func TestRunLifecycleAutoscalerOwned_RejectsTrailingArgs(t *testing.T) {
	err := runLifecycle([]string{"autoscaler-owned", "set", "unexpected"})
	if err == nil {
		t.Fatal(`runLifecycle([]string{"autoscaler-owned", "set", "unexpected"}) error = nil, want an error for the trailing argument`)
	}
}

// TestRunLifecycleAutoscalerOwned_NoteOnlyAppliesToSet confirms --note is
// rejected on clear/status rather than silently ignored: accepting it would
// let an operator believe a note was recorded when nothing read it.
func TestRunLifecycleAutoscalerOwned_NoteOnlyAppliesToSet(t *testing.T) {
	for _, verb := range []string{"clear", "status"} {
		err := runLifecycle([]string{"autoscaler-owned", verb, "--note", "drake run 17"})
		if err == nil {
			t.Fatalf("runLifecycle(autoscaler-owned %s --note ...) error = nil, want --note rejected", verb)
		}
		if !strings.Contains(err.Error(), "--note") {
			t.Errorf("error = %q, want it to name the misplaced --note flag", err.Error())
		}
	}
}

// TestRunLifecycleAutoscalerOwned_VerbsReachTheClusterCall confirms each
// verb gets past CLI validation and into its k8sclient call, which then
// fails on the deliberately nonexistent kubeconfig -- the same technique
// TestRunLifecycleScale_NegativeReplicasReachesScale uses to prove a path
// is wired without needing a cluster.
func TestRunLifecycleAutoscalerOwned_VerbsReachTheClusterCall(t *testing.T) {
	for _, args := range [][]string{
		{"autoscaler-owned", "set", "--kubeconfig", "/nonexistent/kubeconfig"},
		{"autoscaler-owned", "set", "--note", "drake run 17", "--kubeconfig", "/nonexistent/kubeconfig"},
		{"autoscaler-owned", "clear", "--kubeconfig", "/nonexistent/kubeconfig"},
		{"autoscaler-owned", "status", "--kubeconfig", "/nonexistent/kubeconfig"},
	} {
		err := runLifecycle(args)
		if err == nil {
			t.Fatalf("runLifecycle(%q) error = nil, want an error (no real cluster configured)", args)
		}
		if strings.Contains(err.Error(), "usage") {
			t.Fatalf("runLifecycle(%q) error = %q, want a cluster-call error rather than a usage error", args, err.Error())
		}
	}
}

// TestAutoscalerOwnedStatusLine covers what `lifecycle status` actually
// prints for CAP-5's flag in all three of its states -- including the
// unknown-timestamp branch, which is the only place the CLI renders a
// corrupt marker for an operator and so the one most worth pinning.
func TestAutoscalerOwnedStatusLine(t *testing.T) {
	for name, tc := range map[string]struct {
		result  k8sclient.StatusResult
		want    string
		wantNot string
	}{
		"clear": {
			result:  k8sclient.StatusResult{},
			want:    "  autoscaler-owned: clear\n",
			wantNot: "refused",
		},
		"set with a known timestamp": {
			result: k8sclient.StatusResult{AutoscalerOwned: true, AutoscalerOwnedSince: "2026-10-27T13:15:00Z"},
			want:   "  autoscaler-owned: set (since 2026-10-27T13:15:00Z) -- scale() is refused\n",
		},
		"set by a marker with no parseable setAt": {
			result:  k8sclient.StatusResult{AutoscalerOwned: true},
			want:    "  autoscaler-owned: set (since an unknown time) -- scale() is refused\n",
			wantNot: "0001-01-01",
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := autoscalerOwnedStatusLine(tc.result)
			if got != tc.want {
				t.Fatalf("autoscalerOwnedStatusLine() = %q, want %q", got, tc.want)
			}
			if tc.wantNot != "" && strings.Contains(got, tc.wantNot) {
				t.Errorf("autoscalerOwnedStatusLine() = %q, want it not to contain %q", got, tc.wantNot)
			}
		})
	}
}

// -- lifecycle reset (CAP-4, Story 8.9) --

// writeResetThresholds writes a complete threshold artifact, so a flag
// test can exercise the loader without a fixture file in the repo.
func writeResetThresholds(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "thresholds.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write thresholds: %v", err)
	}
	return path
}

const resetThresholdsFixture = `window: 10s
latencyEpsilon: 0.05
ratePerCPUEpsilon: 0.05
warmSustainedFor: 2s
warmBaseline:
  p95LatencyMs: 4.75
  p95LatencyMsValid: true
  servedRatePerCPU: 3505.2
  recordedFrom: "fixture"
  recordedAtPerPodRate: 200
  validity:
    evidence:
      runs: ["fixture-r2", "fixture-r3"]
      sampleCount: 192
      selectionRuleSha256: "fixture-rule"
      steadinessState: "PASS"
    measuredUnder:
      histogramBucketsSha256: "fixture-buckets"
      cpuLimit: "250m"
      memoryLimit: "256Mi"
      perPodRate: 200
      imageDigest: "sha256:fixture"
      referenceLoadSha256: "fixture-ref"

`

// TestRunLifecycle_ResetDispatchRejectsUnknownFlag confirms "reset" is
// wired into runLifecycle's dispatch (it reaches its own flag.FlagSet
// rather than the unknown-subcommand default) without a live cluster: an
// unrecognized flag fails during flag.Parse, before any cluster call.
func TestRunLifecycle_ResetDispatchRejectsUnknownFlag(t *testing.T) {
	err := runLifecycle([]string{"reset", "--bogus-flag"})
	if err == nil {
		t.Fatal(`runLifecycle([]string{"reset", "--bogus-flag"}) error = nil, want a flag-parsing error`)
	}
	if strings.Contains(err.Error(), "usage: control-plane lifecycle <install") {
		t.Fatalf("error = %q, want a flag-parsing error, not the dispatcher's usage message", err.Error())
	}
}

// Both usage strings enumerate the verbs, so a new verb that is wired but
// undocumented is caught here rather than by an operator.
func TestRunUsage_EnumeratesReset(t *testing.T) {
	topLevel := run(nil)
	if topLevel == nil || !strings.Contains(topLevel.Error(), "lifecycle reset") {
		t.Fatalf("run(nil) = %v, want the top-level usage to name `lifecycle reset`", topLevel)
	}
	lifecycle := runLifecycle(nil)
	if lifecycle == nil || !strings.Contains(lifecycle.Error(), "reset") {
		t.Fatalf("runLifecycle(nil) = %v, want the lifecycle usage to name reset", lifecycle)
	}
	unknown := runLifecycle([]string{"rinse"})
	if unknown == nil || !strings.Contains(unknown.Error(), "reset") {
		t.Fatalf("runLifecycle([]string{\"rinse\"}) = %v, want the usage to name reset", unknown)
	}
}

func TestRunLifecycleReset_RejectsTrailingArgs(t *testing.T) {
	err := runLifecycle([]string{"reset", "unexpected"})
	if err == nil {
		t.Fatal(`runLifecycle([]string{"reset", "unexpected"}) error = nil, want an error for the trailing argument`)
	}
}

// Every flag is validated client-side before a single cluster call -- a
// malformed artifact or an unparseable budget must never reach the
// apiserver, and must certainly never scale anything. The kubeconfig
// deliberately does not exist, so anything that DID reach the cluster
// would fail with a kubeconfig error instead of the expected message.
func TestRunLifecycleReset_ValidatesEveryFlagBeforeAnyClusterCall(t *testing.T) {
	good := writeResetThresholds(t, resetThresholdsFixture)
	missingField := writeResetThresholds(t, `window: 10s
latencyEpsilon: 0.05
ratePerCPUEpsilon: 0.05
warmSustainedFor: 2s
warmBaseline:
  p95LatencyMs: 4.75
  p95LatencyMsValid: true
  servedRatePerCPU: 3505.2
  recordedFrom: "fixture"
`)

	tests := []struct {
		name    string
		args    []string
		wantMsg string
	}{
		{
			name:    "no service",
			args:    []string{"reset", "--replicas", "2", "--thresholds", good, "--offered-rate", "400", "--timeout", "5m"},
			wantMsg: "--service is required",
		},
		{
			name:    "no replicas",
			args:    []string{"reset", "--service", "catalog", "--thresholds", good, "--offered-rate", "400", "--timeout", "5m"},
			wantMsg: "--replicas is required",
		},
		{
			name:    "replicas not an integer",
			args:    []string{"reset", "--service", "catalog", "--replicas", "two", "--thresholds", good, "--offered-rate", "400", "--timeout", "5m"},
			wantMsg: "--replicas \"two\" is not an integer",
		},
		{
			name:    "no thresholds",
			args:    []string{"reset", "--service", "catalog", "--replicas", "2", "--offered-rate", "400", "--timeout", "5m"},
			wantMsg: "--thresholds is required",
		},
		{
			name:    "no offered rate",
			args:    []string{"reset", "--service", "catalog", "--replicas", "2", "--thresholds", good, "--timeout", "5m"},
			wantMsg: "--offered-rate is required",
		},
		{
			name:    "offered rate not a number",
			args:    []string{"reset", "--service", "catalog", "--replicas", "2", "--thresholds", good, "--offered-rate", "lots", "--timeout", "5m"},
			wantMsg: "--offered-rate \"lots\" is not a number",
		},
		{
			name:    "no timeout",
			args:    []string{"reset", "--service", "catalog", "--replicas", "2", "--thresholds", good, "--offered-rate", "400"},
			wantMsg: "--timeout is required",
		},
		{
			name:    "unparseable timeout",
			args:    []string{"reset", "--service", "catalog", "--replicas", "2", "--thresholds", good, "--offered-rate", "400", "--timeout", "five minutes"},
			wantMsg: "--timeout \"five minutes\" is not a valid duration",
		},
		{
			name:    "unparseable interval",
			args:    []string{"reset", "--service", "catalog", "--replicas", "2", "--thresholds", good, "--offered-rate", "400", "--timeout", "5m", "--interval", "fast"},
			wantMsg: "--interval \"fast\" is not a valid duration",
		},
		{
			name:    "missing thresholds file",
			args:    []string{"reset", "--service", "catalog", "--replicas", "2", "--thresholds", "/nonexistent/thresholds.yaml", "--offered-rate", "400", "--timeout", "5m"},
			wantMsg: "read thresholds",
		},
		{
			// One artifact and one loader, so the new mandatory field is
			// refused by name here exactly as it is for the recorder.
			name:    "thresholds missing the baseline's recorded load",
			args:    []string{"reset", "--service", "catalog", "--replicas", "2", "--thresholds", missingField, "--offered-rate", "400", "--timeout", "5m"},
			wantMsg: "recordedAtPerPodRate",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{}, tc.args...)
			args = append(args, "--kubeconfig", "/nonexistent/kubeconfig")
			err := runLifecycle(args)
			if err == nil {
				t.Fatalf("runLifecycle(%q) error = nil, want %q", args, tc.wantMsg)
			}
			if !strings.Contains(err.Error(), tc.wantMsg) {
				t.Fatalf("error = %q, want it to contain %q", err.Error(), tc.wantMsg)
			}
		})
	}
}

// With every flag valid, the command gets past CLI validation and into its
// cluster call, which then fails on the deliberately nonexistent
// kubeconfig -- the same technique the autoscaler-owned verbs use to prove
// a path is wired without needing a cluster.
func TestRunLifecycleReset_ValidFlagsReachTheClusterCall(t *testing.T) {
	good := writeResetThresholds(t, resetThresholdsFixture)
	args := []string{"reset", "--service", "catalog", "--replicas", "2", "--thresholds", good,
		"--offered-rate", "400", "--timeout", "5m", "--kubeconfig", "/nonexistent/kubeconfig"}

	err := runLifecycle(args)
	if err == nil {
		t.Fatal("runLifecycle(reset ...) error = nil, want an error (no real cluster configured)")
	}
	if strings.Contains(err.Error(), "usage") || strings.Contains(err.Error(), "is required") {
		t.Fatalf("error = %q, want a cluster-call error rather than a CLI validation error", err.Error())
	}
}

// TestEpisodeStatusLine covers what `lifecycle status` prints for CAP-4's
// episode marker in all three of its states -- including the
// unknown-timestamp branch, where the id still identifies the episode.
func TestEpisodeStatusLine(t *testing.T) {
	for name, tc := range map[string]struct {
		result  k8sclient.StatusResult
		want    string
		wantNot string
	}{
		"never reset": {
			result: k8sclient.StatusResult{},
			want:   "  episode: none recorded -- the application has not been reset to a declared baseline\n",
		},
		"recorded with a known timestamp": {
			result: k8sclient.StatusResult{EpisodeID: "20261030T140500Z-abcd1234", EpisodeSince: "2026-10-30T14:05:00Z"},
			want:   "  episode: 20261030T140500Z-abcd1234 (since 2026-10-30T14:05:00Z)\n",
		},
		"recorded by a marker with no parseable setAt": {
			result:  k8sclient.StatusResult{EpisodeID: "20261030T140500Z-abcd1234"},
			want:    "  episode: 20261030T140500Z-abcd1234 (since an unknown time)\n",
			wantNot: "0001-01-01",
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := episodeStatusLine(tc.result)
			if got != tc.want {
				t.Fatalf("episodeStatusLine() = %q, want %q", got, tc.want)
			}
			if tc.wantNot != "" && strings.Contains(got, tc.wantNot) {
				t.Errorf("episodeStatusLine() = %q, want it not to contain %q", got, tc.wantNot)
			}
		})
	}
}
