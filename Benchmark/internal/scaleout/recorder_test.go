package scaleout

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"

	"cloudbench/internal/warmjudge"
	"cloudbench/internal/warmup"
)

// fakeCluster serves programmed pod states and a queue of scrapes per pod,
// so a whole run is exercised without a cluster and without sleeping.
type fakeCluster struct {
	mu        sync.Mutex
	pods      []PodState
	scrapes   map[string][]Scrape
	logs      map[string]string
	logErr    error
	calls     int
	podsErr   func() error
	podsCalls int
	// onPods fires once per Pods call, which is once per Tick and before
	// anything in that tick reads the clock. It is how a test drives a
	// virtual clock through Run itself instead of stepping Tick by hand.
	onPods        func()
	scaledTo      []int32
	scaledService string
	scaleErr      error
}

func (f *fakeCluster) Scale(_ context.Context, service string, replicas int32) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.scaledTo = append(f.scaledTo, replicas)
	f.scaledService = service
	return f.scaleErr
}

func (f *fakeCluster) Logs(_ context.Context, pod PodState) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.logErr != nil {
		return nil, f.logErr
	}
	return []byte(f.logs[pod.Name]), nil
}

func (f *fakeCluster) Pods(context.Context, string) ([]PodState, error) {
	if f.onPods != nil {
		f.onPods()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.podsErr != nil && f.podsCalls > 0 {
		f.podsCalls++
		return nil, f.podsErr()
	}
	f.podsCalls++
	return f.pods, nil
}

func (f *fakeCluster) Scrape(_ context.Context, pod PodState) Scrape {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	queue := f.scrapes[pod.Name]
	if len(queue) == 0 {
		return Scrape{Pod: pod.Name, At: time.Now().UTC(), Err: errors.New("no scrape programmed")}
	}
	next := queue[0]
	if len(queue) > 1 {
		f.scrapes[pod.Name] = queue[1:]
	}
	next.Pod = pod.Name
	return next
}

// thresholds is the fixture artifact; the figures are test inputs, not
// proposed defaults.
func thresholds(t *testing.T) warmjudge.Thresholds {
	t.Helper()
	eps := 0.2
	baselineValid := true
	th := warmjudge.Thresholds{
		Window:            "10s",
		WarmSustainedFor:  "1s",
		LatencyEpsilon:    &eps,
		RatePerCPUEpsilon: &eps,
		WarmBaseline: &warmjudge.Baseline{
			P95LatencyMs:         20,
			P95LatencyMsValid:    &baselineValid,
			Validity:             fixtureValidity(),
			ServedRatePerCPU:     50,
			RecordedFrom:         "fixture",
			RecordedAtPerPodRate: 200,
		},
	}
	if err := th.Validate(); err != nil {
		t.Fatalf("fixture thresholds invalid: %v", err)
	}
	return th
}

// buckets builds a cumulative histogram whose observations all land under
// 10ms, so a derived p95 comes out well inside the fixture's 20ms baseline.
func buckets(count float64) map[float64]float64 {
	return map[float64]float64{0.005: count, 0.01: count, 0.025: count, math.Inf(1): count}
}

type harness struct {
	rec     *Recorder
	events  *bytes.Buffer
	samples *bytes.Buffer
	cluster *fakeCluster
	now     time.Time
}

func newHarness(t *testing.T, pods []PodState, scrapes map[string][]Scrape, mutate func(*Options)) *harness {
	t.Helper()
	h := &harness{
		events:  &bytes.Buffer{},
		samples: &bytes.Buffer{},
		cluster: &fakeCluster{pods: pods, scrapes: scrapes},
		now:     time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC),
	}
	opts := Options{
		Service:    "catalog",
		Conditions: []string{"image-cached", "node-idle"},
		Interval:   time.Second,
		Window:     10 * time.Second,
		Now:        func() time.Time { return h.now },
	}
	if mutate != nil {
		mutate(&opts)
	}
	h.rec = New(h.cluster, warmjudge.New(thresholds(t), 1), NewWriter(h.events, h.samples), opts)
	return h
}

func (h *harness) eventRows(t *testing.T) []EventRow {
	t.Helper()
	var rows []EventRow
	for _, line := range strings.Split(strings.TrimSpace(h.events.String()), "\n") {
		if line == "" {
			continue
		}
		var row EventRow
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatalf("event row %q is not JSON: %v", line, err)
		}
		rows = append(rows, row)
	}
	return rows
}

func (h *harness) sampleRows(t *testing.T) []SampleRow {
	t.Helper()
	var rows []SampleRow
	for _, line := range strings.Split(strings.TrimSpace(h.samples.String()), "\n") {
		if line == "" {
			continue
		}
		var row SampleRow
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatalf("sample row %q is not JSON: %v", line, err)
		}
		rows = append(rows, row)
	}
	return rows
}

// warmPod is a pod that has passed every Kubernetes-sourced event.
func warmPod(name string, base time.Time) PodState {
	return PodState{
		Name:      name,
		Port:      "8080",
		Created:   base,
		Scheduled: base.Add(1 * time.Second),
		Started:   base.Add(2 * time.Second),
		Ready:     base.Add(3 * time.Second),
	}
}

// CAP-3 requires five events per pod while AD-24 permits four stages, so
// containers-started has to ride inside `starting` rather than becoming a
// fifth stage. Each API-sourced row must also carry the API's own
// timestamp, not the moment the tool noticed.
func TestRecorder_EmitsFiveEventsAcrossFourStages(t *testing.T) {
	base := time.Date(2026, 10, 27, 8, 59, 0, 0, time.UTC)
	pod := warmPod("catalog-1", base)
	h := newHarness(t, []PodState{pod}, map[string][]Scrape{
		"catalog-1": {
			{At: base.Add(10 * time.Second), ServedTotal: 0, CPUSeconds: 0, Buckets: buckets(0)},
			{At: base.Add(11 * time.Second), ServedTotal: 100, CPUSeconds: 1, Buckets: buckets(100)},
		},
	}, nil)

	for i := 0; i < 2; i++ {
		if err := h.rec.Tick(context.Background()); err != nil {
			t.Fatalf("Tick() = %v", err)
		}
	}

	rows := h.eventRows(t)
	want := []struct {
		event, stage string
		ts           time.Time
		resolution   float64
	}{
		{EventCreated, warmup.StagePending, pod.Created, 1},
		{EventScheduled, warmup.StageStarting, pod.Scheduled, 1},
		{EventContainersStarted, warmup.StageStarting, pod.Started, 1},
		{EventReady, warmup.StageReadyWarming, pod.Ready, 1},
	}
	if len(rows) != len(want)+1 {
		t.Fatalf("got %d event rows, want %d (the four API events plus warmed): %+v", len(rows), len(want)+1, rows)
	}
	for i, w := range want {
		if rows[i].Event != w.event || rows[i].Stage != w.stage {
			t.Fatalf("row %d = (%s, %s), want (%s, %s)", i, rows[i].Event, rows[i].Stage, w.event, w.stage)
		}
		if rows[i].TS != w.ts.Format(time.RFC3339) {
			t.Fatalf("row %d ts = %s, want the API's own %s", i, rows[i].TS, w.ts.Format(time.RFC3339))
		}
		if rows[i].TimestampResolutionSeconds != w.resolution {
			t.Fatalf("row %d resolution = %v, want %v", i, rows[i].TimestampResolutionSeconds, w.resolution)
		}
		if rows[i].Source != SourceMeasured {
			t.Fatalf("row %d source = %q, want %q", i, rows[i].Source, SourceMeasured)
		}
	}

	warmed := rows[len(rows)-1]
	if warmed.Event != EventWarmed || warmed.Stage != warmup.StageWarm {
		t.Fatalf("last row = (%s, %s), want (%s, %s)", warmed.Event, warmed.Stage, EventWarmed, warmup.StageWarm)
	}
	if warmed.Authority != warmjudge.AuthorityBaseline {
		t.Fatalf("warmed authority = %q, want %q with one pod", warmed.Authority, warmjudge.AuthorityBaseline)
	}
	// The warmed instant is observed on a tick, so its resolution is the
	// sampling interval and not the API's whole second.
	if warmed.TimestampResolutionSeconds != 1 {
		t.Fatalf("warmed resolution = %v, want the 1s sampling interval", warmed.TimestampResolutionSeconds)
	}
	// No stage outside AD-24's four may ever appear.
	for _, row := range rows {
		switch row.Stage {
		case warmup.StagePending, warmup.StageStarting, warmup.StageReadyWarming, warmup.StageWarm:
		default:
			t.Fatalf("row %+v carries a stage outside AD-24's four", row)
		}
	}
}

// Every event is written once, however many ticks observe it.
func TestRecorder_EmitsEachEventOnlyOnce(t *testing.T) {
	base := time.Date(2026, 10, 27, 8, 59, 0, 0, time.UTC)
	h := newHarness(t, []PodState{warmPod("catalog-1", base)}, map[string][]Scrape{
		"catalog-1": {{At: base.Add(10 * time.Second), ServedTotal: 10, CPUSeconds: 0.1, Buckets: buckets(10)}},
	}, nil)

	for i := 0; i < 5; i++ {
		if err := h.rec.Tick(context.Background()); err != nil {
			t.Fatalf("Tick() = %v", err)
		}
	}

	seen := map[string]int{}
	for _, row := range h.eventRows(t) {
		seen[row.Event]++
	}
	for event, count := range seen {
		if count != 1 {
			t.Fatalf("event %q written %d times, want once", event, count)
		}
	}
}

// The sample series is the artifact a reader re-applies thresholds to
// offline, so it has to carry the raw counters and the run-relative clock.
func TestRecorder_SampleRowsCarryRawCountersAndSecondsSinceStart(t *testing.T) {
	base := time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC)
	h := newHarness(t, []PodState{warmPod("catalog-1", base.Add(-time.Minute))}, map[string][]Scrape{
		"catalog-1": {
			{At: base, ServedTotal: 500, CPUSeconds: 5, Buckets: buckets(500)},
			{At: base.Add(2 * time.Second), ServedTotal: 700, CPUSeconds: 7, Buckets: buckets(700)},
		},
	}, nil)

	for i := 0; i < 2; i++ {
		if err := h.rec.Tick(context.Background()); err != nil {
			t.Fatalf("Tick() = %v", err)
		}
	}

	rows := h.sampleRows(t)
	if len(rows) != 2 {
		t.Fatalf("got %d sample rows, want 2: %+v", len(rows), rows)
	}

	first, second := rows[0], rows[1]
	if first.RequestCount != 500 || second.RequestCount != 700 {
		t.Fatalf("request counts = %v, %v, want the raw cumulative 500, 700", first.RequestCount, second.RequestCount)
	}
	if first.CPUSeconds != 5 || second.CPUSeconds != 7 {
		t.Fatalf("cpu seconds = %v, %v, want the raw cumulative 5, 7", first.CPUSeconds, second.CPUSeconds)
	}
	if first.SecondsSinceStart != 0 || second.SecondsSinceStart != 2 {
		t.Fatalf("seconds since start = %v, %v, want 0, 2", first.SecondsSinceStart, second.SecondsSinceStart)
	}
	// 200 requests and 2 CPU-seconds over 2s: 100 req/s at 1 core.
	if second.ServedRate != 100 || second.CPUCores != 1 || second.ServedRatePerCPU != 100 {
		t.Fatalf("derived = rate %v, cores %v, per-cpu %v; want 100, 1, 100", second.ServedRate, second.CPUCores, second.ServedRatePerCPU)
	}
	// The first tick has nothing to difference against, so it reports no
	// quantile rather than a fabricated one.
	if first.P95LatencyMs != -1 {
		t.Fatalf("first row p95 = %v, want -1 (no window to read yet)", first.P95LatencyMs)
	}
	if second.P95LatencyMs <= 0 {
		t.Fatalf("second row p95 = %v, want a positive derived value", second.P95LatencyMs)
	}
	for _, row := range rows {
		if len(row.Conditions) != 2 {
			t.Fatalf("row conditions = %v, want the operator's two declared names", row.Conditions)
		}
	}
}

// A pod that cannot be scraped is recorded as a gap and cannot become warm
// across it -- the row is still written, because a gap is evidence.
func TestRecorder_UnscrapablePodIsRecordedAsAGapAndNeverWarm(t *testing.T) {
	base := time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC)
	h := newHarness(t, []PodState{warmPod("catalog-1", base.Add(-time.Minute))}, map[string][]Scrape{
		"catalog-1": {{At: base, Err: errors.New("proxy: connection refused"), Buckets: buckets(0)}},
	}, nil)

	for i := 0; i < 3; i++ {
		if err := h.rec.Tick(context.Background()); err != nil {
			t.Fatalf("Tick() = %v", err)
		}
	}

	rows := h.sampleRows(t)
	if len(rows) == 0 {
		t.Fatal("no sample rows: a failed scrape must still be recorded")
	}
	for _, row := range rows {
		if !strings.Contains(row.Error, "connection refused") {
			t.Fatalf("row error = %q, want the scrape failure recorded", row.Error)
		}
		if row.Stage == warmup.StageWarm {
			t.Fatal("a pod was judged warm from a gap in its series")
		}
	}
	for _, row := range h.eventRows(t) {
		if row.Event == EventWarmed && row.Stage == warmup.StageWarm {
			t.Fatal("a warmed event was written for a pod that was never scraped")
		}
	}
}

// A pod still short of warm when the run ends is reported as such. That is a
// finding -- possibly the finding -- so the run still succeeds.
func TestRecorder_PodThatNeverWarmsIsRecordedAtExit(t *testing.T) {
	base := time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC)
	h := newHarness(t, []PodState{warmPod("catalog-1", base.Add(-time.Minute))}, map[string][]Scrape{
		// Slow and CPU-hungry: far outside both tolerances.
		"catalog-1": {
			{At: base, ServedTotal: 0, CPUSeconds: 0, Buckets: map[float64]float64{0.5: 0, math.Inf(1): 0}},
			{At: base.Add(time.Second), ServedTotal: 1, CPUSeconds: 1, Buckets: map[float64]float64{0.5: 1, math.Inf(1): 1}},
		},
	}, nil)

	// Two observations, so a verdict exists to be reported as evidence: a
	// pod's first readable tick has nothing to difference against.
	if err := h.rec.Tick(context.Background()); err != nil {
		t.Fatalf("Tick() = %v", err)
	}
	if err := h.rec.Run(context.Background(), 0); err != nil {
		t.Fatalf("Run() = %v, want nil: an un-warmed pod is a finding, not a failure", err)
	}

	var final EventRow
	for _, row := range h.eventRows(t) {
		if row.Event == EventNeverWarmed {
			final = row
		}
		// The exit row must not masquerade as a warm transition: a
		// consumer counting event=="warmed" && source=="measured" would
		// otherwise count this pod as warmed.
		if row.Event == EventWarmed && row.Source == SourceMeasured {
			t.Fatalf("pod that never warmed produced a measured %q row: %+v", EventWarmed, row)
		}
	}
	if final.Event != EventNeverWarmed {
		t.Fatalf("no %q row at exit: the run must say the pod never warmed", EventNeverWarmed)
	}
	if final.Stage != warmup.StageReadyWarming {
		t.Fatalf("final stage = %q, want %q", final.Stage, warmup.StageReadyWarming)
	}
	if !strings.Contains(final.Detail, "never measured warm") {
		t.Fatalf("final detail = %q, want it to say the pod was never measured warm", final.Detail)
	}
	// The headline finding carries its own evidence.
	if final.Authority == "" {
		t.Fatal("exit row carries no authority: a reader cannot see what the pod was judged against")
	}
	if final.RefServedRatePerCPU <= 0 {
		t.Fatalf("exit row reference rate = %v, want the figure the pod fell short of", final.RefServedRatePerCPU)
	}
}

// A pod never judged at all says so, rather than implying it was measured
// and fell short.
func TestRecorder_NeverJudgedPodSaysItWasNeverJudged(t *testing.T) {
	base := time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC)
	h := newHarness(t, []PodState{warmPod("catalog-1", base.Add(-time.Minute))}, map[string][]Scrape{
		"catalog-1": {{At: base, ServedTotal: 0, CPUSeconds: 0, Buckets: buckets(0)}},
	}, nil)

	// One tick only: nothing to difference against, so no verdict ever forms.
	if err := h.rec.Run(context.Background(), 0); err != nil {
		t.Fatalf("Run() = %v", err)
	}
	for _, row := range h.eventRows(t) {
		if row.Event != EventNeverWarmed {
			continue
		}
		if row.Authority != "" {
			t.Fatalf("exit row claims authority %q for a pod that was never judged", row.Authority)
		}
		if !strings.Contains(row.Detail, "never judged at all") {
			t.Fatalf("detail = %q, want it to say the pod was never judged", row.Detail)
		}
		return
	}
	t.Fatalf("no %q row", EventNeverWarmed)
}

// A pod that disappears mid-run is not a never-warmed finding: it gets its
// own event, because nobody was waiting on it by the end.
func TestRecorder_VanishedPodIsRecordedAsGoneNotNeverWarmed(t *testing.T) {
	base := time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC)
	pod := warmPod("catalog-1", base.Add(-time.Minute))
	h := newHarness(t, []PodState{pod}, map[string][]Scrape{
		"catalog-1": {{At: base, ServedTotal: 0, CPUSeconds: 0, Buckets: map[float64]float64{0.5: 0, math.Inf(1): 0}}},
	}, nil)

	if err := h.rec.Tick(context.Background()); err != nil {
		t.Fatalf("Tick() = %v", err)
	}
	// The pod is gone by the next observation (a scale-down).
	h.cluster.mu.Lock()
	h.cluster.pods = nil
	h.cluster.mu.Unlock()

	if err := h.rec.Run(context.Background(), 0); err != nil {
		t.Fatalf("Run() = %v", err)
	}

	var gone, never bool
	for _, row := range h.eventRows(t) {
		switch row.Event {
		case EventPodGone:
			gone = true
		case EventNeverWarmed:
			never = true
		}
	}
	if !gone {
		t.Fatalf("no %q row for a pod that disappeared mid-run", EventPodGone)
	}
	if never {
		t.Fatalf("a vanished pod was also reported as %q, manufacturing a finding", EventNeverWarmed)
	}
}

// Non-positive durations are rejected rather than panicking in NewTicker --
// the pitfall AGENTS.md names, which this project has shipped once already.
func TestRecorder_RejectsNonPositiveDurations(t *testing.T) {
	base := time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name   string
		mutate func(*Options)
		want   string
	}{
		{"zero interval", func(o *Options) { o.Interval = 0 }, "Interval"},
		{"negative interval", func(o *Options) { o.Interval = -time.Second }, "Interval"},
		{"zero window", func(o *Options) { o.Window = 0 }, "Window"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, []PodState{warmPod("catalog-1", base)}, map[string][]Scrape{}, tc.mutate)
			err := h.rec.Run(context.Background(), time.Second)
			if err == nil {
				t.Fatalf("Run() = nil, want an error naming %s", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Run() = %q, want it to name %s", err, tc.want)
			}
		})
	}
}

// An interrupt landing inside a tick must still produce the close-out:
// losing the never-warmed rows to a Ctrl-C would discard the run's
// conclusion.
func TestRecorder_CancellationDuringATickStillWritesTheCloseOut(t *testing.T) {
	base := time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC)
	h := newHarness(t, []PodState{warmPod("catalog-1", base.Add(-time.Minute))}, map[string][]Scrape{
		"catalog-1": {{At: base, ServedTotal: 0, CPUSeconds: 0, Buckets: map[float64]float64{0.5: 0, math.Inf(1): 0}}},
	}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	h.cluster.podsErr = func() error {
		cancel()
		return context.Canceled
	}
	defer cancel()

	if err := h.rec.Run(ctx, time.Hour); err != nil {
		t.Fatalf("Run() = %v, want nil: a cancellation mid-tick is a clean stop", err)
	}
	found := false
	for _, row := range h.eventRows(t) {
		if row.Event == EventNeverWarmed || row.Event == EventPodGone {
			found = true
		}
	}
	if !found {
		t.Fatal("no close-out row after a mid-tick cancellation")
	}
}

// --scale-to fires only after the pre-scale baseline is recorded: scaling
// first would lose the pod-creation events the run exists to measure.
func TestRecorder_ScaleHookRunsAfterTheBaselineTick(t *testing.T) {
	base := time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC)
	var samplesAtScale int
	h := newHarness(t, []PodState{warmPod("catalog-1", base.Add(-time.Minute))}, map[string][]Scrape{
		"catalog-1": {{At: base, ServedTotal: 10, CPUSeconds: 0.1, Buckets: buckets(10)}},
	}, nil)
	h.rec.opts.AfterFirstTick = func(context.Context) error {
		samplesAtScale = len(h.sampleRows(t))
		return nil
	}

	if err := h.rec.Run(context.Background(), 0); err != nil {
		t.Fatalf("Run() = %v", err)
	}
	if samplesAtScale != 1 {
		t.Fatalf("%d sample rows written before the scale fired, want exactly the 1 baseline tick", samplesAtScale)
	}
}

// A refused scale ends the run and surfaces the reason. In a real run that
// reason is the autoscaler-owned flag's 409 envelope (k8sclient's
// NewAutoscalerOwnedError, Story 8.8), reproduced verbatim below; the
// mechanism under test here is that the refusal is not swallowed.
func TestRecorder_RefusedScaleEndsTheRun(t *testing.T) {
	base := time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC)
	h := newHarness(t, []PodState{warmPod("catalog-1", base.Add(-time.Minute))}, map[string][]Scrape{
		"catalog-1": {{At: base, ServedTotal: 10, CPUSeconds: 0.1, Buckets: buckets(10)}},
	}, nil)
	refusal := errors.New(`scale refused: {"error":{"code":"autoscaler_owned","message":"scale: the autoscaler-owned flag is set"}}`)
	h.rec.opts.AfterFirstTick = func(context.Context) error { return refusal }

	err := h.rec.Run(context.Background(), time.Hour)
	if !errors.Is(err, refusal) {
		t.Fatalf("Run() = %v, want the refusal propagated", err)
	}
	if h.cluster.calls > 1 {
		t.Fatalf("%d scrapes after a refused scale, want the run to stop at the baseline tick", h.cluster.calls)
	}
}

// Run must return promptly when interrupted, and do it without racing the
// ticker it selects on alongside ctx.Done().
func TestRecorder_RunStopsOnContextCancellation(t *testing.T) {
	base := time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC)
	h := newHarness(t, []PodState{warmPod("catalog-1", base.Add(-time.Minute))}, map[string][]Scrape{
		"catalog-1": {{At: base, ServedTotal: 10, CPUSeconds: 0.1, Buckets: buckets(10)}},
	}, func(o *Options) { o.Interval = time.Millisecond })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- h.rec.Run(ctx, time.Hour) }()

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cancel()
		}()
	}
	wg.Wait()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() = %v, want nil on cancellation", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run() did not return within 5s of cancellation")
	}
}

// A real exposition body, so the three metric names and the summing across
// the route label are proven against the format the services actually
// serve rather than against hand-built structs.
func TestParseScrape_ReadsTheThreeMetricsAndSumsAcrossRoutes(t *testing.T) {
	body := `# HELP cloudbench_requests_served_total Total served.
# TYPE cloudbench_requests_served_total counter
cloudbench_requests_served_total{route="GET /catalog/{id}",service="catalog"} 120
cloudbench_requests_served_total{route="GET /catalog",service="catalog"} 30
# HELP process_cpu_seconds_total Total user and system CPU time spent in seconds.
# TYPE process_cpu_seconds_total counter
process_cpu_seconds_total 4.25
# HELP cloudbench_request_duration_seconds Observed request duration.
# TYPE cloudbench_request_duration_seconds histogram
cloudbench_request_duration_seconds_bucket{route="GET /catalog/{id}",service="catalog",le="0.005"} 100
cloudbench_request_duration_seconds_bucket{route="GET /catalog/{id}",service="catalog",le="0.01"} 120
cloudbench_request_duration_seconds_bucket{route="GET /catalog/{id}",service="catalog",le="+Inf"} 120
cloudbench_request_duration_seconds_sum{route="GET /catalog/{id}",service="catalog"} 0.5
cloudbench_request_duration_seconds_count{route="GET /catalog/{id}",service="catalog"} 120
cloudbench_request_duration_seconds_bucket{route="GET /catalog",service="catalog",le="0.005"} 30
cloudbench_request_duration_seconds_bucket{route="GET /catalog",service="catalog",le="0.01"} 30
cloudbench_request_duration_seconds_bucket{route="GET /catalog",service="catalog",le="+Inf"} 30
cloudbench_request_duration_seconds_sum{route="GET /catalog",service="catalog"} 0.1
cloudbench_request_duration_seconds_count{route="GET /catalog",service="catalog"} 30
`
	got, err := parseScrape([]byte(body))
	if err != nil {
		t.Fatalf("parseScrape() = %v", err)
	}
	if got.ServedTotal != 150 {
		t.Fatalf("ServedTotal = %v, want 150 summed across both routes", got.ServedTotal)
	}
	if got.CPUSeconds != 4.25 {
		t.Fatalf("CPUSeconds = %v, want 4.25", got.CPUSeconds)
	}
	if got.Buckets[0.005] != 130 || got.Buckets[0.01] != 150 {
		t.Fatalf("buckets = %v, want le=0.005 at 130 and le=0.01 at 150 summed across routes", got.Buckets)
	}
}

// A body that is not a CloudBench service's is rejected by name, rather
// than silently recorded as a pod that served nothing.
func TestParseScrape_RejectsABodyWithoutTheServedCounter(t *testing.T) {
	_, err := parseScrape([]byte("# TYPE other_metric counter\nother_metric 1\n"))
	if err == nil || !strings.Contains(err.Error(), "cloudbench_requests_served_total") {
		t.Fatalf("parseScrape() = %v, want an error naming the absent counter", err)
	}
}

func TestQuantileFromBucketDeltas(t *testing.T) {
	tests := []struct {
		name           string
		earlier, later map[float64]float64
		want           float64
		wantUnobserved bool
	}{
		{
			name:           "window with no observations reports none",
			earlier:        map[float64]float64{0.01: 50, math.Inf(1): 50},
			later:          map[float64]float64{0.01: 50, math.Inf(1): 50},
			wantUnobserved: true,
		},
		{
			name:           "empty histogram reports none",
			earlier:        map[float64]float64{},
			later:          map[float64]float64{},
			wantUnobserved: true,
		},
		{
			// 1000 fast requests in the pod's history, then 100 landing in
			// the (5ms, 10ms] bucket during the window. Reading the window
			// gives ~10ms; reading lifetime counts would give ~5ms, which
			// is the error this interpolation exists to avoid. 9.75 is what
			// histogram_quantile itself returns: rank 95 of 100 interpolated
			// across that bucket is 5ms + 5ms*0.95.
			name:    "the window's own distribution, not the pod's history",
			earlier: map[float64]float64{0.005: 1000, 0.01: 1000, math.Inf(1): 1000},
			later:   map[float64]float64{0.005: 1000, 0.01: 1100, math.Inf(1): 1100},
			want:    9.75,
		},
		{
			name:    "interpolates inside the crossing bucket",
			earlier: map[float64]float64{0.005: 0, 0.01: 0, math.Inf(1): 0},
			later:   map[float64]float64{0.005: 50, 0.01: 100, math.Inf(1): 100},
			want:    9.5,
		},
		{
			// Story 10.1 (spec-calibration-records). THE SAME underlying
			// latency read through the OLD default boundaries, whose floor
			// was 5ms. On the live cluster at the ratified 200 req/s
			// reference load, catalog's mean was 0.1294ms and every one of
			// its 12,199 observations sat in this first bucket -- so the
			// quantile is an interpolation across (0, 5ms] and returns
			// 0 + 5ms*0.95 regardless of what the service actually did.
			// This case pins the ARTIFACT, so the pair below demonstrates
			// what the resolution change bought rather than asserting the
			// new reading in isolation.
			name:    "a sub-millisecond distribution read through the old 5ms floor is an artifact",
			earlier: map[float64]float64{0.005: 0, 0.01: 0, 0.025: 0, math.Inf(1): 0},
			later:   map[float64]float64{0.005: 1000, 0.01: 1000, 0.025: 1000, math.Inf(1): 1000},
			want:    4.75,
		},
		{
			// The same 1000 sub-millisecond requests, read through the
			// boundaries metricsmw now carries. 950 of them (the p95 rank)
			// fall at or below 0.25ms, so the walk crosses in the
			// (0.1ms, 0.25ms] bucket and resolves to 0.25ms -- NINETEEN
			// times lower than the 4.75ms the same distribution reported
			// above. That gap is the defect AD-29 step 2 was blocked on:
			// AD-25 derives the SLO threshold from this histogram's normal
			// range, and the old floor sat above the entire distribution.
			//
			// quantileFromBucketDeltas itself is unchanged and boundary
			// AGNOSTIC -- it sorts whatever upper bounds the exposition
			// carries. This pair is what proves that, by feeding it both
			// boundary sets and showing only the input moved.
			name:    "the same distribution read through the new sub-millisecond boundaries resolves",
			earlier: map[float64]float64{0.00005: 0, 0.0001: 0, 0.00025: 0, 0.0005: 0, 0.005: 0, math.Inf(1): 0},
			later:   map[float64]float64{0.00005: 0, 0.0001: 300, 0.00025: 950, 0.0005: 1000, 0.005: 1000, math.Inf(1): 1000},
			want:    0.25,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := quantileFromBucketDeltas(tc.earlier, tc.later, 0.95)
			if tc.wantUnobserved {
				if got != -1 {
					t.Fatalf("quantile = %v, want -1 for a window with no observations", got)
				}
				return
			}
			if math.Abs(got-tc.want) > 0.001 {
				t.Fatalf("quantile = %v, want %v", got, tc.want)
			}
		})
	}
}

// Deriving p95 from the window rather than from the pod's whole life is
// what stops a pod's warm history dragging its cold present toward warm.
func TestRecorder_QuantileReadsTheWindowNotThePodsWholeLife(t *testing.T) {
	base := time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC)
	fast := map[float64]float64{0.005: 1000, 0.5: 1000, math.Inf(1): 1000}
	slow := map[float64]float64{0.005: 1000, 0.5: 1100, math.Inf(1): 1100}
	h := newHarness(t, []PodState{warmPod("catalog-1", base.Add(-time.Minute))}, map[string][]Scrape{
		"catalog-1": {
			{At: base, ServedTotal: 1000, CPUSeconds: 1, Buckets: fast},
			{At: base.Add(time.Second), ServedTotal: 1100, CPUSeconds: 2, Buckets: slow},
		},
	}, nil)

	for i := 0; i < 2; i++ {
		if err := h.rec.Tick(context.Background()); err != nil {
			t.Fatalf("Tick() = %v", err)
		}
	}

	rows := h.sampleRows(t)
	last := rows[len(rows)-1]
	// Every observation in the window landed in the 500ms bucket, so the
	// p95 is ~500ms even though the pod's lifetime counts are dominated by
	// 1000 fast requests.
	if last.P95LatencyMs < 400 {
		t.Fatalf("p95 = %vms, want ~500ms from the window's own 100 slow requests", last.P95LatencyMs)
	}
	if last.Stage == warmup.StageWarm {
		t.Fatalf("a pod serving at ~500ms p95 was judged warm against a 20ms baseline")
	}
}

// A scale-out: one warm pod already serving, a second pod appearing cold.
func TestRecorder_RecordsAScaleOutsNewPodSeparately(t *testing.T) {
	base := time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC)
	old := warmPod("catalog-1", base.Add(-5*time.Minute))
	fresh := warmPod("catalog-2", base.Add(-2*time.Second))
	slow := map[float64]float64{0.005: 0, 0.5: 0, math.Inf(1): 0}
	slower := map[float64]float64{0.005: 0, 0.5: 20, math.Inf(1): 20}

	h := newHarness(t, []PodState{old, fresh}, map[string][]Scrape{
		"catalog-1": {
			{At: base, ServedTotal: 5000, CPUSeconds: 50, Buckets: buckets(5000)},
			{At: base.Add(time.Second), ServedTotal: 5100, CPUSeconds: 51, Buckets: buckets(5100)},
		},
		"catalog-2": {
			{At: base, ServedTotal: 0, CPUSeconds: 0, Buckets: slow},
			{At: base.Add(time.Second), ServedTotal: 20, CPUSeconds: 1, Buckets: slower},
		},
	}, nil)

	for i := 0; i < 2; i++ {
		if err := h.rec.Tick(context.Background()); err != nil {
			t.Fatalf("Tick() = %v", err)
		}
	}

	stages := map[string]string{}
	for _, row := range h.sampleRows(t) {
		stages[row.Pod] = row.Stage
	}
	if stages["catalog-1"] != warmup.StageWarm {
		t.Fatalf("established pod stage = %q, want %q", stages["catalog-1"], warmup.StageWarm)
	}
	if stages["catalog-2"] != warmup.StageReadyWarming {
		t.Fatalf("fresh pod stage = %q, want %q", stages["catalog-2"], warmup.StageReadyWarming)
	}

	// Both pods' event timelines are present and attributed.
	byPod := map[string]int{}
	for _, row := range h.eventRows(t) {
		byPod[row.Pod]++
	}
	if byPod["catalog-1"] == 0 || byPod["catalog-2"] == 0 {
		t.Fatalf("event rows per pod = %v, want both pods' timelines", byPod)
	}
}

// Every row is flushed as it is written, so an interrupted run leaves a
// file that parses to its last complete line.
func TestWriter_FlushesEachRowAsOneJSONLine(t *testing.T) {
	events, samples := &bytes.Buffer{}, &bytes.Buffer{}
	w := NewWriter(events, samples)
	for i := 0; i < 3; i++ {
		if err := w.WriteEvent(EventRow{Pod: fmt.Sprintf("pod-%d", i), Event: EventCreated}); err != nil {
			t.Fatalf("WriteEvent() = %v", err)
		}
		if err := w.WriteSample(SampleRow{Pod: fmt.Sprintf("pod-%d", i)}); err != nil {
			t.Fatalf("WriteSample() = %v", err)
		}
		if got := strings.Count(strings.TrimSpace(events.String()), "\n"); got != i {
			t.Fatalf("after %d events the buffer holds %d newlines, want %d -- rows must not be buffered", i+1, got, i)
		}
	}
}

// The dial's declared `warm` is recorded beside the measured verdict, never
// instead of it: AD-24 makes measurement the sole authority, and the whole
// value of the declared marker is that it can be compared against what was
// actually measured.
func TestRecorder_RecordsTheDialsDeclaredMarkerBesideTheMeasuredOne(t *testing.T) {
	base := time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC)
	declaredAt := base.Add(-30 * time.Second).Format(time.RFC3339)
	h := newHarness(t, []PodState{warmPod("catalog-1", base.Add(-time.Minute))}, map[string][]Scrape{
		"catalog-1": {
			{At: base, ServedTotal: 0, CPUSeconds: 0, Buckets: buckets(0)},
			{At: base.Add(time.Second), ServedTotal: 100, CPUSeconds: 1, Buckets: buckets(100)},
		},
	}, nil)
	h.cluster.logs = map[string]string{
		"catalog-1": `2026/10/27 08:59:00 catalog listening on :8080
{"ts":"` + declaredAt + `","service":"catalog","pod":"catalog-1","stage":"warm","source":"declared","capacity_factor":{"cpu":1},"detail":"every configured ramp has reached capacity 1"}
`,
	}

	if err := h.rec.Tick(context.Background()); err != nil {
		t.Fatalf("Tick() = %v", err)
	}
	if err := h.rec.Run(context.Background(), 0); err != nil {
		t.Fatalf("Run() = %v", err)
	}

	var measured, declared *EventRow
	for i, row := range h.eventRows(t) {
		if row.Event != EventWarmed {
			continue
		}
		switch row.Source {
		case SourceMeasured:
			measured = &h.eventRows(t)[i]
		case warmup.SourceDeclared:
			declared = &h.eventRows(t)[i]
		}
	}
	if measured == nil {
		t.Fatal("no measured warmed row: the measurement is the authority and must be present")
	}
	if declared == nil {
		t.Fatal("no declared warmed row: the dial's own marker must be recorded beside the measurement")
	}
	if declared.Stage != warmup.StageWarm {
		t.Fatalf("declared stage = %q, want %q", declared.Stage, warmup.StageWarm)
	}
	if declared.TS != declaredAt {
		t.Fatalf("declared ts = %q, want the dial's own %q, not the moment it was read", declared.TS, declaredAt)
	}
	if measured.Source == declared.Source {
		t.Fatal("the two rows are indistinguishable by source")
	}
	// The declared marker must not be what decides the pod's stage.
	if measured.Authority == "" {
		t.Fatal("the measured row carries no authority: it must say what it was judged against")
	}
}

// With the dial off a pod writes no stage lines, and a log read that fails
// is not a run failure -- the measurement stands on its own.
func TestRecorder_DeclaredMarkersAreOptional(t *testing.T) {
	base := time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name  string
		setup func(*fakeCluster)
	}{
		{"dial off, no lines", func(f *fakeCluster) { f.logs = map[string]string{"catalog-1": "2026/10/27 catalog listening\n"} }},
		{"logs unreadable", func(f *fakeCluster) { f.logErr = errors.New("forbidden: pods/log") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, []PodState{warmPod("catalog-1", base.Add(-time.Minute))}, map[string][]Scrape{
				"catalog-1": {{At: base, ServedTotal: 10, CPUSeconds: 0.1, Buckets: buckets(10)}},
			}, nil)
			tc.setup(h.cluster)

			if err := h.rec.Run(context.Background(), 0); err != nil {
				t.Fatalf("Run() = %v, want nil: declared markers are optional", err)
			}
			for _, row := range h.eventRows(t) {
				if row.Source == warmup.SourceDeclared {
					t.Fatalf("got a declared row %+v, want none", row)
				}
			}
		})
	}
}

// The dial writes RFC3339 with nanoseconds ("2026-10-27T02:56:23.11673098Z"
// -- confirmed against a live pod), not whole seconds. An earlier version of
// these tests only used whole-second fixtures, so the fractional form went
// unexercised until a live run showed it.
func TestDeclaredAt_ParsesTheNanosecondFormTheDialActuallyWrites(t *testing.T) {
	tests := []struct {
		ts   string
		want bool
	}{
		{"2026-10-27T02:56:23.11673098Z", true},
		{"2026-10-27T02:56:23Z", true},
		{"2026-10-27T02:56:23.5+05:30", true},
		{"", false},
		{"2026/10/27 02:56:23", false},
	}
	for _, tc := range tests {
		got, ok := declaredAt(DeclaredLine{TS: tc.ts})
		if ok != tc.want {
			t.Fatalf("declaredAt(%q) ok = %v, want %v", tc.ts, ok, tc.want)
		}
		if tc.want && got.IsZero() {
			t.Fatalf("declaredAt(%q) returned a zero time", tc.ts)
		}
	}
}

// A run-relative position is computed from the dial's own nanosecond
// timestamp, so a declared marker can be placed on the same axis as the
// measured verdicts.
func TestRecorder_PlacesANanosecondDeclaredMarkerOnTheRunClock(t *testing.T) {
	base := time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC)
	h := newHarness(t, []PodState{warmPod("catalog-1", base.Add(-time.Minute))}, map[string][]Scrape{
		"catalog-1": {{At: base, ServedTotal: 10, CPUSeconds: 0.1, Buckets: buckets(10)}},
	}, nil)
	h.cluster.logs = map[string]string{
		"catalog-1": `{"ts":"2026-10-27T09:00:30.11673098Z","service":"catalog","pod":"catalog-1","stage":"warm","source":"declared","capacity_factor":{"cpu":1}}` + "\n",
	}

	if err := h.rec.Run(context.Background(), 0); err != nil {
		t.Fatalf("Run() = %v", err)
	}

	for _, row := range h.eventRows(t) {
		if row.Source != warmup.SourceDeclared {
			continue
		}
		if math.Abs(row.SecondsSinceStart-30.117) > 0.01 {
			t.Fatalf("declared marker at t=%v, want ~30.117s from the run's start", row.SecondsSinceStart)
		}
		return
	}
	t.Fatal("no declared row recorded")
}

func TestParseDeclaredLines_SkipsEverythingThatIsNotAStageLine(t *testing.T) {
	raw := []byte(`2026/10/27 08:59:00 catalog listening on :8080
{"not":"a stage line"}
{broken json
{"ts":"2026-10-27T08:59:30Z","service":"catalog","pod":"catalog-1","stage":"ready-warming","source":"declared","capacity_factor":{"cpu":0.25}}
plain text
{"ts":"2026-10-27T09:00:00Z","service":"catalog","pod":"catalog-1","stage":"warm","source":"declared","capacity_factor":{"cpu":1}}
`)
	lines := parseDeclaredLines(raw)
	if len(lines) != 2 {
		t.Fatalf("got %d stage lines, want 2: %+v", len(lines), lines)
	}
	if lines[0].Stage != warmup.StageReadyWarming || lines[1].Stage != warmup.StageWarm {
		t.Fatalf("stages = %q, %q; want %q, %q", lines[0].Stage, lines[1].Stage, warmup.StageReadyWarming, warmup.StageWarm)
	}
	if lines[1].Capacity["cpu"] != 1 {
		t.Fatalf("capacity_factor = %v, want the dial's own cpu factor", lines[1].Capacity)
	}
	if lines[0].Source != warmup.SourceDeclared {
		t.Fatalf("source = %q, want %q", lines[0].Source, warmup.SourceDeclared)
	}
}

// A container restart resets every counter, so a window straddling one has
// no rate to report. Writing the negative difference would put impossible
// figures into the artifact an offline reader trusts.
func TestRecorder_CounterResetIsTreatedAsAGapNotANegativeRate(t *testing.T) {
	base := time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC)
	h := newHarness(t, []PodState{warmPod("catalog-1", base.Add(-time.Minute))}, map[string][]Scrape{
		"catalog-1": {
			{At: base, ServedTotal: 5000, CPUSeconds: 50, Buckets: buckets(5000)},
			// Restart: every counter back to near zero.
			{At: base.Add(time.Second), ServedTotal: 7, CPUSeconds: 0.1, Buckets: buckets(7)},
		},
	}, nil)

	for i := 0; i < 2; i++ {
		if err := h.rec.Tick(context.Background()); err != nil {
			t.Fatalf("Tick() = %v", err)
		}
	}

	for _, row := range h.sampleRows(t) {
		if row.ServedRate < -1 || row.CPUCores < -1 || row.ServedRatePerCPU < -1 {
			t.Fatalf("row carries an impossible figure across a counter reset: %+v", row)
		}
		if row.ServedRate > 0 || row.CPUCores > 0 {
			t.Fatalf("row reports a rate across a counter reset: %+v", row)
		}
		// The raw counters are still recorded as read.
		if row.RequestCount <= 0 {
			t.Fatalf("raw counter not recorded: %+v", row)
		}
	}
}

// A pod's /metrics missing the process CPU counter must fail loudly, not
// parse as "zero CPU" and leave every pod permanently ready-warming.
func TestParseScrape_RequiresAllThreeMetrics(t *testing.T) {
	full := map[string]string{
		"cloudbench_requests_served_total": "# TYPE cloudbench_requests_served_total counter\ncloudbench_requests_served_total{service=\"catalog\"} 10\n",
		"process_cpu_seconds_total":        "# TYPE process_cpu_seconds_total counter\nprocess_cpu_seconds_total 1.5\n",
		"cloudbench_request_duration_seconds": "# TYPE cloudbench_request_duration_seconds histogram\n" +
			"cloudbench_request_duration_seconds_bucket{service=\"catalog\",le=\"0.01\"} 10\n" +
			"cloudbench_request_duration_seconds_bucket{service=\"catalog\",le=\"+Inf\"} 10\n" +
			"cloudbench_request_duration_seconds_sum{service=\"catalog\"} 0.05\n" +
			"cloudbench_request_duration_seconds_count{service=\"catalog\"} 10\n",
	}

	// All three present: parses.
	var all string
	for _, body := range full {
		all += body
	}
	if _, err := parseScrape([]byte(all)); err != nil {
		t.Fatalf("parseScrape() with all three = %v", err)
	}

	// Each one missing in turn: rejected by name.
	for omitted := range full {
		var body string
		for name, text := range full {
			if name != omitted {
				body += text
			}
		}
		_, err := parseScrape([]byte(body))
		if err == nil {
			t.Fatalf("parseScrape() without %q = nil, want an error naming it", omitted)
		}
		if !strings.Contains(err.Error(), omitted) {
			t.Fatalf("parseScrape() without %q = %q, want it to name the absent metric", omitted, err)
		}
	}
}

// The container holding the metrics port is resolved, so a log read works
// on a pod with a sidecar.
func TestMetricsEndpoint_ResolvesPortAndContainer(t *testing.T) {
	pod := &corev1.Pod{
		Spec: corev1.PodSpec{Containers: []corev1.Container{
			{Name: "sidecar", Ports: []corev1.ContainerPort{{Name: "admin", ContainerPort: 9090}}},
			{Name: "catalog", Ports: []corev1.ContainerPort{{Name: "http", ContainerPort: 8080}}},
		}},
	}
	port, container := metricsEndpoint(pod)
	if port != "8080" || container != "catalog" {
		t.Fatalf("metricsEndpoint() = %q, %q; want \"8080\", \"catalog\"", port, container)
	}

	none, noContainer := metricsEndpoint(&corev1.Pod{})
	if none != "" || noContainer != "" {
		t.Fatalf("metricsEndpoint() on a pod with no named port = %q, %q; want empty", none, noContainer)
	}
}

// The real --scale-to hook, exercised through the interface rather than
// re-implemented by each test: it scales the named service once, after the
// baseline tick, and surfaces a refusal as a run-ending error.
func TestScaleHook_ScalesTheNamedServiceOnceAfterTheBaseline(t *testing.T) {
	base := time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC)
	h := newHarness(t, []PodState{warmPod("catalog-1", base.Add(-time.Minute))}, map[string][]Scrape{
		"catalog-1": {{At: base, ServedTotal: 10, CPUSeconds: 0.1, Buckets: buckets(10)}},
	}, nil)
	h.rec.opts.AfterFirstTick = ScaleHook(h.cluster, "catalog", 3)

	if err := h.rec.Run(context.Background(), 0); err != nil {
		t.Fatalf("Run() = %v", err)
	}

	h.cluster.mu.Lock()
	defer h.cluster.mu.Unlock()
	if len(h.cluster.scaledTo) != 1 || h.cluster.scaledTo[0] != 3 {
		t.Fatalf("scale calls = %v, want exactly one to 3", h.cluster.scaledTo)
	}
	if h.cluster.scaledService != "catalog" {
		t.Fatalf("scaled service = %q, want %q", h.cluster.scaledService, "catalog")
	}
}

func TestScaleHook_SurfacesARefusalNamingTheReplicaCount(t *testing.T) {
	base := time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC)
	h := newHarness(t, []PodState{warmPod("catalog-1", base.Add(-time.Minute))}, map[string][]Scrape{
		"catalog-1": {{At: base, ServedTotal: 10, CPUSeconds: 0.1, Buckets: buckets(10)}},
	}, nil)
	h.cluster.scaleErr = errors.New(`{"error":{"code":"autoscaler_owned","message":"scale: the autoscaler-owned flag is set"}}`)
	h.rec.opts.AfterFirstTick = ScaleHook(h.cluster, "catalog", 2)

	err := h.rec.Run(context.Background(), time.Hour)
	if err == nil {
		t.Fatal("Run() = nil, want the refusal to end the run")
	}
	if !strings.Contains(err.Error(), "--scale-to 2") || !strings.Contains(err.Error(), "autoscaler_owned") {
		t.Fatalf("Run() = %q, want it to name both the flag value and the refusal", err)
	}
}

// scrapePair programmes a pod whose rate-per-CPU is exactly ratePerCPU:
// the derived figure is the served delta over the CPU delta, so a CPU delta
// of one second makes the served delta the rate itself.
func scrapePair(base time.Time, ratePerCPU float64) []Scrape {
	return []Scrape{
		{At: base, ServedTotal: 5000, CPUSeconds: 50, Buckets: buckets(5000)},
		{At: base.Add(time.Second), ServedTotal: 5000 + ratePerCPU, CPUSeconds: 51, Buckets: buckets(5000 + ratePerCPU)},
	}
}

// Finding 7 end to end. The fixture baseline wants 50 rate-per-CPU (40
// after the 0.2 epsilon); pods sharing the offered rate read 30-32, which
// is how a warm pod reads against a baseline measured on one pod carrying
// the whole rate. Seeding makes those pods the reference, so the newcomer
// is judged under the median against pods at its own per-pod load.
func TestRecorder_SeedingMakesThePreWindowPodsTheReference(t *testing.T) {
	base := time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC)
	h := newHarness(t,
		[]PodState{
			warmPod("catalog-1", base.Add(-5*time.Minute)),
			warmPod("catalog-2", base.Add(-5*time.Minute)),
			warmPod("catalog-3", base.Add(-2*time.Second)),
		},
		map[string][]Scrape{
			"catalog-1": scrapePair(base, 30),
			"catalog-2": scrapePair(base, 32),
			"catalog-3": scrapePair(base, 31),
		},
		func(o *Options) { o.SeedPreWindowWarm = true })

	for i := 0; i < 2; i++ {
		if err := h.rec.Tick(context.Background()); err != nil {
			t.Fatalf("Tick() = %v", err)
		}
	}

	byPodEvent := map[string]EventRow{}
	for _, row := range h.eventRows(t) {
		if row.Event == EventWarmed || row.Event == EventWarmAtStart {
			byPodEvent[row.Pod] = row
		}
	}

	// The two pods that predate the run: assumed, not measured, and
	// carrying no reference figures because nothing was compared.
	for _, pod := range []string{"catalog-1", "catalog-2"} {
		row, ok := byPodEvent[pod]
		if !ok {
			t.Fatalf("%s: no warm event, want %q", pod, EventWarmAtStart)
		}
		if row.Event != EventWarmAtStart {
			t.Fatalf("%s: event = %q, want %q -- a reference pod is not an observed warming transition", pod, row.Event, EventWarmAtStart)
		}
		if row.Source != SourceAssumedPreWindow {
			t.Fatalf("%s: source = %q, want %q", pod, row.Source, SourceAssumedPreWindow)
		}
		if row.Authority != "" {
			t.Fatalf("%s: authority = %q, want empty -- nothing was judged", pod, row.Authority)
		}
	}

	// The newcomer: measured, and against the seeded pods' median (31)
	// rather than the baseline's 50.
	fresh, ok := byPodEvent["catalog-3"]
	if !ok {
		t.Fatal("catalog-3: no warm event, want a measured one")
	}
	if fresh.Event != EventWarmed || fresh.Source != SourceMeasured {
		t.Fatalf("catalog-3: event/source = %q/%q, want %q/%q", fresh.Event, fresh.Source, EventWarmed, SourceMeasured)
	}
	if fresh.Authority != warmjudge.AuthorityMedian {
		t.Fatalf("catalog-3: authority = %q, want %q -- this is the whole point of seeding", fresh.Authority, warmjudge.AuthorityMedian)
	}
	if fresh.RefServedRatePerCPU != 31 {
		t.Fatalf("catalog-3: reference rate-per-CPU = %v, want the seeded pods' median 31", fresh.RefServedRatePerCPU)
	}
}

// The same run with seeding off, which is the default: nothing latches, so
// the median is never reached and the run would report a gap measured
// against a bar no pod at this load can hold. Pins the old behaviour so the
// flag cannot change it by accident.
func TestRecorder_WithoutSeedingSharedLoadPodsNeverLatch(t *testing.T) {
	base := time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC)
	h := newHarness(t,
		[]PodState{
			warmPod("catalog-1", base.Add(-5*time.Minute)),
			warmPod("catalog-2", base.Add(-5*time.Minute)),
			warmPod("catalog-3", base.Add(-2*time.Second)),
		},
		map[string][]Scrape{
			"catalog-1": scrapePair(base, 30),
			"catalog-2": scrapePair(base, 32),
			"catalog-3": scrapePair(base, 31),
		}, nil)

	for i := 0; i < 2; i++ {
		if err := h.rec.Tick(context.Background()); err != nil {
			t.Fatalf("Tick() = %v", err)
		}
	}

	for _, row := range h.eventRows(t) {
		if row.Event == EventWarmed || row.Event == EventWarmAtStart {
			t.Fatalf("unseeded run emitted %q for %s, want no warm event at all", row.Event, row.Pod)
		}
	}
	for _, row := range h.sampleRows(t) {
		if row.Stage == warmup.StageWarm {
			t.Fatalf("unseeded run judged %s warm, want %q", row.Pod, warmup.StageReadyWarming)
		}
	}
}

// A seeded reference pod is warm for the run's whole duration, so the
// close-out must not report it as never-warmed. The first live 2 -> 3 run
// did exactly that: both reference pods wrote warm-at-start at +1s and
// never-warmed at +180s, two contradictory rows about the same pod.
func TestRecorder_SeededPodIsNotReportedNeverWarmedAtExit(t *testing.T) {
	base := time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC)
	h := newHarness(t,
		[]PodState{
			warmPod("catalog-1", base.Add(-5*time.Minute)),
			warmPod("catalog-2", base.Add(-5*time.Minute)),
		},
		map[string][]Scrape{
			"catalog-1": scrapePair(base, 30),
			"catalog-2": scrapePair(base, 32),
		},
		func(o *Options) { o.SeedPreWindowWarm = true })

	for i := 0; i < 2; i++ {
		if err := h.rec.Tick(context.Background()); err != nil {
			t.Fatalf("Tick() = %v", err)
		}
	}
	if err := h.rec.finish(); err != nil {
		t.Fatalf("finish() = %v", err)
	}

	seen := map[string][]string{}
	for _, row := range h.eventRows(t) {
		seen[row.Pod] = append(seen[row.Pod], row.Event)
	}
	for _, pod := range []string{"catalog-1", "catalog-2"} {
		for _, event := range seen[pod] {
			if event == EventNeverWarmed {
				t.Fatalf("%s: close-out wrote %q for a pod that wrote %q, events = %v", pod, EventNeverWarmed, EventWarmAtStart, seen[pod])
			}
		}
	}
}

// `warm` is dated to the first round of the sustained streak. Without this
// every gap carries the sustained duration as a constant offset, which
// would make a runtime that warms in seconds read like one that takes half
// a minute -- the distinction the whole story exists to measure.
func TestRecorder_WarmIsDatedToTheFirstRoundOfTheStreak(t *testing.T) {
	base := time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC)
	// Four pods' worth of scrapes is unnecessary: one pod, judged against
	// the baseline, latching after 3 sustained rounds.
	h := newHarness(t, []PodState{warmPod("catalog-1", base.Add(-time.Minute))},
		map[string][]Scrape{"catalog-1": {
			{At: base, ServedTotal: 1000, CPUSeconds: 10, Buckets: buckets(1000)},
			{At: base.Add(1 * time.Second), ServedTotal: 1100, CPUSeconds: 11, Buckets: buckets(1100)},
			{At: base.Add(2 * time.Second), ServedTotal: 1200, CPUSeconds: 12, Buckets: buckets(1200)},
			{At: base.Add(3 * time.Second), ServedTotal: 1300, CPUSeconds: 13, Buckets: buckets(1300)},
			{At: base.Add(4 * time.Second), ServedTotal: 1400, CPUSeconds: 14, Buckets: buckets(1400)},
		}}, nil)
	h.rec.judge = warmjudge.New(thresholds(t), 3)

	// Advance the clock with the scrapes so the back-dating has something
	// to subtract from.
	for i := 0; i < 5; i++ {
		h.now = base.Add(time.Duration(i) * time.Second)
		if err := h.rec.Tick(context.Background()); err != nil {
			t.Fatalf("Tick() = %v", err)
		}
	}

	var warmed *EventRow
	for i, row := range h.eventRows(t) {
		if row.Event == EventWarmed {
			warmed = &h.eventRows(t)[i]
		}
	}
	if warmed == nil {
		t.Fatal("no warmed event after 3 sustained qualifying rounds")
	}
	// Rate-per-CPU is 100 against the fixture baseline's 50, so the pod
	// qualifies from its first derivable tick (t=1s) and latches on the
	// third (t=3s). Dated to the first: +1s, not +3s.
	if warmed.SecondsSinceStart != 1 {
		t.Fatalf("warmed at +%.2fs, want +1.00s -- the first round of the streak, not the round that confirmed it", warmed.SecondsSinceStart)
	}
	if !strings.Contains(warmed.Detail, "held for 3 consecutive rounds") {
		t.Fatalf("detail = %q, want it to state the sustained confirmation", warmed.Detail)
	}
	if !strings.Contains(warmed.Detail, "confirmed at +3.00s") {
		t.Fatalf("detail = %q, want it to state when the streak completed", warmed.Detail)
	}
}

// The scale is held until the pods already present have a full window
// behind them. Without the hold, a 60s window still hands the newcomer a
// one-tick reference during exactly the period it is warming, so the
// window the artifact was measured at is not the window the run applies.
func TestRecorder_ScaleIsHeldUntilTheReferenceHasAFullWindow(t *testing.T) {
	base := time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC)
	var scaledAt time.Duration
	fired := false
	scrapes := []Scrape{}
	for i := 0; i <= 12; i++ {
		scrapes = append(scrapes, Scrape{
			At:          base.Add(time.Duration(i) * time.Second),
			ServedTotal: float64(1000 + 100*i),
			CPUSeconds:  float64(10 + i),
			Buckets:     buckets(float64(1000 + 100*i)),
		})
	}
	h := newHarness(t, []PodState{warmPod("catalog-1", base.Add(-time.Minute))},
		map[string][]Scrape{"catalog-1": scrapes},
		func(o *Options) {
			o.ScaleAfter = 10 * time.Second
			// Run paces its loop on a real time.NewTicker with no seam to
			// inject, so Interval here is the REAL cadence that keeps this
			// test in milliseconds. The measured time every assertion below
			// is in comes from the virtual clock instead.
			o.Interval = time.Millisecond
		})
	// One virtual second per observation, advanced through the cluster seam
	// Tick enters before it reads the clock. This test used to step Tick by
	// hand and re-implement the firing condition beside it, which meant
	// Run's own gate never executed with a non-zero ScaleAfter -- the gate
	// every citable scale-out figure in the epic depends on.
	fires := 0
	ticks := 0
	h.cluster.onPods = func() {
		if ticks > 0 {
			h.now = h.now.Add(time.Second)
		}
		ticks++
	}
	h.rec.opts.AfterFirstTick = func(context.Context) error {
		scaledAt = h.now.Sub(base)
		fired = true
		fires++
		return nil
	}

	if err := h.rec.Run(context.Background(), 15*time.Second); err != nil {
		t.Fatalf("Run() = %v", err)
	}

	if !fired {
		t.Fatal("the scale never fired")
	}
	if scaledAt != 10*time.Second {
		t.Fatalf("scale fired at +%s, want exactly +10s (the configured ScaleAfter)", scaledAt)
	}
	// The `scaled` latch is half the gate: a run that scaled on every tick
	// past ScaleAfter would satisfy the assertion above.
	if fires != 1 {
		t.Fatalf("the scale fired %d times, want exactly once", fires)
	}
	if ticks < 11 {
		t.Fatalf("Run observed %d ticks, too few for the gate to have been reached at all", ticks)
	}
}

// -- LastRound (Story 8.9's seam) --

// LastRound exposes the round the recorder already paid for -- pods, rows
// and verdicts -- so CAP-4's episode reset can read per-pod stage, served
// rate and last verdict without listing pods or scraping a second time.
// A second sampler there would be a second definition of the measurement
// the judgement reads.
func TestRecorder_LastRoundCarriesPodsRowsAndVerdicts(t *testing.T) {
	base := time.Date(2026, 10, 30, 9, 0, 0, 0, time.UTC)
	pod := warmPod("catalog-1", base.Add(-time.Minute))
	h := newHarness(t, []PodState{pod}, map[string][]Scrape{
		"catalog-1": {
			{At: base, ServedTotal: 1000, CPUSeconds: 10, Buckets: buckets(1000)},
			{At: base.Add(time.Second), ServedTotal: 1100, CPUSeconds: 11, Buckets: buckets(1100)},
		},
	}, nil)

	// Before the first tick there is nothing to report, and it must be a
	// usable zero value rather than nil maps a caller has to guard.
	empty := h.rec.LastRound()
	if len(empty.Pods) != 0 || len(empty.Rows) != 0 || len(empty.Verdicts) != 0 {
		t.Fatalf("LastRound() before any tick = %+v, want empty", empty)
	}

	for i := 0; i < 2; i++ {
		h.now = base.Add(time.Duration(i) * time.Second)
		if err := h.rec.Tick(context.Background()); err != nil {
			t.Fatalf("Tick() = %v", err)
		}
	}

	round := h.rec.LastRound()
	if len(round.Pods) != 1 || round.Pods[0].Name != "catalog-1" {
		t.Fatalf("Pods = %+v, want the one pod", round.Pods)
	}
	row, ok := round.Rows["catalog-1"]
	if !ok {
		t.Fatal("Rows has no entry for catalog-1")
	}
	if row.ServedRate != 100 {
		t.Fatalf("row.ServedRate = %v, want the derived 100", row.ServedRate)
	}
	verdict, ok := round.Verdicts["catalog-1"]
	if !ok {
		t.Fatal("Verdicts has no entry for catalog-1")
	}
	// The row carries the verdict's stage, not the pre-judgement default:
	// a Tick-driving caller must read exactly what the JSONL carried.
	if row.Stage != verdict.Stage {
		t.Fatalf("row.Stage = %q, verdict.Stage = %q, want them equal", row.Stage, verdict.Stage)
	}
	if verdict.Authority != warmjudge.AuthorityBaseline {
		t.Fatalf("Authority = %q, want %q with one pod", verdict.Authority, warmjudge.AuthorityBaseline)
	}
}

// The returned round is a copy, so a caller holding it cannot mutate the
// recorder's own retained state through the maps or the slice.
func TestRecorder_LastRoundIsACopy(t *testing.T) {
	base := time.Date(2026, 10, 30, 9, 0, 0, 0, time.UTC)
	h := newHarness(t, []PodState{warmPod("catalog-1", base.Add(-time.Minute))}, map[string][]Scrape{
		"catalog-1": {
			{At: base, ServedTotal: 1000, CPUSeconds: 10, Buckets: buckets(1000)},
			{At: base.Add(time.Second), ServedTotal: 1100, CPUSeconds: 11, Buckets: buckets(1100)},
		},
	}, nil)
	for i := 0; i < 2; i++ {
		h.now = base.Add(time.Duration(i) * time.Second)
		if err := h.rec.Tick(context.Background()); err != nil {
			t.Fatalf("Tick() = %v", err)
		}
	}

	round := h.rec.LastRound()
	round.Rows["catalog-1"] = SampleRow{Pod: "tampered"}
	round.Pods[0].Name = "tampered"
	delete(round.Verdicts, "catalog-1")

	again := h.rec.LastRound()
	if again.Rows["catalog-1"].Pod == "tampered" || again.Pods[0].Name == "tampered" {
		t.Fatal("mutating a returned round changed the recorder's own state")
	}
	if _, ok := again.Verdicts["catalog-1"]; !ok {
		t.Fatal("deleting from a returned round's verdicts changed the recorder's own state")
	}
}

// FireScheduledHook is once-only and a no-op with no hook configured, so
// a caller driving Tick cannot double-fire the scale by calling it every
// round -- which is exactly how internal/episode's wait uses it.
func TestRecorder_FireScheduledHookFiresExactlyOnce(t *testing.T) {
	base := time.Date(2026, 10, 30, 9, 0, 0, 0, time.UTC)
	h := newHarness(t, []PodState{warmPod("catalog-1", base.Add(-time.Minute))}, map[string][]Scrape{
		"catalog-1": {{At: base, ServedTotal: 1000, CPUSeconds: 10, Buckets: buckets(1000)}},
	}, nil)

	// No hook: a no-op that must not consume the one-shot either.
	if err := h.rec.FireScheduledHook(context.Background()); err != nil {
		t.Fatalf("FireScheduledHook() with no hook = %v, want nil", err)
	}

	fired := 0
	h.rec.opts.AfterFirstTick = func(context.Context) error {
		fired++
		return nil
	}
	// Still before the first tick, so there is no run clock to measure
	// ScaleAfter against and nothing may fire.
	if err := h.rec.FireScheduledHook(context.Background()); err != nil {
		t.Fatalf("FireScheduledHook() = %v", err)
	}
	if fired != 0 {
		t.Fatalf("the hook fired %d time(s) before the first tick, want 0", fired)
	}

	if err := h.rec.Tick(context.Background()); err != nil {
		t.Fatalf("Tick() = %v", err)
	}
	for i := 0; i < 5; i++ {
		if err := h.rec.FireScheduledHook(context.Background()); err != nil {
			t.Fatalf("FireScheduledHook() = %v", err)
		}
	}
	if fired != 1 {
		t.Fatalf("the hook fired %d time(s) across five calls, want exactly 1", fired)
	}
}

// A row's Conditions slice aliases Options.Conditions' backing array, so
// the copy LastRound promises has to reach into the rows as well -- a
// caller writing through it would otherwise rewrite every later row's
// conditions and the recorder's own Options.
func TestRecorder_LastRoundCopiesRowConditions(t *testing.T) {
	base := time.Date(2026, 10, 30, 9, 0, 0, 0, time.UTC)
	h := newHarness(t, []PodState{warmPod("catalog-1", base.Add(-time.Minute))}, map[string][]Scrape{
		"catalog-1": {
			{At: base, ServedTotal: 1000, CPUSeconds: 10, Buckets: buckets(1000)},
			{At: base.Add(time.Second), ServedTotal: 1100, CPUSeconds: 11, Buckets: buckets(1100)},
		},
	}, nil)
	for i := 0; i < 2; i++ {
		h.now = base.Add(time.Duration(i) * time.Second)
		if err := h.rec.Tick(context.Background()); err != nil {
			t.Fatalf("Tick() = %v", err)
		}
	}

	round := h.rec.LastRound()
	if len(round.Rows["catalog-1"].Conditions) == 0 {
		t.Fatal("the fixture row carries no conditions, so this test proves nothing")
	}
	round.Rows["catalog-1"].Conditions[0] = "tampered"

	if h.rec.opts.Conditions[0] == "tampered" {
		t.Fatal("writing through a returned round's conditions reached the recorder's own Options")
	}
	if again := h.rec.LastRound(); again.Rows["catalog-1"].Conditions[0] == "tampered" {
		t.Fatal("writing through a returned round's conditions reached the retained round")
	}
}

// -- the round index (epic-8 retro item 59) --

// notReadyPod has passed scheduling and start but is not Ready, so no row
// is written for it: `ready-warming` versus `warm` is a question about a
// pod that is already serving.
func notReadyPod(name string, base time.Time) PodState {
	return PodState{
		Name:      name,
		Port:      "8080",
		Created:   base,
		Scheduled: base.Add(1 * time.Second),
		Started:   base.Add(2 * time.Second),
	}
}

func TestRecorder_StampsARoundIndexOnEveryRow(t *testing.T) {
	base := time.Date(2026, 10, 27, 8, 59, 0, 0, time.UTC)
	h := newHarness(t, []PodState{warmPod("catalog-1", base)}, map[string][]Scrape{
		"catalog-1": {
			{At: base.Add(10 * time.Second), ServedTotal: 0, CPUSeconds: 0, Buckets: buckets(0)},
			{At: base.Add(11 * time.Second), ServedTotal: 100, CPUSeconds: 1, Buckets: buckets(100)},
		},
	}, nil)

	for i := 0; i < 3; i++ {
		if err := h.rec.Tick(context.Background()); err != nil {
			t.Fatalf("tick %d: %v", i+1, err)
		}
	}
	rows := h.sampleRows(t)
	if len(rows) != 3 {
		t.Fatalf("got %d rows, want one per tick", len(rows))
	}
	for i, row := range rows {
		if row.RoundIndex != i+1 {
			t.Errorf("row %d carries round_index %d, want %d -- the index is 1-based so 0 can mean absent", i, row.RoundIndex, i+1)
		}
	}
}

// F-9 mechanism 1, from the writer's side. A tick with no Ready pod writes
// no rows, yet it still reaches the judgement and resets every warm
// streak. The index must advance across it, because that gap is the only
// trace the tick leaves and the replay reconstructs the round from it.
func TestRecorder_RoundIndexAdvancesOnATickWithNoReadyPod(t *testing.T) {
	base := time.Date(2026, 10, 27, 8, 59, 0, 0, time.UTC)
	ready := warmPod("catalog-1", base)
	h := newHarness(t, []PodState{ready}, map[string][]Scrape{
		"catalog-1": {
			{At: base.Add(10 * time.Second), ServedTotal: 0, CPUSeconds: 0, Buckets: buckets(0)},
			{At: base.Add(11 * time.Second), ServedTotal: 100, CPUSeconds: 1, Buckets: buckets(100)},
		},
	}, nil)

	if err := h.rec.Tick(context.Background()); err != nil {
		t.Fatalf("tick 1: %v", err)
	}
	// Tick 2 observes only a pod that is not Ready: nothing to write.
	h.cluster.pods = []PodState{notReadyPod("catalog-2", base)}
	if err := h.rec.Tick(context.Background()); err != nil {
		t.Fatalf("tick 2: %v", err)
	}
	h.cluster.pods = []PodState{ready}
	if err := h.rec.Tick(context.Background()); err != nil {
		t.Fatalf("tick 3: %v", err)
	}

	var got []int
	for _, row := range h.sampleRows(t) {
		got = append(got, row.RoundIndex)
	}
	if len(got) != 2 || got[0] != 1 || got[1] != 3 {
		t.Fatalf("round indices = %v, want [1 3] -- the silent tick must consume index 2 so the replay can see it", got)
	}
}

// The other half of the placement invariant. A tick abandoned before the
// judgement -- here an apiserver error on the pod list -- judged nothing
// and reset no streak, so it must NOT consume an index. Otherwise the
// replay would reconstruct a phantom empty round and reset streaks the
// live run never touched.
func TestRecorder_RoundIndexDoesNotAdvanceWhenTheTickAbandonsBeforeJudging(t *testing.T) {
	base := time.Date(2026, 10, 27, 8, 59, 0, 0, time.UTC)
	h := newHarness(t, []PodState{warmPod("catalog-1", base)}, map[string][]Scrape{
		"catalog-1": {
			{At: base.Add(10 * time.Second), ServedTotal: 0, CPUSeconds: 0, Buckets: buckets(0)},
			{At: base.Add(11 * time.Second), ServedTotal: 100, CPUSeconds: 1, Buckets: buckets(100)},
		},
	}, nil)
	if err := h.rec.Tick(context.Background()); err != nil {
		t.Fatalf("tick 1: %v", err)
	}
	// Tick 2 fails on the pod list. The hook is then cleared rather than
	// made conditional, because this fake returns a nil pod list whenever
	// podsErr is set at all -- leaving it in place would make tick 3 a
	// second empty tick instead of a normal one.
	h.cluster.podsErr = func() error {
		return errors.New("apiserver: etcdserver: request timed out")
	}
	if err := h.rec.Tick(context.Background()); err == nil {
		t.Fatal("tick 2 must fail on the pod list")
	}
	h.cluster.podsErr = nil
	if err := h.rec.Tick(context.Background()); err != nil {
		t.Fatalf("tick 3: %v", err)
	}

	var got []int
	for _, row := range h.sampleRows(t) {
		got = append(got, row.RoundIndex)
	}
	if len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Fatalf("round indices = %v, want [1 2] -- an abandoned tick judged nothing and must leave no gap", got)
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
