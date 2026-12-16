package k8sclient

import (
	"context"
	"fmt"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// LifecycleState is status()'s aggregate top-level value. Per the spec's
// per-component-granularity decision, it is deliberately coarse -- a
// derived HEALTHY/DEGRADED/FAILED-style judgment is exactly what AD-16
// forbids -- with the real detail carried by StatusResult.Components
// instead.
type LifecycleState string

const (
	// StateNotDeployed is reported whenever the Helm release does not
	// exist at all, whether because install() has never run or deploy()
	// simply hasn't happened yet. There is no separate pre-install state.
	StateNotDeployed LifecycleState = "not-deployed"
	// StateDeploying is reported while the lifecycle lock is held for a
	// deploy() operation, regardless of whether the release already
	// exists (an upgrade) or not (a first install).
	StateDeploying LifecycleState = "deploying"
	// StateRunning is reported once the Helm release exists and no
	// deploy()/teardown() is currently in flight -- even if a component
	// isn't ready yet. The per-component breakdown carries that detail,
	// not a fifth aggregate enum.
	StateRunning LifecycleState = "running"
	// StateTearingDown is reported while the lifecycle lock is held for a
	// teardown() operation (Story 1.4).
	StateTearingDown LifecycleState = "tearing-down"
	// StateScaling is reported while the lifecycle lock is held for a
	// scale() operation (Story 2.2), mirroring StateDeploying/
	// StateTearingDown -- closes the gap StatusWith's own comment below
	// used to flag before scale() existed.
	StateScaling LifecycleState = "scaling"
)

// componentDeployments lists the Kubernetes Deployment names status()
// reports readiness for, in the chart's literal, unprefixed form (AD-20):
// the control plane plus every domain service, so `lifecycle status` can
// answer for anything scale() can touch.
//
// The invariant is exactly "control-plane" plus scalableServices (scale.go),
// pinned in both directions by TestScalableServices_CoversComponentDeploymentsDomainServices
// and TestComponentDeployments_CoversEveryScalableService -- add a domain
// service to one list and the other fails until it is added there too.
// Prometheus, metrics-server and fault-daemon are deliberately absent:
// they are instruments, not the application under test.
var componentDeployments = []string{"control-plane", "frontend", "catalog", "checkout", "orders"}

// ComponentStatus is one component's real, directly-observed Kubernetes
// Deployment readiness -- never a cached or derived health judgment (AD-16,
// spec Design Notes): Exists/Ready/ReadyReplicas/DesiredReplicas are read
// straight from the Deployment's .status/.spec via client-go.
//
// Exists is carried separately from the ready/desired counts because a
// Deployment intentionally scaled to 0 replicas (0/0, Ready=true: nothing
// to wait for) is otherwise numerically indistinguishable from one that
// doesn't exist yet (0/0, Ready=false). This was not reachable in Epic 1
// (the chart hardcoded replicas: 1); it is reachable as of Story 2.2, whose
// scale() accepts 0 as a valid replica count and whose chart fix removed
// that hardcoded value, so callers need Exists to tell the two apart.
type ComponentStatus struct {
	Name            string `json:"name"`
	Exists          bool   `json:"exists"`
	Ready           bool   `json:"ready"`
	ReadyReplicas   int32  `json:"readyReplicas"`
	DesiredReplicas int32  `json:"desiredReplicas"`
}

// StatusResult is status()'s full read-only report: the aggregate state,
// the lifecycle lock's current holder (if any), the autoscaler-owned
// flag's state, and each component's real observed readiness (populated
// only once the release exists).
//
// AutoscalerOwned/AutoscalerOwnedSince report CAP-5's flag
// (autoscalerowned.go) as the state it is -- not a derived health or
// readiness judgment, so AD-16 is untouched. AutoscalerOwnedSince is an
// RFC3339 UTC timestamp (ARCHITECTURE-SPINE.md's Consistency Conventions)
// and is deliberately omitted in two distinct cases: the flag being clear,
// and the flag being set by a marker whose own setAt is missing or
// unparseable. AutoscalerOwned alone distinguishes those two -- the flag
// reads as set either way, per the marker's fail-safe.
//
// EpisodeID/EpisodeSince report CAP-4's episode marker (episode.go) the
// same way: the id of the last baseline an episode reset actually reached,
// which is what lets a set of measurements be attributed to the run that
// produced it. Both are omitted when the application has never been reset;
// EpisodeSince alone is omitted when the marker's own setAt is missing or
// unparseable, the id still identifying the episode either way. Like the
// flag above, neither is a derived health or readiness judgment, so AD-16
// is untouched.
type StatusResult struct {
	State                LifecycleState    `json:"state"`
	LockHeld             bool              `json:"lockHeld"`
	LockOperation        string            `json:"lockOperation,omitempty"`
	AutoscalerOwned      bool              `json:"autoscalerOwned"`
	AutoscalerOwnedSince string            `json:"autoscalerOwnedSince,omitempty"`
	EpisodeID            string            `json:"episodeId,omitempty"`
	EpisodeSince         string            `json:"episodeSince,omitempty"`
	Components           []ComponentStatus `json:"components,omitempty"`
}

// releaseChecker is the minimal Helm-facing surface StatusWith needs: just
// whether the release exists, unlike releaser's (deploy.go) fuller
// install/upgrade surface. helmRelease already satisfies it. Splitting it
// out lets StatusWith be unit-tested against a fake/mock, per the spec's
// Design Notes, without invoking Helm's SDK or a network call.
type releaseChecker interface {
	exists(ctx context.Context) (bool, error)
}

// Status runs Lifecycle's status() step end-to-end against a real cluster:
// it loads the kubeconfig, builds a Helm action.Configuration, and
// delegates the actual state derivation to StatusWith. kubeconfigPath may
// be empty, in which case client-go's/Helm's own loading rules apply
// (KUBECONFIG env, ~/.kube/config, or in-cluster config when running as
// `serve`'s HTTP handler -- see LoadConfig).
func Status(ctx context.Context, kubeconfigPath string) (StatusResult, error) {
	cfg, err := LoadConfig(kubeconfigPath)
	if err != nil {
		return StatusResult{}, err
	}
	client, err := NewClient(cfg)
	if err != nil {
		return StatusResult{}, err
	}

	actionCfg, err := newHelmConfiguration(kubeconfigPath)
	if err != nil {
		return StatusResult{}, fmt.Errorf("status: configure helm: %w", err)
	}
	rel := &helmRelease{cfg: actionCfg}

	return StatusWith(ctx, client, rel)
}

// StatusWith implements status()'s read-only state-derivation logic:
// lifecycle lock state + held operation first (so an in-flight deploy()/
// teardown() is reported as such regardless of the release's own
// exists/not-exists state), then the Helm release's existence, then -- once
// it exists -- each component's real Kubernetes Deployment readiness. It
// never mutates anything: no lock is acquired, no Helm action is run, no
// Kubernetes object is created/updated/deleted. Split out from Status as a
// testable seam (mirrors Story 1.2's DeployWith split): it takes the
// Helm-facing existence check as an interface, so this function can be
// exercised with fakes/mocks alone.
func StatusWith(ctx context.Context, client kubernetes.Interface, rel releaseChecker) (StatusResult, error) {
	held, operation, lockErr := currentLock(ctx, client)
	if lockErr != nil {
		return StatusResult{}, lockErr
	}

	// CAP-5's flag, read once from the cluster and reported in every state
	// below -- including the transitional lock-held ones, which return
	// early. A read failure surfaces as an error rather than a false
	// "clear": status() claiming nothing owns replicas when it simply
	// could not look is exactly the wrong way to be wrong here.
	ownership, ownershipErr := ReadAutoscalerOwnershipWith(ctx, client)
	if ownershipErr != nil {
		return StatusResult{}, ownershipErr
	}
	// CAP-4's episode marker, read once and reported in every state below
	// for the same reason the flag is: a transitional state that returned
	// early without it would make `lifecycle status` drop the episode id
	// exactly while a reset is in flight. A read failure surfaces as an
	// error rather than as "never reset" -- status() claiming no baseline
	// has been reached when it simply could not look would make a run look
	// uncomparable when it is not.
	episode, episodeErr := ReadEpisodeWith(ctx, client)
	if episodeErr != nil {
		return StatusResult{}, episodeErr
	}
	base := StatusResult{
		LockHeld:        held,
		LockOperation:   operation,
		AutoscalerOwned: ownership.Owned,
		EpisodeID:       episode.ID,
	}
	if ownership.SetAtKnown() {
		base.AutoscalerOwnedSince = ownership.SetAt.Format(time.RFC3339)
	}
	if episode.SetAtKnown() {
		base.EpisodeSince = episode.SetAt.Format(time.RFC3339)
	}

	// A deploy()/teardown() in flight is reported as such immediately,
	// without even checking the release's existence: the per-component
	// granularity decision reserves "running"/"not-deployed" for when
	// nothing is actively mutating the release. install() holding the lock
	// is deliberately NOT handled here: install() never touches the Helm
	// release, so the normal exists()-based derivation below (which will
	// report not-deployed, since the release can't exist yet) already
	// gives the right answer.
	//
	// Any later lifecycle-mutating operation needs its own case added here
	// too, or a lock held for it will silently fall through to the generic
	// exists()-based derivation below instead of reporting its own
	// transitional state -- the same trap install()'s deliberate fallthrough
	// above is already commented against.
	//
	// CAP-4's episode reset (internal/episode, Story 8.9) deliberately adds
	// no Operation* and no case, and the consequence is stated here rather
	// than left to be discovered: **a reset is not serialized against
	// anything.** Its only locked step is the ScaleWith patch, which holds
	// the Lease for that one call, so for the minutes the warm wait, the
	// purge and the id write take, the lock is free -- a deploy, a
	// teardown or a second reset can run straight through it, and this
	// function reports `running` the whole time rather than a transitional
	// state. WriteEpisodeWith carries no resourceVersion precondition
	// either, so if two resets overlap the marker's last writer simply
	// wins and the earlier id is gone.
	//
	// That is the shipped mechanism, not an oversight: the story's frozen
	// Always requires every cluster rule to be reached through ScaleWith
	// and restated nowhere, and a reset-long lifecycle Lease would be a
	// new rule (and would expire -- LockLeaseDuration is 10m against a
	// wait budget an operator sets). A harness running episodes back to
	// back is the single caller by design; concurrent resets are an
	// operator error this reports no error for.
	switch {
	case held && operation == OperationDeploy:
		return withState(base, StateDeploying), nil
	case held && operation == OperationTeardown:
		return withState(base, StateTearingDown), nil
	case held && operation == OperationScale:
		return withState(base, StateScaling), nil
	}

	exists, existsErr := rel.exists(ctx)
	if existsErr != nil {
		return StatusResult{}, fmt.Errorf("status: check release %q: %w", ReleaseName, existsErr)
	}
	if !exists {
		return withState(base, StateNotDeployed), nil
	}

	components, compErr := componentStatuses(ctx, client)
	if compErr != nil {
		return StatusResult{}, compErr
	}

	result := withState(base, StateRunning)
	result.Components = components
	return result, nil
}

// withState stamps StatusWith's one pre-filled base result (lock state,
// the autoscaler-owned flag and the episode id, all of which every return
// path reports) with the aggregate state that path decided on. It exists so a new
// transitional state added to the switch above cannot silently drop those
// shared fields the way an inline StatusResult literal per branch could.
func withState(base StatusResult, state LifecycleState) StatusResult {
	base.State = state
	return base
}

// unknownOperation is currentLock's fallback when the lock is held but
// carries no (or an empty) operation annotation -- e.g. a Lease created by
// something other than AcquireLock. Defaulting it here, at the source,
// keeps every consumer (the CLI's plain-text printer, the JSON API's
// omitempty-tagged field) consistent without each having to special-case
// an empty string itself.
const unknownOperation = "unknown"

// currentLock reports whether the lifecycle lock (lock.go) is currently
// held by an unexpired holder and, if so, which operation it was acquired
// for (defaulting to unknownOperation if the Lease has no operation
// annotation). Unlike AcquireLock, it is purely observational: it never
// creates, updates, or deletes the Lease.
func currentLock(ctx context.Context, client kubernetes.Interface) (held bool, operation string, err error) {
	lease, err := client.CoordinationV1().Leases(Namespace).Get(ctx, LockName, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return false, "", nil
		}
		return false, "", fmt.Errorf("status: check lifecycle lock: %w", err)
	}
	if leaseExpired(lease) {
		return false, "", nil
	}
	if op := lockOperation(lease); op != "" {
		return true, op, nil
	}
	return true, unknownOperation, nil
}

// componentStatuses reads each of componentDeployments' real
// .status.readyReplicas/.spec.replicas directly via client-go, per the
// spec's Design Notes -- never by calling a component's own /healthz over
// HTTP. A component whose Deployment doesn't exist yet (e.g. still being
// created) is reported as not ready rather than erroring the whole query.
func componentStatuses(ctx context.Context, client kubernetes.Interface) ([]ComponentStatus, error) {
	statuses := make([]ComponentStatus, 0, len(componentDeployments))
	for _, name := range componentDeployments {
		dep, err := client.AppsV1().Deployments(Namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			if apierrors.IsNotFound(err) {
				statuses = append(statuses, ComponentStatus{Name: name})
				continue
			}
			return nil, fmt.Errorf("status: get deployment %q: %w", name, err)
		}

		var desired int32 = 1
		if dep.Spec.Replicas != nil {
			desired = *dep.Spec.Replicas
		}
		ready := dep.Status.ReadyReplicas

		statuses = append(statuses, ComponentStatus{
			Name:            name,
			Exists:          true,
			Ready:           ready >= desired,
			ReadyReplicas:   ready,
			DesiredReplicas: desired,
		})
	}
	return statuses, nil
}
