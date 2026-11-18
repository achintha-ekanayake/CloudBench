package scaleoutreport

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"cloudbench/internal/scaleout"
	"cloudbench/internal/warmjudge"
	"cloudbench/internal/warmup"
)

// sweepMultipliers are the points each epsilon is swept over, as multiples
// of the run's own threshold artifact. They are multiples rather than
// absolute figures on purpose: an absolute grid would be a set of
// tolerances nobody measured, while a multiple of the artifact's own value
// invents nothing and puts the artifact's figure exactly at 1.0, which is
// the centre point the acceptance check reads.
var sweepMultipliers = []float64{0, 0.25, 0.5, 0.75, 1, 1.25, 1.5, 2, 3, 4}

// centreMultiplier is the artifact's own value.
const centreMultiplier = 1.0

// SweepGap is one pod's Ready-to-warmed gap at one point of the sweep.
type SweepGap struct {
	Pod   string
	Index int
	// Warmed is false when the pod never latched warm at this epsilon
	// pair. It renders as a break in the curve, never as a zero gap: "this
	// threshold never declared the pod warm" and "it warmed instantly" are
	// opposite findings.
	Warmed     bool
	GapSeconds float64
	// Authority names what the latching verdict was compared against. A
	// verdict reached under supplied-baseline in a multi-pod run is a run
	// to discard (Story 8.7, Finding 6), so it is carried to the page
	// rather than averaged away.
	Authority string
}

// Label is how one gap appears in the sweep's own table: the figure and
// the authority behind it, never the figure alone. Story 8.7's Finding 6
// is why -- a verdict reached under AuthorityBaseline in a multi-pod run
// is a run to discard, because the authority is decided per round and one
// unscrapable reference pod silently restores the confound the median
// exists to remove. A curve resting on the supplied baseline must not
// render indistinguishably from one resting on the live median.
func (g SweepGap) Label() string {
	if !g.Warmed {
		return "never warmed"
	}
	return fmt.Sprintf("%.2fs · %s", g.GapSeconds, g.Authority)
}

// Unsound marks a gap whose latching verdict rested on the supplied
// baseline rather than on the live median of warm pods beside it.
func (g SweepGap) Unsound() bool {
	return g.Warmed && g.Authority == warmjudge.AuthorityBaseline
}

// SweepPoint is one epsilon value across every pod with a Ready event.
type SweepPoint struct {
	Multiplier float64
	Epsilon    float64
	IsCentre   bool
	Gaps       []SweepGap
}

// Sweep is one epsilon varied with the other held at the artifact's value.
type Sweep struct {
	Axis   string
	Title  string
	Held   string
	Centre float64
	Points []SweepPoint
	MinGap float64
	MaxGap float64
	Pods   []string
	Empty  bool
	// Observation states what the axis did, including the case a chart
	// alone cannot state: a perfectly flat curve looks like a rendering
	// failure and is in fact a finding about the signal.
	Observation string
	// Authorities names every authority any point on this axis rested on,
	// and UnsoundPoints counts the gaps that rested on the supplied
	// baseline. Both are on the page: see SweepGap.Label.
	Authorities   []string
	UnsoundPoints int
}

// CentreCheck compares the replay at the artifact's own epsilons against
// the gap the run's events file already records. It is the page's own
// honesty check: if the two disagree, the sweep is not a sensitivity
// curve of this run's judgement but of some other rule.
type CentreCheck struct {
	Pod         string
	Replayed    float64
	HasReplayed bool
	Recorded    float64
	HasRecorded bool
	Delta       float64
	Resolution  float64
	// Agrees is "the two readings are the same figure at the resolution
	// the file states", not "the two floats are equal". They cannot be
	// bit-equal: the recorder timestamps a latch from its own clock read
	// after it finished scraping the round, and the only clock an offline
	// replay has is the last row of that round, a few milliseconds
	// earlier. See Round.ClockSeconds.
	Agrees bool
}

// Sensitivity is the fourth view: CAP-3's Ready-to-warmed gap as a
// function of the thresholds that produced it.
type Sensitivity struct {
	// Available is false when the view cannot be produced. Reason says
	// why, and is shown in place of the charts: a missing threshold
	// artifact is a thing the reader can fix, not an error to hide.
	Available bool
	Reason    string

	ThresholdsPath    string
	Window            string
	WarmSustainedFor  string
	LatencyEpsilon    float64
	RatePerCPUEpsilon float64
	IntervalSeconds   float64
	SustainedRounds   int
	BaselineFrom      string
	BaselineRate      float64
	SeededPods        []string

	Sweeps  []Sweep
	Centres []CentreCheck
	Limits  []string
}

// replayResult is what one offline replay found for one pod: the instant
// it latched warm, back-dated the way the recorder back-dates it, and what
// the latching verdict was compared against.
type replayResult struct {
	warmedAt  float64
	authority string
}

// BuildSensitivity replays the run's own samples through
// internal/warmjudge once per epsilon pair.
//
// Re-judging is the only way CAP-3's "gap as a function of the thresholds"
// exists at all, and it is safe here for one specific reason: a
// scaleout.SampleRow carries exactly the two figures a warmjudge.Sample is
// built from, so the replay feeds the judge what the recorder fed it. The
// alternative -- a second warmed rule written here -- is what AD-24
// forbids, and this epic has already watched two tools report 5.40s and
// 540.39s for one run.
//
// thresholdsPath may be empty, in which case the view reports what it
// needs instead of inventing it.
func BuildSensitivity(run *Run, model *Model, thresholdsPath string) *Sensitivity {
	s := &Sensitivity{ThresholdsPath: thresholdsPath}
	if thresholdsPath == "" {
		s.Reason = "This view re-judges the recorded samples at a range of thresholds, so it needs the run's threshold artifact. Pass `--thresholds <file>` to produce it. Nothing else on this page depends on it."
		return s
	}

	th, err := warmjudge.Load(thresholdsPath)
	if err != nil {
		s.Reason = fmt.Sprintf("The threshold artifact could not be read: %v", err)
		return s
	}
	if err := th.Validate(); err != nil {
		s.Reason = fmt.Sprintf("The threshold artifact %q is not valid: %v", thresholdsPath, err)
		return s
	}
	// The STAMPED interval only, never the derived one (epic-8
	// retrospective F-9, mechanism 2). `warmSustainedFor` becomes a round
	// count by `ceil` over the cadence, so an approximate cadence changes
	// the count rather than blurring it: a derived median of 0.998s
	// against a nominal 1s turns `warmSustainedFor: 5s` into 6 required
	// rounds instead of 5, and the same approximate figure then drives the
	// back-dating. The replay would be answering a different question than
	// the live run it is supposed to reproduce.
	//
	// So this view refuses rather than approximates. The stamped figure IS
	// the recorder's configured interval, not a measurement of it, which
	// is the only reading that reproduces the live round count exactly.
	// All 48 committed recordings carry it, so refusing costs nothing and
	// fails loudly if a future recorder stops writing it.
	if run.StampedInterval <= 0 {
		s.Reason = "This view re-derives `warmSustainedFor` as a number of consecutive rounds, which only reproduces the live judgement at the recorder's own stamped cadence: no close-out row on this run carries `timestamp_resolution_seconds`, and a cadence derived from the gaps between ticks is approximate — 0.998s against a nominal 1s would require 6 rounds where the run required 5, so every gap on this page would answer a different question than the run did. Nothing else on this page depends on it."
		return s
	}

	interval := time.Duration(run.StampedInterval * float64(time.Second))
	sustained, err := th.SustainedRounds(interval)
	if err != nil {
		s.Reason = fmt.Sprintf("`warmSustainedFor` could not be converted into rounds at this run's stamped %.4gs cadence: %v", run.StampedInterval, err)
		return s
	}

	s.Available = true
	s.Window = th.Window
	s.WarmSustainedFor = th.WarmSustainedFor
	s.LatencyEpsilon = *th.LatencyEpsilon
	s.RatePerCPUEpsilon = *th.RatePerCPUEpsilon
	// The stamped figure, matching what `sustained` was computed from, so
	// the page never quotes one cadence and converts at another.
	s.IntervalSeconds = run.StampedInterval
	s.SustainedRounds = sustained
	s.BaselineFrom = th.WarmBaseline.RecordedFrom
	s.BaselineRate = th.WarmBaseline.RecordedAtPerPodRate
	s.SeededPods = seededPods(run)

	ready := readyTimes(model)
	pods := make([]string, 0, len(ready))
	for pod := range ready {
		pods = append(pods, pod)
	}
	sort.Strings(pods)

	s.Sweeps = []Sweep{
		s.sweep(run, th, sustained, pods, ready, "latencyEpsilon",
			"Gap against latencyEpsilon",
			fmt.Sprintf("ratePerCPUEpsilon held at the artifact's %.4g", *th.RatePerCPUEpsilon)),
		s.sweep(run, th, sustained, pods, ready, "ratePerCPUEpsilon",
			"Gap against ratePerCPUEpsilon",
			fmt.Sprintf("latencyEpsilon held at the artifact's %.4g", *th.LatencyEpsilon)),
	}
	s.Centres = s.centreChecks(run, model, th, sustained, pods, ready)
	s.Limits = []string{
		"The sweep varies the two epsilons and nothing else. `window` governs how the recorder derived p95 and served-rate-per-CPU from the raw counters, not how the judgement read them, so it cannot be re-applied to rows that were already derived at the recorded window — changing it needs a new recording, not a new replay.",
		fmt.Sprintf("`warmSustainedFor` is held at the artifact's %s, converted to %d consecutive rounds at this run's stamped %.4gs cadence — the recorder's own configured interval, not the cadence derived from the gaps between ticks, which is approximate and would change the round count rather than blur it.", th.WarmSustainedFor, sustained, run.StampedInterval),
		"Each epsilon is swept as a multiple of the artifact's own value, so the artifact sits at ×1 and no tolerance that nobody measured appears on the axis.",
		"Every verdict is `internal/warmjudge`'s, replayed round by round in the file's own order with the same seeding and the same back-dating the recorder applies. No second warmed rule is implemented here (AD-24).",
		fmt.Sprintf("Each gap below carries the authority its latching verdict rested on. `%s` is the live median of the warm pods beside the newcomer, at the newcomer's own load; `%s` is the artifact's stored figure, and a verdict that rested on it in a multi-pod run is a run to discard rather than a looser reading of the same run (Story 8.7, Finding 6: the authority is decided per round, so one unscrapable reference pod silently restores the confound the median exists to remove).",
			warmjudge.AuthorityMedian, warmjudge.AuthorityBaseline),
		fmt.Sprintf("A limit this page discloses rather than checks: the stored baseline was recorded at %.4g req/s per pod, and the same warm pod reads up to 15.8%% lower once it shares the offered rate (Story 8.7, Finding 5) — so a verdict resting on it is only sound at a matching per-pod load. Neither JSONL file records the run's offered rate, so that cannot be matched against this run from these files alone. Read the run's own `conditions` above, or its `run.json`, to establish it.",
			th.WarmBaseline.RecordedAtPerPodRate),
	}
	return s
}

// sweep runs the replay once per point of one axis.
func (s *Sensitivity) sweep(run *Run, th warmjudge.Thresholds, sustained int, pods []string, ready map[string]float64, axis, title, held string) Sweep {
	centre := *th.LatencyEpsilon
	if axis == "ratePerCPUEpsilon" {
		centre = *th.RatePerCPUEpsilon
	}
	sw := Sweep{Axis: axis, Title: title, Held: held, Centre: centre, Pods: pods, Empty: true}

	multipliers := sweepMultipliers
	if centre == 0 {
		// Every multiple of zero is zero. Sweeping it would draw ten
		// identical points and imply a range that does not exist.
		multipliers = []float64{centreMultiplier}
		sw.Held += "; this epsilon is 0 in the artifact, so there is no scale to sweep it over"
	}

	for _, mult := range multipliers {
		value := centre * mult
		local := th
		if axis == "latencyEpsilon" {
			local.LatencyEpsilon = &value
		} else {
			local.RatePerCPUEpsilon = &value
		}
		results := replay(run, local, sustained)

		point := SweepPoint{Multiplier: mult, Epsilon: value, IsCentre: mult == centreMultiplier}
		for _, pod := range pods {
			gap := SweepGap{Pod: pod, Index: podIndex(run, pod)}
			if res, ok := results[pod]; ok {
				gap.Warmed = true
				gap.GapSeconds = res.warmedAt - ready[pod]
				gap.Authority = res.authority
				if sw.Empty {
					sw.MinGap, sw.MaxGap, sw.Empty = gap.GapSeconds, gap.GapSeconds, false
				}
				sw.MinGap = math.Min(sw.MinGap, gap.GapSeconds)
				sw.MaxGap = math.Max(sw.MaxGap, gap.GapSeconds)
			}
			point.Gaps = append(point.Gaps, gap)
		}
		sw.Points = append(sw.Points, point)
	}
	seenAuthority := map[string]bool{}
	for _, pt := range sw.Points {
		for _, g := range pt.Gaps {
			if !g.Warmed {
				continue
			}
			if !seenAuthority[g.Authority] {
				seenAuthority[g.Authority] = true
				sw.Authorities = append(sw.Authorities, g.Authority)
			}
			if g.Unsound() {
				sw.UnsoundPoints++
			}
		}
	}
	sort.Strings(sw.Authorities)
	sw.Observation = observe(sw, s.SeededPods)
	return sw
}

// observe says in words what the axis did. Two cases need saying because
// the chart cannot say them: a flat curve, which is a statement about the
// signal rather than a missing line, and a pod that never latches at any
// threshold, which for a seeded reference pod is true by construction and
// not a failure to warm.
// flatPerPod reports whether no pod's own gap moved across the axis.
//
// Flatness is a per-pod property, which the sweep's pooled MinGap/MaxGap
// cannot express: those span every pod and every point at once, so two
// pods warming at different gaps make the pooled range non-degenerate and
// would suppress this finding exactly when more than one pod warmed. A pod
// that warms at some swept values and not others is not flat either -- the
// epsilon moved that verdict from "never" to a gap.
func flatPerPod(sw Sweep) bool {
	for i := range sw.Pods {
		first, seen, latched := 0.0, false, 0
		for _, pt := range sw.Points {
			if i >= len(pt.Gaps) || !pt.Gaps[i].Warmed {
				continue
			}
			latched++
			if !seen {
				first, seen = pt.Gaps[i].GapSeconds, true
				continue
			}
			if pt.Gaps[i].GapSeconds != first {
				return false
			}
		}
		if seen && latched != len(sw.Points) {
			return false
		}
	}
	return true
}

func observe(sw Sweep, seeded []string) string {
	var parts []string
	if len(sw.Points) > 1 && !sw.Empty && flatPerPod(sw) {
		flat := fmt.Sprintf("Every swept value produced the same gap for every pod that warmed: this epsilon moved no verdict in this run, over a %.4g-fold range around the artifact's own %.4g.",
			sweepMultipliers[len(sweepMultipliers)-1], sw.Centre)
		if sw.Axis == "latencyEpsilon" {
			flat += " Read that against the run's threshold artifact before concluding anything from it: where a runtime's latencies all fall inside internal/metricsmw's first histogram bucket, p95 is the bucket's artifact and carries no signal, so the warmed judgement rests on served-rate-per-CPU alone."
		}
		parts = append(parts, flat)
	}

	var never []string
	for i, pod := range sw.Pods {
		latched := false
		for _, pt := range sw.Points {
			if i < len(pt.Gaps) && pt.Gaps[i].Warmed {
				latched = true
				break
			}
		}
		if !latched {
			never = append(never, pod)
		}
	}
	if len(never) > 0 {
		line := fmt.Sprintf("%d pod(s) latched warm at no swept value and are absent from the chart rather than drawn at a zero gap: %s.", len(never), strings.Join(never, ", "))
		seen := map[string]bool{}
		for _, pod := range seeded {
			seen[pod] = true
		}
		var bySeeding []string
		for _, pod := range never {
			if seen[pod] {
				bySeeding = append(bySeeding, pod)
			}
		}
		if len(bySeeding) > 0 {
			verb := "was"
			if len(bySeeding) > 1 {
				verb = "were"
			}
			line += fmt.Sprintf(" %s %s seeded warm at the run's start, so there is no warming transition to measure at any threshold and never could be one.", strings.Join(bySeeding, ", "), verb)
		}
		parts = append(parts, line)
	}
	return strings.Join(parts, " ")
}

// centreChecks compares the replay at the artifact's own epsilons with the
// gaps the events file already records.
func (s *Sensitivity) centreChecks(run *Run, model *Model, th warmjudge.Thresholds, sustained int, pods []string, ready map[string]float64) []CentreCheck {
	results := replay(run, th, sustained)

	recorded := map[string]Outcome{}
	for _, t := range model.Timelines {
		if t.Outcome.HasGap {
			recorded[t.Pod] = t.Outcome
		}
	}

	seen := map[string]bool{}
	ordered := append([]string(nil), pods...)
	for _, pod := range pods {
		seen[pod] = true
	}
	for pod := range recorded {
		if !seen[pod] {
			ordered = append(ordered, pod)
		}
	}
	sort.Strings(ordered)

	var out []CentreCheck
	for _, pod := range ordered {
		res, replayed := results[pod]
		rec, hasRecorded := recorded[pod]
		if !replayed && !hasRecorded {
			continue
		}
		check := CentreCheck{Pod: pod, Resolution: run.IntervalSeconds}
		if replayed {
			check.HasReplayed = true
			check.Replayed = res.warmedAt - ready[pod]
		}
		if hasRecorded {
			check.HasRecorded = true
			check.Recorded = rec.GapSeconds
			if rec.GapResolution > 0 {
				check.Resolution = rec.GapResolution
			}
		}
		if replayed && hasRecorded {
			check.Delta = check.Replayed - check.Recorded
			check.Agrees = math.Abs(check.Delta) <= check.Resolution
		}
		out = append(out, check)
	}
	return out
}

// replay re-judges every round of the run at one epsilon pair, mirroring
// internal/scaleout/recorder.go's own round assembly:
//
//   - a pod joins a round only when its row carries derived figures (a
//     failed scrape or a -1 is excluded, exactly as the recorder excludes
//     a tick `derive` could not compute);
//   - warmjudge.Sample is {P95LatencyMs, ServedRatePerCPU} straight from
//     the row, with no recomputation;
//   - the pods the events file records as warm-at-start are seeded before
//     each round is judged, which is where the recorder seeds them;
//   - a latch is dated back by (WarmStreak-1) * interval, because the
//     criterion holding for N rounds means the pod was warm N rounds ago.
//
// The result is keyed by pod and holds only pods that latched warm by
// measurement. A seeded pod has no warming transition and contributes no
// gap, which is the same rule EventWarmAtStart states.
func replay(run *Run, th warmjudge.Thresholds, sustained int) map[string]replayResult {
	judge := warmjudge.New(th, sustained)
	seeds := seededPods(run)
	interval := run.IntervalSeconds

	out := map[string]replayResult{}
	for _, round := range run.Rounds {
		samples := map[string]warmjudge.Sample{}
		for _, row := range round.Rows {
			if !derivable(row) {
				continue
			}
			samples[row.Pod] = warmjudge.Sample{
				P95LatencyMs:     row.P95LatencyMs,
				ServedRatePerCPU: row.ServedRatePerCPU,
			}
		}

		// Seeding runs before the round is judged, as the recorder does,
		// and on every round for the same reason: "Ready before the run
		// started" is a property of a fixed instant, so re-applying it
		// costs a map write and cannot change an answer.
		judge.SeedPreWindowWarm(seeds...)

		for pod, verdict := range judge.Judge(samples) {
			if verdict.Stage != warmup.StageWarm || verdict.PreWindowWarm {
				continue
			}
			if _, already := out[pod]; already {
				// The recorder writes the `warmed` row once per pod; every
				// later round reports the same latched pod.
				continue
			}
			at := round.ClockSeconds
			if verdict.WarmStreak > 1 {
				at -= float64(verdict.WarmStreak-1) * interval
			}
			out[pod] = replayResult{warmedAt: at, authority: verdict.Authority}
		}
	}
	return out
}

// derivable reports whether a sample row carries figures a verdict can be
// formed from. The recorder's `derive` sets all four together or none, so
// one -1 means the tick produced nothing; a row with an error never
// produced a scrape to derive from at all.
func derivable(row scaleout.SampleRow) bool {
	if row.Error != "" {
		return false
	}
	return row.ServedRate != notDerivable &&
		row.CPUCores != notDerivable &&
		row.ServedRatePerCPU != notDerivable &&
		row.P95LatencyMs != notDerivable
}

// seededPods are the pods the events file records as warm at the run's
// start. They are read from the file rather than re-derived from Ready
// timestamps because the file is what the recorder actually did: a run
// recorded without --seed-prewindow-warm has no such rows, and seeding it
// here would replay a different run from the one on the page.
func seededPods(run *Run) []string {
	var pods []string
	seen := map[string]bool{}
	for _, row := range run.Events {
		if row.Event != scaleout.EventWarmAtStart || row.Source != scaleout.SourceAssumedPreWindow {
			continue
		}
		if seen[row.Pod] {
			continue
		}
		seen[row.Pod] = true
		pods = append(pods, row.Pod)
	}
	sort.Strings(pods)
	return pods
}

// readyTimes is every pod with a measured Ready event, which is every pod
// a Ready-to-warmed gap can be computed for.
func readyTimes(model *Model) map[string]float64 {
	out := map[string]float64{}
	for _, t := range model.Timelines {
		if t.Ready.Present {
			out[t.Pod] = t.Ready.Seconds
		}
	}
	return out
}

func podIndex(run *Run, pod string) int {
	for i, p := range run.Pods {
		if p == pod {
			return i
		}
	}
	return 0
}
