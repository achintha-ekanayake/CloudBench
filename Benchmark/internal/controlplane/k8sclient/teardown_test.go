package k8sclient

import (
	"context"
	"errors"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

// -- namespace not found: AD-13 404 --

// TestTeardownWith_NamespaceNotFoundReturns404AndSkipsLock covers AC2 under
// the spec's amended not-deployed-semantics decision: teardown() called
// when the cloudbench namespace doesn't exist returns AD-13's 404 envelope
// rather than crashing, and does so before ever touching the lifecycle
// lock, checking the release, or attempting a Helm uninstall.
func TestTeardownWith_NamespaceNotFoundReturns404AndSkipsLock(t *testing.T) {
	client := fake.NewSimpleClientset() // nothing deployed at all, no namespace
	rel := &mockReleaser{existsResult: false}

	err := TeardownWith(context.Background(), client, rel, "holder-a")
	if err == nil {
		t.Fatal("TeardownWith() error = nil, want AD-13's 404 for a namespace that doesn't exist")
	}
	var lifecycleErr *LifecycleError
	if !errors.As(err, &lifecycleErr) {
		t.Fatalf("error = %v, want a *LifecycleError", err)
	}
	if lifecycleErr.HTTPStatus != 404 {
		t.Fatalf("HTTPStatus = %d, want 404", lifecycleErr.HTTPStatus)
	}
	if rel.existsCalls != 0 || rel.uninstallCalls != 0 {
		t.Fatalf("existsCalls/uninstallCalls = %d/%d, want 0/0 when the namespace doesn't exist", rel.existsCalls, rel.uninstallCalls)
	}
	if _, lockErr := client.CoordinationV1().Leases(Namespace).Get(context.Background(), LockName, metav1.GetOptions{}); lockErr == nil {
		t.Fatal("expected no lock to have been acquired when the namespace doesn't exist")
	}
}

// TestTeardownWith_PropagatesNamespaceCheckError confirms a failure
// checking the namespace's existence (as opposed to a clean NotFound)
// surfaces as a plain error, not a false 404.
func TestTeardownWith_PropagatesNamespaceCheckError(t *testing.T) {
	client := fake.NewSimpleClientset()
	client.PrependReactor("get", "namespaces", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("dial tcp 127.0.0.1:6443: connect: connection refused")
	})
	rel := &mockReleaser{existsResult: false}

	err := TeardownWith(context.Background(), client, rel, "holder-a")
	if err == nil {
		t.Fatal("TeardownWith() error = nil, want the namespace-check error to propagate")
	}
	var lifecycleErr *LifecycleError
	if errors.As(err, &lifecycleErr) {
		t.Fatalf("error = %v, want a plain error, not AD-13's 404 (this is a check failure, not a clean not-found)", err)
	}
}

// TestTeardownWith_NamespaceExistsButReleaseAlreadyGone covers AC3: a
// retried teardown() after a prior partial failure (Helm uninstall
// succeeded, namespace delete didn't) must tolerate the release already
// being gone -- skip uninstall() rather than erroring or 404ing -- and
// still complete the namespace deletion, per the spec's amended
// not-deployed-semantics decision (self-healing retry).
func TestTeardownWith_NamespaceExistsButReleaseAlreadyGone(t *testing.T) {
	client := fullyInstalledClient() // namespace (+ install()'s prerequisites) present
	rel := &mockReleaser{existsResult: false}

	if err := TeardownWith(context.Background(), client, rel, "holder-a"); err != nil {
		t.Fatalf("TeardownWith() error = %v, want nil", err)
	}
	if rel.uninstallCalls != 0 {
		t.Fatalf("uninstallCalls = %d, want 0 (release already gone, must be skipped not errored)", rel.uninstallCalls)
	}
	if _, nsErr := client.CoreV1().Namespaces().Get(context.Background(), Namespace, metav1.GetOptions{}); nsErr == nil {
		t.Fatal("expected the cloudbench namespace to have been deleted despite the release already being gone")
	} else if !apierrors.IsNotFound(nsErr) {
		t.Fatalf("unexpected error checking namespace deletion: %v", nsErr)
	}
}

// -- lock already held: AD-13 409 --

// TestTeardownWith_LockHeldReturns409AndSkipsUninstall covers AC4: a
// lifecycle-mutating operation already holding the lock causes teardown()
// to be rejected with AD-13's 409 (checked after the namespace-exists gate
// passes, but before the release's own existence is even consulted),
// without uninstalling anything or deleting the namespace.
func TestTeardownWith_LockHeldReturns409AndSkipsUninstall(t *testing.T) {
	client := fullyInstalledClient()

	release, err := AcquireLock(context.Background(), client, "someone-else", OperationDeploy)
	if err != nil {
		t.Fatalf("failed to seed a held lock: %v", err)
	}
	defer func() { _ = release(context.Background()) }()

	rel := &mockReleaser{existsResult: true}
	err = TeardownWith(context.Background(), client, rel, "holder-a")
	if err == nil {
		t.Fatal("TeardownWith() error = nil, want AD-13's 409 conflict")
	}
	var lifecycleErr *LifecycleError
	if !errors.As(err, &lifecycleErr) {
		t.Fatalf("error = %v, want a *LifecycleError", err)
	}
	if lifecycleErr.HTTPStatus != 409 {
		t.Fatalf("HTTPStatus = %d, want 409", lifecycleErr.HTTPStatus)
	}
	if rel.existsCalls != 0 || rel.uninstallCalls != 0 {
		t.Fatalf("existsCalls/uninstallCalls = %d/%d, want 0/0 when the lock is held", rel.existsCalls, rel.uninstallCalls)
	}
	if _, nsErr := client.CoreV1().Namespaces().Get(context.Background(), Namespace, metav1.GetOptions{}); nsErr != nil {
		t.Fatalf("namespace unexpectedly missing after a rejected teardown: %v", nsErr)
	}
}

// -- happy path --

// TestTeardownWith_HappyPathUninstallsAndDeletesNamespace covers AC1: a
// successful teardown() uninstalls the Helm release, deletes the cloudbench
// namespace, and leaves the lifecycle lock released (its Lease gone too --
// asserted directly rather than relying on the namespace-deletion cascade,
// which the fake clientset doesn't simulate).
func TestTeardownWith_HappyPathUninstallsAndDeletesNamespace(t *testing.T) {
	client := fullyInstalledClient()
	rel := &mockReleaser{existsResult: true}

	if err := TeardownWith(context.Background(), client, rel, "holder-a"); err != nil {
		t.Fatalf("TeardownWith() error = %v, want nil", err)
	}
	if rel.uninstallCalls != 1 {
		t.Fatalf("uninstallCalls = %d, want 1", rel.uninstallCalls)
	}

	if _, nsErr := client.CoreV1().Namespaces().Get(context.Background(), Namespace, metav1.GetOptions{}); nsErr == nil {
		t.Fatal("expected the cloudbench namespace to have been deleted")
	} else if !apierrors.IsNotFound(nsErr) {
		t.Fatalf("unexpected error checking namespace deletion: %v", nsErr)
	}

	if _, lockErr := client.CoordinationV1().Leases(Namespace).Get(context.Background(), LockName, metav1.GetOptions{}); lockErr == nil {
		t.Fatal("expected the lifecycle lock lease to have been released/deleted")
	} else if !apierrors.IsNotFound(lockErr) {
		t.Fatalf("unexpected error checking lock release: %v", lockErr)
	}
}

// -- lock release on failure --

// TestTeardownWith_ReleasesLockOnUninstallFailure mirrors
// TestDeployWith_ReleasesLockOnHelmFailure: the lock must be released even
// when the Helm uninstall itself fails, so a retry doesn't hit a spurious
// 409.
func TestTeardownWith_ReleasesLockOnUninstallFailure(t *testing.T) {
	client := fullyInstalledClient()
	rel := &mockReleaser{existsResult: true, uninstallErr: errors.New("helm uninstall failed")}

	err := TeardownWith(context.Background(), client, rel, "holder-a")
	if err == nil {
		t.Fatal("TeardownWith() error = nil, want the uninstall error to propagate")
	}

	rel2 := &mockReleaser{existsResult: true}
	if err := TeardownWith(context.Background(), client, rel2, "holder-b"); err != nil {
		t.Fatalf("second TeardownWith() error = %v, want nil (lock should have been released even after a Helm failure)", err)
	}
}

// -- namespace delete error propagation --

// TestTeardownWith_PropagatesNamespaceDeleteError confirms a failure
// deleting the namespace surfaces as an error (rather than being silently
// swallowed) and that it only happens after a successful Helm uninstall,
// per teardown.go's uninstall-then-delete-namespace ordering.
func TestTeardownWith_PropagatesNamespaceDeleteError(t *testing.T) {
	client := fullyInstalledClient()
	client.PrependReactor("delete", "namespaces", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("dial tcp 127.0.0.1:6443: connect: connection refused")
	})
	rel := &mockReleaser{existsResult: true}

	err := TeardownWith(context.Background(), client, rel, "holder-a")
	if err == nil {
		t.Fatal("TeardownWith() error = nil, want the namespace-delete error to propagate")
	}
	if rel.uninstallCalls != 1 {
		t.Fatalf("uninstallCalls = %d, want 1 (uninstall must run before the namespace delete)", rel.uninstallCalls)
	}
}

// -- deleteNamespace idempotency --

// TestDeleteNamespace_AlreadyGoneIsNotAnError covers a repeat teardown()
// racing a namespace still finishing termination from a prior one: deleting
// an already-absent namespace must succeed, not error.
func TestDeleteNamespace_AlreadyGoneIsNotAnError(t *testing.T) {
	client := fake.NewSimpleClientset() // no namespace at all
	if err := deleteNamespace(context.Background(), client); err != nil {
		t.Fatalf("deleteNamespace() error = %v, want nil for an already-absent namespace", err)
	}
}
