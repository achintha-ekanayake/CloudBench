package scaleout

import (
	"context"
	"fmt"
	"os"
	"sort"
	"time"

	"cloudbench/internal/warmjudge"
	"cloudbench/internal/warmup"
)

// apiTimestampResolution is the precision of the four event times the
// Kubernetes API reports: metav1.Time marshals to RFC3339 whole seconds, so
// a Ready-to-warmed gap derived from them is only ever accurate to a
// second. Recorded in every row rather than assumed, because the whole
// point of this tool is a number someone else will trust.
const apiTimestampResolution = 1.0

// Options configures one recording run.
type Options struct {
	Service    string
	Conditions []string
	// Interval is the sampling cadence. CAP-3 asks for per-second rows,
	// which is reachable here only because each pod is scraped directly --
	// Prometheus scrapes at 5s and metrics-server resolves at ~15s.
	Interval time.Duration
	// Window is how much of a pod's series one verdict reads, from the
	// threshold artifact. Rates and quantiles are computed over it rather
	// than since the pod's birth, so a pod's warm history cannot drag its
	// cold present toward warm.
	Window time.Duration
	// Now is the clock seam, so a run's timing is testable without
	// sleeping through it.
	Now func() time.Time
	// SeedPreWindowWarm treats every pod that was already Ready before the
	// run started as warm from the first tick, without judging it.
	//
	// It is what makes a scale-out run measure the thing it claims to.
	// With it off, nothing is latched when the first verdict is formed, so
	// the reference is the supplied single-pod baseline -- which pods
	// sharing the offered rate cannot clear (Story 8.7, Findings 5 and 7),
	// so they never latch, the median is never reached, and the new pod is
	// judged against that baseline too. With it on, the pods that predate
	// the run are the reference, read live at the same per-pod load as the
	// pod being judged.
	//
	// Off by default: it is an assumption about pods this run never saw
	// start, sound only when the caller established their warmth itself
	// (a warm-up ladder and a settle period, as calibration/run-calibration.sh
	// does before a `scale` run). A bootstrap run must leave it off -- its
	// single pod predates the window too, and seeding it would turn a
	// deliberately inert stage column into a stream of false `warm`.
	SeedPreWindowWarm bool
	// AfterFirstTick runs once, after the first observation is recorded and
	// before any further tick. It exists so an optional --scale-to can fire
	// *after* the pre-scale baseline is already in the files: scaling first
	// would lose the very pod-creation events the run is there to measure.
	AfterFirstTick func(context.Context) error
	// ScaleAfter delays AfterFirstTick until the run has been observing for
	// at least this long. Zero keeps the original behaviour of firing after
	// the first tick.
	//
	// It exists because a verdict's reference is only as smooth as the
	// history behind it. Window is a maximum lookback, so a reference pod
	// one tick into the run is judged over one tick however long the window
	// is -- and the pod a scale-out adds does its warming in exactly that
	// period. The windows in this project's threshold artifacts were each
	// measured as the spread of a reference holding a FULL window of
	// history (Story 8.7, Finding 13), so firing the scale before that much
	// has accumulated applies a window that was never measured and hands
	// the newcomer a reference as noisy as the one the window was chosen to
	// smooth. Setting this to the window is what makes the artifact's
	// figure describe the run it is used in.
	ScaleAfter time.Duration
}

// Recorder watches one service's pods and writes the two JSONL streams.
type Recorder struct {
	cluster Cluster
	judge   *warmjudge.Judge
	writer  *Writer
	opts    Options

	start    time.Time
	history  map[string][]Scrape
	emitted  map[string]map[string]bool
	lastPods []PodState
	// lastVerdict is the most recent verdict per pod, so the never-warmed
	// exit row can say what the pod was judged against and how far short it
	// fell -- the headline finding should not require re-joining the sample
	// file to interpret.
	lastVerdict map[string]warmjudge.Verdict
	// lastRound is the most recent tick as one coherent observation --
	// pods, rows and the verdicts formed from them -- retained for a caller
	// that drives Tick itself and needs the round it already paid for. It
	// is deliberately NOT lastVerdict: that map accumulates across ticks so
	// a pod absent this tick still has a last-known verdict, while a round
	// is a single moment and a pod missing from it is missing from it.
	lastRound Round
	// hookFired records that AfterFirstTick has run, so FireScheduledHook
	// is a once-only gate whichever loop is driving it.
	hookFired bool
	// round is the 1-based index of the tick being recorded, stamped onto
	// every sample row as SampleRow.RoundIndex. See its increment in Tick
	// for why the placement is load-bearing.
	round int
}

// Round is one tick's complete observation: the pods as the Kubernetes API
// reported them, the sample row written for each Ready pod, and the verdict
// formed for each pod that contributed a comparable sample.
//
// It exists for CAP-4's episode reset (internal/episode), which drives Tick
// in its own wait loop and needs each round's per-pod stage, served rate
// and last verdict to decide whether to stop, to fail, or to carry on. The
// alternative -- re-listing pods and re-scraping from the reset -- would be
// a second sampler over the same cluster, so the measurement one verdict
// read would no longer be the measurement the reset reported.
//
// Rows and Verdicts are keyed by pod name. A pod has a row but no verdict
// whenever the tick could not form a comparable sample for it (its first
// readable tick, a failed scrape, a counter reset); a pod that is not Ready
// has neither.
type Round struct {
	Pods     []PodState
	Rows     map[string]SampleRow
	Verdicts map[string]warmjudge.Verdict
}

// LastRound returns the most recent tick's observation, or a zero Round
// before the first tick. The two maps and the pod slice are copies, and
// each row's Conditions slice is copied too, so a caller holding a round
// cannot reach the recorder's own state -- nor Options.Conditions, whose
// backing array every row would otherwise alias and which the caller does
// not own either.
func (r *Recorder) LastRound() Round {
	out := Round{
		Pods:     make([]PodState, len(r.lastRound.Pods)),
		Rows:     make(map[string]SampleRow, len(r.lastRound.Rows)),
		Verdicts: make(map[string]warmjudge.Verdict, len(r.lastRound.Verdicts)),
	}
	copy(out.Pods, r.lastRound.Pods)
	for pod, row := range r.lastRound.Rows {
		if row.Conditions != nil {
			conditions := make([]string, len(row.Conditions))
			copy(conditions, row.Conditions)
			row.Conditions = conditions
		}
		out.Rows[pod] = row
	}
	for pod, verdict := range r.lastRound.Verdicts {
		out.Verdicts[pod] = verdict
	}
	return out
}

// FireScheduledHook runs Options.AfterFirstTick exactly once, on the first
// call at or past Options.ScaleAfter since the run began, and is a no-op
// before then, afterwards, and when no hook is configured.
//
// Exported because the gate is a rule and not a detail of Run's loop: a
// caller driving Tick itself (CAP-4's episode reset, which has to stop on
// "all warm" rather than on a duration) has to hold the scale for the same
// window, for the reason Options.ScaleAfter documents. Without this it
// would be a copy of the condition -- the very copy this package's own test
// used to carry, commented "mirror Run's own firing condition".
func (r *Recorder) FireScheduledHook(ctx context.Context) error {
	if r.hookFired || r.opts.AfterFirstTick == nil {
		return nil
	}
	// Before the first tick there is no run clock to measure ScaleAfter
	// against, and firing then is exactly what AfterFirstTick's name
	// forbids: the pre-scale baseline would not be recorded yet.
	if r.start.IsZero() || r.opts.Now().Sub(r.start) < r.opts.ScaleAfter {
		return nil
	}
	r.hookFired = true
	return r.opts.AfterFirstTick(ctx)
}

// New returns a Recorder. judge is passed in rather than built here
// because it is the one shared implementation AD-24 requires: Story 8.9's
// reset constructs the same Judge from the same artifact and must get the
// same verdicts.
func New(cluster Cluster, judge *warmjudge.Judge, w *Writer, opts Options) *Recorder {
	if opts.Now == nil {
		opts.Now = func() time.Time { return time.Now().UTC() }
	}
	return &Recorder{
		cluster:     cluster,
		judge:       judge,
		writer:      w,
		opts:        opts,
		history:     map[string][]Scrape{},
		emitted:     map[string]map[string]bool{},
		lastVerdict: map[string]warmjudge.Verdict{},
	}
}

// Run records until duration elapses or ctx is canceled, whichever comes
// first. A canceled context ends the run cleanly: an interrupted
// calibration run's files are still valid up to their last line, and the
// pods still short of warm are reported as such rather than silently
// dropped.
func (r *Recorder) Run(ctx context.Context, duration time.Duration) error {
	// Guarded here rather than trusted from the caller: time.NewTicker
	// panics on a non-positive interval, and this project has already
	// shipped exactly that bug once (AGENTS.md's "ticker panic on an
	// unguarded duration"). cmd/scaleout-recorder validates its flags, but
	// Story 8.9 constructs this machinery from its own path and must not be
	// one typo away from a panic. A zero Window is worse than a panic: no
	// verdict would ever find an in-window predecessor, so nothing would be
	// judged warm and the run would look healthy.
	if r.opts.Interval <= 0 {
		return fmt.Errorf("scaleout: Interval %s must be > 0", r.opts.Interval)
	}
	if r.opts.Window <= 0 {
		return fmt.Errorf("scaleout: Window %s must be > 0", r.opts.Window)
	}

	r.start = r.opts.Now()
	deadline := r.start.Add(duration)

	ticker := time.NewTicker(r.opts.Interval)
	defer ticker.Stop()

	for {
		if err := r.Tick(ctx); err != nil {
			// An interrupt landing mid-tick surfaces here as a wrapped
			// context.Canceled from a cluster call. Treat it as the clean
			// stop Run's doc promises and still write the close-out: the
			// declared markers and the never-warmed rows are findings, and
			// losing them to a Ctrl-C would throw away the run's whole
			// conclusion. Only a genuine failure is returned.
			if ctx.Err() != nil {
				return r.finish()
			}
			return err
		}
		// Fires on the first tick at or past ScaleAfter, which with the
		// zero default is the first tick.
		if err := r.FireScheduledHook(ctx); err != nil {
			return err
		}
		if !r.opts.Now().Before(deadline) {
			return r.finish()
		}
		select {
		case <-ctx.Done():
			return r.finish()
		case <-ticker.C:
		}
	}
}

// Tick performs one observation: read every pod's state, emit any newly
// reached stage, scrape, judge, and write the sample rows. Exported as the
// testable seam -- a test drives ticks directly instead of running a clock.
func (r *Recorder) Tick(ctx context.Context) error {
	if r.start.IsZero() {
		r.start = r.opts.Now()
	}

	pods, err := r.cluster.Pods(ctx, r.opts.Service)
	if err != nil {
		return err
	}
	r.lastPods = pods

	// Drop scrape history for pods that no longer exist. `emitted` and
	// `lastVerdict` are deliberately kept: finish() reports a vanished pod
	// as EventPodGone, which needs to know it was seen. History is the only
	// one that grows per tick, so it is the only one worth pruning.
	live := make(map[string]bool, len(pods))
	for _, pod := range pods {
		live[pod.Name] = true
	}
	for pod := range r.history {
		if !live[pod] {
			delete(r.history, pod)
		}
	}

	// The four API-sourced events first, so a pod's timeline is written in
	// the order it happened even when several become visible in one tick.
	for _, pod := range pods {
		if err := r.emitAPIEvents(pod); err != nil {
			return err
		}
	}

	// One tick, one index, stamped on every row this tick writes.
	//
	// The PLACEMENT is load-bearing, not incidental. An offline reader
	// treats a gap in this sequence as "a tick that judged and had no
	// Ready pod to write a row for", and reconstructs an empty round there
	// so the replay resets streaks exactly as this tick will. That
	// inference is only sound while an index is consumed if and only if
	// the tick reaches `r.judge.Judge` below. So it is incremented here:
	// after the two early returns above (the pod list and the API events),
	// which abandon the tick before any judgement, and before the
	// judgement itself, which from here on always runs. Moving it earlier
	// would manufacture phantom gaps on a transient apiserver error --
	// resetting streaks in the replay that the live run never reset.
	r.round++

	// Only Ready pods can be judged: `ready-warming` versus `warm` is a
	// question about a pod that is already serving.
	samples := map[string]warmjudge.Sample{}
	rows := map[string]SampleRow{}
	for _, pod := range pods {
		if pod.Ready.IsZero() {
			continue
		}
		scrape := r.cluster.Scrape(ctx, pod)
		r.record(scrape)

		// The stage from the API's view alone is the row's default. A tick
		// that cannot form a verdict -- the first readable tick of a pod's
		// life, or one spanning a gap -- still records its raw counters,
		// because the raw series is the artifact thresholds are re-applied
		// to offline and a missing left edge cannot be recovered later.
		row := SampleRow{
			TS:                rfc3339(scrape.At),
			Service:           r.opts.Service,
			Pod:               pod.Name,
			SecondsSinceStart: scrape.At.Sub(r.start).Seconds(),
			RoundIndex:        r.round,
			Stage:             r.currentStage(pod),
			Source:            SourceMeasured,
			Conditions:        r.opts.Conditions,
			RequestCount:      scrape.ServedTotal,
			CPUSeconds:        scrape.CPUSeconds,
			// -1 until derive succeeds: "not derivable at this tick",
			// which 0 would make indistinguishable from a measured zero
			// (see SampleRow's own note on the convention).
			ServedRate:       -1,
			CPUCores:         -1,
			ServedRatePerCPU: -1,
			P95LatencyMs:     -1,
		}
		if scrape.Err != nil {
			// A gap: recorded, not judged. A pod cannot become warm across
			// a tick it could not be read on.
			row.Error = scrape.Err.Error()
			rows[pod.Name] = row
			continue
		}

		derived, ok := r.derive(pod.Name, scrape)
		// The trace rides on the recorded row, not the judged sample:
		// warmjudge decides from the figure, not its provenance.
		//
		// Attached whenever one was COMPUTED, including on a window with no
		// derivable p95 -- an underivable window is exactly the one whose
		// counts explain why, and `derive` returns ok=false for it while
		// still carrying them. Method is empty only when derive returned
		// before computing a trace at all (no history, gap, restart).
		if derived.P95Trace.Method != "" {
			trace := derived.P95Trace
			row.P95Trace = &trace
		}
		if ok {
			row.ServedRate = derived.ServedRate
			row.CPUCores = derived.CPUCores
			row.ServedRatePerCPU = derived.ServedRatePerCPU
			row.P95LatencyMs = derived.P95LatencyMs
			samples[pod.Name] = warmjudge.Sample{
				P95LatencyMs:     derived.P95LatencyMs,
				ServedRatePerCPU: derived.ServedRatePerCPU,
			}
		}
		rows[pod.Name] = row
	}

	// Seeding runs before the round is judged, so the pods that predate
	// the run are available as its reference from the very first verdict.
	//
	// Applied every tick rather than only the first: "Ready before the run
	// started" is a property of a fixed instant, so it cannot become true
	// later for a pod that did not have it, and re-checking costs a map
	// lookup. That also catches a pre-existing pod the apiserver did not
	// list on the first tick. The pod a scale-out adds is excluded by
	// construction -- AfterFirstTick fires --scale-to after the first tick,
	// so its Ready necessarily follows r.start.
	if r.opts.SeedPreWindowWarm {
		for _, pod := range pods {
			if !pod.Ready.IsZero() && pod.Ready.Before(r.start) {
				r.judge.SeedPreWindowWarm(pod.Name)
			}
		}
	}

	// One judgement for the whole round, so every pod in it is compared
	// against the same reference.
	verdicts := r.judge.Judge(samples)
	for pod, verdict := range verdicts {
		row := rows[pod]
		row.Stage = verdict.Stage
		rows[pod] = row
		r.lastVerdict[pod] = verdict
		if verdict.Stage == warmup.StageWarm {
			// A seeded pod gets its own event, with no authority and no
			// reference figures: nothing was compared, so quoting a
			// reference would dress an assumption up as a judgement. See
			// EventWarmAtStart.
			event, source, detail := EventWarmed, SourceMeasured, "measured: p95 and served-rate-per-CPU within thresholds; latched for this pod's lifetime"
			row := EventRow{
				Authority:           verdict.Authority,
				RefP95LatencyMs:     verdict.RefP95LatencyMs,
				RefServedRatePerCPU: verdict.RefServedRatePerCPU,
			}
			if verdict.PreWindowWarm {
				event, source = EventWarmAtStart, SourceAssumedPreWindow
				detail = "assumed: Ready before the run started, so it serves as the load-matched reference for pods judged during it; no warming transition was observed and this pod has no Ready-to-warmed gap"
				row = EventRow{}
			}
			// `warm` is dated to the FIRST round of the sustained streak,
			// not to the round that confirmed it. The criterion holding for
			// N rounds means the pod was warm N rounds ago; dating it at
			// confirmation would add the sustained duration to every gap
			// and bury the difference between a runtime that warms in
			// seconds and one that takes half a minute. The detail says how
			// long it was confirmed over, so the delay is stated rather
			// than hidden either way.
			at := r.opts.Now()
			if !verdict.PreWindowWarm && verdict.WarmStreak > 1 {
				at = at.Add(-time.Duration(verdict.WarmStreak-1) * r.opts.Interval)
				detail = fmt.Sprintf("measured: p95 and served-rate-per-CPU within thresholds, held for %d consecutive rounds (%s); dated to the first of them, confirmed at +%.2fs; latched for this pod's lifetime",
					verdict.WarmStreak, time.Duration(verdict.WarmStreak-1)*r.opts.Interval, r.opts.Now().Sub(r.start).Seconds())
			}
			row.TS = rfc3339(at)
			row.Service = r.opts.Service
			row.Pod = pod
			row.Event = event
			row.Stage = warmup.StageWarm
			row.Source = source
			row.Conditions = r.opts.Conditions
			row.SecondsSinceStart = at.Sub(r.start).Seconds()
			row.TimestampResolutionSeconds = r.opts.Interval.Seconds()
			row.Detail = detail
			if err := r.emitOnce(pod, event, row); err != nil {
				return err
			}
		}
	}

	// Retained once the round is complete and the rows carry their verdict
	// stage, so a Tick-driving caller reads exactly what the JSONL would
	// have carried rather than the pre-judgement default. Assigned before
	// the write loop below, so a writer failure still leaves the round the
	// caller observed rather than the previous tick's.
	r.lastRound = Round{Pods: pods, Rows: rows, Verdicts: verdicts}

	// Rows last and in pod order, so the file is deterministic.
	//
	// This order is LOAD-BEARING for a reader, not only cosmetic -- though
	// no longer the only thing a reader has, and it was never sufficient.
	//
	// Each row now carries RoundIndex, and internal/scaleoutreport groups
	// on that. Write order remains load-bearing twice over: it is the ONLY
	// delimiter for the 46 runs recorded before the index existed, whose
	// rows carry no index; and on a new recording it is the independent
	// cross-check that disagreeing with the index fails the load.
	//
	// What it never was is sufficient. Cutting wherever a pod name stops
	// strictly increasing merges two consecutive ticks whose Ready pod
	// sets are name-order-disjoint -- `{svc-aaa}` then `{svc-zzz}` writes
	// `aaa, zzz`, strictly increasing, one round where there were two
	// (epic-8 retrospective F-11). An earlier version of this comment
	// implied the order alone was enough; it is necessary, not sufficient,
	// which is why the index exists.
	//
	// Writing a tick's rows in any other order -- scrape order, or
	// concurrently from several goroutines -- still breaks the legacy path
	// and the cross-check. Change this order and that reader has to change
	// with it; `TestLoadRun_GroupsRoundsWhenAPodJoinsOrLeavesMidRun` is
	// where the dependency is pinned.
	for _, pod := range sortedRowKeys(rows) {
		if err := r.writer.WriteSample(rows[pod]); err != nil {
			return err
		}
	}
	return nil
}

// derived holds one tick's computed figures.
type derived struct {
	ServedRate       float64
	CPUCores         float64
	ServedRatePerCPU float64
	P95LatencyMs     float64
	// P95Trace is what P95LatencyMs was computed from (Story 10.4b), kept
	// beside the figure so no existing reader changes.
	P95Trace QuantileTrace
}

// derive computes the windowed figures for pod from its scrape history,
// returning false when there is not yet a second scrape to difference
// against -- the first tick of a pod's life can only contribute a sample,
// never a verdict.
func (r *Recorder) derive(pod string, latest Scrape) (derived, bool) {
	hist := r.history[pod]
	if len(hist) < 2 {
		return derived{}, false
	}

	// The oldest scrape still inside the window, so each verdict reads the
	// window the artifact asked for rather than the pod's whole life.
	// History is chronological, so the first in-window entry is the oldest
	// one. Failed scrapes are skipped: there is nothing to difference
	// against in a gap.
	var earliest Scrape
	found := false
	for _, s := range hist {
		if s.Err != nil {
			continue
		}
		if latest.At.Sub(s.At) <= r.opts.Window {
			earliest = s
			found = true
			break
		}
	}
	if !found {
		return derived{}, false
	}

	// Zero when the only usable in-window scrape is `latest` itself, which
	// is the normal state on a pod's first readable tick.
	elapsed := latest.At.Sub(earliest.At).Seconds()
	if elapsed <= 0 {
		return derived{}, false
	}

	// A container restart resets every counter to zero, so a window
	// straddling one would otherwise produce negative rates written
	// straight into the sample file and a non-monotonic bucket walk. A
	// reset is treated as a gap, exactly like a failed scrape: there is
	// no rate to report across it. This is not hypothetical -- a
	// crash-looping warm-up is one of the states this tool exists to
	// observe.
	if latest.ServedTotal < earliest.ServedTotal || latest.CPUSeconds < earliest.CPUSeconds {
		return derived{}, false
	}

	trace := quantileTraceFromBucketDeltas(earliest.Buckets, latest.Buckets, 0.95)
	d := derived{
		ServedRate:   (latest.ServedTotal - earliest.ServedTotal) / elapsed,
		CPUCores:     (latest.CPUSeconds - earliest.CPUSeconds) / elapsed,
		P95LatencyMs: trace.Value,
		P95Trace:     trace,
	}
	if d.CPUCores > 0 {
		d.ServedRatePerCPU = d.ServedRate / d.CPUCores
	}
	// A window with no observations has no p95 to judge on.
	if d.P95LatencyMs < 0 {
		return d, false
	}
	return d, true
}

// record appends a scrape and drops whatever has aged past the window, so
// history stays bounded however long a run lasts.
func (r *Recorder) record(s Scrape) {
	hist := append(r.history[s.Pod], s)
	cutoff := s.At.Add(-2 * r.opts.Window)
	trimmed := hist[:0]
	for _, h := range hist {
		if !h.At.Before(cutoff) {
			trimmed = append(trimmed, h)
		}
	}
	r.history[s.Pod] = trimmed
}

// emitAPIEvents writes the four Kubernetes-sourced events the first time
// each becomes visible, carrying the API's own timestamp rather than the
// moment this tool noticed.
func (r *Recorder) emitAPIEvents(pod PodState) error {
	events := []struct {
		name  string
		stage string
		at    time.Time
	}{
		{EventCreated, warmup.StagePending, pod.Created},
		{EventScheduled, warmup.StageStarting, pod.Scheduled},
		{EventContainersStarted, warmup.StageStarting, pod.Started},
		{EventReady, warmup.StageReadyWarming, pod.Ready},
	}
	for _, e := range events {
		if e.at.IsZero() {
			continue
		}
		if err := r.emitOnce(pod.Name, e.name, EventRow{
			TS:                         rfc3339(e.at),
			Service:                    r.opts.Service,
			Pod:                        pod.Name,
			Event:                      e.name,
			Stage:                      e.stage,
			Source:                     SourceMeasured,
			Conditions:                 r.opts.Conditions,
			SecondsSinceStart:          e.at.Sub(r.start).Seconds(),
			TimestampResolutionSeconds: apiTimestampResolution,
		}); err != nil {
			return err
		}
	}
	return nil
}

// emitOnce writes row unless this pod has already reported this event from
// this source. The source is part of the key because the same event
// legitimately arrives twice -- once measured by this tool and once
// declared by the dial -- and recording both is the entire point of the
// overlay (AD-24: the declared marker is validated against the
// measurement, never substituted for it).
func (r *Recorder) emitOnce(pod, event string, row EventRow) error {
	if r.emitted[pod] == nil {
		r.emitted[pod] = map[string]bool{}
	}
	key := event + "/" + row.Source
	if r.emitted[pod][key] {
		return nil
	}
	if err := r.writer.WriteEvent(row); err != nil {
		return err
	}
	r.emitted[pod][key] = true
	return nil
}

// currentStage is the stage a pod is in from the API's view alone, used for
// a tick where no verdict could be formed.
func (r *Recorder) currentStage(pod PodState) string {
	switch {
	case r.judge.IsWarm(pod.Name):
		return warmup.StageWarm
	case !pod.Ready.IsZero():
		return warmup.StageReadyWarming
	case !pod.Scheduled.IsZero():
		return warmup.StageStarting
	default:
		return warmup.StagePending
	}
}

// recordDeclaredMarkers reads each pod's own stage lines and records them
// beside the measured verdicts. The dial's `warm` is a declared marker
// only: AD-24 makes measurement the sole authority, so these rows exist to
// be validated against the measured ones, never to stand in for them. With
// the dial off a pod writes no such lines at all, and this is a no-op.
//
// A log read that fails is not a run failure: the dial may be off, the pod
// may be gone, or the kubeconfig may lack pods/log. The measurement is
// complete without it.
func (r *Recorder) recordDeclaredMarkers() error {
	for _, pod := range r.lastPods {
		raw, err := r.cluster.Logs(context.Background(), pod)
		if err != nil {
			// Not a run failure -- the dial may be off, the pod may be
			// gone, the kubeconfig may lack pods/log -- but not silent
			// either: a missing overlay with no explanation anywhere is
			// indistinguishable from a dial that was never on.
			fmt.Fprintf(os.Stderr, "scaleout: no declared markers for pod %q: %v\n", pod.Name, err)
			continue
		}
		for _, line := range parseDeclaredLines(raw) {
			row := EventRow{
				TS:             line.TS,
				Service:        r.opts.Service,
				Pod:            pod.Name,
				Event:          declaredEventFor(line.Stage),
				Stage:          line.Stage,
				Source:         line.Source,
				Conditions:     r.opts.Conditions,
				CapacityFactor: line.Capacity,
				Detail:         line.Detail,
			}
			if at, ok := declaredAt(line); ok {
				row.SecondsSinceStart = at.Sub(r.start).Seconds()
			}
			if err := r.emitOnce(pod.Name, row.Event, row); err != nil {
				return err
			}
		}
	}
	return nil
}

// declaredEventFor maps a declared stage onto its own event name. Only
// `warm` has a measured counterpart to be paired with on (pod, event); the
// dial's `ready-warming` line marks when the DIAL started, which is neither
// the same instant nor the same meaning as the pod's Ready condition, so it
// gets EventDialStarted rather than being filed under EventReady where a
// reader would compare the two.
func declaredEventFor(stage string) string {
	switch stage {
	case warmup.StageWarm:
		return EventWarmed
	case warmup.StageReadyWarming:
		return EventDialStarted
	default:
		// Any stage the dial grows later is recorded under its own name
		// rather than silently folded into an existing event.
		return "declared-" + stage
	}
}

// finish records every pod still short of warm at the end of the run. An
// un-warmed pod is a finding -- possibly the finding -- so the run exits
// successfully and says so in the record rather than failing.
func (r *Recorder) finish() error {
	if err := r.recordDeclaredMarkers(); err != nil {
		return err
	}
	// Only pods still present can be reported as never-warmed. A pod that
	// disappeared mid-run -- a scale-down, an eviction -- gets its own
	// EventPodGone instead: calling that "never warmed" would manufacture a
	// finding out of a pod nobody was waiting on, and the two cases are not
	// the same evidence.
	present := make(map[string]bool, len(r.lastPods))
	for _, pod := range r.lastPods {
		present[pod.Name] = true
	}

	for _, pod := range sortedEmittedPods(r.emitted) {
		events := r.emitted[pod]
		if events[EventWarmed+"/"+SourceMeasured] {
			continue
		}
		// A seeded reference pod is warm for the whole run, so the
		// close-out has nothing to report about it. Checked explicitly
		// rather than folded into the line above because the two are
		// different claims: one pod was measured warm, the other was warm
		// before the run began. Without this a run would end by declaring
		// its own reference pods never-warmed -- observed on the first
		// 2 -> 3 Go run, where both pods wrote warm-at-start at +1s and
		// never-warmed at +180s.
		if events[EventWarmAtStart+"/"+SourceAssumedPreWindow] {
			continue
		}

		row := EventRow{
			TS:                         rfc3339(r.opts.Now()),
			Service:                    r.opts.Service,
			Pod:                        pod,
			Source:                     SourceMeasured,
			Conditions:                 r.opts.Conditions,
			SecondsSinceStart:          r.opts.Now().Sub(r.start).Seconds(),
			TimestampResolutionSeconds: r.opts.Interval.Seconds(),
		}
		if !present[pod] {
			row.Event = EventPodGone
			row.Stage = r.lastStage(pod)
			row.Detail = "this pod was observed earlier in the run and is no longer present; it never reached a measured warm"
		} else {
			row.Event = EventNeverWarmed
			row.Stage = warmup.StageReadyWarming
			row.Detail = "run ended with this pod still ready-warming: it was never measured warm"
			// The evidence behind the headline finding, so a reader can see
			// what it was judged against without re-joining the samples.
			if v, ok := r.lastVerdict[pod]; ok {
				row.Authority = v.Authority
				row.RefP95LatencyMs = v.RefP95LatencyMs
				row.RefServedRatePerCPU = v.RefServedRatePerCPU
			} else {
				row.Detail += "; no comparable sample was ever derived for it, so it was never judged at all"
			}
		}
		if err := r.writer.WriteEvent(row); err != nil {
			return fmt.Errorf("record un-warmed pod %q: %w", pod, err)
		}
	}
	return nil
}

// lastStage is the stage a vanished pod was last judged to be in.
func (r *Recorder) lastStage(pod string) string {
	if v, ok := r.lastVerdict[pod]; ok {
		return v.Stage
	}
	return warmup.StageReadyWarming
}

// sortedEmittedPods keeps the close-out rows deterministic.
func sortedEmittedPods(emitted map[string]map[string]bool) []string {
	pods := make([]string, 0, len(emitted))
	for pod := range emitted {
		pods = append(pods, pod)
	}
	sort.Strings(pods)
	return pods
}

// sortedRowKeys fixes the order each tick's sample rows are written in. See
// the call site in Tick: that order is how a reader recovers the ticks of a
// recording made before SampleRow.RoundIndex existed, and the cross-check
// against the index on every recording made since, so this sort is part of
// the file format rather than a tidiness measure.
func sortedRowKeys(rows map[string]SampleRow) []string {
	keys := make([]string, 0, len(rows))
	for k := range rows {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
