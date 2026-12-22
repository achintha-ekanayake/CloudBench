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
	th.WarmBaseline.RecordedAtPerPodRate = 200

	ctx := EvidenceContext{
		RegisteredRecordSHA256: fixtureHash,
		HistogramBucketsSHA256: fixtureBuckets,
		RatifiedPerPodRate:     200,
	}
	rec := RunRecord{OfferedRate: 200, CPULimit: "250m", Mode: "bootstrap",
		ImageDigest: "sha256:abc", ComparableSamples: 96}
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
