package faultinject

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"cloudbench/internal/controlplane/k8sclient"
)

// resetActiveFaults clears the package-level active-fault map between
// tests -- this package's state is intentionally package-level (mirrors
// the Code Map's free-function Inject/InjectWith shape, not a constructed
// struct instance), so tests reset it explicitly rather than each getting
// an isolated instance, the same white-box convention workloadgen's own
// tests use for its unexported fields.
func resetActiveFaults(t *testing.T) {
	t.Helper()
	mu.Lock()
	activeFaults = map[string]activeFault{}
	mu.Unlock()
}

func testMetadata() k8sclient.Metadata {
	return k8sclient.Metadata{
		Services: []k8sclient.ServiceEntry{
			{Name: "catalog"},
			{Name: "checkout"},
			{Name: "postgres-catalog", Kind: "datastore"},
		},
	}
}

func podFixture(name, service, node, containerID string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: k8sclient.Namespace,
			Labels:    map[string]string{"app.kubernetes.io/name": service},
		},
		Spec: corev1.PodSpec{
			NodeName:   node,
			Containers: []corev1.Container{{Name: service}},
		},
		Status: corev1.PodStatus{
			ContainerStatuses: []corev1.ContainerStatus{{Name: service, ContainerID: "containerd://" + containerID}},
		},
	}
}

// cpuStressPodFixture builds a pod already carrying one cpu-stress
// ephemeral container in its runtime status (Status.EphemeralContainerStatuses),
// as InjectWith's own addCPUStressContainer would have left it after a
// prior inject() -- terminated controls whether that container's own
// State reports Terminated (ClearWith's/runningCPUStressContainer's own
// "nothing left to kill" case) or still Running.
func cpuStressPodFixture(name, service, node, ephemeralName string, terminated bool) *corev1.Pod {
	pod := podFixture(name, service, node, "container-"+name)
	state := corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}
	if terminated {
		state = corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{}}
	}
	// A real pod's Status.EphemeralContainerStatuses entry always has a
	// corresponding Spec.EphemeralContainers entry of the same name (the
	// kubelet only ever reports status for a container the API server
	// already has recorded in Spec) -- runningCPUStressContainer is now
	// Spec-driven (cross-referenced against Status), per spec-6-2's round-3
	// fix, so this fixture must carry both to represent a realistic
	// already-injected pod, not Status alone.
	pod.Spec.EphemeralContainers = []corev1.EphemeralContainer{
		{EphemeralContainerCommon: corev1.EphemeralContainerCommon{Name: ephemeralName}, TargetContainerName: service},
	}
	pod.Status.EphemeralContainerStatuses = []corev1.ContainerStatus{
		{Name: ephemeralName, State: state},
	}
	return pod
}

// setActiveFault directly seeds the package-level activeFaults map --
// ClearWith's own tests exercise the reversal logic against an
// already-recorded fault, without needing a prior InjectWith call to
// produce it (mirrors resetActiveFaults' own white-box access).
func setActiveFault(t *testing.T, target string, fault activeFault) {
	t.Helper()
	mu.Lock()
	activeFaults[target] = fault
	mu.Unlock()
}

func daemonPodFixture(name, node, ip string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: k8sclient.Namespace,
			Labels:    map[string]string{"app.kubernetes.io/name": "fault-daemon"},
		},
		Spec:   corev1.PodSpec{NodeName: node},
		Status: corev1.PodStatus{PodIP: ip, Phase: corev1.PodRunning},
	}
}

// pointFaultDaemonPortAt overrides the package-level faultDaemonPort (a
// var purely for this reason, see its own doc comment) at server's actual
// ephemeral port, and restores it after the test. server must be an
// httptest.Server listening on 127.0.0.1 (httptest's own default), which
// every daemon-pod fixture's PodIP must also be set to.
func pointFaultDaemonPortAt(t *testing.T, server *httptest.Server) {
	t.Helper()
	host := strings.TrimPrefix(server.URL, "http://")
	_, portStr, err := net.SplitHostPort(host)
	if err != nil {
		t.Fatalf("parse server URL %q: %v", server.URL, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("parse port %q: %v", portStr, err)
	}
	orig := faultDaemonPort
	faultDaemonPort = port
	t.Cleanup(func() { faultDaemonPort = orig })
}

// -- invalid fault_type / unknown target (checked before any pod work) --

func TestInjectWith_InvalidFaultTypeReturns400(t *testing.T) {
	resetActiveFaults(t)
	client := fake.NewSimpleClientset()

	err := InjectWith(context.Background(), client, testMetadata(), "catalog", "disk-fill")
	var lifecycleErr *k8sclient.LifecycleError
	if !errors.As(err, &lifecycleErr) {
		t.Fatalf("error = %v, want a *LifecycleError", err)
	}
	if lifecycleErr.HTTPStatus != 400 || lifecycleErr.Code != "invalid_fault_type" {
		t.Fatalf("error = %+v, want 400 invalid_fault_type", lifecycleErr)
	}
}

func TestInjectWith_UnknownTargetReturns404(t *testing.T) {
	resetActiveFaults(t)
	client := fake.NewSimpleClientset()

	for _, target := range []string{"postgres-catalog", "control-plane", "does-not-exist"} {
		err := InjectWith(context.Background(), client, testMetadata(), target, FaultLatency)
		var lifecycleErr *k8sclient.LifecycleError
		if !errors.As(err, &lifecycleErr) {
			t.Fatalf("target %q: error = %v, want a *LifecycleError", target, err)
		}
		if lifecycleErr.HTTPStatus != 404 || lifecycleErr.Code != "unknown_fault_target" {
			t.Fatalf("target %q: error = %+v, want 404 unknown_fault_target", target, lifecycleErr)
		}
	}
}

// -- zero-pod target (AD-18) --

func TestInjectWith_ZeroPodTargetSucceedsWithEmptySetAndNoDaemonCalls(t *testing.T) {
	resetActiveFaults(t)
	client := fake.NewSimpleClientset() // no pods at all

	daemonCalled := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		daemonCalled = true
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	pointFaultDaemonPortAt(t, server)

	if err := InjectWith(context.Background(), client, testMetadata(), "catalog", FaultLatency); err != nil {
		t.Fatalf("InjectWith() error = %v, want nil for a zero-pod target", err)
	}
	if daemonCalled {
		t.Fatal("fault-daemon was called for a zero-pod target, want no daemon calls at all")
	}

	mu.Lock()
	got, ok := activeFaults["catalog"]
	mu.Unlock()
	if !ok {
		t.Fatal("no active fault recorded, want an empty pod set recorded")
	}
	if got.FaultType != FaultLatency {
		t.Errorf("recorded FaultType = %q, want %q", got.FaultType, FaultLatency)
	}
	if len(got.PodNames) != 0 {
		t.Errorf("recorded PodNames = %v, want empty", got.PodNames)
	}
}

// -- already-active (AD-18's 409) --

func TestInjectWith_AlreadyActiveReturns409AndLeavesOriginalUnchanged(t *testing.T) {
	resetActiveFaults(t)
	client := fake.NewSimpleClientset() // zero pods keeps this test independent of the daemon path

	if err := InjectWith(context.Background(), client, testMetadata(), "catalog", FaultLatency); err != nil {
		t.Fatalf("first InjectWith() error = %v, want nil", err)
	}

	err := InjectWith(context.Background(), client, testMetadata(), "catalog", FaultAbort)
	var lifecycleErr *k8sclient.LifecycleError
	if !errors.As(err, &lifecycleErr) {
		t.Fatalf("second InjectWith() error = %v, want a *LifecycleError", err)
	}
	if lifecycleErr.HTTPStatus != 409 || lifecycleErr.Code != "fault_already_active" {
		t.Fatalf("error = %+v, want 409 fault_already_active", lifecycleErr)
	}

	mu.Lock()
	got := activeFaults["catalog"]
	mu.Unlock()
	if got.FaultType != FaultLatency {
		t.Errorf("recorded FaultType = %q, want %q (original fault's state must be unchanged by the rejected second call)", got.FaultType, FaultLatency)
	}
}

// -- happy path: latency, 2 pods, exact pod set + daemon calls per pod --

func TestInjectWith_LatencyHappyPathRecordsExactPodSetAndCallsDaemonPerPod(t *testing.T) {
	resetActiveFaults(t)

	// Also covers "callFaultDaemon sends the header": faultDaemonToken is a
	// package-level var purely for this kind of white-box test override
	// (mirrors faultDaemonPort's own convention).
	origToken := faultDaemonToken
	faultDaemonToken = "test-token-abc"
	t.Cleanup(func() { faultDaemonToken = origToken })

	pod1 := podFixture("catalog-aaa", "catalog", "node-a", "container-aaa")
	pod2 := podFixture("catalog-bbb", "catalog", "node-a", "container-bbb")
	// A different service's pod, on the same node -- must never be touched.
	otherPod := podFixture("checkout-ccc", "checkout", "node-a", "container-ccc")
	daemonPod := daemonPodFixture("fault-daemon-node-a", "node-a", "127.0.0.1")

	client := fake.NewSimpleClientset(pod1, pod2, otherPod, daemonPod)

	var mu2 sync.Mutex
	var applyContainerIDs []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/apply" {
			t.Errorf("unexpected daemon call to %q, want only /apply", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-token-abc" {
			t.Errorf("Authorization header = %q, want %q", got, "Bearer test-token-abc")
		}
		var body struct {
			ContainerID string `json:"container_id"`
			FaultType   string `json:"fault_type"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode daemon request: %v", err)
		}
		if body.FaultType != FaultLatency {
			t.Errorf("fault_type = %q, want %q", body.FaultType, FaultLatency)
		}
		mu2.Lock()
		applyContainerIDs = append(applyContainerIDs, body.ContainerID)
		mu2.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	pointFaultDaemonPortAt(t, server)

	if err := InjectWith(context.Background(), client, testMetadata(), "catalog", FaultLatency); err != nil {
		t.Fatalf("InjectWith() error = %v, want nil", err)
	}

	mu2.Lock()
	gotContainerIDs := append([]string(nil), applyContainerIDs...)
	mu2.Unlock()
	wantContainerIDs := map[string]bool{"container-aaa": true, "container-bbb": true}
	if len(gotContainerIDs) != 2 {
		t.Fatalf("daemon received %d /apply calls, want 2: %v", len(gotContainerIDs), gotContainerIDs)
	}
	for _, id := range gotContainerIDs {
		if !wantContainerIDs[id] {
			t.Errorf("daemon received unexpected container_id %q (checkout's pod must never be touched)", id)
		}
	}

	mu.Lock()
	got := activeFaults["catalog"]
	mu.Unlock()
	if got.FaultType != FaultLatency {
		t.Errorf("recorded FaultType = %q, want %q", got.FaultType, FaultLatency)
	}
	gotPods := map[string]bool{}
	for _, n := range got.PodNames {
		gotPods[n] = true
	}
	if len(gotPods) != 2 || !gotPods["catalog-aaa"] || !gotPods["catalog-bbb"] {
		t.Errorf("recorded PodNames = %v, want exactly [catalog-aaa catalog-bbb]", got.PodNames)
	}
}

// -- partial failure: revert applied, no active state left (AD-18) --

func TestInjectWith_PartialFailureRevertsAppliedPodsAndRecordsNothing(t *testing.T) {
	resetActiveFaults(t)

	pod1 := podFixture("catalog-aaa", "catalog", "node-a", "container-aaa")
	pod2 := podFixture("catalog-bbb", "catalog", "node-a", "container-bbb")
	daemonPod := daemonPodFixture("fault-daemon-node-a", "node-a", "127.0.0.1")
	client := fake.NewSimpleClientset(pod1, pod2, daemonPod)

	var mu2 sync.Mutex
	var applyCount, revertCount int
	var revertedContainerIDs []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ContainerID string `json:"container_id"`
			FaultType   string `json:"fault_type"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode daemon request: %v", err)
		}

		mu2.Lock()
		defer mu2.Unlock()
		switch r.URL.Path {
		case "/apply":
			applyCount++
			if applyCount == 1 {
				w.WriteHeader(http.StatusOK)
				return
			}
			// Second pod's apply fails -- InjectWith must revert the first.
			w.WriteHeader(http.StatusInternalServerError)
		case "/revert":
			revertCount++
			revertedContainerIDs = append(revertedContainerIDs, body.ContainerID)
			w.WriteHeader(http.StatusOK)
		default:
			t.Errorf("unexpected daemon call to %q", r.URL.Path)
		}
	}))
	defer server.Close()
	pointFaultDaemonPortAt(t, server)

	err := InjectWith(context.Background(), client, testMetadata(), "catalog", FaultAbort)
	var lifecycleErr *k8sclient.LifecycleError
	if !errors.As(err, &lifecycleErr) {
		t.Fatalf("error = %v, want a *LifecycleError", err)
	}
	if lifecycleErr.HTTPStatus != 502 || lifecycleErr.Code != "fault_application_failed" {
		t.Fatalf("error = %+v, want 502 fault_application_failed", lifecycleErr)
	}

	mu2.Lock()
	gotApplyCount, gotRevertCount := applyCount, revertCount
	gotReverted := append([]string(nil), revertedContainerIDs...)
	mu2.Unlock()
	if gotApplyCount != 2 {
		t.Fatalf("apply calls = %d, want 2 (attempted on both pods)", gotApplyCount)
	}
	if gotRevertCount != 1 {
		t.Fatalf("revert calls = %d, want exactly 1 (only the pod that actually succeeded)", gotRevertCount)
	}
	if len(gotReverted) != 1 || gotReverted[0] == "" {
		t.Fatalf("reverted container ids = %v, want exactly one non-empty entry", gotReverted)
	}

	mu.Lock()
	_, stillActive := activeFaults["catalog"]
	mu.Unlock()
	if stillActive {
		t.Fatal("active fault still recorded after a partial failure, want it removed (no partial-success state)")
	}
}

// -- no fault-daemon pod on the target's node --

func TestInjectWith_NoFaultDaemonPodOnNodeReturns502(t *testing.T) {
	resetActiveFaults(t)

	pod1 := podFixture("catalog-aaa", "catalog", "node-a", "container-aaa")
	client := fake.NewSimpleClientset(pod1) // no fault-daemon pod at all

	err := InjectWith(context.Background(), client, testMetadata(), "catalog", FaultLatency)
	var lifecycleErr *k8sclient.LifecycleError
	if !errors.As(err, &lifecycleErr) {
		t.Fatalf("error = %v, want a *LifecycleError", err)
	}
	if lifecycleErr.HTTPStatus != 502 || lifecycleErr.Code != "fault_application_failed" {
		t.Fatalf("error = %+v, want 502 fault_application_failed", lifecycleErr)
	}

	mu.Lock()
	_, stillActive := activeFaults["catalog"]
	mu.Unlock()
	if stillActive {
		t.Fatal("active fault recorded despite the daemon lookup failing")
	}
}

// -- pod-list failure --

func TestInjectWith_ListPodsFailureReturns502(t *testing.T) {
	resetActiveFaults(t)

	client := fake.NewSimpleClientset()
	client.PrependReactor("list", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("dial tcp 127.0.0.1:6443: connect: connection refused")
	})

	err := InjectWith(context.Background(), client, testMetadata(), "catalog", FaultLatency)
	var lifecycleErr *k8sclient.LifecycleError
	if !errors.As(err, &lifecycleErr) {
		t.Fatalf("error = %v, want a *LifecycleError", err)
	}
	if lifecycleErr.HTTPStatus != 502 || lifecycleErr.Code != "fault_application_failed" {
		t.Fatalf("error = %+v, want 502 fault_application_failed", lifecycleErr)
	}
}

// -- cpu-stress: ephemeral container path, no daemon involvement --

func TestInjectWith_CPUStressAddsEphemeralContainerPerPodNoDaemonCalls(t *testing.T) {
	resetActiveFaults(t)

	pod1 := podFixture("catalog-aaa", "catalog", "node-a", "container-aaa")
	pod2 := podFixture("catalog-bbb", "catalog", "node-a", "container-bbb")
	client := fake.NewSimpleClientset(pod1, pod2)

	daemonCalled := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		daemonCalled = true
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	pointFaultDaemonPortAt(t, server)

	if err := InjectWith(context.Background(), client, testMetadata(), "catalog", FaultCPUStress); err != nil {
		t.Fatalf("InjectWith() error = %v, want nil", err)
	}
	if daemonCalled {
		t.Fatal("fault-daemon was called for cpu-stress, want no daemon involvement at all (AD-5)")
	}

	for _, name := range []string{"catalog-aaa", "catalog-bbb"} {
		got, err := client.CoreV1().Pods(k8sclient.Namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			t.Fatalf("get pod %q: %v", name, err)
		}
		if len(got.Spec.EphemeralContainers) != 1 {
			t.Fatalf("pod %q: EphemeralContainers = %d, want 1", name, len(got.Spec.EphemeralContainers))
		}
		ec := got.Spec.EphemeralContainers[0]
		if ec.TargetContainerName != "catalog" {
			t.Errorf("pod %q: TargetContainerName = %q, want %q", name, ec.TargetContainerName, "catalog")
		}
		if ec.Image != cpuStressImage {
			t.Errorf("pod %q: Image = %q, want %q", name, ec.Image, cpuStressImage)
		}
	}

	mu.Lock()
	got := activeFaults["catalog"]
	mu.Unlock()
	if got.FaultType != FaultCPUStress {
		t.Errorf("recorded FaultType = %q, want %q", got.FaultType, FaultCPUStress)
	}
}

// TestInjectWith_CPUStressPartialFailureStopsAndRecordsNothing mirrors
// TestInjectWith_PartialFailureRevertsAppliedPodsAndRecordsNothing's own
// shape for cpu-stress's own stop-on-first-failure path: applyCPUStress
// never attempts to remove an already-added ephemeral container (it
// can't, per addCPUStressContainer's own doc comment), so this only
// asserts the second pod is never touched and the reservation is released
// -- not a revert of the first pod's own (permanent) ephemeral container.
func TestInjectWith_CPUStressPartialFailureStopsAndRecordsNothing(t *testing.T) {
	resetActiveFaults(t)

	pod1 := podFixture("catalog-aaa", "catalog", "node-a", "container-aaa")
	pod2 := podFixture("catalog-bbb", "catalog", "node-a", "container-bbb")
	client := fake.NewSimpleClientset(pod1, pod2)

	var mu2 sync.Mutex
	updateCount := 0
	client.PrependReactor("update", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		if action.GetSubresource() != "ephemeralcontainers" {
			return false, nil, nil
		}
		mu2.Lock()
		updateCount++
		count := updateCount
		mu2.Unlock()
		if count == 2 {
			return true, nil, errors.New("simulated ephemeral container update failure")
		}
		return false, nil, nil
	})

	err := InjectWith(context.Background(), client, testMetadata(), "catalog", FaultCPUStress)
	var lifecycleErr *k8sclient.LifecycleError
	if !errors.As(err, &lifecycleErr) {
		t.Fatalf("error = %v, want a *LifecycleError", err)
	}
	if lifecycleErr.HTTPStatus != 502 || lifecycleErr.Code != "fault_application_failed" {
		t.Fatalf("error = %+v, want 502 fault_application_failed", lifecycleErr)
	}

	var totalEphemeral int
	for _, name := range []string{"catalog-aaa", "catalog-bbb"} {
		p, getErr := client.CoreV1().Pods(k8sclient.Namespace).Get(context.Background(), name, metav1.GetOptions{})
		if getErr != nil {
			t.Fatalf("get pod %q: %v", name, getErr)
		}
		totalEphemeral += len(p.Spec.EphemeralContainers)
	}
	if totalEphemeral != 1 {
		t.Fatalf("total ephemeral containers across both pods = %d, want exactly 1 (stop-on-first-failure, only the first pod touched)", totalEphemeral)
	}

	mu.Lock()
	_, stillActive := activeFaults["catalog"]
	mu.Unlock()
	if stillActive {
		t.Fatal("active fault still recorded after a cpu-stress partial failure, want it removed (no partial-success state)")
	}
}

// -- addCPUStressContainer's relaxed no-recollide guard (spec-6-2, round 2) --

// TestAddCPUStressContainer_SkipsOnlyWhenExistingMatchIsStillRunning covers
// the fix: the no-recollide guard must key off the pod's own live status
// (Running vs Terminated), not merely "does a prefix-matching entry exist
// in Spec at all" -- a Terminated one must never block a fresh add.
func TestAddCPUStressContainer_SkipsOnlyWhenExistingMatchIsStillRunning(t *testing.T) {
	for _, tc := range []struct {
		name          string
		terminated    bool
		wantEphemeral int
		wantUpdated   bool
	}{
		{name: "running match blocks re-add", terminated: false, wantEphemeral: 1, wantUpdated: false},
		{name: "terminated match allows re-add", terminated: true, wantEphemeral: 2, wantUpdated: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pod := cpuStressPodFixture("catalog-aaa", "catalog", "node-a", "cloudbench-fault-cpu-stress-1", tc.terminated)
			// cpuStressPodFixture's own Status doesn't carry a matching Spec
			// entry (it only sets Status.EphemeralContainerStatuses) -- add
			// one here so this fixture looks like a pod that already went
			// through one real inject() (Spec entry + Status entry both
			// present), matching addCPUStressContainer's own real input
			// shape.
			pod.Spec.EphemeralContainers = []corev1.EphemeralContainer{
				{EphemeralContainerCommon: corev1.EphemeralContainerCommon{Name: "cloudbench-fault-cpu-stress-1"}, TargetContainerName: "catalog"},
			}
			client := fake.NewSimpleClientset(pod)

			updated := false
			client.PrependReactor("update", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
				if action.GetSubresource() == "ephemeralcontainers" {
					updated = true
				}
				return false, nil, nil
			})

			if err := addCPUStressContainer(context.Background(), client, *pod); err != nil {
				t.Fatalf("addCPUStressContainer() error = %v, want nil", err)
			}

			got, err := client.CoreV1().Pods(k8sclient.Namespace).Get(context.Background(), "catalog-aaa", metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get pod: %v", err)
			}
			if len(got.Spec.EphemeralContainers) != tc.wantEphemeral {
				t.Errorf("EphemeralContainers = %d, want %d", len(got.Spec.EphemeralContainers), tc.wantEphemeral)
			}
			if updated != tc.wantUpdated {
				t.Errorf("UpdateEphemeralContainers called = %v, want %v", updated, tc.wantUpdated)
			}
		})
	}
}

// TestAddCPUStressContainer_SkipsWhenExistingMatchIsPending covers the
// third state runningCPUStressContainer can report (spec-6-2 round 3): a
// Spec entry with no Status entry yet (the kubelet hasn't reported it) must
// also block re-adding -- the conservative choice, since this function
// can't tell whether the existing entry still needs to run.
func TestAddCPUStressContainer_SkipsWhenExistingMatchIsPending(t *testing.T) {
	pod := podFixture("catalog-aaa", "catalog", "node-a", "container-aaa")
	pod.Spec.EphemeralContainers = []corev1.EphemeralContainer{
		{EphemeralContainerCommon: corev1.EphemeralContainerCommon{Name: "cloudbench-fault-cpu-stress-1"}, TargetContainerName: "catalog"},
	}
	client := fake.NewSimpleClientset(pod)

	updated := false
	client.PrependReactor("update", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		if action.GetSubresource() == "ephemeralcontainers" {
			updated = true
		}
		return false, nil, nil
	})

	if err := addCPUStressContainer(context.Background(), client, *pod); err != nil {
		t.Fatalf("addCPUStressContainer() error = %v, want nil", err)
	}

	got, err := client.CoreV1().Pods(k8sclient.Namespace).Get(context.Background(), "catalog-aaa", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get pod: %v", err)
	}
	if len(got.Spec.EphemeralContainers) != 1 {
		t.Errorf("EphemeralContainers = %d, want 1 (no re-add while the existing entry's status is still pending)", len(got.Spec.EphemeralContainers))
	}
	if updated {
		t.Error("UpdateEphemeralContainers called, want no update while the existing entry's status is still pending")
	}
}

// TestInjectWith_CPUStressReInjectOnSamePodSucceedsAfterPriorContainerTerminated
// is the end-to-end proof of the spec's own "immediately inject-able again"
// promise for cpu-stress specifically: inject, simulate clear() having
// terminated the first ephemeral container (the fake clientset never
// simulates a real kubelet, so this is done directly), release the
// reservation the same way ClearWith's own compare-and-delete would, then
// inject again on the identical pod -- it must succeed and add a *second*
// ephemeral container, never silently no-op just because an earlier
// (now-Terminated) one still exists on the pod (Kubernetes provides no way
// to remove it).
func TestInjectWith_CPUStressReInjectOnSamePodSucceedsAfterPriorContainerTerminated(t *testing.T) {
	resetActiveFaults(t)

	pod := podFixture("catalog-aaa", "catalog", "node-a", "container-aaa")
	client := fake.NewSimpleClientset(pod)

	if err := InjectWith(context.Background(), client, testMetadata(), "catalog", FaultCPUStress); err != nil {
		t.Fatalf("first InjectWith() error = %v, want nil", err)
	}

	first, err := client.CoreV1().Pods(k8sclient.Namespace).Get(context.Background(), "catalog-aaa", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get pod: %v", err)
	}
	if len(first.Spec.EphemeralContainers) != 1 {
		t.Fatalf("EphemeralContainers = %d, want 1 after first inject", len(first.Spec.EphemeralContainers))
	}
	firstName := first.Spec.EphemeralContainers[0].Name

	// Simulate clear(): the ephemeral container's stress-ng process was
	// killed and the kubelet now reports it Terminated.
	first.Status.EphemeralContainerStatuses = []corev1.ContainerStatus{
		{Name: firstName, State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{}}},
	}
	if _, err := client.CoreV1().Pods(k8sclient.Namespace).Update(context.Background(), first, metav1.UpdateOptions{}); err != nil {
		t.Fatalf("update pod status: %v", err)
	}
	releaseTarget("catalog") // clear()'s own release -- ClearWith's own tests cover its reversal logic separately

	if err := InjectWith(context.Background(), client, testMetadata(), "catalog", FaultCPUStress); err != nil {
		t.Fatalf("second InjectWith() error = %v, want nil (a Terminated earlier container must never block a re-inject)", err)
	}

	second, err := client.CoreV1().Pods(k8sclient.Namespace).Get(context.Background(), "catalog-aaa", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get pod: %v", err)
	}
	if len(second.Spec.EphemeralContainers) != 2 {
		t.Fatalf("EphemeralContainers = %d, want 2 (the Terminated one kept -- can't be removed -- plus a newly-added second one)", len(second.Spec.EphemeralContainers))
	}

	mu.Lock()
	got := activeFaults["catalog"]
	mu.Unlock()
	if got.FaultType != FaultCPUStress {
		t.Errorf("recorded FaultType = %q, want %q", got.FaultType, FaultCPUStress)
	}
}

// TestRunningCPUStressContainer_ScansPastTerminatedEntriesToFindRunningOne
// covers runningCPUStressContainer's own knock-on fix: once a pod can carry
// more than one cloudbench-fault-cpu-stress-* entry, an old Terminated one
// listed first must never shadow a newer Running one listed after it.
func TestRunningCPUStressContainer_ScansPastTerminatedEntriesToFindRunningOne(t *testing.T) {
	resetActiveFaults(t)

	pod := podFixture("catalog-aaa", "catalog", "node-a", "container-aaa")
	pod.Spec.EphemeralContainers = []corev1.EphemeralContainer{
		{EphemeralContainerCommon: corev1.EphemeralContainerCommon{Name: "cloudbench-fault-cpu-stress-1"}, TargetContainerName: "catalog"},
		{EphemeralContainerCommon: corev1.EphemeralContainerCommon{Name: "cloudbench-fault-cpu-stress-2"}, TargetContainerName: "catalog"},
	}
	pod.Status.EphemeralContainerStatuses = []corev1.ContainerStatus{
		{Name: "cloudbench-fault-cpu-stress-1", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{}}},
		{Name: "cloudbench-fault-cpu-stress-2", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}},
	}
	client := fake.NewSimpleClientset(pod)

	setActiveFault(t, "catalog", activeFault{FaultType: FaultCPUStress, PodNames: []string{"catalog-aaa"}})

	var gotContainer string
	origExec := execCommand
	execCommand = func(ctx context.Context, namespace, podName, containerName string, command []string) error {
		gotContainer = containerName
		return nil
	}
	t.Cleanup(func() { execCommand = origExec })

	if err := ClearWith(context.Background(), client, testMetadata(), "catalog"); err != nil {
		t.Fatalf("ClearWith() error = %v, want nil", err)
	}
	if gotContainer != "cloudbench-fault-cpu-stress-2" {
		t.Errorf("exec-killed container = %q, want the still-Running %q, not the earlier Terminated one", gotContainer, "cloudbench-fault-cpu-stress-2")
	}
}

// == ClearWith (Story 6.2) ==

// -- unknown target (checked before activeFaults is ever consulted) --

func TestClearWith_UnknownTargetReturns404(t *testing.T) {
	resetActiveFaults(t)
	client := fake.NewSimpleClientset()

	for _, target := range []string{"postgres-catalog", "control-plane", "does-not-exist"} {
		err := ClearWith(context.Background(), client, testMetadata(), target)
		var lifecycleErr *k8sclient.LifecycleError
		if !errors.As(err, &lifecycleErr) {
			t.Fatalf("target %q: error = %v, want a *LifecycleError", target, err)
		}
		if lifecycleErr.HTTPStatus != 404 || lifecycleErr.Code != "unknown_fault_target" {
			t.Fatalf("target %q: error = %+v, want 404 unknown_fault_target", target, lifecycleErr)
		}
	}
}

// -- no active fault: no-op success, no daemon/exec calls --

func TestClearWith_NoActiveFaultIsNoOpSuccess(t *testing.T) {
	resetActiveFaults(t)
	client := fake.NewSimpleClientset()

	daemonCalled := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		daemonCalled = true
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	pointFaultDaemonPortAt(t, server)

	execCalled := false
	origExec := execCommand
	execCommand = func(ctx context.Context, namespace, podName, containerName string, command []string) error {
		execCalled = true
		return nil
	}
	t.Cleanup(func() { execCommand = origExec })

	if err := ClearWith(context.Background(), client, testMetadata(), "catalog"); err != nil {
		t.Fatalf("ClearWith() error = %v, want nil for a target with no active fault", err)
	}
	if daemonCalled {
		t.Fatal("fault-daemon was called for a target with no active fault, want no daemon calls at all")
	}
	if execCalled {
		t.Fatal("exec was called for a target with no active fault, want no exec calls at all")
	}
}

// -- network fault: /revert called per recorded pod, target released --

func TestClearWith_NetworkFaultRevertsPerPodAndReleasesTarget(t *testing.T) {
	resetActiveFaults(t)

	pod1 := podFixture("catalog-aaa", "catalog", "node-a", "container-aaa")
	pod2 := podFixture("catalog-bbb", "catalog", "node-a", "container-bbb")
	daemonPod := daemonPodFixture("fault-daemon-node-a", "node-a", "127.0.0.1")
	client := fake.NewSimpleClientset(pod1, pod2, daemonPod)

	setActiveFault(t, "catalog", activeFault{FaultType: FaultLatency, PodNames: []string{"catalog-aaa", "catalog-bbb"}})

	var mu2 sync.Mutex
	var revertedContainerIDs []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/revert" {
			t.Errorf("unexpected daemon call to %q, want only /revert", r.URL.Path)
		}
		var body struct {
			ContainerID string `json:"container_id"`
			FaultType   string `json:"fault_type"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode daemon request: %v", err)
		}
		if body.FaultType != FaultLatency {
			t.Errorf("fault_type = %q, want %q", body.FaultType, FaultLatency)
		}
		mu2.Lock()
		revertedContainerIDs = append(revertedContainerIDs, body.ContainerID)
		mu2.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	pointFaultDaemonPortAt(t, server)

	if err := ClearWith(context.Background(), client, testMetadata(), "catalog"); err != nil {
		t.Fatalf("ClearWith() error = %v, want nil", err)
	}

	mu2.Lock()
	got := append([]string(nil), revertedContainerIDs...)
	mu2.Unlock()
	want := map[string]bool{"container-aaa": true, "container-bbb": true}
	if len(got) != 2 {
		t.Fatalf("daemon received %d /revert calls, want 2: %v", len(got), got)
	}
	for _, id := range got {
		if !want[id] {
			t.Errorf("daemon reverted unexpected container_id %q", id)
		}
	}

	mu.Lock()
	_, stillActive := activeFaults["catalog"]
	mu.Unlock()
	if stillActive {
		t.Fatal("active fault still recorded after a fully-successful clear, want it released")
	}
}

// -- cpu-stress: exec-kill SIGKILL per running ephemeral container, target released --

func TestClearWith_CPUStressExecKillsPerRunningEphemeralContainerAndReleasesTarget(t *testing.T) {
	resetActiveFaults(t)

	pod1 := cpuStressPodFixture("catalog-aaa", "catalog", "node-a", "cloudbench-fault-cpu-stress-1", false)
	pod2 := cpuStressPodFixture("catalog-bbb", "catalog", "node-a", "cloudbench-fault-cpu-stress-2", false)
	client := fake.NewSimpleClientset(pod1, pod2)

	setActiveFault(t, "catalog", activeFault{FaultType: FaultCPUStress, PodNames: []string{"catalog-aaa", "catalog-bbb"}})

	var mu2 sync.Mutex
	var killed []string
	origExec := execCommand
	execCommand = func(ctx context.Context, namespace, podName, containerName string, command []string) error {
		mu2.Lock()
		killed = append(killed, podName+"/"+containerName)
		mu2.Unlock()
		// Never a hardcoded "kill -9 1" (PID 1 is the domain-service
		// container's own entrypoint in the shared PID namespace, not
		// stress-ng -- the spec's Always section) -- the command must
		// instead be a shell script that kills everything else in the
		// namespace except PID 1 and its own exec-session PID.
		wantCmd := []string{"sh", "-c", killStressNGScript}
		if len(command) != len(wantCmd) || command[0] != wantCmd[0] || command[1] != wantCmd[1] || command[2] != wantCmd[2] {
			t.Errorf("command = %v, want %v", command, wantCmd)
		}
		script := command[len(command)-1]
		if !strings.Contains(script, `"$pid" = "1"`) {
			t.Errorf("command = %v, want the script to explicitly exclude PID 1", command)
		}
		if !strings.Contains(script, "self") {
			t.Errorf("command = %v, want the script to exclude its own exec-session PID", command)
		}
		if namespace != k8sclient.Namespace {
			t.Errorf("namespace = %q, want %q", namespace, k8sclient.Namespace)
		}
		return nil
	}
	t.Cleanup(func() { execCommand = origExec })

	if err := ClearWith(context.Background(), client, testMetadata(), "catalog"); err != nil {
		t.Fatalf("ClearWith() error = %v, want nil", err)
	}

	mu2.Lock()
	got := append([]string(nil), killed...)
	mu2.Unlock()
	want := map[string]bool{
		"catalog-aaa/cloudbench-fault-cpu-stress-1": true,
		"catalog-bbb/cloudbench-fault-cpu-stress-2": true,
	}
	if len(got) != 2 {
		t.Fatalf("exec-killed %d containers, want 2: %v", len(got), got)
	}
	for _, k := range got {
		if !want[k] {
			t.Errorf("unexpected exec-kill target %q", k)
		}
	}

	mu.Lock()
	_, stillActive := activeFaults["catalog"]
	mu.Unlock()
	if stillActive {
		t.Fatal("active fault still recorded after a fully-successful clear, want it released")
	}
}

// -- cpu-stress: an already-Terminated ephemeral container is a silent no-op --

func TestClearWith_CPUStressTerminatedEphemeralContainerIsNoOp(t *testing.T) {
	resetActiveFaults(t)

	pod1 := cpuStressPodFixture("catalog-aaa", "catalog", "node-a", "cloudbench-fault-cpu-stress-1", true)
	client := fake.NewSimpleClientset(pod1)

	setActiveFault(t, "catalog", activeFault{FaultType: FaultCPUStress, PodNames: []string{"catalog-aaa"}})

	execCalled := false
	origExec := execCommand
	execCommand = func(ctx context.Context, namespace, podName, containerName string, command []string) error {
		execCalled = true
		return nil
	}
	t.Cleanup(func() { execCommand = origExec })

	if err := ClearWith(context.Background(), client, testMetadata(), "catalog"); err != nil {
		t.Fatalf("ClearWith() error = %v, want nil", err)
	}
	if execCalled {
		t.Fatal("exec was called for an already-Terminated ephemeral container, want a silent no-op")
	}

	mu.Lock()
	_, stillActive := activeFaults["catalog"]
	mu.Unlock()
	if stillActive {
		t.Fatal("active fault still recorded after a fully-successful clear, want it released")
	}
}

// -- recorded pod gone: silently skipped, remaining pods still cleared --

func TestClearWith_RecordedPodGoneIsSkippedRemainingClearedSucceeds(t *testing.T) {
	resetActiveFaults(t)

	pod2 := podFixture("catalog-bbb", "catalog", "node-a", "container-bbb")
	daemonPod := daemonPodFixture("fault-daemon-node-a", "node-a", "127.0.0.1")
	client := fake.NewSimpleClientset(pod2, daemonPod) // catalog-aaa deliberately absent (scaled down since injection)

	setActiveFault(t, "catalog", activeFault{FaultType: FaultAbort, PodNames: []string{"catalog-aaa", "catalog-bbb"}})

	revertCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		revertCount++
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	pointFaultDaemonPortAt(t, server)

	if err := ClearWith(context.Background(), client, testMetadata(), "catalog"); err != nil {
		t.Fatalf("ClearWith() error = %v, want nil (a missing recorded pod must be silently skipped)", err)
	}
	if revertCount != 1 {
		t.Fatalf("/revert calls = %d, want exactly 1 (only the still-existing pod)", revertCount)
	}

	mu.Lock()
	_, stillActive := activeFaults["catalog"]
	mu.Unlock()
	if stillActive {
		t.Fatal("active fault still recorded after a fully-successful clear, want it released")
	}
}

// -- reversal fails for a pod that still exists: 502, activeFaults kept, remaining pods still attempted --

func TestClearWith_RevertFailureOnExistingPodReturns502AndKeepsActiveFaultsAndAttemptsRemaining(t *testing.T) {
	resetActiveFaults(t)

	pod1 := podFixture("catalog-aaa", "catalog", "node-a", "container-aaa")
	pod2 := podFixture("catalog-bbb", "catalog", "node-a", "container-bbb")
	daemonPod := daemonPodFixture("fault-daemon-node-a", "node-a", "127.0.0.1")
	client := fake.NewSimpleClientset(pod1, pod2, daemonPod)

	orig := activeFault{FaultType: FaultLatency, PodNames: []string{"catalog-aaa", "catalog-bbb"}}
	setActiveFault(t, "catalog", orig)

	var mu2 sync.Mutex
	revertCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu2.Lock()
		revertCount++
		count := revertCount
		mu2.Unlock()
		if count == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	pointFaultDaemonPortAt(t, server)

	err := ClearWith(context.Background(), client, testMetadata(), "catalog")
	var lifecycleErr *k8sclient.LifecycleError
	if !errors.As(err, &lifecycleErr) {
		t.Fatalf("error = %v, want a *LifecycleError", err)
	}
	if lifecycleErr.HTTPStatus != 502 || lifecycleErr.Code != "fault_application_failed" {
		t.Fatalf("error = %+v, want 502 fault_application_failed", lifecycleErr)
	}

	mu2.Lock()
	gotRevertCount := revertCount
	mu2.Unlock()
	if gotRevertCount != 2 {
		t.Fatalf("/revert calls = %d, want 2 (both pods attempted despite the first failing)", gotRevertCount)
	}

	mu.Lock()
	got, stillActive := activeFaults["catalog"]
	mu.Unlock()
	if !stillActive {
		t.Fatal("active fault removed after a failed clear, want it kept (retry-safe)")
	}
	if got.FaultType != orig.FaultType || len(got.PodNames) != len(orig.PodNames) {
		t.Errorf("recorded fault = %+v, want unchanged %+v", got, orig)
	}
}

// -- cpu-stress exec-kill fails for a still-existing/running container: 502, activeFaults kept --

func TestClearWith_CPUStressExecFailureReturns502AndKeepsActiveFaults(t *testing.T) {
	resetActiveFaults(t)

	pod1 := cpuStressPodFixture("catalog-aaa", "catalog", "node-a", "cloudbench-fault-cpu-stress-1", false)
	client := fake.NewSimpleClientset(pod1)

	orig := activeFault{FaultType: FaultCPUStress, PodNames: []string{"catalog-aaa"}}
	setActiveFault(t, "catalog", orig)

	origExec := execCommand
	execCommand = func(ctx context.Context, namespace, podName, containerName string, command []string) error {
		return errors.New("exec failed: connection refused")
	}
	t.Cleanup(func() { execCommand = origExec })

	err := ClearWith(context.Background(), client, testMetadata(), "catalog")
	var lifecycleErr *k8sclient.LifecycleError
	if !errors.As(err, &lifecycleErr) {
		t.Fatalf("error = %v, want a *LifecycleError", err)
	}
	if lifecycleErr.HTTPStatus != 502 || lifecycleErr.Code != "fault_application_failed" {
		t.Fatalf("error = %+v, want 502 fault_application_failed", lifecycleErr)
	}

	mu.Lock()
	got, stillActive := activeFaults["catalog"]
	mu.Unlock()
	if !stillActive {
		t.Fatal("active fault removed after a failed clear, want it kept (retry-safe)")
	}
	if got.FaultType != orig.FaultType {
		t.Errorf("recorded fault = %+v, want unchanged %+v", got, orig)
	}
}

// -- cpu-stress: kubelet-status propagation lag must never be a silent no-op (spec-6-2, round 3) --

// TestClearWith_CPUStressPendingKubeletStatusReturns502AndKeepsActiveFaults
// covers the round-3 data-loss fix: a fast inject()-then-clear() can reach
// ClearWith before the kubelet has reported the just-added ephemeral
// container's Status at all, even though it's already present in
// Spec.EphemeralContainers (populated synchronously by
// addCPUStressContainer's own API call). Treating that as "nothing to
// kill" would report clear() as fully successful and release
// activeFaults, permanently losing track of a fault about to actually
// start running. It must instead be a genuine 502 (activeFaults kept,
// retryable), and no exec attempt should be made against a container the
// kubelet hasn't even confirmed exists yet.
func TestClearWith_CPUStressPendingKubeletStatusReturns502AndKeepsActiveFaults(t *testing.T) {
	resetActiveFaults(t)

	pod := podFixture("catalog-aaa", "catalog", "node-a", "container-aaa")
	// Spec carries the ephemeral container (as addCPUStressContainer's own
	// UpdateEphemeralContainers call would have left it immediately), but
	// Status has no corresponding entry at all yet.
	pod.Spec.EphemeralContainers = []corev1.EphemeralContainer{
		{EphemeralContainerCommon: corev1.EphemeralContainerCommon{Name: "cloudbench-fault-cpu-stress-1"}, TargetContainerName: "catalog"},
	}
	client := fake.NewSimpleClientset(pod)

	orig := activeFault{FaultType: FaultCPUStress, PodNames: []string{"catalog-aaa"}}
	setActiveFault(t, "catalog", orig)

	execCalled := false
	origExec := execCommand
	execCommand = func(ctx context.Context, namespace, podName, containerName string, command []string) error {
		execCalled = true
		return nil
	}
	t.Cleanup(func() { execCommand = origExec })

	err := ClearWith(context.Background(), client, testMetadata(), "catalog")
	var lifecycleErr *k8sclient.LifecycleError
	if !errors.As(err, &lifecycleErr) {
		t.Fatalf("error = %v, want a *LifecycleError", err)
	}
	if lifecycleErr.HTTPStatus != 502 || lifecycleErr.Code != "fault_application_failed" {
		t.Fatalf("error = %+v, want 502 fault_application_failed (a pending kubelet-unreported container must never be treated as a silent no-op)", lifecycleErr)
	}
	if execCalled {
		t.Fatal("exec was called for a container the kubelet hasn't confirmed exists yet, want no exec attempt")
	}

	mu.Lock()
	got, stillActive := activeFaults["catalog"]
	mu.Unlock()
	if !stillActive {
		t.Fatal("active fault removed despite a pending/unconfirmed cpu-stress container, want it kept (retry-safe)")
	}
	if got.FaultType != orig.FaultType {
		t.Errorf("recorded fault = %+v, want unchanged %+v", got, orig)
	}
}

// TestRunningCPUStressContainer_ReturnsPendingWhenSpecEntryHasNoStatusYet is
// the function-level unit test for the same fix: a Spec entry with no
// corresponding Status entry at all must report cpuStressContainerPending,
// never cpuStressContainerNone.
func TestRunningCPUStressContainer_ReturnsPendingWhenSpecEntryHasNoStatusYet(t *testing.T) {
	pod := podFixture("catalog-aaa", "catalog", "node-a", "container-aaa")
	pod.Spec.EphemeralContainers = []corev1.EphemeralContainer{
		{EphemeralContainerCommon: corev1.EphemeralContainerCommon{Name: "cloudbench-fault-cpu-stress-1"}, TargetContainerName: "catalog"},
	}

	name, state := runningCPUStressContainer(*pod)
	if state != cpuStressContainerPending {
		t.Fatalf("state = %v, want cpuStressContainerPending", state)
	}
	if name != "cloudbench-fault-cpu-stress-1" {
		t.Errorf("name = %q, want the pending container's own name", name)
	}
}

// -- compare-and-delete: a concurrent InjectWith finalize during Clear must never be silently released --

// TestClearWith_CompareAndDeleteSkipsReleaseWhenActiveFaultChangedConcurrently
// proves the fix for the race spec-6-2's Always section describes
// (releaseTargetIfUnchanged's own compare-and-delete): ClearWith
// reads its own activeFaults[target] snapshot once, at the start. If, by the
// time ClearWith is ready to release, the map no longer holds that exact
// snapshot (e.g. a concurrent InjectWith's own reserveTarget/finalizeTarget
// split raced in between -- ClearWith read InjectWith's placeholder entry,
// did no reversal work for its empty pod set, and would otherwise
// unconditionally delete whatever InjectWith has, by then, finalized),
// ClearWith must report a 502 instead of releasing that unrelated,
// concurrently-written entry. Simulated deterministically (no real
// goroutines/timing needed): a "get pods" reactor performs the "concurrent
// finalize" as a side effect of ClearWith's own first (and only) pod
// lookup, then falls through to the fake clientset's normal NotFound
// handling for that lookup.
func TestClearWith_CompareAndDeleteSkipsReleaseWhenActiveFaultChangedConcurrently(t *testing.T) {
	resetActiveFaults(t)

	// The snapshot ClearWith reads at its own start -- shaped like
	// InjectWith's own reserveTarget placeholder would be if PodNames were
	// non-empty; a single (about-to-be-reported-gone) recorded pod is used
	// here purely to give ClearWith's own Get call a hook to race against,
	// not to claim the placeholder itself always has pods recorded.
	snapshot := activeFault{FaultType: FaultLatency, PodNames: []string{"catalog-aaa"}}
	setActiveFault(t, "catalog", snapshot)

	// The fault a concurrent InjectWith finalizes in the map while
	// ClearWith's own pod loop is still running -- a real, different,
	// still-active fault that must never be silently dropped.
	concurrentFault := activeFault{FaultType: FaultCPUStress, PodNames: []string{"catalog-real-1", "catalog-real-2"}}

	client := fake.NewSimpleClientset() // catalog-aaa deliberately absent -> a natural NotFound
	client.PrependReactor("get", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		setActiveFault(t, "catalog", concurrentFault)
		return false, nil, nil // let the fake clientset's own tracker report NotFound as usual
	})

	err := ClearWith(context.Background(), client, testMetadata(), "catalog")
	var lifecycleErr *k8sclient.LifecycleError
	if !errors.As(err, &lifecycleErr) {
		t.Fatalf("error = %v, want a *LifecycleError", err)
	}
	if lifecycleErr.HTTPStatus != 502 || lifecycleErr.Code != "fault_application_failed" {
		t.Fatalf("error = %+v, want 502 fault_application_failed", lifecycleErr)
	}

	mu.Lock()
	got, exists := activeFaults["catalog"]
	mu.Unlock()
	if !exists {
		t.Fatal("active fault entry was deleted despite changing concurrently, want the concurrently-finalized entry preserved")
	}
	if !activeFaultsEqual(got, concurrentFault) {
		t.Errorf("recorded fault = %+v, want the concurrently-finalized entry %+v left untouched", got, concurrentFault)
	}
}

// TestClearWith_CompareAndDeleteTreatsAlreadyGoneAsSuccess covers the round-2
// fix to releaseTargetIfUnchanged/ClearWith: when the entry is simply
// already gone by the time of the compare-and-delete (e.g. a concurrent
// sibling Clear() call on the same target released it first), that must be
// treated as success -- the caller's own desired end state (target
// cleared) is already achieved -- not folded into the same 502 the
// "changed to something else" case reports. Simulated the same
// deterministic way as the concurrent-finalize test above: a "get pods"
// reactor performs the "sibling Clear() already released it" side effect
// during ClearWith's own pod lookup.
func TestClearWith_CompareAndDeleteTreatsAlreadyGoneAsSuccess(t *testing.T) {
	resetActiveFaults(t)

	snapshot := activeFault{FaultType: FaultLatency, PodNames: []string{"catalog-aaa"}}
	setActiveFault(t, "catalog", snapshot)

	client := fake.NewSimpleClientset() // catalog-aaa deliberately absent -> a natural NotFound
	client.PrependReactor("get", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		releaseTarget("catalog") // the "sibling Clear() already released it" side effect
		return false, nil, nil   // let the fake clientset's own tracker report NotFound as usual
	})

	if err := ClearWith(context.Background(), client, testMetadata(), "catalog"); err != nil {
		t.Fatalf("ClearWith() error = %v, want nil (the entry being already gone is success, not a conflict)", err)
	}

	mu.Lock()
	_, exists := activeFaults["catalog"]
	mu.Unlock()
	if exists {
		t.Fatal("active fault entry present after ClearWith(), want it to remain gone (nothing to release)")
	}
}

// -- Get failure on a still-existing pod (not NotFound) is a genuine reversal failure, not a silent skip --

// TestClearWith_GetPodTransientErrorReturns502AndKeepsActiveFaults mirrors
// TestInjectWith_ListPodsFailureReturns502's own PrependReactor pattern,
// proving the IsNotFound branch in ClearWith's per-pod Get call is checked
// specifically (not "treat every Get error as pod-gone") -- a regression
// collapsing that distinction would silently report clear() as fully
// successful while leaving a still-existing pod's fault unreversed.
// == StatusWith (Story 6.3) ==

// -- unknown target (checked before activeFaults is ever consulted) --

func TestStatusWith_UnknownTargetReturns404(t *testing.T) {
	resetActiveFaults(t)
	client := fake.NewSimpleClientset()

	for _, target := range []string{"postgres-catalog", "control-plane", "does-not-exist"} {
		_, err := StatusWith(context.Background(), client, testMetadata(), target)
		var lifecycleErr *k8sclient.LifecycleError
		if !errors.As(err, &lifecycleErr) {
			t.Fatalf("target %q: error = %v, want a *LifecycleError", target, err)
		}
		if lifecycleErr.HTTPStatus != 404 || lifecycleErr.Code != "unknown_fault_target" {
			t.Fatalf("target %q: error = %+v, want 404 unknown_fault_target", target, lifecycleErr)
		}
	}
}

// -- no active fault: empty, non-nil result, nil error (not an error) --

func TestStatusWith_NoActiveFaultReturnsEmptyNonNilResult(t *testing.T) {
	resetActiveFaults(t)
	client := fake.NewSimpleClientset()

	got, err := StatusWith(context.Background(), client, testMetadata(), "catalog")
	if err != nil {
		t.Fatalf("StatusWith() error = %v, want nil for a target with no active fault", err)
	}
	if got.FaultType != "" {
		t.Errorf("FaultType = %q, want empty", got.FaultType)
	}
	if got.PodNames == nil {
		t.Fatal("PodNames = nil, want a non-nil empty slice (encoding/json must render [] not null)")
	}
	if len(got.PodNames) != 0 {
		t.Errorf("PodNames = %v, want empty", got.PodNames)
	}
}

// -- reserved but not yet finalized (InjectWith mid-injection): retryable 502, never a settled empty result --
// (epic-6 retro Finding A: StatusWith must not mistake reserveTarget's placeholder, PodNames == nil, for
// finalizeTarget's own genuine zero-pod success case, which always writes a non-nil empty slice.)

func TestStatusWith_ReservedButNotFinalizedReturns502Retryable(t *testing.T) {
	resetActiveFaults(t)
	client := fake.NewSimpleClientset()

	setActiveFault(t, "catalog", activeFault{FaultType: FaultLatency}) // PodNames left nil, mirrors reserveTarget's own placeholder write

	got, err := StatusWith(context.Background(), client, testMetadata(), "catalog")
	var lifecycleErr *k8sclient.LifecycleError
	if !errors.As(err, &lifecycleErr) {
		t.Fatalf("StatusWith() error = %v, want a *LifecycleError", err)
	}
	if lifecycleErr.HTTPStatus != 502 || lifecycleErr.Code != "fault_application_failed" {
		t.Fatalf("StatusWith() error = %+v, want 502 fault_application_failed", lifecycleErr)
	}
	if got.FaultType != "" || len(got.PodNames) != 0 {
		t.Errorf("StatusWith() result = %+v, want empty alongside the error", got)
	}
}

// -- fault active: both recorded pods still exist, both returned, nothing mutated/called --

func TestStatusWith_ActiveFaultReturnsFaultTypeAndExistingPodsReadOnly(t *testing.T) {
	resetActiveFaults(t)

	pod1 := podFixture("catalog-aaa", "catalog", "node-a", "container-aaa")
	pod2 := podFixture("catalog-bbb", "catalog", "node-a", "container-bbb")
	client := fake.NewSimpleClientset(pod1, pod2)

	setActiveFault(t, "catalog", activeFault{FaultType: FaultLatency, PodNames: []string{"catalog-aaa", "catalog-bbb"}})

	// status() must never call fault-daemon -- proven the same way
	// TestClearWith_NoActiveFaultIsNoOpSuccess proves no-daemon-call for
	// clear()'s own no-op path.
	daemonCalled := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		daemonCalled = true
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	pointFaultDaemonPortAt(t, server)

	got, err := StatusWith(context.Background(), client, testMetadata(), "catalog")
	if err != nil {
		t.Fatalf("StatusWith() error = %v, want nil", err)
	}
	if daemonCalled {
		t.Fatal("fault-daemon was called by status(), want no daemon calls at all -- status() is read-only")
	}
	if got.FaultType != FaultLatency {
		t.Errorf("FaultType = %q, want %q", got.FaultType, FaultLatency)
	}
	gotPods := map[string]bool{}
	for _, n := range got.PodNames {
		gotPods[n] = true
	}
	if len(gotPods) != 2 || !gotPods["catalog-aaa"] || !gotPods["catalog-bbb"] {
		t.Errorf("PodNames = %v, want exactly [catalog-aaa catalog-bbb]", got.PodNames)
	}

	mu.Lock()
	stillRecorded := activeFaults["catalog"]
	mu.Unlock()
	if stillRecorded.FaultType != FaultLatency || len(stillRecorded.PodNames) != 2 {
		t.Errorf("activeFaults[\"catalog\"] = %+v, want unchanged by a read-only status() call", stillRecorded)
	}
}

// -- recorded pod gone: silently excluded, remaining pod still reported --

func TestStatusWith_RecordedPodGoneIsExcludedRemainingReported(t *testing.T) {
	resetActiveFaults(t)

	pod2 := podFixture("catalog-bbb", "catalog", "node-a", "container-bbb")
	client := fake.NewSimpleClientset(pod2) // catalog-aaa deliberately absent (scaled down since injection)

	setActiveFault(t, "catalog", activeFault{FaultType: FaultAbort, PodNames: []string{"catalog-aaa", "catalog-bbb"}})

	got, err := StatusWith(context.Background(), client, testMetadata(), "catalog")
	if err != nil {
		t.Fatalf("StatusWith() error = %v, want nil", err)
	}
	if got.FaultType != FaultAbort {
		t.Errorf("FaultType = %q, want %q", got.FaultType, FaultAbort)
	}
	if len(got.PodNames) != 1 || got.PodNames[0] != "catalog-bbb" {
		t.Errorf("PodNames = %v, want exactly [catalog-bbb]", got.PodNames)
	}
}

// -- fault active, all recorded pods gone: fault_type retained, empty non-nil PodNames, no exec calls --

func TestStatusWith_AllRecordedPodsGoneReturnsFaultTypeWithEmptyNonNilPodNames(t *testing.T) {
	resetActiveFaults(t)
	client := fake.NewSimpleClientset() // both recorded pods absent

	setActiveFault(t, "catalog", activeFault{FaultType: FaultCPUStress, PodNames: []string{"catalog-aaa", "catalog-bbb"}})

	execCalled := false
	origExec := execCommand
	execCommand = func(ctx context.Context, namespace, podName, containerName string, command []string) error {
		execCalled = true
		return nil
	}
	t.Cleanup(func() { execCommand = origExec })

	got, err := StatusWith(context.Background(), client, testMetadata(), "catalog")
	if err != nil {
		t.Fatalf("StatusWith() error = %v, want nil", err)
	}
	if execCalled {
		t.Fatal("exec was called by status(), want no exec calls at all -- status() is read-only")
	}
	if got.FaultType != FaultCPUStress {
		t.Errorf("FaultType = %q, want %q", got.FaultType, FaultCPUStress)
	}
	if got.PodNames == nil {
		t.Fatal("PodNames = nil, want a non-nil empty slice (encoding/json must render [] not null)")
	}
	if len(got.PodNames) != 0 {
		t.Errorf("PodNames = %v, want empty", got.PodNames)
	}
}

// -- pod Get transient error: remaining recorded pod still checked, 502, activeFaults untouched --

func TestStatusWith_GetPodTransientErrorChecksRemainingThenReturns502(t *testing.T) {
	resetActiveFaults(t)

	pod1 := podFixture("catalog-aaa", "catalog", "node-a", "container-aaa")
	pod2 := podFixture("catalog-bbb", "catalog", "node-a", "container-bbb")
	client := fake.NewSimpleClientset(pod1, pod2)

	var mu2 sync.Mutex
	getCount := 0
	client.PrependReactor("get", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		mu2.Lock()
		getCount++
		count := getCount
		mu2.Unlock()
		if count == 1 {
			return true, nil, errors.New("dial tcp 127.0.0.1:6443: connect: connection refused")
		}
		return false, nil, nil
	})

	orig := activeFault{FaultType: FaultLatency, PodNames: []string{"catalog-aaa", "catalog-bbb"}}
	setActiveFault(t, "catalog", orig)

	_, err := StatusWith(context.Background(), client, testMetadata(), "catalog")
	var lifecycleErr *k8sclient.LifecycleError
	if !errors.As(err, &lifecycleErr) {
		t.Fatalf("error = %v, want a *LifecycleError", err)
	}
	if lifecycleErr.HTTPStatus != 502 || lifecycleErr.Code != "fault_application_failed" {
		t.Fatalf("error = %+v, want 502 fault_application_failed", lifecycleErr)
	}

	mu2.Lock()
	gotGetCount := getCount
	mu2.Unlock()
	if gotGetCount != 2 {
		t.Fatalf("Get calls = %d, want 2 (remaining recorded pod still checked despite the first failing)", gotGetCount)
	}

	mu.Lock()
	stillRecorded, exists := activeFaults["catalog"]
	mu.Unlock()
	if !exists || !activeFaultsEqual(stillRecorded, orig) {
		t.Errorf("activeFaults[\"catalog\"] = %+v (exists=%v), want unchanged (%+v) -- status() never mutates activeFaults", stillRecorded, exists, orig)
	}
}

func TestClearWith_GetPodTransientErrorReturns502AndKeepsActiveFaults(t *testing.T) {
	resetActiveFaults(t)

	pod1 := podFixture("catalog-aaa", "catalog", "node-a", "container-aaa")
	client := fake.NewSimpleClientset(pod1)
	client.PrependReactor("get", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("dial tcp 127.0.0.1:6443: connect: connection refused")
	})

	orig := activeFault{FaultType: FaultLatency, PodNames: []string{"catalog-aaa"}}
	setActiveFault(t, "catalog", orig)

	err := ClearWith(context.Background(), client, testMetadata(), "catalog")
	var lifecycleErr *k8sclient.LifecycleError
	if !errors.As(err, &lifecycleErr) {
		t.Fatalf("error = %v, want a *LifecycleError", err)
	}
	if lifecycleErr.HTTPStatus != 502 || lifecycleErr.Code != "fault_application_failed" {
		t.Fatalf("error = %+v, want 502 fault_application_failed", lifecycleErr)
	}

	mu.Lock()
	got, stillActive := activeFaults["catalog"]
	mu.Unlock()
	if !stillActive {
		t.Fatal("active fault removed after a failed clear (transient Get error), want it kept (retry-safe)")
	}
	if !activeFaultsEqual(got, orig) {
		t.Errorf("recorded fault = %+v, want unchanged %+v", got, orig)
	}
}
