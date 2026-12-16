package k8sclient

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

// scaledDeploymentFixture is a minimal Deployment fixture for scale()'s own
// tests -- mirrors status_test.go's deploymentFixture but only needs a
// starting replica count, not a ready count.
func scaledDeploymentFixture(name string, replicas int32) *appsv1.Deployment {
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: Namespace},
		Spec:       appsv1.DeploymentSpec{Replicas: &replicas},
	}
}

// -- validation: before the lock is ever touched --

// TestScaleWith_UnknownServiceReturns404AndSkipsLock covers the unknown-
// service row of the spec's I/O matrix: an unrecognized service_id (not one
// of frontend/catalog/checkout/orders) is rejected before the lifecycle
// lock is even acquired, mirroring DeployWith's own
// prerequisites-before-lock ordering.
func TestScaleWith_UnknownServiceReturns404AndSkipsLock(t *testing.T) {
	client := fake.NewSimpleClientset(scaledDeploymentFixture("catalog", 1))

	err := ScaleWith(context.Background(), client, "bogus", 2, "holder-a")
	if err == nil {
		t.Fatal("ScaleWith() error = nil, want AD-13's 404 for an unknown service")
	}
	var lifecycleErr *LifecycleError
	if !errors.As(err, &lifecycleErr) {
		t.Fatalf("error = %v, want a *LifecycleError", err)
	}
	if lifecycleErr.HTTPStatus != 404 {
		t.Fatalf("HTTPStatus = %d, want 404", lifecycleErr.HTTPStatus)
	}
	if lifecycleErr.Code != "unknown_service" {
		t.Fatalf("Code = %q, want %q", lifecycleErr.Code, "unknown_service")
	}
	if _, lockErr := client.CoordinationV1().Leases(Namespace).Get(context.Background(), LockName, metav1.GetOptions{}); lockErr == nil {
		t.Fatal("expected no lock to have been acquired for an unknown service")
	}
}

// TestScaleWith_KnownK8sResourceButNotADomainServiceReturns404 confirms the
// 404 covers any service_id outside the four recognized domain services,
// even one that names a real (but non-scalable) cluster resource -- e.g.
// "postgres-catalog", per the spec's I/O matrix.
func TestScaleWith_KnownK8sResourceButNotADomainServiceReturns404(t *testing.T) {
	client := fake.NewSimpleClientset()

	err := ScaleWith(context.Background(), client, "postgres-catalog", 2, "holder-a")
	var lifecycleErr *LifecycleError
	if !errors.As(err, &lifecycleErr) || lifecycleErr.HTTPStatus != 404 {
		t.Fatalf("error = %v, want AD-13's 404", err)
	}
}

// TestScaleWith_NegativeReplicasReturns400AndSkipsLock covers the
// negative-replicas row of the spec's I/O matrix.
func TestScaleWith_NegativeReplicasReturns400AndSkipsLock(t *testing.T) {
	client := fake.NewSimpleClientset(scaledDeploymentFixture("catalog", 1))

	err := ScaleWith(context.Background(), client, "catalog", -1, "holder-a")
	if err == nil {
		t.Fatal("ScaleWith() error = nil, want AD-13's 400 for a negative replica count")
	}
	var lifecycleErr *LifecycleError
	if !errors.As(err, &lifecycleErr) {
		t.Fatalf("error = %v, want a *LifecycleError", err)
	}
	if lifecycleErr.HTTPStatus != 400 {
		t.Fatalf("HTTPStatus = %d, want 400", lifecycleErr.HTTPStatus)
	}
	if lifecycleErr.Code != "invalid_replicas" {
		t.Fatalf("Code = %q, want %q", lifecycleErr.Code, "invalid_replicas")
	}
	if _, lockErr := client.CoordinationV1().Leases(Namespace).Get(context.Background(), LockName, metav1.GetOptions{}); lockErr == nil {
		t.Fatal("expected no lock to have been acquired for a negative replica count")
	}

	dep, getErr := client.AppsV1().Deployments(Namespace).Get(context.Background(), "catalog", metav1.GetOptions{})
	if getErr != nil {
		t.Fatalf("unexpected error re-fetching deployment: %v", getErr)
	}
	if dep.Spec.Replicas == nil || *dep.Spec.Replicas != 1 {
		t.Fatalf("deployment replicas = %v, want unchanged at 1", dep.Spec.Replicas)
	}
}

// -- zero is a valid replica count --

// TestScaleWith_ZeroReplicasIsAccepted covers the spec's explicit AC/matrix
// row: scale(service_id, 0) must be accepted, not rejected the way a
// negative count is.
func TestScaleWith_ZeroReplicasIsAccepted(t *testing.T) {
	client := fake.NewSimpleClientset(scaledDeploymentFixture("catalog", 3))

	if err := ScaleWith(context.Background(), client, "catalog", 0, "holder-a"); err != nil {
		t.Fatalf("ScaleWith() error = %v, want nil for replicas=0", err)
	}

	dep, getErr := client.AppsV1().Deployments(Namespace).Get(context.Background(), "catalog", metav1.GetOptions{})
	if getErr != nil {
		t.Fatalf("unexpected error fetching deployment: %v", getErr)
	}
	if dep.Spec.Replicas == nil || *dep.Spec.Replicas != 0 {
		t.Fatalf("deployment replicas = %v, want 0", dep.Spec.Replicas)
	}
}

// -- lock already held --

// TestScaleWith_LockHeldReturns409AndSkipsPatch covers the
// concurrent-lifecycle-op row of the spec's I/O matrix: scale() called
// while another lifecycle-mutating operation already holds the lock is
// rejected with AD-13's 409, and the Deployment is left untouched.
func TestScaleWith_LockHeldReturns409AndSkipsPatch(t *testing.T) {
	client := fake.NewSimpleClientset(scaledDeploymentFixture("catalog", 1))

	release, err := AcquireLock(context.Background(), client, "someone-else", OperationDeploy)
	if err != nil {
		t.Fatalf("failed to seed a held lock: %v", err)
	}
	defer func() { _ = release(context.Background()) }()

	err = ScaleWith(context.Background(), client, "catalog", 3, "holder-a")
	if err == nil {
		t.Fatal("ScaleWith() error = nil, want AD-13's 409 conflict")
	}
	var lifecycleErr *LifecycleError
	if !errors.As(err, &lifecycleErr) {
		t.Fatalf("error = %v, want a *LifecycleError", err)
	}
	if lifecycleErr.HTTPStatus != 409 {
		t.Fatalf("HTTPStatus = %d, want 409", lifecycleErr.HTTPStatus)
	}
	if lifecycleErr.Code != "lifecycle_operation_in_progress" {
		t.Fatalf("Code = %q, want %q", lifecycleErr.Code, "lifecycle_operation_in_progress")
	}

	dep, getErr := client.AppsV1().Deployments(Namespace).Get(context.Background(), "catalog", metav1.GetOptions{})
	if getErr != nil {
		t.Fatalf("unexpected error re-fetching deployment: %v", getErr)
	}
	if dep.Spec.Replicas == nil || *dep.Spec.Replicas != 1 {
		t.Fatalf("deployment replicas = %v, want unchanged at 1", dep.Spec.Replicas)
	}
}

// -- happy path --

// TestScaleWith_HappyPathPatchesReplicas covers AC1: scale("catalog", 3)
// against a deployed target updates its Deployment's .spec.replicas to 3,
// and releases the lock afterward.
func TestScaleWith_HappyPathPatchesReplicas(t *testing.T) {
	client := fake.NewSimpleClientset(scaledDeploymentFixture("catalog", 1))

	if err := ScaleWith(context.Background(), client, "catalog", 3, "holder-a"); err != nil {
		t.Fatalf("ScaleWith() error = %v, want nil", err)
	}

	dep, getErr := client.AppsV1().Deployments(Namespace).Get(context.Background(), "catalog", metav1.GetOptions{})
	if getErr != nil {
		t.Fatalf("unexpected error fetching deployment: %v", getErr)
	}
	if dep.Spec.Replicas == nil || *dep.Spec.Replicas != 3 {
		t.Fatalf("deployment replicas = %v, want 3", dep.Spec.Replicas)
	}

	if _, lockErr := client.CoordinationV1().Leases(Namespace).Get(context.Background(), LockName, metav1.GetOptions{}); lockErr == nil {
		t.Fatal("expected the lifecycle lock lease to have been released")
	} else if !apierrors.IsNotFound(lockErr) {
		t.Fatalf("unexpected error checking lock release: %v", lockErr)
	}
}

// TestScaleWith_AllFourDomainServicesAreScalable exercises each of the four
// recognized service_id values against its own Deployment fixture, per the
// spec's Always constraint ("only the four domain service names").
func TestScaleWith_AllFourDomainServicesAreScalable(t *testing.T) {
	for _, name := range []string{"frontend", "catalog", "checkout", "orders"} {
		t.Run(name, func(t *testing.T) {
			client := fake.NewSimpleClientset(scaledDeploymentFixture(name, 1))

			if err := ScaleWith(context.Background(), client, name, 5, "holder-a"); err != nil {
				t.Fatalf("ScaleWith(%q) error = %v, want nil", name, err)
			}

			dep, getErr := client.AppsV1().Deployments(Namespace).Get(context.Background(), name, metav1.GetOptions{})
			if getErr != nil {
				t.Fatalf("unexpected error fetching deployment %q: %v", name, getErr)
			}
			if dep.Spec.Replicas == nil || *dep.Spec.Replicas != 5 {
				t.Fatalf("deployment %q replicas = %v, want 5", name, dep.Spec.Replicas)
			}
		})
	}
}

// -- not yet deployed --

// TestScaleWith_TargetNotDeployedReturns404 covers the "not yet deployed"
// row of the spec's I/O matrix: scale() called before deploy() has ever
// created the target Deployment is rejected with AD-13's 404, and the lock
// is still released afterward (not left held).
func TestScaleWith_TargetNotDeployedReturns404(t *testing.T) {
	client := fake.NewSimpleClientset() // no Deployments at all

	err := ScaleWith(context.Background(), client, "catalog", 2, "holder-a")
	if err == nil {
		t.Fatal("ScaleWith() error = nil, want AD-13's 404 for a target that doesn't exist yet")
	}
	var lifecycleErr *LifecycleError
	if !errors.As(err, &lifecycleErr) {
		t.Fatalf("error = %v, want a *LifecycleError", err)
	}
	if lifecycleErr.HTTPStatus != 404 {
		t.Fatalf("HTTPStatus = %d, want 404", lifecycleErr.HTTPStatus)
	}
	if lifecycleErr.Code != "not_deployed" {
		t.Fatalf("Code = %q, want %q", lifecycleErr.Code, "not_deployed")
	}

	// The lock must still have been released despite the patch failing, so
	// a retry (e.g. after running deploy()) doesn't hit a spurious 409.
	if _, lockErr := client.CoordinationV1().Leases(Namespace).Get(context.Background(), LockName, metav1.GetOptions{}); lockErr == nil {
		t.Fatal("expected the lifecycle lock lease to have been released even though the patch failed")
	} else if !apierrors.IsNotFound(lockErr) {
		t.Fatalf("unexpected error checking lock release: %v", lockErr)
	}
}

// -- lock release on failure --

// TestScaleWith_ReleasesLockOnPatchFailure mirrors
// TestDeployWith_ReleasesLockOnHelmFailure/
// TestTeardownWith_ReleasesLockOnUninstallFailure: the lock must be
// released even when the patch itself fails for a reason other than
// not-found, so a retry doesn't hit a spurious 409.
func TestScaleWith_ReleasesLockOnPatchFailure(t *testing.T) {
	client := fake.NewSimpleClientset(scaledDeploymentFixture("catalog", 1))
	client.PrependReactor("patch", "deployments", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("dial tcp 127.0.0.1:6443: connect: connection refused")
	})

	err := ScaleWith(context.Background(), client, "catalog", 3, "holder-a")
	if err == nil {
		t.Fatal("ScaleWith() error = nil, want the patch error to propagate")
	}
	var lifecycleErr *LifecycleError
	if errors.As(err, &lifecycleErr) {
		t.Fatalf("error = %v, want a plain error, not a *LifecycleError (this is a transport failure, not a clean not-found)", err)
	}

	if _, lockErr := client.CoordinationV1().Leases(Namespace).Get(context.Background(), LockName, metav1.GetOptions{}); lockErr == nil {
		t.Fatal("expected the lifecycle lock lease to have been released even after a patch failure")
	} else if !apierrors.IsNotFound(lockErr) {
		t.Fatalf("unexpected error checking lock release: %v", lockErr)
	}
}

// -- list-drift guard --

// TestScalableServices_CoversComponentDeploymentsDomainServices is a cheap
// tripwire against scalableServices (this file) and componentDeployments
// (status.go) -- two independently maintained lists of domain-service names
// (per the spec's Design Notes, no canonical shared list exists yet)
// silently drifting further apart. It doesn't unify them, only catches the
// case that would actually bite: componentDeployments naming a domain
// service scale() doesn't recognize, which would make status() claim to
// track a service scale() can never touch.
func TestScalableServices_CoversComponentDeploymentsDomainServices(t *testing.T) {
	for _, name := range componentDeployments {
		if name == "control-plane" {
			continue // not a domain service; scale() deliberately excludes it
		}
		if !scalableServices[name] {
			t.Errorf("componentDeployments contains %q, but scalableServices does not recognize it as scalable -- the two domain-service lists have drifted", name)
		}
	}
}

// TestComponentDeployments_CoversEveryScalableService is the other half of
// the tripwire above, and the half whose absence let the two lists sit
// wrong: checking only that componentDeployments is a subset of
// scalableServices passes trivially when componentDeployments is missing
// domain services entirely, which is how status() came to report readiness
// for only control-plane/frontend while scale() could patch four services.
// A service scale() can patch that status() never reports is a real gap --
// `scale catalog` tells the operator to check `lifecycle status`, and
// before this held, catalog was simply not in the answer.
func TestComponentDeployments_CoversEveryScalableService(t *testing.T) {
	monitored := map[string]bool{}
	for _, name := range componentDeployments {
		monitored[name] = true
	}
	for name := range scalableServices {
		if !monitored[name] {
			t.Errorf("scalableServices has %q, but componentDeployments does not monitor it -- status() cannot report a service scale() can patch", name)
		}
	}
	if !monitored["control-plane"] {
		t.Error(`componentDeployments is missing "control-plane" -- status() must always report the control plane's own readiness`)
	}
}

// -- the autoscaler-owned guard (CAP-5, Story 8.8) --

// currentReplicas reads a Deployment's .spec.replicas, failing the test if
// it cannot.
func currentReplicas(t *testing.T, client *fake.Clientset, name string) int32 {
	t.Helper()
	dep, err := client.AppsV1().Deployments(Namespace).Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get deployment %q: %v", name, err)
	}
	if dep.Spec.Replicas == nil {
		t.Fatalf("deployment %q has a nil .spec.replicas", name)
	}
	return *dep.Spec.Replicas
}

// TestScaleWith_AutoscalerOwnedReturns409LeavingReplicasAndLockUntouched
// covers the "scale while set" row of the spec's I/O matrix and the
// story's first acceptance criterion, for each of the four domain
// services: the refusal is AD-13's 409 `autoscaler_owned`, the
// Deployment's replicas are unchanged, and the lifecycle Lease was never
// created -- the guard sits before AcquireLock, so a refused scale never
// churns the lock.
func TestScaleWith_AutoscalerOwnedReturns409LeavingReplicasAndLockUntouched(t *testing.T) {
	setAt := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	for _, service := range []string{"frontend", "catalog", "checkout", "orders"} {
		t.Run(service, func(t *testing.T) {
			client := fake.NewSimpleClientset(
				scaledDeploymentFixture(service, 1),
				autoscalerOwnedMarker(map[string]string{autoscalerOwnedSetAtKey: setAt.Format(time.RFC3339)}),
			)

			err := ScaleWith(context.Background(), client, service, 3, "holder-a")
			if err == nil {
				t.Fatal("ScaleWith() error = nil, want AD-13's 409 for the autoscaler-owned flag")
			}
			var lifecycleErr *LifecycleError
			if !errors.As(err, &lifecycleErr) {
				t.Fatalf("error = %v, want a *LifecycleError", err)
			}
			if lifecycleErr.HTTPStatus != 409 {
				t.Fatalf("HTTPStatus = %d, want 409", lifecycleErr.HTTPStatus)
			}
			if lifecycleErr.Code != "autoscaler_owned" {
				t.Fatalf("Code = %q, want %q", lifecycleErr.Code, "autoscaler_owned")
			}
			if !strings.Contains(lifecycleErr.Message, setAt.Format(time.RFC3339)) {
				t.Errorf("Message = %q, want it to name the flag's setAt %q", lifecycleErr.Message, setAt.Format(time.RFC3339))
			}

			if got := currentReplicas(t, client, service); got != 1 {
				t.Fatalf("replicas = %d, want the original 1 left untouched by a refused scale", got)
			}
			if _, lockErr := client.CoordinationV1().Leases(Namespace).Get(context.Background(), LockName, metav1.GetOptions{}); lockErr == nil {
				t.Fatal("the lifecycle Lease exists, want a refused scale never to acquire or take over the lock")
			}
		})
	}
}

// TestScaleWith_MalformedAutoscalerOwnedMarkerStillRefuses is the
// fail-safe: a marker nobody can parse is still evidence that someone set
// the flag, so it must deny the scale rather than read as permission.
func TestScaleWith_MalformedAutoscalerOwnedMarkerStillRefuses(t *testing.T) {
	client := fake.NewSimpleClientset(
		scaledDeploymentFixture("catalog", 2),
		autoscalerOwnedMarker(map[string]string{autoscalerOwnedSetAtKey: "not-a-timestamp"}),
	)

	err := ScaleWith(context.Background(), client, "catalog", 5, "holder-a")
	var lifecycleErr *LifecycleError
	if !errors.As(err, &lifecycleErr) || lifecycleErr.HTTPStatus != 409 || lifecycleErr.Code != "autoscaler_owned" {
		t.Fatalf("error = %v, want 409 autoscaler_owned for a malformed marker", err)
	}
	if got := currentReplicas(t, client, "catalog"); got != 2 {
		t.Fatalf("replicas = %d, want the original 2 untouched", got)
	}
}

// TestScaleWith_MarkerReadFailureRefusesTheScale confirms the guard fails
// closed: if the marker cannot be read at all, the scale does not proceed
// on the optimistic assumption that nothing owns replicas.
func TestScaleWith_MarkerReadFailureRefusesTheScale(t *testing.T) {
	client := fake.NewSimpleClientset(scaledDeploymentFixture("catalog", 2))
	client.PrependReactor("get", "configmaps", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("dial tcp 127.0.0.1:6443: connect: connection refused")
	})

	if err := ScaleWith(context.Background(), client, "catalog", 5, "holder-a"); err == nil {
		t.Fatal("ScaleWith() error = nil, want the marker read failure to refuse the scale")
	}
	if got := currentReplicas(t, client, "catalog"); got != 2 {
		t.Fatalf("replicas = %d, want the original 2 untouched", got)
	}
	if _, lockErr := client.CoordinationV1().Leases(Namespace).Get(context.Background(), LockName, metav1.GetOptions{}); lockErr == nil {
		t.Fatal("the lifecycle Lease exists, want no lock taken when the guard could not decide")
	}
}

// TestScaleWith_GuardRunsAfterTheCheapValidations pins the guard's place
// in ScaleWith's order: the 404/400 validations keep their current meaning
// and still win, because a malformed request is malformed regardless of
// who owns replicas.
func TestScaleWith_GuardRunsAfterTheCheapValidations(t *testing.T) {
	marker := autoscalerOwnedMarker(map[string]string{autoscalerOwnedSetAtKey: time.Now().UTC().Format(time.RFC3339)})

	t.Run("unknown service still 404", func(t *testing.T) {
		client := fake.NewSimpleClientset(marker.DeepCopy())
		err := ScaleWith(context.Background(), client, "bogus", 2, "holder-a")
		var lifecycleErr *LifecycleError
		if !errors.As(err, &lifecycleErr) || lifecycleErr.Code != "unknown_service" {
			t.Fatalf("error = %v, want 404 unknown_service even with the flag set", err)
		}
	})

	t.Run("negative replicas still 400", func(t *testing.T) {
		client := fake.NewSimpleClientset(scaledDeploymentFixture("catalog", 1), marker.DeepCopy())
		err := ScaleWith(context.Background(), client, "catalog", -1, "holder-a")
		var lifecycleErr *LifecycleError
		if !errors.As(err, &lifecycleErr) || lifecycleErr.Code != "invalid_replicas" {
			t.Fatalf("error = %v, want 400 invalid_replicas even with the flag set", err)
		}
	})
}

// TestScaleWith_ClearFlagScalesExactlyAsBefore covers the "scale while
// clear" row: with the flag clear (and, below, after it is cleared), the
// patch goes through unchanged.
func TestScaleWith_ClearFlagScalesExactlyAsBefore(t *testing.T) {
	client := fake.NewSimpleClientset(
		scaledDeploymentFixture("catalog", 1),
		autoscalerOwnedMarker(map[string]string{autoscalerOwnedSetAtKey: time.Now().UTC().Format(time.RFC3339)}),
	)

	if err := ScaleWith(context.Background(), client, "catalog", 3, "holder-a"); err == nil {
		t.Fatal("ScaleWith() error = nil while the flag was set, want a refusal")
	}
	if _, err := ClearAutoscalerOwnedWith(context.Background(), client); err != nil {
		t.Fatalf("ClearAutoscalerOwnedWith() error = %v, want nil", err)
	}

	if err := ScaleWith(context.Background(), client, "catalog", 3, "holder-a"); err != nil {
		t.Fatalf("ScaleWith() error = %v after clearing the flag, want nil", err)
	}
	if got := currentReplicas(t, client, "catalog"); got != 3 {
		t.Fatalf("replicas = %d, want 3 patched once the flag was clear", got)
	}
}
