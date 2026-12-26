package scaleoutreport

import (
	"encoding/xml"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

// externalReference is anything that would make the page reach the network
// when it is opened. There must be none: a run's evidence is read on a
// laptop with the network off months later, and a CDN reference would turn
// it into a dead page.
var externalReference = regexp.MustCompile(`(?i)<script|<link\b|<img\b|<iframe|<object|<embed\b|\bsrc\s*=|@import|url\(|https?://|//cdn`)

func renderRealRun(t *testing.T, thresholds string) string {
	t.Helper()
	run := loadRealRun(t)
	model := Build(run)
	sens := BuildSensitivity(run, model, thresholds)
	var out strings.Builder
	if err := Render(&out, model, sens); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return out.String()
}

func TestRender_IsSelfContained(t *testing.T) {
	page := renderRealRun(t, realThresholds)
	if got := externalReference.FindString(page); got != "" {
		t.Fatalf("the page references something external (%q): it must open offline with no request of any kind", got)
	}
	if !strings.Contains(page, "<!DOCTYPE html>") {
		t.Fatal("no doctype: the page would render in quirks mode")
	}
	if !strings.Contains(page, "<style>") {
		t.Fatal("the stylesheet must be inline, not linked")
	}
}

// Every chart is hand-built SVG, so its well-formedness is this package's
// responsibility and not a library's.
func TestRender_EverySVGIsWellFormed(t *testing.T) {
	page := renderRealRun(t, realThresholds)
	svgs := regexp.MustCompile(`(?s)<svg\b.*?</svg>`).FindAllString(page, -1)
	// Three series charts, the timeline, and one chart per swept epsilon.
	if len(svgs) != 6 {
		t.Fatalf("got %d charts, want 6", len(svgs))
	}
	for i, svg := range svgs {
		if err := xml.Unmarshal([]byte(svg), new(struct{})); err != nil {
			t.Fatalf("chart %d is not well-formed XML: %v", i, err)
		}
	}
}

// Every coordinate on every chart is computed in Go, so nothing but this
// package can keep the marks inside the box they are drawn in. There is no
// browser in this environment to look at the page, which is exactly why
// the geometry is asserted rather than eyeballed.
func TestRender_EveryMarkStaysInsideItsViewBox(t *testing.T) {
	page := renderRealRun(t, realThresholds)
	svgs := regexp.MustCompile(`(?s)<svg\b[^>]*viewBox="([^"]+)"[^>]*>(.*?)</svg>`).FindAllStringSubmatch(page, -1)
	if len(svgs) != 6 {
		t.Fatalf("got %d charts with a viewBox, want 6", len(svgs))
	}
	coord := regexp.MustCompile(`-?\d+(?:\.\d+)?`)
	for i, svg := range svgs {
		box := coord.FindAllString(svg[1], -1)
		if len(box) != 4 {
			t.Fatalf("chart %d viewBox %q", i, svg[1])
		}
		width, height := mustFloat(t, box[2]), mustFloat(t, box[3])
		body := svg[2]

		var marks int
		check := func(what string, x, y float64) {
			marks++
			if x < 0 || x > width || y < 0 || y > height {
				t.Fatalf("chart %d: %s at (%v, %v) falls outside its %vx%v viewBox", i, what, x, y, width, height)
			}
		}
		for _, d := range regexp.MustCompile(`<path class="line" d="([^"]+)"`).FindAllStringSubmatch(body, -1) {
			for _, pt := range regexp.MustCompile(`(-?\d+(?:\.\d+)?),(-?\d+(?:\.\d+)?)`).FindAllStringSubmatch(d[1], -1) {
				check("a path point", mustFloat(t, pt[1]), mustFloat(t, pt[2]))
			}
		}
		for _, c := range regexp.MustCompile(`<circle[^>]*cx="(-?[\d.]+)" cy="(-?[\d.]+)"`).FindAllStringSubmatch(body, -1) {
			check("a circle", mustFloat(t, c[1]), mustFloat(t, c[2]))
		}
		for _, r := range regexp.MustCompile(`<rect[^>]*x="(-?[\d.]+)" y="(-?[\d.]+)" width="(-?[\d.]+)" height="(-?[\d.]+)"`).FindAllStringSubmatch(body, -1) {
			x, y := mustFloat(t, r[1]), mustFloat(t, r[2])
			check("a bar's near corner", x, y)
			check("a bar's far corner", x+mustFloat(t, r[3]), y+mustFloat(t, r[4]))
		}
		if marks == 0 {
			t.Fatalf("chart %d has nothing drawn in it, so this assertion proved nothing", i)
		}
	}
}

// The timeline's left column is a fixed width of SVG user units, and every
// label in it is assembled in Go. A label that overflows is drawn across
// the bars it describes.
func TestRender_TimelineLabelsFitTheirColumn(t *testing.T) {
	page := renderRealRun(t, realThresholds)
	body := regexp.MustCompile(`(?s)<svg class="timeline".*?</svg>`).FindString(page)
	if body == "" {
		t.Fatal("no timeline chart on the page")
	}
	// The widths the stylesheet sets for the two classes in that column,
	// at a conservative per-character width for a proportional face.
	perChar := map[string]float64{"pod": 7.2, "meta": 5.6}
	labels := regexp.MustCompile(`<text class="(pod|meta)" x="0"[^>]*>([^<]*)</text>`).FindAllStringSubmatch(body, -1)
	if len(labels) == 0 {
		t.Fatal("no left-column labels found, so this assertion proved nothing")
	}
	for _, m := range labels {
		// Entities are one glyph, not their escaped spelling.
		text := html.UnescapeString(m[2])
		if width := float64(len([]rune(text))) * perChar[m[1]]; width > timelinePlotX {
			t.Fatalf("label %q is about %.0f user units wide against a %.0f-unit column: it would be drawn over the bars", text, width, timelinePlotX)
		}
	}
}

func mustFloat(t *testing.T, s string) float64 {
	t.Helper()
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		t.Fatalf("parse %q: %v", s, err)
	}
	return v
}

// The dial's claim about itself appears beside the measured verdict, and
// the page says which is which. Reading the declared row as the verdict is
// what turns a dial-on check back into a circular one.
func TestRender_ShowsTheDeclaredMarkerBesideTheMeasuredVerdict(t *testing.T) {
	page := renderRealRun(t, realThresholds)
	for _, want := range []string{
		"<code>warmed</code> + <code>measured</code>",
		"source: declared",
		"never in place of it",
		"median-warm-pod",
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("the page does not carry %q", want)
		}
	}
	// The measured gap and its resolution, quoted together.
	if !strings.Contains(page, "400.73s (±1s resolution)") {
		t.Fatal("the measured Ready-to-warmed gap is not quoted with its resolution")
	}
	// The dial's own figure, shown as a comparison and not as the verdict.
	if !strings.Contains(page, "-28.67s against the measured gap") {
		t.Fatal("the declared marker is not shown against the measured gap")
	}
}

// All four views are on the page, and the one the story deferred is named
// as deferred rather than quietly absent.
func TestRender_CarriesFourViewsAndNamesTheDeferredOne(t *testing.T) {
	page := renderRealRun(t, realThresholds)
	for _, want := range []string{
		"1. Served rate per CPU against time since start",
		"2. Latency and CPU against time since start",
		"3. Per-pod timeline",
		"4. Ready-to-warmed gap against the warmed thresholds",
		"deferred-work.md",
		"derive-preset.py",
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("the page does not carry %q", want)
		}
	}
	// No normalised capacity curve is computed here, so no view may claim
	// one.
	if strings.Contains(page, "capacity fraction</h2") {
		t.Fatal("the page must not present a normalised capacity curve it does not compute")
	}
}

// Without the artifact the series and timeline still render and the
// sensitivity view states what it needs.
func TestRender_WithoutThresholds(t *testing.T) {
	page := renderRealRun(t, "")
	if !strings.Contains(page, "3. Per-pod timeline") {
		t.Fatal("the timeline must render without a threshold artifact")
	}
	if !strings.Contains(page, "--thresholds") {
		t.Fatal("the sensitivity view must say what it needs")
	}
	if strings.Contains(page, "Does the replay reproduce the recording?") {
		t.Fatal("no replay was run, so its cross-check table must not appear")
	}
	if got := externalReference.FindString(page); got != "" {
		t.Fatalf("external reference %q", got)
	}
}

// A collapsed run renders truthfully -- the series are drawn flat, the
// timeline reports never-warmed, and no gap or verdict is manufactured.
func TestRender_CollapsedRun(t *testing.T) {
	var samples strings.Builder
	for tick := 0; tick < 20; tick++ {
		samples.WriteString(sample("p1", float64(tick), 0.2, 0.002, 100, 4.75, "ready-warming", ""))
	}
	events := event("p1", "created", "pending", "measured", -5, 1) +
		event("p1", "scheduled", "starting", "measured", -5, 1) +
		event("p1", "containers-started", "starting", "measured", -4, 1) +
		event("p1", "ready", "ready-warming", "measured", 0, 1) +
		event("p1", "never-warmed", "ready-warming", "measured", 20, 1)
	eventsPath, samplesPath := writeRun(t, events, samples.String())
	run, err := LoadRun(eventsPath, samplesPath)
	if err != nil {
		t.Fatalf("LoadRun: %v", err)
	}
	model := Build(run)
	var out strings.Builder
	if err := Render(&out, model, BuildSensitivity(run, model, "")); err != nil {
		t.Fatalf("Render: %v", err)
	}
	page := out.String()
	if !strings.Contains(page, "never-warmed") {
		t.Fatal("the outcome is not reported")
	}
	if !strings.Contains(page, "carries no gap") {
		t.Fatal("a never-warmed pod must be shown as having no gap")
	}
	if strings.Contains(page, "Ready→warmed") {
		t.Fatal("no Ready-to-warmed gap may be drawn for a pod that never warmed")
	}
}

// A single derivable tick between two breaks has no line to draw and is
// drawn as a point: dropping it would hide the only evidence that stretch
// produced.
func TestSeriesChart_DrawsAnIsolatedTickAsAPoint(t *testing.T) {
	samples := sample("p1", 0, 0, 0, 0, 0, "ready-warming", "scrape failed") +
		sample("p1", 1, 100, 0.1, 1000, 5, "ready-warming", "") +
		sample("p1", 2, 0, 0, 0, 0, "ready-warming", "scrape failed")
	eventsPath, samplesPath := writeRun(t, event("p1", "ready", "ready-warming", "measured", 0, 1), samples)
	run, err := LoadRun(eventsPath, samplesPath)
	if err != nil {
		t.Fatalf("LoadRun: %v", err)
	}
	chart := seriesChart(setFor(t, Build(run), "served_rate_per_cpu"))
	if len(chart.Series) != 1 {
		t.Fatalf("got %d series", len(chart.Series))
	}
	if len(chart.Series[0].Paths) != 0 {
		t.Fatalf("a one-point segment has no path: %v", chart.Series[0].Paths)
	}
	if len(chart.Series[0].Dots) != 1 {
		t.Fatalf("got %d dots, want the isolated tick drawn as one", len(chart.Series[0].Dots))
	}
}

// A quantity no tick ever produced says so, rather than drawing an empty
// axis that reads as a flat zero.
func TestSeriesChart_EmptyQuantitySaysSo(t *testing.T) {
	samples := sample("p1", 0, -1, -1, -1, -1, "ready-warming", "") +
		sample("p1", 1, -1, -1, -1, -1, "ready-warming", "")
	eventsPath, samplesPath := writeRun(t, event("p1", "ready", "ready-warming", "measured", 0, 1), samples)
	run, err := LoadRun(eventsPath, samplesPath)
	if err != nil {
		t.Fatalf("LoadRun: %v", err)
	}
	chart := seriesChart(setFor(t, Build(run), "p95_latency_ms"))
	if !chart.Empty || !strings.Contains(chart.EmptyReason, "nothing to draw") {
		t.Fatalf("empty=%v reason=%q", chart.Empty, chart.EmptyReason)
	}
}

// A series whose values differ only in the last bit of a float64 is flat,
// and must render as flat.
//
// This is a regression test for a hang, not a cosmetic one. A committed
// real run -- a single-pod bootstrap whose whole p95 series reads
// 4.749999999999999 or 4.75, because the figure is an interpolation
// artifact of internal/metricsmw's first histogram bucket -- produced a
// span of 2e-16 against a value of 4.75. The tick step that falls out of
// that is 2.5e-16, which added to 4.75 rounds straight back to 4.75, so
// the axis loop never advanced and the tool never returned.
func TestPaddedRange_TreatsFloatNoiseAsFlat(t *testing.T) {
	lo, hi := paddedRange(4.749999999999999, 4.75)
	if hi-lo < 0.9 {
		t.Fatalf("range %v..%v: a 2e-16 span around 4.75 is representation error, not a measurement, and must widen to a readable flat axis", lo, hi)
	}
	ticks := niceTicks(lo, hi, 5)
	if len(ticks) == 0 || len(ticks) > 50 {
		t.Fatalf("got %d ticks", len(ticks))
	}

	// And the axis itself terminates whatever it is handed, because no
	// presentation detail may be able to hang the tool.
	if got := niceTicks(4.75, 4.75+2e-16, 8); len(got) == 0 || len(got) > 80 {
		t.Fatalf("niceTicks on a sub-ULP span returned %d values", len(got))
	}
	if got := niceTicks(1e300, 1e300+1, 8); len(got) == 0 || len(got) > 80 {
		t.Fatalf("niceTicks on a huge-magnitude span returned %d values", len(got))
	}
}

// committedRuns is the recorded-run fixture set, found by the recorder's
// own file naming.
//
// Deliberately NOT by run.json: that file is written by
// run-calibration.sh and not by the recorder, so a run recorded any other
// way does not have one, and this story's Code Map says not to depend on
// it. A test that skipped on its absence would silently test nothing if it
// were ever renamed.
func committedRuns(t *testing.T) []string {
	t.Helper()
	events, err := filepath.Glob("../../calibration/runs/*/scaleout-events-*.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	dirs := make([]string, 0, len(events))
	for _, path := range events {
		dirs = append(dirs, filepath.Dir(path))
	}
	return dirs
}

// Every committed run renders. The recordings under calibration/runs/ are
// the fixture set this story was given in place of a cluster, and they hold
// states no synthetic fixture would think of -- which is how the tick-loop
// hang above was found.
func TestRender_EveryCommittedRun(t *testing.T) {
	dirs := committedRuns(t)
	// The guard counts runs RENDERED, not directories globbed: a test that
	// can pass while rendering nothing is not a test.
	//
	// Three things a directory can be, conflated until 2026-12-23 when a
	// pinned count of "recordings" was really a count of directories:
	//
	//   attempted   -- a directory exists, perhaps holding only a partial
	//                  series. An interrupted run leaves samples and no
	//                  run.json, and such a directory is held outside
	//                  calibration/runs/ (diagnostics/non-citable/).
	//   recording   -- it has a run record AND a series, so it rendered.
	//                  That is what this count is of.
	//   measurement -- it is additionally a valid measurement of the
	//                  registered single-pod reference condition. Fewer
	//                  than the recordings: the 16 exploratory tuning runs
	//                  of 2026-12-22 recorded perfectly and measured two
	//                  pods sharing the rate. calibration/records.py's
	//                  classify_run is the authority on that distinction;
	//                  this test deliberately renders every RECORDING,
	//                  valid or not, because a defective recording is
	//                  exactly the shape a renderer must not crash on.
	//
	// 46 historical + 16 exploratory tuning + 1 corrected pilot
	// + 8 corrected tuning runs (2026-12-22 campaign) = 71.
	//
	// A FLOOR rather than an exact count, since 2026-12-23. The purpose this
	// check was written for is that the corpus "cannot drift to zero
	// unnoticed", and a floor serves that exactly. An exact pin additionally
	// catches unexpected ADDITIONS, which was worth having while the corpus
	// was static -- but the validation campaign adds 172 runs across many
	// sessions, so an exact pin would fail on every run of the gate for days
	// and would be bumped reflexively, which is worse than no pin at all.
	// Raise the floor when a campaign's evidence is committed.
	const fewestRecordings = 71
	if len(dirs) < fewestRecordings {
		t.Fatalf("found %d recordings under calibration/runs/, want at least %d -- this floor exists so the corpus cannot drift to zero unnoticed. A recording is a directory with BOTH a run record and a series; an attempted run with neither belongs in diagnostics/non-citable/, and a recording that is not a valid single-pod measurement still renders", len(dirs), fewestRecordings)
	}
	// Every directory here is a recording, not merely attempted: the
	// distinction is enforced, not just documented.
	var inFlight int
	for _, dir := range dirs {
		// A run happening RIGHT NOW carries .in-progress and has no record
		// yet. That is not an abandoned directory, and conflating the two
		// would either redden the gate for the length of a campaign or stop
		// it catching a harness that died before writing a record.
		if _, err := os.Stat(filepath.Join(dir, ".in-progress")); err == nil {
			inFlight++
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, "run.json")); err != nil {
			t.Errorf("%s is an attempted run, not a recording: it has no run record and no .in-progress marker, so its harness died before writing one. It cannot be attributed and does not belong under calibration/runs/", filepath.Base(dir))
		}
	}
	if inFlight > 0 {
		t.Logf("%d run(s) in flight, skipped", inFlight)
	}

	var rendered atomic.Int64
	for _, dir := range dirs {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			t.Parallel()
			events, samples, err := ResolveRunDir(dir)
			if err != nil {
				t.Fatalf("resolve: %v", err)
			}
			run, err := LoadRun(events, samples)
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			model := Build(run)
			var out strings.Builder
			if err := Render(&out, model, BuildSensitivity(run, model, realThresholds)); err != nil {
				t.Fatalf("render: %v", err)
			}
			if got := externalReference.FindString(out.String()); got != "" {
				t.Fatalf("external reference %q", got)
			}
			rendered.Add(1)
		})
	}
	// Runs after every parallel subtest has finished.
	t.Cleanup(func() {
		// Against the number DISCOVERED, not against a constant: every
		// recording found must render, which is the real invariant and the
		// one that survives the corpus growing.
		//
		// A RANGE, because a run can finish DURING the test: its record lands
		// after the discovery loop skipped it as in-flight but before its
		// subtest runs, so it renders and the count comes out one high. An
		// equality here failed exactly that way against a live campaign. The
		// floor still catches a recording that silently failed to render and
		// the ceiling still catches one rendered twice.
		lo := int64(len(dirs) - inFlight)
		hi := int64(len(dirs))
		if got := rendered.Load(); got < lo || got > hi {
			t.Errorf("rendered %d recordings, want between %d and %d (%d discovered, %d in flight)", got, lo, hi, len(dirs), inFlight)
		}
	})
}

// The timeline is bounded on the recording's own span, not on its last
// milestone. The page's prose invites the reader to compare this chart with
// the series above it, and the acceptance run's last milestone falls at
// ~519s of a ~1500s recording -- so a milestone-bounded axis would silently
// drop two thirds of the run from one of the two charts being compared.
func TestBuildTimelineChart_SpansTheWholeRecording(t *testing.T) {
	run := loadRealRun(t)
	model := Build(run)
	minT, maxT := sampleTimeBounds(run)
	if model.TimelineMax >= maxT-100 {
		t.Fatalf("fixture no longer exercises this: last milestone %vs against a recording ending at %vs", model.TimelineMax, maxT)
	}
	c := buildTimelineChart(model, minT, maxT)

	// The right-hand end of the axis must reach the end of the recording,
	// which is read off the tick labels because they are what a reader sees.
	var highest float64
	labels := make([]string, 0, len(c.XTicks))
	for _, tick := range c.XTicks {
		labels = append(labels, tick.Label)
		if v, err := strconv.ParseFloat(tick.Label, 64); err == nil && v > highest {
			highest = v
		}
	}
	if highest < maxT*0.9 {
		t.Fatalf("timeline ticks %v stop at %.0fs on a recording that runs to %.0fs", labels, highest, maxT)
	}

	// And every "to run end" bar quotes the real run end as its duration,
	// not the padded axis bound.
	var checked int
	for _, row := range c.Rows {
		for _, bar := range row.Bars {
			if !strings.Contains(bar.Title, "to run end") {
				continue
			}
			checked++
			// The bar's own duration, as its tooltip states it, must be
			// consistent with the recording's end rather than overshoot it.
			var secs float64
			if _, err := fmt.Sscanf(bar.Title[strings.Index(bar.Title, ": ")+2:], "%fs", &secs); err != nil {
				t.Fatalf("bar title %q does not state a duration", bar.Title)
			}
			if secs > maxT-model.TimelineMin+1 {
				t.Fatalf("bar %q quotes a duration longer than the whole recording", bar.Title)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no 'to run end' bar on the acceptance run, so this assertion proved nothing")
	}
}

// Each sweep point's authority reaches the page. A curve resting on the
// supplied baseline must not render indistinguishably from one resting on
// the live median of the pods beside the newcomer (Story 8.7, Finding 6).
func TestRender_SweepPointsCarryTheirAuthority(t *testing.T) {
	page := renderRealRun(t, realThresholds)
	if !strings.Contains(page, "400.73s · median-warm-pod") {
		t.Fatal("a sweep point's gap is on the page without the authority behind it")
	}
	if !strings.Contains(page, "Authorities seen on this axis") {
		t.Fatal("the sweep does not name the authorities its points rested on")
	}
	// And the load limit is disclosed once, in words, as a limit rather
	// than as a check this page pretends to perform.
	for _, want := range []string{
		"discloses rather than checks",
		"Neither JSONL file records the run",
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("the page does not disclose %q", want)
		}
	}
}

// Sentences assembled in Go mark up their field names the way sentences
// written in the template do, instead of printing backticks.
func TestCodeSpans(t *testing.T) {
	tests := []struct{ in, want string }{
		{"`window` governs derivation", "<code>window</code> governs derivation"},
		{"plain text", "plain text"},
		{"an unterminated `span", "an unterminated `span"},
		{"<script> is escaped", "&lt;script&gt; is escaped"},
		{"`<b>` is escaped inside a span too", "<code>&lt;b&gt;</code> is escaped inside a span too"},
	}
	for _, tc := range tests {
		if got := string(codeSpans(tc.in)); got != tc.want {
			t.Fatalf("codeSpans(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	page := renderRealRun(t, realThresholds)
	if strings.Contains(page, "`") || strings.Contains(page, "&#96;") {
		t.Fatal("the page renders a literal backtick somewhere; a field name should be a <code> span")
	}
}

// The dial starts before the pod is Ready, so a declared marker that
// precedes Ready has a negative offset from it -- and the sign comes from
// the number rather than from a hardcoded "+".
func TestSignedGapLabel_CarriesItsOwnSign(t *testing.T) {
	if got := SignedGapLabel(-3.2, 1); !strings.HasPrefix(got, "-3.20s") {
		t.Fatalf("SignedGapLabel(-3.2, 1) = %q", got)
	}
	if got := SignedGapLabel(3.2, 1); !strings.HasPrefix(got, "+3.20s") {
		t.Fatalf("SignedGapLabel(3.2, 1) = %q", got)
	}
	if got := SignedGapLabel(-3.2, 0); strings.Contains(got, "+-") {
		t.Fatalf("SignedGapLabel(-3.2, 0) = %q", got)
	}
}

// The exported signature permits a nil Sensitivity, so it renders rather
// than failing halfway through the page.
func TestRender_NilSensitivity(t *testing.T) {
	run := loadRealRun(t)
	var out strings.Builder
	if err := Render(&out, Build(run), nil); err != nil {
		t.Fatalf("Render with a nil sensitivity: %v", err)
	}
	page := out.String()
	if !strings.Contains(page, "3. Per-pod timeline") {
		t.Fatal("the rest of the page must still render")
	}
	if !strings.Contains(page, "was not built for this page") {
		t.Fatal("the withheld view must say why it is absent")
	}
	if !strings.HasSuffix(strings.TrimSpace(page), "</html>") {
		t.Fatal("the page is incomplete")
	}
}

// CAP-4's visible half: a reader must be able to tell which rule recovered
// this recording's ticks, because the two are not equivalent and the
// legacy one can merge ticks (F-11).
func TestRender_NamesTheRuleThatRecoveredTheTicks(t *testing.T) {
	run := loadRealRun(t)
	var buf strings.Builder
	if err := Render(&buf, Build(run), nil); err != nil {
		t.Fatalf("Render: %v", err)
	}
	page := buf.String()
	if !strings.Contains(page, "ticks recovered by") {
		t.Fatal("the page must name which rule recovered the ticks")
	}
	if !strings.Contains(page, "no round index") {
		t.Fatalf("this committed run predates the index, so the page must say the write-order rule was used; RoundSource = %q", run.RoundSource)
	}
}

// The legacy path's caveat has to reach the page, not just the code: every
// archived run takes that path, and the merge it can hide shifts warm
// streaks and Ready-to-warmed gaps while the page still looks right.
func TestRender_LegacyPageNamesTheRuleAndItsLimit(t *testing.T) {
	run := loadRealRun(t)
	var buf strings.Builder
	if err := Render(&buf, Build(run), nil); err != nil {
		t.Fatalf("Render: %v", err)
	}
	for _, want := range []string{"ticks recovered by", "name-order-disjoint", "F-11"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("the page must mention %q for an unstamped recording", want)
		}
	}
}

// The stamped path's own page text, including the empty-tick sentence --
// asserted on the rendered page rather than only on RoundSource, since the
// template is what a reader actually sees.
func TestRender_StampedPageNamesTheIndexAndRecoveredTicks(t *testing.T) {
	events := event("catalog-1", "ready", "ready-warming", "measured", 0, 1) +
		event("catalog-1", "never-warmed", "ready-warming", "measured", 3, 1)
	samples := sampleRound(1, "catalog-1", 0, 100, 1, 100, 5, "ready-warming", "") +
		sampleRound(4, "catalog-1", 3, 100, 1, 100, 5, "ready-warming", "")
	run, err := LoadRun(writeRun(t, events, samples))
	if err != nil {
		t.Fatalf("LoadRun: %v", err)
	}
	var buf strings.Builder
	if err := Render(&buf, Build(run), nil); err != nil {
		t.Fatalf("Render: %v", err)
	}
	for _, want := range []string{"round index stamped on every sample row", "no pod was Ready"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("the page must mention %q for a stamped recording", want)
		}
	}
}
