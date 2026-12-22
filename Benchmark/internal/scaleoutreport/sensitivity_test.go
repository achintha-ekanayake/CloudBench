package scaleoutreport

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// This is the story's own acceptance criterion, and the reason the
// sensitivity view is allowed to re-judge at all: at the artifact's own
// epsilons the offline replay must land on the gap the run's events file
// already records. If it did not, the sweep would be a sensitivity curve
// of some other rule -- which is the defect AD-24 exists to prevent and
// which this epic has already seen (two tools reporting 5.40s and 540.39s
// for one run).
func TestBuildSensitivity_CentrePointEqualsTheRecordedGap(t *testing.T) {
	run := loadRealRun(t)
	model := Build(run)
	sens := BuildSensitivity(run, model, realThresholds)
	if !sens.Available {
		t.Fatalf("sensitivity view unavailable: %s", sens.Reason)
	}

	var checked bool
	for _, c := range sens.Centres {
		if c.Pod != realWarmedPod {
			continue
		}
		checked = true
		if !c.HasReplayed || !c.HasRecorded {
			t.Fatalf("%s: replayed=%v recorded=%v, want both", c.Pod, c.HasReplayed, c.HasRecorded)
		}
		if math.Abs(c.Recorded-realRecordedGap) > 1e-6 {
			t.Fatalf("recorded gap %.9f, want %.9f", c.Recorded, realRecordedGap)
		}
		if !c.Agrees {
			t.Fatalf("replayed %.6f against recorded %.6f: the two disagree by %.6f, more than the ±%gs the file states",
				c.Replayed, c.Recorded, c.Delta, c.Resolution)
		}
		// The two cannot be bit-equal -- the recorder dates a latch from a
		// clock read after it finished scraping the round, and the replay's
		// only clock is that round's last sample row. The residual is
		// milliseconds, far inside the stated resolution, and is asserted
		// tightly here so a real regression cannot hide behind the ±1s.
		if math.Abs(c.Delta) > 0.01 {
			t.Fatalf("replay residual %.6fs is larger than the few milliseconds the two clocks differ by", c.Delta)
		}
	}
	if !checked {
		t.Fatalf("no centre check for %s; got %+v", realWarmedPod, sens.Centres)
	}
}

// The sweep varies the two epsilons and nothing else, and the artifact's
// own value sits at the centre of each axis.
func TestBuildSensitivity_SweepsTheTwoEpsilonsAroundTheArtifact(t *testing.T) {
	run := loadRealRun(t)
	sens := BuildSensitivity(run, Build(run), realThresholds)
	if !sens.Available {
		t.Fatalf("unavailable: %s", sens.Reason)
	}
	if len(sens.Sweeps) != 2 {
		t.Fatalf("got %d sweeps, want one per epsilon", len(sens.Sweeps))
	}
	axes := map[string]bool{}
	for _, sw := range sens.Sweeps {
		axes[sw.Axis] = true
		var centres int
		for _, pt := range sw.Points {
			if pt.IsCentre {
				centres++
				if pt.Epsilon != sw.Centre {
					t.Fatalf("%s: centre point epsilon %v, want the artifact's %v", sw.Axis, pt.Epsilon, sw.Centre)
				}
			}
		}
		if centres != 1 {
			t.Fatalf("%s: %d centre points, want exactly 1", sw.Axis, centres)
		}
	}
	if !axes["latencyEpsilon"] || !axes["ratePerCPUEpsilon"] {
		t.Fatalf("swept axes %v", axes)
	}

	// `window` is NOT swept, and the page says why: it governs how the
	// recorder derived the figures from the raw counters, not how the
	// judgement read them, so it cannot be re-applied to rows that are
	// already derived.
	joined := strings.Join(sens.Limits, " ")
	if !strings.Contains(joined, "window") || !strings.Contains(joined, "already derived") {
		t.Fatalf("the stated limits must explain why window cannot be swept: %q", joined)
	}
}

// On this run the rate-per-CPU axis moves the gap and the latency axis does
// not -- which is the project's own measured finding (at these rates every
// latency falls inside internal/metricsmw's first histogram bucket, so p95
// carries no signal). A flat curve looks like a rendering failure, so the
// view has to say in words that it is a finding.
func TestBuildSensitivity_RealRunCurveMovesOnRateAndNotOnLatency(t *testing.T) {
	run := loadRealRun(t)
	sens := BuildSensitivity(run, Build(run), realThresholds)
	if !sens.Available {
		t.Fatalf("unavailable: %s", sens.Reason)
	}
	for _, sw := range sens.Sweeps {
		switch sw.Axis {
		case "ratePerCPUEpsilon":
			if sw.MaxGap-sw.MinGap < 1 {
				t.Fatalf("the rate-per-CPU sweep spans %v..%v: it should move the gap", sw.MinGap, sw.MaxGap)
			}
			// A looser tolerance can only ever declare warm earlier, never
			// later: warm is latched for the pod's lifetime.
			var prev float64 = math.Inf(1)
			for _, pt := range sw.Points {
				for _, g := range pt.Gaps {
					if g.Pod != realWarmedPod || !g.Warmed {
						continue
					}
					if g.GapSeconds > prev {
						t.Fatalf("gap rose from %vs to %vs as the epsilon loosened, which a latched verdict cannot do", prev, g.GapSeconds)
					}
					prev = g.GapSeconds
				}
			}
		case "latencyEpsilon":
			if sw.MaxGap != sw.MinGap {
				t.Fatalf("the latency sweep spans %v..%v on this run; the observation text assumes it is flat", sw.MinGap, sw.MaxGap)
			}
			if !strings.Contains(sw.Observation, "moved no verdict") {
				t.Fatalf("a flat axis must be stated rather than left looking broken: %q", sw.Observation)
			}
		}
		// A seeded pod never latches by measurement at any threshold, and
		// the view says that is by construction rather than a failure.
		if !strings.Contains(sw.Observation, "seeded warm") {
			t.Fatalf("%s: observation %q should explain the pods absent from the chart", sw.Axis, sw.Observation)
		}
	}
}

// Only the pods the events file records as warm-at-start are seeded, and
// they are read from the file rather than re-derived: a run recorded
// without --seed-prewindow-warm must replay as the run it was.
func TestSeededPods_ComeFromTheEventsFile(t *testing.T) {
	run := loadRealRun(t)
	seeded := seededPods(run)
	if len(seeded) != 2 {
		t.Fatalf("seeded %v, want the run's two reference pods", seeded)
	}
	for _, pod := range seeded {
		if pod == realWarmedPod {
			t.Fatalf("%s scaled in during the run and must never be seeded", pod)
		}
	}

	// A bootstrap run seeded nothing, so the replay must seed nothing.
	events, samples, err := ResolveRunDir(realBootstrapDir)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	bootstrap, err := LoadRun(events, samples)
	if err != nil {
		t.Fatalf("load bootstrap run: %v", err)
	}
	if got := seededPods(bootstrap); len(got) != 0 {
		t.Fatalf("seeded %v on a run that seeded nothing", got)
	}
}

// Without a threshold artifact the view says what it needs instead of
// inventing an epsilon, and nothing else on the page depends on it.
func TestBuildSensitivity_WithoutThresholds(t *testing.T) {
	run := loadRealRun(t)
	sens := BuildSensitivity(run, Build(run), "")
	if sens.Available {
		t.Fatal("the view cannot be available with no artifact to sweep")
	}
	if !strings.Contains(sens.Reason, "--thresholds") {
		t.Fatalf("reason %q should name the flag that fixes it", sens.Reason)
	}
	if len(sens.Sweeps) != 0 || len(sens.Centres) != 0 {
		t.Fatalf("nothing should have been computed: %+v", sens)
	}
}

// An artifact that is missing, unreadable or incomplete disables the one
// view that needs it and says so -- it never falls back to a tolerance
// nobody measured.
func TestBuildSensitivity_RefusesABadArtifact(t *testing.T) {
	run := loadRealRun(t)
	model := Build(run)

	t.Run("absent", func(t *testing.T) {
		sens := BuildSensitivity(run, model, filepath.Join(t.TempDir(), "nope.yaml"))
		if sens.Available || !strings.Contains(sens.Reason, "could not be read") {
			t.Fatalf("got available=%v reason=%q", sens.Available, sens.Reason)
		}
	})
	t.Run("incomplete", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "partial.yaml")
		if err := os.WriteFile(path, []byte("window: 60s\nlatencyEpsilon: 0.05\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		sens := BuildSensitivity(run, model, path)
		if sens.Available || !strings.Contains(sens.Reason, "not valid") {
			t.Fatalf("got available=%v reason=%q", sens.Available, sens.Reason)
		}
	})
}

// A tick with no derivable figures contributed no sample to the recorder's
// round, so it must contribute none to the replay either: a pod cannot be
// judged warm across a gap in its own series.
func TestDerivable(t *testing.T) {
	run, err := func() (*Run, error) {
		eventsPath, samplesPath := writeRun(t,
			event("p1", "ready", "ready-warming", "measured", 0, 1),
			sample("p1", 0, -1, -1, -1, -1, "ready-warming", "")+
				sample("p1", 1, 100, 0.1, 1000, 5, "ready-warming", "")+
				sample("p1", 2, 0, 0, 0, 0, "ready-warming", "scrape failed"))
		return LoadRun(eventsPath, samplesPath)
	}()
	if err != nil {
		t.Fatalf("LoadRun: %v", err)
	}
	want := []bool{false, true, false}
	for i, round := range run.Rounds {
		if got := derivable(round.Rows[0]); got != want[i] {
			t.Fatalf("round %d derivable=%v, want %v", i, got, want[i])
		}
	}
	// A measured zero rate-per-CPU IS derivable -- the recorder puts it in
	// the round and lets warmjudge's own comparability rule exclude it
	// from the reference. Dropping it here would be a second rule.
	zero := run.Rounds[1].Rows[0]
	zero.ServedRatePerCPU, zero.ServedRate = 0, 0
	if !derivable(zero) {
		t.Fatal("a measured zero is derivable; only -1 is not")
	}
}

// Flatness is a per-pod property. The sweep's pooled MinGap/MaxGap span
// every pod and every point at once, so two pods warming at different gaps
// make the pooled range non-degenerate -- which would suppress the "this
// epsilon moved no verdict" sentence exactly when more than one pod warmed,
// the case it is most worth saying.
func TestFlatPerPod(t *testing.T) {
	gap := func(pod string, warmed bool, secs float64) SweepGap {
		return SweepGap{Pod: pod, Warmed: warmed, GapSeconds: secs, Authority: "median-warm-pod"}
	}
	point := func(gaps ...SweepGap) SweepPoint { return SweepPoint{Gaps: gaps} }

	tests := []struct {
		name string
		sw   Sweep
		want bool
	}{
		{
			name: "two pods, each flat at its own gap",
			sw: Sweep{Pods: []string{"a", "b"}, Points: []SweepPoint{
				point(gap("a", true, 10), gap("b", true, 90)),
				point(gap("a", true, 10), gap("b", true, 90)),
			}},
			want: true,
		},
		{
			name: "one pod moves",
			sw: Sweep{Pods: []string{"a", "b"}, Points: []SweepPoint{
				point(gap("a", true, 10), gap("b", true, 90)),
				point(gap("a", true, 11), gap("b", true, 90)),
			}},
			want: false,
		},
		{
			name: "a pod that never warms does not make the axis non-flat",
			sw: Sweep{Pods: []string{"a", "b"}, Points: []SweepPoint{
				point(gap("a", true, 10), gap("b", false, 0)),
				point(gap("a", true, 10), gap("b", false, 0)),
			}},
			want: true,
		},
		{
			name: "a pod that warms at only some values is a moved verdict",
			sw: Sweep{Pods: []string{"a"}, Points: []SweepPoint{
				point(gap("a", false, 0)),
				point(gap("a", true, 10)),
			}},
			want: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := flatPerPod(tc.sw); got != tc.want {
				t.Fatalf("flatPerPod = %v, want %v", got, tc.want)
			}
			// The pooled range would have answered differently on the
			// first case, which is the bug this replaces.
			if tc.name == "two pods, each flat at its own gap" {
				pooled := Sweep{MinGap: 10, MaxGap: 90}
				if pooled.MinGap == pooled.MaxGap {
					t.Fatal("the pooled range is degenerate here, so this case does not exercise the difference")
				}
			}
		})
	}
}

// TestBuildSensitivity_RefusesADerivedCadence pins epic-8 retrospective
// F-9's second mechanism: the replay used to re-derive the sustained round
// count over whatever cadence it could get, including the approximate
// median gap between ticks.
//
// `warmSustainedFor` becomes a round count by `ceil`, so an approximate
// cadence does not blur the count -- it changes it. A derived 0.998s
// against a nominal 1s turns `warmSustainedFor: 5s` into 6 required rounds
// where the live run required 5, and the same figure then drives the
// back-dating, so every gap on the page answers a different question than
// the run did. The view must refuse instead, and name what is missing.
//
// All 48 committed recordings stamp `timestamp_resolution_seconds`, so
// state needs a synthetic fixture: the cadence is plainly derivable here
// (four ticks exactly 1s apart) and the view must still decline to use it.
func TestBuildSensitivity_RefusesADerivedCadence(t *testing.T) {
	events := event("catalog-1", "ready", "ready-warming", "measured", 0, 0) +
		event("catalog-1", "never-warmed", "ready-warming", "measured", 3, 0)
	var samples string
	for i := 0; i < 4; i++ {
		samples += sample("catalog-1", float64(i), 100, 1, 100, 5, "ready-warming", "")
	}
	eventsPath, samplesPath := writeRun(t, events, samples)
	run, err := LoadRun(eventsPath, samplesPath)
	if err != nil {
		t.Fatalf("LoadRun: %v", err)
	}
	// The premise: a derived cadence exists and a stamped one does not, so
	// the refusal below is a decision rather than an absence of data.
	if run.StampedInterval > 0 {
		t.Fatalf("StampedInterval = %v, want 0 -- the fixture must carry no stamped cadence", run.StampedInterval)
	}
	if run.DerivedInterval <= 0 {
		t.Fatalf("DerivedInterval = %v, want a derivable cadence so the refusal is not merely a lack of one", run.DerivedInterval)
	}

	path := filepath.Join(t.TempDir(), "thresholds.yaml")
	artifact := "window: 10s\nwarmSustainedFor: 5s\nlatencyEpsilon: 0.05\nratePerCPUEpsilon: 0.05\n" +
		"warmBaseline:\n  p95LatencyMs: 20\n  p95LatencyMsValid: true\n  servedRatePerCPU: 50\n  recordedFrom: \"synthetic fixture\"\n  recordedAtPerPodRate: 200\n  validity:\n    evidence:\n      runs: [\"fixture-r2\"]\n      sampleCount: 96\n      selectionRuleSha256: \"fixture-rule\"\n      steadinessState: \"PASS\"\n    measuredUnder:\n      histogramBucketsSha256: \"fixture-buckets\"\n      cpuLimit: \"250m\"\n      memoryLimit: \"256Mi\"\n      perPodRate: 200\n      imageDigest: \"sha256:fixture\"\n      referenceLoadSha256: \"fixture-ref\"\n"
	if err := os.WriteFile(path, []byte(artifact), 0o600); err != nil {
		t.Fatal(err)
	}

	sens := BuildSensitivity(run, Build(run), path)
	if sens.Available {
		t.Fatalf("the view must not be available on a derived cadence: sustained=%d interval=%v", sens.SustainedRounds, sens.IntervalSeconds)
	}
	if !strings.Contains(sens.Reason, "timestamp_resolution_seconds") {
		t.Fatalf("reason %q should name the field whose absence caused the refusal", sens.Reason)
	}
	if len(sens.Sweeps) != 0 || len(sens.Centres) != 0 {
		t.Fatalf("nothing should have been computed from an approximate cadence: %+v", sens)
	}
}

// TestBuildSensitivity_ReplayMatchesLiveAcrossBothDivergenceStates is this
// change's success signal: ONE recording carrying both open mechanisms of
// epic-8 retrospective finding F-9/F-11, replayed to the answer the live
// recorder would have reached.
//
// The guard that existed before held live-vs-replay agreement "for one
// pod, on one run, with no zero-row tick and no never-comparable seeded
// pod in it". This fixture adds the two states THIS change is responsible
// for:
//
//   - tick 3 wrote no rows (no pod was Ready). Live, that tick still
//     reaches the judgement, and judging an empty sample map deletes every
//     warm streak. The replay must reset the same streak. This is one of
//     the guard's stated exclusions.
//   - ticks 6 and 7 are name-order-disjoint (`catalog-aaa` then
//     `catalog-zzz`), which the write-order rule merges into one round.
//     Not one of the guard's stated exclusions -- it is F-11, the other
//     mechanism in this change's scope.
//
// Still uncovered, and deliberately out of scope here: the guard's other
// exclusion, a never-comparable seeded pod (F-10, retro item 58). This
// fixture is also still one pod warming on one run.
//
// The streak is what makes the first observable. `warmSustainedFor` is 3s
// at a 1s cadence, so warming needs three consecutive qualifying rounds.
// catalog-m qualifies in 1, 2, 4 and 5 — four rounds, but never three in a
// row, because tick 3 interrupts them. It must NOT be reported warm. The
// same rows without the interruption must warm, or the test proves only
// that nothing warms.
func TestBuildSensitivity_ReplayMatchesLiveAcrossBothDivergenceStates(t *testing.T) {
	thresholds := func(t *testing.T) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "thresholds.yaml")
		body := "window: 10s\nwarmSustainedFor: 3s\nlatencyEpsilon: 0.05\nratePerCPUEpsilon: 0.05\n" +
			"warmBaseline:\n  p95LatencyMs: 20\n  p95LatencyMsValid: true\n  servedRatePerCPU: 50\n  recordedFrom: \"fixture\"\n  recordedAtPerPodRate: 200\n  validity:\n    evidence:\n      runs: [\"fixture-r2\"]\n      sampleCount: 96\n      selectionRuleSha256: \"fixture-rule\"\n      steadinessState: \"PASS\"\n    measuredUnder:\n      histogramBucketsSha256: \"fixture-buckets\"\n      cpuLimit: \"250m\"\n      memoryLimit: \"256Mi\"\n      perPodRate: 200\n      imageDigest: \"sha256:fixture\"\n      referenceLoadSha256: \"fixture-ref\"\n"
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}

	// Qualifying rows: rate-per-CPU 100 against a 50 baseline, p95 5ms
	// against 20ms, so only the streak decides.
	qualifying := func(round int, pod string, seconds float64) string {
		return sampleRound(round, pod, seconds, 100, 1, 100, 5, "ready-warming", "")
	}
	events := event("catalog-m", "ready", "ready-warming", "measured", 0, 1) +
		event("catalog-aaa", "ready", "ready-warming", "measured", 5, 1) +
		event("catalog-zzz", "ready", "ready-warming", "measured", 6, 1) +
		// A close-out row is what carries `timestamp_resolution_seconds`,
		// and the stamped cadence is required twice over: empty rounds have
		// no row to read a clock from, and the sensitivity view refuses a
		// derived cadence outright. catalog-zzz is the honest pod to close
		// out -- it appears in one round in both fixtures below, so it can
		// never reach three consecutive and never warms either way.
		event("catalog-zzz", "never-warmed", "ready-warming", "measured", 6, 1)

	warmedInSweep := func(t *testing.T, run *Run, pod string) bool {
		t.Helper()
		sens := BuildSensitivity(run, Build(run), thresholds(t))
		if !sens.Available {
			t.Fatalf("the sensitivity view must be available: %s", sens.Reason)
		}
		for _, sw := range sens.Sweeps {
			for _, point := range sw.Points {
				if !point.IsCentre {
					continue
				}
				for _, gap := range point.Gaps {
					if gap.Pod == pod {
						return gap.Warmed
					}
				}
			}
		}
		t.Fatalf("pod %q never appeared at a centre point", pod)
		return false
	}

	t.Run("the interrupted streak does not warm", func(t *testing.T) {
		// Tick 3 is absent: no pod was Ready, so no row was written.
		samples := qualifying(1, "catalog-m", 0) +
			qualifying(2, "catalog-m", 1) +
			qualifying(4, "catalog-m", 3) +
			qualifying(5, "catalog-m", 4) +
			qualifying(6, "catalog-aaa", 5) +
			qualifying(7, "catalog-zzz", 6)
		run, err := LoadRun(writeRun(t, events, samples))
		if err != nil {
			t.Fatalf("LoadRun: %v", err)
		}

		// Both states are really in this one file.
		if len(run.Rounds) != 7 {
			t.Fatalf("got %d rounds, want 7 (6 written + 1 recovered from the gap)", len(run.Rounds))
		}
		if run.EmptyRounds != 1 {
			t.Fatalf("EmptyRounds = %d, want the silent tick recovered", run.EmptyRounds)
		}
		if run.Rounds[5].Index != 6 || run.Rounds[6].Index != 7 {
			t.Fatalf("the name-order-disjoint ticks must stay separate, got indices %d and %d", run.Rounds[5].Index, run.Rounds[6].Index)
		}

		if warmedInSweep(t, run, "catalog-m") {
			t.Fatal("catalog-m qualified in four rounds but never three consecutively: the silent tick resets the streak live, so the replay must not report it warm")
		}
	})

	t.Run("the same rows uninterrupted do warm", func(t *testing.T) {
		samples := qualifying(1, "catalog-m", 0) +
			qualifying(2, "catalog-m", 1) +
			qualifying(3, "catalog-m", 2) +
			qualifying(4, "catalog-m", 3) +
			qualifying(5, "catalog-m", 4) +
			qualifying(6, "catalog-aaa", 5) +
			qualifying(7, "catalog-zzz", 6)
		run, err := LoadRun(writeRun(t, events, samples))
		if err != nil {
			t.Fatalf("LoadRun: %v", err)
		}
		if run.EmptyRounds != 0 {
			t.Fatalf("EmptyRounds = %d, want 0 -- this control has no gap", run.EmptyRounds)
		}
		if !warmedInSweep(t, run, "catalog-m") {
			t.Fatal("three consecutive qualifying rounds must warm, or the sibling case proves nothing")
		}
	})
}
