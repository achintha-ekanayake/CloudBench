package scaleoutreport

import (
	"strings"
	"testing"
)

// -1 means "not derivable at this tick" and 0 means a measured zero. The
// two are different findings -- a pod that served nothing and a pod that
// could not be read -- so a -1 breaks the line and a 0 is plotted.
func TestBuild_BreaksSeriesOnSentinelAndOnError(t *testing.T) {
	samples := sample("p1", 0, -1, -1, -1, -1, "ready-warming", "") + // first tick: nothing to difference against
		sample("p1", 1, 100, 0.1, 1000, 5, "ready-warming", "") +
		sample("p1", 2, 0, 0.1, 0, 5, "ready-warming", "") + // a MEASURED zero: plotted
		sample("p1", 3, 0, 0, 0, 0, "ready-warming", "scrape failed: connection refused") +
		sample("p1", 4, 100, 0.1, 1000, 5, "ready-warming", "") +
		sample("p1", 5, 100, 0.1, 1000, 5, "ready-warming", "")

	eventsPath, samplesPath := writeRun(t, event("p1", "ready", "ready-warming", "measured", 0, 1), samples)
	run, err := LoadRun(eventsPath, samplesPath)
	if err != nil {
		t.Fatalf("LoadRun: %v", err)
	}
	model := Build(run)

	set := setFor(t, model, "served_rate_per_cpu")
	s := set.Series[0]
	if s.Ticks != 6 {
		t.Fatalf("ticks %d, want 6", s.Ticks)
	}
	if s.Plotted != 4 {
		t.Fatalf("plotted %d, want 4 (the two -1/error ticks are breaks)", s.Plotted)
	}
	if s.Broken != 2 {
		t.Fatalf("broken %d, want 2", s.Broken)
	}
	if s.Errors != 1 {
		t.Fatalf("errors %d, want 1 -- an unscrapable tick is distinct from an underivable one", s.Errors)
	}
	// Two segments: [1s, 2s] then [4s, 5s]. The error tick at 3s splits
	// them, and the -1 at 0s leaves no leading segment.
	if len(s.Segments) != 2 {
		t.Fatalf("segments %d, want 2: the gap must survive into the drawing", len(s.Segments))
	}
	if got := s.Segments[0].Points; len(got) != 2 || got[0].T != 1 || got[1].V != 0 {
		t.Fatalf("first segment %v: the measured zero at 2s must be plotted, not treated as a break", got)
	}
	if s.Min != 0 {
		t.Fatalf("min %v: a measured zero is in range; the -1 sentinel is not", s.Min)
	}
}

// The same `warmed` event legitimately arrives twice in a dialled run --
// once measured, once as the dial's own claim. Reading the declared row as
// the outcome turns a measurement into the dial talking about itself.
func TestBuild_DiscriminatesWarmedBySource(t *testing.T) {
	events := event("p1", "ready", "ready-warming", "measured", 10, 1) +
		// The declared row comes FIRST in the file and is earlier in time,
		// so a reader selecting on `event` alone would take it.
		event("p1", "warmed", "warm", "declared", 40, 0) +
		event("p1", "warmed", "warm", "measured", 60, 1)
	eventsPath, samplesPath := writeRun(t, events, sample("p1", 10, 100, 0.1, 1000, 5, "ready-warming", ""))
	run, err := LoadRun(eventsPath, samplesPath)
	if err != nil {
		t.Fatalf("LoadRun: %v", err)
	}
	model := Build(run)
	tl := model.Timelines[0]

	if tl.Outcome.Source != "measured" {
		t.Fatalf("outcome source %q, want measured", tl.Outcome.Source)
	}
	if tl.Outcome.Seconds != 60 {
		t.Fatalf("outcome at %vs, want the measured 60s and not the declared 40s", tl.Outcome.Seconds)
	}
	if !tl.Outcome.HasGap || tl.Outcome.GapSeconds != 50 {
		t.Fatalf("gap %v (has=%v), want 50s", tl.Outcome.GapSeconds, tl.Outcome.HasGap)
	}
	// The declared marker is shown beside the measured verdict, never
	// instead of it.
	if !tl.DeclaredWarm.Present || tl.DeclaredWarm.Seconds != 40 {
		t.Fatalf("declared marker %+v, want it present at 40s", tl.DeclaredWarm)
	}
	if !tl.HasDeclaredGap || tl.DeclaredGap != 30 {
		t.Fatalf("declared gap %v, want 30s after Ready", tl.DeclaredGap)
	}
	if tl.DeclaredVsMeasured != -20 {
		t.Fatalf("declared vs measured %v, want -20s", tl.DeclaredVsMeasured)
	}
	if got := tl.Outcome.Pair(); got != "warmed + measured" {
		t.Fatalf("outcome pair %q: every outcome must be attributable to one event+source pair", got)
	}
}

// never-warmed, warm-at-start and pod-gone are three distinct outcomes and
// not shades of "warmed". None of them carries a Ready-to-warmed gap.
func TestBuild_ThreeNonWarmedOutcomesCarryNoGap(t *testing.T) {
	events := event("p-never", "ready", "ready-warming", "measured", 5, 1) +
		event("p-never", "never-warmed", "ready-warming", "measured", 300, 1) +
		event("p-seeded", "ready", "ready-warming", "measured", -40, 1) +
		event("p-seeded", "warm-at-start", "warm", "assumed-pre-window", 1, 1) +
		event("p-gone", "ready", "ready-warming", "measured", 6, 1) +
		event("p-gone", "pod-gone", "ready-warming", "measured", 200, 1)
	samples := sample("p-never", 5, 100, 0.1, 1000, 5, "ready-warming", "") +
		sample("p-seeded", 5, 100, 0.1, 1000, 5, "warm", "") +
		sample("p-gone", 5, 100, 0.1, 1000, 5, "ready-warming", "")
	eventsPath, samplesPath := writeRun(t, events, samples)
	run, err := LoadRun(eventsPath, samplesPath)
	if err != nil {
		t.Fatalf("LoadRun: %v", err)
	}
	model := Build(run)

	want := map[string]struct{ kind, source string }{
		"p-gone":   {"pod-gone", "measured"},
		"p-never":  {"never-warmed", "measured"},
		"p-seeded": {"warm-at-start", "assumed-pre-window"},
	}
	for _, tl := range model.Timelines {
		w, ok := want[tl.Pod]
		if !ok {
			t.Fatalf("unexpected pod %q", tl.Pod)
		}
		if tl.Outcome.Kind != w.kind || tl.Outcome.Source != w.source {
			t.Fatalf("%s: outcome %q + %q, want %q + %q", tl.Pod, tl.Outcome.Kind, tl.Outcome.Source, w.kind, w.source)
		}
		if tl.Outcome.HasGap {
			t.Fatalf("%s: %s must carry no Ready-to-warmed gap, got %v", tl.Pod, tl.Outcome.Kind, tl.Outcome.GapSeconds)
		}
		if label := outcomeLabel(tl.Outcome); !strings.Contains(label, w.kind) {
			t.Fatalf("%s: label %q should name the outcome", tl.Pod, label)
		}
	}
	// And a pod the close-out never reached is reported as having no
	// close-out row, not as a fifth outcome and not silently as warm.
	if label := outcomeLabel(Outcome{}); !strings.Contains(label, "no close-out row") {
		t.Fatalf("label for a pod with no close-out row: %q", label)
	}
}

// A difference is only as precise as its blunter end: Ready comes from the
// Kubernetes API at whole-second resolution, the warmed verdict at one
// sampling interval, and the gap must be quoted at the coarser of the two.
func TestBuild_GapResolutionIsTheCoarserEnd(t *testing.T) {
	events := event("p1", "ready", "ready-warming", "measured", 10, 1) +
		event("p1", "warmed", "warm", "measured", 60, 0.25)
	eventsPath, samplesPath := writeRun(t, events, sample("p1", 10, 100, 0.1, 1000, 5, "ready-warming", ""))
	run, err := LoadRun(eventsPath, samplesPath)
	if err != nil {
		t.Fatalf("LoadRun: %v", err)
	}
	tl := Build(run).Timelines[0]
	if tl.Outcome.GapResolution != 1 {
		t.Fatalf("gap resolution %v, want the coarser 1s", tl.Outcome.GapResolution)
	}
	if label := GapLabel(tl.Outcome.GapSeconds, tl.Outcome.GapResolution); !strings.Contains(label, "±1") {
		t.Fatalf("gap label %q must quote the resolution with the figure", label)
	}
	// And a gap whose resolution the file does not state says so rather
	// than implying exactness.
	if label := GapLabel(5, 0); !strings.Contains(label, "not stated") {
		t.Fatalf("gap label %q", label)
	}
}

// A collapsed run -- pods that served ~0 -- renders truthfully: flat
// series, no gap, no verdict. The report states what happened and judges
// nothing.
func TestBuild_CollapsedRunRendersTruthfully(t *testing.T) {
	var samples strings.Builder
	for tick := 0; tick < 10; tick++ {
		samples.WriteString(sample("p1", float64(tick), 0.2, 0.002, 100, 4.75, "ready-warming", ""))
	}
	events := event("p1", "ready", "ready-warming", "measured", 0, 1) +
		event("p1", "never-warmed", "ready-warming", "measured", 10, 1)
	eventsPath, samplesPath := writeRun(t, events, samples.String())
	run, err := LoadRun(eventsPath, samplesPath)
	if err != nil {
		t.Fatalf("LoadRun: %v", err)
	}
	model := Build(run)

	set := setFor(t, model, "served_rate_per_cpu")
	if set.Empty {
		t.Fatal("a flat series is still a series and must be drawn")
	}
	if set.Min != 100 || set.Max != 100 {
		t.Fatalf("range %v..%v, want a flat 100", set.Min, set.Max)
	}
	tl := model.Timelines[0]
	if tl.Outcome.Kind != "never-warmed" || tl.Outcome.HasGap {
		t.Fatalf("outcome %+v: a collapsed run has no gap and no warm verdict", tl.Outcome)
	}
}

// The real run is the one every acceptance figure is quoted from.
func TestBuild_RealRunOutcomes(t *testing.T) {
	model := Build(loadRealRun(t))

	var warmed, seeded int
	for _, tl := range model.Timelines {
		switch tl.Outcome.Kind {
		case "warmed":
			warmed++
			if tl.Pod != realWarmedPod {
				t.Fatalf("unexpected warmed pod %q", tl.Pod)
			}
			if diff := tl.Outcome.GapSeconds - realRecordedGap; diff > 1e-6 || diff < -1e-6 {
				t.Fatalf("gap %.9f, want %.9f", tl.Outcome.GapSeconds, realRecordedGap)
			}
			if tl.Outcome.Authority != "median-warm-pod" {
				t.Fatalf("authority %q: the verdict's own reference belongs on the page", tl.Outcome.Authority)
			}
		case "warm-at-start":
			seeded++
			if tl.Outcome.HasGap {
				t.Fatalf("%s: a seeded pod has no warming transition and no gap", tl.Pod)
			}
		default:
			t.Fatalf("%s: unexpected outcome %q", tl.Pod, tl.Outcome.Kind)
		}
		// This is a dialled run, so every pod carries the dial's declared
		// marker beside its measured outcome.
		if !tl.DeclaredWarm.Present {
			t.Fatalf("%s: the dial's declared warm row is missing from the view model", tl.Pod)
		}
		if tl.DeclaredWarm.Source != "declared" {
			t.Fatalf("%s: declared marker source %q", tl.Pod, tl.DeclaredWarm.Source)
		}
	}
	if warmed != 1 || seeded != 2 {
		t.Fatalf("got %d warmed and %d seeded pods, want 1 and 2", warmed, seeded)
	}
}

// A pod the events file's close-out never reached is reported as having no
// close-out row -- not as a fifth outcome, not silently as warm, and not as
// a sentence with a hole where the outcome name would be.
func TestBuild_PodWithNoCloseOutRow(t *testing.T) {
	events := event("p1", "ready", "ready-warming", "measured", 0, 1) +
		event("p1", "warmed", "warm", "measured", 60, 1)
	// p2 is in the series and in no event row at all.
	samples := sample("p1", 0, 100, 0.1, 1000, 5, "ready-warming", "") +
		sample("p2", 1, 100, 0.1, 1000, 5, "ready-warming", "")
	eventsPath, samplesPath := writeRun(t, events, samples)
	run, err := LoadRun(eventsPath, samplesPath)
	if err != nil {
		t.Fatalf("LoadRun: %v", err)
	}
	model := Build(run)

	var found bool
	for _, tl := range model.Timelines {
		if tl.Pod != "p2" {
			continue
		}
		found = true
		if tl.Outcome.Kind != "" || tl.Outcome.Present {
			t.Fatalf("p2 has no event row, so it can have no outcome: %+v", tl.Outcome)
		}
		if tl.Outcome.HasGap {
			t.Fatal("p2 has no outcome and so no gap")
		}
		if got := outcomeLabel(tl.Outcome); !strings.Contains(got, "no close-out row") {
			t.Fatalf("outcome label %q", got)
		}
		// The gap cell must be a whole sentence, not "none —  carries no
		// gap" with the outcome name missing from the middle of it.
		reason := tl.Outcome.NoGapReason()
		if strings.Contains(reason, "—  ") || !strings.Contains(reason, "no close-out row") {
			t.Fatalf("no-gap reason %q has a hole in it", reason)
		}
	}
	if !found {
		t.Fatalf("p2 is in the samples and must appear on the timeline; got %+v", model.Timelines)
	}
}

func setFor(t *testing.T, model *Model, field string) SeriesSet {
	t.Helper()
	for _, set := range model.SeriesSet {
		if set.Field == field {
			return set
		}
	}
	t.Fatalf("no series set for %q", field)
	return SeriesSet{}
}
