package scaleoutreport

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A report is read as evidence, so every defect in its input has to refuse
// the whole run and say exactly where. Half a run rendered without comment
// is worse than no report: it still opens, and it still looks like a
// measurement.
func TestLoadRun_RefusesUnreadableInput(t *testing.T) {
	goodEvents := event("p1", "created", "pending", "measured", 0, 1) +
		event("p1", "ready", "ready-warming", "measured", 1, 1)
	goodSamples := sample("p1", 1, 100, 0.1, 1000, 5, "ready-warming", "") +
		sample("p1", 2, 100, 0.1, 1000, 5, "ready-warming", "")

	missing := filepath.Join(t.TempDir(), "nope.jsonl")

	tests := []struct {
		name    string
		events  string
		samples string
		// useMissing swaps in a path that does not exist for that file.
		missingEvents  bool
		missingSamples bool
		wantMsg        string
	}{
		{
			name:          "absent events file",
			events:        goodEvents,
			samples:       goodSamples,
			missingEvents: true,
			wantMsg:       "nope.jsonl",
		},
		{
			name:           "absent samples file",
			events:         goodEvents,
			samples:        goodSamples,
			missingSamples: true,
			wantMsg:        "nope.jsonl",
		},
		{
			name:    "empty events file",
			events:  "",
			samples: goodSamples,
			wantMsg: "is empty",
		},
		{
			name:    "empty samples file",
			events:  goodEvents,
			samples: "",
			wantMsg: "is empty",
		},
		{
			name:    "unparseable line names the line",
			events:  goodEvents + "{not json\n",
			samples: goodSamples,
			wantMsg: ":3: parse row",
		},
		{
			name:    "unparseable sample line names the line",
			events:  goodEvents,
			samples: goodSamples + "{\"ts\":\n",
			wantMsg: ":3: parse row",
		},
		{
			name:    "two JSON objects on one line",
			events:  goodEvents + `{"pod":"p1","event":"ready","source":"measured","ts":"2026-10-31T00:00:00Z"} {"pod":"p1"}` + "\n",
			samples: goodSamples,
			wantMsg: ":3: trailing content",
		},
		{
			name:    "sample rows handed to the events reader",
			events:  goodSamples,
			samples: goodSamples,
			wantMsg: "unknown field",
		},
		{
			name:    "event rows handed to the samples reader",
			events:  goodEvents,
			samples: goodEvents,
			wantMsg: "unknown field",
		},
		{
			name:    "event row with no event name",
			events:  `{"ts":"2026-10-31T00:00:00Z","service":"catalog","pod":"p1","event":"","stage":"pending","source":"measured","seconds_since_start":0,"timestamp_resolution_seconds":1,"ref_p95_latency_ms":0,"ref_served_rate_per_cpu":0}` + "\n",
			samples: goodSamples,
			wantMsg: "event is empty",
		},
		{
			name:    "event row with no source",
			events:  `{"ts":"2026-10-31T00:00:00Z","service":"catalog","pod":"p1","event":"warmed","stage":"warm","source":"","seconds_since_start":0,"timestamp_resolution_seconds":1,"ref_p95_latency_ms":0,"ref_served_rate_per_cpu":0}` + "\n",
			samples: goodSamples,
			wantMsg: "source is empty",
		},
		{
			name:    "event row with an unparseable timestamp",
			events:  `{"ts":"yesterday","service":"catalog","pod":"p1","event":"ready","stage":"ready-warming","source":"measured","seconds_since_start":0,"timestamp_resolution_seconds":1,"ref_p95_latency_ms":0,"ref_served_rate_per_cpu":0}` + "\n",
			samples: goodSamples,
			wantMsg: "is not RFC3339",
		},
		{
			name:    "sample row with no pod",
			events:  goodEvents,
			samples: `{"ts":"2026-10-31T00:00:00Z","service":"catalog","pod":"","seconds_since_start":0,"request_count":0,"cpu_seconds":0,"served_rate":-1,"cpu_cores":-1,"served_rate_per_cpu":-1,"p95_latency_ms":-1,"stage":"ready-warming","source":"measured"}` + "\n",
			wantMsg: "pod is empty",
		},
		{
			name:    "two services in one pair of files",
			events:  goodEvents + `{"ts":"2026-10-31T00:00:00Z","service":"frontend","pod":"f1","event":"ready","stage":"ready-warming","source":"measured","seconds_since_start":0,"timestamp_resolution_seconds":1,"ref_p95_latency_ms":0,"ref_served_rate_per_cpu":0}` + "\n",
			samples: goodSamples,
			wantMsg: "name 2 services",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			eventsPath, samplesPath := writeRun(t, tc.events, tc.samples)
			if tc.missingEvents {
				eventsPath = missing
			}
			if tc.missingSamples {
				samplesPath = missing
			}
			_, err := LoadRun(eventsPath, samplesPath)
			if err == nil {
				t.Fatalf("expected a refusal, got none")
			}
			if !strings.Contains(err.Error(), tc.wantMsg) {
				t.Fatalf("error %q does not mention %q", err, tc.wantMsg)
			}
		})
	}
}

// A blank line is not evidence of anything and must not refuse a file an
// editor touched; a trailing newline certainly must not.
func TestLoadRun_ToleratesBlankLines(t *testing.T) {
	eventsPath, samplesPath := writeRun(t,
		"\n"+event("p1", "ready", "ready-warming", "measured", 1, 1)+"\n\n",
		sample("p1", 1, 100, 0.1, 1000, 5, "ready-warming", "")+"\n")
	run, err := LoadRun(eventsPath, samplesPath)
	if err != nil {
		t.Fatalf("LoadRun: %v", err)
	}
	if len(run.Events) != 1 || len(run.Samples) != 1 {
		t.Fatalf("got %d events and %d samples, want 1 and 1", len(run.Events), len(run.Samples))
	}
}

// Rounds are recovered from the file's own structure -- a pod name that
// does not strictly increase is a tick boundary -- so two ticks inside one
// RFC3339 second stay two ticks and one tick straddling a second boundary
// stays one.
func TestLoadRun_GroupsRoundsOnSortedPodOrder(t *testing.T) {
	var samples strings.Builder
	for tick := 0; tick < 4; tick++ {
		samples.WriteString(sample("p1", float64(tick)*0.25, 100, 0.1, 1000, 5, "ready-warming", ""))
		samples.WriteString(sample("p2", float64(tick)*0.25+0.01, 100, 0.1, 1000, 5, "ready-warming", ""))
	}
	eventsPath, samplesPath := writeRun(t,
		event("p1", "warmed", "warm", "measured", 3, 0.25),
		samples.String())
	run, err := LoadRun(eventsPath, samplesPath)
	if err != nil {
		t.Fatalf("LoadRun: %v", err)
	}
	if len(run.Rounds) != 4 {
		t.Fatalf("got %d rounds, want 4", len(run.Rounds))
	}
	for i, round := range run.Rounds {
		if len(round.Rows) != 2 {
			t.Fatalf("round %d holds %d rows, want 2", i, len(round.Rows))
		}
		// The round's clock is its LAST row, which is the closest
		// recoverable stand-in for the recorder's own clock.
		if want := float64(i)*0.25 + 0.01; round.ClockSeconds != want {
			t.Fatalf("round %d clock %v, want %v", i, round.ClockSeconds, want)
		}
	}
	if run.IntervalSeconds != 0.25 {
		t.Fatalf("interval %v, want the 0.25 the warmed row stamps", run.IntervalSeconds)
	}
	if !strings.Contains(run.IntervalSource, "warmed") {
		t.Fatalf("interval source %q should name the row it came from", run.IntervalSource)
	}
	if run.IntervalNote != "" {
		t.Fatalf("the two readings agree, so no disagreement should be stated: %q", run.IntervalNote)
	}
}

// The defining case for a scale-out recording: a pod joining mid-run whose
// name sorts BEFORE a pod already there, and later one leaving.
//
// The recorder writes each tick in sorted pod order, so ticks {b,c} then
// {a,b,c} are written b,c,a,b,c -- where no pod repeats until the second
// `b`. A boundary rule that only looked for a repeat would absorb the
// newcomer `a` into the first round, take its later clock as that round's,
// and leave it out of the second round entirely. Pod name suffixes are
// random, so this is roughly half of all added pods; the dial-on
// acceptance run happens to have a newcomer that sorts last.
func TestLoadRun_GroupsRoundsWhenAPodJoinsOrLeavesMidRun(t *testing.T) {
	var samples strings.Builder
	// Tick 0 and 1: b, c. Tick 2 and 3: a joins and sorts FIRST. Tick 4: b
	// is gone, leaving a, c.
	ticks := [][]string{{"b", "c"}, {"b", "c"}, {"a", "b", "c"}, {"a", "b", "c"}, {"a", "c"}}
	for i, pods := range ticks {
		for j, pod := range pods {
			samples.WriteString(sample(pod, float64(i)+float64(j)*0.01, 100, 0.1, 1000, 5, "ready-warming", ""))
		}
	}
	eventsPath, samplesPath := writeRun(t,
		event("a", "warmed", "warm", "measured", 3, 1),
		samples.String())
	run, err := LoadRun(eventsPath, samplesPath)
	if err != nil {
		t.Fatalf("LoadRun: %v", err)
	}
	if len(run.Rounds) != len(ticks) {
		t.Fatalf("got %d rounds, want %d: a pod joining mid-run that sorts before a survivor must still end the previous round", len(run.Rounds), len(ticks))
	}
	for i, want := range ticks {
		got := make([]string, 0, len(run.Rounds[i].Rows))
		for _, row := range run.Rounds[i].Rows {
			got = append(got, row.Pod)
		}
		if !sameStrings(got, want) {
			t.Fatalf("round %d holds %v, want %v", i, got, want)
		}
		// The clock is the round's own last row, not a row dragged in from
		// the next tick.
		if wantClock := float64(i) + float64(len(want)-1)*0.01; run.Rounds[i].ClockSeconds != wantClock {
			t.Fatalf("round %d clock %v, want %v", i, run.Rounds[i].ClockSeconds, wantClock)
		}
	}
}

// The two readings of the cadence are cross-checked, and a disagreement is
// stated on the page rather than resolved silently: a file whose rows
// claim one interval while its ticks show another is not what its rows say
// it is.
func TestLoadRun_StatesCadenceDisagreement(t *testing.T) {
	var samples strings.Builder
	for tick := 0; tick < 5; tick++ {
		samples.WriteString(sample("p1", float64(tick)*5, 100, 0.1, 1000, 5, "ready-warming", ""))
	}
	eventsPath, samplesPath := writeRun(t,
		event("p1", "warmed", "warm", "measured", 3, 1),
		samples.String())
	run, err := LoadRun(eventsPath, samplesPath)
	if err != nil {
		t.Fatalf("LoadRun: %v", err)
	}
	if run.IntervalSeconds != 1 {
		t.Fatalf("interval %v, want the stamped 1", run.IntervalSeconds)
	}
	if !strings.Contains(run.IntervalNote, "disagree") {
		t.Fatalf("interval note %q should state the disagreement", run.IntervalNote)
	}
}

// With no row carrying the recorder's own interval, the cadence is derived
// from the file and said to be approximate rather than presented as exact.
func TestLoadRun_FallsBackToTheDerivedCadence(t *testing.T) {
	var samples strings.Builder
	for tick := 0; tick < 5; tick++ {
		samples.WriteString(sample("p1", float64(tick)*2, 100, 0.1, 1000, 5, "ready-warming", ""))
	}
	eventsPath, samplesPath := writeRun(t,
		event("p1", "ready", "ready-warming", "measured", 0, 1),
		samples.String())
	run, err := LoadRun(eventsPath, samplesPath)
	if err != nil {
		t.Fatalf("LoadRun: %v", err)
	}
	if run.IntervalSeconds != 2 {
		t.Fatalf("interval %v, want the derived 2", run.IntervalSeconds)
	}
	if !strings.Contains(run.IntervalNote, "approximate") {
		t.Fatalf("interval note %q should say the figure is approximate", run.IntervalNote)
	}
}

// Guessing which events file belongs to which samples file is how a report
// ends up rendering one run's timeline against another's series.
func TestResolveRunDir(t *testing.T) {
	t.Run("one recording", func(t *testing.T) {
		events, samples, err := ResolveRunDir(realRunDir)
		if err != nil {
			t.Fatalf("ResolveRunDir: %v", err)
		}
		if !strings.Contains(events, "scaleout-events-") || !strings.Contains(samples, "scaleout-samples-") {
			t.Fatalf("resolved %q and %q", events, samples)
		}
	})
	t.Run("two recordings", func(t *testing.T) {
		dir := t.TempDir()
		for _, name := range []string{
			"scaleout-events-catalog-20261031T000000Z.jsonl",
			"scaleout-events-catalog-20261031T010000Z.jsonl",
			"scaleout-samples-catalog-20261031T000000Z.jsonl",
		} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte("{}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if _, _, err := ResolveRunDir(dir); err == nil || !strings.Contains(err.Error(), "2 files match") {
			t.Fatalf("expected a refusal naming both candidates, got %v", err)
		}
	})
	t.Run("no recording", func(t *testing.T) {
		if _, _, err := ResolveRunDir(t.TempDir()); err == nil || !strings.Contains(err.Error(), "no file matching") {
			t.Fatalf("expected a refusal, got %v", err)
		}
	})
}

// The real run is the fixture that matters, so its shape is asserted once
// here: everything downstream reads these figures.
func TestLoadRun_RealRun(t *testing.T) {
	run := loadRealRun(t)
	if run.Service != "catalog" {
		t.Fatalf("service %q, want catalog", run.Service)
	}
	if len(run.Pods) != 3 {
		t.Fatalf("pods %v, want 3", run.Pods)
	}
	if len(run.Rounds) != 1501 {
		t.Fatalf("rounds %d, want 1501", len(run.Rounds))
	}
	if run.IntervalSeconds != 1 {
		t.Fatalf("interval %v, want 1", run.IntervalSeconds)
	}
	if run.IntervalNote != "" {
		t.Fatalf("the real run's two cadence readings should agree: %q", run.IntervalNote)
	}
}

// The overlong-line case is the one defect bufio reports with no position,
// so this reader supplies it: every other refusal in decodeLines names file
// and line, and the limit's own name is what tells a reader what to change.
func TestLoadRun_NamesTheLineThatExceedsTheLimit(t *testing.T) {
	good := event("p1", "ready", "ready-warming", "measured", 0, 1)
	// A syntactically valid row whose `detail` alone exceeds the limit.
	huge := `{"ts":"2026-10-31T00:00:00Z","service":"catalog","pod":"p1","event":"warmed","stage":"warm","source":"measured","seconds_since_start":1,"timestamp_resolution_seconds":1,"ref_p95_latency_ms":0,"ref_served_rate_per_cpu":0,"detail":"` +
		strings.Repeat("x", maxLineBytes+1) + `"}` + "\n"
	eventsPath, samplesPath := writeRun(t, good+huge,
		sample("p1", 0, 100, 0.1, 1000, 5, "ready-warming", ""))

	_, err := LoadRun(eventsPath, samplesPath)
	if err == nil {
		t.Fatal("expected a refusal")
	}
	if !strings.Contains(err.Error(), ":2:") {
		t.Fatalf("error %q does not name the offending line", err)
	}
	if !strings.Contains(err.Error(), "maxLineBytes") {
		t.Fatalf("error %q does not name the limit that was exceeded", err)
	}
}

// -- round recovery from the stamped index (epic-8 retro item 59) --

// The F-11 case, and the one this whole change exists for: two
// consecutive ticks whose Ready pod sets are name-order-disjoint. Written
// `aaa, zzz`, the pod names strictly increase across the boundary, so the
// write-order rule cannot cut there and merges two ticks into one.
//
// Both halves are asserted, because the fix is only meaningful against the
// old behaviour: the same rows WITHOUT an index still merge.
func TestLoadRun_GroupsOnTheStampedIndexWhereWriteOrderMerges(t *testing.T) {
	events := event("catalog-aaa", "ready", "ready-warming", "measured", 0, 1)

	stamped := sampleRound(1, "catalog-aaa", 0, 100, 1, 100, 5, "ready-warming", "") +
		sampleRound(2, "catalog-zzz", 1, 100, 1, 100, 5, "ready-warming", "")
	run, err := LoadRun(writeRun(t, events, stamped))
	if err != nil {
		t.Fatalf("LoadRun: %v", err)
	}
	if len(run.Rounds) != 2 {
		t.Fatalf("got %d rounds, want 2 -- the stamped index must separate ticks the pod names cannot", len(run.Rounds))
	}
	if run.Rounds[0].Index != 1 || run.Rounds[1].Index != 2 {
		t.Fatalf("round indices = %d,%d, want 1,2", run.Rounds[0].Index, run.Rounds[1].Index)
	}

	// The same two ticks with no index: the defect, still present on the
	// legacy path because nothing in such a file can delimit them.
	legacy := sample("catalog-aaa", 0, 100, 1, 100, 5, "ready-warming", "") +
		sample("catalog-zzz", 1, 100, 1, 100, 5, "ready-warming", "")
	old, err := LoadRun(writeRun(t, events, legacy))
	if err != nil {
		t.Fatalf("LoadRun (legacy): %v", err)
	}
	if len(old.Rounds) != 1 {
		t.Fatalf("got %d rounds on the unstamped file, want 1 -- if this changed, the test no longer demonstrates what the index fixes", len(old.Rounds))
	}
}

// F-9 mechanism 1: a tick in which no pod was Ready writes no rows at all,
// so the only trace it leaves is a gap in the index sequence. It must come
// back as a round, because the live recorder judged it and judging an
// empty sample map resets every warm streak.
func TestLoadRun_ReconstructsATickThatWroteNoRows(t *testing.T) {
	events := event("catalog-1", "ready", "ready-warming", "measured", 0, 1) +
		event("catalog-1", "never-warmed", "ready-warming", "measured", 3, 1)
	// Ticks 1, 2 and 4 wrote rows; tick 3 had no Ready pod.
	samples := sampleRound(1, "catalog-1", 0, 100, 1, 100, 5, "ready-warming", "") +
		sampleRound(2, "catalog-1", 1, 100, 1, 100, 5, "ready-warming", "") +
		sampleRound(4, "catalog-1", 3, 100, 1, 100, 5, "ready-warming", "")

	run, err := LoadRun(writeRun(t, events, samples))
	if err != nil {
		t.Fatalf("LoadRun: %v", err)
	}
	if len(run.Rounds) != 4 {
		t.Fatalf("got %d rounds, want 4 -- the missing tick 3 must be recovered from the index gap", len(run.Rounds))
	}
	if run.EmptyRounds != 1 {
		t.Fatalf("EmptyRounds = %d, want 1", run.EmptyRounds)
	}
	gap := run.Rounds[2]
	if gap.Index != 3 {
		t.Fatalf("reconstructed round index = %d, want 3", gap.Index)
	}
	if len(gap.Rows) != 0 {
		t.Fatalf("the reconstructed round must carry no rows, got %d", len(gap.Rows))
	}
	// Clocked from the stamped interval so the sequence stays monotonic.
	if gap.ClockSeconds <= run.Rounds[1].ClockSeconds || gap.ClockSeconds >= run.Rounds[3].ClockSeconds {
		t.Fatalf("reconstructed clock %v must fall between %v and %v", gap.ClockSeconds, run.Rounds[1].ClockSeconds, run.Rounds[3].ClockSeconds)
	}
	if !strings.Contains(run.RoundSource, "no pod was Ready") {
		t.Fatalf("RoundSource = %q, want it to say the empty tick was recovered", run.RoundSource)
	}
}

// The circularity guard. A reconstructed round's clock is interpolated
// FROM the stamped interval, so if one reached medianRoundGap the derived
// cadence would agree with the stamped one by construction and
// resolveInterval's disagreement note -- the cross-check guarding F-9
// mechanism 2 -- would stop being a check.
func TestLoadRun_DerivedCadenceIgnoresReconstructedRounds(t *testing.T) {
	events := event("catalog-1", "ready", "ready-warming", "measured", 0, 1) +
		event("catalog-1", "never-warmed", "ready-warming", "measured", 9, 1)
	// Rows-bearing ticks are 3s apart while the rows stamp a 1s cadence,
	// so the two readings genuinely disagree and the note must still fire.
	samples := sampleRound(1, "catalog-1", 0, 100, 1, 100, 5, "ready-warming", "") +
		sampleRound(2, "catalog-1", 3, 100, 1, 100, 5, "ready-warming", "") +
		sampleRound(5, "catalog-1", 6, 100, 1, 100, 5, "ready-warming", "")

	run, err := LoadRun(writeRun(t, events, samples))
	if err != nil {
		t.Fatalf("LoadRun: %v", err)
	}
	if run.EmptyRounds == 0 {
		t.Fatal("the fixture must reconstruct at least one round for this test to mean anything")
	}
	if run.DerivedInterval != 3 {
		t.Fatalf("DerivedInterval = %v, want 3 -- reconstructed rounds must not enter the derived median", run.DerivedInterval)
	}
	if run.IntervalNote == "" {
		t.Fatal("the two cadence readings disagree, so the note must fire; if reconstruction fed the median it would not")
	}
}

// A recording made before the index existed has only the write order, and
// the page says so rather than leaving a reader to guess which rule it got.
func TestLoadRun_NamesTheWriteOrderFallbackForALegacyRecording(t *testing.T) {
	events := event("catalog-1", "ready", "ready-warming", "measured", 0, 1)
	samples := sample("catalog-1", 0, 100, 1, 100, 5, "ready-warming", "") +
		sample("catalog-1", 1, 100, 1, 100, 5, "ready-warming", "")

	run, err := LoadRun(writeRun(t, events, samples))
	if err != nil {
		t.Fatalf("LoadRun: %v", err)
	}
	if !strings.Contains(run.RoundSource, "no round index") {
		t.Fatalf("RoundSource = %q, want it to name the write-order fallback", run.RoundSource)
	}
	if run.EmptyRounds != 0 {
		t.Fatalf("EmptyRounds = %d, want 0 -- an unstamped file has no gaps to read", run.EmptyRounds)
	}
	for _, round := range run.Rounds {
		if round.Index != 0 {
			t.Fatalf("legacy rounds must carry index 0, got %d", round.Index)
		}
	}
}

// Reconstruction needs a clock for the empty round, and the only honest
// source is the stamped interval. Without one there is no reconstruction
// -- which costs nothing, because the sensitivity view already refuses
// such a run rather than replaying it at an approximate cadence.
func TestLoadRun_DoesNotReconstructWithoutAStampedInterval(t *testing.T) {
	events := event("catalog-1", "ready", "ready-warming", "measured", 0, 0) +
		event("catalog-1", "never-warmed", "ready-warming", "measured", 3, 0)
	samples := sampleRound(1, "catalog-1", 0, 100, 1, 100, 5, "ready-warming", "") +
		sampleRound(4, "catalog-1", 3, 100, 1, 100, 5, "ready-warming", "")

	run, err := LoadRun(writeRun(t, events, samples))
	if err != nil {
		t.Fatalf("LoadRun: %v", err)
	}
	if run.StampedInterval > 0 {
		t.Fatalf("the fixture must carry no stamped interval, got %v", run.StampedInterval)
	}
	if run.EmptyRounds != 0 || len(run.Rounds) != 2 {
		t.Fatalf("got %d rounds and %d reconstructed, want 2 and 0 without a stamped cadence", len(run.Rounds), run.EmptyRounds)
	}
}

// A run killed mid-tick leaves a partial final round. It is kept as
// recorded, and nothing is invented past the last index written.
func TestLoadRun_KeepsAnInterruptedFinalTick(t *testing.T) {
	events := event("catalog-1", "ready", "ready-warming", "measured", 0, 1)
	samples := sampleRound(1, "catalog-1", 0, 100, 1, 100, 5, "ready-warming", "") +
		sampleRound(1, "catalog-2", 0, 100, 1, 100, 5, "ready-warming", "") +
		sampleRound(2, "catalog-1", 1, 100, 1, 100, 5, "ready-warming", "")

	run, err := LoadRun(writeRun(t, events, samples))
	if err != nil {
		t.Fatalf("LoadRun: %v", err)
	}
	if len(run.Rounds) != 2 {
		t.Fatalf("got %d rounds, want 2", len(run.Rounds))
	}
	if len(run.Rounds[1].Rows) != 1 {
		t.Fatalf("the interrupted tick must keep its one row, got %d", len(run.Rounds[1].Rows))
	}
}

// The corruption direction, and the only disagreement that is one. The
// write-order rule can never SPLIT a true tick -- within a tick the
// recorder writes each pod once, in order -- so it can only merge. A pod
// name that does not increase INSIDE one index round therefore means the
// file is not what its rows say it is, and the load fails.
func TestLoadRun_RefusesAMalformedStampedFile(t *testing.T) {
	events := event("catalog-1", "ready", "ready-warming", "measured", 0, 1)
	tests := []struct {
		name    string
		samples string
		wantMsg string
	}{
		{
			"a pod repeats inside one round",
			sampleRound(1, "catalog-2", 0, 100, 1, 100, 5, "ready-warming", "") +
				sampleRound(1, "catalog-1", 0, 100, 1, 100, 5, "ready-warming", ""),
			"does not strictly increase",
		},
		{
			"the indices do not advance",
			sampleRound(2, "catalog-1", 0, 100, 1, 100, 5, "ready-warming", "") +
				sampleRound(1, "catalog-1", 1, 100, 1, 100, 5, "ready-warming", ""),
			"do not advance",
		},
		{
			"only half the rows are stamped",
			sampleRound(1, "catalog-1", 0, 100, 1, 100, 5, "ready-warming", "") +
				sample("catalog-1", 1, 100, 1, 100, 5, "ready-warming", ""),
			"wholly stamped or wholly unstamped",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LoadRun(writeRun(t, events, tc.samples))
			if err == nil {
				t.Fatal("LoadRun() = nil, want a refusal: such a file is not what its rows say it is")
			}
			if !strings.Contains(err.Error(), tc.wantMsg) {
				t.Fatalf("error = %q, want it to name %q", err, tc.wantMsg)
			}
		})
	}
}
