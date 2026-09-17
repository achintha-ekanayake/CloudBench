package k8sclient

import (
	"context"
	"errors"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	coordinationv1 "k8s.io/api/coordination/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func deploymentFixture(name string, desired, ready int32) *appsv1.Deployment {
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: Namespace},
		Spec:       appsv1.DeploymentSpec{Replicas: &desired},
		Status:     appsv1.DeploymentStatus{ReadyReplicas: ready},
	}
}

// -- not-deployed --

// TestStatusWith_NotDeployedBeforeAnyInstall covers AC2: status() queried
// before any install() has ever run returns the well-formed not-deployed
// state, not an error.
func TestStatusWith_NotDeployedBeforeAnyInstall(t *testing.T) {
	client := fake.NewSimpleClientset() // nothing exists at all: no lease, no namespace
	rel := &mockReleaser{existsResult: false}

	got, err := StatusWith(context.Background(), client, rel)
	if err != nil {
		t.Fatalf("StatusWith() error = %v, want nil", err)
	}
	if got.State != StateNotDeployed {
		t.Fatalf("State = %q, want %q", got.State, StateNotDeployed)
	}
	if got.LockHeld {
		t.Fatalf("LockHeld = true, want false")
	}
	if len(got.Components) != 0 {
		t.Fatalf("Components = %v, want empty when not deployed", got.Components)
	}
}

// -- deploying --

// TestStatusWith_DeployingWhileLockHeldForDeploy covers AC3: a deploy()
// currently holding the lifecycle lock must be reported as "deploying",
// not "not-deployed" or "running" -- and the release's own existence must
// not even be consulted (rel.exists() must not be called), matching the
// spec's decision that an in-flight deploy()/teardown() is reported
// immediately.
func TestStatusWith_DeployingWhileLockHeldForDeploy(t *testing.T) {
	client := fake.NewSimpleClientset()
	release, err := AcquireLock(context.Background(), client, "deployer-a", OperationDeploy)
	if err != nil {
		t.Fatalf("failed to seed a held deploy lock: %v", err)
	}
	defer func() { _ = release(context.Background()) }()

	rel := &mockReleaser{existsErr: errors.New("rel.exists() must not be called while deploying")}

	got, err := StatusWith(context.Background(), client, rel)
	if err != nil {
		t.Fatalf("StatusWith() error = %v, want nil", err)
	}
	if got.State != StateDeploying {
		t.Fatalf("State = %q, want %q", got.State, StateDeploying)
	}
	if !got.LockHeld {
		t.Fatal("LockHeld = false, want true")
	}
	if got.LockOperation != OperationDeploy {
		t.Fatalf("LockOperation = %q, want %q", got.LockOperation, OperationDeploy)
	}
	if rel.existsCalls != 0 {
		t.Fatalf("rel.exists() called %d times, want 0", rel.existsCalls)
	}
}

// -- tearing-down --

func TestStatusWith_TearingDownWhileLockHeldForTeardown(t *testing.T) {
	client := fake.NewSimpleClientset()
	release, err := AcquireLock(context.Background(), client, "teardown-a", OperationTeardown)
	if err != nil {
		t.Fatalf("failed to seed a held teardown lock: %v", err)
	}
	defer func() { _ = release(context.Background()) }()

	rel := &mockReleaser{existsErr: errors.New("rel.exists() must not be called while tearing down")}

	got, err := StatusWith(context.Background(), client, rel)
	if err != nil {
		t.Fatalf("StatusWith() error = %v, want nil", err)
	}
	if got.State != StateTearingDown {
		t.Fatalf("State = %q, want %q", got.State, StateTearingDown)
	}
	if got.LockOperation != OperationTeardown {
		t.Fatalf("LockOperation = %q, want %q", got.LockOperation, OperationTeardown)
	}
	if rel.existsCalls != 0 {
		t.Fatalf("rel.exists() called %d times, want 0", rel.existsCalls)
	}
}

// -- scaling --

// TestStatusWith_ScalingWhileLockHeldForScale covers Story 2.2's addition:
// a scale() currently holding the lifecycle lock must be reported as
// "scaling", mirroring TestStatusWith_DeployingWhileLockHeldForDeploy/
// TestStatusWith_TearingDownWhileLockHeldForTeardown above -- closing the
// gap status.go's own comment used to flag before scale() existed.
func TestStatusWith_ScalingWhileLockHeldForScale(t *testing.T) {
	client := fake.NewSimpleClientset()
	release, err := AcquireLock(context.Background(), client, "scaler-a", OperationScale)
	if err != nil {
		t.Fatalf("failed to seed a held scale lock: %v", err)
	}
	defer func() { _ = release(context.Background()) }()

	rel := &mockReleaser{existsErr: errors.New("rel.exists() must not be called while scaling")}

	got, err := StatusWith(context.Background(), client, rel)
	if err != nil {
		t.Fatalf("StatusWith() error = %v, want nil", err)
	}
	if got.State != StateScaling {
		t.Fatalf("State = %q, want %q", got.State, StateScaling)
	}
	if !got.LockHeld {
		t.Fatal("LockHeld = false, want true")
	}
	if got.LockOperation != OperationScale {
		t.Fatalf("LockOperation = %q, want %q", got.LockOperation, OperationScale)
	}
	if rel.existsCalls != 0 {
		t.Fatalf("rel.exists() called %d times, want 0", rel.existsCalls)
	}
}

// TestStatusWith_InstallInProgressFallsThroughToReleaseState covers the
// spec's install()-lock nuance: install() never touches the Helm release,
// so a lock held for "install" must NOT be mapped to a transitional
// aggregate state the way deploy()/teardown() are -- status() falls
// through to the ordinary exists()-based derivation, which (since no
// release can exist yet at this point) reports not-deployed. LockHeld and
// LockOperation still surface the in-progress install() as data.
func TestStatusWith_InstallInProgressFallsThroughToReleaseState(t *testing.T) {
	client := fake.NewSimpleClientset()
	release, err := AcquireLock(context.Background(), client, "installer-a", OperationInstall)
	if err != nil {
		t.Fatalf("failed to seed a held install lock: %v", err)
	}
	defer func() { _ = release(context.Background()) }()

	rel := &mockReleaser{existsResult: false}

	got, err := StatusWith(context.Background(), client, rel)
	if err != nil {
		t.Fatalf("StatusWith() error = %v, want nil", err)
	}
	if got.State != StateNotDeployed {
		t.Fatalf("State = %q, want %q (install() holding the lock is not a transitional state)", got.State, StateNotDeployed)
	}
	if !got.LockHeld || got.LockOperation != OperationInstall {
		t.Fatalf("LockHeld/LockOperation = %v/%q, want true/%q", got.LockHeld, got.LockOperation, OperationInstall)
	}
	if rel.existsCalls != 1 {
		t.Fatalf("rel.exists() called %d times, want 1", rel.existsCalls)
	}
}

// -- running --

// TestStatusWith_RunningWithMixedComponentReadiness covers AC1: once
// deployed, status() reflects each component's real observed readiness,
// not a cached assumption -- one ready, one not.
func TestStatusWith_RunningWithMixedComponentReadiness(t *testing.T) {
	client := fake.NewSimpleClientset(
		deploymentFixture("control-plane", 1, 1),
		deploymentFixture("frontend", 1, 0),
	)
	rel := &mockReleaser{existsResult: true}

	got, err := StatusWith(context.Background(), client, rel)
	if err != nil {
		t.Fatalf("StatusWith() error = %v, want nil", err)
	}
	if got.State != StateRunning {
		t.Fatalf("State = %q, want %q", got.State, StateRunning)
	}
	if len(got.Components) != 2 {
		t.Fatalf("len(Components) = %d, want 2", len(got.Components))
	}

	byName := map[string]ComponentStatus{}
	for _, c := range got.Components {
		byName[c.Name] = c
	}

	cp, ok := byName["control-plane"]
	if !ok {
		t.Fatal(`Components missing "control-plane"`)
	}
	if !cp.Ready || cp.ReadyReplicas != 1 || cp.DesiredReplicas != 1 {
		t.Fatalf("control-plane component = %+v, want Ready=true ReadyReplicas=1 DesiredReplicas=1", cp)
	}

	fe, ok := byName["frontend"]
	if !ok {
		t.Fatal(`Components missing "frontend"`)
	}
	if fe.Ready || fe.ReadyReplicas != 0 || fe.DesiredReplicas != 1 {
		t.Fatalf("frontend component = %+v, want Ready=false ReadyReplicas=0 DesiredReplicas=1", fe)
	}
}

// TestStatusWith_RunningWithMissingComponentDeployment covers the case
// where the release exists (e.g. a Helm install just started applying
// manifests) but a component's own Deployment object hasn't been created
// yet: it must be reported not-ready, not error the whole query.
func TestStatusWith_RunningWithMissingComponentDeployment(t *testing.T) {
	client := fake.NewSimpleClientset() // release "exists" per the mock, but no Deployments yet
	rel := &mockReleaser{existsResult: true}

	got, err := StatusWith(context.Background(), client, rel)
	if err != nil {
		t.Fatalf("StatusWith() error = %v, want nil", err)
	}
	if got.State != StateRunning {
		t.Fatalf("State = %q, want %q", got.State, StateRunning)
	}
	for _, c := range got.Components {
		if c.Ready {
			t.Fatalf("component %q Ready = true, want false for a Deployment that doesn't exist yet", c.Name)
		}
	}
}

// -- error propagation --

func TestStatusWith_PropagatesReleaseExistsError(t *testing.T) {
	client := fake.NewSimpleClientset()
	rel := &mockReleaser{existsErr: errors.New("helm history: connection refused")}

	_, err := StatusWith(context.Background(), client, rel)
	if err == nil {
		t.Fatal("StatusWith() error = nil, want the release-exists error to propagate")
	}
}

func TestStatusWith_PropagatesLockCheckError(t *testing.T) {
	client := fake.NewSimpleClientset()
	client.PrependReactor("get", "leases", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("dial tcp 127.0.0.1:6443: connect: connection refused")
	})
	rel := &mockReleaser{existsResult: false}

	_, err := StatusWith(context.Background(), client, rel)
	if err == nil {
		t.Fatal("StatusWith() error = nil, want the lock-check error to propagate")
	}
}

// -- Exists disambiguates "scaled to 0" from "doesn't exist yet" --

// TestStatusWith_ExistingDeploymentScaledToZeroIsDistinguishableFromMissing
// guards the Exists field: a Deployment intentionally scaled to 0 replicas
// (0/0, Ready=true -- nothing to wait for) must not be reported the same
// way as a component whose Deployment hasn't been created yet (0/0,
// Ready=false). Not reachable via this epic's chart (which hardcodes
// replicas: 1) but exercised directly here since Epic 2's scale() will hit
// it.
func TestStatusWith_ExistingDeploymentScaledToZeroIsDistinguishableFromMissing(t *testing.T) {
	client := fake.NewSimpleClientset(deploymentFixture("control-plane", 0, 0))
	rel := &mockReleaser{existsResult: true}

	got, err := StatusWith(context.Background(), client, rel)
	if err != nil {
		t.Fatalf("StatusWith() error = %v, want nil", err)
	}

	byName := map[string]ComponentStatus{}
	for _, c := range got.Components {
		byName[c.Name] = c
	}

	scaledToZero := byName["control-plane"]
	if !scaledToZero.Exists {
		t.Fatalf("control-plane component = %+v, want Exists=true (Deployment present, scaled to 0)", scaledToZero)
	}

	missing := byName["frontend"]
	if missing.Exists {
		t.Fatalf("frontend component = %+v, want Exists=false (no Deployment created yet)", missing)
	}
	if scaledToZero.ReadyReplicas != missing.ReadyReplicas || scaledToZero.DesiredReplicas != missing.DesiredReplicas {
		t.Fatalf("expected both components' ready/desired counts to be numerically identical (0/0), got %+v vs %+v -- Exists is what must tell them apart", scaledToZero, missing)
	}
}

// -- lock operation default --

// TestCurrentLock_NoOperationAnnotationDefaultsToUnknown covers currentLock's
// fallback for a Lease held without (or with an empty) operation annotation
// -- e.g. one not created by AcquireLock: the reported operation must come
// back as unknownOperation, not an empty string, so both the CLI's
// plain-text printer and the JSON API's omitempty-tagged field render
// something sensible.
func TestCurrentLock_NoOperationAnnotationDefaultsToUnknown(t *testing.T) {
	client := fake.NewSimpleClientset()
	holder := "some-holder"
	durSeconds := int32(LockLeaseDuration.Seconds())
	now := metav1.NewMicroTime(time.Now())
	lease := &coordinationv1.Lease{
		ObjectMeta: metav1.ObjectMeta{Name: LockName, Namespace: Namespace},
		Spec: coordinationv1.LeaseSpec{
			HolderIdentity:       &holder,
			LeaseDurationSeconds: &durSeconds,
			RenewTime:            &now,
		},
	}
	if _, err := client.CoordinationV1().Leases(Namespace).Create(context.Background(), lease, metav1.CreateOptions{}); err != nil {
		t.Fatalf("failed to seed a lease with no operation annotation: %v", err)
	}

	held, operation, err := currentLock(context.Background(), client)
	if err != nil {
		t.Fatalf("currentLock() error = %v, want nil", err)
	}
	if !held {
		t.Fatal("held = false, want true")
	}
	if operation != unknownOperation {
		t.Fatalf("operation = %q, want %q", operation, unknownOperation)
	}
}
