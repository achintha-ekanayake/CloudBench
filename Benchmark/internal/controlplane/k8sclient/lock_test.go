package k8sclient

import (
	"context"
	"errors"
	"testing"
	"time"

	coordinationv1 "k8s.io/api/coordination/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestAcquireLock_FirstCallerSucceeds(t *testing.T) {
	client := fake.NewSimpleClientset()

	release, err := AcquireLock(context.Background(), client, "holder-a", "test-op")
	if err != nil {
		t.Fatalf("AcquireLock() error = %v, want nil", err)
	}
	if release == nil {
		t.Fatal("AcquireLock() release func = nil, want non-nil")
	}

	lease, err := client.CoordinationV1().Leases(Namespace).Get(context.Background(), LockName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("expected lease %q to exist, got error: %v", LockName, err)
	}
	if lease.Spec.HolderIdentity == nil || *lease.Spec.HolderIdentity != "holder-a" {
		t.Fatalf("lease holder = %v, want %q", lease.Spec.HolderIdentity, "holder-a")
	}
}

// TestAcquireLock_StoresOperationAnnotation verifies the operation argument
// lands on the Lease as its own annotation, separate from HolderIdentity
// (per the spec's lock-operation-detection decision), so status() can later
// read it back via lockOperation.
func TestAcquireLock_StoresOperationAnnotation(t *testing.T) {
	client := fake.NewSimpleClientset()

	if _, err := AcquireLock(context.Background(), client, "holder-a", OperationDeploy); err != nil {
		t.Fatalf("AcquireLock() error = %v, want nil", err)
	}

	lease, err := client.CoordinationV1().Leases(Namespace).Get(context.Background(), LockName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("expected lease %q to exist, got error: %v", LockName, err)
	}
	if got := lockOperation(lease); got != OperationDeploy {
		t.Fatalf("lockOperation() = %q, want %q", got, OperationDeploy)
	}
}

// TestAcquireLock_ScaleGetsItsOwnShorterLeaseDuration covers epic-2 retro
// Finding D: scale() must not be stuck with LockLeaseDuration's 10m
// worst-case blocked-window if its process is killed mid-hold -- it gets
// the much shorter ScaleLockLeaseDuration instead, while every other
// lifecycle-mutating operation still gets the full LockLeaseDuration.
func TestAcquireLock_ScaleGetsItsOwnShorterLeaseDuration(t *testing.T) {
	client := fake.NewSimpleClientset()

	if _, err := AcquireLock(context.Background(), client, "holder-a", OperationScale); err != nil {
		t.Fatalf("AcquireLock() error = %v, want nil", err)
	}

	lease, err := client.CoordinationV1().Leases(Namespace).Get(context.Background(), LockName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("expected lease %q to exist, got error: %v", LockName, err)
	}
	want := int32(ScaleLockLeaseDuration.Seconds())
	if lease.Spec.LeaseDurationSeconds == nil || *lease.Spec.LeaseDurationSeconds != want {
		t.Fatalf("lease LeaseDurationSeconds = %v, want %d (ScaleLockLeaseDuration)", lease.Spec.LeaseDurationSeconds, want)
	}
}

// TestAcquireLock_NonScaleOperationsKeepFullLeaseDuration is
// ScaleGetsItsOwnShorterLeaseDuration's converse: install/deploy/teardown
// must still get the full LockLeaseDuration, unaffected by scale()'s own
// carve-out.
func TestAcquireLock_NonScaleOperationsKeepFullLeaseDuration(t *testing.T) {
	for _, op := range []string{OperationInstall, OperationDeploy, OperationTeardown} {
		client := fake.NewSimpleClientset()

		if _, err := AcquireLock(context.Background(), client, "holder-a", op); err != nil {
			t.Fatalf("operation %q: AcquireLock() error = %v, want nil", op, err)
		}

		lease, err := client.CoordinationV1().Leases(Namespace).Get(context.Background(), LockName, metav1.GetOptions{})
		if err != nil {
			t.Fatalf("operation %q: expected lease %q to exist, got error: %v", op, LockName, err)
		}
		want := int32(LockLeaseDuration.Seconds())
		if lease.Spec.LeaseDurationSeconds == nil || *lease.Spec.LeaseDurationSeconds != want {
			t.Fatalf("operation %q: lease LeaseDurationSeconds = %v, want %d (LockLeaseDuration)", op, lease.Spec.LeaseDurationSeconds, want)
		}
	}
}

// TestAcquireLock_TakeoverUpdatesOperationAnnotation covers the expired-
// lease takeover path: it must overwrite the previous holder's operation
// annotation with the new caller's own, not leave the stale one in place.
func TestAcquireLock_TakeoverUpdatesOperationAnnotation(t *testing.T) {
	client := fake.NewSimpleClientset()

	expiredHolder := "crashed-holder"
	pastRenew := metav1.NewMicroTime(time.Now().Add(-2 * LockLeaseDuration))
	shortLease := int32(1)
	existing := &coordinationv1.Lease{
		ObjectMeta: metav1.ObjectMeta{
			Name:        LockName,
			Namespace:   Namespace,
			Annotations: map[string]string{lockOperationAnnotation: OperationInstall},
		},
		Spec: coordinationv1.LeaseSpec{
			HolderIdentity:       &expiredHolder,
			LeaseDurationSeconds: &shortLease,
			RenewTime:            &pastRenew,
		},
	}
	if _, err := client.CoordinationV1().Leases(Namespace).Create(context.Background(), existing, metav1.CreateOptions{}); err != nil {
		t.Fatalf("failed to seed expired lease: %v", err)
	}

	if _, err := AcquireLock(context.Background(), client, "holder-new", OperationTeardown); err != nil {
		t.Fatalf("AcquireLock() over expired lease error = %v, want nil", err)
	}

	lease, err := client.CoordinationV1().Leases(Namespace).Get(context.Background(), LockName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("expected lease %q to exist, got error: %v", LockName, err)
	}
	if got := lockOperation(lease); got != OperationTeardown {
		t.Fatalf("lockOperation() after takeover = %q, want %q (stale operation must not survive takeover)", got, OperationTeardown)
	}
}

func TestAcquireLock_SecondCallerIsRejectedWith409(t *testing.T) {
	client := fake.NewSimpleClientset()

	release, err := AcquireLock(context.Background(), client, "holder-a", "test-op")
	if err != nil {
		t.Fatalf("first AcquireLock() error = %v, want nil", err)
	}
	if release == nil {
		t.Fatal("first AcquireLock() release func = nil, want non-nil")
	}

	_, err = AcquireLock(context.Background(), client, "holder-b", "test-op")
	if err == nil {
		t.Fatal("second AcquireLock() error = nil, want AD-13's 409 conflict")
	}
	var lifecycleErr *LifecycleError
	if !errors.As(err, &lifecycleErr) {
		t.Fatalf("second AcquireLock() error = %v, want a *LifecycleError", err)
	}
	if lifecycleErr.HTTPStatus != 409 {
		t.Fatalf("HTTPStatus = %d, want 409", lifecycleErr.HTTPStatus)
	}
}

func TestAcquireLock_ReleaseThenReacquireSucceeds(t *testing.T) {
	client := fake.NewSimpleClientset()

	release, err := AcquireLock(context.Background(), client, "holder-a", "test-op")
	if err != nil {
		t.Fatalf("AcquireLock() error = %v, want nil", err)
	}
	if err := release(context.Background()); err != nil {
		t.Fatalf("release() error = %v, want nil", err)
	}

	if _, err := AcquireLock(context.Background(), client, "holder-b", "test-op"); err != nil {
		t.Fatalf("AcquireLock() after release error = %v, want nil", err)
	}
}

func TestAcquireLock_TakesOverExpiredLease(t *testing.T) {
	client := fake.NewSimpleClientset()

	expiredHolder := "crashed-holder"
	pastRenew := metav1.NewMicroTime(time.Now().Add(-2 * LockLeaseDuration))
	shortLease := int32(1) // seconds; long expired relative to pastRenew above

	existing := &coordinationv1.Lease{
		ObjectMeta: metav1.ObjectMeta{Name: LockName, Namespace: Namespace},
		Spec: coordinationv1.LeaseSpec{
			HolderIdentity:       &expiredHolder,
			LeaseDurationSeconds: &shortLease,
			RenewTime:            &pastRenew,
		},
	}
	if _, err := client.CoordinationV1().Leases(Namespace).Create(context.Background(), existing, metav1.CreateOptions{}); err != nil {
		t.Fatalf("failed to seed expired lease: %v", err)
	}

	release, err := AcquireLock(context.Background(), client, "holder-new", "test-op")
	if err != nil {
		t.Fatalf("AcquireLock() over expired lease error = %v, want nil", err)
	}
	if release == nil {
		t.Fatal("AcquireLock() release func = nil, want non-nil")
	}

	lease, err := client.CoordinationV1().Leases(Namespace).Get(context.Background(), LockName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("expected lease %q to exist, got error: %v", LockName, err)
	}
	if lease.Spec.HolderIdentity == nil || *lease.Spec.HolderIdentity != "holder-new" {
		t.Fatalf("lease holder = %v, want %q", lease.Spec.HolderIdentity, "holder-new")
	}
}

func TestAcquireLock_UnreachableClusterReturnsClearError(t *testing.T) {
	client := fake.NewSimpleClientset()
	client.PrependReactor("create", "leases", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("dial tcp 127.0.0.1:6443: connect: connection refused")
	})

	_, err := AcquireLock(context.Background(), client, "holder-a", "test-op")
	if err == nil {
		t.Fatal("AcquireLock() error = nil, want non-nil for a broken client")
	}
	var lifecycleErr *LifecycleError
	if errors.As(err, &lifecycleErr) {
		t.Fatalf("error = %v, want a plain connectivity error, not a LifecycleError", err)
	}
}

// TestAcquireLock_NamespaceTerminatingReturnsNotDeployedEnvelope covers
// epic-2 retro Finding E: a Lease Create rejected because the namespace
// itself is being deleted (e.g. scale() racing teardown()'s own
// fire-and-forget namespace deletion) must surface as AD-13's 404
// not_deployed envelope, matching patchReplicas' own apierrors.IsNotFound
// handling -- not a raw, unstructured error.
func TestAcquireLock_NamespaceTerminatingReturnsNotDeployedEnvelope(t *testing.T) {
	client := fake.NewSimpleClientset()
	leaseGR := schema.GroupResource{Group: "coordination.k8s.io", Resource: "leases"}
	client.PrependReactor("create", "leases", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(leaseGR, LockName,
			errors.New(`unable to create new content in namespace "cloudbench" because it is being terminated`))
	})

	_, err := AcquireLock(context.Background(), client, "holder-a", OperationScale)
	if err == nil {
		t.Fatal("AcquireLock() error = nil, want non-nil while the namespace is terminating")
	}
	var lifecycleErr *LifecycleError
	if !errors.As(err, &lifecycleErr) {
		t.Fatalf("error = %v, want a *LifecycleError", err)
	}
	if lifecycleErr.HTTPStatus != 404 || lifecycleErr.Code != "not_deployed" {
		t.Fatalf("error = %+v, want 404 not_deployed", lifecycleErr)
	}
}

// TestAcquireLock_GenericForbiddenErrorIsNotMisreportedAsNotDeployed is
// NamespaceTerminatingReturnsNotDeployedEnvelope's converse: a 403
// Forbidden that is a genuine RBAC permission problem, not a terminating
// namespace, must not be misclassified as AD-13's not_deployed envelope --
// isNamespaceTerminatingError requires the API server's own specific
// wording, not bare IsForbidden.
func TestAcquireLock_GenericForbiddenErrorIsNotMisreportedAsNotDeployed(t *testing.T) {
	client := fake.NewSimpleClientset()
	leaseGR := schema.GroupResource{Group: "coordination.k8s.io", Resource: "leases"}
	client.PrependReactor("create", "leases", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(leaseGR, LockName, errors.New("user cannot create resource"))
	})

	_, err := AcquireLock(context.Background(), client, "holder-a", OperationScale)
	if err == nil {
		t.Fatal("AcquireLock() error = nil, want non-nil for a genuine RBAC rejection")
	}
	var lifecycleErr *LifecycleError
	if errors.As(err, &lifecycleErr) {
		t.Fatalf("error = %v, want a plain wrapped error, not a not_deployed LifecycleError, for an unrelated Forbidden rejection", err)
	}
}

func TestReleaseLock_MissingLeaseIsNoOp(t *testing.T) {
	client := fake.NewSimpleClientset()

	release, err := AcquireLock(context.Background(), client, "holder-a", "test-op")
	if err != nil {
		t.Fatalf("AcquireLock() error = %v, want nil", err)
	}

	// Simulate the lease already having been removed out-of-band.
	if err := client.CoordinationV1().Leases(Namespace).Delete(context.Background(), LockName, metav1.DeleteOptions{}); err != nil {
		t.Fatalf("failed to pre-delete lease: %v", err)
	}

	if err := release(context.Background()); err != nil {
		t.Fatalf("release() on an already-deleted lease error = %v, want nil (no-op)", err)
	}
}

// TestReleaseLock_DoesNotDeleteLeaseTakenOverByAnotherHolder guards against
// a stale release() call (from a holder whose lease already expired and
// was reclaimed by someone else) deleting that other holder's now-active
// lock instead of safely no-op'ing.
func TestReleaseLock_DoesNotDeleteLeaseTakenOverByAnotherHolder(t *testing.T) {
	client := fake.NewSimpleClientset()

	releaseA, err := AcquireLock(context.Background(), client, "holder-a", "test-op")
	if err != nil {
		t.Fatalf("AcquireLock() error = %v, want nil", err)
	}

	// Age holder-a's lease past LockLeaseDuration without a real sleep,
	// then let holder-b take over through AcquireLock's normal path.
	existing, err := client.CoordinationV1().Leases(Namespace).Get(context.Background(), LockName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("failed to fetch seeded lease: %v", err)
	}
	pastRenew := metav1.NewMicroTime(time.Now().Add(-2 * LockLeaseDuration))
	existing.Spec.RenewTime = &pastRenew
	if _, err := client.CoordinationV1().Leases(Namespace).Update(context.Background(), existing, metav1.UpdateOptions{}); err != nil {
		t.Fatalf("failed to age the lease: %v", err)
	}

	if _, err := AcquireLock(context.Background(), client, "holder-b", "test-op"); err != nil {
		t.Fatalf("holder-b AcquireLock() over expired lease error = %v, want nil", err)
	}

	// holder-a's stale release must not delete holder-b's active lock.
	if err := releaseA(context.Background()); err != nil {
		t.Fatalf("releaseA() error = %v, want nil (should be a safe no-op)", err)
	}

	lease, err := client.CoordinationV1().Leases(Namespace).Get(context.Background(), LockName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("expected lease %q to still exist (held by holder-b), got error: %v", LockName, err)
	}
	if lease.Spec.HolderIdentity == nil || *lease.Spec.HolderIdentity != "holder-b" {
		t.Fatalf("lease holder after stale release = %v, want %q", lease.Spec.HolderIdentity, "holder-b")
	}
}

// TestAcquireLock_RetriesCreateWhenExpiredLeaseDeletedConcurrently covers
// the takeover path's Update racing a concurrent delete of the same
// expired lease: Update must fail NotFound (not some other error), and
// AcquireLock must retry via Create rather than surfacing a spurious
// error for a lock nobody actually holds any more.
func TestAcquireLock_RetriesCreateWhenExpiredLeaseDeletedConcurrently(t *testing.T) {
	client := fake.NewSimpleClientset()

	expiredHolder := "crashed-holder"
	pastRenew := metav1.NewMicroTime(time.Now().Add(-2 * LockLeaseDuration))
	shortLease := int32(1)
	existing := &coordinationv1.Lease{
		ObjectMeta: metav1.ObjectMeta{Name: LockName, Namespace: Namespace},
		Spec: coordinationv1.LeaseSpec{
			HolderIdentity:       &expiredHolder,
			LeaseDurationSeconds: &shortLease,
			RenewTime:            &pastRenew,
		},
	}
	if _, err := client.CoordinationV1().Leases(Namespace).Create(context.Background(), existing, metav1.CreateOptions{}); err != nil {
		t.Fatalf("failed to seed expired lease: %v", err)
	}

	// Simulate another process deleting the expired lease between this
	// call's Get and its Update: fail the first Update attempt with
	// NotFound (after actually removing the object, so the retried Create
	// sees a genuinely empty tracker state, matching what a real API
	// server would do). The removal goes through client.Tracker()
	// directly rather than another client.CoordinationV1() call: the fake
	// Clientset's reactor chain runs under a non-reentrant lock, so
	// issuing a second top-level client call from inside this reactor
	// would deadlock against itself.
	updateAttempts := 0
	client.PrependReactor("update", "leases", func(action k8stesting.Action) (bool, runtime.Object, error) {
		updateAttempts++
		if updateAttempts == 1 {
			gvr := coordinationv1.SchemeGroupVersion.WithResource("leases")
			_ = client.Tracker().Delete(gvr, Namespace, LockName)
			return true, nil, apierrors.NewNotFound(coordinationv1.Resource("leases"), LockName)
		}
		return false, nil, nil
	})

	release, err := AcquireLock(context.Background(), client, "holder-new", "test-op")
	if err != nil {
		t.Fatalf("AcquireLock() error = %v, want nil (should retry via Create)", err)
	}
	if release == nil {
		t.Fatal("AcquireLock() release func = nil, want non-nil")
	}

	lease, err := client.CoordinationV1().Leases(Namespace).Get(context.Background(), LockName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("expected lease %q to exist after retry, got error: %v", LockName, err)
	}
	if lease.Spec.HolderIdentity == nil || *lease.Spec.HolderIdentity != "holder-new" {
		t.Fatalf("lease holder = %v, want %q", lease.Spec.HolderIdentity, "holder-new")
	}
}
