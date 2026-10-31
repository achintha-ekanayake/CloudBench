package scaleoutreport

import (
	"fmt"
	"math"
	"sort"

	"cloudbench/internal/scaleout"
	"cloudbench/internal/warmup"
)

// notDerivable is the sentinel scaleout.SampleRow documents on its four
// derived fields: -1 means "not derivable at this tick", while 0 means a
// measured zero. The whole point of the convention is that the two cannot
// be confused, so this package reads it explicitly and renders a -1 as a
// break in the line rather than as a point on the floor.
const notDerivable = -1

// Point is one derivable tick: seconds since the run's start against the
// figure as the recorder wrote it. Nothing here is normalised, scaled or
// smoothed -- these are the raw per-pod figures from the sample file.
type Point struct {
	T float64
	V float64
}

// Segment is a contiguous run of derivable ticks for one pod. A series is
// a list of segments rather than a list of points precisely so the gaps
// survive rendering: a tick the pod could not be scraped on, or one whose
// figures came back -1, ends a segment and the next derivable tick starts
// a new one. The line is therefore broken wherever the evidence is, which
// is what "the gap is visible as a gap" means.
type Segment struct {
	Points []Point
}

// Series is one pod's figures for one of the three plotted quantities.
type Series struct {
	Pod string
	// Index is the pod's position in the run's sorted pod list, so the same
	// pod carries the same colour in every chart on the page.
	Index    int
	Segments []Segment
	// Ticks is how many rows the pod has, Plotted how many of them carried
	// a figure, and Broken the difference. Reported per series because an
	// otherwise plausible-looking line drawn from a quarter of the ticks is
	// a different piece of evidence from one drawn from all of them.
	Ticks   int
	Plotted int
	Broken  int
	Errors  int
	Min     float64
	Max     float64
	HasData bool
}

// SeriesSet is one plotted quantity across every pod.
type SeriesSet struct {
	// Field is the sample-file key, quoted on the page so a reader can go
	// back to the JSONL and find the same numbers.
	Field  string
	Title  string
	Unit   string
	Note   string
	Series []Series
	Min    float64
	Max    float64
	MinT   float64
	MaxT   float64
	Empty  bool
}

// Milestone is one event on a pod's timeline, attributable to exactly one
// event+source pair -- which is the rule the page is read under, since the
// same `warmed` event legitimately arrives twice, once measured and once
// declared by the dial (AD-24).
type Milestone struct {
	Present    bool
	Event      string
	Source     string
	Stage      string
	Seconds    float64
	Resolution float64
	Authority  string
	Detail     string
}

// Pair is how a milestone is labelled on the page: never just "warmed".
// Plain text, because its other readers are SVG <title> tooltips, where
// markup does not render.
func (m Milestone) Pair() string {
	if !m.Present {
		return ""
	}
	return m.Event + " + " + m.Source
}

// PairMarkup is Pair with the page's own code-span markup, for the places
// that run through render.go's codeSpans (the outcome table). Kept apart
// from Pair rather than replacing it because a backtick in an SVG
// <title> renders as a backtick.
func (m Milestone) PairMarkup() string {
	if !m.Present {
		return ""
	}
	return "`" + m.Event + "` + `" + m.Source + "`"
}

// Outcome is how a pod's recording ended. The four are distinct outcomes
// and not shades of one: a pod that was warm before the run began
// (warm-at-start) has no warming transition to report, a pod that ended
// the run still ready-warming (never-warmed) has no gap, and a pod that
// disappeared (pod-gone) was not being waited on at all.
type Outcome struct {
	Milestone
	// Kind is one of the event names above, or "" when the run's close-out
	// never reached this pod.
	Kind string
	// HasGap is true only for a measured `warmed` row sitting after a
	// measured `ready` row. GapSeconds is that Ready-to-warmed gap and
	// GapResolution the resolution it is known to, which is quoted with it
	// everywhere it appears.
	HasGap        bool
	GapSeconds    float64
	GapResolution float64
}

// NoGapReason says why a pod has no Ready-to-warmed gap. It names the
// outcome where the close-out named one, and says plainly that there is no
// close-out row where there is not -- which a bare "none -- <Kind> carries
// no gap" renders as a sentence with a hole in it.
func (o Outcome) NoGapReason() string {
	if o.Kind == "" {
		return "none — this pod has no close-out row in the events file, so nothing there says whether it warmed"
	}
	return "none — " + o.Kind + " carries no gap"
}

// PodTimeline is one pod's created -> scheduled -> containers-started ->
// Ready -> outcome sequence, plus the dial's own declared marker shown
// beside the measured verdict and never in place of it.
type PodTimeline struct {
	Pod   string
	Index int

	Created           Milestone
	Scheduled         Milestone
	ContainersStarted Milestone
	Ready             Milestone
	Outcome           Outcome

	// DialStarted and DeclaredWarm are the dial's own lines. They are
	// `source: declared` and carry no measured authority; DeclaredGap is
	// the declared marker read against the same Ready instant the measured
	// gap is read against, so the two are comparable on the page.
	DialStarted    Milestone
	DeclaredWarm   Milestone
	HasDeclaredGap bool
	DeclaredGap    float64
	// DeclaredGapResolution is how precisely that offset is known. The
	// dial's own row states no resolution at all, so this is the Ready
	// end's -- which is the coarser term either way, and quoting the
	// offset without it would make the dial's claim look more precise
	// than the instant it is measured from.
	DeclaredGapResolution float64
	DeclaredVsMeasured    float64
}

// Milestones returns the timeline's measured points in order, for the
// template to walk without knowing the field names.
func (p PodTimeline) Milestones() []Milestone {
	return []Milestone{p.Created, p.Scheduled, p.ContainersStarted, p.Ready, p.Outcome.Milestone}
}

// Model is everything the page renders.
type Model struct {
	Run       *Run
	SeriesSet []SeriesSet
	Timelines []PodTimeline
	// TimelineMin and TimelineMax bound every timeline on one shared axis,
	// which is the only way the pods are comparable. Both may be negative:
	// a pod that predates the run has negative seconds_since_start.
	TimelineMin float64
	TimelineMax float64
}

// Build assembles the view model from a loaded run.
func Build(run *Run) *Model {
	m := &Model{Run: run}
	m.SeriesSet = buildSeriesSets(run)
	m.Timelines = buildTimelines(run)
	m.TimelineMin, m.TimelineMax = timelineBounds(m.Timelines)
	return m
}

// seriesFields are the three raw per-pod figures the series views plot.
//
// There is deliberately no normalised capacity fraction here. That
// quantity is defined once, in calibration/derive-preset.py, and a second
// implementation in Go would be exactly the duplicated definition this
// epic has already paid for once. The dial-overlay view that would have
// carried the normalised curve is deferred (see deferred-work.md), so the
// page says so rather than letting three raw series read as one.
var seriesFields = []struct {
	field string
	title string
	unit  string
	note  string
	pick  func(scaleout.SampleRow) float64
}{
	{
		field: "served_rate_per_cpu",
		title: "Served rate per CPU",
		unit:  "req/s per core",
		note:  "The signal the warmed judgement actually reads at the rates these runs were recorded at. It is the raw per-pod figure, not a capacity fraction: normalising it is calibration/derive-preset.py's definition and is not repeated here.",
		pick:  func(r scaleout.SampleRow) float64 { return r.ServedRatePerCPU },
	},
	{
		field: "p95_latency_ms",
		title: "p95 latency",
		unit:  "ms",
		note:  "Read against the run's own threshold artifact before drawing a conclusion from this chart: where every latency falls inside internal/metricsmw's first histogram bucket, p95 is the bucket's artifact rather than the runtime's latency.",
		pick:  func(r scaleout.SampleRow) float64 { return r.P95LatencyMs },
	},
	{
		field: "cpu_cores",
		title: "CPU",
		unit:  "cores",
		note:  "Differenced from the pod's own process_cpu_seconds_total over the threshold artifact's window.",
		pick:  func(r scaleout.SampleRow) float64 { return r.CPUCores },
	},
}

func buildSeriesSets(run *Run) []SeriesSet {
	index := map[string]int{}
	for i, pod := range run.Pods {
		index[pod] = i
	}

	byPod := map[string][]scaleout.SampleRow{}
	for _, row := range run.Samples {
		byPod[row.Pod] = append(byPod[row.Pod], row)
	}
	pods := make([]string, 0, len(byPod))
	for pod := range byPod {
		pods = append(pods, pod)
	}
	sort.Strings(pods)

	sets := make([]SeriesSet, 0, len(seriesFields))
	for _, f := range seriesFields {
		set := SeriesSet{Field: f.field, Title: f.title, Unit: f.unit, Note: f.note, Empty: true}
		for _, pod := range pods {
			s := Series{Pod: pod, Index: index[pod]}
			var cur []Point
			for _, row := range byPod[pod] {
				s.Ticks++
				v := f.pick(row)
				// Two reasons a tick carries no figure, kept distinct in
				// the counts because they are different evidence: the
				// scrape failed, or the figure was not derivable from a
				// scrape that succeeded.
				if row.Error != "" {
					s.Errors++
				}
				if row.Error != "" || v == notDerivable {
					s.Broken++
					if len(cur) > 0 {
						s.Segments = append(s.Segments, Segment{Points: cur})
						cur = nil
					}
					continue
				}
				s.Plotted++
				if !s.HasData {
					s.Min, s.Max, s.HasData = v, v, true
				}
				if v < s.Min {
					s.Min = v
				}
				if v > s.Max {
					s.Max = v
				}
				cur = append(cur, Point{T: row.SecondsSinceStart, V: v})
			}
			if len(cur) > 0 {
				s.Segments = append(s.Segments, Segment{Points: cur})
			}
			if s.HasData {
				if set.Empty {
					set.Min, set.Max, set.Empty = s.Min, s.Max, false
				}
				if s.Min < set.Min {
					set.Min = s.Min
				}
				if s.Max > set.Max {
					set.Max = s.Max
				}
			}
			set.Series = append(set.Series, s)
		}
		set.MinT, set.MaxT = sampleTimeBounds(run)
		sets = append(sets, set)
	}
	return sets
}

func sampleTimeBounds(run *Run) (min, max float64) {
	min, max = run.Samples[0].SecondsSinceStart, run.Samples[0].SecondsSinceStart
	for _, row := range run.Samples {
		if row.SecondsSinceStart < min {
			min = row.SecondsSinceStart
		}
		if row.SecondsSinceStart > max {
			max = row.SecondsSinceStart
		}
	}
	return min, max
}

// outcomeEvents are the four ways a pod's recording ends, in the order a
// close-out writes them. The recorder writes at most one per pod, but the
// order is fixed here anyway so a hand-edited file cannot change which one
// the page reports.
var outcomeEvents = []string{scaleout.EventWarmed, scaleout.EventWarmAtStart, scaleout.EventNeverWarmed, scaleout.EventPodGone}

func buildTimelines(run *Run) []PodTimeline {
	byPod := map[string][]scaleout.EventRow{}
	for _, row := range run.Events {
		byPod[row.Pod] = append(byPod[row.Pod], row)
	}

	out := make([]PodTimeline, 0, len(run.Pods))
	for i, pod := range run.Pods {
		rows := byPod[pod]
		t := PodTimeline{Pod: pod, Index: i}
		t.Created = findEvent(rows, scaleout.EventCreated, scaleout.SourceMeasured)
		t.Scheduled = findEvent(rows, scaleout.EventScheduled, scaleout.SourceMeasured)
		t.ContainersStarted = findEvent(rows, scaleout.EventContainersStarted, scaleout.SourceMeasured)
		t.Ready = findEvent(rows, scaleout.EventReady, scaleout.SourceMeasured)

		// The outcome is selected on event AND source. `warmed` alone is
		// ambiguous in a dialled run -- the dial writes its own `warmed`
		// row with source `declared` -- and reading that one turns a
		// measurement into the dial's own claim about itself.
		for _, event := range outcomeEvents {
			source := scaleout.SourceMeasured
			if event == scaleout.EventWarmAtStart {
				source = scaleout.SourceAssumedPreWindow
			}
			if ms := findEvent(rows, event, source); ms.Present {
				t.Outcome = Outcome{Milestone: ms, Kind: event}
				break
			}
		}
		if t.Outcome.Kind == scaleout.EventWarmed && t.Ready.Present {
			t.Outcome.HasGap = true
			t.Outcome.GapSeconds = t.Outcome.Seconds - t.Ready.Seconds
			// The gap's resolution is the COARSER of its two ends. Ready
			// comes from the Kubernetes API at whole-second resolution
			// while the warmed verdict is known to one sampling interval,
			// and a difference is only as precise as its blunter term.
			t.Outcome.GapResolution = math.Max(t.Ready.Resolution, t.Outcome.Resolution)
		}

		t.DialStarted = findEvent(rows, scaleout.EventDialStarted, warmup.SourceDeclared)
		t.DeclaredWarm = findEvent(rows, scaleout.EventWarmed, warmup.SourceDeclared)
		if t.DeclaredWarm.Present && t.Ready.Present {
			t.HasDeclaredGap = true
			t.DeclaredGap = t.DeclaredWarm.Seconds - t.Ready.Seconds
			t.DeclaredGapResolution = math.Max(t.Ready.Resolution, t.DeclaredWarm.Resolution)
			if t.Outcome.HasGap {
				t.DeclaredVsMeasured = t.DeclaredGap - t.Outcome.GapSeconds
			}
		}
		out = append(out, t)
	}
	return out
}

func findEvent(rows []scaleout.EventRow, event, source string) Milestone {
	for _, row := range rows {
		if row.Event != event || row.Source != source {
			continue
		}
		return Milestone{
			Present:    true,
			Event:      row.Event,
			Source:     row.Source,
			Stage:      row.Stage,
			Seconds:    row.SecondsSinceStart,
			Resolution: row.TimestampResolutionSeconds,
			Authority:  row.Authority,
			Detail:     row.Detail,
		}
	}
	return Milestone{}
}

func timelineBounds(timelines []PodTimeline) (min, max float64) {
	first := true
	for _, t := range timelines {
		for _, ms := range append(t.Milestones(), t.DialStarted, t.DeclaredWarm) {
			if !ms.Present {
				continue
			}
			if first {
				min, max, first = ms.Seconds, ms.Seconds, false
				continue
			}
			if ms.Seconds < min {
				min = ms.Seconds
			}
			if ms.Seconds > max {
				max = ms.Seconds
			}
		}
	}
	if first {
		return 0, 1
	}
	if min == max {
		max = min + 1
	}
	return min, max
}

// SignedGapLabel is GapLabel for the timeline chart's own cramped rows: an
// offset that may legitimately be negative, with its resolution in the
// shortest honest form.
//
// Signed because the dial starts before the pod is Ready, so a dial that
// declares warm before the Ready instant has a negative offset from it and
// a hardcoded "+" renders "+-3.20s". Compact because the label shares a
// fixed-width column with three others, and a label that overflows it is
// drawn across the bars it describes -- GapLabel's longer wording is for
// the table, which has room for it.
func SignedGapLabel(seconds, resolution float64) string {
	if resolution > 0 {
		return fmt.Sprintf("%+.2fs ±%.3gs", seconds, resolution)
	}
	return fmt.Sprintf("%+.2fs (resolution not stated)", seconds)
}

// GapLabel renders a gap with the resolution it is known to. Nowhere on
// the page is a gap quoted without it: a Ready-to-warmed gap read off two
// timestamps that are each only accurate to a second is not the same
// figure as one read off two that are accurate to a millisecond, and a
// reader has to see which they have.
func GapLabel(seconds, resolution float64) string {
	if resolution > 0 {
		return fmt.Sprintf("%.2fs (±%.3gs resolution)", seconds, resolution)
	}
	return fmt.Sprintf("%.2fs (resolution not stated in the file)", seconds)
}
