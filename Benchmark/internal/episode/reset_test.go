package episode

import (
	"context"
	"errors"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"cloudbench/internal/controlplane/k8sclient"
	"cloudbench/internal/scaleout"
	"cloudbench/internal/warmjudge"
	"cloudbench/internal/warmup"
)

// -- fixtures --
//
// Every figure in this file is a test input, not a proposed default. The
// durations are deliberately tiny so the wait's real ticker runs in
// milliseconds: the sampling clock the recorder derives rates from is the
// one each fake Scrape carries, so the two are independent and a test
// never sleeps through a real window.

const (
	testWindow   = 20 * time.Millisecond
	testInterval = time.Millisecond
	// baselinePerPodRate is what the fixture artifact records its baseline
	// at, so a reset's own offered-rate-per-pod has to equal it whenever
	// fewer than warmjudge.MinWarmPodsForMedian pods are already Ready.
	baselinePerPodRate = 200.0
)

func fixtureThresholds(t *testing.T) warmjudge.Thresholds {
	t.Helper()
	eps := 0.2
	baselineValid := true
	th := warmjudge.Thresholds{
		Window:            testWindow.String(),
		WarmSustainedFor:  (2 * testInterval).String(),
		LatencyEpsilon:    &eps,
		RatePerCPUEpsilon: &eps,
		WarmBaseline: &warmjudge.Baseline{
			P95LatencyMs:         20,
			P95LatencyMsValid:    &baselineValid,
			Validity:             fixtureValidity(),
			ServedRatePerCPU:     50,
			RecordedFrom:         "fixture-run-1 + fixture-run-2",
			RecordedAtPerPodRate: baselinePerPodRate,
		},
	}
	if err := th.Validate(); err != nil {
		t.Fatalf("fixture thresholds invalid: %v", err)
	}
	return th
}

func fixtureOptions(t *testing.T, replicas int32, offered float64, timeout time.Duration) Options {
	t.Helper()
	return Options{
		Service:     "catalog",
		Replicas:    replicas,
		Thresholds:  fixtureThresholds(t),
		OfferedRate: offered,
		Timeout:     timeout,
		Interval:    testInterval,
	}
}

// deployment is the target the reset reads .spec.replicas off to decide
// whether it has to scale at all.
func deployment(name string, replicas int32) *appsv1.Deployment {
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: k8sclient.Namespace},
		Spec:       appsv1.DeploymentSpec{Replicas: &replicas},
	}
}

func ownedMarker(setAt time.Time) *corev1.ConfigMap {
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: k8sclient.AutoscalerOwnedConfigMapName, Namespace: k8sclient.Namespace},
		Data:       map[string]string{"setAt": setAt.Format(time.RFC3339)},
	}
}

// -- fake Purger --

type fakePurger struct {
	mu     sync.Mutex
	calls  int
	result PurgeResult
	err    error
}

func (f *fakePurger) Purge(context.Context) (PurgeResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return f.result, f.err
}

func (f *fakePurger) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// -- fake scaleout.Cluster --
//
// It synthesises an unbounded, linear counter series per pod rather than
// replaying a fixed queue of scrapes, because a reset's wait runs for as
// many ticks as it needs and a queue that ran dry would start reporting a
// frozen counter -- which looks exactly like the collapsed request path
// one of these tests is trying to distinguish.

type podSim struct {
	// servedRate is the req/s this pod serves, and cpuCores the CPU it
	// burns doing it, so servedRate/cpuCores is the served-rate-per-CPU
	// the judgement actually reads.
	servedRate float64
	cpuCores   float64
	// collapseAfter is the scrape count at which servedRate drops to
	// collapsedRate, modelling a request path that dies mid-wait. Zero
	// means never.
	collapseAfter int
	collapsedRate float64
	// scrapeErrFrom and scrapeErrUntil bound the scrape counts over which
	// this pod is unscrapable, modelling the reference pod that drops out
	// of the median (Story 8.7, Finding 6). scrapeErrFrom zero means
	// never; scrapeErrUntil zero means "and never comes back".
	scrapeErrFrom  int
	scrapeErrUntil int

	n       int
	at      time.Time
	served  float64
	cpuSecs float64
}

type fakeCluster struct {
	mu   sync.Mutex
	base time.Time
	step time.Duration

	pods []scaleout.PodState
	sims map[string]*podSim

	// onScale is the pod the fake adds when Scale is called, modelling the
	// scheduler. Its Ready is stamped at the moment of the scale, so it is
	// necessarily after the wait's start and can never be seeded warm.
	onScale *podSim

	// churnPod is re-stamped Ready on every Pods() call, modelling a pod
	// that keeps restarting -- which re-arms the served-load check's
	// suspension indefinitely.
	churnPod string

	scaledTo  []int32
	scaleAt   []time.Time
	scaleErr  error
	podsErr   error
	podsCalls int
}

func newFakeCluster(step time.Duration) *fakeCluster {
	return &fakeCluster{
		base: time.Date(2026, 10, 30, 9, 0, 0, 0, time.UTC),
		step: step,
		sims: map[string]*podSim{},
	}
}

// addPod registers a pod that was already Ready before any wait began, so
// the recorder seeds it as the load-matched reference.
func (f *fakeCluster) addPod(name string, sim podSim) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pods = append(f.pods, scaleout.PodState{
		Name:      name,
		Port:      "8080",
		Container: "catalog",
		Created:   time.Now().Add(-time.Hour),
		Scheduled: time.Now().Add(-time.Hour),
		Started:   time.Now().Add(-time.Hour),
		Ready:     time.Now().Add(-time.Hour),
	})
	copied := sim
	f.sims[name] = &copied
}

func (f *fakeCluster) Pods(context.Context, string) ([]scaleout.PodState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.podsCalls++
	if f.podsErr != nil {
		return nil, f.podsErr
	}
	for i := range f.pods {
		if f.churnPod != "" && f.pods[i].Name == f.churnPod {
			f.pods[i].Ready = time.Now()
		}
	}
	out := make([]scaleout.PodState, len(f.pods))
	copy(out, f.pods)
	return out, nil
}

func (f *fakeCluster) Scrape(_ context.Context, pod scaleout.PodState) scaleout.Scrape {
	f.mu.Lock()
	defer f.mu.Unlock()
	sim := f.sims[pod.Name]
	if sim == nil {
		return scaleout.Scrape{Pod: pod.Name, At: time.Now().UTC(), Err: errors.New("no sim programmed")}
	}
	if sim.scrapeErrFrom > 0 && sim.n >= sim.scrapeErrFrom && (sim.scrapeErrUntil == 0 || sim.n < sim.scrapeErrUntil) {
		sim.n++
		return scaleout.Scrape{Pod: pod.Name, At: sim.at, Err: errors.New("scrape timed out")}
	}
	if sim.n == 0 {
		sim.at = f.base
	} else {
		rate := sim.servedRate
		if sim.collapseAfter > 0 && sim.n >= sim.collapseAfter {
			rate = sim.collapsedRate
		}
		sim.at = sim.at.Add(f.step)
		sim.served += rate * f.step.Seconds()
		sim.cpuSecs += sim.cpuCores * f.step.Seconds()
	}
	sim.n++
	return scaleout.Scrape{
		Pod:         pod.Name,
		At:          sim.at,
		ServedTotal: sim.served,
		CPUSeconds:  sim.cpuSecs,
		// Every observation inside the first finite bucket, so the derived
		// p95 interpolates to ~4.75ms -- comfortably inside the fixture
		// baseline's 20ms, which keeps these tests about the rate signal.
		Buckets: map[float64]float64{0.005: sim.served, 0.01: sim.served, 0.025: sim.served, math.Inf(1): sim.served},
	}
}

func (f *fakeCluster) Logs(context.Context, scaleout.PodState) ([]byte, error) {
	return nil, errors.New("no logs in this fake")
}

func (f *fakeCluster) Scale(_ context.Context, _ string, replicas int32) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.scaledTo = append(f.scaledTo, replicas)
	f.scaleAt = append(f.scaleAt, time.Now())
	if f.scaleErr != nil {
		return f.scaleErr
	}
	if f.onScale != nil {
		name := "catalog-new"
		f.pods = append(f.pods, scaleout.PodState{
			Name:      name,
			Port:      "8080",
			Container: "catalog",
			Created:   time.Now(),
			Scheduled: time.Now(),
			Started:   time.Now(),
			Ready:     time.Now(),
		})
		copied := *f.onScale
		f.sims[name] = &copied
	}
	return nil
}

func (f *fakeCluster) scales() []int32 {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]int32, len(f.scaledTo))
	copy(out, f.scaledTo)
	return out
}

func (f *fakeCluster) firstScaleAt() (time.Time, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.scaleAt) == 0 {
		return time.Time{}, false
	}
	return f.scaleAt[0], true
}

// warmSim is a pod comfortably above the fixture's warm bar (250 req/s on
// one core is 250 served-rate-per-CPU against a 50 baseline).
func warmSim() podSim { return podSim{servedRate: 250, cpuCores: 1} }

// coldSim serves its share of the load but at a fraction of the warm
// efficiency, so it is readable, never warm, and passes the served-load
// check -- which is what makes it a timeout rather than a collapse.
func coldSim() podSim { return podSim{servedRate: 250, cpuCores: 50} }

func episodeMarkerID(t *testing.T, client *fake.Clientset) string {
	t.Helper()
	cm, err := client.CoreV1().ConfigMaps(k8sclient.Namespace).Get(context.Background(), k8sclient.EpisodeConfigMapName, metav1.GetOptions{})
	if err != nil {
		return ""
	}
	return cm.Data["id"]
}

// -- matrix row: clean reset --

// A dirty state -- wrong replica count, a queued backlog -- is brought to
// the declared baseline: the scale fires, every pod reaches a MEASURED
// warm, the backlog is purged and only then is an episode id written. The
// report names every step.
func TestReset_CleanReset(t *testing.T) {
	cluster := newFakeCluster(testInterval)
	cluster.addPod("catalog-1", warmSim())
	cluster.onScale = &podSim{servedRate: 250, cpuCores: 1}

	client := fake.NewSimpleClientset(deployment("catalog", 1))
	purger := &fakePurger{result: PurgeResult{StreamFound: true, Purged: 42}}

	// 400 req/s over 2 replicas is 200 per pod, which is what the
	// fixture's baseline was recorded at -- the one rate this reset can be
	// judged at from a single already-Ready pod.
	opts := fixtureOptions(t, 2, 2*baselinePerPodRate, 3*time.Second)
	start := time.Now()
	result, err := Reset(context.Background(), Deps{Client: client, Cluster: cluster, Purger: purger}, opts)
	if err != nil {
		t.Fatalf("Reset() = %v\n%s", err, result.Report())
	}

	if result.EpisodeID == "" {
		t.Fatal("EpisodeID is empty, want the id the reset recorded")
	}
	if got := episodeMarkerID(t, client); got != result.EpisodeID {
		t.Fatalf("marker id = %q, want the reported %q", got, result.EpisodeID)
	}
	if got := cluster.scales(); len(got) != 1 || got[0] != 2 {
		t.Fatalf("scales = %v, want exactly one scale to 2", got)
	}
	if purger.count() != 1 {
		t.Fatalf("purge calls = %d, want 1", purger.count())
	}

	// Every step reported, in order, none failed.
	for _, want := range []string{StepValidate, StepGuard, StepInspect, StepLoadGate, StepScale, StepWait, StepPurge, StepEpisode} {
		if !strings.Contains(result.Report(), want) {
			t.Errorf("report does not name step %q:\n%s", want, result.Report())
		}
	}
	if failed := result.FailedStep(); failed != "" {
		t.Fatalf("FailedStep() = %q, want none", failed)
	}
	if !strings.Contains(result.Report(), "42") {
		t.Errorf("report does not say how many messages were purged:\n%s", result.Report())
	}

	// The scale is held until the pods already present have a full window
	// of history, so no pod the reset created can have been Ready before
	// the wait started -- which is what keeps seeding from assuming a
	// brand-new pod is warm.
	scaledAt, ok := cluster.firstScaleAt()
	if !ok {
		t.Fatal("no scale was recorded")
	}
	if held := scaledAt.Sub(start); held < testWindow {
		t.Fatalf("the scale fired %s after the reset began, want not before the %s window", held, testWindow)
	}
}

// -- matrix row: reset twice --

// Two consecutive resets leave the same observable state, with the episode
// id as the one thing that changes.
func TestReset_TwiceIsIdempotentExceptTheEpisodeID(t *testing.T) {
	cluster := newFakeCluster(testInterval)
	cluster.addPod("catalog-1", warmSim())

	client := fake.NewSimpleClientset(deployment("catalog", 1))
	purger := &fakePurger{result: PurgeResult{StreamFound: true}}
	deps := Deps{Client: client, Cluster: cluster, Purger: purger}
	opts := fixtureOptions(t, 1, baselinePerPodRate, 3*time.Second)

	first, err := Reset(context.Background(), deps, opts)
	if err != nil {
		t.Fatalf("first Reset() = %v\n%s", err, first.Report())
	}
	second, err := Reset(context.Background(), deps, opts)
	if err != nil {
		t.Fatalf("second Reset() = %v\n%s", err, second.Report())
	}

	if second.EpisodeID == "" || second.EpisodeID == first.EpisodeID {
		t.Fatalf("second episode id = %q, want a fresh id different from %q", second.EpisodeID, first.EpisodeID)
	}
	if got := episodeMarkerID(t, client); got != second.EpisodeID {
		t.Fatalf("marker id = %q, want the second reset's %q (the marker is replaced, not duplicated)", got, second.EpisodeID)
	}
	if got := cluster.scales(); len(got) != 0 {
		t.Fatalf("scales = %v, want none: the service was already at the declared replica count both times", got)
	}
	if purger.count() != 2 {
		t.Fatalf("purge calls = %d, want 2 (one per reset)", purger.count())
	}
}

// -- matrix row: run active --

// CAP-4 refuses a reset while a run is active, and CAP-5's flag is what
// marks one. The refusal is AD-13's 409 autoscaler_owned envelope, it
// names the marker and its setAt, and nothing was scaled, purged or
// recorded.
func TestReset_RefusedWhileAutoscalerOwned(t *testing.T) {
	setAt := time.Date(2026, 10, 30, 8, 0, 0, 0, time.UTC)
	cluster := newFakeCluster(testInterval)
	cluster.addPod("catalog-1", warmSim())
	client := fake.NewSimpleClientset(deployment("catalog", 1), ownedMarker(setAt))
	purger := &fakePurger{}

	result, err := Reset(context.Background(), Deps{Client: client, Cluster: cluster, Purger: purger},
		fixtureOptions(t, 2, 2*baselinePerPodRate, 3*time.Second))
	if err == nil {
		t.Fatal("Reset() = nil, want the refusal")
	}

	var lifecycleErr *k8sclient.LifecycleError
	if !errors.As(err, &lifecycleErr) {
		t.Fatalf("error %T, want a *k8sclient.LifecycleError", err)
	}
	if lifecycleErr.HTTPStatus != 409 || lifecycleErr.Code != "autoscaler_owned" {
		t.Fatalf("status/code = %d/%q, want 409/autoscaler_owned", lifecycleErr.HTTPStatus, lifecycleErr.Code)
	}
	for _, want := range []string{"reset:", k8sclient.AutoscalerOwnedConfigMapName, setAt.Format(time.RFC3339)} {
		if !strings.Contains(lifecycleErr.Message, want) {
			t.Errorf("message = %q, want it to name %q", lifecycleErr.Message, want)
		}
	}
	if result.FailedStep() != StepGuard {
		t.Fatalf("FailedStep() = %q, want %q", result.FailedStep(), StepGuard)
	}
	assertNothingHappened(t, result, cluster, client, purger)
}

// -- matrix row: ownership unreadable --

// A marker that cannot be read is not a marker that is clear. The reset
// fails closed and reports the read failure.
func TestReset_FailsClosedWhenOwnershipIsUnreadable(t *testing.T) {
	cluster := newFakeCluster(testInterval)
	cluster.addPod("catalog-1", warmSim())
	client := fake.NewSimpleClientset(deployment("catalog", 1))
	client.PrependReactor("get", "configmaps", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("dial tcp 127.0.0.1:6443: connect: connection refused")
	})
	purger := &fakePurger{}

	result, err := Reset(context.Background(), Deps{Client: client, Cluster: cluster, Purger: purger},
		fixtureOptions(t, 2, 2*baselinePerPodRate, 3*time.Second))
	if err == nil {
		t.Fatal("Reset() = nil, want the read failure to refuse the reset")
	}
	if !strings.Contains(err.Error(), "connection refused") {
		t.Fatalf("error = %q, want it to report the underlying read failure", err)
	}
	if result.FailedStep() != StepGuard {
		t.Fatalf("FailedStep() = %q, want %q", result.FailedStep(), StepGuard)
	}
	if got := cluster.scales(); len(got) != 0 {
		t.Fatalf("scales = %v, want none on a failed-closed guard", got)
	}
	if purger.count() != 0 {
		t.Fatalf("purge calls = %d, want 0", purger.count())
	}
}

// -- matrix row: already at N --

// Already at the declared replica count: no scale, but the reset still
// waits for warm, still purges and still records a new id.
func TestReset_AlreadyAtNSkipsTheScale(t *testing.T) {
	cluster := newFakeCluster(testInterval)
	cluster.addPod("catalog-1", warmSim())
	cluster.addPod("catalog-2", warmSim())
	client := fake.NewSimpleClientset(deployment("catalog", 2))
	purger := &fakePurger{result: PurgeResult{StreamFound: true}}

	// Two pods are already Ready, so the live median governs and the load
	// gate does not apply at all -- any offered rate is judgeable.
	result, err := Reset(context.Background(), Deps{Client: client, Cluster: cluster, Purger: purger},
		fixtureOptions(t, 2, 137, 3*time.Second))
	if err != nil {
		t.Fatalf("Reset() = %v\n%s", err, result.Report())
	}
	if got := cluster.scales(); len(got) != 0 {
		t.Fatalf("scales = %v, want none", got)
	}
	if !strings.Contains(result.Report(), "skipped") {
		t.Errorf("report does not say the scale was skipped:\n%s", result.Report())
	}
	if !strings.Contains(result.Report(), "not applicable") {
		t.Errorf("report does not say the load gate did not apply:\n%s", result.Report())
	}
	if result.EpisodeID == "" {
		t.Fatal("EpisodeID is empty, want a new id")
	}
	if purger.count() != 1 {
		t.Fatalf("purge calls = %d, want 1", purger.count())
	}
}

// -- matrix row: warm never reached --

// A pod that stays ready-warming past the timeout fails the reset, naming
// the pod and the verdict it was last judged under -- and no episode id is
// written, because the id marks a baseline that was reached.
func TestReset_TimesOutNamingThePodsStillWarming(t *testing.T) {
	// A reset from zero, so the pod being waited on is one this reset
	// created: it became Ready after the wait started, so seeding cannot
	// reach it and it has to be measured warm or not at all.
	cluster := newFakeCluster(testInterval)
	sim := coldSim()
	cluster.onScale = &sim
	client := fake.NewSimpleClientset(deployment("catalog", 0))
	purger := &fakePurger{}

	opts := fixtureOptions(t, 1, baselinePerPodRate, 8*testWindow)
	result, err := Reset(context.Background(), Deps{Client: client, Cluster: cluster, Purger: purger}, opts)
	if err == nil {
		t.Fatalf("Reset() = nil, want a timeout\n%s", result.Report())
	}
	if result.FailedStep() != StepWait {
		t.Fatalf("FailedStep() = %q, want %q", result.FailedStep(), StepWait)
	}
	for _, want := range []string{"timed out", "catalog-new", "served-rate-per-CPU", "reference", warmjudge.AuthorityBaseline} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to name %q", err, want)
		}
	}
	if result.EpisodeID != "" {
		t.Fatalf("EpisodeID = %q, want none on a baseline that was never reached", result.EpisodeID)
	}
	if episodeMarkerID(t, client) != "" {
		t.Fatal("an episode marker was written despite the wait failing")
	}
	if purger.count() != 0 {
		t.Fatalf("purge calls = %d, want 0: the purge runs only after warm", purger.count())
	}
}

// -- matrix row: fewer than 2 warm pods, rate does not match --

// The stored baseline is load-specific, so the reset refuses rather than
// stretching it to a rate it was never recorded at -- and refuses BEFORE
// scaling anything.
func TestReset_RefusesAnUnjudgeableLoadBeforeScaling(t *testing.T) {
	cluster := newFakeCluster(testInterval)
	cluster.addPod("catalog-1", warmSim())
	client := fake.NewSimpleClientset(deployment("catalog", 1))
	purger := &fakePurger{}

	// One already-Ready pod, so the verdict would rest on the baseline --
	// but 200 req/s over 2 replicas is 100 per pod, not the 200 the
	// baseline was recorded at.
	result, err := Reset(context.Background(), Deps{Client: client, Cluster: cluster, Purger: purger},
		fixtureOptions(t, 2, baselinePerPodRate, 3*time.Second))
	if err == nil {
		t.Fatalf("Reset() = nil, want the load gate to refuse\n%s", result.Report())
	}
	if result.FailedStep() != StepLoadGate {
		t.Fatalf("FailedStep() = %q, want %q", result.FailedStep(), StepLoadGate)
	}
	for _, want := range []string{"200", "100", "fixture-run-1 + fixture-run-2"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to name %q", err, want)
		}
	}
	assertNothingHappened(t, result, cluster, client, purger)
}

// The same gate accepts the one rate the baseline can judge: offered /
// replicas equal to recordedAtPerPodRate.
func TestReset_AcceptsTheBaselinesOwnPerPodRate(t *testing.T) {
	cluster := newFakeCluster(testInterval)
	cluster.addPod("catalog-1", warmSim())
	client := fake.NewSimpleClientset(deployment("catalog", 1))
	purger := &fakePurger{result: PurgeResult{StreamFound: false}}

	result, err := Reset(context.Background(), Deps{Client: client, Cluster: cluster, Purger: purger},
		fixtureOptions(t, 1, baselinePerPodRate, 3*time.Second))
	if err != nil {
		t.Fatalf("Reset() = %v\n%s", err, result.Report())
	}
	if !strings.Contains(result.Report(), warmjudge.AuthorityBaseline) && !strings.Contains(result.Report(), "supplied baseline") {
		t.Errorf("report does not say the verdict rested on the supplied baseline:\n%s", result.Report())
	}
	// A stream that does not exist yet is an empty backlog, reported as
	// nothing to purge rather than failing the reset.
	if !strings.Contains(result.Report(), "nothing to purge") {
		t.Errorf("report does not say there was nothing to purge:\n%s", result.Report())
	}
}

// -- matrix row: no offered load --

// Nothing is arriving, so no pod ever yields a comparable sample. The
// reset fails with the served-load reading rather than silently waiting
// its budget out.
func TestReset_FailsOnTheServedLoadWhenNoTrafficArrives(t *testing.T) {
	// From zero, so the pod is one this reset created and seeding cannot
	// declare it warm: it receives nothing, so it yields no verdict at
	// all and only the served-load reading can end the wait.
	cluster := newFakeCluster(testInterval)
	cluster.onScale = &podSim{servedRate: 0, cpuCores: 0.01}
	client := fake.NewSimpleClientset(deployment("catalog", 0))
	purger := &fakePurger{}

	// A budget far longer than the window, so a failure here cannot be a
	// timeout in disguise.
	opts := fixtureOptions(t, 1, baselinePerPodRate, 60*testWindow)
	result, err := Reset(context.Background(), Deps{Client: client, Cluster: cluster, Purger: purger}, opts)
	if err == nil {
		t.Fatalf("Reset() = nil, want the served-load failure\n%s", result.Report())
	}
	if strings.Contains(err.Error(), "timed out") {
		t.Fatalf("error = %q, want the served-load reading rather than a timeout", err)
	}
	for _, want := range []string{"served", "0.000", "achieved_rate"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to name %q", err, want)
		}
	}
	if purger.count() != 0 || result.EpisodeID != "" {
		t.Fatal("a failed wait must purge nothing and record no episode id")
	}
}

// -- matrix row: served load collapses mid-wait --

// The offered rate was accepted and the pods were serving it, then the
// request path dies. The reset reports the served-load ratio rather than
// waiting the budget out -- and never reads achieved_rate, which would
// pass throughout (Finding 24b).
func TestReset_FailsWhenServedLoadCollapsesMidWait(t *testing.T) {
	cluster := newFakeCluster(testInterval)
	// Healthy to begin with, then collapsing to 1 req/s partway through
	// the wait, which is well after the scale fires.
	cluster.addPod("catalog-1", podSim{servedRate: 250, cpuCores: 1, collapseAfter: 25, collapsedRate: 1})
	// The pod the scale adds never carries its share, so the wait cannot
	// finish before the collapse becomes readable.
	cluster.onScale = &podSim{servedRate: 1, cpuCores: 1}

	client := fake.NewSimpleClientset(deployment("catalog", 1))
	purger := &fakePurger{}

	opts := fixtureOptions(t, 2, 2*baselinePerPodRate, 5*time.Second)
	result, err := Reset(context.Background(), Deps{Client: client, Cluster: cluster, Purger: purger}, opts)
	if err == nil {
		t.Fatalf("Reset() = nil, want the collapse to fail the wait\n%s", result.Report())
	}
	if strings.Contains(err.Error(), "timed out") {
		t.Fatalf("error = %q, want the served-load ratio rather than the budget running out", err)
	}
	if !strings.Contains(err.Error(), "req/s against 400 offered") {
		t.Fatalf("error = %q, want it to report the served-load reading against the offered rate", err)
	}
	if purger.count() != 0 || result.EpisodeID != "" {
		t.Fatal("a failed wait must purge nothing and record no episode id")
	}
}

// -- matrix row: malformed thresholds --

// Everything decidable without the cluster is decided without it: a
// malformed artifact or an impossible budget is refused naming the field,
// before a single cluster call.
func TestReset_RefusesBadInputBeforeAnyClusterCall(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*Options)
		wantMsg string
	}{
		{"no service", func(o *Options) { o.Service = "" }, "a service is required"},
		{"unknown service", func(o *Options) { o.Service = "nats" }, "not one of the four domain services"},
		{"negative replicas", func(o *Options) { o.Replicas = -1 }, "is negative"},
		{"zero replicas", func(o *Options) { o.Replicas = 0 }, "not a warm baseline"},
		{"no offered rate", func(o *Options) { o.OfferedRate = 0 }, "offered rate > 0 is required"},
		{"missing baseline load", func(o *Options) { o.Thresholds.WarmBaseline.RecordedAtPerPodRate = 0 }, "recordedAtPerPodRate"},
		{"missing epsilon", func(o *Options) { o.Thresholds.RatePerCPUEpsilon = nil }, "ratePerCPUEpsilon is required"},
		{"zero interval", func(o *Options) { o.Interval = 0 }, "must be > 0"},
		{"interval past the window", func(o *Options) { o.Interval = testWindow * 2 }, "longer than the thresholds' window"},
		{"timeout inside the window", func(o *Options) { o.Timeout = testWindow }, "must exceed the thresholds' window"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cluster := newFakeCluster(testInterval)
			cluster.addPod("catalog-1", warmSim())
			client := fake.NewSimpleClientset(deployment("catalog", 1))
			purger := &fakePurger{}

			opts := fixtureOptions(t, 1, baselinePerPodRate, 3*time.Second)
			// A fresh copy, so one row's mutation of the baseline pointer
			// cannot reach another's.
			baseline := *opts.Thresholds.WarmBaseline
			opts.Thresholds.WarmBaseline = &baseline
			tc.mutate(&opts)

			result, err := Reset(context.Background(), Deps{Client: client, Cluster: cluster, Purger: purger}, opts)
			if err == nil {
				t.Fatalf("Reset() = nil, want an error naming %q", tc.wantMsg)
			}
			if !strings.Contains(err.Error(), tc.wantMsg) {
				t.Fatalf("error = %q, want it to contain %q", err, tc.wantMsg)
			}
			if result.FailedStep() != StepValidate {
				t.Fatalf("FailedStep() = %q, want %q", result.FailedStep(), StepValidate)
			}
			cluster.mu.Lock()
			calls := cluster.podsCalls
			cluster.mu.Unlock()
			if calls != 0 {
				t.Fatalf("the cluster was queried %d time(s) before validation refused", calls)
			}
			assertNothingHappened(t, result, cluster, client, purger)
		})
	}
}

// -- other failure paths --

// The target Deployment not existing is AD-13's not-deployed 404, the same
// envelope the scale path returns for the same state.
func TestReset_NotDeployedIsA404(t *testing.T) {
	cluster := newFakeCluster(testInterval)
	client := fake.NewSimpleClientset()
	purger := &fakePurger{}

	result, err := Reset(context.Background(), Deps{Client: client, Cluster: cluster, Purger: purger},
		fixtureOptions(t, 1, baselinePerPodRate, 3*time.Second))
	if err == nil {
		t.Fatal("Reset() = nil, want the not-deployed refusal")
	}
	var lifecycleErr *k8sclient.LifecycleError
	if !errors.As(err, &lifecycleErr) || lifecycleErr.HTTPStatus != 404 {
		t.Fatalf("error = %v, want AD-13's 404 not-deployed envelope", err)
	}
	if result.FailedStep() != StepInspect {
		t.Fatalf("FailedStep() = %q, want %q", result.FailedStep(), StepInspect)
	}
}

// A refused scale -- anything k8sclient.ScaleWith rejects -- fails the
// reset at the scale step rather than being swallowed into the wait.
func TestReset_AScaleFailureFailsTheScaleStep(t *testing.T) {
	cluster := newFakeCluster(testInterval)
	cluster.addPod("catalog-1", warmSim())
	cluster.scaleErr = errors.New("patch rejected")
	client := fake.NewSimpleClientset(deployment("catalog", 1))
	purger := &fakePurger{}

	result, err := Reset(context.Background(), Deps{Client: client, Cluster: cluster, Purger: purger},
		fixtureOptions(t, 2, 2*baselinePerPodRate, 3*time.Second))
	if err == nil {
		t.Fatalf("Reset() = nil, want the scale failure\n%s", result.Report())
	}
	if result.FailedStep() != StepScale {
		t.Fatalf("FailedStep() = %q, want %q", result.FailedStep(), StepScale)
	}
	if purger.count() != 0 || result.EpisodeID != "" {
		t.Fatal("a failed scale must purge nothing and record no episode id")
	}
}

// A purge failure stops the reset before the id is written: an episode id
// over a backlog that was not cleared would name a baseline the
// application is not at.
func TestReset_APurgeFailureWritesNoEpisodeID(t *testing.T) {
	cluster := newFakeCluster(testInterval)
	cluster.addPod("catalog-1", warmSim())
	client := fake.NewSimpleClientset(deployment("catalog", 1))
	purger := &fakePurger{err: errors.New("no nats pod is Ready")}

	result, err := Reset(context.Background(), Deps{Client: client, Cluster: cluster, Purger: purger},
		fixtureOptions(t, 1, baselinePerPodRate, 3*time.Second))
	if err == nil {
		t.Fatalf("Reset() = nil, want the purge failure\n%s", result.Report())
	}
	if result.FailedStep() != StepPurge {
		t.Fatalf("FailedStep() = %q, want %q", result.FailedStep(), StepPurge)
	}
	if result.EpisodeID != "" || episodeMarkerID(t, client) != "" {
		t.Fatal("an episode id was recorded over an unpurged backlog")
	}
}

// A canceled context ends the wait as a named failure rather than a
// timeout or a silent success.
func TestReset_CanceledWaitIsReported(t *testing.T) {
	cluster := newFakeCluster(testInterval)
	cancelSim := coldSim()
	cluster.onScale = &cancelSim
	client := fake.NewSimpleClientset(deployment("catalog", 0))
	purger := &fakePurger{}

	ctx, cancel := context.WithTimeout(context.Background(), 5*testWindow)
	defer cancel()
	result, err := Reset(ctx, Deps{Client: client, Cluster: cluster, Purger: purger},
		fixtureOptions(t, 1, baselinePerPodRate, time.Hour))
	if err == nil {
		t.Fatalf("Reset() = nil, want the cancellation\n%s", result.Report())
	}
	if result.FailedStep() != StepWait {
		t.Fatalf("FailedStep() = %q, want %q", result.FailedStep(), StepWait)
	}
	if purger.count() != 0 || result.EpisodeID != "" {
		t.Fatal("a canceled wait must purge nothing and record no episode id")
	}
}

// -- the report itself --

func TestResult_ReportNamesTheFailingStep(t *testing.T) {
	r := &Result{}
	r.pass(StepValidate, "all good")
	_, _ = r.fail(StepGuard, errors.New("the flag is set"))

	if r.FailedStep() != StepGuard {
		t.Fatalf("FailedStep() = %q, want %q", r.FailedStep(), StepGuard)
	}
	report := r.Report()
	if !strings.Contains(report, "FAILED") || !strings.Contains(report, "the flag is set") {
		t.Fatalf("Report() = %q, want it to mark the failure and carry its reason", report)
	}
	if !strings.Contains(report, "all good") {
		t.Fatalf("Report() = %q, want it to keep the steps that passed", report)
	}
}

// assertNothingHappened is the invariant every refusal shares: no replica
// count changed, no message was purged, and no episode id was written.
func assertNothingHappened(t *testing.T, result Result, cluster *fakeCluster, client *fake.Clientset, purger *fakePurger) {
	t.Helper()
	if got := cluster.scales(); len(got) != 0 {
		t.Errorf("scales = %v, want none", got)
	}
	if purger.count() != 0 {
		t.Errorf("purge calls = %d, want 0", purger.count())
	}
	if result.EpisodeID != "" {
		t.Errorf("EpisodeID = %q, want none", result.EpisodeID)
	}
	if id := episodeMarkerID(t, client); id != "" {
		t.Errorf("an episode marker %q was written", id)
	}
}

// AD-24 makes measurement the sole authority, so the report must not call
// an assumed pod a measured one: a pod seeded warm because it was already
// serving is named as assumed, and a pod this reset judged is named as
// measured.
func TestReset_ReportDistinguishesAssumedWarmFromMeasuredWarm(t *testing.T) {
	cluster := newFakeCluster(testInterval)
	cluster.addPod("catalog-1", warmSim())
	cluster.onScale = &podSim{servedRate: 250, cpuCores: 1}

	client := fake.NewSimpleClientset(deployment("catalog", 1))
	purger := &fakePurger{result: PurgeResult{StreamFound: true}}

	result, err := Reset(context.Background(), Deps{Client: client, Cluster: cluster, Purger: purger},
		fixtureOptions(t, 2, 2*baselinePerPodRate, 3*time.Second))
	if err != nil {
		t.Fatalf("Reset() = %v\n%s", err, result.Report())
	}

	report := result.Report()
	if !strings.Contains(report, "catalog-1 (assumed: already serving before the reset began)") {
		t.Errorf("report does not mark the pre-existing pod as assumed:\n%s", report)
	}
	if !strings.Contains(report, "catalog-new (measured)") {
		t.Errorf("report does not mark the pod this reset created as measured:\n%s", report)
	}
	if strings.Contains(report, "Ready and measured warm") {
		t.Errorf("report calls the whole set measured warm, which an assumed pod is not:\n%s", report)
	}
}

// -- Finding 6: the gate is skipped, then the median evaporates --

// checkReferenceAuthority fires on exactly one thing: the round a pod is
// GRANTED `warm` by the stored single-pod baseline while the load gate was
// skipped. Every other baseline round is tolerated, because a fallback
// that grants no latch can only delay one -- the single-pod baseline is
// the stricter bar whenever the offered per-pod rate is at or below the
// rate it was recorded at, which is Finding 5's own direction.
func TestCheckReferenceAuthority(t *testing.T) {
	opts := fixtureOptions(t, 3, 137, time.Minute)
	round := func(v warmjudge.Verdict) scaleout.Round {
		return scaleout.Round{Verdicts: map[string]warmjudge.Verdict{"catalog-new": v}}
	}

	tests := []struct {
		name        string
		gateApplied bool
		verdict     warmjudge.Verdict
		wantErr     bool
	}{
		{
			name:    "latched under the baseline with the gate skipped",
			verdict: warmjudge.Verdict{Stage: warmup.StageWarm, Authority: warmjudge.AuthorityBaseline, WarmStreak: 2},
			wantErr: true,
		},
		{
			// The gate ran, so this baseline IS the checked, intended
			// authority -- that is the fewer-than-two-warm-pods path.
			name:        "latched under the baseline with the gate applied",
			gateApplied: true,
			verdict:     warmjudge.Verdict{Stage: warmup.StageWarm, Authority: warmjudge.AuthorityBaseline, WarmStreak: 2},
		},
		{
			// A transient dropout that grants nothing: tolerated, because
			// it can only ever delay a latch.
			name:    "a baseline round that grants no latch",
			verdict: warmjudge.Verdict{Stage: warmup.StageReadyWarming, Authority: warmjudge.AuthorityBaseline, WarmStreak: 1},
		},
		{
			// A pod latched on an EARLIER round still reports the current
			// round's authority, with no streak. Refusing here is what
			// would make a dropout anywhere in a run fatal.
			name:    "a pod latched earlier, reported again under the baseline",
			verdict: warmjudge.Verdict{Stage: warmup.StageWarm, Authority: warmjudge.AuthorityBaseline},
		},
		{
			// Seeded, so it was never compared to the baseline at all.
			name:    "a seeded pod under the baseline",
			verdict: warmjudge.Verdict{Stage: warmup.StageWarm, Authority: warmjudge.AuthorityBaseline, PreWindowWarm: true},
		},
		{
			name:    "latched under the live median",
			verdict: warmjudge.Verdict{Stage: warmup.StageWarm, Authority: warmjudge.AuthorityMedian, WarmStreak: 2},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := checkReferenceAuthority(round(tc.verdict), opts, tc.gateApplied)
			if tc.wantErr && err == nil {
				t.Fatal("checkReferenceAuthority() = nil, want the refusal")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("checkReferenceAuthority() = %v, want nil", err)
			}
		})
	}
}

// End to end: the gate is skipped because two pods are already Ready, then
// both reference pods stop answering, so the pod the reset created latches
// `warm` against the stored single-pod baseline at a per-pod rate nothing
// checked. That is the harm Finding 6 names, and the reset refuses.
// A reset against a threshold file whose latency baseline is declared invalid
// must refuse EARLY and name the reason. Without this, warmjudge's
// AuthorityRefused means no pod ever latches, and the operator sees only a
// timeout and a pod that "never warmed" -- a true report of a symptom whose
// cause is stated nowhere. The two directions are both asserted, because a
// check that only fires is indistinguishable from a check that always fires.
func TestReset_RefusesAThresholdFileWhoseLatencyBaselineIsInvalid(t *testing.T) {
	for _, tc := range []struct {
		name       string
		valid      *bool
		wantRefuse bool
		// Only the DECLARED-invalid case reaches reset's own refusal and so
		// carries the remedy. An undeclared field is a malformed file and is
		// caught earlier by Thresholds.Validate(), whose message names the
		// missing declaration instead -- the right error for that case, and
		// the reason this field exists rather than one shared assertion.
		wantRemedy bool
	}{
		{"declared invalid", boolPtr(false), true, true},
		{"undeclared", nil, true, false},
		{"declared valid", boolPtr(true), false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			th := fixtureThresholds(t)
			th.WarmBaseline.P95LatencyMsValid = tc.valid

			_, _, err := validate(Options{
				Service:     "catalog",
				Replicas:    3,
				OfferedRate: 600,
				Interval:    testInterval,
				Timeout:     time.Minute,
				Thresholds:  th,
			})

			if !tc.wantRefuse {
				if err != nil && strings.Contains(err.Error(), "p95LatencyMsValid") {
					t.Fatalf("a valid baseline was refused for its validity: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("reset accepted a thresholds file whose latency baseline cannot be judged against")
			}
			if !strings.Contains(err.Error(), "p95LatencyMsValid") {
				t.Fatalf("refusal does not name the cause: %v", err)
			}
			// The remedy has to be in the message: an operator who cannot
			// act on a refusal will reach for the flag instead.
			if tc.wantRemedy && !strings.Contains(err.Error(), "Story 10.4") {
				t.Fatalf("refusal does not name the remedy: %v", err)
			}
		})
	}
}

func boolPtr(b bool) *bool { return &b }

func TestReset_RefusesWhenAPodLatchesUnderTheUncheckedBaseline(t *testing.T) {
	cluster := newFakeCluster(testInterval)
	// Both references keep SERVING -- so the served-load check is happy
	// and cannot be what fails here -- but their CPU delta rounds to
	// zero, so served-rate-per-CPU is 0 and warmjudge.comparable excludes
	// them from the reference ("an idle pod is not a fast pod"). That is
	// the dropout Finding 6 describes, without a dead request path
	// standing in for it.
	cluster.addPod("catalog-1", podSim{servedRate: 250, cpuCores: 0})
	cluster.addPod("catalog-2", podSim{servedRate: 250, cpuCores: 0})
	// The newcomer clears the stored baseline easily, which is exactly the
	// problem: nothing checked that bar for this load.
	cluster.onScale = &podSim{servedRate: 250, cpuCores: 1}

	client := fake.NewSimpleClientset(deployment("catalog", 2))
	purger := &fakePurger{}

	// Two Ready pods, so the gate does not apply -- and 137 req/s over 3
	// replicas is a per-pod rate the baseline was never recorded at.
	result, err := Reset(context.Background(), Deps{Client: client, Cluster: cluster, Purger: purger},
		fixtureOptions(t, 3, 137, 5*time.Second))
	if err == nil {
		t.Fatalf("Reset() = nil, want the latch against the unchecked baseline to refuse\n%s", result.Report())
	}
	if result.FailedStep() != StepWait {
		t.Fatalf("FailedStep() = %q, want %q", result.FailedStep(), StepWait)
	}
	for _, want := range []string{"catalog-new", warmjudge.AuthorityBaseline, "load gate was skipped", "137", "200"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to name %q", err, want)
		}
	}
	// It refuses before the id is written and before anything is purged.
	if purger.count() != 0 || result.EpisodeID != "" {
		t.Fatal("a refused wait must purge nothing and record no episode id")
	}
}

// The complementary case, and the one that matters for a live cluster: a
// reference pod drops out for a few rounds, no pod latches while it is
// gone, the median is back by the time the newcomer is judged -- and the
// reset completes. Refusing here would refuse almost every real reset,
// since one missed scrape per pod-round is ordinary.
func TestReset_ToleratesATransientReferenceDropoutThatGrantsNoLatch(t *testing.T) {
	cluster := newFakeCluster(testInterval)
	cluster.addPod("catalog-1", warmSim())
	// Unscrapable for a stretch early in the wait, long before the scale
	// fires, then answering again.
	cluster.addPod("catalog-2", podSim{servedRate: 250, cpuCores: 1, scrapeErrFrom: 4, scrapeErrUntil: 10})
	cluster.onScale = &podSim{servedRate: 250, cpuCores: 1}

	client := fake.NewSimpleClientset(deployment("catalog", 2))
	purger := &fakePurger{result: PurgeResult{StreamFound: true}}

	result, err := Reset(context.Background(), Deps{Client: client, Cluster: cluster, Purger: purger},
		fixtureOptions(t, 3, 2*baselinePerPodRate, 5*time.Second))
	if err != nil {
		t.Fatalf("Reset() = %v, want the transient dropout tolerated\n%s", err, result.Report())
	}
	if result.EpisodeID == "" {
		t.Fatal("EpisodeID is empty, want the reset to have completed")
	}
	// And it completed by MEASURING the newcomer, under the live median --
	// not by being let off the check.
	if !strings.Contains(result.Report(), "catalog-new (measured)") {
		t.Errorf("report does not show the newcomer measured warm:\n%s", result.Report())
	}
}

// -- the served-load check's suspension is reported, not silent --

// The suspension re-arms on any Ready pod younger than a window, so a pod
// that keeps restarting can keep the only live dead-request-path check off
// for the entire budget. That has to be visible: a wait where the check
// never ran must not read like one where it ran and passed.
func TestReset_SaysSoWhenTheServedLoadCheckNeverRan(t *testing.T) {
	cluster := newFakeCluster(testInterval)
	sim := coldSim()
	cluster.onScale = &sim
	// The pod the scale creates becomes Ready again on every poll, so it
	// is never a full window old and the check never gets to run.
	cluster.churnPod = "catalog-new"

	client := fake.NewSimpleClientset(deployment("catalog", 0))
	purger := &fakePurger{}

	result, err := Reset(context.Background(), Deps{Client: client, Cluster: cluster, Purger: purger},
		fixtureOptions(t, 1, baselinePerPodRate, 8*testWindow))
	if err == nil {
		t.Fatalf("Reset() = nil, want the timeout\n%s", result.Report())
	}
	if !strings.Contains(err.Error(), "NEVER RAN") {
		t.Fatalf("error = %q, want it to say the served-load check never ran", err)
	}
	if !strings.Contains(err.Error(), "catalog-new") {
		t.Fatalf("error = %q, want it to name the pod that kept the check suspended", err)
	}
}

// On a healthy wait the check does run, and the step detail says so --
// which is what makes the NEVER RAN case above distinguishable.
func TestReset_ReportsThatTheServedLoadCheckRan(t *testing.T) {
	cluster := newFakeCluster(testInterval)
	cluster.addPod("catalog-1", warmSim())
	cluster.onScale = &podSim{servedRate: 250, cpuCores: 1}

	client := fake.NewSimpleClientset(deployment("catalog", 1))
	purger := &fakePurger{result: PurgeResult{StreamFound: true}}

	result, err := Reset(context.Background(), Deps{Client: client, Cluster: cluster, Purger: purger},
		fixtureOptions(t, 2, 2*baselinePerPodRate, 5*time.Second))
	if err != nil {
		t.Fatalf("Reset() = %v\n%s", err, result.Report())
	}
	if !strings.Contains(result.Report(), "served-load check") {
		t.Fatalf("report says nothing about the served-load check:\n%s", result.Report())
	}
	if strings.Contains(result.Report(), "NEVER RAN") {
		t.Fatalf("report says the check never ran on a healthy wait:\n%s", result.Report())
	}
}

// -- the already-at-N path still has to measure something (live finding,
// 2026-10-30) --

// TestReset_AlreadyAtNStillNeedsTheServedLoadReading pins the frozen
// matrix's "no offered load" row on the one path that used to be exempt
// from it.
//
// Every pod that was Ready before the wait began is SEEDED warm rather
// than judged, so a reset already at N satisfies "N Ready and warm" on its
// very first tick -- before any pod has produced a comparable sample and
// before the served-load check can run at all. Measured against the live
// cluster, that completed in 0s reporting "served-load check NEVER RAN",
// which would write an episode id for a request path nobody confirmed was
// carrying the load. Here the pods serve nothing, so the reading that
// finally arrives is the one the matrix asks for: a failure naming the
// floor, with nothing purged and no id written.
func TestReset_AlreadyAtNStillNeedsTheServedLoadReading(t *testing.T) {
	cluster := newFakeCluster(testInterval)
	// Ready, seeded warm, and serving nothing: an application nobody is
	// driving, which is exactly what the offered rate claims is happening.
	cluster.addPod("catalog-1", podSim{servedRate: 0, cpuCores: 1})
	cluster.addPod("catalog-2", podSim{servedRate: 0, cpuCores: 1})
	client := fake.NewSimpleClientset(deployment("catalog", 2))
	purger := &fakePurger{}

	result, err := Reset(context.Background(), Deps{Client: client, Cluster: cluster, Purger: purger},
		fixtureOptions(t, 2, 2*baselinePerPodRate, 40*testWindow))
	if err == nil {
		t.Fatalf("Reset() = nil, want a failure on the served-load reading\n%s", result.Report())
	}
	if !strings.Contains(err.Error(), "below the 0.5 floor") {
		t.Fatalf("error = %q, want it to name the served-load floor", err)
	}
	if result.FailedStep() != StepWait {
		t.Fatalf("FailedStep() = %q, want %q", result.FailedStep(), StepWait)
	}
	// The scale is skipped on this path, so "nothing happened" covers the
	// two mutations that remain.
	assertNothingHappened(t, result, cluster, client, purger)
}

// TestWarmProvenance_SeededPodWithNoVerdictIsAssumed covers the other half
// of the same finding: the wording. A seeded pod contributes no comparable
// sample on the first tick, so it is latched warm with no verdict in that
// round -- and reading the round alone labelled it "latched on an earlier
// round", which reads as a measurement that never happened.
func TestWarmProvenance_SeededPodWithNoVerdictIsAssumed(t *testing.T) {
	judge := warmjudge.New(fixtureThresholds(t), 1)
	judge.SeedPreWindowWarm("catalog-seeded")
	judge.SeedPreWindowWarm("catalog-also-seeded")

	// The round the live reset actually stopped on: pods latched, no
	// verdicts formed yet.
	round := scaleout.Round{Verdicts: map[string]warmjudge.Verdict{}}

	got := warmProvenance(round, judge, []string{"catalog-also-seeded", "catalog-seeded"})
	if strings.Contains(got, "earlier round") {
		t.Fatalf("provenance = %q, want no claim of an earlier measurement", got)
	}
	if strings.Count(got, "assumed: already serving before the reset began") != 2 {
		t.Fatalf("provenance = %q, want both pods reported as assumed", got)
	}
}

// -- the served-load floor, pinned by value and straddled by behaviour --

// TestServedLoadFloor_IsPinnedByValue states the figure outright.
//
// Epic-8 retrospective F-20 measured this: the constant could be set to
// 0.45 or to 0.54 and `go test ./internal/episode/...` passed both times.
// Only 0.05 failed, and only through one assertion on rendered text
// (TestReset_AlreadyAtNStillNeedsTheServedLoadReading matches "below the
// 0.5 floor", and the message formats the constant with %.1f) -- so the
// floor was pinned by a format string, not by a decision. The behavioural
// cases below close the interval; this one says what the number is, so a
// change to it has to be deliberate.
func TestServedLoadFloor_IsPinnedByValue(t *testing.T) {
	if servedLoadFloor != 0.5 {
		t.Fatalf("servedLoadFloor = %v, want 0.5 -- the figure calibrated in calibration/check-run.py. "+
			"If this moved on purpose, re-measure it against the statistic THIS site computes "+
			"(one round's windowed instantaneous rates, not check-run.py's whole-run averages) "+
			"and update the constant's comment, which states that mismatch.", servedLoadFloor)
	}
}

// TestReset_ServedLoadStraddlesTheFloor is the boundary case F-20 found
// missing: the existing behavioural tests sit at share 0.000, ~0.005 and
// 1.25, leaving everything between 0.05 and 0.9 unconstrained.
//
// Both cells run the already-at-N path, where every pod is Ready before
// the wait begins and is therefore seeded warm rather than judged -- so
// the served-load reading is the only thing that can decide the reset, and
// the share is the only variable between the two cells.
//
// Offered is 2*baselinePerPodRate = 400 req/s across two pods, so a pod
// serving 98 req/s puts the sum at 196/400 = 0.49 and one serving 102 puts
// it at 204/400 = 0.51. The fake accumulates `servedRate * step` per
// scrape and the recorder differences first-to-last over the window, so
// these shares are exact rather than approximate.
func TestReset_ServedLoadStraddlesTheFloor(t *testing.T) {
	tests := []struct {
		name       string
		perPodRate float64
		wantShare  string
		wantFail   bool
	}{
		{"just below the floor fails", 98, "0.490", true},
		{"just above the floor passes", 102, "0.510", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cluster := newFakeCluster(testInterval)
			cluster.addPod("catalog-1", podSim{servedRate: tc.perPodRate, cpuCores: 1})
			cluster.addPod("catalog-2", podSim{servedRate: tc.perPodRate, cpuCores: 1})
			client := fake.NewSimpleClientset(deployment("catalog", 2))
			purger := &fakePurger{}

			result, err := Reset(context.Background(), Deps{Client: client, Cluster: cluster, Purger: purger},
				fixtureOptions(t, 2, 2*baselinePerPodRate, 40*testWindow))

			if !tc.wantFail {
				if err != nil {
					t.Fatalf("Reset() = %v, want the reset to clear a share of %s, which is at or above the %v floor\n%s",
						err, tc.wantShare, servedLoadFloor, result.Report())
				}
				return
			}
			if err == nil {
				t.Fatalf("Reset() = nil, want a failure on a share of %s, which is below the %v floor\n%s",
					tc.wantShare, servedLoadFloor, result.Report())
			}
			// Named rather than merely failing: a timeout would also be
			// non-nil here, and this test is about the floor.
			if !strings.Contains(err.Error(), "floor") {
				t.Fatalf("error = %q, want the served-load floor rather than another failure", err)
			}
			if !strings.Contains(err.Error(), tc.wantShare) {
				t.Fatalf("error = %q, want it to report the share as %s", err, tc.wantShare)
			}
			if result.FailedStep() != StepWait {
				t.Fatalf("FailedStep() = %q, want %q", result.FailedStep(), StepWait)
			}
		})
	}
}

// fixtureValidity is the shape a baseline must carry to claim validity.
// Arbitrary fixture figures: the point is that every required field is
// present, so tests of other behaviour are not swallowed by the validity
// refusal. The record-resolving checks need real run records and live in
// warmjudge's own evidence tests.
func fixtureValidity() *warmjudge.Validity {
	return &warmjudge.Validity{
		Evidence: &warmjudge.Evidence{
			Runs:                []string{"fixture-r2", "fixture-r3"},
			SampleCount:         192,
			SelectionRuleSHA256: "fixture-rule",
			SteadinessState:     warmjudge.SteadinessPass,
		},
		MeasuredUnder: &warmjudge.MeasuredUnder{
			HistogramBucketsSHA256: "fixture-buckets",
			CPULimit:               "250m",
			MemoryLimit:            "256Mi",
			PerPodRate:             200,
			ImageDigest:            "sha256:fixture",
			ReferenceLoadSHA256:    "fixture-ref",
		},
	}
}
