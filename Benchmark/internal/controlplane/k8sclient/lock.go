package k8sclient

import (
	"context"
	"fmt"
	"strings"
	"time"

	coordinationv1 "k8s.io/api/coordination/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// LockName is the coordination.k8s.io Lease used to serialize
// lifecycle-mutating operations (install(), deploy(), teardown(), and
// scale()) across separate control-plane invocations. Per the spec's
// concurrency-lock decision, cluster-side state is required here rather
// than an in-process lock, because install()/deploy()/teardown()/scale()
// are separate one-shot CLI invocations that share no process memory.
const LockName = "cloudbench-lifecycle-lock"

// lockOperationAnnotation stores which lifecycle-mutating operation
// currently holds the lock (one of the Operation* constants below), as its
// own Lease annotation, separate from Spec.HolderIdentity. It is kept
// separate because HolderIdentity's own doc comment already states it is
// diagnostic-only and not meant to be relied on for lock semantics --
// repurposing it to also carry the operation name would contradict that.
// status() reads this annotation directly to report "deploying"/
// "tearing-down".
const lockOperationAnnotation = "cloudbench.dev/lifecycle-operation"

// Operation identifiers passed to AcquireLock, recorded on the Lease via
// lockOperationAnnotation so status() can later report which
// lifecycle-mutating operation currently holds the lock.
const (
	OperationInstall  = "install"
	OperationDeploy   = "deploy"
	OperationTeardown = "teardown"
	// OperationScale identifies scale() (Story 2.2), held only for the
	// duration of its single Deployment patch call -- not for convergence
	// (see k8sclient.ScaleWith's doc comment).
	OperationScale = "scale"
)

// LockLeaseDuration bounds how long a held lock is honored without being
// renewed. There is no background renewal: a lifecycle-mutating operation
// acquires the lock once and holds it for its single run, so this value
// must itself exceed that operation's own wait budget with margin, or a
// still-legitimately-running operation would be mistaken for a crashed one
// and taken over mid-flight. As of Story 2.1's full four-service topology,
// retuned from 5m to 10m alongside helmWaitTimeout/cliDeployTimeout below.
// It currently must stay above helmWaitTimeout (deploy.go's Helm wait
// budget, 6m); cmd/control-plane's own cliDeployTimeout (its outer context
// budget, 12m) must in turn stay above this value, so the CLI's own
// timeout never fires first and masks a real Helm timeout/lock-expiry
// error. Keep these three in sync if any one changes. scale()'s own
// cliScaleTimeout (cmd/control-plane, 30s) also holds this lock but is
// comfortably under this 10m lease with wide margin -- a single Deployment
// patch call, not a Helm wait loop -- so it doesn't need the same sync
// discipline as the three above.
const LockLeaseDuration = 10 * time.Minute

// ScaleLockLeaseDuration is scale()'s own lock-staleness window, scoped
// separately from LockLeaseDuration: scale() only ever holds the lock for
// cmd/control-plane's own cliScaleTimeout (30s, a single Deployment patch
// call, not a Helm wait loop like deploy()/teardown()), so reusing the 10m
// lease meant for those much slower operations left every other
// lifecycle-mutating operation blocked for up to 10 minutes if a scale()
// process was killed between acquiring the lock and its deferred release
// running (epic-2 retro Finding D). 2m keeps comfortable margin (4x) over
// cliScaleTimeout's 30s worst case while shrinking that worst-case blocked
// window by 5x.
const ScaleLockLeaseDuration = 2 * time.Minute

// leaseDurationFor returns the lock-staleness window AcquireLock should
// give a newly-created or newly-taken-over Lease for operation.
// OperationScale gets ScaleLockLeaseDuration; every other lifecycle-
// mutating operation (install/deploy/teardown, all Helm-wait-bounded) gets
// the much larger LockLeaseDuration.
func leaseDurationFor(operation string) time.Duration {
	if operation == OperationScale {
		return ScaleLockLeaseDuration
	}
	return LockLeaseDuration
}

// LockReleaseTimeout bounds a lock-release call's own context. It is
// deliberately a fresh timeout rather than reusing the (possibly
// already-expired) context the mutating operation ran under: a release
// attempted after that context's own deadline has passed would otherwise
// fail immediately, exactly when releasing matters most (the operation
// having failed or timed out).
const LockReleaseTimeout = 10 * time.Second

// ReleaseLockFunc frees a lock previously acquired by AcquireLock. Callers
// own calling it exactly once (typically via defer).
type ReleaseLockFunc func(ctx context.Context) error

// namespaceTerminatingErrorSubstring is the text Kubernetes' API server
// includes in a 403 Forbidden response when a Lease create/update is
// rejected because Namespace is being deleted (e.g. teardown()'s own
// fire-and-forget namespace deletion still in flight when scale() races
// it -- epic-2 retro Finding E). There is no apierrors.IsNamespaceTerminating
// helper or structured StatusCause for this specific condition, so this is
// a documented, best-effort substring match on the API server's own
// message text (verified against upstream apiserver's admission/plugin/
// namespace/lifecycle wording), not a guaranteed-stable contract across
// every Kubernetes version -- the same category of live-API-text
// assumption this project's Fault epic already carries for tc/iptables
// error text (no live cluster available in this environment to verify
// against a real API server).
const namespaceTerminatingErrorSubstring = "it is being terminated"

// isNamespaceTerminatingError reports whether err is the API server
// rejecting a Lease create/update because Namespace itself is being
// deleted -- distinct from a genuine RBAC permission problem, which is
// also a 403 Forbidden but never carries this specific wording.
func isNamespaceTerminatingError(err error) bool {
	return apierrors.IsForbidden(err) && strings.Contains(err.Error(), namespaceTerminatingErrorSubstring)
}

// AcquireLock attempts to acquire the cluster-wide lifecycle lock, creating
// the Lease if none exists, or taking it over if the existing one has
// expired (its holder crashed without releasing it). holderIdentity should
// uniquely identify this invocation for diagnostic purposes; lock ownership
// itself is enforced by the Lease's presence/expiry, not by identity
// matching. operation identifies which lifecycle-mutating operation is
// acquiring the lock (one of the Operation* constants above) and is stored
// as its own Lease annotation so status() can later report it.
//
// Returns a *LifecycleError carrying AD-13's 409 envelope if the lock is
// currently held by an unexpired holder.
func AcquireLock(ctx context.Context, client kubernetes.Interface, holderIdentity, operation string) (ReleaseLockFunc, error) {
	lease := newLeaseObject(holderIdentity, operation)

	created, err := client.CoordinationV1().Leases(Namespace).Create(ctx, lease, metav1.CreateOptions{})
	if err == nil {
		return releaseLockFunc(client, created.Name, holderIdentity), nil
	}
	if !apierrors.IsAlreadyExists(err) {
		if isNamespaceTerminatingError(err) {
			return nil, NewNotDeployedError("acquire lifecycle lock", "namespace is being terminated")
		}
		return nil, fmt.Errorf("acquire lifecycle lock: %w", err)
	}

	// Something already holds (or held) the lock. Only take it over if the
	// existing Lease is expired -- otherwise this is a genuine concurrent
	// call and must be rejected.
	existing, getErr := client.CoordinationV1().Leases(Namespace).Get(ctx, LockName, metav1.GetOptions{})
	if getErr != nil {
		if apierrors.IsNotFound(getErr) {
			// Deleted between our Create and this Get (e.g. its holder
			// released it concurrently) -- the lock is free again.
			return retryAcquireViaCreate(ctx, client, lease, holderIdentity)
		}
		return nil, fmt.Errorf("acquire lifecycle lock: inspect existing lease: %w", getErr)
	}
	if !leaseExpired(existing) {
		return nil, NewLockHeldError(holderOf(existing))
	}

	existing.Spec.HolderIdentity = &holderIdentity
	existing.Spec.LeaseDurationSeconds = lease.Spec.LeaseDurationSeconds
	existing.Spec.AcquireTime = lease.Spec.AcquireTime
	existing.Spec.RenewTime = lease.Spec.RenewTime
	if existing.Annotations == nil {
		existing.Annotations = map[string]string{}
	}
	existing.Annotations[lockOperationAnnotation] = operation

	updated, updateErr := client.CoordinationV1().Leases(Namespace).Update(ctx, existing, metav1.UpdateOptions{})
	if updateErr != nil {
		if apierrors.IsConflict(updateErr) {
			// Lost the race to take over an expired lease to another
			// invocation that got there first; treat it the same as a
			// currently-held lock.
			return nil, NewLockHeldError(holderIdentity)
		}
		if apierrors.IsNotFound(updateErr) {
			// The expired lease was deleted by someone else between our
			// Get and this Update -- the lock is actually free now, so
			// retry acquisition via Create instead of surfacing a
			// spurious error for a lock nobody holds.
			return retryAcquireViaCreate(ctx, client, lease, holderIdentity)
		}
		if isNamespaceTerminatingError(updateErr) {
			return nil, NewNotDeployedError("acquire lifecycle lock", "namespace is being terminated")
		}
		return nil, fmt.Errorf("acquire lifecycle lock: take over expired lease: %w", updateErr)
	}
	return releaseLockFunc(client, updated.Name, holderIdentity), nil
}

// retryAcquireViaCreate re-attempts acquisition via Create after the
// takeover path discovered the lease it was about to update had already
// been deleted out from under it. If a third party wins that race too,
// it's reported the same as any other currently-held lock.
func retryAcquireViaCreate(ctx context.Context, client kubernetes.Interface, lease *coordinationv1.Lease, holderIdentity string) (ReleaseLockFunc, error) {
	created, err := client.CoordinationV1().Leases(Namespace).Create(ctx, lease, metav1.CreateOptions{})
	if err != nil {
		if apierrors.IsAlreadyExists(err) {
			return nil, NewLockHeldError(holderIdentity)
		}
		if isNamespaceTerminatingError(err) {
			return nil, NewNotDeployedError("acquire lifecycle lock", "namespace is being terminated")
		}
		return nil, fmt.Errorf("acquire lifecycle lock: retry create after concurrent delete: %w", err)
	}
	return releaseLockFunc(client, created.Name, holderIdentity), nil
}

func newLeaseObject(holderIdentity, operation string) *coordinationv1.Lease {
	now := metav1.NewMicroTime(time.Now())
	durSeconds := int32(leaseDurationFor(operation).Seconds())

	return &coordinationv1.Lease{
		ObjectMeta: metav1.ObjectMeta{
			Name:        LockName,
			Namespace:   Namespace,
			Annotations: map[string]string{lockOperationAnnotation: operation},
		},
		Spec: coordinationv1.LeaseSpec{
			HolderIdentity:       &holderIdentity,
			LeaseDurationSeconds: &durSeconds,
			AcquireTime:          &now,
			RenewTime:            &now,
		},
	}
}

// releaseLockFunc returns a ReleaseLockFunc that only deletes the lease if
// this holder still owns it at release time. Without this check, a holder
// whose lease already expired and was taken over by another caller (see
// AcquireLock's takeover path) would otherwise delete that other caller's
// now-active lock instead of a no-op on its own, already-superseded one.
func releaseLockFunc(client kubernetes.Interface, name, holderIdentity string) ReleaseLockFunc {
	return func(ctx context.Context) error {
		current, err := client.CoordinationV1().Leases(Namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			if apierrors.IsNotFound(err) {
				return nil
			}
			return fmt.Errorf("release lifecycle lock: inspect lease before delete: %w", err)
		}
		if holderOf(current) != holderIdentity {
			// Someone else now holds this lease; releasing would delete
			// their active lock, not ours.
			return nil
		}

		rv := current.ResourceVersion
		err = client.CoordinationV1().Leases(Namespace).Delete(ctx, name, metav1.DeleteOptions{
			Preconditions: &metav1.Preconditions{ResourceVersion: &rv},
		})
		// NotFound: already gone. Conflict: it changed under us between the
		// Get above and this Delete (i.e. taken over in that narrow window)
		// -- in both cases there's nothing left that's still ours to free.
		if err != nil && !apierrors.IsNotFound(err) && !apierrors.IsConflict(err) {
			return fmt.Errorf("release lifecycle lock: %w", err)
		}
		return nil
	}
}

// leaseExpired reports whether l's holder has stopped renewing it. A Lease
// with no renewal info at all (malformed, or created by something other
// than AcquireLock) is treated as expired so it can never wedge the
// cluster's lifecycle operations permanently.
func leaseExpired(l *coordinationv1.Lease) bool {
	if l.Spec.RenewTime == nil || l.Spec.LeaseDurationSeconds == nil {
		return true
	}
	deadline := l.Spec.RenewTime.Add(time.Duration(*l.Spec.LeaseDurationSeconds) * time.Second)
	return time.Now().After(deadline)
}

func holderOf(l *coordinationv1.Lease) string {
	if l.Spec.HolderIdentity == nil {
		return "unknown"
	}
	return *l.Spec.HolderIdentity
}

// lockOperation reads back the operation identifier AcquireLock stored on
// l via lockOperationAnnotation. Returns "" for a Lease with no such
// annotation (e.g. one created by something other than AcquireLock).
func lockOperation(l *coordinationv1.Lease) string {
	if l.Annotations == nil {
		return ""
	}
	return l.Annotations[lockOperationAnnotation]
}
