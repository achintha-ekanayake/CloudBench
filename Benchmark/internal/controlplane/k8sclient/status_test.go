package k8sclient

import (
	"context"
	"encoding/json"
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
	if len(got.Components) != len(componentDeployments) {
		t.Fatalf("len(Components) = %d, want %d (one per componentDeployments entry)", len(got.Components), len(componentDeployments))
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

// -- the autoscaler-owned flag (CAP-5, Story 8.8) --

// TestStatusWith_ReportsAutoscalerOwnedFlag covers the status row of the
// spec's I/O matrix in both states: the flag's own state, and when set the
// timestamp it was set at, in every aggregate state status() can report.
func TestStatusWith_ReportsAutoscalerOwnedFlag(t *testing.T) {
	setAt := time.Date(2026, 10, 27, 13, 15, 0, 0, time.UTC)

	t.Run("clear", func(t *testing.T) {
		client := fake.NewSimpleClientset(deploymentFixture("control-plane", 1, 1), deploymentFixture("frontend", 1, 1))
		got, err := StatusWith(context.Background(), client, &mockReleaser{existsResult: true})
		if err != nil {
			t.Fatalf("StatusWith() error = %v, want nil", err)
		}
		if got.AutoscalerOwned {
			t.Fatal("AutoscalerOwned = true with no marker, want false")
		}
		if got.AutoscalerOwnedSince != "" {
			t.Fatalf("AutoscalerOwnedSince = %q, want empty when the flag is clear", got.AutoscalerOwnedSince)
		}
	})

	t.Run("set while running", func(t *testing.T) {
		client := fake.NewSimpleClientset(
			deploymentFixture("control-plane", 1, 1),
			deploymentFixture("frontend", 1, 1),
			autoscalerOwnedMarker(map[string]string{autoscalerOwnedSetAtKey: setAt.Format(time.RFC3339)}),
		)
		got, err := StatusWith(context.Background(), client, &mockReleaser{existsResult: true})
		if err != nil {
			t.Fatalf("StatusWith() error = %v, want nil", err)
		}
		if !got.AutoscalerOwned {
			t.Fatal("AutoscalerOwned = false with the marker present, want true")
		}
		if got.AutoscalerOwnedSince != setAt.Format(time.RFC3339) {
			t.Fatalf("AutoscalerOwnedSince = %q, want %q", got.AutoscalerOwnedSince, setAt.Format(time.RFC3339))
		}
		if got.State != StateRunning {
			t.Fatalf("State = %q, want %q -- the flag is a flag, never a state or a health judgment (AD-16)", got.State, StateRunning)
		}
	})

	t.Run("set while not deployed", func(t *testing.T) {
		client := fake.NewSimpleClientset(autoscalerOwnedMarker(map[string]string{autoscalerOwnedSetAtKey: setAt.Format(time.RFC3339)}))
		got, err := StatusWith(context.Background(), client, &mockReleaser{existsResult: false})
		if err != nil {
			t.Fatalf("StatusWith() error = %v, want nil", err)
		}
		if got.State != StateNotDeployed || !got.AutoscalerOwned {
			t.Fatalf("State/AutoscalerOwned = %q/%v, want %q/true", got.State, got.AutoscalerOwned, StateNotDeployed)
		}
	})
}

// TestStatusWith_ReportsAutoscalerOwnedWhileLockHeld covers the
// transitional states, which return before the release check: those early
// returns must still carry the flag, or `lifecycle status` would report it
// clear for as long as any operation held the lock.
func TestStatusWith_ReportsAutoscalerOwnedWhileLockHeld(t *testing.T) {
	setAt := time.Date(2026, 10, 27, 13, 15, 0, 0, time.UTC)
	for operation, wantState := range map[string]LifecycleState{
		OperationDeploy:   StateDeploying,
		OperationTeardown: StateTearingDown,
		OperationScale:    StateScaling,
	} {
		t.Run(operation, func(t *testing.T) {
			client := fake.NewSimpleClientset(autoscalerOwnedMarker(map[string]string{autoscalerOwnedSetAtKey: setAt.Format(time.RFC3339)}))
			release, err := AcquireLock(context.Background(), client, "holder-a", operation)
			if err != nil {
				t.Fatalf("failed to seed a held %s lock: %v", operation, err)
			}
			defer func() { _ = release(context.Background()) }()

			got, err := StatusWith(context.Background(), client, &mockReleaser{existsErr: errors.New("rel.exists() must not be called in a transitional state")})
			if err != nil {
				t.Fatalf("StatusWith() error = %v, want nil", err)
			}
			if got.State != wantState {
				t.Fatalf("State = %q, want %q", got.State, wantState)
			}
			if !got.AutoscalerOwned {
				t.Fatal("AutoscalerOwned = false, want true -- a transitional state must still report the flag")
			}
			if got.AutoscalerOwnedSince != setAt.Format(time.RFC3339) {
				t.Fatalf("AutoscalerOwnedSince = %q, want %q", got.AutoscalerOwnedSince, setAt.Format(time.RFC3339))
			}
		})
	}
}

// TestStatusWith_MalformedMarkerReportsSetWithNoSince covers the
// malformed-marker row from status()'s side: the flag reads as set, with
// the timestamp reported as absent rather than invented. AutoscalerOwned
// alone distinguishes this from the flag being clear.
func TestStatusWith_MalformedMarkerReportsSetWithNoSince(t *testing.T) {
	client := fake.NewSimpleClientset(autoscalerOwnedMarker(map[string]string{autoscalerOwnedSetAtKey: "whenever"}))

	got, err := StatusWith(context.Background(), client, &mockReleaser{existsResult: false})
	if err != nil {
		t.Fatalf("StatusWith() error = %v, want nil", err)
	}
	if !got.AutoscalerOwned {
		t.Fatal("AutoscalerOwned = false for a malformed marker, want true")
	}
	if got.AutoscalerOwnedSince != "" {
		t.Fatalf("AutoscalerOwnedSince = %q, want empty for an unparseable setAt", got.AutoscalerOwnedSince)
	}
}

// TestStatusWith_MarkerReadFailureIsAnError confirms the matrix's "a
// marker read failure is reported, never silently reported as clear".
func TestStatusWith_MarkerReadFailureIsAnError(t *testing.T) {
	client := fake.NewSimpleClientset()
	client.PrependReactor("get", "configmaps", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("dial tcp 127.0.0.1:6443: connect: connection refused")
	})
	rel := &mockReleaser{existsResult: true}

	if _, err := StatusWith(context.Background(), client, rel); err == nil {
		t.Fatal("StatusWith() error = nil, want the marker read failure surfaced rather than a false clear")
	}
	if rel.existsCalls != 0 {
		t.Fatalf("rel.exists() called %d times, want 0 -- the read failure precedes it", rel.existsCalls)
	}
}

// TestStatusResult_AutoscalerOwnedJSONShape pins the JSON the existing
// GET /api/lifecycle/status response gains: the boolean is always present
// (so a consumer can tell "clear" from "field absent"), and the timestamp
// is omitted whenever it is unknown.
func TestStatusResult_AutoscalerOwnedJSONShape(t *testing.T) {
	body, err := json.Marshal(StatusResult{State: StateRunning, AutoscalerOwned: true, AutoscalerOwnedSince: "2026-10-27T13:15:00Z"})
	if err != nil {
		t.Fatalf("json.Marshal() error = %v, want nil", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("json.Unmarshal() error = %v, want nil", err)
	}
	if decoded["autoscalerOwned"] != true {
		t.Fatalf("autoscalerOwned = %v, want true", decoded["autoscalerOwned"])
	}
	if decoded["autoscalerOwnedSince"] != "2026-10-27T13:15:00Z" {
		t.Fatalf("autoscalerOwnedSince = %v, want the RFC3339 timestamp", decoded["autoscalerOwnedSince"])
	}

	body, err = json.Marshal(StatusResult{State: StateRunning})
	if err != nil {
		t.Fatalf("json.Marshal() error = %v, want nil", err)
	}
	decoded = map[string]any{}
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("json.Unmarshal() error = %v, want nil", err)
	}
	if decoded["autoscalerOwned"] != false {
		t.Fatalf("autoscalerOwned = %v, want false present in the body", decoded["autoscalerOwned"])
	}
	if _, ok := decoded["autoscalerOwnedSince"]; ok {
		t.Fatalf("autoscalerOwnedSince = %v, want it omitted when unknown", decoded["autoscalerOwnedSince"])
	}
}

// -- CAP-4's episode id on status() --

// TestStatusWith_ReportsTheEpisodeID covers the three rows of the episode
// marker from status()'s side: absent, present with a timestamp, and
// present with one that did not parse.
func TestStatusWith_ReportsTheEpisodeID(t *testing.T) {
	setAt := time.Date(2026, 10, 30, 14, 5, 0, 0, time.UTC)

	t.Run("never reset", func(t *testing.T) {
		client := fake.NewSimpleClientset(deploymentFixture("control-plane", 1, 1), deploymentFixture("frontend", 1, 1))
		got, err := StatusWith(context.Background(), client, &mockReleaser{existsResult: true})
		if err != nil {
			t.Fatalf("StatusWith() error = %v, want nil", err)
		}
		if got.EpisodeID != "" || got.EpisodeSince != "" {
			t.Fatalf("EpisodeID/EpisodeSince = %q/%q, want both empty with no marker", got.EpisodeID, got.EpisodeSince)
		}
	})

	t.Run("reset, timestamp known", func(t *testing.T) {
		client := fake.NewSimpleClientset(
			deploymentFixture("control-plane", 1, 1),
			deploymentFixture("frontend", 1, 1),
			episodeMarker(map[string]string{
				episodeIDKey:    "20261030T140500Z-abcd1234",
				episodeSetAtKey: setAt.Format(time.RFC3339),
			}),
		)
		got, err := StatusWith(context.Background(), client, &mockReleaser{existsResult: true})
		if err != nil {
			t.Fatalf("StatusWith() error = %v, want nil", err)
		}
		if got.EpisodeID != "20261030T140500Z-abcd1234" {
			t.Fatalf("EpisodeID = %q, want the marker's id", got.EpisodeID)
		}
		if got.EpisodeSince != setAt.Format(time.RFC3339) {
			t.Fatalf("EpisodeSince = %q, want %q", got.EpisodeSince, setAt.Format(time.RFC3339))
		}
		if got.State != StateRunning {
			t.Fatalf("State = %q, want %q -- an episode id is state, never a health judgment (AD-16)", got.State, StateRunning)
		}
	})

	t.Run("reset, timestamp unreadable", func(t *testing.T) {
		client := fake.NewSimpleClientset(episodeMarker(map[string]string{
			episodeIDKey:    "20261030T140500Z-abcd1234",
			episodeSetAtKey: "whenever",
		}))
		got, err := StatusWith(context.Background(), client, &mockReleaser{existsResult: false})
		if err != nil {
			t.Fatalf("StatusWith() error = %v, want nil", err)
		}
		if got.EpisodeID == "" {
			t.Fatal("EpisodeID is empty, want the id even though its timestamp did not parse")
		}
		if got.EpisodeSince != "" {
			t.Fatalf("EpisodeSince = %q, want it omitted when the marker's own setAt did not parse", got.EpisodeSince)
		}
	})
}

// A transitional state returns before the release check, so it has to
// carry the episode id too -- otherwise `lifecycle status` would drop the
// baseline's identity for as long as any operation held the lock.
func TestStatusWith_ReportsTheEpisodeIDWhileLockHeld(t *testing.T) {
	client := fake.NewSimpleClientset(episodeMarker(map[string]string{episodeIDKey: "20261030T140500Z-abcd1234"}))
	release, err := AcquireLock(context.Background(), client, "holder-a", OperationScale)
	if err != nil {
		t.Fatalf("failed to seed a held scale lock: %v", err)
	}
	defer func() { _ = release(context.Background()) }()

	got, err := StatusWith(context.Background(), client, &mockReleaser{existsErr: errors.New("rel.exists() must not be called in a transitional state")})
	if err != nil {
		t.Fatalf("StatusWith() error = %v, want nil", err)
	}
	if got.State != StateScaling {
		t.Fatalf("State = %q, want %q", got.State, StateScaling)
	}
	if got.EpisodeID != "20261030T140500Z-abcd1234" {
		t.Fatalf("EpisodeID = %q, want the marker's id even in a transitional state", got.EpisodeID)
	}
}

// Status fails closed on an unreadable episode marker rather than
// reporting "never reset": claiming no baseline has been reached when the
// marker simply could not be read would make a run look uncomparable when
// it is not.
func TestStatusWith_FailsClosedOnAnUnreadableEpisodeMarker(t *testing.T) {
	client := fake.NewSimpleClientset(episodeMarker(map[string]string{episodeSetAtKey: "2026-10-30T14:05:00Z"}))

	if _, err := StatusWith(context.Background(), client, &mockReleaser{existsResult: true}); err == nil {
		t.Fatal("StatusWith() error = nil, want the corrupt marker to surface")
	}
}

// TestStatusResult_EpisodeJSONShape pins the wire shape both `lifecycle
// status` and GET /api/lifecycle/status carry.
func TestStatusResult_EpisodeJSONShape(t *testing.T) {
	body, err := json.Marshal(StatusResult{State: StateRunning, EpisodeID: "20261030T140500Z-abcd1234", EpisodeSince: "2026-10-30T14:05:00Z"})
	if err != nil {
		t.Fatalf("marshal = %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("unmarshal = %v", err)
	}
	if decoded["episodeId"] != "20261030T140500Z-abcd1234" {
		t.Fatalf("episodeId = %v, want the id", decoded["episodeId"])
	}
	if decoded["episodeSince"] != "2026-10-30T14:05:00Z" {
		t.Fatalf("episodeSince = %v, want the RFC3339 timestamp", decoded["episodeSince"])
	}

	body, err = json.Marshal(StatusResult{State: StateRunning})
	if err != nil {
		t.Fatalf("marshal = %v", err)
	}
	decoded = map[string]any{}
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("unmarshal = %v", err)
	}
	for _, key := range []string{"episodeId", "episodeSince"} {
		if _, ok := decoded[key]; ok {
			t.Fatalf("%s = %v, want it omitted when the application has never been reset", key, decoded[key])
		}
	}
}
