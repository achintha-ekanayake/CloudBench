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
)

// minWarmPodsForMedian is AD-24's base case, stated as a constant because
// it is a rule and not a tunable: "the median warm pod" is undefined below
// two warm pods -- a release starting cold, a scale from zero, an episode
// reset, or CAP-8's single-pod calibration -- and without the fallback one
// author's tool hangs forever waiting for a median while another declares
// warm at t=0.
const minWarmPodsForMedian = 2

// Baseline is a warm pod's recorded behaviour from a prior run, used
// whenever fewer than minWarmPodsForMedian pods are warm. RecordedFrom
// names the run that produced the figures: a baseline whose provenance is
// unknown is an invented number, and CAP-8 requires every preset to name
// its runs.
type Baseline struct {
	P95LatencyMs     float64 `json:"p95LatencyMs"`
	ServedRatePerCPU float64 `json:"servedRatePerCPU"`
	RecordedFrom     string  `json:"recordedFrom"`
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
	if t.WarmBaseline.ServedRatePerCPU <= 0 {
		return fmt.Errorf("warmBaseline.servedRatePerCPU %v must be > 0", t.WarmBaseline.ServedRatePerCPU)
	}
	if t.WarmBaseline.RecordedFrom == "" {
		return errors.New("warmBaseline.recordedFrom is required: it names the run the baseline figures came from, without which they are indistinguishable from invented numbers")
	}
	return nil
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
}

// New returns a Judge over th. th is expected to have passed Validate --
// an unvalidated Thresholds has nil epsilons and would panic rather than
// silently judging on zero, which is the louder and therefore safer of the
// two failures.
func New(th Thresholds) *Judge {
	return &Judge{th: th, warm: map[string]bool{}}
}

// Judge evaluates one round of samples and returns a verdict per pod, keyed
// by pod name. A pod absent from samples -- unscrapable this round -- gets
// no verdict at all rather than a stale or guessed one: a pod cannot be
// judged warm from a gap in its series, and one that was already latched
// warm stays warm without needing a row to say so again.
//
// The reference is the median across the pods already latched warm that
// also reported a sample this round, or the supplied baseline when fewer
// than minWarmPodsForMedian qualify. Pods newly judged warm in this round
// do not contribute to this round's own reference: letting them would make
// the verdict depend on map iteration order, since each new warm pod would
// move the median the next pod is judged against.
func (j *Judge) Judge(samples map[string]Sample) map[string]Verdict {
	refP95, refRate, authority := j.reference(samples)

	verdicts := make(map[string]Verdict, len(samples))
	for _, pod := range sortedPods(samples) {
		s := samples[pod]
		v := Verdict{
			Stage:               warmup.StageReadyWarming,
			Authority:           authority,
			RefP95LatencyMs:     refP95,
			RefServedRatePerCPU: refRate,
		}
		switch {
		case j.warm[pod]:
			// Latched: no sample can take `warm` away again.
			v.Stage = warmup.StageWarm
		case j.isWarm(s, refP95, refRate):
			v.Stage = warmup.StageWarm
			j.warm[pod] = true
		}
		verdicts[pod] = v
	}
	return verdicts
}

// IsWarm reports whether pod has been latched warm. Story 8.9's reset waits
// on this rather than re-deriving the rule from a Verdict.
func (j *Judge) IsWarm(pod string) bool { return j.warm[pod] }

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
		// than contributing a zero.
		if j.warm[pod] && comparable(samples[pod]) {
			p95s = append(p95s, samples[pod].P95LatencyMs)
			rates = append(rates, samples[pod].ServedRatePerCPU)
		}
	}
	if len(p95s) < minWarmPodsForMedian {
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
