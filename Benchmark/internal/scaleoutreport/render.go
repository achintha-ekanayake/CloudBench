package scaleoutreport

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"math"
	"strconv"
	"strings"
	"time"

	"cloudbench/internal/scaleout"
	"cloudbench/internal/warmup"
)

//go:embed report.gohtml
var templateFS embed.FS

// The page is one file and stays one file. No <script>, no <link>, no
// <img src>, no @import, no web font: a report is read on a laptop with
// the network off months after the run, and a CDN reference would turn the
// run's evidence into a dead page (SPEC-autoscaler-readiness non-goals: "a
// self-contained HTML file"). The stylesheet is inline in the template and
// every chart is hand-built SVG, because the module has no charting
// library and acquiring one for a report would be a new module
// requirement.
var pageTemplate = template.Must(template.New("report.gohtml").Funcs(template.FuncMap{
	"f2":  func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) },
	"f3":  func(v float64) string { return strconv.FormatFloat(v, 'f', 3, 64) },
	"g4":  func(v float64) string { return strconv.FormatFloat(v, 'g', 4, 64) },
	"gap": GapLabel,
	// outcomeLabel draws the distinctions the frozen Boundaries require --
	// never-warmed has no gap, pod-gone is not the same finding -- so the
	// page builds that cell from it rather than assembling the pair inline
	// and losing the sentences.
	"outcome": outcomeLabel,
	// code renders a `backticked` span as the <code> the rest of the page
	// uses, so a sentence assembled in Go marks up its field names the same
	// way a sentence written in the template does.
	"code": codeSpans,
}).ParseFS(templateFS, "report.gohtml"))

// palette is the per-pod colour cycle. Each pod keeps its colour in every
// chart on the page, which is the only thing that makes three charts of
// the same run readable together.
var palette = []string{"#1f6fb2", "#c23030", "#2e7d32", "#7b4fa8", "#b26a00", "#00707f", "#8c564b", "#b5457f"}

func colorFor(index int) string { return palette[index%len(palette)] }

// axisTick is one labelled gridline, with Pos already in SVG user units.
type axisTick struct {
	Pos   float64
	Label string
}

// svgSeries is one pod's drawn line: one path per unbroken segment, so a
// gap in the evidence is a gap in the line.
type svgSeries struct {
	Pod     string
	Color   string
	Paths   []string
	Dots    []svgDot
	Summary string
}

type svgDot struct {
	X, Y  float64
	Title string
}

// lineChart is a complete chart, laid out in SVG user units.
type lineChart struct {
	ID          string
	Title       string
	Subtitle    string
	YLabel      string
	YLabelY     float64
	XLabel      string
	Note        string
	Width       float64
	Height      float64
	PlotX       float64
	PlotY       float64
	PlotW       float64
	PlotH       float64
	XTicks      []axisTick
	YTicks      []axisTick
	Series      []svgSeries
	Rules       []axisTick
	Empty       bool
	EmptyReason string
}

func (c lineChart) PlotRight() float64  { return c.PlotX + c.PlotW }
func (c lineChart) PlotBottom() float64 { return c.PlotY + c.PlotH }

// timelineBar is one stage a pod spent time in. Y is the row's own
// baseline, carried on the bar so the template needs no arithmetic of its
// own -- every coordinate on this page is computed in Go.
type timelineBar struct {
	X, W, Y float64
	Class   string
	Title   string
}

type timelineMarker struct {
	X, Y  float64
	Label string
	Class string
	Title string
}

type timelineRow struct {
	Pod      string
	Color    string
	Y        float64
	Bars     []timelineBar
	Markers  []timelineMarker
	Outcome  string
	Gap      string
	Declared string
}

type timelineChart struct {
	Width      float64
	Height     float64
	PlotX      float64
	PlotY      float64
	PlotW      float64
	RowH       float64
	XTicks     []axisTick
	Rows       []timelineRow
	BarH       float64
	Zero       float64
	HasAnyZero bool
}

func (c timelineChart) PlotRight() float64  { return c.PlotX + c.PlotW }
func (c timelineChart) PlotBottom() float64 { return c.PlotY + float64(len(c.Rows))*c.RowH }

// page is the whole view handed to the template.
type page struct {
	Title       string
	Generated   string
	Run         *Run
	Model       *Model
	Sensitivity *Sensitivity
	SeriesChart []lineChart
	Timeline    timelineChart
	SweepChart  []lineChart
	Legend      []svgSeries
	PodCount    int
	EventCount  int
	SampleCount int
	RoundCount  int
	StartLabel  string
	SpanLabel   string
	Deferred    string
}

// Render writes the complete page to w. Nothing is written until the whole
// template has rendered, which is the caller's contract with
// cmd/scaleout-report: a refusal must leave no partial HTML behind.
//
// A nil sens is treated as "the view was never built", which is what the
// page says. The exported signature permits nil, and half the page used to
// render before the template dereferenced it and failed -- so the nil case
// is handled rather than documented as forbidden.
func Render(w io.Writer, model *Model, sens *Sensitivity) error {
	if sens == nil {
		sens = &Sensitivity{Reason: "This view was not built for this page, so there is nothing to report about the gap's sensitivity to the thresholds. Nothing else here depends on it."}
	}
	p := buildPage(model, sens)
	var buf strings.Builder
	if err := pageTemplate.Execute(&buf, p); err != nil {
		return fmt.Errorf("render report: %w", err)
	}
	if _, err := io.WriteString(w, buf.String()); err != nil {
		return fmt.Errorf("write report: %w", err)
	}
	return nil
}

func buildPage(model *Model, sens *Sensitivity) page {
	run := model.Run
	p := page{
		Title:       fmt.Sprintf("Scale-out timeline — %s", run.Service),
		Generated:   time.Now().UTC().Format(time.RFC3339),
		Run:         run,
		Model:       model,
		Sensitivity: sens,
		PodCount:    len(run.Pods),
		EventCount:  len(run.Events),
		SampleCount: len(run.Samples),
		RoundCount:  len(run.Rounds),
		StartLabel:  run.Start.Format(time.RFC3339),
		Deferred:    "The dial-overlay view — the dial's configured curve drawn against the measured one — is deliberately not on this page. It is deferred and logged in _bmad-output/implementation-artifacts/deferred-work.md; the overlay artifacts under Benchmark/calibration/overlays/ carry the comparison in the meantime. Nothing here normalises a capacity fraction: that definition lives once, in calibration/derive-preset.py.",
	}

	minT, maxT := sampleTimeBounds(run)
	p.SpanLabel = fmt.Sprintf("%.1fs to %.1fs since start", minT, maxT)

	for _, set := range model.SeriesSet {
		p.SeriesChart = append(p.SeriesChart, seriesChart(set))
	}
	p.Timeline = buildTimelineChart(model, minT, maxT)
	if sens != nil && sens.Available {
		for _, sw := range sens.Sweeps {
			p.SweepChart = append(p.SweepChart, sweepChart(sw, gapResolution(model, sens)))
		}
	}
	for i, pod := range run.Pods {
		p.Legend = append(p.Legend, svgSeries{Pod: pod, Color: colorFor(i)})
	}
	return p
}

// gapResolution is the figure the run's own files state its gaps are known
// to: a measured warmed row's resolution where there is one, and the
// sampling cadence otherwise, since that is what a replayed latch is
// observed at.
func gapResolution(model *Model, sens *Sensitivity) float64 {
	for _, t := range model.Timelines {
		if t.Outcome.HasGap && t.Outcome.GapResolution > 0 {
			return t.Outcome.GapResolution
		}
	}
	return sens.IntervalSeconds
}

const (
	chartW     = 960.0
	chartH     = 300.0
	plotLeft   = 86.0
	plotTop    = 16.0
	plotRight  = 26.0
	plotBottom = 46.0
)

func seriesChart(set SeriesSet) lineChart {
	c := lineChart{
		ID:       set.Field,
		Title:    set.Title,
		Subtitle: set.Field,
		YLabel:   set.Unit,
		XLabel:   "seconds since run start",
		Note:     set.Note,
		Width:    chartW,
		Height:   chartH,
		PlotX:    plotLeft,
		PlotY:    plotTop,
		PlotW:    chartW - plotLeft - plotRight,
		PlotH:    chartH - plotTop - plotBottom,
	}
	c.YLabelY = c.PlotY + c.PlotH/2
	if set.Empty {
		c.Empty = true
		c.EmptyReason = "No tick in this run produced a derivable figure for this quantity, so there is nothing to draw. Every row was either an unscrapable tick or a -1."
		return c
	}

	yLo, yHi := paddedRange(set.Min, set.Max)
	xLo, xHi := set.MinT, set.MaxT
	if xHi <= xLo {
		xHi = xLo + 1
	}
	sx := scaler(xLo, xHi, c.PlotX, c.PlotX+c.PlotW)
	sy := scaler(yLo, yHi, c.PlotY+c.PlotH, c.PlotY)

	for _, t := range niceTicks(xLo, xHi, 8) {
		c.XTicks = append(c.XTicks, axisTick{Pos: sx(t), Label: formatTick(t)})
	}
	for _, t := range niceTicks(yLo, yHi, 5) {
		c.YTicks = append(c.YTicks, axisTick{Pos: sy(t), Label: formatTick(t)})
	}

	for _, s := range set.Series {
		drawn := svgSeries{Pod: s.Pod, Color: colorFor(s.Index)}
		drawn.Summary = fmt.Sprintf("%d of %d ticks plotted; %d broken (%d unscrapable)", s.Plotted, s.Ticks, s.Broken, s.Errors)
		for _, seg := range s.Segments {
			if len(seg.Points) == 1 {
				// A single derivable tick between two breaks has no line
				// to draw, so it is drawn as a point. Dropping it would
				// hide the only evidence that stretch produced.
				drawn.Dots = append(drawn.Dots, svgDot{
					X:     sx(seg.Points[0].T),
					Y:     sy(seg.Points[0].V),
					Title: fmt.Sprintf("%s at %.2fs: %.4g (isolated tick between two breaks)", s.Pod, seg.Points[0].T, seg.Points[0].V),
				})
				continue
			}
			if d := pathFor(seg.Points, sx, sy); d != "" {
				drawn.Paths = append(drawn.Paths, d)
			}
		}
		c.Series = append(c.Series, drawn)
	}
	return c
}

// sweepChart draws one epsilon axis. resolution is the figure every gap on
// it is known to, carried into the subtitle so the chart quotes it the way
// every other gap on the page does.
func sweepChart(sw Sweep, resolution float64) lineChart {
	resolutionSuffix := fmt.Sprintf("; every gap on this chart is known to ±%.4gs", resolution)
	if resolution <= 0 {
		resolutionSuffix = "; the run's files state no resolution for these gaps"
	}
	c := lineChart{
		ID:       sw.Axis,
		Title:    sw.Title,
		Subtitle: sw.Held + resolutionSuffix,
		YLabel:   "Ready-to-warmed gap (s)",
		XLabel:   sw.Axis,
		Width:    chartW,
		Height:   chartH,
		PlotX:    plotLeft,
		PlotY:    plotTop,
		PlotW:    chartW - plotLeft - plotRight,
		PlotH:    chartH - plotTop - plotBottom,
	}
	c.YLabelY = c.PlotY + c.PlotH/2
	if sw.Empty || len(sw.Points) == 0 {
		c.Empty = true
		c.EmptyReason = "No pod latched warm at any point of this sweep, so there is no gap to plot at any threshold. That is a finding about the run, not a missing chart."
		return c
	}

	xLo, xHi := sw.Points[0].Epsilon, sw.Points[0].Epsilon
	for _, pt := range sw.Points {
		xLo, xHi = math.Min(xLo, pt.Epsilon), math.Max(xHi, pt.Epsilon)
	}
	if xHi <= xLo {
		xLo, xHi = xLo-0.5, xHi+0.5
	}
	yLo, yHi := paddedRange(sw.MinGap, sw.MaxGap)
	sx := scaler(xLo, xHi, c.PlotX, c.PlotX+c.PlotW)
	sy := scaler(yLo, yHi, c.PlotY+c.PlotH, c.PlotY)

	for _, pt := range sw.Points {
		c.XTicks = append(c.XTicks, axisTick{Pos: sx(pt.Epsilon), Label: strconv.FormatFloat(pt.Epsilon, 'g', 3, 64)})
	}
	for _, t := range niceTicks(yLo, yHi, 5) {
		c.YTicks = append(c.YTicks, axisTick{Pos: sy(t), Label: formatTick(t)})
	}

	// Per pod, one path per unbroken run of epsilons the pod warmed at.
	for i, pod := range sw.Pods {
		drawn := svgSeries{Pod: pod, Color: colorFor(indexOfPodInGaps(sw, i))}
		var cur []Point
		warmedAt, total := 0, 0
		flush := func() {
			if len(cur) == 1 {
				drawn.Dots = append(drawn.Dots, svgDot{X: sx(cur[0].T), Y: sy(cur[0].V), Title: fmt.Sprintf("%s: %.2fs gap at %s %.4g", pod, cur[0].V, sw.Axis, cur[0].T)})
			} else if len(cur) > 1 {
				drawn.Paths = append(drawn.Paths, pathFor(cur, sx, sy))
			}
			cur = nil
		}
		for _, pt := range sw.Points {
			total++
			g := pt.Gaps[i]
			if !g.Warmed {
				flush()
				continue
			}
			warmedAt++
			cur = append(cur, Point{T: pt.Epsilon, V: g.GapSeconds})
		}
		flush()
		drawn.Summary = fmt.Sprintf("latched warm at %d of %d swept values", warmedAt, total)
		c.Series = append(c.Series, drawn)
	}

	for _, pt := range sw.Points {
		if pt.IsCentre {
			c.Rules = append(c.Rules, axisTick{Pos: sx(pt.Epsilon), Label: fmt.Sprintf("artifact: %.4g", pt.Epsilon)})
		}
	}
	return c
}

// indexOfPodInGaps recovers the pod's colour index from the sweep's own
// gap rows, which carry it from the run's sorted pod list.
func indexOfPodInGaps(sw Sweep, i int) int {
	for _, pt := range sw.Points {
		if i < len(pt.Gaps) {
			return pt.Gaps[i].Index
		}
	}
	return i
}

const (
	timelineRowH  = 66.0
	timelinePlotX = 300.0
	// barOffset centres the stage bar inside its row, leaving the rows
	// above and below it clear of the markers drawn on the same baseline.
	barOffset = 6.0
	barHeight = 14.0
)

// buildTimelineChart lays out the per-pod timeline. runStart and runEnd are
// the recording's own span, taken from the sample file rather than from the
// milestones: the page's prose invites the reader to compare this chart
// with the series above it, so an axis that stopped at the last milestone
// would drop the rest of the recording -- on the acceptance run, the last
// ~980s of 1500. runEnd is also what every "to run end" bar's duration is
// quoted from, and a padded axis bound there would state a run end that
// never happened as fact in a tooltip.
func buildTimelineChart(model *Model, runStart, runEnd float64) timelineChart {
	rows := model.Timelines
	c := timelineChart{
		Width:  chartW,
		Height: plotTop + float64(len(rows))*timelineRowH + plotBottom,
		PlotX:  timelinePlotX,
		PlotY:  plotTop,
		PlotW:  chartW - timelinePlotX - plotRight,
		RowH:   timelineRowH,
		BarH:   barHeight,
	}
	// A milestone can fall outside the sample span -- a pod created before
	// the first tick, or the dial's declared line -- so the axis covers
	// both the recording and every event drawn on it.
	lo := math.Min(runStart, model.TimelineMin)
	hi := math.Max(runEnd, model.TimelineMax)
	lo, hi = paddedRange(lo, hi)
	sx := scaler(lo, hi, c.PlotX, c.PlotX+c.PlotW)
	for _, t := range niceTicks(lo, hi, 8) {
		c.XTicks = append(c.XTicks, axisTick{Pos: sx(t), Label: formatTick(t)})
	}
	if lo <= 0 && hi >= 0 {
		c.Zero, c.HasAnyZero = sx(0), true
	}

	for i, t := range rows {
		row := timelineRow{Pod: t.Pod, Color: colorFor(t.Index), Y: c.PlotY + float64(i)*c.RowH}
		row.Bars = stageBars(t, runEnd, sx)
		for i := range row.Bars {
			row.Bars[i].Y = row.Y + barOffset
		}
		for _, ms := range t.Milestones() {
			if !ms.Present {
				continue
			}
			row.Markers = append(row.Markers, timelineMarker{
				Y:     row.Y + barOffset + barHeight/2,
				X:     sx(ms.Seconds),
				Label: markerGlyph(ms.Event),
				Class: "m-" + ms.Event,
				Title: fmt.Sprintf("%s at %+.2fs — stage %s, %s, resolution ±%.3gs%s", ms.Event, ms.Seconds, ms.Stage, ms.Pair(), ms.Resolution, authoritySuffix(ms)),
			})
		}
		if t.DialStarted.Present {
			row.Markers = append(row.Markers, timelineMarker{
				Y: row.Y + barOffset + barHeight/2,
				X: sx(t.DialStarted.Seconds), Label: "d", Class: "m-declared",
				Title: fmt.Sprintf("dial-started at %+.2fs — %s (the dial's own clock, not the pod's Ready instant)", t.DialStarted.Seconds, t.DialStarted.Pair()),
			})
		}
		if t.DeclaredWarm.Present {
			row.Markers = append(row.Markers, timelineMarker{
				Y: row.Y + barOffset + barHeight/2,
				X: sx(t.DeclaredWarm.Seconds), Label: "D", Class: "m-declared",
				Title: fmt.Sprintf("the dial's declared warm at %+.2fs — %s. A declared marker, shown beside the measured verdict and never in place of it (AD-24).", t.DeclaredWarm.Seconds, t.DeclaredWarm.Pair()),
			})
		}
		// The short form here and the full sentence in the table below:
		// the left column of this chart is 300 user units wide, and a label
		// that overflows it would be drawn across the bars it describes.
		row.Outcome = shortOutcomeLabel(t.Outcome)
		if t.Outcome.HasGap {
			row.Gap = "Ready→warmed " + GapLabel(t.Outcome.GapSeconds, t.Outcome.GapResolution)
		}
		if t.HasDeclaredGap {
			row.Declared = "dial declared " + SignedGapLabel(t.DeclaredGap, t.DeclaredGapResolution)
			if t.Outcome.HasGap {
				row.Declared += fmt.Sprintf(" (%+.2fs vs measured)", t.DeclaredVsMeasured)
			}
		}
		c.Rows = append(c.Rows, row)
	}
	return c
}

// stageBars draws the span a pod spent in each stage. Each bar runs from
// the event that begins the stage to the event that ends it, so an absent
// event leaves its bar out rather than guessing a boundary.
func stageBars(t PodTimeline, end float64, sx func(float64) float64) []timelineBar {
	var bars []timelineBar
	add := func(from, to Milestone, class, label string) {
		if !from.Present || !to.Present || to.Seconds <= from.Seconds {
			return
		}
		x1, x2 := sx(from.Seconds), sx(to.Seconds)
		title := fmt.Sprintf("%s: %.2fs (%s to %s)", label, to.Seconds-from.Seconds, from.Event, to.Event)
		if class == "s-assumed" {
			title = fmt.Sprintf("%s: %.2fs (%s to %s) — this pod was treated as warm because it was already serving before the run began; nothing about it was measured warming", label, to.Seconds-from.Seconds, from.Event, to.Event)
		}
		bars = append(bars, timelineBar{X: x1, W: x2 - x1, Class: class, Title: title})
	}
	add(t.Created, t.Scheduled, "s-pending", warmup.StagePending)
	add(t.Scheduled, t.Ready, "s-starting", warmup.StageStarting)
	switch t.Outcome.Kind {
	case scaleout.EventWarmed:
		add(t.Ready, t.Outcome.Milestone, "s-warming", warmup.StageReadyWarming)
		add(t.Outcome.Milestone, Milestone{Present: true, Seconds: end, Event: "run end"}, "s-warm", warmup.StageWarm)
	case scaleout.EventWarmAtStart:
		// Drawn from Ready rather than from the row's own timestamp, and
		// in its own class, because the claim is "this pod was already
		// serving before the run began" -- not "it warmed at +1s, which
		// is merely the first tick it reported a sample on. The class is
		// not s-warm: no warming transition was observed here, so the bar
		// must not read as a measured one (AD-24).
		add(t.Ready, Milestone{Present: true, Seconds: end, Event: "run end"}, "s-assumed", "warm (assumed, not observed)")
	default:
		add(t.Ready, Milestone{Present: true, Seconds: end, Event: "run end"}, "s-warming", warmup.StageReadyWarming)
	}
	return bars
}

func markerGlyph(event string) string {
	switch event {
	case scaleout.EventCreated:
		return "c"
	case scaleout.EventScheduled:
		return "s"
	case scaleout.EventContainersStarted:
		return "k"
	case scaleout.EventReady:
		return "R"
	case scaleout.EventWarmed:
		return "W"
	case scaleout.EventWarmAtStart:
		return "A"
	case scaleout.EventNeverWarmed:
		return "N"
	case scaleout.EventPodGone:
		return "X"
	default:
		return "?"
	}
}

func authoritySuffix(ms Milestone) string {
	if ms.Authority == "" {
		return ""
	}
	return ", judged against " + ms.Authority
}

// shortOutcomeLabel is the timeline's own label: the event+source pair and
// nothing more, because the row has 300 user units for it. outcomeLabel's
// full sentence is in the table beneath the chart.
func shortOutcomeLabel(o Outcome) string {
	if o.Kind == "" {
		return "no close-out row"
	}
	return o.Event + " + " + o.Source
}

// outcomeLabel names the outcome by its event+source pair, which is the
// rule the whole page is read under. The four outcomes are not shades of
// one another, so each gets its own sentence rather than a shared one with
// a qualifier.
func outcomeLabel(o Outcome) string {
	switch o.Kind {
	case scaleout.EventWarmed:
		return "warmed — measured verdict (" + o.PairMarkup() + ")"
	case scaleout.EventWarmAtStart:
		return "warm at start — assumed, not observed (" + o.PairMarkup() + "): no warming transition and no gap"
	case scaleout.EventNeverWarmed:
		return "never warmed (" + o.PairMarkup() + "): the run ended with this pod still ready-warming, so it has no gap"
	case scaleout.EventPodGone:
		return "pod gone (" + o.PairMarkup() + "): observed earlier in the run and no longer present; not the same finding as never-warmed"
	default:
		return "no close-out row for this pod in the events file"
	}
}

// pathFor turns one segment into an SVG path, dropping a point whose
// rounded position repeats the previous one's. The dropped points are
// invisible by construction -- they land on the same hundredth of a user
// unit -- and a flat series at a one-second cadence is most of a long
// run's rows.
func pathFor(points []Point, sx, sy func(float64) float64) string {
	var b strings.Builder
	last := ""
	for i, pt := range points {
		x := strconv.FormatFloat(sx(pt.T), 'f', 2, 64)
		y := strconv.FormatFloat(sy(pt.V), 'f', 2, 64)
		coord := x + "," + y
		if coord == last && i != len(points)-1 {
			continue
		}
		if b.Len() == 0 {
			b.WriteString("M")
		} else {
			b.WriteString(" L")
		}
		b.WriteString(coord)
		last = coord
	}
	return b.String()
}

func scaler(lo, hi, to0, to1 float64) func(float64) float64 {
	span := hi - lo
	if span == 0 {
		span = 1
	}
	return func(v float64) float64 { return to0 + (v-lo)/span*(to1-to0) }
}

// noiseFloor is the relative span below which a range is treated as flat.
//
// A real run produced the case this exists for: a pod's whole p95 series
// read 4.749999999999999 or 4.75 and nothing else, because the figure is
// an interpolation artifact of internal/metricsmw's first histogram
// bucket. That is a span of 2e-16 against a value of 4.75 -- one part in
// 1e16, which is the last bit of a float64 and not a measurement. Scaling
// it to the full height of a chart would draw a dramatic curve out of
// representation error, and the axis arithmetic underneath could not
// survive it either: a tick step of 2.5e-16 added to 4.75 rounds straight
// back to 4.75, so the tick loop never advanced and the tool hung.
//
// One part in a billion is many orders of magnitude above that and far
// below any variation these instruments can resolve, so a series inside it
// renders flat, which is what it is.
const noiseFloor = 1e-9

// paddedRange widens a data range by 5% so a line does not sit on the
// axis, and widens a degenerate range to something drawable.
func paddedRange(lo, hi float64) (float64, float64) {
	if hi < lo {
		lo, hi = hi, lo
	}
	span := hi - lo
	magnitude := math.Max(math.Abs(lo), math.Abs(hi))
	if span <= magnitude*noiseFloor {
		if magnitude == 0 {
			return -1, 1
		}
		pad := magnitude * 0.1
		return lo - pad, hi + pad
	}
	pad := span * 0.05
	return lo - pad, hi + pad
}

// niceTicks picks round values inside [lo, hi].
func niceTicks(lo, hi float64, want int) []float64 {
	if want < 2 {
		want = 2
	}
	span := hi - lo
	if span <= 0 {
		return []float64{lo}
	}
	raw := span / float64(want)
	mag := math.Pow(10, math.Floor(math.Log10(raw)))
	step := mag
	for _, m := range []float64{1, 2, 2.5, 5, 10} {
		if mag*m >= raw {
			step = mag * m
			break
		}
	}
	start := math.Ceil(lo/step) * step
	// A step too small to change the value it is added to never terminates.
	// paddedRange's noise floor is what stops that arising, and this is the
	// second line of defence: an axis is a presentation detail, and no
	// presentation detail may be able to hang the tool. The iteration cap
	// is the same guarantee from the other side.
	if start+step == start {
		return []float64{lo, hi}
	}
	maxTicks := want * 10
	var out []float64
	for v := start; v <= hi+step/1e6 && len(out) < maxTicks; v += step {
		// Snap to the step so accumulated float error does not print
		// 199.99999999 on an axis.
		out = append(out, math.Round(v/step)*step)
	}
	return out
}

func formatTick(v float64) string {
	if v == math.Trunc(v) && math.Abs(v) < 1e7 {
		return strconv.FormatFloat(v, 'f', 0, 64)
	}
	return strconv.FormatFloat(v, 'g', 4, 64)
}

// codeSpans turns the `backticked` spans of a sentence assembled in Go
// into the <code> markup the template uses everywhere else, escaping
// everything around them. Without it a limit reading "`window` governs..."
// renders its backticks literally, which is the one place on the page
// where a field name does not look like a field name.
//
// Written here rather than reached for from a Markdown library because one
// construct is all this needs, and a dependency for it would be the new
// module requirement this page is not allowed to add.
func codeSpans(s string) template.HTML {
	var b strings.Builder
	parts := strings.Split(s, "`")
	for i, part := range parts {
		// Odd indexes are between a pair of backticks. An unterminated
		// final span is escaped as plain text rather than left to open a
		// tag that never closes.
		if i%2 == 1 && i != len(parts)-1 {
			b.WriteString("<code>")
			b.WriteString(template.HTMLEscapeString(part))
			b.WriteString("</code>")
			continue
		}
		if i%2 == 1 {
			b.WriteString(template.HTMLEscapeString("`" + part))
			continue
		}
		b.WriteString(template.HTMLEscapeString(part))
	}
	return template.HTML(b.String())
}
