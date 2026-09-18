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
