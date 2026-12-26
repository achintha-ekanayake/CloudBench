package warmjudge

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A stand-in resolver. Its whole purpose is to DISAGREE with the claim on
// demand: a verification that echoed the baseline instead of reading the
// records would pass every case below, so each test pins which side wins.
type stubResolver struct {
	recs map[string]RunRecord
	err  map[string]error
}

func (s stubResolver) Resolve(id string) (RunRecord, error) {
	if e, ok := s.err[id]; ok {
		return RunRecord{}, e
	}
	r, ok := s.recs[id]
	if !ok {
		return RunRecord{}, errors.New("no such run")
	}
	return r, nil
}

const (
	fixtureHash    = "0000000000000000000000000000000000000000000000000000000000000001"
	fixtureBuckets = "0000000000000000000000000000000000000000000000000000000000000002"
)

// agreeing builds a baseline and a resolver that agree on every checked fact.
// Every negative case below perturbs exactly ONE of them, so the case names
// the disagreement rather than a pile of them.
func agreeing(t *testing.T) (Thresholds, EvidenceContext, stubResolver) {
	t.Helper()
	th := validThresholds(t)
	v := th.WarmBaseline.Validity
	v.Evidence.Runs = []string{"r2", "r3"}
	v.Evidence.SampleCount = 192
	v.Evidence.SelectionRuleSHA256 = fixtureHash
	v.Evidence.SteadinessState = SteadinessPass
	v.MeasuredUnder.HistogramBucketsSHA256 = fixtureBuckets
	v.MeasuredUnder.ReferenceLoadSHA256 = fixtureHash
	v.MeasuredUnder.CPULimit = "250m"
	v.MeasuredUnder.ImageDigest = "sha256:abc"
	v.MeasuredUnder.PerPodRate = 200
	v.MeasuredUnder.MemoryLimit = "256Mi"
	th.WarmBaseline.RecordedAtPerPodRate = 200

	ctx := EvidenceContext{
		RegisteredRecordSHA256: fixtureHash,
		HistogramBucketsSHA256: fixtureBuckets,
		RatifiedPerPodRate:     200,
		SelectionFraction:      0.4,
		// Resolved, so the accepting path is reachable at all. The committed
		// record's band is provisional and under it NO baseline can be valid;
		// TestVerifyEvidence_RefusesAPassClaimWhileTheBandIsProvisional
		// pins that, and this fixture stands in for the band Story 10.4's
		// declared tuning run will resolve.
		SteadinessBandResolved: true,
		RatifiedCPULimit:       "250m",
		RatifiedMemoryLimit:    "256Mi",
		// Per runtime. The fixture runs are go runs, so a band registered
		// for another runtime must NOT judge them.
		BandsPerRuntime: map[string]float64{"go": 0.4},
	}
	// 240 comparable samples in the run, of which the registered rule selects
	// the last 40% -- 96. The baseline states 192, the two runs' selected
	// windows pooled, which is the figure calibration/runs/README.md records
	// for the real 2026-10-27 runs. A verifier recomputing the RUN TOTAL
	// would want 480 here and refuse the truthful baseline.
	one := 1
	rec := RunRecord{OfferedRate: 200, CPULimit: "250m", Mode: "bootstrap",
		ReplicasFrom: &one, ReplicasTo: &one, DistinctPods: 1,
		ImageDigest: "sha256:abc", Runtime: "go", ComparableSamples: 240}
	return th, ctx, stubResolver{recs: map[string]RunRecord{"r2": rec, "r3": rec}}
}

// The positive case. Without it every refusal below could be passing because
// the verification refuses everything.
func TestVerifyEvidence_AcceptsABaselineWhoseRecordsAgree(t *testing.T) {
	th, ctx, res := agreeing(t)
	if err := th.VerifyEvidence(ctx, res); err != nil {
		t.Fatalf("VerifyEvidence() = %v, want nil: every claim resolves and matches", err)
	}
}

func TestVerifyEvidence_RefusesEachDisagreement(t *testing.T) {
	for _, tc := range []struct {
		name    string
		perturb func(*Thresholds, *EvidenceContext, *stubResolver)
		want    string
	}{
		{
			name: "a named run does not resolve",
			perturb: func(_ *Thresholds, _ *EvidenceContext, r *stubResolver) {
				delete(r.recs, "r3")
			},
			want: "does not resolve",
		},
		{
			name: "the run was taken at a different rate",
			perturb: func(_ *Thresholds, _ *EvidenceContext, r *stubResolver) {
				rec := r.recs["r2"]
				rec.OfferedRate = 350
				r.recs["r2"] = rec
			},
			want: "offered rate",
		},
		{
			name: "the run is not a bootstrap run",
			perturb: func(_ *Thresholds, _ *EvidenceContext, r *stubResolver) {
				rec := r.recs["r2"]
				rec.Mode = "scale"
				r.recs["r2"] = rec
			},
			want: "bootstrap",
		},
		{
			name: "the run had a different cpu limit",
			perturb: func(_ *Thresholds, _ *EvidenceContext, r *stubResolver) {
				rec := r.recs["r2"]
				rec.CPULimit = "500m"
				r.recs["r2"] = rec
			},
			want: "cpu limit",
		},
		{
			name: "the run was taken on a different image",
			perturb: func(_ *Thresholds, _ *EvidenceContext, r *stubResolver) {
				rec := r.recs["r2"]
				rec.ImageDigest = "sha256:other"
				r.recs["r2"] = rec
			},
			want: "image",
		},
		{
			name: "the stated sample count does not recompute",
			perturb: func(th *Thresholds, _ *EvidenceContext, _ *stubResolver) {
				th.WarmBaseline.Validity.Evidence.SampleCount = 1000
			},
			want: "recompute",
		},
		{
			name: "the selection rule is not the registered one",
			perturb: func(th *Thresholds, _ *EvidenceContext, _ *stubResolver) {
				th.WarmBaseline.Validity.Evidence.SelectionRuleSHA256 = "stale"
			},
			want: "no longer in force",
		},
		{
			name: "the reference load record is not the registered one",
			perturb: func(th *Thresholds, _ *EvidenceContext, _ *stubResolver) {
				th.WarmBaseline.Validity.MeasuredUnder.ReferenceLoadSHA256 = "stale"
			},
			want: "reference load record",
		},
		{
			name: "the evidence names a barred tuning run",
			perturb: func(_ *Thresholds, c *EvidenceContext, _ *stubResolver) {
				c.BarredTuningRuns = []string{"r3"}
			},
			want: "circular",
		},
		{
			name: "the ratified rate was not supplied",
			perturb: func(_ *Thresholds, c *EvidenceContext, _ *stubResolver) {
				c.RatifiedPerPodRate = 0
			},
			want: "ratified reference load was not supplied",
		},
		{
			name: "the registered record hash was not supplied",
			perturb: func(_ *Thresholds, c *EvidenceContext, _ *stubResolver) {
				c.RegisteredRecordSHA256 = ""
			},
			want: "refusing rather than accepting a claim nothing was compared to",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			th, ctx, res := agreeing(t)
			tc.perturb(&th, &ctx, &res)
			err := th.VerifyEvidence(ctx, res)
			if err == nil {
				t.Fatal("VerifyEvidence() = nil, want a refusal")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("VerifyEvidence() = %v, want it to name %q", err, tc.want)
			}
		})
	}
}

// Boundary drift must be refused BOTH ways. A one-sided check would let a
// baseline measured under newer boundaries than the running binary through,
// which is the same defect pointing the other way.
func TestVerifyEvidence_RefusesBoundaryDriftInBothDirections(t *testing.T) {
	for _, tc := range []struct{ name, recorded, exported string }{
		{"recorded predates the exported", "older-hash", fixtureBuckets},
		{"recorded postdates the exported", fixtureBuckets, "newer-hash"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			th, ctx, res := agreeing(t)
			th.WarmBaseline.Validity.MeasuredUnder.HistogramBucketsSHA256 = tc.recorded
			ctx.HistogramBucketsSHA256 = tc.exported
			err := th.VerifyEvidence(ctx, res)
			if err == nil {
				t.Fatal("boundary drift was accepted")
			}
			if !strings.Contains(err.Error(), "re-measure rather than re-stamp") {
				t.Fatalf("= %v, want the re-measure refusal", err)
			}
		})
	}
}

// An UNDECIDABLE gate never grants validity -- which is the state every
// baseline is in today, because the steadiness band carries no value.
func TestVerifyEvidence_AnUndecidableSteadinessNeverGrantsValidity(t *testing.T) {
	for _, state := range []string{"UNDECIDABLE", "FAIL", ""} {
		t.Run(state, func(t *testing.T) {
			th, ctx, res := agreeing(t)
			th.WarmBaseline.Validity.Evidence.SteadinessState = state
			err := th.VerifyEvidence(ctx, res)
			if err == nil {
				t.Fatalf("steadinessState %q granted validity", state)
			}
			if !strings.Contains(err.Error(), "steadinessState") {
				t.Fatalf("= %v, want it to name the gate", err)
			}
		})
	}
}

// An invalid baseline makes no claim, so nothing is verified and the resolver
// is never consulted. Asserted with a resolver that would fail if called.
func TestVerifyEvidence_AnInvalidBaselineIsNotChecked(t *testing.T) {
	th, ctx, _ := agreeing(t)
	no := false
	th.WarmBaseline.P95LatencyMsValid = &no
	exploding := stubResolver{err: map[string]error{
		"r2": errors.New("the resolver was consulted for an invalid baseline"),
		"r3": errors.New("the resolver was consulted for an invalid baseline"),
	}}
	if err := th.VerifyEvidence(ctx, exploding); err != nil {
		t.Fatalf("VerifyEvidence() = %v, want nil: an invalid baseline makes no claim to verify", err)
	}
}

// The shipped resolver, against a real directory: it must recompute the count
// from the series rather than read it from anywhere.
func TestDirRunResolver_RecomputesTheCountFromTheSeries(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "run-a")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("run.json", `{"offered_rate":200,"cpu_limit":"250m","mode":"bootstrap","image_digest":"sha256:abc"}`)
	// Three comparable rows; the rest must each be excluded for its own
	// reason, so a resolver that counted lines would read 6.
	write("scaleout-samples-catalog.jsonl", strings.Join([]string{
		`{"served_rate_per_cpu":10,"p95_latency_ms":1}`,
		`{"served_rate_per_cpu":10,"p95_latency_ms":0}`,
		`{"served_rate_per_cpu":0,"p95_latency_ms":1}`,
		`{"served_rate_per_cpu":10}`,
		`{"p95_latency_ms":1}`,
		`{"served_rate_per_cpu":10,"p95_latency_ms":2}`,
		``,
	}, "\n"))

	got, err := DirRunResolver{Root: root}.Resolve("run-a")
	if err != nil {
		t.Fatalf("Resolve() = %v", err)
	}
	if got.ComparableSamples != 3 {
		t.Fatalf("ComparableSamples = %d, want 3: a zero rate, and either signal absent, are each excluded", got.ComparableSamples)
	}
	if got.OfferedRate != 200 || got.Mode != "bootstrap" || got.CPULimit != "250m" {
		t.Fatalf("record decoded as %+v", got)
	}
}

func TestDirRunResolver_RefusesWhatItCannotRecompute(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "run-b")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "run.json"), []byte(`{"offered_rate":200}`), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := DirRunResolver{Root: root}.Resolve("run-b")
	if err == nil {
		t.Fatal("a run with no sample series resolved anyway")
	}
	if !strings.Contains(err.Error(), "must not be trusted") {
		t.Fatalf("= %v, want it to say the stated count cannot be trusted", err)
	}
}

// A run id is a directory name, never a path.
func TestDirRunResolver_RefusesARunIdThatEscapesTheRoot(t *testing.T) {
	for _, id := range []string{"..", "../elsewhere", "a/b", ""} {
		if _, err := (DirRunResolver{Root: t.TempDir()}).Resolve(id); err == nil {
			t.Fatalf("Resolve(%q) was accepted", id)
		}
	}
}

// TestVerifyEvidence_RefusesAPassClaimWhileTheBandIsProvisional is the case
// the review's most serious finding asked for. The first implementation
// compared the baseline's own steadinessState to the literal "PASS" and read
// the registered band nowhere, so the only thing stopping a baseline from
// passing the gate was nobody having typed PASS -- the same bare assertion
// p95LatencyMsValid was, moved one field down.
func TestVerifyEvidence_RefusesAPassClaimWhileTheBandIsProvisional(t *testing.T) {
	th, ctx, res := agreeing(t)
	ctx.SteadinessBandResolved = false
	err := th.VerifyEvidence(ctx, res)
	if err == nil {
		t.Fatal("a PASS claim was accepted while the registered band carries no value")
	}
	for _, want := range []string{"UNDECIDABLE", "carries no value"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal %q does not name %q", err, want)
		}
	}
}

// TestVerifyEvidence_CountsTheSelectedWindowNotTheRunTotal is the
// discriminating case: a verifier recomputing the run total accepts 480 and
// refuses the truthful 192.
func TestVerifyEvidence_CountsTheSelectedWindowNotTheRunTotal(t *testing.T) {
	th, ctx, res := agreeing(t)
	if err := th.VerifyEvidence(ctx, res); err != nil {
		t.Fatalf("the truthful selected-window count was refused: %v", err)
	}
	th.WarmBaseline.Validity.Evidence.SampleCount = 480
	err := th.VerifyEvidence(ctx, res)
	if err == nil {
		t.Fatal("the run total was accepted where the selected window was required")
	}
	if !strings.Contains(err.Error(), "SELECTED window") {
		t.Errorf("refusal %q does not say which quantity it wanted", err)
	}
}

func TestSelectedSampleCount_AgreesWithTheRegisteredRule(t *testing.T) {
	// The same boundaries calibration/test_records.py pins, so the Go and
	// Python halves of the rule cannot drift. 5 is the tie case: Go's
	// math.Round goes away from zero, Python's round() to even, and both
	// must land on 2 -- which is why the arithmetic here is an explicit
	// floor(x+0.5) rather than either language's default.
	for _, c := range []struct{ total, want int }{
		{240, 96}, {10, 4}, {7, 3}, {5, 2}, {3, 1}, {2, 1}, {1, 1},
	} {
		if got := selectedSampleCount(c.total, 0.4); got != c.want {
			t.Errorf("selectedSampleCount(%d, 0.4) = %d, want %d", c.total, got, c.want)
		}
	}
}

func TestVerifyEvidence_RefusesTheRemainingDisagreements(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*Thresholds, *EvidenceContext, *stubResolver)
		want string
	}{
		{"the same run is named twice", func(th *Thresholds, _ *EvidenceContext, _ *stubResolver) {
			th.WarmBaseline.Validity.Evidence.Runs = []string{"r2", "r2"}
		}, "twice"},
		{"a run record carries no image digest", func(_ *Thresholds, _ *EvidenceContext, r *stubResolver) {
			rec := r.recs["r2"]
			rec.ImageDigest = ""
			r.recs["r2"] = rec
		}, "records no image digest"},
		{"the cpu limit is not the ratified one", func(th *Thresholds, _ *EvidenceContext, r *stubResolver) {
			th.WarmBaseline.Validity.MeasuredUnder.CPULimit = "500m"
			rec := r.recs["r2"]
			rec.CPULimit = "500m"
			r.recs["r2"] = rec
			rec2 := r.recs["r3"]
			rec2.CPULimit = "500m"
			r.recs["r3"] = rec2
		}, "ratified condition set"},
		{"the memory limit is not the ratified one", func(th *Thresholds, _ *EvidenceContext, _ *stubResolver) {
			th.WarmBaseline.Validity.MeasuredUnder.MemoryLimit = "512Mi"
		}, "memory limit"},
		{"the condition set was not supplied", func(_ *Thresholds, c *EvidenceContext, _ *stubResolver) {
			c.RatifiedCPULimit = ""
		}, "condition set was not supplied"},
		{"the selection fraction was not supplied", func(_ *Thresholds, c *EvidenceContext, _ *stubResolver) {
			c.SelectionFraction = 0
		}, "selection fraction"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			th, ctx, res := agreeing(t)
			c.mut(&th, &ctx, &res)
			err := th.VerifyEvidence(ctx, res)
			if err == nil {
				t.Fatalf("%s was accepted", c.name)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("refusal %q does not name %q", err, c.want)
			}
		})
	}
}

// TestVerifyEvidence_TheBandIsPerRuntime pins "no figure is inferred from
// another runtime" as a mechanical refusal rather than a convention.
func TestVerifyEvidence_TheBandIsPerRuntime(t *testing.T) {
	t.Run("another runtime's band does not judge this one", func(t *testing.T) {
		th, ctx, res := agreeing(t)
		ctx.BandsPerRuntime = map[string]float64{"java": 0.4}
		err := th.VerifyEvidence(ctx, res)
		if err == nil {
			t.Fatal("a go baseline was judged by java's band")
		}
		if !strings.Contains(err.Error(), "NOT a substitute") {
			t.Errorf("refusal %q does not say why", err)
		}
	})
	t.Run("a baseline pooling two runtimes is refused", func(t *testing.T) {
		th, ctx, res := agreeing(t)
		other := res.recs["r3"]
		other.Runtime = "java"
		res.recs["r3"] = other
		err := th.VerifyEvidence(ctx, res)
		if err == nil {
			t.Fatal("a baseline pooling a go and a java run was accepted")
		}
		if !strings.Contains(err.Error(), "ONE runtime") {
			t.Errorf("refusal %q does not name the rule", err)
		}
	})
	t.Run("a run declaring no runtime is refused", func(t *testing.T) {
		th, ctx, res := agreeing(t)
		r := res.recs["r2"]
		r.Runtime = ""
		res.recs["r2"] = r
		if err := th.VerifyEvidence(ctx, res); err == nil {
			t.Fatal("a run with no runtime was accepted")
		}
	})
}

func TestRuntimeFromConditions(t *testing.T) {
	// Graded against the real records' own condition strings, so the Go and
	// Python readers cannot drift on the format they parse.
	for in, want := range map[string]string{
		"runtime-go,rate-200,cpu-limit-250m": "go",
		"rate-200,runtime-java,single-node":  "java",
		" runtime-python , rate-200 ":        "python",
		"rate-200,cpu-limit-250m":            "",
		"":                                   "",
	} {
		if got := runtimeFromConditions(in); got != want {
			t.Errorf("runtimeFromConditions(%q) = %q, want %q", in, got, want)
		}
	}
}

// The 2026-12-22 experimental discrepancy, as a regression on the Go side.
// Sixteen runs were taken at two replicas sharing the offered rate, so per-pod
// load was ~100 req/s against a registered 200 while every field a reader
// checks still said 200.
func TestVerifyEvidence_RefusesARunDeclaringTwoClasses(t *testing.T) {
	// A run that both fits the band and carries a baseline makes the band
	// circular, which is the one failure the tuning-run bar exists to
	// prevent. Naming discipline is not a control, so it is refused here.
	th, ctx, res := agreeing(t)
	stub := res
	for id, rec := range stub.recs {
		rec.RunClasses = []string{"tuning-run", "baseline-run"}
		stub.recs[id] = rec
	}
	err := th.VerifyEvidence(ctx, stub)
	if err == nil {
		t.Fatalf("a run serving two purposes must not support a baseline")
	}
	if !strings.Contains(err.Error(), "circular") {
		t.Errorf("the refusal must say why two classes matter, got: %v", err)
	}
}

func TestRunClassesFromConditions(t *testing.T) {
	// Read out of the run's own conditions, and tolerant of the spacing a
	// hand-written condition set carries.
	got := runClassesFromConditions("runtime-go, tuning-run ,rate-200")
	if len(got) != 1 || got[0] != "tuning-run" {
		t.Errorf("want [tuning-run], got %v", got)
	}
	if n := len(runClassesFromConditions("tuning-run,baseline-run")); n != 2 {
		t.Errorf("want 2 classes, got %d", n)
	}
	if n := len(runClassesFromConditions("runtime-go,image-cached")); n != 0 {
		t.Errorf("want no classes, got %d", n)
	}
	// The fourth class, added by Story 10.4d. This Go list mirrors
	// calibration/records.py's RUN_CLASSES, and a calibration run that read
	// as "no class declared" would be refused as unclassed rather than
	// routed to its own corpus.
	got = runClassesFromConditions("runtime-go,calibration-run,rate-200")
	if len(got) != 1 || got[0] != "calibration-run" {
		t.Errorf("want [calibration-run], got %v", got)
	}
	// Exclusivity still has to see it: a run declaring the fourth class and
	// any other has served two purposes, and VerifyEvidence refuses that.
	if n := len(runClassesFromConditions("calibration-run,baseline-run")); n != 2 {
		t.Errorf("want 2 classes, got %d", n)
	}
}

func TestVerifyEvidence_RefusesARunTakenOnMoreThanOnePod(t *testing.T) {
	th, ctx, res := agreeing(t)
	two := 2
	stub := res
	for id, rec := range stub.recs {
		rec.ReplicasFrom, rec.ReplicasTo = &two, &two
		stub.recs[id] = rec
	}
	err := th.VerifyEvidence(ctx, stub)
	if err == nil {
		t.Fatal("a two-replica run was accepted as a single-pod baseline")
	}
	if !strings.Contains(err.Error(), "two pods at one instant") {
		t.Errorf("refusal %q does not explain the interleaving", err)
	}
	if !strings.Contains(err.Error(), "100") {
		t.Errorf("refusal %q does not state the actual per-pod rate", err)
	}
}

func TestVerifyEvidence_RefusesAnAbsentReplicaCount(t *testing.T) {
	// Required with no default: the offered rate equals the per-pod rate only
	// at one replica, so an absent count must not read as one pod.
	th, ctx, res := agreeing(t)
	stub := res
	for id, rec := range stub.recs {
		rec.ReplicasFrom, rec.ReplicasTo = nil, nil
		stub.recs[id] = rec
	}
	if err := th.VerifyEvidence(ctx, stub); err == nil {
		t.Fatal("a run with no replica count was accepted")
	} else if !strings.Contains(err.Error(), "refuses rather than being assumed") {
		t.Errorf("refusal %q does not say an absent count refuses", err)
	}
}

func TestVerifyEvidence_RefusesAnInterleavedSeries(t *testing.T) {
	// Belt and braces: even at a declared single replica, a series carrying
	// more than one pod is between-pod dispersion.
	th, ctx, res := agreeing(t)
	stub := res
	for id, rec := range stub.recs {
		rec.DistinctPods = 2
		stub.recs[id] = rec
	}
	if err := th.VerifyEvidence(ctx, stub); err == nil {
		t.Fatal("an interleaved series was accepted")
	} else if !strings.Contains(err.Error(), "between-pod dispersion") {
		t.Errorf("refusal %q does not name the defect", err)
	}
}
