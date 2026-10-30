package k8sclient

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
)

// scalableServices is scale()'s own local list of the four domain service
// names it accepts -- their literal, unprefixed Deployment names (AD-20),
// matching the chart's own catalog/checkout/orders/frontend Deployments
// (deploy/helm/cloudbench-benchmark/templates/). Per the spec's Design
// Notes, no canonical list of the four domain service names exists
// elsewhere yet; a later epic can share this one if needed. control-plane
// is deliberately excluded: it is never a scale() target.
var scalableServices = map[string]bool{
	"frontend": true,
	"catalog":  true,
	"checkout": true,
	"orders":   true,
}

// IsScalableService reports whether serviceID is one of the four domain
// services scale() accepts, reading the one list above rather than letting
// a caller declare a second copy of it.
//
// It exists for a caller that has to reject an unknown service BEFORE it
// starts a long operation, which ScaleWith's own check cannot do for it:
// CAP-4's episode reset (internal/episode) fires its scale a full
// threshold window into a minutes-long warm wait, and fires none at all
// when the service is already at the requested replica count -- so
// deferring the name check to ScaleWith would report an unknown service
// after the wait, or never. The refusal itself still uses
// NewUnknownServiceError, so there is one list and one envelope.
func IsScalableService(serviceID string) bool {
	return scalableServices[serviceID]
}

// Scale runs Lifecycle's scale() step end-to-end against a real cluster: it
// loads the kubeconfig and delegates validation, locking, and the
// Deployment patch to ScaleWith. Unlike Deploy/Teardown, it never touches
// Helm (AD-10): the target Deployment is patched directly via client-go, so
// a later deploy() re-run (which omits .spec.replicas from every rendered
// template) never reverts the change.
func Scale(ctx context.Context, kubeconfigPath, serviceID string, replicas int32) error {
	cfg, err := LoadConfig(kubeconfigPath)
	if err != nil {
		return err
	}
	client, err := NewClient(cfg)
	if err != nil {
		return err
	}

	holder := fmt.Sprintf("control-plane-scale-%d-%d", os.Getpid(), time.Now().UnixNano())
	return ScaleWith(ctx, client, serviceID, replicas, holder)
}

// ScaleWith implements scale()'s decision logic: validate serviceID is one
// of the four recognized domain services (AD-13's 404 otherwise) and
// replicas is non-negative (AD-13's 400 otherwise) -- both checked before
// the lock is even acquired, mirroring DeployWith's own
// prerequisites-before-lock ordering -- then refuse outright if the
// autoscaler-owned flag is set (AD-13's 409 `autoscaler_owned`, CAP-5:
// during a run the autoscaler under test is the only writer of replicas),
// then acquire the lifecycle lock
// (AD-13's 409 if already held) and patch the target Deployment's
// .spec.replicas directly via client-go. The lock is held only for the
// patch call, not for convergence: this returns once the patch is accepted
// by the API server, without waiting for pods to actually schedule/
// terminate -- callers poll status()/kubectl afterward (per the spec's
// fire-and-forget Design Note, matching teardown()'s own
// namespace-deletion precedent and Kubernetes' own HPA pattern). Split out
// from Scale as a testable seam (mirrors DeployWith/TeardownWith): it takes
// the Kubernetes client as an interface, so this function can be exercised
// against a fake clientset alone.
func ScaleWith(ctx context.Context, client kubernetes.Interface, serviceID string, replicas int32, holderIdentity string) (err error) {
	if !scalableServices[serviceID] {
		return NewUnknownServiceError(fmt.Sprintf("service %q is not one of the four domain services", serviceID))
	}
	if replicas < 0 {
		return NewInvalidReplicasError(fmt.Sprintf("replicas %d is negative", replicas))
	}

	// CAP-5's autoscaler-owned guard, deliberately placed here rather than
	// in any one caller: this is the single seam every scale path goes
	// through (the CLI's `lifecycle scale`, cmd/scaleout-recorder's
	// --scale-to, and anything later that scales), so one check covers all
	// of them. It sits after the cheap 404/400 validations -- a malformed
	// request is malformed regardless of who owns replicas -- and before
	// AcquireLock, so a refused scale never churns the lifecycle Lease and
	// .spec.replicas is left untouched by construction: the guard precedes
	// the patch.
	//
	// The flag is read from the cluster on every call (never cached in
	// process), and a read failure is returned as-is rather than treated
	// as "not owned": refusing to decide is safe, deciding permissively on
	// a failed read is not.
	//
	// Scope, per CAP-5 and the 2026-10-26 adversarial review's F15: this
	// guards scale() only. DeployWith (a chart-driven rollout applying the
	// chart's own replica counts) and TeardownWith (which removes the
	// namespace, marker included) still run while the flag is set. The
	// flag makes the autoscaler the only caller of scale() during a run,
	// not the only possible writer of .spec.replicas.
	ownership, ownershipErr := ReadAutoscalerOwnershipWith(ctx, client)
	if ownershipErr != nil {
		return ownershipErr
	}
	if ownership.Owned {
		return NewAutoscalerOwnedError("scale", ownership)
	}

	releaseLock, lockErr := AcquireLock(ctx, client, holderIdentity, OperationScale)
	if lockErr != nil {
		return lockErr
	}
	defer func() {
		// A fresh, short-timeout context: ctx may already be at or past its
		// own deadline here, and reusing it would make the release call
		// fail immediately in exactly that case (mirrors DeployWith's/
		// TeardownWith's deferred release). A release failure is logged
		// either way, not silently dropped, even when the primary
		// operation already failed and err is left as that earlier error.
		releaseCtx, cancel := context.WithTimeout(context.Background(), LockReleaseTimeout)
		defer cancel()
		if relErr := releaseLock(releaseCtx); relErr != nil {
			log.Printf("k8sclient: scale: failed to release lifecycle lock: %v", relErr)
			if err == nil {
				err = relErr
			}
		}
	}()

	if patchErr := patchReplicas(ctx, client, serviceID, replicas); patchErr != nil {
		return patchErr
	}
	return nil
}

// patchReplicas patches serviceID's Deployment .spec.replicas directly via
// client-go's JSON merge patch, never through Helm (AD-13, AD-10): the
// Deployment remains Helm-managed (its release annotations/labels are
// untouched by a merge patch that only names spec.replicas), but the
// replica count itself is now driven by scale(), not by a chart re-render.
// A target that doesn't exist yet (deploy() has never run) surfaces as
// AD-13's 404, reusing the same not-deployed envelope teardown() (Story
// 1.4) established.
func patchReplicas(ctx context.Context, client kubernetes.Interface, serviceID string, replicas int32) error {
	patch := []byte(fmt.Sprintf(`{"spec":{"replicas":%d}}`, replicas))
	_, err := client.AppsV1().Deployments(Namespace).Patch(ctx, serviceID, types.MergePatchType, patch, metav1.PatchOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return NewNotDeployedError("scale", fmt.Sprintf("deployment %q not found", serviceID))
		}
		return fmt.Errorf("scale: patch deployment %q: %w", serviceID, err)
	}
	return nil
}
