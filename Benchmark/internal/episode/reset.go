// Package episode brings the benchmark application to a declared warm
// baseline between runs -- SPEC-autoscaler-readiness CAP-4's "reset the
// application ... scaled to N replicas, ready and warmed, message backlog
// cleared, as a new episode".
//
// It is its own package, not more of internal/controlplane/k8sclient,
// because it is the first operation that composes three subsystems (the
// scale path, the warmed judgement and the messaging backlog) and the
// first that waits. k8sclient is a cluster-call library whose callers
// expect a round trip; putting a minutes-long wait loop inside it would
// make every one of them carry that.
//
// The dependency direction is one-way: only cmd/control-plane depends on
// internal/episode, and internal/episode depends on
// internal/controlplane/k8sclient (the scale path, the autoscaler-owned
// guard, the episode marker and AD-13's envelopes), internal/scaleout (the
// sampler the wait drives), internal/warmjudge (the one warmed judgement
// and its threshold artifact), k8s.io/client-go's tools/portforward and
// transport/spdy (the purge's reach into the cluster), github.com/nats-io/
// nats.go plus its jetstream package, and -- worth naming explicitly --
// **cloudbench/internal/domain/checkout**, for StreamName alone. That last
// one is the first time a control-plane-side package imports a domain
// package, and it is deliberate: the stream name exists in exactly one
// place (checkout.StreamName) precisely so a second declaration cannot
// drift, and a stream-name mismatch here would silently purge nothing
// while reporting success.
//
// Nothing here decides what `warm` means. There is no threshold, no
// epsilon, no window, no sustained count and no warm rule in this package:
// the judgement is internal/warmjudge's, the one implementation AD-24
// requires, reading the same threshold artifact cmd/scaleout-recorder
// reads, and the sampling and windowed derivation feeding it are
// internal/scaleout's. This package owns the ticker, the timeout, the stop
// condition and the order of the steps.
package episode

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"cloudbench/internal/controlplane/k8sclient"
	"cloudbench/internal/scaleout"
	"cloudbench/internal/warmjudge"
	"cloudbench/internal/warmup"
)

// The reset's steps, in the order they run. Every step a reset reaches is
// reported, so a refusal says which one refused and an operator never has
// to infer how far it got from what did or did not change.
const (
	StepValidate = "validate"
	StepGuard    = "autoscaler-owned guard"
	StepInspect  = "inspect"
	StepLoadGate = "load gate"
	StepScale    = "scale"
	StepWait     = "wait for warm"
	StepPurge    = "purge backlog"
	StepEpisode  = "episode id"
)

// servedLoadFloor is the fraction of the offered rate the service's pods
// must actually be serving, summed from their own per-pod rates, for the
// wait to be measuring anything.
//
// It is `calibration/check-run.py`'s rule 6 FLOOR, applied to a DIFFERENT
// STATISTIC. This comment used to say "it is rule 6 and its measured
// floor, not a second rule", and that was wrong in the half that matters
// (epic-8 retrospective F-14):
//
//   - check-run.py sums each pod's WHOLE-RUN AVERAGE rate -- one
//     first-to-last figure per pod per run -- and 0.5 was calibrated on
//     that quantity: the sixteen citable runs land between 1.053 and
//     1.116, the one collapsed run at 0.001, so ~2.1x of margin below the
//     lowest sound run and ~500x above the failure.
//   - THIS site sums ONE round's windowed instantaneous rates and fails on
//     the first round below the floor. A single-round reading has
//     materially higher variance than a whole-run average, so the same
//     number is a weaker guard here rather than the same guard. It is
//     retained deliberately -- a dead request path reads near zero on
//     either statistic, which is the case this check exists for -- but it
//     is not calibrated for this statistic and must not be described as
//     if it were.
//
// Open work, deliberately not done here: either re-measure the floor per
// statistic, or widen this reading to a multi-round mean so it matches the
// quantity the floor was measured on (epic-8 retrospective action item
// 63). Until then this is a disclosed approximation.
//
// Its two documented limits travel with it and are not widened here: it
// separates a DEAD request path from a live one and has no calibrated
// behaviour between 0.5 and 1.0, so it does not catch a merely degraded
// service; and a pod the round could not scrape contributes nothing to the
// sum, so a partially unscrapable service is measured only over the pods
// that answered.
//
// What it must never be is `achieved_rate` (Story 8.7, Finding 24b): that
// is the generator's open-loop SEND rate, and it read 199.96/200 while the
// service served 0.2 req/s, so nothing gating on it can see a dead
// backend.
const servedLoadFloor = 0.5

// Options is one reset's declared target and budget. Nothing here has a
// default and nothing here is a tuning figure: the service and the replica
// count are the baseline being declared, the thresholds come from the
// artifact, the offered rate is the condition the caller is holding the
// application at, and the two durations are the caller's own budget.
type Options struct {
	Service  string
	Replicas int32
	// Thresholds is the loaded threshold artifact. Validate is re-run here
	// rather than trusted from the caller: this package is reachable from
	// more than one entry point and an unvalidated artifact has nil
	// epsilons, which would panic inside the Judge.
	Thresholds warmjudge.Thresholds
	// OfferedRate is the whole-service request rate the caller is offering
	// the application while the reset runs, in req/s. It is required
	// because the reset cannot judge an application nobody is driving:
	// warmjudge.comparable needs ServedRatePerCPU > 0 ("an idle pod is not
	// a fast pod"), so an unserved pod yields no verdict at all and a wait
	// for warm could only time out.
	//
	// The reset does not drive the load itself. That is the same division
	// cmd/scaleout-recorder already ships -- the operator declares the
	// conditions, the tool measures and invents nothing -- and driving it
	// here would couple CAP-4 to workload control and gate a baseline on
	// `achieved_rate`, which cannot see a dead backend.
	OfferedRate float64
	// Timeout bounds the warm wait alone, not the whole reset.
	Timeout time.Duration
	// Interval is the sampling cadence of the wait, and the cadence
	// warmSustainedFor is converted into rounds against.
	Interval time.Duration
	// Now is the clock the wait's DEADLINE ARITHMETIC reads -- the elapsed
	// figures in the report, the ScaleAfter gate and the timeout -- and is
	// the clock handed to scaleout.Options.Now. Defaults to
	// time.Now().UTC().
	//
	// It does not make the wait sleep-free: the loop's cadence is a real
	// time.Ticker on Interval, so a test substituting Now still advances
	// in real time and sets Interval small instead. Scoped deliberately,
	// rather than claiming a seam the ticker does not honour.
	Now func() time.Time
}

// Deps is everything the reset needs from the outside world, behind three
// seams so the whole operation is exercisable against a fake clientset, a
// fake scaleout.Cluster and a fake Purger -- with no cluster and no NATS.
type Deps struct {
	// Client reads the autoscaler-owned marker, the target Deployment's
	// desired replica count, and writes the episode marker.
	Client kubernetes.Interface
	// Cluster lists and scrapes pods and performs the scale. Its Scale
	// goes through k8sclient.ScaleWith, so every rule that path enforces
	// -- domain-service validation, the non-negative replica check, the
	// lifecycle Lease, AD-13's envelopes and CAP-5's guard -- applies
	// unchanged and is restated nowhere here.
	Cluster scaleout.Cluster
	// Purger empties the checkout -> orders backlog.
	Purger Purger
}

// Step is one step of a reset and what it did, or why it refused.
type Step struct {
	Name   string
	Detail string
	Failed bool
}

// Result is the reset's per-step report plus the episode id it recorded.
//
// EpisodeID is empty on every failure path, and that is the point: the id
// marks a baseline that was REACHED, never one that was attempted, so a
// set of measurements carrying an episode id is a set taken after a
// successful reset.
type Result struct {
	Steps     []Step
	EpisodeID string
}

// FailedStep names the step that refused, or "" if none did.
func (r Result) FailedStep() string {
	for _, s := range r.Steps {
		if s.Failed {
			return s.Name
		}
	}
	return ""
}

// Report renders the per-step record as plain text, one line per step,
// ready to print.
func (r Result) Report() string {
	var b strings.Builder
	for _, s := range r.Steps {
		mark := "ok"
		if s.Failed {
			mark = "FAILED"
		}
		fmt.Fprintf(&b, "  %-24s %s: %s\n", s.Name, mark, s.Detail)
	}
	return b.String()
}

func (r *Result) pass(name, format string, args ...any) {
	r.Steps = append(r.Steps, Step{Name: name, Detail: fmt.Sprintf(format, args...)})
}

// fail records name as the refusing step and returns the result and error
// together, so every failure path in Reset is one line and cannot forget
// to record which step it was.
func (r *Result) fail(name string, err error) (Result, error) {
	r.Steps = append(r.Steps, Step{Name: name, Detail: err.Error(), Failed: true})
	return *r, err
}

// Reset brings the application to the declared baseline: it validates its
// inputs, refuses while a run is active, checks that the load it is given
// is one the warmed judgement can read, scales the service to N (after a
// full threshold window of pre-scale observation), waits until every one
// of the N pods is Ready and MEASURED warm, purges the message backlog,
// and only then records a new episode id.
//
// The order is the contract. The guard precedes every mutation, so a
// refused reset has scaled nothing, purged nothing and written no id. The
// id is written last, after the warm wait and the purge have both
// succeeded, so it never marks a baseline that was not reached. And the
// scale fires from inside the wait rather than before it, because seeding
// is "Ready before the wait started" -- a reset that scaled first and
// started watching second could seed a pod it had just created as warm,
// which is the one assumption that would make the whole baseline false.
//
// Running it twice in a row leaves the same observable state: N Ready and
// warmed replicas, an empty backlog, and a new episode id -- the id being
// the one thing a second reset changes.
func Reset(ctx context.Context, deps Deps, opts Options) (Result, error) {
	result := &Result{}
	now := opts.Now
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}

	// 1. Everything decidable without the cluster, decided without it --
	// the ordering cmd/scaleout-recorder and k8sclient.ScaleWith both
	// follow. A malformed artifact or an unparseable budget must never
	// reach the apiserver, and must certainly never scale anything.
	window, sustainedRounds, err := validate(opts)
	if err != nil {
		return result.fail(StepValidate, err)
	}
	result.pass(StepValidate, "target %s=%d, offered %g req/s, window %s, warmSustainedFor %s (%d rounds at %s), wait budget %s",
		opts.Service, opts.Replicas, opts.OfferedRate, window, opts.Thresholds.WarmSustainedFor, sustainedRounds, opts.Interval, opts.Timeout)

	// 2. CAP-4 refuses a reset while a run is active, and CAP-5's flag is
	// what marks an active run -- so the two rules compose into one read,
	// taken before anything else touches the cluster. A read failure fails
	// closed: refusing to decide is safe, deciding permissively on a
	// failed read is not.
	//
	// Because of this the reset never scales while the flag is set, which
	// is why it needs no bypass of ScaleWith's own guard and no
	// clear-scale-re-set dance: every reset runs with the flag already
	// clear, and `setAt` keeps meaning when the run's ownership began.
	ownership, err := k8sclient.ReadAutoscalerOwnershipWith(ctx, deps.Client)
	if err != nil {
		return result.fail(StepGuard, fmt.Errorf("reset: the autoscaler-owned flag could not be read, so whether a run is active is unknown; refusing rather than resetting over a live run: %w", err))
	}
	if ownership.Owned {
		return result.fail(StepGuard, k8sclient.NewAutoscalerOwnedError("reset", ownership))
	}
	result.pass(StepGuard, "flag is clear, so no run is active")

	// 3. What the cluster currently is: the desired replica count (so an
	// already-at-N reset can skip the scale) and the pods that exist now
	// (so the load gate knows whether a live median is reachable).
	desired, err := desiredReplicas(ctx, deps.Client, opts.Service)
	if err != nil {
		return result.fail(StepInspect, err)
	}
	pods, err := deps.Cluster.Pods(ctx, opts.Service)
	if err != nil {
		return result.fail(StepInspect, err)
	}
	readyNow := countReady(pods)
	result.pass(StepInspect, "%s has %d desired replica(s) and %d Ready pod(s)", opts.Service, desired, readyNow)

	// 4. The load gate. It runs only below warmjudge.MinWarmPodsForMedian
	// already-Ready pods, because at or above that the reference is the
	// live median of pods carrying the newcomer's OWN per-pod load and the
	// stored baseline is never consulted as a reference at all.
	gateApplied := readyNow < warmjudge.MinWarmPodsForMedian
	if gateApplied {
		if err := checkLoadAgainstBaseline(opts); err != nil {
			return result.fail(StepLoadGate, err)
		}
		result.pass(StepLoadGate, "%d Ready pod(s) is below warmjudge's %d, so the verdict rests on the supplied baseline; %g req/s over %d replica(s) is %g per pod, which matches the baseline's recorded %g",
			readyNow, warmjudge.MinWarmPodsForMedian, opts.OfferedRate, opts.Replicas, opts.OfferedRate/float64(opts.Replicas), opts.Thresholds.WarmBaseline.RecordedAtPerPodRate)
	} else {
		result.pass(StepLoadGate, "not applicable: %d Ready pod(s) is at or above warmjudge's %d, so the reference is the live median at the newcomer's own load and the stored baseline is never consulted",
			readyNow, warmjudge.MinWarmPodsForMedian)
	}

	// 5. The wait, which also fires the scale. See waitForWarm.
	judge := warmjudge.New(opts.Thresholds, sustainedRounds)
	if err := waitForWarm(ctx, deps, opts, result, judge, window, desired, gateApplied, now); err != nil {
		return *result, err
	}

	// 6. Purge, only now that the baseline is actually reached.
	purged, err := deps.Purger.Purge(ctx)
	if err != nil {
		return result.fail(StepPurge, err)
	}
	if purged.StreamFound {
		result.pass(StepPurge, "purged %d message(s) from the checkout stream (the stream, its file storage and orders' durable consumer are left in place)", purged.Purged)
	} else {
		result.pass(StepPurge, "nothing to purge: the checkout stream does not exist yet, which is an empty backlog")
	}

	// 7. The id, last. Written only after warm and purge have both
	// succeeded, so it only ever marks a baseline that was reached.
	episode, err := k8sclient.WriteEpisodeWith(ctx, deps.Client)
	if err != nil {
		return result.fail(StepEpisode, err)
	}
	result.EpisodeID = episode.ID
	result.pass(StepEpisode, "recorded episode %s at %s", episode.ID, episode.SetAt.Format(time.RFC3339))

	return *result, nil
}

// validate checks every rule decidable without the cluster and returns the
// two figures derived from the artifact that the rest of the reset needs.
func validate(opts Options) (window time.Duration, sustainedRounds int, err error) {
	if opts.Service == "" {
		return 0, 0, errors.New("reset: a service is required (one of the four domain services)")
	}
	// The one list, through k8sclient.IsScalableService, and the one 404
	// envelope. Checked here rather than left to ScaleWith because this
	// reset's scale fires a full window into a minutes-long wait and fires
	// not at all when the service is already at N -- so deferring it would
	// report an unknown service after the wait, or never.
	if !k8sclient.IsScalableService(opts.Service) {
		return 0, 0, k8sclient.NewUnknownServiceError(fmt.Sprintf("reset: service %q is not one of the four domain services", opts.Service))
	}
	if opts.Replicas < 0 {
		return 0, 0, k8sclient.NewInvalidReplicasError(fmt.Sprintf("reset: replicas %d is negative", opts.Replicas))
	}
	// A reset to zero replicas is not a warm baseline: there is no pod to
	// be warm, and no per-pod load to compare against the artifact's
	// baseline. This is the reset's own precondition rather than a
	// restatement of ScaleWith's non-negative check, which still owns the
	// negative case above.
	if opts.Replicas == 0 {
		return 0, 0, errors.New("reset: replicas 0 is not a warm baseline -- a reset waits for N pods to be Ready and measured warm, and there is no warm pod at zero; use `lifecycle scale --replicas 0` to scale a service away")
	}
	if opts.OfferedRate <= 0 {
		return 0, 0, fmt.Errorf("reset: an offered rate > 0 is required (got %g): the warmed judgement needs served-rate-per-CPU, so a pod receiving no traffic yields no verdict at all and the wait could only time out", opts.OfferedRate)
	}
	if err := opts.Thresholds.Validate(); err != nil {
		return 0, 0, fmt.Errorf("reset: thresholds: %w", err)
	}
	// Refuse EARLY and say why. A reset begins with no warm pods, so its
	// first rounds can only reach AuthorityBaseline (warmjudge's
	// MinWarmPodsForMedian doc names "an episode reset" as one of the cases
	// the fallback exists for). When the baseline declares its latency
	// figure invalid, warmjudge answers AuthorityRefused and no pod ever
	// latches -- so without this check the operator sees a timeout and a
	// pod that "never warmed", with nothing anywhere naming the cause.
	// Failing here converts a confusing timeout into a stated reason; it
	// does not change whether the reset could have succeeded.
	if v := opts.Thresholds.WarmBaseline.P95LatencyMsValid; v == nil || !*v {
		return 0, 0, fmt.Errorf(
			"reset: this thresholds file declares warmBaseline.p95LatencyMsValid=false (or omits it), so its p95 of %gms is not a latency measurement at the histogram's current resolution. A reset starts with no warm pods and therefore depends on the single-pod baseline fallback, which warmjudge now refuses rather than passing the latency half untested -- no pod would ever latch and this call could only time out. There is no flag to override it: re-measure the baseline under the ratified 200 req/s reference load (Story 10.4 of spec-calibration-records) and set p95LatencyMsValid=true for THIS runtime, or run against a thresholds file that already carries a re-measured baseline",
			opts.Thresholds.WarmBaseline.P95LatencyMs)
	}
	window, err = opts.Thresholds.WindowDuration()
	if err != nil {
		return 0, 0, err
	}
	if opts.Interval <= 0 {
		return 0, 0, fmt.Errorf("reset: interval %s must be > 0", opts.Interval)
	}
	if opts.Interval > window {
		return 0, 0, fmt.Errorf("reset: interval %s is longer than the thresholds' window %s: no verdict would ever read a full window", opts.Interval, window)
	}
	// The scale is held until the pods already present have a full window
	// of history behind them (see waitForWarm), so a budget at or below
	// the window could never reach the scale, let alone a warm verdict.
	// Required even when this reset turns out not to scale at all, because
	// that is only knowable after a cluster read and this check runs
	// before one.
	if opts.Timeout <= window {
		return 0, 0, fmt.Errorf("reset: timeout %s must exceed the thresholds' window %s: the scale is held until the pods already present have a full window of history, so a shorter budget could never reach it", opts.Timeout, window)
	}
	sustainedRounds, err = opts.Thresholds.SustainedRounds(opts.Interval)
	if err != nil {
		return 0, 0, err
	}
	return window, sustainedRounds, nil
}

// checkLoadAgainstBaseline is the gate that keeps a stored baseline from
// being stretched to a load it was never measured at.
//
// Both sides are figures somebody wrote down -- the caller's declared
// offered rate divided by the declared replica count, against the
// artifact's declared recordedAtPerPodRate -- so equality needs no
// tolerance and none is invented here. A float-equality epsilon would not
// be a tolerance on a measurement; it would be slack on two declarations.
//
// Refusing rather than waiting is the point. Story 8.7's Finding 5
// measured a fully warm pod reading 2.2% (Go) to 15.8% (Node) below a
// single-pod baseline once it shares the offered rate, which puts three of
// four runtimes under their own warm threshold while warm -- so a reset
// that waited on a mismatched baseline would be waiting on a bar its pods
// cannot hold, and would either time out or latch on a noise excursion.
func checkLoadAgainstBaseline(opts Options) error {
	perPod := opts.OfferedRate / float64(opts.Replicas)
	recorded := opts.Thresholds.WarmBaseline.RecordedAtPerPodRate
	if perPod == recorded {
		return nil
	}
	return fmt.Errorf(
		"reset: fewer than %d pods are already Ready, so the verdict would rest on the supplied warm baseline -- but %g req/s offered over %d replica(s) is %g per pod, and that baseline was recorded at %g per pod (recordedFrom: %s). The baseline is load-specific (Story 8.7, Finding 5: a warm pod reads up to 15.8%% lower once it shares the offered rate), so it is not stretched to another rate: offer %g req/s for this target, or reset from at least %d already-warm pods so the live median governs instead",
		warmjudge.MinWarmPodsForMedian, opts.OfferedRate, opts.Replicas, perPod, recorded,
		opts.Thresholds.WarmBaseline.RecordedFrom, recorded*float64(opts.Replicas), warmjudge.MinWarmPodsForMedian,
	)
}

// waitForWarm drives internal/scaleout's own recorder until every one of
// the N replicas is Ready and measured warm, firing the scale a full
// threshold window in.
//
// It drives scaleout.Recorder.Tick rather than sampling itself because the
// judgement is one implementation (AD-24) and so is everything feeding it:
// the pod-proxy scrape, the window's oldest-in-window pick, the
// counter-reset-is-a-gap rule, the "first readable tick yields no verdict"
// rule and the per-round single reference. A second sampler here would be
// a second definition of the measurement the judgement reads, which fails
// AD-24 in substance while satisfying it in letter. Recorder.Run cannot be
// used -- it ends on a duration, never on "all warm" -- and
// NewWriter(io.Discard, io.Discard) drops the JSONL a reset was not asked
// for.
//
// The scale is fired through the recorder's own AfterFirstTick/ScaleAfter
// gate (Recorder.FireScheduledHook) for two reasons, both of them
// correctness rather than tidiness. Seeding is "Ready before the run
// started", so a scale fired before the watching began could seed a pod
// the reset had just created as warm. And ScaleAfter is the artifact's own
// window rather than zero because each window in this project's artifacts
// was measured as the spread of a reference holding a FULL window of
// history (Finding 13), so a newcomer judged against a one-tick-old
// reference is judged against the noise that window was chosen to smooth.
// One rule, no branch on scale direction; the cost is one window per
// reset, which is why Timeout must exceed the window.
func waitForWarm(ctx context.Context, deps Deps, opts Options, result *Result, judge *warmjudge.Judge, window time.Duration, desired int32, gateApplied bool, now func() time.Time) error {
	recOpts := scaleout.Options{
		Service:  opts.Service,
		Interval: opts.Interval,
		Window:   window,
		Now:      now,
		// Always on. A pod that was already serving before the reset
		// began is a valid load-matched reference, and waiting for it to
		// re-clear a stored single-pod figure is waiting on a bar it
		// cannot hold (Finding 7). Finding 7's "never seed a single-pod
		// run" rule does not transfer: that rule protects a CALIBRATION
		// run, whose published output is the stage column, from filling
		// with assumed `warm`. A reset publishes no stage column -- its
		// output is a reached-or-refused precondition plus an episode id
		// -- and the pod it would seed is one the operator is holding at
		// the declared offered rate.
		SeedPreWindowWarm: true,
	}

	scaleNeeded := desired != opts.Replicas
	if scaleNeeded {
		recOpts.ScaleAfter = window
		recOpts.AfterFirstTick = func(ctx context.Context) error {
			// deps.Cluster.Scale, not scaleout.ScaleHook: that helper's
			// error text names `--scale-to`, which is a flag this command
			// does not have.
			if err := deps.Cluster.Scale(ctx, opts.Service, opts.Replicas); err != nil {
				return err
			}
			result.pass(StepScale, "patched %s from %d to %d replica(s), held until the pods already present had a full %s window of history",
				opts.Service, desired, opts.Replicas, window)
			return nil
		}
	} else {
		result.pass(StepScale, "skipped: %s already has %d desired replica(s)", opts.Service, opts.Replicas)
	}

	rec := scaleout.New(deps.Cluster, judge, scaleout.NewWriter(io.Discard, io.Discard), recOpts)

	start := now()
	deadline := start.Add(opts.Timeout)
	ticker := time.NewTicker(opts.Interval)
	defer ticker.Stop()

	// Whether the served-load check ever got to run, and why it was
	// suspended if it is still suspended at the end. See checkServedLoad:
	// the suspension re-arms on any Ready pod younger than a window, so a
	// churning pod can keep the only live dead-request-path check off for
	// the whole budget, and a report that said nothing about that would be
	// indistinguishable from one where the check ran and passed.
	servedLoadRan := false
	servedLoadSuspendedBecause := "the wait ended on its first round"

	for {
		if err := rec.Tick(ctx); err != nil {
			_, failErr := result.fail(StepWait, err)
			return failErr
		}
		// After the tick, so the pre-scale round is already recorded
		// before anything is scaled.
		if err := rec.FireScheduledHook(ctx); err != nil {
			_, failErr := result.fail(StepScale, err)
			return failErr
		}
		round := rec.LastRound()

		// Finding 6: with the gate skipped, a round that falls back to
		// the stored baseline is judging against a bar nobody checked.
		if err := checkReferenceAuthority(round, opts, gateApplied); err != nil {
			_, failErr := result.fail(StepWait, err)
			return failErr
		}

		suspended, err := checkServedLoad(round, opts, window, start, now())
		if err != nil {
			_, failErr := result.fail(StepWait, err)
			return failErr
		}
		// Tracked across rounds rather than per round: what matters to a
		// reader is whether the check ever ran at all, and the last
		// reason is the one still in force when the wait ends.
		if suspended != "" {
			servedLoadSuspendedBecause = suspended
		} else {
			servedLoadRan = true
			servedLoadSuspendedBecause = ""
		}

		// Both halves are required, and the served-load half is not
		// decoration. Every pod that was already Ready when the wait
		// began is SEEDED warm rather than judged, so on a reset that is
		// already at N the warm half is satisfied on the very first tick
		// -- before any pod has produced a comparable sample, and before
		// the served-load check can run at all. Declaring success there
		// would write an episode id off nothing but an assumption, and
		// would silently exempt that path from the frozen matrix's "no
		// offered load" row: a reset against an application nobody is
		// driving has to fail on the served-load reading, which it cannot
		// do if it returns before the first reading exists. Measured live
		// (2026-10-30): the second of two consecutive resets completed in
		// 0s with "served-load check NEVER RAN".
		//
		// Waiting instead costs one window on the already-at-N path,
		// which is what the frozen matrix's "still waits" asks for, and
		// costs the scale-up path nothing (the check first runs at the
		// window, where the scale is also held). If the suspension keeps
		// re-arming, the reset times out saying so rather than calling an
		// unconfirmed request path a baseline.
		ready, warm := readyAndWarm(round, judge)
		if len(ready) == int(opts.Replicas) && len(warm) == int(opts.Replicas) && servedLoadRan {
			result.pass(StepWait, "%d of %d replica(s) Ready and warm after %s: %s; served-load check %s",
				len(warm), opts.Replicas, now().Sub(start).Round(time.Second), warmProvenance(round, judge, warm),
				servedLoadState(servedLoadRan, servedLoadSuspendedBecause))
			return nil
		}

		if !now().Before(deadline) {
			_, failErr := result.fail(StepWait, timedOut(round, judge, opts, now().Sub(start), servedLoadRan, servedLoadSuspendedBecause))
			return failErr
		}

		select {
		case <-ctx.Done():
			_, failErr := result.fail(StepWait, fmt.Errorf("reset: the wait for warm was canceled after %s: %w", now().Sub(start).Round(time.Second), ctx.Err()))
			return failErr
		case <-ticker.C:
		}
	}
}

// checkServedLoad is the served-load equivalent `calibration/check-run.py`
// applies offline, applied live so a collapsed request path fails the
// reset instead of running its budget out in silence.
//
// It sums each pod's OWN served rate from the round the recorder already
// derived and compares the total against the offered rate. A pod with no
// derivable rate this round -- a failed scrape, a counter reset, a window
// with no observations -- contributes nothing, which is the limit this
// rule carries from check-run.py rather than a choice made here.
//
// It is suspended until the measurement it reads exists: until a full
// window has elapsed since the wait began, and while any Ready pod became
// Ready less than a window ago. Both exclusions are the same fact -- a pod
// without a full window behind it legitimately reports no rate at all --
// and without them the rule would fail every scale-up at the moment the
// newcomer appeared, when the honest reading is "not yet known".
//
// The suspension RE-ARMS, which is the cost of that rule and is why it is
// reported rather than silent: a pod that keeps restarting -- or a service
// churning pods -- resets its own Ready instant every time, so the only
// live check for a dead request path can stay off for a whole budget. The
// returned reason is carried into the wait's step detail and into the
// timeout message, so a reset that never ran this check says so instead of
// looking like one that ran it and passed.
func checkServedLoad(round scaleout.Round, opts Options, window time.Duration, start, now time.Time) (suspendedBecause string, err error) {
	if now.Sub(start) < window {
		return fmt.Sprintf("the wait is %s old, less than the %s window", now.Sub(start).Round(time.Second), window), nil
	}
	ready := 0
	for _, pod := range round.Pods {
		if pod.Ready.IsZero() {
			continue
		}
		ready++
		if now.Sub(pod.Ready) < window {
			return fmt.Sprintf("pod %q became Ready %s ago, less than the %s window, so it has no derivable rate yet", pod.Name, now.Sub(pod.Ready).Round(time.Second), window), nil
		}
	}
	if ready == 0 {
		return "no pod is Ready yet", nil
	}

	total := 0.0
	unreadable := 0
	for _, row := range round.Rows {
		if row.ServedRate > 0 {
			total += row.ServedRate
			continue
		}
		if row.ServedRate < 0 {
			unreadable++
		}
	}
	share := total / opts.OfferedRate
	if share >= servedLoadFloor {
		return "", nil
	}
	detail := ""
	if unreadable > 0 {
		detail = fmt.Sprintf(" (%d pod(s) reported no derivable rate this round and contributed nothing)", unreadable)
	}
	return "", fmt.Errorf(
		"reset: the pods served %.1f req/s against %g offered (%.3f of it%s), below the %.1f floor: the request path is not carrying the load, so nothing the wait could measure would be a measurement at %g req/s. Note that the generator's achieved_rate is its open-loop SEND rate and passes anyway (Story 8.7, Finding 24b), which is why this reads each pod's own served rate instead",
		total, opts.OfferedRate, share, detail, servedLoadFloor, opts.OfferedRate,
	)
}

// checkReferenceAuthority is Finding 6 applied live.
//
// The load gate is skipped once warmjudge.MinWarmPodsForMedian pods are
// already Ready, on the strength of the reference then being the live
// median at the newcomer's own load. But warmjudge.reference decides the
// authority PER ROUND and admits only latched-warm pods carrying a
// comparable sample, so one reference pod that cannot be scraped -- or
// whose counters just reset -- drops that round below the median and
// silently restores the supplied baseline as the reference, at an offered
// rate per pod the gate never checked. Story 8.7's Finding 6 records
// exactly this for calibration runs ("treat a verdict reached under
// supplied-baseline in a multi-pod run as a run to discard"); the reset's
// equivalent is to refuse rather than to latch a pod against a bar nobody
// validated.
//
// It applies only where the gate was skipped. Where the gate RAN, the
// baseline authority is the checked, intended path.
//
// **It fires only on the round a pod actually LATCHES warm, and a
// transient fallback that grants nothing is deliberately tolerated.** The
// harm Finding 6 describes is a pod *granted* `warm` against a bar nobody
// checked; a fallback round that grants no latch can only ever DELAY one,
// because the stored single-pod baseline is the stricter bar of the two
// whenever the offered per-pod rate is at or below the rate it was
// recorded at -- which is Finding 5's own direction (a load-sharing pod
// reads 2.2% to 15.8% BELOW the single-pod figure). So tolerating it costs
// nothing but a round.
//
// Refusing on any baseline round instead would refuse resets that are
// doing nothing wrong, and would do it almost every time: a verdict
// carries its round's authority even for a pod latched rounds earlier, and
// the fallback triggers whenever one reference pod misses a single scrape
// -- which the citable runs show at up to 1.8% per pod-round. Over the 60
// pre-scale rounds alone that is a near-certain refusal, and a scale-up
// adds hundreds more.
func checkReferenceAuthority(round scaleout.Round, opts Options, gateApplied bool) error {
	if gateApplied {
		return nil
	}
	for _, pod := range sortedVerdictPods(round.Verdicts) {
		verdict := round.Verdicts[pod]
		if verdict.Authority != warmjudge.AuthorityBaseline {
			continue
		}
		// The round this pod was granted `warm` on, and granted it by
		// measurement: StageWarm alone also covers every later round of an
		// already-latched pod, PreWindowWarm is a seeded pod that was
		// never compared to anything, and WarmStreak is non-zero only on
		// the round a streak completes.
		if verdict.Stage != warmup.StageWarm || verdict.PreWindowWarm || verdict.WarmStreak == 0 {
			continue
		}
		return fmt.Errorf(
			"reset: pod %q was granted `warm` under %q even though %d or more pods were already Ready, so the load gate was skipped: a reference pod dropped out of the median on that round (unscrapable, or its counters reset), and the latch rested on the stored single-pod baseline at %g req/s over %d replica(s) -- a per-pod rate nothing checked against the baseline's recorded %g (Story 8.7, Finding 6). A pod warmed against an unchecked bar is the one thing this reset must not report as a baseline. Re-run the reset once every pod is scrapable",
			pod, warmjudge.AuthorityBaseline, warmjudge.MinWarmPodsForMedian, opts.OfferedRate, opts.Replicas,
			opts.Thresholds.WarmBaseline.RecordedAtPerPodRate,
		)
	}
	return nil
}

// sortedVerdictPods keeps the pod a refusal names deterministic when more
// than one latched in the same round.
func sortedVerdictPods(verdicts map[string]warmjudge.Verdict) []string {
	pods := make([]string, 0, len(verdicts))
	for pod := range verdicts {
		pods = append(pods, pod)
	}
	sort.Strings(pods)
	return pods
}

// readyAndWarm reports the round's Ready pods and which of them the judge
// has latched warm, both sorted so a report is deterministic.
//
// Warmth is read from the Judge rather than re-derived from the round's
// verdicts because the latch is the judge's: a pod that was judged warm on
// an earlier round and contributed no comparable sample to this one is
// still warm, and has no verdict in this round to say so.
func readyAndWarm(round scaleout.Round, judge *warmjudge.Judge) (ready, warm []string) {
	for _, pod := range round.Pods {
		if pod.Ready.IsZero() {
			continue
		}
		ready = append(ready, pod.Name)
		if judge.IsWarm(pod.Name) {
			warm = append(warm, pod.Name)
		}
	}
	sort.Strings(ready)
	sort.Strings(warm)
	return ready, warm
}

// warmProvenance says, per pod, whether this reset MEASURED it warm or
// ASSUMED it: a pod already Ready when the wait began is seeded warm
// without being judged, so calling the whole set "measured warm" would
// dress an assumption up as a verdict -- which is precisely what AD-24's
// "measurement is the sole authority" exists to stop a report doing.
//
// It reads Verdict.PreWindowWarm where this round formed a verdict, and
// asks the Judge where it did not. The fallback matters more than it
// looks: a seeded pod contributes no comparable sample on the first tick
// (there is nothing to difference against yet), so it is latched warm with
// no verdict in that round -- and a live reset that is already at N
// reaches its stop condition on exactly that tick. Reading the round alone
// labelled all three pods "latched on an earlier round" there, which reads
// as a measurement that never happened; the Judge knows they were seeded.
func warmProvenance(round scaleout.Round, judge *warmjudge.Judge, warm []string) string {
	parts := make([]string, 0, len(warm))
	for _, pod := range warm {
		switch verdict, ok := round.Verdicts[pod]; {
		case ok && verdict.PreWindowWarm, !ok && judge.IsPreWindowWarm(pod):
			parts = append(parts, pod+" (assumed: already serving before the reset began)")
		case ok:
			parts = append(parts, pod+" (measured)")
		default:
			parts = append(parts, pod+" (measured on an earlier round)")
		}
	}
	return strings.Join(parts, ", ")
}

// timedOut builds the wait's failure, naming the pods still warming and
// the last verdict each was judged under -- so the failure is readable on
// its own rather than needing the cluster re-interrogated afterwards.
func timedOut(round scaleout.Round, judge *warmjudge.Judge, opts Options, elapsed time.Duration, servedLoadRan bool, suspendedBecause string) error {
	ready, warm := readyAndWarm(round, judge)
	var stalled []string
	for _, pod := range ready {
		if judge.IsWarm(pod) {
			continue
		}
		stalled = append(stalled, describePod(round, pod))
	}
	switch {
	case len(stalled) > 0:
	case len(ready) == int(opts.Replicas) && len(warm) == int(opts.Replicas) && !servedLoadRan:
		// Nothing was still warming: the wait held because it never got a
		// served-load reading, and a baseline is not declared on a
		// request path nothing confirmed was carrying the load.
		stalled = append(stalled, "nothing was still warming -- every replica was Ready and warm, and the wait held for the served-load reading alone")
	default:
		stalled = append(stalled, fmt.Sprintf("none of the Ready pods is still warming -- %d of %d replica(s) are Ready at all", len(ready), opts.Replicas))
	}
	return fmt.Errorf(
		"reset: timed out after %s waiting for %d Ready and warmed replica(s) of %q: %d Ready, %d warm. Still warming: %s. Served-load check %s. No episode id was written -- the id marks a baseline that was reached, never one that was attempted",
		elapsed.Round(time.Second), opts.Replicas, opts.Service, len(ready), len(warm), strings.Join(stalled, "; "),
		servedLoadState(servedLoadRan, suspendedBecause),
	)
}

// servedLoadState renders whether the served-load check actually ran, and
// why it is suspended if it is. A wait that never ran it is a wait with no
// live guard against a dead request path, and that has to be visible: the
// suspension re-arms on any Ready pod younger than a window, so a
// restarting pod can keep it off for an entire budget.
func servedLoadState(ran bool, suspendedBecause string) string {
	switch {
	case ran && suspendedBecause == "":
		return "ran and passed"
	case ran:
		return fmt.Sprintf("ran earlier but is suspended now (%s)", suspendedBecause)
	default:
		return fmt.Sprintf("NEVER RAN -- suspended throughout (%s), so nothing checked whether the request path was carrying the load", suspendedBecause)
	}
}

// describePod renders one pod's last round -- its stage, its own two
// signals and what they were compared against.
func describePod(round scaleout.Round, pod string) string {
	row, haveRow := round.Rows[pod]
	verdict, haveVerdict := round.Verdicts[pod]
	switch {
	case haveVerdict:
		return fmt.Sprintf("%s (stage %s, authority %s, served-rate-per-CPU %.1f against reference %.1f, p95 %.2fms against reference %.2fms, warm streak %d)",
			pod, verdict.Stage, verdict.Authority, row.ServedRatePerCPU, verdict.RefServedRatePerCPU, row.P95LatencyMs, verdict.RefP95LatencyMs, verdict.WarmStreak)
	case haveRow && row.Error != "":
		return fmt.Sprintf("%s (no verdict: %s)", pod, row.Error)
	case haveRow:
		return fmt.Sprintf("%s (stage %s, no comparable sample was derived this round, so it was not judged)", pod, row.Stage)
	default:
		return fmt.Sprintf("%s (not observed in the last round)", pod)
	}
}

// countReady counts the pods whose own Ready condition is true.
func countReady(pods []scaleout.PodState) int {
	ready := 0
	for _, pod := range pods {
		if !pod.Ready.IsZero() {
			ready++
		}
	}
	return ready
}

// desiredReplicas reads the target Deployment's own .spec.replicas, which
// is what makes "already at N" answerable before the wait begins. A
// missing Deployment is AD-13's not-deployed 404, reusing the envelope the
// scale path already returns for the same state.
func desiredReplicas(ctx context.Context, client kubernetes.Interface, service string) (int32, error) {
	deployment, err := client.AppsV1().Deployments(k8sclient.Namespace).Get(ctx, service, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return 0, k8sclient.NewNotDeployedError("reset", fmt.Sprintf("deployment %q not found", service))
		}
		return 0, fmt.Errorf("reset: read deployment %q in namespace %q: %w", service, k8sclient.Namespace, err)
	}
	// The chart omits .spec.replicas on the four domain Deployments (AD-10,
	// so an autoscaler owns the field), and the apiserver defaults an
	// omitted value to 1 on admission -- so a live read is non-nil. Nil is
	// handled anyway, as Kubernetes' own default, rather than panicking on
	// an object that never went through admission.
	if deployment.Spec.Replicas == nil {
		return 1, nil
	}
	return *deployment.Spec.Replicas, nil
}
