package warmjudge

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Verifying a baseline's claim to be a measurement.
//
// Thresholds.Validate checks the shape of the validity block. Nothing it can
// see proves the block is TRUE: a complete-looking block earns nothing, and
// this repository's pitfall list names the failure being avoided -- "a refusal
// for an unresolvable field path is not a test that the paths resolve."
//
// So every claim here is checked by RESOLVING a record or RECOMPUTING a figure
// against the calibration records the baseline names. The resolver is injected
// rather than hardcoded so that a test can supply one whose answers DISAGREE
// with the claim, which is the only way to show the verification reads the
// records instead of echoing them.

// RunRecord is the part of a calibration run record this verification reads.
// Deliberately not the whole record: a struct that mirrored the file would
// couple the judge to fields it has no business asserting about.
type RunRecord struct {
	// OfferedRate is the rate the run itself recorded offering. It must
	// agree with both the baseline and the registered reference load --
	// three figures agreeing, so that one copied from another is caught.
	OfferedRate float64
	CPULimit    string
	Mode        string
	ImageDigest string
	// Runtime is read out of the run record's own declared conditions
	// (`runtime-<name>`), never taken from a baseline's word for itself: the
	// runtime decides which band judges the run, so a claimed runtime would
	// let a run be judged by another runtime's band.
	Runtime string
	// ComparableSamples is recomputed from the run's own sample series by
	// the resolver, never read from a field someone wrote down.
	ComparableSamples int
	// ReplicasFrom and ReplicasTo are the run's own replica counts. They are
	// pointers because the field is REQUIRED with no default: the offered
	// rate equals the per-pod rate only at one replica, so a record that
	// omits the count must refuse rather than read as a single-pod run.
	// Sixteen runs on 2026-12-22 were taken at two replicas sharing the
	// offered rate -- per-pod load ~100 req/s against a registered 200 --
	// and every field a reader checks still said 200.
	ReplicasFrom *int
	ReplicasTo   *int
	// DistinctPods is recomputed from the run's own sample series. The
	// recorder writes one row per pod per round, so a multi-pod run's series
	// is A,B,A,B and every adjacent pair is two pods at one instant rather
	// than one pod across time: a steadiness figure over it is between-pod
	// dispersion. 3,063 of 3,063 selected-window transitions in those
	// sixteen runs were cross-pod.
	DistinctPods int
	// RunClasses are the mutually exclusive class markers the run declares
	// (`tuning-run`, `validation-run`, `baseline-run`, `calibration-run`),
	// read out of its own conditions. A run that declares more than one has
	// fed two purposes at once: a run that both fits the band and carries a
	// baseline makes the band circular, and naming discipline is not a
	// control.
	//
	// The list is a MIRROR of calibration/records.py's RUN_CLASSES and must
	// stay equal to it. `calibration-run` was added by Story 10.4d and this
	// copy had to move with it; nothing held the two together until that
	// story added the cross-language case, unlike the histogram boundaries,
	// which HistogramBucketsAgreeAcrossEveryRuntime has pinned since 10.1.
	RunClasses []string
}

// runClassesFromConditions reads the mutually exclusive run-class markers out
// of a run record's own declared conditions.
//
// Keep this list equal to calibration/records.py's RUN_CLASSES: a Python case
// parses it out of this source and fails naming both sites if they diverge.
func runClassesFromConditions(conditions string) []string {
	var got []string
	for _, class := range []string{"tuning-run", "validation-run", "baseline-run", "calibration-run"} {
		for _, c := range strings.Split(conditions, ",") {
			if strings.TrimSpace(c) == class {
				got = append(got, class)
				break
			}
		}
	}
	return got
}

// RunResolver turns a run id into the record it names, or reports that it
// names nothing. A run id is not evidence until it resolves.
type RunResolver interface {
	Resolve(runID string) (RunRecord, error)
}

// EvidenceContext is what the registered calibration records say. The caller
// supplies it because the judge must not reach for files on its own: a
// verification that silently found its own authority could not be tested
// against a disagreeing one.
type EvidenceContext struct {
	// RegisteredRecordSHA256 is records.json's content hash. Both the
	// selection rule and the reference load hashes in a baseline must equal
	// it, because the two register together.
	RegisteredRecordSHA256 string
	// HistogramBucketsSHA256 is what the binary exports, from
	// metricsmw.BucketBoundariesSHA256.
	HistogramBucketsSHA256 string
	RatifiedPerPodRate     float64
	// BarredTuningRuns are runs used to fit the steadiness band. A baseline
	// naming one is refused: a band fitted on a run that also feeds a
	// baseline is circular.
	BarredTuningRuns []string
	// SelectionFraction is the registered rule's fraction. A baseline's
	// sampleCount is checked against the count this selects, NOT the run
	// total: the committed Go bootstrap runs carry 240 comparable samples
	// each and the baselines they produced were pooled from 192.
	SelectionFraction float64
	// BandsPerRuntime is the registered band for each runtime that has one.
	// A runtime absent from this map has no band and its baseline cannot be
	// judged -- another runtime's band is NOT a substitute, which is what
	// "no figure is inferred from another runtime" means mechanically.
	BandsPerRuntime map[string]float64
	// SteadinessBandResolved reports whether the registered steadiness band
	// carries a value. While it does not, the gate cannot be satisfied by
	// anyone and every validity claim is refused -- whatever the baseline's
	// own steadinessState says. Reading the claim alone was this story's
	// most serious review finding: it left the gate satisfiable by typing
	// "PASS", which is the same bare assertion p95LatencyMsValid was.
	SteadinessBandResolved bool
	// RatifiedCPULimit and RatifiedMemoryLimit are the registered condition
	// set. A baseline measured under other limits is not a baseline at this
	// reference load.
	RatifiedCPULimit    string
	RatifiedMemoryLimit string
}

// VerifyEvidence checks a baseline's validity claim against the records it
// names. An invalid or undeclared baseline makes no claim and is not checked.
func (t Thresholds) VerifyEvidence(ctx EvidenceContext, resolve RunResolver) error {
	if t.WarmBaseline == nil {
		return fmt.Errorf("warmBaseline is absent, so there is nothing to verify")
	}
	b := t.WarmBaseline
	if b.P95LatencyMsValid == nil || !*b.P95LatencyMsValid {
		return nil
	}
	if err := t.validateValidity(); err != nil {
		return err
	}
	e, m := b.Validity.Evidence, b.Validity.MeasuredUnder

	// The registered hashes. Equality against the record in force, not
	// presence of a hash-shaped string.
	if ctx.RegisteredRecordSHA256 == "" {
		return fmt.Errorf("the registered calibration record's content hash was not supplied, so no baseline can be verified against it: refusing rather than accepting a claim nothing was compared to")
	}
	if e.SelectionRuleSHA256 != ctx.RegisteredRecordSHA256 {
		return fmt.Errorf("the baseline was selected under rule %q and the registered calibration record is %q, so this baseline's window was chosen under a rule that is no longer in force", e.SelectionRuleSHA256, ctx.RegisteredRecordSHA256)
	}
	if m.ReferenceLoadSHA256 != ctx.RegisteredRecordSHA256 {
		return fmt.Errorf("the baseline was measured at reference load record %q and the registered record is %q", m.ReferenceLoadSHA256, ctx.RegisteredRecordSHA256)
	}

	// The monitoring configuration. Refused in EITHER direction: a baseline
	// does not survive a resolution change whether the recorded boundaries
	// are older or newer than the running ones.
	if ctx.HistogramBucketsSHA256 == "" {
		return fmt.Errorf("the exported histogram boundary hash was not supplied, so the baseline cannot be bound to the monitoring configuration it was measured under")
	}
	if m.HistogramBucketsSHA256 != ctx.HistogramBucketsSHA256 {
		return fmt.Errorf("the baseline was measured under histogram boundaries hashing to %q and the binary exports %q, so it predates or postdates a resolution change. Resolution lost at write time cannot be recovered at read time: re-measure rather than re-stamp", m.HistogramBucketsSHA256, ctx.HistogramBucketsSHA256)
	}

	// The ratified rate, agreeing in three places.
	if ctx.RatifiedPerPodRate <= 0 {
		return fmt.Errorf("the ratified reference load was not supplied, so the baseline's rate cannot be checked against it")
	}
	if b.RecordedAtPerPodRate != ctx.RatifiedPerPodRate {
		return fmt.Errorf("the baseline records %v req/s per pod and the ratified reference load is %v", b.RecordedAtPerPodRate, ctx.RatifiedPerPodRate)
	}

	// The ratified condition set. Carried in the record and compared here:
	// before this, cpuLimit was checked against the RUN and memoryLimit
	// against nothing, so a baseline and its runs could agree at 500m while
	// both contradicted the reference load they claimed.
	if ctx.RatifiedCPULimit == "" || ctx.RatifiedMemoryLimit == "" {
		return fmt.Errorf("the ratified condition set was not supplied, so the baseline's measurement conditions cannot be checked against it")
	}
	if m.CPULimit != ctx.RatifiedCPULimit {
		return fmt.Errorf("the baseline was measured under cpu limit %q and the ratified condition set is %q: a baseline measured under other conditions is not a baseline at this reference load", m.CPULimit, ctx.RatifiedCPULimit)
	}
	if m.MemoryLimit != ctx.RatifiedMemoryLimit {
		return fmt.Errorf("the baseline was measured under memory limit %q and the ratified condition set is %q", m.MemoryLimit, ctx.RatifiedMemoryLimit)
	}

	if ctx.SelectionFraction <= 0 || ctx.SelectionFraction > 1 {
		return fmt.Errorf("the registered selection fraction %v is not in (0, 1], so the selected window cannot be recomputed", ctx.SelectionFraction)
	}

	barred := make(map[string]bool, len(ctx.BarredTuningRuns))
	for _, r := range ctx.BarredTuningRuns {
		barred[r] = true
	}

	// The runs themselves. Sorted so a refusal names the same run every
	// time rather than whichever the map happened to yield first.
	runs := append([]string(nil), e.Runs...)
	sort.Strings(runs)
	runtime := ""
	seen := make(map[string]bool, len(runs))
	total := 0
	for _, id := range runs {
		if seen[id] {
			return fmt.Errorf("the evidence names run %q twice. One run named twice is one run: it would satisfy a two-run pooling rule and double the recomputed sample count", id)
		}
		seen[id] = true
		if barred[id] {
			return fmt.Errorf("the evidence names run %q, which was used to fit the steadiness band and is permanently barred from contributing to any published baseline: a band fitted on a run that also feeds a baseline is circular", id)
		}
		rec, err := resolve.Resolve(id)
		if err != nil {
			return fmt.Errorf("the evidence names run %q and it does not resolve: %w. A run id is not evidence until it resolves", id, err)
		}
		if rec.OfferedRate != ctx.RatifiedPerPodRate {
			return fmt.Errorf("run %q records an offered rate of %v and the ratified reference load is %v, so this baseline was not measured at the load it claims", id, rec.OfferedRate, ctx.RatifiedPerPodRate)
		}
		// ONE pod carrying the whole rate. The offered rate equals the
		// PER-POD rate only at one replica, so the check above passes
		// unchanged for a run that split that rate in two. Required with no
		// default: an absent count refuses rather than reading as one pod.
		if rec.ReplicasFrom == nil || rec.ReplicasTo == nil {
			return fmt.Errorf("run %q records no replica count, so it cannot be shown to have carried the registered reference load on ONE pod; the offered rate equals the per-pod rate only at one replica, so an absent count refuses rather than being assumed", id)
		}
		if *rec.ReplicasFrom != 1 || *rec.ReplicasTo != 1 {
			return fmt.Errorf("run %q was taken on %d replicas, so each pod carried about %.6g req/s against a registered %.6g req/s PER POD, and the recorder's one-row-per-pod-per-round series interleaves them so that every adjacent pair is two pods at one instant rather than one pod across time", id, *rec.ReplicasFrom, rec.OfferedRate/float64(*rec.ReplicasFrom), ctx.RatifiedPerPodRate)
		}
		if rec.DistinctPods > 1 {
			return fmt.Errorf("run %q carries samples from %d pods, so its series is between-pod dispersion rather than one pod across time and cannot support a baseline", id, rec.DistinctPods)
		}
		// The three run classes are mutually exclusive. A run that both fits
		// the band and carries a baseline makes the band circular, which is
		// the one failure the whole tuning-run bar exists to prevent.
		if len(rec.RunClasses) > 1 {
			return fmt.Errorf("run %q declares %d mutually exclusive run classes (%s), so it has served more than one purpose: a run that both fits the band and feeds a baseline makes the band circular", id, len(rec.RunClasses), strings.Join(rec.RunClasses, ", "))
		}
		if rec.Mode != "bootstrap" {
			return fmt.Errorf("run %q is a %q run, and a baseline comes from bootstrap runs", id, rec.Mode)
		}
		if rec.CPULimit != m.CPULimit {
			return fmt.Errorf("run %q was taken under cpu limit %q and the baseline claims %q: a baseline cannot claim conditions its runs did not have", id, rec.CPULimit, m.CPULimit)
		}
		// Compared, or the absence refused -- never skipped. Skipping while
		// the caller still reports a positive verdict is worse than not
		// checking, because a reader cannot tell the two apart.
		if rec.ImageDigest == "" {
			return fmt.Errorf("run %q records no image digest, so the baseline's claimed image %q cannot be checked against it: refusing rather than passing a comparison that did not happen", id, m.ImageDigest)
		}
		if rec.ImageDigest != m.ImageDigest {
			return fmt.Errorf("run %q was taken on image %q and the baseline claims %q", id, rec.ImageDigest, m.ImageDigest)
		}
		if rec.Runtime == "" {
			return fmt.Errorf("run %q declares no runtime among its conditions, so the band that judges it cannot be identified", id)
		}
		if runtime == "" {
			runtime = rec.Runtime
		} else if rec.Runtime != runtime {
			return fmt.Errorf("run %q is a %q run and an earlier named run is a %q run: a baseline pools two runs of ONE runtime, and pooling across runtimes is the inference between runtimes this epic forbids", id, rec.Runtime, runtime)
		}
		// The SELECTED window's count, not the run total.
		total += selectedSampleCount(rec.ComparableSamples, ctx.SelectionFraction)
	}
	if e.SampleCount != total {
		return fmt.Errorf("the baseline states %d comparable samples and the last %g of each named run's comparable samples -- the window the registered rule selects -- recomputes to %d. The count is recomputed rather than trusted, and it is the SELECTED window's count, not the run's total", e.SampleCount, ctx.SelectionFraction, total)
	}

	// The gate, decided against the REGISTERED band rather than against the
	// baseline's own word for itself. While the band carries no value the
	// gate cannot be satisfied by anyone, so a claim of PASS is refused --
	// especially a claim of PASS, since that is the one that would otherwise
	// slip through.
	if !ctx.SteadinessBandResolved {
		return fmt.Errorf("the registered steadiness band carries no value, so the gate is UNDECIDABLE and no baseline can satisfy it; this baseline claims %q. The band resolves only from a declared tuning run, barred from every published baseline (Story 10.4 of spec-calibration-records)", e.SteadinessState)
	}
	// Per runtime. Another runtime's band is not a substitute.
	if _, ok := ctx.BandsPerRuntime[runtime]; !ok {
		return fmt.Errorf("the steadiness band is resolved but carries no value for runtime %q, so this runtime's baseline cannot be judged; a band fitted for another runtime is NOT a substitute", runtime)
	}
	return nil
}

// DirRunResolver resolves run ids against a calibration runs directory. This
// is the shipped resolver; tests use their own.
type DirRunResolver struct{ Root string }

// runtimeFromConditions reads `runtime-<name>` out of a run record's own
// declared conditions. The Python half is records.run_runtime and the two
// must agree.
func runtimeFromConditions(conditions string) string {
	for _, c := range strings.Split(conditions, ",") {
		c = strings.TrimSpace(c)
		if rest, ok := strings.CutPrefix(c, "runtime-"); ok {
			return rest
		}
	}
	return ""
}

func (d DirRunResolver) Resolve(runID string) (RunRecord, error) {
	// A run id is a directory name, never a path: a resolver that accepted
	// "../.." would let a baseline name a record outside the runs tree.
	if runID == "" || strings.ContainsAny(runID, `/\`) || runID == "." || runID == ".." {
		return RunRecord{}, fmt.Errorf("%q is not a run id", runID)
	}
	dir := filepath.Join(d.Root, runID)
	raw, err := os.ReadFile(filepath.Join(dir, "run.json"))
	if err != nil {
		return RunRecord{}, fmt.Errorf("no run record: %w", err)
	}
	var rec struct {
		OfferedRate float64 `json:"offered_rate"`
		CPULimit    string  `json:"cpu_limit"`
		Mode        string  `json:"mode"`
		ImageDigest string  `json:"image_digest"`
		Conditions  string  `json:"conditions"`
		// Pointers: the field is required with no default, so a record that
		// omits it must refuse rather than decode to zero and read as a
		// count somebody wrote down.
		ReplicasFrom *int `json:"replicas_from"`
		ReplicasTo   *int `json:"replicas_to"`
	}
	if err := json.Unmarshal(raw, &rec); err != nil {
		return RunRecord{}, fmt.Errorf("unreadable run record: %w", err)
	}
	n, pods, err := countComparableSamplesAndPods(dir)
	if err != nil {
		return RunRecord{}, err
	}
	return RunRecord{
		OfferedRate:       rec.OfferedRate,
		CPULimit:          rec.CPULimit,
		Mode:              rec.Mode,
		ImageDigest:       rec.ImageDigest,
		Runtime:           runtimeFromConditions(rec.Conditions),
		ComparableSamples: n,
		ReplicasFrom:      rec.ReplicasFrom,
		ReplicasTo:        rec.ReplicasTo,
		DistinctPods:      pods,
		RunClasses:        runClassesFromConditions(rec.Conditions),
	}, nil
}

// countComparableSamples recomputes the comparable-sample count from a run's
// own series, applying the same comparability rule the judge applies: both
// signals present, a positive rate-per-CPU and a non-negative p95. An idle pod
// is not a fast pod.
// selectWindowStart is the registered selection rule: the last `fraction` of
// a run's comparable samples, rounded to nearest with a floor of one sample.
// It is the Go half of calibration/records.py's select_window, and the two
// must agree -- 7 samples select 3, and Go's math.Round breaks ties away from
// zero where Python's round() breaks to even, which is why 5 samples are
// pinned in both suites.
func selectedSampleCount(total int, fraction float64) int {
	if total <= 0 {
		return 0
	}
	keep := int(math.Floor(float64(total)*fraction + 0.5))
	if keep < 1 {
		keep = 1
	}
	if keep > total {
		keep = total
	}
	return keep
}

func countComparableSamples(dir string) (int, error) {
	n, _, err := countComparableSamplesAndPods(dir)
	return n, err
}

// countComparableSamplesAndPods also reports how many distinct pods the
// series carries. The recorder writes one row per pod per round, so a
// multi-pod run's series interleaves them and every adjacent pair is two pods
// at one instant rather than one pod across time.
func countComparableSamplesAndPods(dir string) (int, int, error) {
	pods := map[string]bool{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, 0, fmt.Errorf("unreadable run directory: %w", err)
	}
	n, found := 0, false
	for _, ent := range entries {
		name := ent.Name()
		if !strings.HasPrefix(name, "scaleout-samples") || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		found = true
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return 0, 0, fmt.Errorf("unreadable sample series %s: %w", name, err)
		}
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			var row struct {
				ServedRatePerCPU *float64 `json:"served_rate_per_cpu"`
				P95LatencyMs     *float64 `json:"p95_latency_ms"`
				Pod              string   `json:"pod"`
			}
			if err := json.Unmarshal([]byte(line), &row); err != nil {
				continue
			}
			if row.ServedRatePerCPU == nil || row.P95LatencyMs == nil {
				continue
			}
			if *row.ServedRatePerCPU > 0 && *row.P95LatencyMs >= 0 {
				n++
				if row.Pod != "" {
					pods[row.Pod] = true
				}
			}
		}
	}
	if !found {
		return 0, 0, fmt.Errorf("no sample series, so the stated count cannot be recomputed and must not be trusted")
	}
	return n, len(pods), nil
}
