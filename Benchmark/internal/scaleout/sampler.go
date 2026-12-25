package scaleout

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"time"

	"github.com/prometheus/common/expfmt"
	"github.com/prometheus/common/model"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"cloudbench/internal/controlplane/k8sclient"
)

// metricsPortName is the container port every domain-service Deployment
// already names (see e.g. catalog-deployment.yaml), used instead of a
// hardcoded number so a chart-side port change needs no change here.
const metricsPortName = "http"

// scrapeTimeout bounds one pod's /metrics read. Short on purpose: a pod
// that cannot answer within this is recorded as a gap and the run carries
// on, which is strictly better than a sampling tick that stalls and
// silently stretches the series' own cadence.
const scrapeTimeout = 2 * time.Second

// logTailLines bounds a log read. The dial writes at most a handful of
// stage lines per pod, so this is generous; the point is that the read does
// not grow with how long a pod has been up.
var logTailLines int64 = 2000

// Metric names read from each pod. These three are the whole sample
// source. The first two are AD-4's own counters; process_cpu_seconds_total
// comes free from client_golang's default process collector, which
// promhttp.Handler() serves (internal/metricsmw/metricsmw.go) -- it is the
// per-pod CPU source AD-24 named as a missing prerequisite, and it is not
// reachable through Prometheus because the chart's ingestion allowlist
// keeps only the cloudbench_* series.
const (
	servedTotalMetric    = "cloudbench_requests_served_total"
	durationBucketMetric = "cloudbench_request_duration_seconds"
	processCPUMetric     = "process_cpu_seconds_total"
)

// PodState is the pod-lifecycle half of one observation: the four event
// times the Kubernetes API is the authority on, plus what is needed to
// scrape the pod.
//
// Every one of these timestamps is recorded on the pod object itself, so a
// poll that arrives late still reads the correct historical instant. That
// is why this package polls and adds no watch: an informer would bring its
// own resync, reconnect and dropped-event handling to recover times the
// object already carries. All four also carry only **one-second
// granularity** (metav1.Time marshals to RFC3339 seconds), which is a
// limit of the API and not of the sampling cadence -- the record says so
// rather than implying precision that does not exist.
type PodState struct {
	Name string
	Port string
	// Container is the name of the container holding the metrics port. The
	// apiserver rejects a log request with "a container name must be
	// specified" on any pod with more than one container, so naming it is
	// not optional the moment a sidecar appears -- which podState's own
	// Started logic already anticipates.
	Container string
	Created   time.Time
	Scheduled time.Time
	Started   time.Time
	Ready     time.Time
}

// Scrape is one pod's raw counters at one instant, exactly as read. Nothing
// here is derived: rates, CPU and quantiles are computed from two scrapes
// by the recorder, so the series written to disk is the raw material any
// threshold can be re-applied to offline.
type Scrape struct {
	Pod         string
	At          time.Time
	ServedTotal float64
	CPUSeconds  float64
	// Buckets is the request-duration histogram's cumulative counts keyed
	// by upper bound in seconds, summed across routes -- per-service, not
	// per-route, matching metricsquery.quantileQuery's own choice.
	Buckets map[float64]float64
	// Err is set when this pod could not be scraped this tick. The tick is
	// still recorded: a gap in a pod's series is itself evidence, and a pod
	// cannot be judged warm across one.
	Err error
}

// Cluster is everything the recorder needs from a live cluster, behind one
// interface so the recorder is testable without one. The recorder must not
// know whether it is talking to a real apiserver.
type Cluster interface {
	Pods(ctx context.Context, service string) ([]PodState, error)
	Scrape(ctx context.Context, pod PodState) Scrape
	// Logs returns a pod's stdout, from which the dial's own declared
	// stage lines are read. Read once per pod at the end of a run rather
	// than every tick: the dial emits at most two lines in a pod's life
	// and each carries its own timestamp, so reading them late loses
	// nothing and costs one call per pod instead of one per tick.
	Logs(ctx context.Context, pod PodState) ([]byte, error)
	// Scale is Lifecycle's scale() against the same client this Cluster
	// already holds, so --scale-to does not load the kubeconfig a second
	// time and build a second clientset -- which is what NewCluster's
	// "exactly once" promise means. It also puts the production scale path
	// behind the interface, so a test can exercise the real hook.
	Scale(ctx context.Context, service string, replicas int32) error
}

// k8sCluster reads pods and scrapes them through the apiserver's pod-proxy
// subresource, using the same clientset k8sclient builds. Going through the
// proxy rather than dialing pod IPs directly is what lets this tool run
// outside the cluster on an operator's kubeconfig, like cmd/profile-runner
// -- pod IPs are not routable from a kind host.
type k8sCluster struct {
	client kubernetes.Interface
}

// NewCluster builds a Cluster from a kubeconfig path, loading the config
// exactly once (the ordering k8sclient.GetResourceUsage documents).
func NewCluster(kubeconfigPath string) (Cluster, error) {
	cfg, err := k8sclient.LoadConfig(kubeconfigPath)
	if err != nil {
		return nil, err
	}
	client, err := k8sclient.NewClient(cfg)
	if err != nil {
		return nil, err
	}
	return &k8sCluster{client: client}, nil
}

// Pods lists service's pods and reads each one's four event times.
func (c *k8sCluster) Pods(ctx context.Context, service string) ([]PodState, error) {
	list, err := c.client.CoreV1().Pods(k8sclient.Namespace).List(ctx, metav1.ListOptions{
		// The same app.kubernetes.io/name selector every domain-service
		// Deployment's pod template carries, and the one
		// k8sclient.resourceUsageLabelSelector already selects on.
		LabelSelector: fmt.Sprintf("app.kubernetes.io/name=%s", service),
	})
	if err != nil {
		return nil, fmt.Errorf("scaleout: list pods for %q: %w", service, err)
	}

	states := make([]PodState, 0, len(list.Items))
	for i := range list.Items {
		states = append(states, podState(&list.Items[i]))
	}
	sort.Slice(states, func(i, j int) bool { return states[i].Name < states[j].Name })
	return states, nil
}

// podState extracts the four event times from one pod object. A time that
// has not happened yet stays zero, which is how the recorder tells
// "pending" from "scheduled but not started".
func podState(pod *corev1.Pod) PodState {
	port, container := metricsEndpoint(pod)
	st := PodState{
		Name:      pod.Name,
		Created:   pod.CreationTimestamp.Time,
		Port:      port,
		Container: container,
	}
	for _, cond := range pod.Status.Conditions {
		switch cond.Type {
		case corev1.PodScheduled:
			if cond.Status == corev1.ConditionTrue {
				st.Scheduled = cond.LastTransitionTime.Time
			}
		case corev1.PodReady:
			if cond.Status == corev1.ConditionTrue {
				st.Ready = cond.LastTransitionTime.Time
			}
		}
	}
	// Started is the earliest running container's start: a pod with a
	// sidecar is "started" once anything of it is running, and taking the
	// earliest keeps the event monotonic with Scheduled.
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.State.Running == nil {
			continue
		}
		at := cs.State.Running.StartedAt.Time
		if st.Started.IsZero() || at.Before(st.Started) {
			st.Started = at
		}
	}
	return st
}

// metricsEndpoint resolves the named container port and the container that
// declares it, returning empty strings when absent so the scrape reports a
// named error rather than quietly probing a guessed number.
func metricsEndpoint(pod *corev1.Pod) (port, container string) {
	for _, c := range pod.Spec.Containers {
		for _, p := range c.Ports {
			if p.Name == metricsPortName {
				return fmt.Sprintf("%d", p.ContainerPort), c.Name
			}
		}
	}
	return "", ""
}

// Scrape reads one pod's /metrics through the pod-proxy and parses the
// three metrics this package needs. Every failure is returned inside the
// Scrape rather than as a second return value: a failed scrape is data
// about that pod at that instant, not an error that should end the run.
func (c *k8sCluster) Scrape(ctx context.Context, pod PodState) Scrape {
	s := Scrape{Pod: pod.Name, At: time.Now().UTC()}
	if pod.Port == "" {
		s.Err = fmt.Errorf("pod %q has no container port named %q", pod.Name, metricsPortName)
		return s
	}

	ctx, cancel := context.WithTimeout(ctx, scrapeTimeout)
	defer cancel()

	raw, err := c.client.CoreV1().Pods(k8sclient.Namespace).
		ProxyGet("http", pod.Name, pod.Port, "/metrics", nil).
		DoRaw(ctx)
	if err != nil {
		s.Err = fmt.Errorf("scrape pod %q: %w", pod.Name, err)
		return s
	}

	parsed, err := parseScrape(raw)
	if err != nil {
		s.Err = fmt.Errorf("parse metrics from pod %q: %w", pod.Name, err)
		return s
	}
	parsed.Pod, parsed.At = s.Pod, s.At
	return parsed
}

// Logs reads one pod's stdout through the Kubernetes API.
func (c *k8sCluster) Logs(ctx context.Context, pod PodState) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, scrapeTimeout)
	defer cancel()

	// Container is named because the apiserver requires it on any
	// multi-container pod, and TailLines is bounded because the dial emits
	// at most a couple of stage lines in a pod's life -- pulling a whole
	// log into memory to find them would scale with uptime, not with what
	// is being read.
	raw, err := c.client.CoreV1().Pods(k8sclient.Namespace).
		GetLogs(pod.Name, &corev1.PodLogOptions{
			Container: pod.Container,
			TailLines: &logTailLines,
		}).
		DoRaw(ctx)
	if err != nil {
		return nil, fmt.Errorf("read logs for pod %q: %w", pod.Name, err)
	}
	return raw, nil
}

// Scale patches service's Deployment through the client this Cluster was
// built with, delegating every rule (domain-service validation, the
// non-negative replica check, the lifecycle lock and AD-13's error
// envelopes) to k8sclient.ScaleWith -- none of it is restated here.
func (c *k8sCluster) Scale(ctx context.Context, service string, replicas int32) error {
	holder := fmt.Sprintf("scaleout-recorder-%d-%d", os.Getpid(), time.Now().UnixNano())
	return k8sclient.ScaleWith(ctx, c.client, service, replicas, holder)
}

// ScaleHook builds the AfterFirstTick hook --scale-to installs. It lives
// here rather than in the command so the production hook is reachable from
// a test with a fake Cluster; previously every test supplied its own
// closure and the real one ran nowhere.
func ScaleHook(c Cluster, service string, replicas int32) func(context.Context) error {
	return func(ctx context.Context) error {
		if err := c.Scale(ctx, service, replicas); err != nil {
			return fmt.Errorf("--scale-to %d: %w", replicas, err)
		}
		return nil
	}
}

// parseScrape turns one /metrics body into a Scrape. Exported-in-package
// so the recorder's tests can feed it real exposition text rather than
// hand-built structs, which is the only way to prove the field names and
// the summing across routes are right.
func parseScrape(raw []byte) (Scrape, error) {
	// NewTextParser, not a zero TextParser: TextParser.scheme defaults to
	// model.UnsetValidation, and expfmt panics ("Invalid name validation
	// scheme requested: unset") on the first metric name it sees. A zero
	// value that panics is easy to write and was written here first; the
	// parse test is what caught it before a live scrape could.
	// UTF8Validation is prometheus/common's own current default and the
	// more permissive of the two, which also keeps a ported runtime's
	// exposition from being rejected over a name-syntax rule.
	parser := expfmt.NewTextParser(model.UTF8Validation)
	families, err := parser.TextToMetricFamilies(bytes.NewReader(raw))
	if err != nil {
		return Scrape{}, err
	}

	// All three are required, checked before anything is read. A missing
	// process_cpu_seconds_total used to parse happily as CPUSeconds == 0,
	// which made served-rate-per-CPU 0 and left every pod permanently
	// ready-warming with no stated cause -- precisely the failure Story
	// 8.6's ported Java/Node/Python runtimes would hit, and the one this
	// tool's "works against a single pod of any runtime" promise depends
	// on surfacing loudly.
	served, servedOK := families[servedTotalMetric]
	cpu, cpuOK := families[processCPUMetric]
	duration, durationOK := families[durationBucketMetric]
	for _, required := range []struct {
		name string
		ok   bool
	}{
		{servedTotalMetric, servedOK},
		{processCPUMetric, cpuOK},
		{durationBucketMetric, durationOK},
	} {
		if !required.ok {
			return Scrape{}, fmt.Errorf("metric %q absent: this exposition cannot be judged (a CloudBench service serves all three of %s, %s, %s)",
				required.name, servedTotalMetric, processCPUMetric, durationBucketMetric)
		}
	}

	var s Scrape
	// Counters are summed across the route label: this is a per-service
	// view by construction, the same choice metricsquery.quantileQuery
	// makes for its own quantiles.
	for _, m := range served.GetMetric() {
		s.ServedTotal += m.GetCounter().GetValue()
	}
	for _, m := range cpu.GetMetric() {
		// client_golang exposes this as a counter; tolerate a gauge or an
		// untyped too, so a ported runtime's exposition is not rejected
		// over a type choice that does not change the meaning.
		s.CPUSeconds += m.GetCounter().GetValue() + m.GetUntyped().GetValue() + m.GetGauge().GetValue()
	}
	s.Buckets = map[float64]float64{}
	for _, m := range duration.GetMetric() {
		for _, b := range m.GetHistogram().GetBucket() {
			s.Buckets[b.GetUpperBound()] += float64(b.GetCumulativeCount())
		}
	}
	return s, nil
}

// Which branch produced a quantile. A value alone cannot say whether it was
// interpolated, clamped at the last finite bound, or taken at a bucket edge.
const (
	QuantileInterpolated    = "interpolated"
	QuantileLastFiniteBound = "last-finite-bound"
	QuantileBucketUpper     = "bucket-upper"
	QuantileUnderivable     = "none"
)

// QuantileTrace is a quantile plus what it was computed from, so a figure
// can be recomputed offline (Story 10.4b). The recorder previously discarded
// the bucket counts, which left go's 1.94x mid-campaign p95 step untestable.
//
// LIMITATION: these are CUMULATIVE counts. They show mass crossing a
// boundary, but cannot recover the within-bucket distribution, so they
// cannot establish that latency is unchanged when all movement is inside one
// bucket. A finer instrument is needed for that.
type QuantileTrace struct {
	// Value is the quantile in milliseconds, or -1 when the window holds
	// no observations at all.
	Value float64 `json:"value_ms"`
	// Buckets is the window's own distribution: the two scrapes' cumulative
	// counts differenced, keyed by upper bound in whole microseconds. Go's
	// 'f' verb and Python's repr disagree on 5e-05, the first boundary, so
	// a float key would depend on which language wrote it. Same canonical
	// form metricsmw.BucketBoundariesSHA256 hashes.
	Buckets map[string]float64 `json:"buckets"`
	// The interpolation's own inputs, so Value can be recomputed offline
	// and compared. Zero on an underivable window.
	Total  float64 `json:"total"`
	Target float64 `json:"target"`
	// Pointers because the top bucket's upper bound is +Inf, which
	// encoding/json REFUSES -- and WriteSample propagates that error, so an
	// infinite bound aborted the whole recording. null, not a finite
	// stand-in: the bucket really has no finite upper edge.
	LowerBoundS *float64 `json:"lower_bound_s"`
	UpperBoundS *float64 `json:"upper_bound_s"`
	LowerCount  float64  `json:"lower_count"`
	UpperCount  float64  `json:"upper_count"`
	// Fraction is how far across [LowerBoundS, UpperBoundS] the quantile
	// fell. The number that moves when interpolation amplifies a small
	// real change.
	// A pointer for the same reason the bounds are: only the interpolated
	// branch computes a fraction, and `0` would be indistinguishable from a
	// measured fraction of zero.
	Fraction *float64 `json:"fraction"`
	Method   string   `json:"method"`
}

// bucketKey renders an upper bound as whole microseconds, or "+Inf". A
// non-whole bound is rendered at full precision rather than rounded, so a
// future boundary change cannot collapse two configurations onto one key.
// finiteBound is nil for a non-finite bound, so it encodes as null.
func finiteBound(f float64) *float64 {
	if math.IsInf(f, 0) || math.IsNaN(f) {
		return nil
	}
	return &f
}

func bucketKey(upper float64) string {
	if math.IsInf(upper, 1) {
		return "+Inf"
	}
	micros := upper * 1e6
	if r := math.Round(micros); math.Abs(micros-r) < 1e-9 {
		return strconv.FormatInt(int64(r), 10)
	}
	return strconv.FormatFloat(upper, 'g', -1, 64)
}

// quantileFromBucketDeltas computes a quantile from two scrapes' cumulative
// histogram counts, the same way histogram_quantile does over a rate(): the
// difference between the two is the window's own distribution, so a pod's
// warm history cannot drag its cold present toward "warm". Returns
// milliseconds, matching AD-15's unit and Metadata's latency_p99_ms, and
// -1 when the window holds no observations at all.
//
// Thin wrapper over quantileTraceFromBucketDeltas.
func quantileFromBucketDeltas(earlier, later map[float64]float64, q float64) float64 {
	return quantileTraceFromBucketDeltas(earlier, later, q).Value
}

// finiteTrace refuses to publish a non-finite figure. The bound fields are
// pointers, but Value is computed FROM a bound, so a NaN or -Inf boundary
// still produced a NaN p95 that aborted the encode. A boundary list this
// broken is not a measurement: report the window underivable and keep the
// counts, which are still evidence.
func finiteTrace(out QuantileTrace, counts map[string]float64) QuantileTrace {
	badFrac := out.Fraction != nil &&
		(math.IsInf(*out.Fraction, 0) || math.IsNaN(*out.Fraction))
	if math.IsInf(out.Value, 0) || math.IsNaN(out.Value) || badFrac {
		return QuantileTrace{Value: -1, Method: QuantileUnderivable,
			Buckets: counts, Total: out.Total, Target: out.Target}
	}
	return out
}

// quantileTraceFromBucketDeltas is the same computation, reporting its
// inputs. The arithmetic must stay identical: every committed p95 came from
// it, and a change here re-interprets the whole corpus.
func quantileTraceFromBucketDeltas(earlier, later map[float64]float64, q float64) QuantileTrace {
	none := QuantileTrace{Value: -1, Method: QuantileUnderivable}
	type bucket struct {
		upper float64
		count float64
	}
	var buckets []bucket
	for upper, count := range later {
		delta := count - earlier[upper]
		// Defence in depth: derive already rejects a window straddling a
		// counter reset, but a bucket that was dropped from the exposition
		// and reappeared would otherwise contribute a negative count and
		// corrupt the cumulative walk below.
		if delta < 0 {
			return none
		}
		buckets = append(buckets, bucket{upper: upper, count: delta})
	}
	if len(buckets) == 0 {
		return none
	}
	sort.Slice(buckets, func(i, j int) bool { return buckets[i].upper < buckets[j].upper })

	// Recorded even when underivable: an all-zero window is still evidence.
	counts := make(map[string]float64, len(buckets))
	for _, b := range buckets {
		counts[bucketKey(b.upper)] = b.count
	}

	total := buckets[len(buckets)-1].count
	if total <= 0 {
		none.Buckets = counts
		return none
	}

	target := q * total
	out := QuantileTrace{Buckets: counts, Total: total, Target: target}
	prevUpper, prevCount := 0.0, 0.0
	for _, b := range buckets {
		if b.count < target {
			prevUpper, prevCount = b.upper, b.count
			continue
		}
		out.LowerBoundS, out.UpperBoundS = finiteBound(prevUpper), finiteBound(b.upper)
		out.LowerCount, out.UpperCount = prevCount, b.count
		// +Inf cannot be interpolated into, so the last finite bound is
		// the best available answer rather than an infinite latency.
		if math.IsInf(b.upper, 1) {
			out.Value, out.Method = prevUpper*1000, QuantileLastFiniteBound
			return finiteTrace(out, counts)
		}
		// Linear interpolation, as histogram_quantile does: the bucket is
		// assumed uniformly filled. That assumption is the amplification
		// mechanism 10.4b investigates; recorded, not relied upon.
		if span := b.count - prevCount; span > 0 {
			frac := (target - prevCount) / span
			out.Fraction = &frac
			out.Value = (prevUpper + (b.upper-prevUpper)*frac) * 1000
			out.Method = QuantileInterpolated
			return finiteTrace(out, counts)
		}
		out.Value, out.Method = b.upper*1000, QuantileBucketUpper
		return finiteTrace(out, counts)
	}
	// Unreachable while the last bucket's count is the total, kept as
	// defence. An infinite bound here is NOT an infinite latency: report
	// the window underivable rather than publish +Inf as a measurement.
	last := buckets[len(buckets)-1].upper
	if math.IsInf(last, 0) || math.IsNaN(last) {
		none.Buckets = counts
		none.Total = total
		none.Target = target
		return finiteTrace(none, counts)
	}
	out.LowerBoundS, out.UpperBoundS = finiteBound(last), finiteBound(last)
	out.Value, out.Method = last*1000, QuantileBucketUpper
	return finiteTrace(out, counts)
}
