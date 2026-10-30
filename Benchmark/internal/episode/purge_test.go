package episode

import (
	"context"
	"errors"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"cloudbench/internal/controlplane/k8sclient"
	"cloudbench/internal/domain/checkout"
)

// natsPod builds a NATS pod carrying the chart's own label and its named
// client port, which is how the purge finds both the pod and the port
// without hardcoding either.
func natsPod(name string, ready bool, portName string, port int32) *corev1.Pod {
	status := corev1.ConditionFalse
	if ready {
		status = corev1.ConditionTrue
	}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: k8sclient.Namespace,
			Labels:    map[string]string{"app.kubernetes.io/name": "nats"},
		},
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{{Name: "nats"}},
		},
		Status: corev1.PodStatus{
			Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: status}},
		},
	}
	if portName != "" {
		pod.Spec.Containers[0].Ports = []corev1.ContainerPort{{Name: portName, ContainerPort: port}}
	}
	return pod
}

// The port comes off the pod's own named container port, not a literal
// 4222: the number is .Values.nats.port, a Helm value this CLI cannot
// read, so resolving it by name is what keeps a chart-side port change
// from silently breaking the purge.
func TestFindNATSEndpoint_ResolvesThePortByName(t *testing.T) {
	client := fake.NewSimpleClientset(natsPod("nats-0", true, natsClientPortName, 4333))

	pod, port, err := findNATSEndpoint(context.Background(), client)
	if err != nil {
		t.Fatalf("findNATSEndpoint() = %v", err)
	}
	if pod != "nats-0" {
		t.Fatalf("pod = %q, want %q", pod, "nats-0")
	}
	if port != 4333 {
		t.Fatalf("port = %d, want the pod's own declared 4333 rather than a hardcoded default", port)
	}
}

// The pod is selected on app.kubernetes.io/name, never on a `nats-0`
// StatefulSet ordinal: the ordinal says nothing about which pod is
// serving.
func TestFindNATSEndpoint_SkipsPodsThatAreNotReady(t *testing.T) {
	client := fake.NewSimpleClientset(
		natsPod("nats-0", false, natsClientPortName, 4222),
		natsPod("nats-1", true, natsClientPortName, 4222),
	)

	pod, _, err := findNATSEndpoint(context.Background(), client)
	if err != nil {
		t.Fatalf("findNATSEndpoint() = %v", err)
	}
	if pod != "nats-1" {
		t.Fatalf("pod = %q, want the Ready one (%q), not the first by name", pod, "nats-1")
	}
}

func TestFindNATSEndpoint_NamesTheProblem(t *testing.T) {
	tests := []struct {
		name    string
		objects []runtime.Object
		wantMsg string
	}{
		{
			name:    "no nats pod at all",
			wantMsg: "no pod matches",
		},
		{
			name:    "none ready",
			objects: []runtime.Object{natsPod("nats-0", false, natsClientPortName, 4222)},
			wantMsg: "none is Ready",
		},
		{
			name:    "no named client port",
			objects: []runtime.Object{natsPod("nats-0", true, "", 0)},
			wantMsg: "declares no container port named",
		},
		{
			name:    "port named something else",
			objects: []runtime.Object{natsPod("nats-0", true, "tcp", 4222)},
			wantMsg: "declares no container port named",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client := fake.NewSimpleClientset(tc.objects...)
			_, _, err := findNATSEndpoint(context.Background(), client)
			if err == nil {
				t.Fatalf("findNATSEndpoint() = nil, want an error naming %q", tc.wantMsg)
			}
			if !strings.Contains(err.Error(), tc.wantMsg) {
				t.Fatalf("error = %q, want it to contain %q", err, tc.wantMsg)
			}
		})
	}
}

// A list failure is a failure, never "there is no NATS pod": purging
// nothing because the lookup broke would leave a backlog in place while
// the reset reported a clean baseline.
func TestFindNATSEndpoint_ListFailureSurfaces(t *testing.T) {
	client := fake.NewSimpleClientset()
	client.PrependReactor("list", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("dial tcp 127.0.0.1:6443: connect: connection refused")
	})

	_, _, err := findNATSEndpoint(context.Background(), client)
	if err == nil || !strings.Contains(err.Error(), "connection refused") {
		t.Fatalf("error = %v, want the underlying list failure", err)
	}
}

// -- purgeWith: the two facts every document rests on --

// fakeStreams records the order the two calls arrive in, so the
// read-the-count-before-purging rule is asserted rather than assumed.
type fakeStreams struct {
	queued    uint64
	found     bool
	streamErr error
	purgeErr  error
	calls     []string
	purgedAt  int
}

func (f *fakeStreams) stream(_ context.Context, name string) (uint64, bool, error) {
	f.calls = append(f.calls, "stream:"+name)
	return f.queued, f.found, f.streamErr
}

func (f *fakeStreams) purge(_ context.Context, name string) error {
	f.calls = append(f.calls, "purge:"+name)
	f.purgedAt = len(f.calls)
	return f.purgeErr
}

// The count is read BEFORE the purge, because after it the stream is empty
// by construction and the reset's report would have nothing to say about
// how dirty the state it cleaned actually was.
func TestPurgeWith_ReadsTheCountBeforePurging(t *testing.T) {
	streams := &fakeStreams{queued: 42, found: true}

	got, err := purgeWith(context.Background(), streams)
	if err != nil {
		t.Fatalf("purgeWith() = %v", err)
	}
	if !got.StreamFound || got.Purged != 42 {
		t.Fatalf("result = %+v, want {StreamFound:true Purged:42}", got)
	}
	want := []string{"stream:" + checkout.StreamName, "purge:" + checkout.StreamName}
	if len(streams.calls) != 2 || streams.calls[0] != want[0] || streams.calls[1] != want[1] {
		t.Fatalf("calls = %v, want %v -- the count must be read first", streams.calls, want)
	}
}

// A stream that does not exist yet is an empty backlog, not a failure:
// before cmd/checkout or cmd/orders has ever started there is no stream,
// and an empty backlog is exactly the state a reset wants. The README,
// ARCHITECTURE.md, the I/O matrix and the step report all say so.
func TestPurgeWith_AbsentStreamIsAnEmptyBacklog(t *testing.T) {
	streams := &fakeStreams{found: false}

	got, err := purgeWith(context.Background(), streams)
	if err != nil {
		t.Fatalf("purgeWith() = %v, want nil on an absent stream", err)
	}
	if got.StreamFound || got.Purged != 0 {
		t.Fatalf("result = %+v, want {StreamFound:false Purged:0}", got)
	}
	// Nothing is purged, so nothing can be destroyed by trying.
	for _, call := range streams.calls {
		if strings.HasPrefix(call, "purge:") {
			t.Fatalf("calls = %v, want no purge attempted against a stream that does not exist", streams.calls)
		}
	}
}

func TestPurgeWith_FailuresNameTheStream(t *testing.T) {
	lookupFailed := &fakeStreams{streamErr: errors.New("no responders")}
	if _, err := purgeWith(context.Background(), lookupFailed); err == nil ||
		!strings.Contains(err.Error(), checkout.StreamName) || !strings.Contains(err.Error(), "look up") {
		t.Fatalf("lookup failure = %v, want an error naming the stream and the step", err)
	}

	purgeFailed := &fakeStreams{queued: 7, found: true, purgeErr: errors.New("permissions violation")}
	if _, err := purgeWith(context.Background(), purgeFailed); err == nil ||
		!strings.Contains(err.Error(), checkout.StreamName) || !strings.Contains(err.Error(), "permissions violation") {
		t.Fatalf("purge failure = %v, want an error naming the stream and the cause", err)
	}
}

// purge() must never run without stream() having resolved a handle: it
// reuses that handle so the lookup costs one round trip, and reaching it
// unset would mean purgeWith's own ordering had been broken.
func TestJSStreams_PurgeWithoutALookupIsAnError(t *testing.T) {
	if err := (&jsStreams{}).purge(context.Background(), checkout.StreamName); err == nil {
		t.Fatal("purge() with no resolved handle = nil, want an error")
	}
}
