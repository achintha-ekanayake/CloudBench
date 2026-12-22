package warmjudge

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cloudbench/internal/warmup"
)

// validThresholds is the artifact every judgement test starts from. The
// figures are arbitrary test fixtures, not proposed defaults -- nothing in
// this package ships a tuning value.
// validFixtureValidity is the shape a baseline must carry to claim validity.
// Arbitrary fixture figures, not proposed values -- the point is only that
// every required field is present, so tests of OTHER refusals are not
// swallowed by this one. The record-resolving checks live in evidence_test.go
// and deliberately do not run here.
func validFixtureValidity() *Validity {
	return &Validity{
		Evidence: &Evidence{
			Runs:                []string{"fixture-run-r2", "fixture-run-r3"},
			SampleCount:         192,
			SelectionRuleSHA256: "fixture-selection-rule-hash",
			SteadinessState:     SteadinessPass,
		},
		MeasuredUnder: &MeasuredUnder{
			HistogramBucketsSHA256: "fixture-boundary-hash",
			CPULimit:               "250m",
			MemoryLimit:            "256Mi",
			PerPodRate:             200,
			ImageDigest:            "sha256:fixture",
			ReferenceLoadSHA256:    "fixture-reference-load-hash",
		},
	}
}

func validThresholds(t *testing.T) Thresholds {
	t.Helper()
	latency, rate := 0.2, 0.2
	valid := true
	return Thresholds{
		Window:            "10s",
		WarmSustainedFor:  "1s",
		LatencyEpsilon:    &latency,
		RatePerCPUEpsilon: &rate,
		WarmBaseline: &Baseline{
			P95LatencyMs:         10,
			P95LatencyMsValid:    &valid,
			Validity:             validFixtureValidity(),
			ServedRatePerCPU:     100,
			RecordedFrom:         "fixture",
			RecordedAtPerPodRate: 200,
		},
	}
}

func TestValidate_AcceptsACompleteArtifact(t *testing.T) {
	if err := validThresholds(t).Validate(); err != nil {
		t.Fatalf("Validate() on a complete artifact = %v, want nil", err)
	}
}

// Every field is mandatory, and the message has to name the field an author
// can go and fix -- the whole artifact exists so that no figure is invented,
// which a silent default would defeat.
func TestValidate_RejectsIncompleteArtifactNamingTheField(t *testing.T) {
	zero := 0.0
	negative := -0.1
	tests := []struct {
		name    string
		mutate  func(*Thresholds)
		wantMsg string
	}{
		// The validity block. Without these rows the whole binding could be
		// deleted from Validate() with every Go test in the module still
		// green -- which a review mutation demonstrated. episode.Reset and
		// cmd/control-plane call Validate() and never VerifyEvidence, so for
		// the two paths that gate CAP-4 this is the ONLY check on a validity
		// claim.
		{"a valid baseline with no validity block at all", func(th *Thresholds) {
			th.WarmBaseline.Validity = nil
		}, "warmBaseline.validity"},
		{"a valid baseline with no evidence half", func(th *Thresholds) {
			th.WarmBaseline.Validity.Evidence = nil
		}, "runs"},
		{"a valid baseline with no measuredUnder half", func(th *Thresholds) {
			th.WarmBaseline.Validity.MeasuredUnder = nil
		}, "measuredUnder"},
		{"a validity block whose rate contradicts the baseline's", func(th *Thresholds) {
			th.WarmBaseline.Validity.MeasuredUnder.PerPodRate = 100
		}, "recordedAtPerPodRate"},
		{"a non-positive sample count", func(th *Thresholds) {
			th.WarmBaseline.Validity.Evidence.SampleCount = 0
		}, "sampleCount"},
		{"missing window", func(th *Thresholds) { th.Window = "" }, "window is required"},
		{"unparseable window", func(th *Thresholds) { th.Window = "ten seconds" }, "not a valid duration"},
		{"zero window", func(th *Thresholds) { th.Window = "0s" }, "must be > 0"},
		{"missing latencyEpsilon", func(th *Thresholds) { th.LatencyEpsilon = nil }, "latencyEpsilon is required"},
		{"negative latencyEpsilon", func(th *Thresholds) { th.LatencyEpsilon = &negative }, "latencyEpsilon -0.1 must be >= 0"},
		{"missing ratePerCPUEpsilon", func(th *Thresholds) { th.RatePerCPUEpsilon = nil }, "ratePerCPUEpsilon is required"},
		{"negative ratePerCPUEpsilon", func(th *Thresholds) { th.RatePerCPUEpsilon = &negative }, "ratePerCPUEpsilon -0.1 must be >= 0"},
		{"missing baseline", func(th *Thresholds) { th.WarmBaseline = nil }, "warmBaseline is required"},
		{"zero baseline p95", func(th *Thresholds) { th.WarmBaseline.P95LatencyMs = zero }, "warmBaseline.p95LatencyMs"},
		{"zero baseline rate", func(th *Thresholds) { th.WarmBaseline.ServedRatePerCPU = zero }, "warmBaseline.servedRatePerCPU"},
		{"missing provenance", func(th *Thresholds) { th.WarmBaseline.RecordedFrom = "" }, "warmBaseline.recordedFrom is required"},
		{"missing baseline load", func(th *Thresholds) { th.WarmBaseline.RecordedAtPerPodRate = zero }, "warmBaseline.recordedAtPerPodRate"},
		{"negative baseline load", func(th *Thresholds) { th.WarmBaseline.RecordedAtPerPodRate = negative }, "warmBaseline.recordedAtPerPodRate"},
		{"missing warmSustainedFor", func(th *Thresholds) { th.WarmSustainedFor = "" }, "warmSustainedFor is required"},
		{"unparseable warmSustainedFor", func(th *Thresholds) { th.WarmSustainedFor = "half a minute" }, "not a valid duration"},
		{"zero warmSustainedFor", func(th *Thresholds) { th.WarmSustainedFor = "0s" }, "must be > 0"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			th := validThresholds(t)
			tc.mutate(&th)
			err := th.Validate()
			if err == nil {
				t.Fatalf("Validate() = nil, want an error naming %q", tc.wantMsg)
			}
			if !strings.Contains(err.Error(), tc.wantMsg) {
				t.Fatalf("Validate() = %q, want it to contain %q", err, tc.wantMsg)
			}
		})
	}
}

// An epsilon of exactly 0 is a legal tolerance ("no slack"), which is why
// the fields are pointers: defaulting an absent key to 0 would invent the
// strictest possible judgement instead of refusing to guess.
func TestValidate_AcceptsZeroEpsilonButNotAnAbsentOne(t *testing.T) {
	zero := 0.0
	th := validThresholds(t)
	th.LatencyEpsilon = &zero
	th.RatePerCPUEpsilon = &zero
	if err := th.Validate(); err != nil {
		t.Fatalf("Validate() with explicit zero epsilons = %v, want nil", err)
	}

	th.LatencyEpsilon = nil
	if err := th.Validate(); err == nil {
		t.Fatal("Validate() with an absent latencyEpsilon = nil, want an error: absent must not mean zero")
	}
}

// The window is checked before the epsilons, so a file with several
// problems reports the first one an author would fix rather than an
// arbitrary one.
func TestValidate_ReportsTheFirstOffenderNotAnArbitraryOne(t *testing.T) {
	th := validThresholds(t)
	th.Window = ""
	th.LatencyEpsilon = nil
	th.WarmBaseline = nil

	err := th.Validate()
	if err == nil || !strings.Contains(err.Error(), "window is required") {
		t.Fatalf("Validate() = %v, want the window reported first", err)
	}
}

func TestLoad_RejectsUnknownKey(t *testing.T) {
	path := writeArtifact(t, "window: 10s\nlatencyEpsilson: 0.2\n")
	_, err := Load(path)
	if err == nil {
		t.Fatal("Load() = nil, want an error: a misspelled key must not be silently ignored")
	}
	if !strings.Contains(err.Error(), "parse thresholds") {
		t.Fatalf("Load() = %q, want a parse error naming the file", err)
	}
}

func TestLoad_RejectsMissingFile(t *testing.T) {
	_, err := Load(filepath.Join(t.TempDir(), "absent.yaml"))
	if err == nil || !strings.Contains(err.Error(), "read thresholds") {
		t.Fatalf("Load() = %v, want a read error naming the file", err)
	}
}

// An invalid latency baseline must not produce an authoritative warm verdict.
// These cases pin the WHOLE behaviour, not just that a flag is read: the
// refusal has to deny warmth, deny the streak that leads to it, survive
// repetition, and -- critically -- stop applying as soon as a real reference
// exists. Before Story 10.2 the stale 4.75ms artifact passed the latency half
// of every verdict untested, so a case that merely asserted "not warm" would
// have passed against the old code too for the wrong reason.
func TestJudge_RefusesAnAuthoritativeVerdictOnAnInvalidLatencyBaseline(t *testing.T) {
	th := validThresholds(t)
	invalid := false
	th.WarmBaseline.P95LatencyMsValid = &invalid
	// A sample that WOULD be warm against this baseline on both halves, so
	// the refusal is doing the work rather than the sample failing anyway.
	good := Sample{P95LatencyMs: 1, ServedRatePerCPU: 1000}

	j := New(th, 1)
	v := j.Judge(map[string]Sample{"pod-a": good})["pod-a"]

	if v.Authority != AuthorityRefused {
		t.Fatalf("Authority = %q, want %q", v.Authority, AuthorityRefused)
	}
	if v.Stage == warmup.StageWarm {
		t.Fatal("a pod was latched warm against a baseline declared invalid")
	}
	if v.WarmStreak != 0 {
		t.Fatalf("WarmStreak = %d, want 0: a refused round must not count toward a latch", v.WarmStreak)
	}
	if v.RefP95LatencyMs != 0 {
		t.Fatalf("RefP95LatencyMs = %v, want 0: there is no latency reference to report", v.RefP95LatencyMs)
	}
	// The rate reference IS still valid and is reported, so a reader can see
	// which half was missing rather than reading two zeros as a scrape failure.
	if v.RefServedRatePerCPU != th.WarmBaseline.ServedRatePerCPU {
		t.Fatalf("RefServedRatePerCPU = %v, want the baseline's %v", v.RefServedRatePerCPU, th.WarmBaseline.ServedRatePerCPU)
	}

	// Repetition must not wear the refusal down.
	for round := 0; round < 10; round++ {
		if got := j.Judge(map[string]Sample{"pod-a": good})["pod-a"]; got.Stage == warmup.StageWarm {
			t.Fatalf("round %d latched warm under a refused authority", round+2)
		}
	}
}

// An UNDECLARED validity must refuse too, and must not panic. Judge is
// reachable without Validate() -- internal/scaleoutreport's fixtures build
// Thresholds directly -- so nil has to behave like false rather than like
// true or like a crash. A nil dereference here is how this case was found.
func TestJudge_AnUndeclaredLatencyValidityRefusesRatherThanGrants(t *testing.T) {
	th := validThresholds(t)
	th.WarmBaseline.P95LatencyMsValid = nil

	j := New(th, 1)
	v := j.Judge(map[string]Sample{"pod-a": {P95LatencyMs: 1, ServedRatePerCPU: 1000}})["pod-a"]

	if v.Authority != AuthorityRefused {
		t.Fatalf("Authority = %q, want %q: an undeclared validity must never grant authority", v.Authority, AuthorityRefused)
	}
	if v.Stage == warmup.StageWarm {
		t.Fatal("a pod was latched warm against a baseline that never declared its p95 valid")
	}
}

// The same thresholds must become judgeable the moment a real reference
// exists. This is the procedure a calibration run under an invalid baseline
// has to follow, so it is pinned rather than described: seed two live warm
// pods, reach AuthorityMedian, and the stale baseline never governs.
func TestJudge_AnInvalidBaselineStopsMatteringOnceTheMedianGoverns(t *testing.T) {
	th := validThresholds(t)
	invalid := false
	th.WarmBaseline.P95LatencyMsValid = &invalid

	j := New(th, 1)
	j.SeedPreWindowWarm("warm-1", "warm-2")
	samples := map[string]Sample{
		"warm-1":   {P95LatencyMs: 10, ServedRatePerCPU: 100},
		"warm-2":   {P95LatencyMs: 10, ServedRatePerCPU: 100},
		"newcomer": {P95LatencyMs: 10, ServedRatePerCPU: 100},
	}
	v := j.Judge(samples)["newcomer"]

	if v.Authority != AuthorityMedian {
		t.Fatalf("Authority = %q, want %q: two live warm pods are a reference the stale baseline cannot veto", v.Authority, AuthorityMedian)
	}
	if v.Stage != warmup.StageWarm {
		t.Fatalf("Stage = %q, want warm: the newcomer matches the live median on both halves", v.Stage)
	}
}

// Absence is refused rather than assumed valid. This is the case that stops
// the whole mechanism from being bypassed by simply not writing the field.
func TestValidate_RequiresTheLatencyValidityDeclaration(t *testing.T) {
	th := validThresholds(t)
	th.WarmBaseline.P95LatencyMsValid = nil
	err := th.Validate()
	if err == nil {
		t.Fatal("Validate() accepted a baseline that does not declare whether its p95 is valid")
	}
	if !strings.Contains(err.Error(), "p95LatencyMsValid is required") {
		t.Fatalf("Validate() = %v, want it to name the missing declaration", err)
	}
}

func TestLoad_ReadsACompleteArtifact(t *testing.T) {
	path := writeArtifact(t, `window: 10s
latencyEpsilon: 0.15
ratePerCPUEpsilon: 0.15
warmSustainedFor: 30s
warmBaseline:
  p95LatencyMs: 12.0
  p95LatencyMsValid: true
  servedRatePerCPU: 40.0
  recordedFrom: "run-2026-10-27-catalog-go"
  recordedAtPerPodRate: 200
  validity:
    evidence:
      runs: ["run-2026-10-27-catalog-go-r2", "run-2026-10-27-catalog-go-r3"]
      sampleCount: 192
      selectionRuleSha256: "abc123"
      steadinessState: "PASS"
    measuredUnder:
      histogramBucketsSha256: "def456"
      cpuLimit: "250m"
      memoryLimit: "256Mi"
      perPodRate: 200
      imageDigest: "sha256:deadbeef"
      referenceLoadSha256: "abc123"
`)
	th, err := Load(path)
	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if err := th.Validate(); err != nil {
		t.Fatalf("Validate() = %v", err)
	}
	if th.WarmBaseline.RecordedFrom != "run-2026-10-27-catalog-go" {
		t.Fatalf("RecordedFrom = %q, want the run name from the file", th.WarmBaseline.RecordedFrom)
	}
	// The nested validity block has to survive YAML decoding, not merely
	// satisfy Validate: a block that decoded to zero values would pass no
	// refusal here but would fail every record check later, far from the
	// cause.
	if th.WarmBaseline.Validity == nil {
		t.Fatal("validity did not decode from the artifact")
	}
	if got := th.WarmBaseline.Validity.Evidence.Runs; len(got) != 2 {
		t.Fatalf("evidence.runs decoded as %v, want the two runs in the file", got)
	}
	if got := th.WarmBaseline.Validity.Evidence.SampleCount; got != 192 {
		t.Fatalf("evidence.sampleCount = %d, want 192", got)
	}
	if got := th.WarmBaseline.Validity.MeasuredUnder.CPULimit; got != "250m" {
		t.Fatalf("measuredUnder.cpuLimit = %q, want 250m", got)
	}
	if got := th.WarmBaseline.Validity.MeasuredUnder.PerPodRate; got != 200 {
		t.Fatalf("measuredUnder.perPodRate = %v, want 200", got)
	}
	if th.WarmBaseline.RecordedAtPerPodRate != 200 {
		t.Fatalf("RecordedAtPerPodRate = %v, want 200 from the file", th.WarmBaseline.RecordedAtPerPodRate)
	}
	window, err := th.WindowDuration()
	if err != nil || window.Seconds() != 10 {
		t.Fatalf("WindowDuration() = %v, %v, want 10s", window, err)
	}
	sustained, err := th.WarmSustainedForDuration()
	if err != nil || sustained.Seconds() != 30 {
		t.Fatalf("WarmSustainedForDuration() = %v, %v, want 30s", sustained, err)
	}
}

// With no pod warm there is no median, so the supplied baseline governs --
// AD-24's base case, which is what makes a cold release, a scale from zero
// and CAP-8's single-pod calibration judgeable at all.
func TestJudge_UsesTheBaselineBelowTwoWarmPods(t *testing.T) {
	j := New(validThresholds(t), 1)

	// Comfortably better than the baseline (10ms / 100 rate-per-CPU).
	v := j.Judge(map[string]Sample{"pod-a": {P95LatencyMs: 9, ServedRatePerCPU: 110}})["pod-a"]
	if v.Stage != warmup.StageWarm {
		t.Fatalf("stage = %q, want %q", v.Stage, warmup.StageWarm)
	}
	if v.Authority != AuthorityBaseline {
		t.Fatalf("authority = %q, want %q", v.Authority, AuthorityBaseline)
	}

	// One warm pod is still fewer than two, so the baseline still governs.
	v = j.Judge(map[string]Sample{
		"pod-a": {P95LatencyMs: 9, ServedRatePerCPU: 110},
		"pod-b": {P95LatencyMs: 50, ServedRatePerCPU: 10},
	})["pod-b"]
	if v.Authority != AuthorityBaseline {
		t.Fatalf("authority with one warm pod = %q, want %q", v.Authority, AuthorityBaseline)
	}
	if v.Stage != warmup.StageReadyWarming {
		t.Fatalf("stage of a slow pod = %q, want %q", v.Stage, warmup.StageReadyWarming)
	}
}

// Once two pods are warm the live median takes over from the baseline.
func TestJudge_SwitchesToTheMedianAtTwoWarmPods(t *testing.T) {
	j := New(validThresholds(t), 1)

	warmSamples := map[string]Sample{
		"pod-a": {P95LatencyMs: 8, ServedRatePerCPU: 120},
		"pod-b": {P95LatencyMs: 9, ServedRatePerCPU: 130},
	}
	if got := j.Judge(warmSamples); got["pod-a"].Authority != AuthorityBaseline {
		t.Fatalf("first round authority = %q, want the baseline", got["pod-a"].Authority)
	}
	if warm := j.WarmPods(); len(warm) != 2 {
		t.Fatalf("WarmPods() = %v, want both pods latched warm", warm)
	}

	// Now both are latched, so a third pod is judged against their median:
	// p95 median 8.5ms, rate median 125.
	withCold := map[string]Sample{
		"pod-a": {P95LatencyMs: 8, ServedRatePerCPU: 120},
		"pod-b": {P95LatencyMs: 9, ServedRatePerCPU: 130},
		"pod-c": {P95LatencyMs: 9.5, ServedRatePerCPU: 101},
	}
	v := j.Judge(withCold)["pod-c"]
	if v.Authority != AuthorityMedian {
		t.Fatalf("authority = %q, want %q", v.Authority, AuthorityMedian)
	}
	if v.RefP95LatencyMs != 8.5 {
		t.Fatalf("reference p95 = %v, want the median 8.5", v.RefP95LatencyMs)
	}
	if v.RefServedRatePerCPU != 125 {
		t.Fatalf("reference rate-per-CPU = %v, want the median 125", v.RefServedRatePerCPU)
	}
	// 9.5 <= 8.5*1.2 (10.2) and 101 >= 125*0.8 (100): warm by both rules.
	if v.Stage != warmup.StageWarm {
		t.Fatalf("stage = %q, want %q", v.Stage, warmup.StageWarm)
	}
}

// Both rules must hold. A pod inside the latency tolerance but short on
// rate-per-CPU is not warm -- the asymmetry AD-25's cost model exists to
// create, and the reason a sleep-only slowdown would read as warm.
func TestJudge_RequiresBothSignals(t *testing.T) {
	tests := []struct {
		name   string
		sample Sample
		want   string
	}{
		{"both good", Sample{P95LatencyMs: 10, ServedRatePerCPU: 100}, warmup.StageWarm},
		{"latency just inside", Sample{P95LatencyMs: 12, ServedRatePerCPU: 100}, warmup.StageWarm},
		{"latency just outside", Sample{P95LatencyMs: 12.1, ServedRatePerCPU: 100}, warmup.StageReadyWarming},
		{"rate just inside", Sample{P95LatencyMs: 10, ServedRatePerCPU: 80}, warmup.StageWarm},
		{"rate just outside", Sample{P95LatencyMs: 10, ServedRatePerCPU: 79.9}, warmup.StageReadyWarming},
		{"fast but starved of CPU-efficiency", Sample{P95LatencyMs: 1, ServedRatePerCPU: 10}, warmup.StageReadyWarming},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			j := New(validThresholds(t), 1)
			if got := j.Judge(map[string]Sample{"pod": tc.sample})["pod"].Stage; got != tc.want {
				t.Fatalf("stage = %q, want %q", got, tc.want)
			}
		})
	}
}

// An idle pod reports zero rate-per-CPU. It is not warm: admitting it would
// declare every pod warm the instant it reported zeros, before it had served
// anything at all.
func TestJudge_IdlePodIsNeverWarm(t *testing.T) {
	j := New(validThresholds(t), 1)
	got := j.Judge(map[string]Sample{"pod": {P95LatencyMs: 0, ServedRatePerCPU: 0}})["pod"]
	if got.Stage != warmup.StageReadyWarming {
		t.Fatalf("stage of an idle pod = %q, want %q", got.Stage, warmup.StageReadyWarming)
	}
}

// AD-24 latches warm for the pod's lifetime: both signals move with offered
// load, so without this a spike would send warmed pods back and the
// Ready-to-warmed gap would depend on which sample landed last.
func TestJudge_LatchHoldsThroughADegradedSample(t *testing.T) {
	j := New(validThresholds(t), 1)
	if got := j.Judge(map[string]Sample{"pod": {P95LatencyMs: 9, ServedRatePerCPU: 110}})["pod"].Stage; got != warmup.StageWarm {
		t.Fatalf("stage = %q, want %q", got, warmup.StageWarm)
	}

	// Far outside both tolerances now.
	got := j.Judge(map[string]Sample{"pod": {P95LatencyMs: 900, ServedRatePerCPU: 1}})["pod"]
	if got.Stage != warmup.StageWarm {
		t.Fatalf("stage after a degraded sample = %q, want it latched at %q", got.Stage, warmup.StageWarm)
	}
	if !j.IsWarm("pod") {
		t.Fatal("IsWarm() = false, want the latch to hold")
	}
}

// A pod with no sample this round gets no verdict at all, rather than a
// guessed one: a pod cannot be judged warm across a gap in its series.
func TestJudge_NoSampleMeansNoVerdict(t *testing.T) {
	j := New(validThresholds(t), 1)
	verdicts := j.Judge(map[string]Sample{"pod-a": {P95LatencyMs: 9, ServedRatePerCPU: 110}})
	if _, ok := verdicts["pod-b"]; ok {
		t.Fatal("got a verdict for a pod that reported no sample")
	}
	if j.IsWarm("pod-b") {
		t.Fatal("IsWarm() = true for a pod that was never sampled")
	}
}

// Pods newly judged warm in a round must not move that same round's
// reference, or the verdict would depend on map iteration order. Judging
// the same input repeatedly has to give the same answer.
func TestJudge_IsDeterministicWithinARound(t *testing.T) {
	samples := map[string]Sample{
		"pod-a": {P95LatencyMs: 8, ServedRatePerCPU: 120},
		"pod-b": {P95LatencyMs: 9, ServedRatePerCPU: 130},
		"pod-c": {P95LatencyMs: 40, ServedRatePerCPU: 20},
	}
	first := New(validThresholds(t), 1).Judge(samples)
	for i := 0; i < 20; i++ {
		got := New(validThresholds(t), 1).Judge(samples)
		for pod, want := range first {
			if got[pod] != want {
				t.Fatalf("pod %q verdict %+v on repeat %d, want %+v", pod, got[pod], i, want)
			}
		}
	}
}

// Regression, from a confirmed review finding: a latched-warm pod that
// reports zero rate-per-CPU must not enter the median. Before the fix the
// reference rate collapsed to 0 and the cold pod below was judged warm.
func TestJudge_AnIdleWarmPodDoesNotPoisonTheMedian(t *testing.T) {
	th := validThresholds(t)
	th.WarmBaseline.ServedRatePerCPU = 1000
	j := New(th, 1)

	j.Judge(map[string]Sample{
		"a": {P95LatencyMs: 9, ServedRatePerCPU: 1000},
		"b": {P95LatencyMs: 9, ServedRatePerCPU: 1000},
	})
	if len(j.WarmPods()) != 2 {
		t.Fatalf("setup: WarmPods() = %v, want both latched", j.WarmPods())
	}

	// Both warm pods go idle; a genuinely cold pod reports a terrible rate.
	v := j.Judge(map[string]Sample{
		"a":    {P95LatencyMs: 9, ServedRatePerCPU: 0},
		"b":    {P95LatencyMs: 9, ServedRatePerCPU: 0},
		"cold": {P95LatencyMs: 9, ServedRatePerCPU: 50},
	})
	if v["cold"].Stage == warmup.StageWarm {
		t.Fatalf("cold pod judged warm against reference rate %v", v["cold"].RefServedRatePerCPU)
	}
	// With no comparable warm pod left, the baseline must govern.
	if v["cold"].Authority != AuthorityBaseline {
		t.Fatalf("authority = %q, want %q once no warm pod is comparable", v["cold"].Authority, AuthorityBaseline)
	}
	if v["cold"].RefServedRatePerCPU != 1000 {
		t.Fatalf("reference rate = %v, want the baseline's 1000", v["cold"].RefServedRatePerCPU)
	}
	// The idle warm pods stay warm: the latch is independent of this.
	if v["a"].Stage != warmup.StageWarm || v["b"].Stage != warmup.StageWarm {
		t.Fatalf("idle warm pods = %q/%q, want the latch to hold", v["a"].Stage, v["b"].Stage)
	}
}

func writeArtifact(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "thresholds.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	return path
}

// The Finding 7 scenario, reduced to its mechanics: pods sharing the
// offered rate read BELOW the single-pod baseline, so without seeding they
// never latch, the median is never reached, and a newcomer is judged
// against that same unclearable baseline. Seeding them makes the median
// reachable and the reference load-matched.
func TestJudge_SeedingMakesTheMedianReachableWhenTheBaselineIsUnclearable(t *testing.T) {
	// 70 is below the baseline's warm bar (100 * 0.8 = 80), the way a warm
	// pod sharing the offered rate reads against a baseline measured on one
	// pod carrying all of it.
	shared := map[string]Sample{
		"pod-a": {P95LatencyMs: 9, ServedRatePerCPU: 70},
		"pod-b": {P95LatencyMs: 9, ServedRatePerCPU: 72},
	}

	// Unseeded: neither latches, so the baseline still governs and a
	// newcomer at the same honest load is judged against it too.
	unseeded := New(validThresholds(t), 1)
	got := unseeded.Judge(shared)
	if got["pod-a"].Stage != warmup.StageReadyWarming {
		t.Fatalf("unseeded stage = %q, want %q -- the premise of this test is that it cannot clear the baseline", got["pod-a"].Stage, warmup.StageReadyWarming)
	}
	if warm := unseeded.WarmPods(); len(warm) != 0 {
		t.Fatalf("unseeded WarmPods() = %v, want none latched", warm)
	}
	withNewcomer := map[string]Sample{
		"pod-a": {P95LatencyMs: 9, ServedRatePerCPU: 70},
		"pod-b": {P95LatencyMs: 9, ServedRatePerCPU: 72},
		"pod-c": {P95LatencyMs: 9, ServedRatePerCPU: 71},
	}
	if a := unseeded.Judge(withNewcomer)["pod-c"].Authority; a != AuthorityBaseline {
		t.Fatalf("unseeded newcomer authority = %q, want %q", a, AuthorityBaseline)
	}

	// Seeded: the two pods that predate the run are the reference, so the
	// newcomer is judged against their median (71) and not the baseline.
	seeded := New(validThresholds(t), 1)
	seeded.SeedPreWindowWarm("pod-a", "pod-b")
	if warm := seeded.WarmPods(); len(warm) != 2 {
		t.Fatalf("seeded WarmPods() = %v, want both latched without being judged", warm)
	}
	v := seeded.Judge(withNewcomer)["pod-c"]
	if v.Authority != AuthorityMedian {
		t.Fatalf("seeded newcomer authority = %q, want %q", v.Authority, AuthorityMedian)
	}
	if v.RefServedRatePerCPU != 71 {
		t.Fatalf("reference rate-per-CPU = %v, want the median of the two seeded pods (71)", v.RefServedRatePerCPU)
	}
	if v.Stage != warmup.StageWarm {
		t.Fatalf("stage = %q, want %q -- 71 is at the median, so it is warm", v.Stage, warmup.StageWarm)
	}
}

// A seeded pod must be reportable as an assumption. Without the flag on the
// verdict the recorder would write it as an observed `warmed` transition.
func TestJudge_SeededPodIsMarkedPreWindowAndAJudgedOneIsNot(t *testing.T) {
	j := New(validThresholds(t), 1)
	j.SeedPreWindowWarm("pod-seeded")

	got := j.Judge(map[string]Sample{
		"pod-seeded": {P95LatencyMs: 9, ServedRatePerCPU: 70},
		"pod-judged": {P95LatencyMs: 9, ServedRatePerCPU: 110},
	})
	if !got["pod-seeded"].PreWindowWarm {
		t.Fatal("seeded pod: PreWindowWarm = false, want true")
	}
	if got["pod-seeded"].Stage != warmup.StageWarm {
		t.Fatalf("seeded pod stage = %q, want %q", got["pod-seeded"].Stage, warmup.StageWarm)
	}
	if got["pod-judged"].PreWindowWarm {
		t.Fatal("judged pod: PreWindowWarm = true, want false -- it cleared the bar on its own")
	}
	if got["pod-judged"].Stage != warmup.StageWarm {
		t.Fatalf("judged pod stage = %q, want %q", got["pod-judged"].Stage, warmup.StageWarm)
	}
}

// Seeding latches, it does not fabricate figures: an idle seeded pod has no
// rate-per-CPU to contribute and must stay out of the reference, the same
// rule comparable() already applies to a judged warm pod.
func TestJudge_SeededIdlePodDoesNotEnterTheReference(t *testing.T) {
	j := New(validThresholds(t), 1)
	j.SeedPreWindowWarm("pod-a", "pod-idle")

	v := j.Judge(map[string]Sample{
		"pod-a":    {P95LatencyMs: 9, ServedRatePerCPU: 70},
		"pod-idle": {P95LatencyMs: 9, ServedRatePerCPU: 0},
		"pod-c":    {P95LatencyMs: 9, ServedRatePerCPU: 71},
	})["pod-c"]
	if v.Authority != AuthorityBaseline {
		t.Fatalf("authority = %q, want %q -- one comparable seeded pod is below MinWarmPodsForMedian", v.Authority, AuthorityBaseline)
	}
}

// The rule Findings 10 and 12 bought: meeting the criterion once is a noise
// crossing, not a warm pod. Replayed against the real series, Go's reported
// 1.5s gap was a single qualifying tick and Java's 91.5s was three.
func TestJudge_LatchesOnlyAfterTheCriterionHoldsForSustainedRounds(t *testing.T) {
	j := New(validThresholds(t), 3)
	good := map[string]Sample{"pod-a": {P95LatencyMs: 9, ServedRatePerCPU: 110}}
	bad := map[string]Sample{"pod-a": {P95LatencyMs: 9, ServedRatePerCPU: 10}}

	for round, want := range []int{1, 2} {
		v := j.Judge(good)["pod-a"]
		if v.Stage != warmup.StageReadyWarming {
			t.Fatalf("round %d: stage = %q, want %q -- 3 rounds are required", round+1, v.Stage, warmup.StageReadyWarming)
		}
		if v.WarmStreak != want {
			t.Fatalf("round %d: streak = %d, want %d", round+1, v.WarmStreak, want)
		}
	}
	v := j.Judge(good)["pod-a"]
	if v.Stage != warmup.StageWarm {
		t.Fatalf("third qualifying round: stage = %q, want %q", v.Stage, warmup.StageWarm)
	}
	if v.WarmStreak != 3 {
		t.Fatalf("streak on the latching round = %d, want the full sustained count 3 so the caller can date warm to the first of them", v.WarmStreak)
	}
	// Latched for the pod's lifetime, as before.
	if j.Judge(bad)["pod-a"].Stage != warmup.StageWarm {
		t.Fatal("a latched pod must stay warm through a degraded sample")
	}
}

// A dip discards the progress: the criterion has to hold continuously, so
// the transient crossings the real runs produced can never accumulate into
// a latch across the gaps between them.
func TestJudge_OneFailingRoundResetsTheStreak(t *testing.T) {
	j := New(validThresholds(t), 3)
	good := map[string]Sample{"pod-a": {P95LatencyMs: 9, ServedRatePerCPU: 110}}
	bad := map[string]Sample{"pod-a": {P95LatencyMs: 9, ServedRatePerCPU: 10}}

	j.Judge(good)
	j.Judge(good)
	if s := j.Judge(bad)["pod-a"].WarmStreak; s != 0 {
		t.Fatalf("streak after a failing round = %d, want 0", s)
	}
	// Two more good rounds must not be enough: the count restarted.
	j.Judge(good)
	if v := j.Judge(good)["pod-a"]; v.Stage == warmup.StageWarm {
		t.Fatal("latched after 2 rounds following a reset, want still ready-warming")
	}
	if v := j.Judge(good)["pod-a"]; v.Stage != warmup.StageWarm {
		t.Fatal("not latched after 3 rounds following a reset")
	}
}

// A round the pod is absent from breaks the streak too: sustained warmth
// means uninterrupted evidence, and an unscrapable round is the gap a pod
// "cannot be judged warm across".
func TestJudge_AGapResetsTheStreak(t *testing.T) {
	j := New(validThresholds(t), 3)
	good := map[string]Sample{"pod-a": {P95LatencyMs: 9, ServedRatePerCPU: 110}}

	j.Judge(good)
	j.Judge(good)
	j.Judge(map[string]Sample{}) // pod unscrapable this round: no verdict at all
	if v := j.Judge(good)["pod-a"]; v.WarmStreak != 1 {
		t.Fatalf("streak after a gap = %d, want 1 -- the gap discarded the earlier rounds", v.WarmStreak)
	}
}

// A seeded reference pod is warm immediately: it is not being judged, so
// there is nothing for a sustained criterion to apply to.
func TestJudge_SeedingIgnoresTheSustainedRequirement(t *testing.T) {
	j := New(validThresholds(t), 10)
	j.SeedPreWindowWarm("pod-a")
	v := j.Judge(map[string]Sample{"pod-a": {P95LatencyMs: 9, ServedRatePerCPU: 70}})["pod-a"]
	if v.Stage != warmup.StageWarm || !v.PreWindowWarm {
		t.Fatalf("seeded pod: stage %q, preWindow %v -- want warm immediately", v.Stage, v.PreWindowWarm)
	}
}

func TestThresholds_SustainedRoundsRoundsUpAndNeverReturnsZero(t *testing.T) {
	th := validThresholds(t)
	th.WarmSustainedFor = "30s"
	for _, tc := range []struct {
		interval time.Duration
		want     int
	}{
		{time.Second, 30},
		{2 * time.Second, 15},
		{4 * time.Second, 8}, // 7.5 rounds up: the duration is a floor
		{time.Minute, 1},     // a coarser interval than the duration still judges once
	} {
		got, err := th.SustainedRounds(tc.interval)
		if err != nil {
			t.Fatalf("SustainedRounds(%s) = %v", tc.interval, err)
		}
		if got != tc.want {
			t.Fatalf("SustainedRounds(%s) = %d, want %d", tc.interval, got, tc.want)
		}
	}
	if _, err := th.SustainedRounds(0); err == nil {
		t.Fatal("SustainedRounds(0) = nil error, want a refusal")
	}
}

// TestJudge_IsPreWindowWarm pins the accessor CAP-4's reset reads when a
// pod is latched warm but has no verdict in the round being reported --
// which is every seeded pod on a run's first tick, since there is nothing
// to difference a rate against yet.
func TestJudge_IsPreWindowWarm(t *testing.T) {
	j := New(validThresholds(t), 1)
	j.SeedPreWindowWarm("pod-seeded")

	if !j.IsPreWindowWarm("pod-seeded") {
		t.Error("IsPreWindowWarm(seeded) = false, want true")
	}
	if j.IsPreWindowWarm("pod-unknown") {
		t.Error("IsPreWindowWarm(unknown) = true, want false")
	}

	// A pod judged warm by measurement is warm but NOT pre-window: the
	// distinction is the whole point of the accessor.
	v := j.Judge(map[string]Sample{"pod-judged": {P95LatencyMs: 1, ServedRatePerCPU: 1e6}})
	if v["pod-judged"].Stage != warmup.StageWarm {
		t.Fatalf("pod-judged stage = %q, want it latched warm", v["pod-judged"].Stage)
	}
	if !j.IsWarm("pod-judged") {
		t.Fatal("IsWarm(pod-judged) = false, want true")
	}
	if j.IsPreWindowWarm("pod-judged") {
		t.Error("IsPreWindowWarm(pod-judged) = true, want false -- it was measured, not seeded")
	}
}
