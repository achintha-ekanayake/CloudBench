// Package warmjudge decides whether a pod has reached its normal serving
// capacity -- the `ready-warming` versus `warm` half of AD-24's stage
// vocabulary, which measurement alone is the authority on.
//
// It exists as its own package because AD-24 requires the judgement to
// have exactly one implementation, shared by CAP-3's scale-out delay
// recorder and CAP-4's episode reset rather than written twice. A copied
// warmed rule is the defect this project can least afford: both copies
// would look right while disagreeing at the margin, and the Ready-to-warmed
// gap, the reset precondition and an external policy's state would each
// quietly mean something different.
//
// Nothing here has a default. Every threshold and the warm baseline come
// from the threshold artifact Load reads, because a judgement that invents
// its own tolerance would be a tuning figure nobody measured
// (SPEC-autoscaler-readiness: "no invented numbers").
package warmjudge

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"time"

	"sigs.k8s.io/yaml"

	"cloudbench/internal/warmup"
)

// Authority names what a verdict was decided against. It is recorded with
// every verdict because the two cases are not equally strong evidence: a
// median across live warm pods is measured now, under the same load, while
// a supplied baseline comes from a run that happened earlier on possibly
// different conditions. A reader comparing two runs has to be able to see
// which one governed.
const (
	AuthorityMedian   = "median-warm-pod"
	AuthorityBaseline = "supplied-baseline"
	// AuthorityRefused is recorded when the only available reference would
	// be a supplied baseline whose latency figure is declared invalid. No
	// pod is newly latched warm under it. This exists because an invalid
	// p95 baseline does not make a verdict WRONG so much as make it a
	// FICTION: isWarm requires both halves, and a baseline of 4.75ms --
	// the interpolation artifact every shipped threshold file carried
	// before Story 10.1 -- passes anything at or below 4.9875ms against a
	// real p95 near 0.46ms. The latency half was therefore satisfied
	// without being tested, while the verdict still claimed to have tested
	// it. Refusing is the only honest option: judging on the rate half
	// alone would be a different criterion than the one AD-24 declares,
	// and silently narrowing a criterion is how a measurement becomes a
	// claim nobody can audit.
	AuthorityRefused = "refused-invalid-latency-baseline"
)

// MinWarmPodsForMedian is AD-24's base case, stated as a constant because
// it is a rule and not a tunable: "the median warm pod" is undefined below
// two warm pods -- a release starting cold, a scale from zero, an episode
// reset, or CAP-8's single-pod calibration -- and without the fallback one
// author's tool hangs forever waiting for a median while another declares
// warm at t=0.
//
// Exported because the rule has a second reader outside the judgement
// itself: CAP-4's episode reset (internal/episode) gates its pre-scale
// load check on exactly this boundary -- below it the stored baseline is
// what a verdict would rest on, at or above it the live median governs --
// and naming the same constant is what keeps that gate from becoming a
// second literal 2 that a change here would silently leave behind.
const MinWarmPodsForMedian = 2

// Baseline is a warm pod's recorded behaviour from a prior run, used
// whenever fewer than MinWarmPodsForMedian pods are warm. RecordedFrom
// names the run that produced the figures: a baseline whose provenance is
// unknown is an invented number, and CAP-8 requires every preset to name
// its runs.
type Baseline struct {
	P95LatencyMs float64 `json:"p95LatencyMs"`
	// P95LatencyMsValid declares whether P95LatencyMs is a real measurement
	// at the resolution the histogram now carries. It is REQUIRED and has
	// no default, like the two epsilons: a file that omits it is refused
	// rather than assumed valid, because the failure this field exists to
	// stop is precisely a stale figure being trusted by default. Set false
	// where the figure is the pre-Story-10.1 bucket artifact; the figure
	// itself is kept because this struct refuses a non-positive one, and
	// the comment in each threshold file says why it may not be quoted.
	P95LatencyMsValid *bool `json:"p95LatencyMsValid"`
	// Validity is what makes P95LatencyMsValid unforgeable. A baseline may
	// declare itself valid only while it carries the evidence it was
	// derived from and the configuration it was measured under, and those
	// are checked by RESOLVING records and RECOMPUTING figures -- never by
	// being present. This repository's own pitfall list names the failure
	// being avoided: a refusal for an unresolvable field is not a test
	// that the fields resolve.
	//
	// Required when P95LatencyMsValid is true; not consulted when it is
	// false, because an invalid baseline makes no claim that needs backing.
	Validity         *Validity `json:"validity,omitempty"`
	ServedRatePerCPU float64   `json:"servedRatePerCPU"`
	RecordedFrom     string    `json:"recordedFrom"`
	// RecordedAtPerPodRate is the per-pod offered request rate the two
	// figures above were measured at, in req/s.
	//
	// It is required and machine-readable because the baseline is
	// load-specific and a caller has to be able to check that before
	// using it (Story 8.7, Finding 5): served-rate-per-CPU is not
	// independent of a pod's own load -- per-pod overhead that does not
	// scale with requests is amortised over fewer of them -- so an
	// already-warm pod reads 2.2% (Go) to 15.8% (Node) below a
	// single-pod baseline once it shares the offered rate, which puts
	// three of the four runtimes under their own warm threshold while
	// fully warm. A consumer that compares a pod against this baseline
	// without matching the load is measuring when a noise excursion
	// cleared a bar the pod cannot hold.
	//
	// RecordedFrom records the same condition in prose and must never be
	// parsed for it: it is free text naming runs, and a gate that
	// regex-ed a rate out of it would break on the next author who
	// phrased their provenance differently.
	RecordedAtPerPodRate float64 `json:"recordedAtPerPodRate"`
}

// Thresholds is the whole threshold artifact. The two epsilons are
// pointers so an absent key is distinguishable from an explicit 0: zero is
// a legal, meaningful tolerance ("no slack at all"), so defaulting an
// absent key to it would silently invent the strictest possible judgement
// rather than refusing to guess.
type Thresholds struct {
	Window            string    `json:"window"`
	LatencyEpsilon    *float64  `json:"latencyEpsilon"`
	RatePerCPUEpsilon *float64  `json:"ratePerCPUEpsilon"`
	WarmBaseline      *Baseline `json:"warmBaseline"`
	// WarmSustainedFor is how long the warm criterion must hold
	// CONTINUOUSLY before a pod latches warm, as a Go duration.
	//
	// Latching on the first qualifying tick is what produced every bogus
	// gap this instrument has reported (Story 8.7, Findings 10 and 12):
	// replayed against the retained series, Go's 1.5s gap was a ONE-tick
	// crossing out of 19 separate pass stretches, and Java's 91.5s gap was
	// a three-tick crossing that happened while the reference halved. Both
	// pods read far below the reference again seconds after being latched
	// warm for life. A duration rather than a tick count because the
	// author is reasoning about the runtime's noise timescale, not about
	// the sampling cadence; the caller converts using its own interval.
	WarmSustainedFor string `json:"warmSustainedFor"`
}

// Load reads and unmarshals the threshold artifact at path. A missing file
// or malformed YAML is reported as-is here; field-level validation is
// Validate's separate job below -- the same split cmd/profile-runner's
// loadProfile/validateProfile uses, and k8sclient.LoadMetadata before it.
func Load(path string) (Thresholds, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Thresholds{}, fmt.Errorf("read thresholds %q: %w", path, err)
	}

	// Strict, so a misspelled key (e.g. "latencyEpsilson") is rejected
	// rather than silently ignored -- which would leave the field unset
	// and, because every field here is mandatory, turn an author's typo
	// into a confusing "missing field" error pointing at a key they can
	// see in the file. Strictness names the real problem instead.
	var th Thresholds
	if err := yaml.UnmarshalStrict(raw, &th); err != nil {
		return Thresholds{}, fmt.Errorf("parse thresholds %q: %w", path, err)
	}
	return th, nil
}

// Validate checks every rule the recorder needs before it touches a
// cluster, naming the first offending field. Every field is mandatory:
// AD-24 makes the baseline "not optional", and the window and epsilons
// have no defaults by design, so a partially-filled artifact is rejected
// rather than completed with figures nobody measured.
// Validity is the evidence behind a baseline's claim to be a measurement.
type Validity struct {
	Evidence      *Evidence      `json:"evidence"`
	MeasuredUnder *MeasuredUnder `json:"measuredUnder"`
}

// Evidence names the calibration records the baseline was derived from.
// Every field here is verified against something outside this struct.
type Evidence struct {
	// Runs are the bootstrap run ids. Each must resolve to a run record on
	// disk; a run id is not evidence until it resolves.
	Runs []string `json:"runs"`
	// SampleCount is recomputed from those runs' own sample series, never
	// trusted as stated.
	SampleCount int `json:"sampleCount"`
	// SelectionRuleSHA256 must equal the registered calibration record's
	// content hash, so a baseline selected under a superseded rule is
	// refused rather than silently accepted.
	SelectionRuleSHA256 string `json:"selectionRuleSha256"`
	// SteadinessState is the gate's verdict on the window the rule
	// selected. Only SteadinessPass grants validity: "UNDECIDABLE" means
	// the band carries no value yet and therefore cannot be satisfied.
	SteadinessState string `json:"steadinessState"`
}

// MeasuredUnder is the configuration the baseline was measured under.
type MeasuredUnder struct {
	// HistogramBucketsSHA256 binds the baseline to the monitoring
	// configuration. This is the field that makes Story 10.1's defect
	// structurally unrepeatable: the next resolution change invalidates
	// every stale baseline by itself, instead of relying on somebody
	// remembering to re-check.
	HistogramBucketsSHA256 string `json:"histogramBucketsSha256"`
	CPULimit               string `json:"cpuLimit"`
	MemoryLimit            string `json:"memoryLimit"`
	// PerPodRate must equal the ratified reference load AND each named
	// run's own recorded offered rate -- three figures agreeing, not one
	// copied from another.
	PerPodRate          float64 `json:"perPodRate"`
	ImageDigest         string  `json:"imageDigest"`
	ReferenceLoadSHA256 string  `json:"referenceLoadSha256"`
}

// SteadinessPass is the only steadiness state that grants validity.
const SteadinessPass = "PASS"

// validateValidity applies the refusals that need nothing outside the
// artifact. The checks that need the calibration records themselves live in
// evidence.go, because Validate must stay callable without a filesystem.
func (t Thresholds) validateValidity() error {
	b := t.WarmBaseline
	if b.P95LatencyMsValid == nil || !*b.P95LatencyMsValid {
		// Nothing to back, and the block is not consulted. An invalid
		// baseline carrying a Validity block is not refused for carrying
		// one: refusing would punish honesty about a figure already
		// declared unusable.
		return nil
	}
	if b.Validity == nil {
		return errors.New("warmBaseline.validity is required when p95LatencyMsValid is true: validity is verified against the calibration records a baseline names, not asserted by a boolean. Carry the evidence (runs, sampleCount, selectionRuleSha256, steadinessState) and the configuration it was measured under (histogramBucketsSha256, cpuLimit, memoryLimit, perPodRate, imageDigest, referenceLoadSha256)")
	}
	if b.Validity.Evidence == nil {
		return errors.New("warmBaseline.validity.evidence is required when p95LatencyMsValid is true: a baseline claiming to be a measurement has to name the runs it was measured from")
	}
	if b.Validity.MeasuredUnder == nil {
		return errors.New("warmBaseline.validity.measuredUnder is required when p95LatencyMsValid is true: a measurement that does not record the configuration it was taken under cannot be invalidated when that configuration changes, which is the defect Story 10.1 found")
	}
	e, m := b.Validity.Evidence, b.Validity.MeasuredUnder
	if len(e.Runs) == 0 {
		return errors.New("warmBaseline.validity.evidence.runs is empty: a valid baseline must name the bootstrap runs it was derived from")
	}
	if e.SampleCount <= 0 {
		return fmt.Errorf("warmBaseline.validity.evidence.sampleCount %d must be > 0", e.SampleCount)
	}
	if e.SelectionRuleSHA256 == "" {
		return errors.New("warmBaseline.validity.evidence.selectionRuleSha256 is required: it says which registered selection rule this baseline's window was chosen under")
	}
	if e.SteadinessState != SteadinessPass {
		return fmt.Errorf("warmBaseline.validity.evidence.steadinessState is %q, and only %q grants validity: the gate decides whether the window the rule selected was measured steady, and an UNDECIDABLE gate -- one whose band carries no value yet -- can never be satisfied", e.SteadinessState, SteadinessPass)
	}
	if m.HistogramBucketsSHA256 == "" {
		return errors.New("warmBaseline.validity.measuredUnder.histogramBucketsSha256 is required: it binds the baseline to the monitoring configuration it was measured under")
	}
	if m.CPULimit == "" || m.MemoryLimit == "" {
		return errors.New("warmBaseline.validity.measuredUnder.cpuLimit and .memoryLimit are both required: they are part of the condition set the reference load is defined under")
	}
	if m.PerPodRate <= 0 {
		return fmt.Errorf("warmBaseline.validity.measuredUnder.perPodRate %v must be > 0", m.PerPodRate)
	}
	if m.ReferenceLoadSHA256 == "" {
		return errors.New("warmBaseline.validity.measuredUnder.referenceLoadSha256 is required: it says which registered reference load this baseline was measured at")
	}
	if m.PerPodRate != b.RecordedAtPerPodRate {
		return fmt.Errorf("warmBaseline.validity.measuredUnder.perPodRate %v and warmBaseline.recordedAtPerPodRate %v disagree: both describe the same measurement, so one of them was copied rather than recorded", m.PerPodRate, b.RecordedAtPerPodRate)
	}
	return nil
}

func (t Thresholds) Validate() error {
	if _, err := t.WindowDuration(); err != nil {
		return err
	}
	if t.LatencyEpsilon == nil {
		return errors.New("latencyEpsilon is required (there is no default: it decides how far above the warm p95 still counts as warm)")
	}
	if *t.LatencyEpsilon < 0 {
		return fmt.Errorf("latencyEpsilon %v must be >= 0", *t.LatencyEpsilon)
	}
	if t.RatePerCPUEpsilon == nil {
		return errors.New("ratePerCPUEpsilon is required (there is no default: it decides how far below the warm served-rate-per-CPU still counts as warm)")
	}
	if *t.RatePerCPUEpsilon < 0 {
		return fmt.Errorf("ratePerCPUEpsilon %v must be >= 0", *t.RatePerCPUEpsilon)
	}
	if t.WarmBaseline == nil {
		return errors.New("warmBaseline is required (AD-24): with fewer than 2 warm pods there is no median to compare against, which happens on a cold release, a scale from zero, an episode reset and every single-pod calibration run")
	}
	if t.WarmBaseline.P95LatencyMs <= 0 {
		return fmt.Errorf("warmBaseline.p95LatencyMs %v must be > 0", t.WarmBaseline.P95LatencyMs)
	}
	if t.WarmBaseline.P95LatencyMsValid == nil {
		return errors.New("warmBaseline.p95LatencyMsValid is required (there is no default: it declares whether p95LatencyMs is a real measurement at the histogram's current resolution, and defaulting it to true is exactly how the pre-Story-10.1 bucket artifact came to satisfy the latency half of every warm verdict without being tested)")
	}
	if t.WarmBaseline.ServedRatePerCPU <= 0 {
		return fmt.Errorf("warmBaseline.servedRatePerCPU %v must be > 0", t.WarmBaseline.ServedRatePerCPU)
	}
	if t.WarmBaseline.RecordedFrom == "" {
		return errors.New("warmBaseline.recordedFrom is required: it names the run the baseline figures came from, without which they are indistinguishable from invented numbers")
	}
	if t.WarmBaseline.RecordedAtPerPodRate <= 0 {
		return fmt.Errorf("warmBaseline.recordedAtPerPodRate %v must be > 0: it is the per-pod offered rate the baseline was measured at, which a consumer has to match before comparing a pod against it (Story 8.7, Finding 5 -- a warm pod reads up to 15.8%% lower once it shares the offered rate), and recordedFrom is free text that must never be parsed for it", t.WarmBaseline.RecordedAtPerPodRate)
	}
	if _, err := t.WarmSustainedForDuration(); err != nil {
		return err
	}
	// Last, deliberately. The validity binding is the newest and loudest
	// refusal in this function, and running it first would mask a missing
	// servedRatePerCPU or recordedFrom behind a message about evidence --
	// a field-level error should still name its own field.
	if err := t.validateValidity(); err != nil {
		return err
	}
	return nil
}

// WarmSustainedForDuration parses WarmSustainedFor. Mandatory like every
// other field here: a missing value would have to default either to one
// tick -- the behaviour Findings 10 and 12 showed produces false gaps -- or
// to a duration nobody measured.
func (t Thresholds) WarmSustainedForDuration() (time.Duration, error) {
	if t.WarmSustainedFor == "" {
		return 0, errors.New("warmSustainedFor is required (there is no default: it decides how long the warm criterion must hold before a pod is latched warm, and a single qualifying tick is a noise crossing rather than a warm pod)")
	}
	dur, err := time.ParseDuration(t.WarmSustainedFor)
	if err != nil {
		return 0, fmt.Errorf("warmSustainedFor %q is not a valid duration: %w", t.WarmSustainedFor, err)
	}
	if dur <= 0 {
		return 0, fmt.Errorf("warmSustainedFor %q must be > 0", t.WarmSustainedFor)
	}
	return dur, nil
}

// SustainedRounds converts WarmSustainedFor into a number of consecutive
// qualifying rounds at the given sampling interval, which is what the Judge
// counts. Rounds are rounded UP so the configured duration is a floor and
// never silently shortened, and the result is at least 1 because zero
// rounds would latch a pod warm without judging it at all.
func (t Thresholds) SustainedRounds(interval time.Duration) (int, error) {
	dur, err := t.WarmSustainedForDuration()
	if err != nil {
		return 0, err
	}
	if interval <= 0 {
		return 0, fmt.Errorf("interval %s must be > 0 to convert warmSustainedFor into rounds", interval)
	}
	rounds := int((dur + interval - 1) / interval)
	if rounds < 1 {
		rounds = 1
	}
	return rounds, nil
}

// WindowDuration parses Window. Callers normally reach it through
// Validate, which calls this first so a bad window is the first thing
// reported.
func (t Thresholds) WindowDuration() (time.Duration, error) {
	if t.Window == "" {
		return 0, errors.New("window is required (there is no default: it decides how much of each pod's series one verdict reads)")
	}
	dur, err := time.ParseDuration(t.Window)
	if err != nil {
		return 0, fmt.Errorf("window %q is not a valid duration: %w", t.Window, err)
	}
	if dur <= 0 {
		return 0, fmt.Errorf("window %q must be > 0", t.Window)
	}
	return dur, nil
}

// Sample is one pod's two warmed signals over the threshold window. Both
// are required together: AD-25 chose the dial's cost model precisely so
// that these two move in opposite directions on a cold pod, and judging on
// either alone reads a cold pod as warm (a sleep raises latency at no CPU
// cost, an admission cap lowers rate and CPU together). Bare per-pod
// served rate is deliberately absent -- AD-3's connection balancing
// decides how traffic splits, so no CloudBench component may use it as a
// warmed signal.
type Sample struct {
	P95LatencyMs     float64
	ServedRatePerCPU float64
}

// Verdict is one pod's judged stage plus the evidence behind it. The
// reference figures are carried out so a row in the record can be
// re-checked by hand without re-deriving which pods were warm at the time.
type Verdict struct {
	Stage               string
	Authority           string
	RefP95LatencyMs     float64
	RefServedRatePerCPU float64
	// WarmStreak is how many consecutive rounds this pod has met the warm
	// criterion, including this one. On the round a pod latches it holds
	// the full sustained count, which is what lets the caller date `warm`
	// to the FIRST round of the streak rather than to the round the streak
	// completed: a sustained criterion cannot be confirmed in less time
	// than it requires, so without back-dating every gap would be inflated
	// by the sustained duration and a runtime that warms in three seconds
	// would be indistinguishable from one that takes thirty. It is 0 for a
	// pod not currently meeting the criterion, and for a seeded pod.
	WarmStreak int
	// PreWindowWarm marks a pod that is warm because it was already
	// serving before the run began, not because this tool watched it
	// warm. The caller needs the distinction to avoid writing a `warmed`
	// event for a transition nobody observed -- see SeedPreWindowWarm.
	PreWindowWarm bool
}

// Judge holds the per-pod latch across rounds. AD-24 latches `warm` for a
// pod's lifetime because both signals move with offered load: a warmed pod
// under a traffic spike can transiently read worse than the median, and
// without the latch a timeline would show pods oscillating and the
// Ready-to-warmed gap would depend on whichever sample happened to land
// last.
//
// Not safe for concurrent use: the recorder judges one round at a time
// from its own sampling goroutine, and a mutex here would advertise a
// concurrency story nothing needs.
type Judge struct {
	th   Thresholds
	warm map[string]bool
	// sustained is how many consecutive qualifying rounds latch a pod, and
	// streak counts progress toward it. A streak is reset by a failing
	// round AND by a round the pod is absent from: a pod cannot
	// demonstrate sustained warmth across a gap in its own series, which
	// is the same rule comparable() applies within a round.
	sustained int
	streak    map[string]int
	// preWindow is the subset of warm that was seeded rather than judged.
	// Kept separate from warm instead of as a tri-state because every
	// read of warm asks "is this pod warm", and exactly one place asks
	// "and how do we know".
	preWindow map[string]bool
}

// New returns a Judge over th. th is expected to have passed Validate --
// an unvalidated Thresholds has nil epsilons and would panic rather than
// silently judging on zero, which is the louder and therefore safer of the
// two failures.
func New(th Thresholds, sustainedRounds int) *Judge {
	if sustainedRounds < 1 {
		sustainedRounds = 1
	}
	return &Judge{
		th:        th,
		warm:      map[string]bool{},
		preWindow: map[string]bool{},
		sustained: sustainedRounds,
		streak:    map[string]int{},
	}
}

// SeedPreWindowWarm latches pods warm without comparing them to anything.
//
// It exists for the one case where measurement cannot answer the question
// it is being asked. A scale-out run judges a new pod against a reference,
// and the only reference available before anything is latched is the
// supplied single-pod baseline -- but a baseline measured on one pod
// carrying the whole offered rate is not a valid reference for pods that
// share that rate, because per-pod overhead that does not scale with
// requests is amortised over fewer requests (Story 8.7, Finding 5:
// measured at -2.2% for Go, -5.3% Python, -11.5% Java, -15.8% Node, which
// puts three of the four below their own warm threshold while fully warm).
// Those pods therefore never latch, MinWarmPodsForMedian is never reached,
// and the newcomer is judged against the baseline anyway -- the confound
// the median authority exists to remove (Finding 7).
//
// Seeding the pods that predate the run breaks that circle: they enter
// reference() as soon as they carry a comparable sample, so the newcomer
// is judged under AuthorityMedian against pods at its OWN per-pod load,
// and the supplied baseline is never consulted as a reference at all.
//
// This does not weaken AD-24's "measurement is the sole authority", and it
// is not a declared marker: the figures a seeded pod contributes are read
// off that pod live, this tick, under the same load. What is assumed is
// only that a pod which was already serving before the run began was warm
// when it began -- which the caller establishes by construction and not by
// guessing (scaleout seeds on Ready preceding the run's start, after the
// operator's own warm-up ladder and settle). A verdict for a seeded pod
// carries PreWindowWarm so a caller never reports it as an observed
// warming transition.
func (j *Judge) SeedPreWindowWarm(pods ...string) {
	for _, pod := range pods {
		j.warm[pod] = true
		j.preWindow[pod] = true
	}
}

// Judge evaluates one round of samples and returns a verdict per pod, keyed
// by pod name. A pod absent from samples -- unscrapable this round -- gets
// no verdict at all rather than a stale or guessed one: a pod cannot be
// judged warm from a gap in its series, and one that was already latched
// warm stays warm without needing a row to say so again.
//
// The reference is the median across the pods already latched warm that
// also reported a sample this round, or the supplied baseline when fewer
// than MinWarmPodsForMedian qualify. Pods newly judged warm in this round
// do not contribute to this round's own reference: letting them would make
// the verdict depend on map iteration order, since each new warm pod would
// move the median the next pod is judged against.
func (j *Judge) Judge(samples map[string]Sample) map[string]Verdict {
	refP95, refRate, authority := j.reference(samples)

	// A pod that reported nothing this round gets no verdict, and its
	// streak does not survive the silence: sustained warmth means
	// uninterrupted evidence, and an unscrapable round is exactly the gap
	// a pod "cannot be judged warm across".
	for pod := range j.streak {
		if _, ok := samples[pod]; !ok {
			delete(j.streak, pod)
		}
	}

	verdicts := make(map[string]Verdict, len(samples))
	for _, pod := range sortedPods(samples) {
		s := samples[pod]
		v := Verdict{
			Stage:               warmup.StageReadyWarming,
			Authority:           authority,
			RefP95LatencyMs:     refP95,
			RefServedRatePerCPU: refRate,
			PreWindowWarm:       j.preWindow[pod],
		}
		switch {
		case j.warm[pod]:
			// Latched: no sample can take `warm` away again.
			v.Stage = warmup.StageWarm
		case authority == AuthorityRefused:
			// No reference, so no warmth can be established this round and
			// no streak may accumulate toward one. Deliberately placed
			// AFTER the latch case: a pod already warm was latched under a
			// valid authority (or seeded from a live pre-window pod) and
			// does not lose that because a later round lost its reference.
			// Reaching AuthorityMedian -- two live warm pods -- is what
			// makes a run judgeable again, and that is the procedure a
			// calibration run under an invalid baseline has to follow.
			delete(j.streak, pod)
		case j.isWarm(s, refP95, refRate):
			// Meeting the criterion is necessary but not sufficient: it has
			// to hold for sustained consecutive rounds. See
			// Thresholds.WarmSustainedFor for what latching on the first
			// qualifying round actually measured.
			j.streak[pod]++
			v.WarmStreak = j.streak[pod]
			if j.streak[pod] >= j.sustained {
				v.Stage = warmup.StageWarm
				j.warm[pod] = true
				// Left at the streak length, not cleared: it is how far
				// back the caller dates `warm`. See Verdict.WarmStreak.
				delete(j.streak, pod)
			}
		default:
			// One failing round discards the progress: the criterion has to
			// hold continuously, so a pod that dips is starting over.
			delete(j.streak, pod)
		}
		verdicts[pod] = v
	}
	return verdicts
}

// IsWarm reports whether pod has been latched warm. Story 8.9's reset waits
// on this rather than re-deriving the rule from a Verdict.
func (j *Judge) IsWarm(pod string) bool { return j.warm[pod] }

// IsPreWindowWarm reports whether pod is warm because it was seeded by
// SeedPreWindowWarm rather than because this run watched it warm.
//
// Verdict.PreWindowWarm already carries the same fact, but only for a pod
// that got a verdict in the round being read: a seeded pod contributes no
// comparable sample on the first tick of a run (nothing to difference
// against yet) and so gets no verdict at all, while already being latched
// warm. A caller reporting what it knows at that instant has to ask the
// Judge instead, or it will describe an assumption as a measurement --
// which is what AD-24's "measurement is the sole authority" exists to stop
// a report doing.
func (j *Judge) IsPreWindowWarm(pod string) bool { return j.preWindow[pod] }

// WarmPods returns every latched-warm pod, sorted.
func (j *Judge) WarmPods() []string {
	pods := make([]string, 0, len(j.warm))
	for pod, warm := range j.warm {
		if warm {
			pods = append(pods, pod)
		}
	}
	sort.Strings(pods)
	return pods
}

// comparable reports whether a sample carries both signals the comparison
// needs. It is the single admission rule, applied in two places that must
// agree: before judging a pod (isWarm) and before letting a pod into the
// reference (reference).
//
// Review finding, confirmed by test: when only isWarm applied it, a
// latched-warm pod reporting zero rate-per-CPU -- which happens whenever
// its CPU delta rounds to zero while its p95 is still observable -- entered
// the median at 0 and dragged the reference down with it, so a genuinely
// cold pod at rate-per-CPU 50 was judged warm against a reference rate of
// 0. That silently understates the Ready-to-warmed gap, which is the one
// number this whole package exists to produce.
func comparable(s Sample) bool {
	// An idle pod is not a fast pod: it has no rate-per-CPU to compare,
	// and admitting it would declare pods warm on the strength of zeros.
	return s.ServedRatePerCPU > 0 && s.P95LatencyMs >= 0
}

// isWarm applies the comparison itself: at or below the reference p95
// within its epsilon, AND at or above the reference rate-per-CPU within
// its own. Both must hold, for the reason Sample's doc gives.
func (j *Judge) isWarm(s Sample, refP95, refRate float64) bool {
	if !comparable(s) {
		return false
	}
	latencyOK := s.P95LatencyMs <= refP95*(1+*j.th.LatencyEpsilon)
	rateOK := s.ServedRatePerCPU >= refRate*(1-*j.th.RatePerCPUEpsilon)
	return latencyOK && rateOK
}

// reference picks the figures this round is judged against, and names which
// authority they came from.
func (j *Judge) reference(samples map[string]Sample) (p95, rate float64, authority string) {
	var p95s, rates []float64
	for _, pod := range sortedPods(samples) {
		// Latched warm AND carrying both signals: a warm pod with nothing
		// to report this round contributes nothing to the reference rather
		// than contributing a zero. A pod latched by SeedPreWindowWarm
		// counts here exactly like a judged one, which is the point of
		// seeding: the figures it contributes are read off it live, this
		// tick, at the same per-pod load as the pod being judged.
		if j.warm[pod] && comparable(samples[pod]) {
			p95s = append(p95s, samples[pod].P95LatencyMs)
			rates = append(rates, samples[pod].ServedRatePerCPU)
		}
	}
	if len(p95s) < MinWarmPodsForMedian {
		// The fallback is only usable if the baseline's latency figure is
		// a real measurement. When it is not, there is no reference at all
		// and the round reaches no authoritative verdict. The rate figure
		// is still reported because it IS valid -- it was never read from
		// the histogram -- so the record shows exactly which half was
		// missing rather than two zeros that look like a scrape failure.
		// nil is treated exactly like false, and deliberately so. Validate()
		// refuses an undeclared field, but Judge can be reached by a caller
		// that built Thresholds directly -- the round-trip and sensitivity
		// fixtures in internal/scaleoutreport do precisely that -- and an
		// undeclared validity must never GRANT authority. Refusing is the
		// fail-safe direction: the worst case is a run that reports no warm
		// verdict, against a worst case of a fictional one. A nil must also
		// not panic here, which is how this branch was found.
		if j.th.WarmBaseline.P95LatencyMsValid == nil || !*j.th.WarmBaseline.P95LatencyMsValid {
			return 0, j.th.WarmBaseline.ServedRatePerCPU, AuthorityRefused
		}
		return j.th.WarmBaseline.P95LatencyMs, j.th.WarmBaseline.ServedRatePerCPU, AuthorityBaseline
	}
	return median(p95s), median(rates), AuthorityMedian
}

// median sorts a copy and returns the middle value, averaging the two
// middle values for an even count. Called with a non-empty slice only.
func median(values []float64) float64 {
	sorted := make([]float64, len(values))
	copy(sorted, values)
	sort.Float64s(sorted)
	mid := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[mid]
	}
	return (sorted[mid-1] + sorted[mid]) / 2
}

// sortedPods keeps every iteration over a sample map deterministic, so two
// runs over identical input produce identical records.
func sortedPods(samples map[string]Sample) []string {
	pods := make([]string, 0, len(samples))
	for pod := range samples {
		pods = append(pods, pod)
	}
	sort.Strings(pods)
	return pods
}
