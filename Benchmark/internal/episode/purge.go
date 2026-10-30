package episode

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/portforward"
	"k8s.io/client-go/transport/spdy"

	"cloudbench/internal/controlplane/k8sclient"
	"cloudbench/internal/domain/checkout"
)

// natsLabelSelector finds the NATS pod the same way every other pod lookup
// in this project does -- on `app.kubernetes.io/name`, the label the
// chart's own nats-statefulset.yaml template sets and the one
// k8sclient.resourceUsageLabelSelector and scaleout's Pods both already
// select on. Never a hardcoded `nats-0`: that is a StatefulSet ordinal,
// which says nothing about which pod is actually serving.
const natsLabelSelector = "app.kubernetes.io/name=nats"

// natsClientPortName is the name the chart gives the NATS client port on
// the container (`ports: - name: client`). The port NUMBER comes from
// `.Values.nats.port`, which this CLI cannot read -- it is a Helm value,
// not cluster state -- so the port is resolved by name off the pod spec,
// exactly as scaleout's metricsEndpoint resolves `http`. A chart-side port
// change therefore needs no change here, and no number is invented.
const natsClientPortName = "client"

// forwardReadyTimeout bounds how long the purge waits for the port-forward
// to come up before giving up. A forward that is going to work is ready in
// one API round trip plus a SPDY upgrade; one that is not -- RBAC missing
// pods/portforward, a pod that is not actually listening -- otherwise hangs
// with no error at all, because ForwardPorts only returns on failure or on
// teardown. Matches k8sclient's own single-quick-API-call budget.
const forwardReadyTimeout = 30 * time.Second

// natsOpTimeout bounds each JetStream call once the forward is up. Short
// on purpose: these are three request/reply round trips to a pod on the
// other end of a local socket, so anything slower is a stall rather than
// slow work, and the reset reports a named failure instead of sitting
// inside the operator's --timeout.
const natsOpTimeout = 10 * time.Second

// PurgeResult is what one purge did. StreamFound false is not a failure:
// a stream that does not exist yet is an empty backlog, which is the state
// the reset is trying to establish (see Purger).
type PurgeResult struct {
	StreamFound bool
	Purged      uint64
}

// Purger empties the checkout -> orders backlog.
//
// It is an interface so the reset is testable without NATS and without a
// cluster, and because "clear the backlog" is one step of the reset whose
// mechanism -- a port-forward from the operator's own host -- is an
// implementation detail the reset must not know. The contract is narrow
// and deliberately total:
//
//   - The stream is PURGED, never deleted. Deleting it, or dropping NATS'
//     volume, would destroy AD-19's durability guarantee and `orders`'
//     durable consumer position along with the messages -- so a restart of
//     the application would no longer be a restart of the same system.
//   - A stream that does not exist yet is reported as nothing to purge,
//     not as a failure. Before `checkout` or `orders` has ever started
//     there is no stream, and an empty backlog is exactly what a reset
//     wants.
type Purger interface {
	Purge(ctx context.Context) (PurgeResult, error)
}

// natsPurger purges the stream over a port-forward from the operator's own
// host, which is what keeps the reset one command in one process using one
// set of credentials.
//
// Why not in-cluster: `nats://nats:4222` is a ClusterIP, so nothing
// outside the cluster can route to it, and before this package nothing on
// the control-plane side reached NATS at all -- only cmd/checkout and
// cmd/orders imported nats-io. Purging in-cluster would therefore have
// meant a new mutating endpoint on `serve` while AD-2 keeps the scale half
// in the CLI regardless: one operation across two processes and two
// protocols.
//
// That premise has changed in one respect, stated here so a later reader
// does not repeat the old claim: cmd/control-plane imports this package,
// so the NATS client IS now linked into the control-plane binary. It
// remains unreachable from `serve`, which registers no route that touches
// it -- the only caller is the `lifecycle reset` CLI path.
type natsPurger struct {
	cfg    *rest.Config
	client kubernetes.Interface
}

// NewNATSPurger builds the production Purger from a kubeconfig path,
// loading the config exactly once (the ordering k8sclient.GetResourceUsage
// documents and scaleout.NewCluster follows).
func NewNATSPurger(kubeconfigPath string) (Purger, error) {
	cfg, err := k8sclient.LoadConfig(kubeconfigPath)
	if err != nil {
		return nil, err
	}
	client, err := k8sclient.NewClient(cfg)
	if err != nil {
		return nil, err
	}
	return &natsPurger{cfg: cfg, client: client}, nil
}

// Purge finds the NATS pod, forwards its client port to a random local
// port, purges the checkout stream and tears the forward down again.
func (p *natsPurger) Purge(ctx context.Context) (PurgeResult, error) {
	pod, port, err := findNATSEndpoint(ctx, p.client)
	if err != nil {
		return PurgeResult{}, err
	}

	local, stop, err := p.forward(ctx, pod, port)
	if err != nil {
		return PurgeResult{}, err
	}
	// Torn down on every path, success or failure: a leaked forward holds
	// a listener and a goroutine for the life of the process, and this
	// one runs inside a CLI that may go on to print a report.
	defer stop()

	return purgeStream(ctx, fmt.Sprintf("nats://127.0.0.1:%d", local))
}

// findNATSEndpoint picks a Ready NATS pod and resolves its client port by
// name. Exported-in-package so it is testable against a fake clientset
// alone -- the port-forward itself is only exercisable on a live cluster,
// so everything decidable without one is kept out of it.
//
// The FIRST Ready pod is authoritative: if it declares no client port,
// that is an error about the chart rather than a reason to try the next
// pod, since every pod of the NATS StatefulSet renders from the same
// template and a second one would declare exactly the same ports. Trying
// the rest would turn one clear "the chart renders no `client` port" into
// a confusing "none is Ready".
func findNATSEndpoint(ctx context.Context, client kubernetes.Interface) (pod string, port int32, err error) {
	list, err := client.CoreV1().Pods(k8sclient.Namespace).List(ctx, metav1.ListOptions{LabelSelector: natsLabelSelector})
	if err != nil {
		return "", 0, fmt.Errorf("purge: list nats pods in namespace %q: %w", k8sclient.Namespace, err)
	}
	if len(list.Items) == 0 {
		return "", 0, fmt.Errorf("purge: no pod matches %q in namespace %q (is the benchmark deployed? try `lifecycle deploy`)", natsLabelSelector, k8sclient.Namespace)
	}

	for i := range list.Items {
		candidate := &list.Items[i]
		if !podIsReady(candidate) {
			continue
		}
		for _, c := range candidate.Spec.Containers {
			for _, cp := range c.Ports {
				if cp.Name == natsClientPortName {
					return candidate.Name, cp.ContainerPort, nil
				}
			}
		}
		return "", 0, fmt.Errorf("purge: nats pod %q declares no container port named %q, so there is no client port to forward", candidate.Name, natsClientPortName)
	}
	return "", 0, fmt.Errorf("purge: %d nats pod(s) match %q in namespace %q but none is Ready, so the backlog cannot be reached", len(list.Items), natsLabelSelector, k8sclient.Namespace)
}

// podIsReady reports the pod's own Ready condition. A pod that is not
// Ready is not serving, and forwarding to it would hang on connect rather
// than fail.
func podIsReady(pod *corev1.Pod) bool {
	for _, cond := range pod.Status.Conditions {
		if cond.Type == corev1.PodReady {
			return cond.Status == corev1.ConditionTrue
		}
	}
	return false
}

// forward opens a port-forward to pod's remote port on a random local
// port, returning the local port and a teardown function that is safe to
// call exactly once.
//
// The local port is deliberately random (":<remote>" makes client-go pick
// one): a fixed local port would collide with an operator's own
// `kubectl port-forward` and turn a reset into an unexplained bind
// failure.
func (p *natsPurger) forward(ctx context.Context, pod string, remotePort int32) (localPort uint16, stop func(), err error) {
	transport, upgrader, err := spdy.RoundTripperFor(p.cfg)
	if err != nil {
		return 0, nil, fmt.Errorf("purge: build spdy transport: %w", err)
	}
	url := p.client.CoreV1().RESTClient().Post().
		Resource("pods").
		Namespace(k8sclient.Namespace).
		Name(pod).
		SubResource("portforward").
		URL()
	dialer := spdy.NewDialer(upgrader, &http.Client{Transport: transport}, http.MethodPost, url)

	stopCh := make(chan struct{})
	readyCh := make(chan struct{})
	// Discarded rather than wired to stderr: client-go writes a
	// "Forwarding from ..." line per port plus per-connection noise, and
	// this forward exists for the few seconds of one purge. Real failures
	// come back through ForwardPorts' error, below.
	fw, err := portforward.New(dialer, []string{fmt.Sprintf(":%d", remotePort)}, stopCh, readyCh, io.Discard, io.Discard)
	if err != nil {
		return 0, nil, fmt.Errorf("purge: set up port-forward to pod %q: %w", pod, err)
	}

	// Buffered so the forwarding goroutine can always deliver its result
	// and exit, even on the paths below that stop waiting for it. An
	// unbuffered channel here would leak the goroutine on every timeout.
	errCh := make(chan error, 1)
	go func() { errCh <- fw.ForwardPorts() }()

	// close(stopCh) is what ends ForwardPorts, and it must happen exactly
	// once: closing a closed channel panics. Every failure path below
	// calls this before returning, and the success path hands it to the
	// caller as `stop`.
	stopped := false
	shutdown := func() {
		if stopped {
			return
		}
		stopped = true
		close(stopCh)
		// Drained so the goroutine is known to be gone before the process
		// moves on, which is what makes this safe under -race.
		<-errCh
	}

	readyCtx, cancel := context.WithTimeout(ctx, forwardReadyTimeout)
	defer cancel()
	select {
	case <-readyCh:
	case fwErr := <-errCh:
		// ForwardPorts returned before ready: the forward never came up.
		// Mark the goroutine accounted for so shutdown does not block on
		// a second value that will never arrive.
		stopped = true
		close(stopCh)
		return 0, nil, fmt.Errorf("purge: port-forward to pod %q failed: %w", pod, fwErr)
	case <-readyCtx.Done():
		shutdown()
		return 0, nil, fmt.Errorf("purge: port-forward to pod %q was not ready within %s: %w", pod, forwardReadyTimeout, readyCtx.Err())
	}

	ports, err := fw.GetPorts()
	if err != nil || len(ports) == 0 {
		shutdown()
		return 0, nil, fmt.Errorf("purge: port-forward to pod %q reported no local port: %w", pod, err)
	}
	return ports[0].Local, shutdown, nil
}

// streamOpener is the two JetStream calls purgeStream actually makes,
// behind an interface so the stream-not-found branch and the
// read-the-count-before-purging order are testable without a NATS server.
// They are the two facts the README, ARCHITECTURE.md, the reset's step
// report and CAP-4's own idempotence claim all rest on, so leaving them
// exercisable only on a live cluster left them asserted nowhere.
type streamOpener interface {
	// stream returns the named stream's current message count, or false
	// when the stream does not exist yet.
	stream(ctx context.Context, name string) (queued uint64, found bool, err error)
	// purge empties the named stream, leaving the stream itself, its
	// storage configuration and its consumers in place.
	purge(ctx context.Context, name string) error
}

// purgeStream connects to NATS over the forwarded address and empties the
// checkout stream, reporting how many messages it removed.
func purgeStream(ctx context.Context, url string) (PurgeResult, error) {
	nc, err := nats.Connect(url, nats.Timeout(natsOpTimeout))
	if err != nil {
		return PurgeResult{}, fmt.Errorf("purge: connect to nats at %s: %w", url, err)
	}
	defer nc.Close()

	js, err := jetstream.New(nc)
	if err != nil {
		return PurgeResult{}, fmt.Errorf("purge: init jetstream: %w", err)
	}
	return purgeWith(ctx, &jsStreams{js: js})
}

// purgeWith is the decision half: which stream, what counts as an empty
// backlog, and the order the two calls go in.
func purgeWith(ctx context.Context, streams streamOpener) (PurgeResult, error) {
	// Read before the purge, because after it the count is zero by
	// construction and the reset's report would have nothing to say about
	// how dirty the state it cleaned actually was.
	queued, found, err := streams.stream(ctx, checkout.StreamName)
	if err != nil {
		return PurgeResult{}, fmt.Errorf("purge: look up stream %q: %w", checkout.StreamName, err)
	}
	// Nothing has created the stream yet, which is an empty backlog and
	// not a failure: neither cmd/checkout nor cmd/orders has started, so
	// no order can be waiting.
	if !found {
		return PurgeResult{StreamFound: false}, nil
	}

	if err := streams.purge(ctx, checkout.StreamName); err != nil {
		return PurgeResult{}, fmt.Errorf("purge: purge stream %q: %w", checkout.StreamName, err)
	}
	return PurgeResult{StreamFound: true, Purged: queued}, nil
}

// jsStreams is the live JetStream implementation of streamOpener.
//
// Each of the three underlying calls gets its OWN natsOpTimeout context,
// rather than sharing one across all of them: the constant is documented
// as bounding each JetStream call, and cliResetOverheadTimeout's own
// budget is computed on that basis, so a slow Info must not eat Purge's
// budget and leave a stream half-handled against a deadline nobody chose.
type jsStreams struct {
	js jetstream.JetStream
	// found is the handle stream() resolved, reused by purge() so the
	// lookup costs one round trip rather than two. purgeWith always calls
	// stream() first and returns early when it reports the stream absent,
	// so purge() is only ever reached with this set.
	found jetstream.Stream
}

func (j *jsStreams) stream(ctx context.Context, name string) (uint64, bool, error) {
	lookupCtx, cancel := context.WithTimeout(ctx, natsOpTimeout)
	defer cancel()
	stream, err := j.js.Stream(lookupCtx, name)
	if err != nil {
		if errors.Is(err, jetstream.ErrStreamNotFound) {
			return 0, false, nil
		}
		return 0, false, err
	}
	j.found = stream

	infoCtx, cancelInfo := context.WithTimeout(ctx, natsOpTimeout)
	defer cancelInfo()
	info, err := stream.Info(infoCtx)
	if err != nil {
		return 0, false, fmt.Errorf("read state: %w", err)
	}
	return info.State.Msgs, true, nil
}

func (j *jsStreams) purge(ctx context.Context, name string) error {
	if j.found == nil {
		return fmt.Errorf("purge of %q was reached without a resolved stream handle", name)
	}
	purgeCtx, cancel := context.WithTimeout(ctx, natsOpTimeout)
	defer cancel()
	return j.found.Purge(purgeCtx)
}
