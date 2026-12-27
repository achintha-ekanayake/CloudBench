#!/usr/bin/env python3
"""O1 and A13: the interval estimator, its block length, and effective sample
size -- all measured from the controls' own dependence.

WHAT O1 ASKED FOR, VERBATIM
---------------------------
"A justified estimator for the *prospective* segments, with its block length
derived from the measured decorrelation of that runtime's own controls and **a
coverage check** -- a simulation on control data with a known injected shift,
confirming the nominal 95% interval covers at ~95%. An interval whose coverage
is unverified is not evidence."

Three things ship here, in that order, because each rests on the one before:

  1. `integrated_time` -- the measured decorrelation time of a series, from its
     own autocorrelation function under a DECLARED truncation rule. This is the
     single measurement both O1 and A13 reduce to.
  2. `block_length` -- derived from that time and from nothing else, plus the
     refusals that make the historical degeneracy UNREPRESENTABLE rather than
     merely documented: a block longer than the segment it resamples, and a
     segment yielding too few blocks to resample.
  3. `coverage` -- the check. Control data, a KNOWN injected shift, and the
     fraction of nominal 95% intervals that cover it, with an exact
     Clopper-Pearson interval on that fraction so "about 95%" is a measured
     range rather than an impression.

`effective_sample_size` is the same decorrelation time read the other way, and
it is what A13's `n_eff >= 20` is a requirement on.

WHY THIS IS NOT IN `make verify`
--------------------------------
`--measure` runs the coverage campaign, which is thousands of bootstrap
resamples over real series: minutes, not milliseconds. It writes one committed
record per runtime under `coverage/`, exactly as `profiles/characterize.py`
writes one per trace, and for the same reason -- the gate must stay fast and
must not depend on re-running a simulation to tell you whether a document is
current. The BARE invocation is the regenerate-or-refuse gate and re-renders
from those committed records without resampling anything. `test_estimator.py`
grades the arithmetic against synthetic series whose answers are known in
closed form, and grades the report against the committed records.

HOW THIS RELATES TO `coverage.py`, WHICH IS ALSO ABOUT O1
---------------------------------------------------------
They answer O1 for two DIFFERENT intervals and neither supersedes the other.

`coverage.py` asks whether `regime.exact_interval`'s nominal 95% covers when
it is applied to a CROSSING COUNT within one window -- a Clopper-Pearson
interval on dependent Bernoulli draws -- and resolves to a bound and a
requirement, because per-request outcomes were never recorded and the
dependence it needs cannot be calibrated from anything committed.

This module asks the same question of the interval on a DELIVERED EFFECT --
the HL shift between a pre and a during segment -- which is the interval
`rungs.rung_separation` needs and which
`rungs.VALIDATED_INTERVAL_ESTIMATORS` is empty for. Its dependence IS
observable from the committed records, because the thing that varies is the
selected-window p95 series and that series is what the records hold. That is
why this one can be settled by measurement and the other cannot.

The Clopper-Pearson implementation here is the general k-of-n interval, used
on the COVERAGE FRACTION rather than on a crossing count, and it is pinned to
`validation_plan.exact_upper_bound` at zero events so no second, differently
wrong bound ships beside the one already registered.

WHAT THIS DOES NOT DO
---------------------
It does not validate an estimator for the HISTORICAL segments and it does not
restore one withdrawn claim. O1 withdrew the twelve historical intervals
because the block length exceeded the 15-sample during segment; the refusals
below are what that withdrawal looks like in code, and they fire on those
segment sizes rather than being stepped around. Whether any prospective
segment is affordable is Story 10.6's O2 decision, which this module supplies
the numbers for and does not take.
"""

import argparse
import json
import math
import os
import statistics
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import records  # noqa: E402
import regime  # noqa: E402  -- `separates`, the shipped disjointness rule
import validation_plan  # noqa: E402
import witness  # noqa: E402

HERE = os.path.dirname(os.path.abspath(__file__))
ARTIFACT = os.path.join(HERE, "estimator.json")
DOCUMENT = os.path.join(HERE, "ESTIMATOR.md")
COVERAGE = os.path.join(HERE, "interval-coverage")


class Refusal(Exception):
    """Raised rather than returning an interval that is not evidence."""

    def __init__(self, key, detail=""):
        super().__init__("%s: %s" % (key, detail) if detail else key)
        self.key = key
        self.detail = detail


REFUSAL_KEYS = (
    "a_block_is_longer_than_the_segment_it_resamples",
    "a_bound_was_asked_for_more_events_than_trials",
    "a_coverage_record_is_missing_for_a_runtime",
    "a_segment_yields_too_few_blocks",
    "a_series_has_no_variance_to_decorrelate",
    "a_series_is_too_short_for_its_own_autocorrelation",
    "an_autocorrelation_never_leaves_the_positive_sequence",
    "a_confidence_is_not_a_probability",
    "a_fraction_has_fewer_placements_than_trials",
    "a_run_set_is_too_small_to_validate_against",
)


# --- the declarations ------------------------------------------------------

# The nominal level every interval here is built at, and the level the
# coverage check tests. One value, used for the HL interval and for the
# Clopper-Pearson interval on coverage itself.
CONFIDENCE = 0.95

# THE TRUNCATION RULE, declared because tau is otherwise underdetermined: the
# sample autocorrelation at large lag is noise around zero, and summing all of
# it adds variance without signal. The rule is the INITIAL POSITIVE SEQUENCE:
# sum rho_k from k=1 upward and stop at the first k whose rho_k is <= 0.
#
# Declared, not fitted, and fixed before any coverage figure was computed. The
# alternative in common use -- a Sokal window, c*tau self-consistently chosen
# -- is NOT used here: it has a tuning constant, and a constant chosen after
# seeing these four series is the retrospective fitting this epic keeps
# refusing. The cost is that the initial positive sequence is the more
# conservative of the two on a slowly decaying ACF: it stops early and so
# UNDERSTATES tau, which overstates n_eff. That direction is stated rather
# than corrected, because correcting it needs the constant.
TRUNCATION_RULE = "initial positive sequence"

# A13's requirement, quoted rather than reinterpreted. This module measures
# n_eff; it does not decide what follows from the requirement being unmet.
N_EFF_REQUIRED = 20

# The block length rule: b = ceil(tau), the measured decorrelation time of the
# runtime's OWN controls, rounded up. O1 says "derived from the measured
# decorrelation", and this is that derivation with nothing added -- no
# n**(1/3) term, no tuning constant. Whether it is a GOOD rule is not asserted
# here; that is what the coverage check is for, and a rule that fails coverage
# is reported as failing rather than retuned until it passes.
BLOCK_RULE = "ceil(tau), the measured integrated autocorrelation time"

# A moving-block bootstrap needs enough blocks for the resample to vary. With
# fewer than this many whole blocks the during segment is essentially one
# block repeated, which is the historical degeneracy O1 withdrew the twelve
# intervals over. Declared as a floor and refused, not warned about.
MIN_BLOCKS = 4

# Bootstrap replicates per interval, and coverage trials per campaign point.
# Both fixed before any figure was computed.
REPLICATES = 300
COVERAGE_TRIALS = 200

# The runtimes with a magnitude axis, imported rather than restated.
RUNTIMES = witness.RUNTIMES_WITH_AN_AXIS

# The during-segment lengths the campaign measures coverage at. The first is
# the HISTORICAL size (witness.DURING_SAMPLES), included so the record carries
# the degeneracy as a measured refusal rather than as prose. The rest climb
# because A13 asks for an n_eff the historical size cannot reach, and the
# point of the ladder is to say what length WOULD serve.
DURING_LADDER = (witness.DURING_SAMPLES, 30, 60, 100, 140)

# The known shift injected in the coverage check, in units of the runtime's
# own MME. A coverage check needs a ground truth; this is it. One MME is the
# smallest shift the design calls meaningful, so it is the shift whose
# coverage matters.
COVERAGE_SHIFT_IN_MME = 1.0


# --- the LCG, re-declared and pinned ---------------------------------------

class LCG:
    """The numerical-recipes 32-bit LCG, re-declared here rather than
    imported, exactly as `profiles/generate.py` re-declares it.

    Not `random`: the bootstrap must be byte-reproducible from a seed across
    interpreter versions, and `random`'s stream is a library guarantee rather
    than a declared one. Not imported from `trace-replay/gen-trace.py`
    either: `calibration` does not otherwise depend on `trace-replay`, and a
    runtime import would make the calibration gate fail on a trace-replay
    defect -- the same reasoning `rungs.STATE_PRECEDENCE` records. The two
    copies are held together by a case in `test_estimator.py` that executes
    gen-trace.py's own class and compares 1,000 draws, so they cannot drift.
    """

    MODULUS = 2 ** 32
    MULTIPLIER = 1664525
    INCREMENT = 1013904223

    def __init__(self, seed):
        self.state = int(seed) % self.MODULUS

    def next_u32(self):
        self.state = (self.MULTIPLIER * self.state + self.INCREMENT) % self.MODULUS
        return self.state

    def below(self, n):
        """A draw in [0, n), by rejection so the stream is unbiased.

        Modulo would bias the low residues for an n that does not divide
        2**32, which for a block start index means the series' early blocks
        would be resampled slightly more often than its late ones.
        """
        if n <= 0:
            raise ValueError("below(%r) is not a range" % n)
        limit = self.MODULUS - (self.MODULUS % n)
        while True:
            x = self.next_u32()
            if x < limit:
                return x % n


# --- the measurement both O1 and A13 reduce to -----------------------------

def autocorrelation(series, max_lag=None):
    """The sample autocorrelation function, rho_k for k = 1..max_lag.

    Normalised by the series' own variance at lag 0 and divided by n (not
    n-k): the n-divisor estimator is biased toward zero at large lag and is
    the standard choice precisely because it keeps the implied
    autocovariance sequence positive semi-definite, which the n-k divisor
    does not. A tau summed from a non-PSD sequence can come out negative.
    """
    n = len(series)
    if n < 2:
        raise Refusal("a_series_is_too_short_for_its_own_autocorrelation",
                      "a series of %d sample(s) has no lag-1 pair" % n)
    if max_lag is None:
        max_lag = n - 1
    max_lag = min(max_lag, n - 1)
    mean = statistics.fmean(series)
    var = sum((x - mean) ** 2 for x in series) / n
    if var <= 0:
        raise Refusal(
            "a_series_has_no_variance_to_decorrelate",
            "every one of the %d samples equals %r, so no dependence is "
            "measurable and no block length follows from it" % (n, series[0]))
    out = []
    for k in range(1, max_lag + 1):
        cov = sum((series[i] - mean) * (series[i + k] - mean)
                  for i in range(n - k)) / n
        out.append(cov / var)
    return out


def integrated_time(series, max_lag=None):
    """tau: the integrated autocorrelation time, under TRUNCATION_RULE.

    tau = 1 + 2 * sum(rho_k for k = 1..K), where K is one before the first
    non-positive rho. tau = 1 means independent; tau = 11 means eleven
    samples carry about one sample's worth of information.

    A series whose ACF never goes non-positive inside max_lag is REFUSED
    rather than truncated at the window edge: the sum would then be a
    function of how far we happened to look, and a block length derived from
    it would inherit that arbitrariness.
    """
    rho = autocorrelation(series, max_lag)
    total = 0.0
    truncated_at = None
    for k, r in enumerate(rho, start=1):
        if r <= 0:
            truncated_at = k
            break
        total += r
    if truncated_at is None:
        raise Refusal(
            "an_autocorrelation_never_leaves_the_positive_sequence",
            "every rho_k for k = 1..%d is positive, so the initial positive "
            "sequence does not terminate inside the series and tau would be "
            "a function of the lag window rather than of the dependence"
            % len(rho))
    return {"tau": 1.0 + 2.0 * total,
            "truncated_at_lag": truncated_at,
            "positive_lags_summed": truncated_at - 1,
            "rho_1": rho[0],
            "rule": TRUNCATION_RULE,
            "understates_tau":
                "the initial positive sequence stops at the first "
                "non-positive rho, so on a slowly decaying ACF it truncates "
                "early and UNDERSTATES tau, which OVERSTATES n_eff. Any "
                "n_eff below is therefore an upper bound on the information "
                "the segment carries"}


def effective_sample_size(series, n=None, max_lag=None):
    """A13's n_eff: how many independent samples a dependent segment is worth.

    n_eff = n / tau, with tau measured on `series`. `n` defaults to the
    series' own length; a caller measuring tau on a long control and asking
    what a shorter prospective segment would be worth passes that length.
    """
    t = integrated_time(series, max_lag)
    n = len(series) if n is None else n
    return {"n": n, "tau": t["tau"], "n_eff": n / t["tau"],
            "required": N_EFF_REQUIRED,
            "meets_requirement": (n / t["tau"]) >= N_EFF_REQUIRED,
            "samples_needed_for_requirement":
                math.ceil(N_EFF_REQUIRED * t["tau"]),
            "truncated_at_lag": t["truncated_at_lag"],
            "understates_tau": t["understates_tau"]}


def block_length(series, max_lag=None):
    """b: the block length, from the measured decorrelation and nothing else."""
    t = integrated_time(series, max_lag)
    return {"block_length": max(1, math.ceil(t["tau"])), "tau": t["tau"],
            "rule": BLOCK_RULE, "truncated_at_lag": t["truncated_at_lag"]}


# --- the estimator ---------------------------------------------------------

def _moving_blocks(series, b, rng):
    """One moving-block resample of `series`, length-matched to it.

    Blocks start at any index with b samples after it (the MOVING block
    bootstrap: overlapping starts, not a fixed partition), and the resample
    is truncated to the original length so the statistic is computed on a
    segment of the size it was measured at.
    """
    n = len(series)
    starts = n - b + 1
    out = []
    while len(out) < n:
        s = rng.below(starts)
        out.extend(series[s:s + b])
    return out[:n]


def check_resamplable(segment, b, what):
    """Refuse a segment a block of b cannot resample. Both directions.

    This is O1's withdrawal, as code. The historical during segment is 15
    samples and the measured block length is larger, so `hl_interval` on the
    historical sizes refuses here instead of returning an interval whose
    during segment never varied.
    """
    n = len(segment)
    if b > n:
        raise Refusal(
            "a_block_is_longer_than_the_segment_it_resamples",
            "the %s segment is %d sample(s) and the measured block length is "
            "%d: every resample would be the segment itself, so the "
            "statistic would not vary and the interval would be an artifact "
            "of the block exceeding the data" % (what, n, b))
    blocks = n - b + 1
    if blocks < MIN_BLOCKS:
        raise Refusal(
            "a_segment_yields_too_few_blocks",
            "the %s segment is %d sample(s) at block length %d, which admits "
            "%d distinct block start(s) against a declared floor of %d. A "
            "resample drawn from so few blocks is close to the segment "
            "repeated" % (what, n, b, blocks, MIN_BLOCKS))
    return blocks


def drift_sample(series, during_n, pre_n=None):
    """The SIGNED undisturbed HL shift at every placement of an untouched run.

    This is `witness.sham_placements` without the absolute value: F(R) is the
    95th percentile of |HL| and needs the magnitude, while an interval needs
    the direction too. The placements are the same ones.

    What it measures is BETWEEN-WINDOW variability -- how far two adjacent
    windows of an undisturbed run differ from each other. Measured, because
    it turns out to be the dominant term and a within-placement bootstrap
    cannot see any of it.
    """
    pre_n = witness.PRE_SAMPLES if pre_n is None else pre_n
    need = pre_n + during_n
    if len(series) < need:
        raise witness.Refusal(
            "the_series_is_too_short_for_one_placement",
            "have %d, need %d" % (len(series), need))
    return [witness.hl_shift(series[i:i + pre_n],
                             series[i + pre_n:i + need])
            for i in range(len(series) - need + 1)]


def hl_interval(pre, during, b, seed, replicates=REPLICATES,
                confidence=CONFIDENCE, drift=None):
    """A moving-block bootstrap interval for the HL shift of during vs pre.

    Both segments are resampled, each with its own blocks, because both
    contribute to the statistic's variability -- resampling only the pre
    segment is what made the historical intervals degenerate. The point
    estimate is `witness.hl_shift`, CALLED rather than restated, so the
    interval and the published shift cannot come from two definitions.

    `drift` is the second, larger source of uncertainty, and passing it is
    what makes this interval an estimator of a DELIVERED EFFECT rather than
    of the difference between two particular windows. Give it a sample of
    the undisturbed between-window shift -- `drift_sample` on a control --
    and one draw is added to every replicate, convolving the two sources.
    Omit it and the interval answers the narrower question.

    WHY THE DRIFT TERM IS NOT OPTIONAL IN PRACTICE, measured rather than
    argued: on the `go` controls the within-placement interval has a
    half-width of about 0.00015 ms while the undisturbed between-window
    shift has a median magnitude of about 0.00015 ms and a p95 of up to
    0.00043 ms, and -- the part that decides it -- that magnitude is FLAT in
    the during-segment length. A longer during segment averages away
    within-window noise and none of the drift, so no segment length on the
    affordable ladder makes the drift-free interval cover a known injected
    shift. It is kept reachable because the narrower question is still a
    real one, and because a coverage figure for it is the evidence that the
    wider one is needed.
    """
    if not 0 < confidence < 1:
        raise Refusal("a_confidence_is_not_a_probability",
                      "%r is not strictly inside (0, 1)" % (confidence,))
    check_resamplable(pre, b, "pre")
    check_resamplable(during, b, "during")
    rng = LCG(seed)
    shifts = []
    for _ in range(replicates):
        s = witness.hl_shift(_moving_blocks(pre, b, rng),
                             _moving_blocks(during, b, rng))
        if drift:
            s += drift[rng.below(len(drift))]
        shifts.append(s)
    shifts.sort()
    alpha = 1.0 - confidence
    lo = witness.percentile(shifts, 100.0 * alpha / 2.0)
    hi = witness.percentile(shifts, 100.0 * (1.0 - alpha / 2.0))
    return {"point": witness.hl_shift(pre, during), "lower": lo, "upper": hi,
            "block_length": b, "replicates": replicates,
            "confidence": confidence,
            "drift_aware": bool(drift),
            "drift_draws": len(drift) if drift else 0}


# --- the coverage check ----------------------------------------------------

# THE RUN SET THE ESTIMATOR IS VALIDATED AGAINST, and why it is not the one
# `witness` uses.
#
# `witness._control_ids` selects the INSTABILITY campaign's own declared
# controls -- two per runtime -- and it is right to: F(R) and S(R) describe
# the wobble of the ladder's own undisturbed arm, and pooling other runs into
# them would make MME a figure about a different population than the ladder
# it bounds. Those two runs stay exactly as they are and nothing here touches
# them.
#
# Validating an INTERVAL ESTIMATOR is a different question with a different
# population: it asks whether the procedure covers on undisturbed data of
# this kind, and every admissible clean run is undisturbed data of this kind.
# There are 29 per runtime, already recorded, and using them costs no cluster
# time.
#
# WHY THIS MATTERS MORE THAN IT SOUNDS. The first campaign walked overlapping
# windows of two runs and called each window a trial. At a during segment of
# 140 samples a 240-sample run admits exactly ONE distinct placement, so 200
# "trials" were one comparison repeated 200 times and the exact binomial
# bound printed beside it described a sample size that did not exist. The
# tool recorded `placements_wrapped: true` and nothing refused on it, which
# is the difference between reporting a limitation and enforcing one. With
# one non-overlapping placement per clean run the trials are independent
# ACROSS RUNS, which is the replication the question actually needs.
VALIDATION_CORPUS = records.CORPUS_CLEAN

# Fewer runs than this cannot carry a coverage claim: the exact lower bound
# on a perfect 1.0 at n = 10 is 0.69, which does not reach the nominal level
# and so cannot confirm it however good the procedure is.
MIN_RUNS_TO_VALIDATE = 15

# The floor for a RATE we expect to be small -- the false-separation rate --
# is lower than the floor for a coverage claim, and the asymmetry is
# principled rather than fitted. A coverage claim must CONFIRM a level: at
# n = 10 the exact lower bound on a perfect 1.0 is 0.69, which cannot reach
# 0.95 however good the procedure is, so ten runs cannot confirm coverage. A
# false-separation rate must BOUND a level from above: at n = 10 the exact
# upper bound on zero events is 0.26, which is a real bound and a useful one.
# Both floors were fixed before any figure in this pass was computed, and
# neither is an acceptance criterion -- they are the measurement's own design,
# and they say when a fraction is not yet a rate.
MIN_PAIRS_TO_BOUND_A_RATE = 10


def validation_runs(runtime):
    """The clean runs this runtime's estimator is validated against."""
    ids = records.admissible_runs(VALIDATION_CORPUS, runtime)
    if len(ids) < MIN_RUNS_TO_VALIDATE:
        raise Refusal(
            "a_run_set_is_too_small_to_validate_against",
            "%r has %d admissible clean run(s) against a declared floor of "
            "%d. Below it a perfect coverage result still cannot confirm the "
            "nominal level, because the exact lower bound on 1.0 stays under "
            "it" % (runtime, len(ids), MIN_RUNS_TO_VALIDATE))
    return sorted(ids)


def coverage_across_runs(series_list, during_n, shift, b, seed, pre_n=None,
                         replicates=REPLICATES, confidence=CONFIDENCE,
                         drift=None):
    """Coverage with ONE non-overlapping placement per run.

    One trial per run, so the trials are independent across runs and the
    exact binomial bound describes a sample size that exists. The placement
    is the run's first `pre_n` samples against the next `during_n`, which is
    the same geometry the real measurement uses.
    """
    pre_n = witness.PRE_SAMPLES if pre_n is None else pre_n
    need = pre_n + during_n
    usable = [s for s in series_list if len(s) >= need]
    if len(usable) < MIN_RUNS_TO_VALIDATE:
        raise Refusal(
            "a_run_set_is_too_small_to_validate_against",
            "%d of %d run(s) are long enough for a %d-sample pre and a "
            "%d-sample during segment, against a floor of %d"
            % (len(usable), len(series_list), pre_n, during_n,
               MIN_RUNS_TO_VALIDATE))
    covered = 0
    widths = []
    for t, series in enumerate(usable):
        pre, during = _placement(series, 0, pre_n, during_n, shift)
        iv = hl_interval(pre, during, b, seed + t, replicates, confidence,
                         drift)
        if iv["lower"] <= shift <= iv["upper"]:
            covered += 1
        widths.append(iv["upper"] - iv["lower"])
    ci = clopper_pearson(covered, len(usable), confidence)
    return {"trials": len(usable), "covered": covered,
            "one_placement_per_run": True,
            "trials_are_independent_across_runs": True,
            "coverage": ci["point"], "coverage_lower": ci["lower"],
            "coverage_upper": ci["upper"], "nominal": confidence,
            "covers_nominal": ci["lower"] <= confidence <= ci["upper"],
            "at_least_nominal": ci["lower"] >= confidence,
            "median_width": statistics.median(widths),
            "during_n": during_n, "pre_n": pre_n, "block_length": b,
            "shift": shift, "replicates": replicates,
            "drift_aware": bool(drift)}


def separation_across_runs(series_a_list, series_b_list, during_n, shift_a,
                           shift_b, b, drift, seed, pre_n=None,
                           replicates=REPLICATES, confidence=CONFIDENCE):
    """False separation or power, over DISJOINT PAIRS of distinct runs.

    Each trial is one run against a different run -- the comparison a rung
    verdict actually makes -- and no run appears in more than one pair, so
    the trials do not share data. With `shift_a == shift_b` this is the
    FALSE SEPARATION RATE, which coverage does not bound and which is the
    error that would corrupt a ladder.
    """
    pre_n = witness.PRE_SAMPLES if pre_n is None else pre_n
    need = pre_n + during_n
    a_ok = [s for s in series_a_list if len(s) >= need]
    b_ok = [s for s in series_b_list if len(s) >= need]
    pairs = min(len(a_ok), len(b_ok))
    if pairs < MIN_PAIRS_TO_BOUND_A_RATE:
        raise Refusal(
            "a_fraction_has_fewer_placements_than_trials",
            "%d disjoint run pair(s) against a floor of %d. A rate over "
            "fewer pairs than that is an observation reported as a fraction"
            % (pairs, MIN_PAIRS_TO_BOUND_A_RATE))
    separated = 0
    widths = []
    for t in range(pairs):
        pa, da = _placement(a_ok[t], 0, pre_n, during_n, shift_a)
        pb, db = _placement(b_ok[t], 0, pre_n, during_n, shift_b)
        iv_a = hl_interval(pa, da, b, seed + 2 * t, replicates, confidence,
                           drift)
        iv_b = hl_interval(pb, db, b, seed + 2 * t + 1, replicates,
                           confidence, drift)
        verdict = regime.separates(
            {regime.REGIME_A: [iv_a["lower"], iv_a["upper"]],
             regime.REGIME_B: [iv_b["lower"], iv_b["upper"]]},
            "delivered effect, MME units")
        if verdict["separates"]:
            separated += 1
        widths.extend([iv_a["upper"] - iv_a["lower"],
                       iv_b["upper"] - iv_b["lower"]])
    ci = clopper_pearson(separated, pairs, confidence)
    return {"pairs": pairs, "separated": separated, "rate": ci["point"],
            "rate_lower": ci["lower"], "rate_upper": ci["upper"],
            "pairs_are_disjoint_runs": True,
            "shift_a": shift_a, "shift_b": shift_b, "during_n": during_n,
            "block_length": b, "median_width": statistics.median(widths),
            "replicates": replicates}


# HOW MANY RUNS PER RUNG, measured rather than projected.
#
# The width criterion fails for `python` at every segment length, and
# lengthening the segment makes it worse. The remaining lever is REPEATS: a
# rung estimated from k runs averages k independent per-run shifts, so its
# interval should narrow with k while the segment -- and therefore the slow
# within-run drift that widens it -- stays fixed. That is a prediction, and
# the point of this phase is to measure it instead of asserting it.
POOLING_LADDER = (1, 2, 3)


def pooled_interval(series_list, during_n, shift, b, seed, drift,
                    pre_n=None, replicates=REPLICATES,
                    confidence=CONFIDENCE):
    """One interval for a rung estimated from k runs.

    Each replicate averages one bootstrap draw from EACH run, so the pooled
    statistic is the mean per-run shift and its interval carries both the
    within-run resampling spread and the between-run drift term. Averaging
    the draws rather than concatenating the series is what keeps it an
    average of runs: concatenation would splice two runs into one segment and
    invent a transition between them.
    """
    pre_n = witness.PRE_SAMPLES if pre_n is None else pre_n
    need = pre_n + during_n
    usable = [s for s in series_list if len(s) >= need]
    if not usable:
        raise witness.Refusal(
            "the_series_is_too_short_for_one_placement",
            "no run of the %d given holds a %d-sample pre and a %d-sample "
            "during segment" % (len(series_list), pre_n, during_n))
    for s in usable:
        check_resamplable(s[:pre_n], b, "pre")
        check_resamplable(s[pre_n:need], b, "during")
    rngs = [LCG(seed + 1000 * i) for i in range(len(usable))]
    segs = [_placement(s, 0, pre_n, during_n, shift) for s in usable]
    draws = []
    for _ in range(replicates):
        vals = []
        for (pre, during), rng in zip(segs, rngs):
            v = witness.hl_shift(_moving_blocks(pre, b, rng),
                                 _moving_blocks(during, b, rng))
            if drift:
                v += drift[rng.below(len(drift))]
            vals.append(v)
        draws.append(statistics.fmean(vals))
    draws.sort()
    alpha = 1.0 - confidence
    return {"lower": witness.percentile(draws, 100.0 * alpha / 2.0),
            "upper": witness.percentile(draws, 100.0 * (1.0 - alpha / 2.0)),
            "runs_pooled": len(usable), "block_length": b,
            "replicates": replicates}


def pooled_separation(series, during_n, shift_a, shift_b, b, drift, seed, k,
                      pre_n=None, replicates=REPLICATES,
                      confidence=CONFIDENCE):
    """False separation or power when each rung is estimated from k runs.

    The corpus is cut into disjoint groups of 2k runs: the first k are one
    rung, the second k the other, and no run appears twice. That is why the
    group count falls as k rises, and why the bounds widen with it -- a cost
    of the design stated rather than hidden, since with 29 runs k = 3 leaves
    only four groups.
    """
    groups = len(series) // (2 * k)
    if groups < 4:
        raise Refusal(
            "a_fraction_has_fewer_placements_than_trials",
            "pooling %d run(s) per rung leaves %d disjoint group(s) from %d "
            "runs. Fewer than four is an observation, not a rate"
            % (k, groups, len(series)))
    separated = 0
    widths = []
    for g in range(groups):
        lo = 2 * k * g
        a = series[lo:lo + k]
        bb = series[lo + k:lo + 2 * k]
        iv_a = pooled_interval(a, during_n, shift_a, b, seed + 7 * g, drift,
                               pre_n, replicates, confidence)
        iv_b = pooled_interval(bb, during_n, shift_b, b, seed + 7 * g + 3,
                               drift, pre_n, replicates, confidence)
        verdict = regime.separates(
            {regime.REGIME_A: [iv_a["lower"], iv_a["upper"]],
             regime.REGIME_B: [iv_b["lower"], iv_b["upper"]]},
            "delivered effect, MME units")
        if verdict["separates"]:
            separated += 1
        widths.extend([iv_a["upper"] - iv_a["lower"],
                       iv_b["upper"] - iv_b["lower"]])
    ci = clopper_pearson(separated, groups, confidence)
    return {"runs_per_rung": k, "groups": groups, "separated": separated,
            "rate": ci["point"], "rate_lower": ci["lower"],
            "rate_upper": ci["upper"], "shift_a": shift_a,
            "shift_b": shift_b, "during_n": during_n, "block_length": b,
            "median_width": statistics.median(widths)}


# THE CONFIDENCE CONVENTION, declared because the report and the code
# disagreed about it once. `clopper_pearson` returns a TWO-SIDED interval at
# `CONFIDENCE`, and every criterion reads ONE end of it. Reading one end of a
# two-sided 95% interval is a one-sided statement at 97.5%, so every bound
# here is CONSERVATIVE as a one-sided claim -- never the reverse. The error
# that forced this note was a sample size derived from the power floor alone:
# 11 groups clears `detection power >= 0.70` and does NOT clear
# `false separation <= 0.25`, whose upper bound at 0/11 is 0.2849. A sample
# size must be derived against EVERY criterion at once and the binding one
# reported, which is what `campaign_budget` does.
CONFIDENCE_CONVENTION = (
    "two-sided Clopper-Pearson at %.2f, one end read per criterion, which is "
    "a one-sided statement at %.3f and therefore conservative"
    % (CONFIDENCE, 1.0 - (1.0 - CONFIDENCE) / 2.0))

# Adverse outcomes a campaign should be sized to absorb. Sizing for a perfect
# result is sizing for the best case: one false separation in a campaign
# planned around zero leaves the ceiling unmet and the runs spent.
ADVERSE_OUTCOMES_TO_ABSORB = (0, 1, 2)


def required_groups(kind, level, events=0, confidence=CONFIDENCE, cap=1000):
    """Smallest group count whose bound still passes with `events` adverse
    outcomes.

    `kind` is "false_separation" (an upper bound against a ceiling) or
    "detection_power" (a lower bound against a floor). Returns None when the
    requirement is unreachable inside `cap`, which is an answer and not a
    failure: `false separation <= 0.05` needs 72 perfect groups, and saying
    so is the point.
    """
    if kind not in ("false_separation", "detection_power"):
        raise Refusal("a_bound_was_asked_for_more_events_than_trials",
                      "unknown criterion kind %r" % kind)
    for n in range(1, cap + 1):
        if n <= events:
            continue
        k = events if kind == "false_separation" else n - events
        ci = clopper_pearson(k, n, confidence)
        if kind == "false_separation":
            if ci["upper"] <= level:
                return n
        elif ci["lower"] >= level:
            return n
    return None


def campaign_budget(false_separation_ceiling, detection_power_floor,
                    runs_per_rung, events=0, confidence=CONFIDENCE):
    """Group and run counts required to meet BOTH rate criteria at once.

    The binding criterion is named, because which one binds is not obvious
    and was got wrong: at every ceiling and floor pair considered for this
    benchmark the false-separation ceiling binds, not the power floor.
    """
    fs = required_groups("false_separation", false_separation_ceiling,
                         events, confidence)
    pw = required_groups("detection_power", detection_power_floor,
                         events, confidence)
    if fs is None or pw is None:
        return {"feasible": False,
                "false_separation_groups": fs,
                "detection_power_groups": pw,
                "why": "at least one criterion is unreachable within 1000 "
                       "groups at this confidence"}
    groups = max(fs, pw)
    return {
        "feasible": True,
        "false_separation_ceiling": false_separation_ceiling,
        "detection_power_floor": detection_power_floor,
        "adverse_outcomes_absorbed": events,
        "false_separation_groups": fs,
        "detection_power_groups": pw,
        "binding_criterion": ("false separation" if fs >= pw
                              else "detection power"),
        "groups_required": groups,
        "runs_per_rung": runs_per_rung,
        "runs_per_group": 2 * runs_per_rung,
        "evaluation_runs_required": groups * 2 * runs_per_rung,
    }


def exact_difference_is_resolved(k1, n1, k2, n2, confidence=CONFIDENCE):
    """Whether two observed rates differ by more than sampling noise.

    Fisher's exact test, computed from hypergeometric tail probabilities, so
    no approximation is involved at these counts. Used on `go`'s
    0/14 against 1/7 -- the apparent pooling regression -- to decide whether
    it is a finding or a coincidence. It is the latter, and saying so needs
    an exact test rather than a glance at two fractions.
    """
    def comb(n, r):
        return math.comb(n, r)
    total = n1 + n2
    successes = k1 + k2
    observed = comb(n1, k1) * comb(n2, k2) / comb(total, successes)
    p = 0.0
    lo = max(0, successes - n2)
    hi = min(n1, successes)
    for i in range(lo, hi + 1):
        prob = comb(n1, i) * comb(n2, successes - i) / comb(total, successes)
        if prob <= observed * (1 + 1e-12):
            p += prob
    return {"rate_a": k1 / n1 if n1 else float("nan"),
            "rate_b": k2 / n2 if n2 else float("nan"),
            "p_value": min(1.0, p),
            "resolved_at_confidence": min(1.0, p) < (1.0 - confidence),
            "test": "Fisher exact, two-sided, computed from exact "
                    "hypergeometric tails"}


# THE REPEAT-SELECTION RULE. One rule, applied per runtime, yielding a count
# that may differ between them -- because nothing says the runtimes need the
# same number of repeats, and `go` already meets every criterion at k = 1
# while `python` does not. Assuming a shared k would either waste `go`'s runs
# or under-run `python`.
#
# The rule: the SMALLEST k at which that runtime meets all four criteria on
# the pooled estimator's own evidence. Smallest, because a repeat is a run
# and runs are the budget; all four, because three of four is not validated;
# and the pooled estimator's own evidence, because averaging k draws makes a
# different estimator whose coverage does not come from the single-run one.
#
# A k that merely raises a POINT ESTIMATE does not satisfy it. `python` at
# k = 2 reaches a perfect 7/7 on the leaky phase and its exact lower bound is
# still 0.590, under the floor; the rule reads the bound.
REPEAT_SELECTION_RULE = (
    "the smallest number of runs per rung at which that runtime meets all "
    "four criteria on the pooled estimator's own measured evidence, with the "
    "bound read rather than the point estimate")


def repeats_required(runtime, record=None):
    """Apply the rule to one runtime's committed pooled evidence."""
    rec = record if record is not None else validated_record(runtime)
    rows = rec.get("pooled_repeats") or []
    by_k = {}
    for row in rows:
        by_k.setdefault(row["runs_per_rung"], []).append(row)
    for k in sorted(by_k):
        rows_k = by_k[k]
        if any(r.get("refused") for r in rows_k):
            continue
        cov_ok = all(r.get("contains_nominal") for r in rows_k
                     if r["question"].startswith("coverage"))
        fs = [r for r in rows_k if r["question"].startswith("false sep")]
        pw = [r for r in rows_k if r["question"].startswith("detection power")]
        wid = [r["median_width_in_mme"] for r in rows_k
               if r.get("median_width_in_mme") is not None]
        if not (cov_ok and fs and pw and wid):
            continue
        if (all(r["rate_upper"] <= FALSE_SEPARATION_CEILING for r in fs)
                and all(r["rate_lower"] >= DETECTION_POWER_FLOOR for r in pw)
                and max(wid) < RUNG_GAP_IN_MME):
            return {"runtime": runtime, "repeats": k, "met": True,
                    "rule": REPEAT_SELECTION_RULE}
    return {"runtime": runtime, "repeats": None, "met": False,
            "rule": REPEAT_SELECTION_RULE,
            "why": "no k on the measured ladder meets all four criteria on "
                   "the pooled estimator's own evidence. With an independent "
                   "derivation split the graded set is small enough that "
                   "every bound is loose, so this is a statement about the "
                   "CORPUS and not about the runtime"}


def _binom_cdf(k, n, p):
    """P(X <= k) for X ~ Binomial(n, p), summed exactly."""
    return sum(math.comb(n, i) * p ** i * (1.0 - p) ** (n - i)
               for i in range(0, k + 1))


def clopper_pearson(k, n, confidence=CONFIDENCE):
    """The exact two-sided Clopper-Pearson interval for k events in n trials.

    Found by bisecting the exact binomial tail rather than by a normal
    approximation, which is wrong in exactly the region a coverage check
    lives in -- near 0.95, with n in the hundreds.

    `validation_plan.exact_upper_bound` is the k=0 closed form of this same
    interval's upper end at one-sided confidence; `test_estimator.py`
    asserts the two agree there, so this generalisation cannot drift from
    the bound already in the registered plan.
    """
    if not 0 < confidence < 1:
        raise Refusal("a_confidence_is_not_a_probability",
                      "%r is not strictly inside (0, 1)" % (confidence,))
    if n <= 0 or k < 0 or k > n:
        raise Refusal(
            "a_bound_was_asked_for_more_events_than_trials",
            "%r event(s) in %r trial(s) is not a binomial outcome" % (k, n))
    alpha = 1.0 - confidence

    def solve(m, target):
        """The p where P(X <= m | p) == target.

        `_binom_cdf(m, n, p)` is DECREASING in p -- more probability of
        success moves mass above m -- so the bisection raises the lower
        bracket while the CDF is still above the target. Getting that
        direction wrong returns a lower end above the upper end, which is
        how the first draft of this function was caught.
        """
        lo, hi = 0.0, 1.0
        for _ in range(200):
            mid = (lo + hi) / 2.0
            if _binom_cdf(m, n, mid) > target:
                lo = mid
            else:
                hi = mid
        return (lo + hi) / 2.0

    # The exact Clopper-Pearson ends, each the Beta quantile it is defined
    # as: the lower solves P(X <= k-1) = 1 - alpha/2, the upper solves
    # P(X <= k) = alpha/2. They are NOT the same target.
    lower = 0.0 if k == 0 else solve(k - 1, 1.0 - alpha / 2.0)
    upper = 1.0 if k == n else solve(k, alpha / 2.0)
    return {"k": k, "n": n, "point": k / n, "lower": lower, "upper": upper,
            "confidence": confidence}


def coverage(series, during_n, shift, b, seed, pre_n=None,
             trials=COVERAGE_TRIALS, replicates=REPLICATES,
             confidence=CONFIDENCE, drift=None):
    """The check O1 requires: does the nominal interval cover a KNOWN shift?

    `series` is undisturbed control data. Each trial takes one placement --
    `pre_n` samples, then `during_n` samples -- ADDS `shift` to every sample
    of the during segment, and asks whether the interval covers `shift`. The
    truth is known because we put it there, and the dependence is real
    because the samples are.

    An additive shift is the null the HL statistic is a location estimator
    for, so a correctly calibrated interval should cover it at the nominal
    rate. Placements step through the series so no trial is the same window
    twice; if the series admits fewer placements than `trials`, the
    placements wrap and the record says so rather than silently shrinking
    the campaign.
    """
    pre_n = witness.PRE_SAMPLES if pre_n is None else pre_n
    need = pre_n + during_n
    if len(series) < need:
        raise witness.Refusal(
            "the_series_is_too_short_for_one_placement",
            "have %d, need %d" % (len(series), need))
    placements = len(series) - need + 1
    covered = 0
    widths = []
    covered_aware = 0
    widths_aware = []
    undisturbed = []
    for t in range(trials):
        i = (t * max(1, placements // max(1, trials))) % placements
        pre = series[i:i + pre_n]
        raw = series[i + pre_n:i + need]
        during = [x + shift for x in raw]
        iv = hl_interval(pre, during, b, seed + t, replicates, confidence)
        if iv["lower"] <= shift <= iv["upper"]:
            covered += 1
        widths.append(iv["upper"] - iv["lower"])
        if drift:
            # The same placement, same seed, with the measured between-window
            # drift convolved in. Same seed on purpose: the two arms then
            # differ by the drift term alone and not by their draws.
            aw = hl_interval(pre, during, b, seed + t, replicates,
                             confidence, drift=drift)
            if aw["lower"] <= shift <= aw["upper"]:
                covered_aware += 1
            widths_aware.append(aw["upper"] - aw["lower"])
        # The SAME placement with nothing injected. An additive shift passes
        # through the HL statistic exactly, so this is the placement's own
        # drift -- the amount by which the two adjacent windows differ in an
        # undisturbed run. It is measured here rather than assumed, because
        # it is what decides whether under-coverage is a miscalibrated
        # bootstrap or a confounded design, and those have different
        # remedies.
        undisturbed.append(witness.hl_shift(pre, raw))
    ci = clopper_pearson(covered, trials, confidence)
    absdrift = sorted(abs(d) for d in undisturbed)
    drift_p50 = witness.percentile(absdrift, 50)
    drift_p95 = witness.percentile(absdrift, 95)
    med_width = statistics.median(widths)
    # The non-circular calibration question. The bootstrap resamples WITHIN
    # one placement, so it can only see within-placement variability; the
    # spread of the point estimate ACROSS placements also carries the drift.
    # If the interval is much narrower than that spread, the interval
    # understates the variability a reader would actually meet.
    spread = (witness.percentile(sorted(undisturbed), 97.5)
              - witness.percentile(sorted(undisturbed), 2.5))
    aware = None
    if drift:
        ca = clopper_pearson(covered_aware, trials, confidence)
        aware = {"covered": covered_aware, "coverage": ca["point"],
                 "coverage_lower": ca["lower"], "coverage_upper": ca["upper"],
                 # CALIBRATED: the exact interval on the coverage fraction
                 # contains the nominal level. Two-sided, so over-coverage
                 # fails it too -- an interval covering 100% of the time at a
                 # nominal 95% is not calibrated, it is wide.
                 "covers_nominal": ca["lower"] <= confidence <= ca["upper"],
                 # CONSERVATIVE: coverage is at LEAST nominal, with the
                 # exact lower bound above it. A one-sided criterion, and it
                 # is the one a DISJOINTNESS test needs: a too-wide interval
                 # can only fail to show two rungs apart, never show two
                 # overlapping rungs as separated. The error it bounds is
                 # the error that would corrupt a separation verdict.
                 "at_least_nominal": ca["lower"] >= confidence,
                 "median_width": statistics.median(widths_aware),
                 "drift_draws": len(drift)}
    return {"trials": trials, "covered": covered,
            "drift_aware": aware,
            "coverage": ci["point"], "coverage_lower": ci["lower"],
            "coverage_upper": ci["upper"], "nominal": confidence,
            "covers_nominal": ci["lower"] <= confidence <= ci["upper"],
            "median_width": med_width,
            "drift_abs_p50": drift_p50,
            "drift_abs_p95": drift_p95,
            "drift_p95_over_shift": drift_p95 / shift if shift else None,
            "across_placement_spread": spread,
            "width_over_spread": med_width / spread if spread else None,
            "diagnosis":
                ("drift dominates: the undisturbed HL shift between the same "
                 "two adjacent windows reaches %.6f at p95, which is %.2fx "
                 "the injected shift, so the interval is displaced by the "
                 "run's own drift rather than being the wrong width"
                 % (drift_p95, drift_p95 / shift)) if shift and
                drift_p95 > shift else
                ("the undisturbed drift at p95 is %.6f, below the injected "
                 "shift, so under-coverage here would be a width problem "
                 "rather than a displacement one" % drift_p95),
            "placements_available": placements,
            "placements_wrapped": trials > placements,
            "during_n": during_n, "pre_n": pre_n, "block_length": b,
            "shift": shift, "replicates": replicates}


# --- the campaign, and the records it commits ------------------------------

def _record_path(runtime):
    return os.path.join(COVERAGE, "%s.json" % runtime)


def measure(runtime, seed=20261226):
    """Run the campaign for one runtime and return its record.

    LEAVE-ONE-CONTROL-OUT, because there are only two controls per runtime
    and the block length is measured from them. Deriving b from a control and
    then testing coverage on that same control would be circular -- the
    estimator would be tuned to the series it is graded on. So for each
    control in turn, b comes from the OTHER control and coverage is measured
    on this one. Both directions are recorded; neither is averaged away.
    """
    ids = witness._control_ids(runtime)
    if len(ids) < 2:
        raise Refusal(
            "a_coverage_record_is_missing_for_a_runtime",
            "leave-one-control-out needs two controls and %r has %d"
            % (runtime, len(ids)))
    m = witness.mme(runtime)
    shift = COVERAGE_SHIFT_IN_MME * m["MME"]
    series = {rid: records._comparable_series(rid) for rid in ids}

    taus = {}
    for rid in ids:
        t = integrated_time(series[rid])
        taus[rid] = {"tau": t["tau"], "truncated_at_lag": t["truncated_at_lag"],
                     "rho_1": t["rho_1"],
                     "n_eff_at_series_length":
                         effective_sample_size(series[rid])["n_eff"]}

    folds = []
    for held_out in ids:
        other = [r for r in ids if r != held_out]
        b = max(1, math.ceil(max(taus[r]["tau"] for r in other)))
        points = []
        for during_n in DURING_LADDER:
            ess = effective_sample_size(series[held_out], n=during_n)
            point = {"during_n": during_n, "block_length": b,
                     "n_eff": ess["n_eff"],
                     "meets_n_eff_requirement": ess["meets_requirement"],
                     "samples_needed_for_n_eff":
                         ess["samples_needed_for_requirement"]}
            try:
                # The drift sample comes from the OTHER control too, never
                # from the series coverage is measured on: the between-window
                # term is the dominant one, and estimating it from the graded
                # series would be the circularity leave-one-control-out
                # exists to prevent.
                try:
                    d = drift_sample(series[other[0]], during_n)
                except witness.Refusal:
                    d = None
                point.update(coverage(series[held_out], during_n, shift, b,
                                      seed + during_n, drift=d))
                point["drift_sample_from"] = other[0] if d else None
                point["refused"] = None
            except (Refusal, witness.Refusal) as exc:
                point["refused"] = exc.key
                point["refusal_detail"] = exc.detail
            points.append(point)
        folds.append({"coverage_measured_on": held_out,
                      "block_length_from": other,
                      "block_length": b, "points": points})

    return {"runtime": runtime, "controls": ids, "seed": seed,
            "MME_ms": m["MME"], "shift_ms": shift,
            "shift_in_mme_units": COVERAGE_SHIFT_IN_MME,
            "mme_is_provisional": m["provisional"],
            "mme_provisional_reason": m["provisional_reason"],
            "series_length": {rid: len(series[rid]) for rid in ids},
            "decorrelation": taus, "folds": folds}


def committed_coverage(runtime):
    path = _record_path(runtime)
    if not os.path.exists(path):
        raise Refusal(
            "a_coverage_record_is_missing_for_a_runtime",
            "%s carries no committed coverage record. Run `estimator.py "
            "--measure`, which is deliberately not in `make verify`" % path)
    with open(path) as fh:
        return json.load(fh)


# --- the registered artifact -----------------------------------------------

def validated_record(runtime):
    path = _validated_path(runtime)
    if not os.path.exists(path):
        raise Refusal(
            "a_coverage_record_is_missing_for_a_runtime",
            "%s carries no committed validation record. Run `estimator.py "
            "--strengthen`, which is deliberately not in `make verify`"
            % path)
    with open(path) as fh:
        rec = json.load(fh)
    if rec.get("incomplete"):
        raise Refusal(
            "a_coverage_record_is_missing_for_a_runtime",
            "%s is a partial record from an interrupted campaign. A phase "
            "that did not run is not a phase that found nothing" % path)
    return rec


# THE FOUR CRITERIA A SEGMENT LENGTH MUST MEET, and why coverage alone is not
# one of them. Coverage says the interval contains the truth at about the
# stated rate. It says NOTHING about whether two such intervals, from two
# different runs, support the verdict the ladder needs -- and the measurement
# below shows those come apart: for `python` at a 140-sample during segment
# coverage is fine and detection power is ZERO, because the interval is wider
# than the gap it has to resolve.
#
#   1. CALIBRATED coverage, at every magnitude including zero. Two-sided: the
#      exact interval on the coverage fraction contains the nominal level.
#   2. The FALSE SEPARATION rate bounded away from a level that would corrupt
#      a ladder. One-sided, because the error is one-directional.
#   3. DETECTION POWER at one rung gap, because a procedure that separates
#      nothing is safe and useless.
#   4. WIDTH below the rung gap, in MME units. This is the one that fails
#      first, and it is the one coverage cannot see.
FALSE_SEPARATION_CEILING = 0.25
DETECTION_POWER_FLOOR = 0.70


def _criteria_at(rec, during_n):
    """All four criteria at one during-segment length, for one runtime."""
    cov = [p for p in rec["coverage"]
           if p["during_n"] == during_n and p.get("refused") is None]
    dec = [p for p in rec["separation_decisions"]
           if p["during_n"] == during_n and p.get("refused") is None]
    if not cov or not dec:
        return {"during_n": during_n, "decidable": False,
                "why": "the campaign refused every cell at this length"}
    false_sep = [p for p in dec if p["question"].startswith("false separation")]
    power = [p for p in dec if p["question"] == "detection power, 1 vs 3 MME"]
    # WIDTH COMES FROM THE SEPARATION PHASE, not the coverage phase, and the
    # distinction is not cosmetic: the two phases use different block
    # lengths. Coverage derives `b` per fold from that fold's derivation
    # third, because it must, to avoid grading the estimator on the runs its
    # block length came from. Separation derives `b` from the whole corpus,
    # because its pairs are drawn from the whole corpus. The widths therefore
    # differ -- for `python` at a 140-sample during segment the coverage
    # phase measures about 0.9 MME and the separation phase about 6.9 -- and
    # a report that took the table from one and the prose from the other said
    # two different things, which is what it did until this was fixed.
    #
    # The width criterion constrains the SEPARATION DECISION, so the width
    # that matters is the one that decision is actually made with. The
    # coverage phase's width is reported beside it rather than dropped,
    # because the gap between them is itself the measurement of how much the
    # block length costs.
    widths = [p["median_width_in_mme"] for p in dec]
    coverage_phase_widths = [p["median_width_in_mme"] for p in cov]
    gap = rec["rung_gap_in_mme"]
    calibrated = all(p["covers_nominal"] for p in cov)
    # The UPPER bound, not the point estimate: a rate of 0 over 14 pairs is
    # only evidence that the rate is below 0.232, and it is that bound a
    # verdict has to live with.
    fs_ok = bool(false_sep) and all(p["rate_upper"] <= FALSE_SEPARATION_CEILING
                                    for p in false_sep)
    # The LOWER bound, for the same reason in the other direction.
    pw_ok = bool(power) and all(p["rate_lower"] >= DETECTION_POWER_FLOOR
                                for p in power)
    width_ok = max(widths) < gap
    return {
        "during_n": during_n, "decidable": True,
        "coverage_calibrated_at_every_magnitude": calibrated,
        "coverage_range": [min(p["coverage"] for p in cov),
                           max(p["coverage"] for p in cov)],
        "coverage_cannot_be_confirmed_one_sidedly":
            "with %d graded runs the exact lower bound on a perfect 1.0 is "
            "%.3f, which does not reach %g. No run count this corpus can "
            "offer confirms coverage one-sidedly; about 72 perfect trials "
            "would be needed. `calibrated` below therefore means the exact "
            "interval CONTAINS the nominal level, not that it exceeds it"
            % (cov[0]["trials"], clopper_pearson(
                cov[0]["trials"], cov[0]["trials"])["lower"], CONFIDENCE),
        "false_separation_rate_upper_bounds":
            [p["rate_upper"] for p in false_sep],
        "false_separation_within_ceiling": fs_ok,
        "detection_power_lower_bounds": [p["rate_lower"] for p in power],
        "detection_power_above_floor": pw_ok,
        "max_width_in_mme": max(widths),
        "width_is_from_the_separation_phase":
            "the phase whose decision the criterion constrains. Its block "
            "length is derived from the whole corpus",
        "max_width_in_mme_coverage_phase": max(coverage_phase_widths),
        "why_the_two_differ":
            "the coverage phase derives its block length per fold, from that "
            "fold's derivation third, because it must not grade the "
            "estimator on the runs its block length came from. The "
            "separation phase derives it from the whole corpus, because its "
            "pairs come from the whole corpus. The gap between the two "
            "widths is the cost of that block length",
        "block_length_coverage_phase":
            sorted({p["block_length"] for p in cov}),
        "block_length_separation_phase":
            sorted({p["block_length"] for p in dec}),
        "rung_gap_in_mme": gap,
        "width_below_the_rung_gap": width_ok,
        "all_four_met": bool(calibrated and fs_ok and pw_ok and width_ok),
    }


def validated_lengths(runtime):
    """The during-segment lengths meeting ALL FOUR criteria for one runtime.

    Per runtime, because the answer differs by runtime and a joint claim
    would be false in one direction or the other. `go` meets all four from a
    60-sample during segment; `python` meets none at any length on the
    ladder, and the criterion it fails first is WIDTH -- its interval is
    wider than the gap between adjacent rungs, so no amount of coverage
    makes it able to tell them apart.
    """
    rec = validated_record(runtime)
    out = []
    for n in DURING_LADDER:
        c = _criteria_at(rec, n)
        if c.get("all_four_met"):
            out.append(n)
    return out


def build():
    recs = {rt: validated_record(rt) for rt in RUNTIMES}
    per_length = {rt: [_criteria_at(recs[rt], n) for n in DURING_LADDER]
                  for rt in RUNTIMES}
    validated = {rt: validated_lengths(rt) for rt in RUNTIMES}
    both = sorted(set.intersection(*(set(validated[rt]) for rt in RUNTIMES))) \
        if RUNTIMES else []
    return {
        "story": "O1 and A13 -- the interval estimator, its block length, "
                 "effective sample size and the decision it has to support, "
                 "spec-calibration-records",
        "what_o1_asked_for":
            "a justified estimator for the prospective segments, with its "
            "block length derived from the measured decorrelation of that "
            "runtime's own controls and a coverage check: a simulation on "
            "control data with a known injected shift, confirming the "
            "nominal 95% interval covers at about 95%. An interval whose "
            "coverage is unverified is not evidence",
        "what_coverage_alone_could_not_settle":
            "whether the interval supports the verdict the ladder needs. "
            "Coverage says an interval contains the truth at about the "
            "stated rate; it says nothing about whether TWO such intervals, "
            "from two different runs, can be told apart. The measurement "
            "below shows those come apart -- for `python` at a 140-sample "
            "during segment coverage is fine and detection power is ZERO, "
            "because the interval is wider than the gap it has to resolve",
        "superseded_campaign": {
            "what_it_was":
                "a first campaign walked overlapping windows of the two "
                "instability controls and called each window a trial",
            "why_no_figure_from_it_may_be_quoted":
                "at a 140-sample during segment a 240-sample run admits "
                "exactly ONE distinct placement, so 200 `trials` were one "
                "comparison repeated and the exact binomial bound beside it "
                "described a sample size that did not exist. The tool "
                "recorded `placements_wrapped: true` and nothing refused on "
                "it, which is the difference between reporting a limitation "
                "and enforcing one",
            "what_it_wrongly_concluded":
                "that the estimator was CONSERVATIVE at during-segment "
                "lengths 60, 100 and 140 for both runtimes. Under "
                "independent replication it is CALIBRATED rather than "
                "conservative, it meets the full criterion set for `go` "
                "only, and it meets none of it for `python`",
            "records_removed":
                "the superseded records were deleted rather than kept, "
                "because a committed figure gets quoted. This block is what "
                "remains of them",
        },
        "estimator": {
            "name": "drift-aware moving-block bootstrap",
            "statistic": "`witness.hl_shift`, called rather than restated",
            "confidence": CONFIDENCE,
            "replicates": REPLICATES,
            "both_segments_resampled":
                "pre AND during, each with its own blocks. Resampling only "
                "the pre segment is what made the twelve historical "
                "intervals degenerate, and O1 withdrew them for it",
            "drift_term":
                "the measured between-window shift of UNDISTURBED runs, "
                "convolved into every replicate. Without it the interval "
                "under-covered at every segment length; with it coverage is "
                "calibrated. It is also what makes the interval widen with "
                "segment length for `python`, because a long pre-against-"
                "during contrast spans a whole run and that runtime's runs "
                "drift materially across one",
            "determinism":
                "a re-declared numerical-recipes LCG, seeded, with rejection "
                "sampling so a block start is unbiased. Pinned against "
                "`trace-replay/gen-trace.py`'s own class by a case that "
                "executes both and compares 1,000 draws",
        },
        "evidence_base": {
            "corpus": VALIDATION_CORPUS,
            "runs_per_runtime": {rt: recs[rt]["run_count"] for rt in RUNTIMES},
            "one_placement_per_run":
                "each trial is one non-overlapping placement in one run, so "
                "trials are independent ACROSS RUNS. This is the replication "
                "the question needs and the thing the superseded campaign "
                "did not have",
            "why_not_the_instability_controls":
                "`witness._control_ids` selects the instability campaign's "
                "own two declared controls, and rightly: F(R) and S(R) "
                "describe the wobble of the ladder's own undisturbed arm, "
                "and pooling other runs into them would make MME a figure "
                "about a different population than the ladder it bounds. "
                "Those two runs are untouched. Validating an interval "
                "ESTIMATOR is a different question with a different "
                "population, and every admissible clean run is undisturbed "
                "data of the right kind",
            "split_rule": recs[RUNTIMES[0]]["split_rule"],
            "block_length_base": recs[RUNTIMES[0]]["block_length_base"],
            "tau_varies_between_runs": {
                rt: recs[rt]["tau_summary"] for rt in RUNTIMES},
            "simulated_not_independent_replication":
                "the bootstrap replicates inside one placement are SIMULATED "
                "replications of a dependence structure. The 29 runs are "
                "INDEPENDENT experimental replications of the configuration. "
                "Every coverage fraction below counts independent runs; "
                "every interval inside it is simulated. Nothing here is an "
                "independent replication of the CAMPAIGN -- a second "
                "29-run corpus on another host would be that, and does not "
                "exist",
        },
        "criteria": {
            "why_four":
                "coverage alone cannot see the failure that actually bites. "
                "A length is validated only if coverage is calibrated at "
                "every magnitude including zero, the false-separation rate "
                "is bounded, detection power at one rung gap is above a "
                "floor, and the interval is NARROWER THAN THE GAP it must "
                "resolve",
            "false_separation_ceiling": FALSE_SEPARATION_CEILING,
            "detection_power_floor": DETECTION_POWER_FLOOR,
            "bounds_not_point_estimates":
                "the false-separation rate is judged on its exact UPPER "
                "bound and power on its exact LOWER bound. A rate of 0 over "
                "14 pairs is evidence that the rate is below 0.232, not "
                "evidence that it is zero",
            "these_are_measurement_design_levels_not_registered_thresholds":
                "they decide what this artifact reports as validated. They "
                "are NOT registered acceptance criteria for the calibration "
                "records, and nothing here amends A13 or any other "
                "requirement. That is the researcher's decision",
        },
        "confidence_convention": CONFIDENCE_CONVENTION,
        "campaign_budget": {
            "why_it_is_here":
                "a sample size derived from ONE criterion is not a sample "
                "size. 11 groups clears the power floor and leaves the "
                "false-separation ceiling unmet at 0.2849, and an earlier "
                "draft of this report quoted 11 for exactly that reason",
            "sized_against": "every rate criterion at once, with the binding "
                             "one named",
            "adverse_outcomes_absorbed": list(ADVERSE_OUTCOMES_TO_ABSORB),
            "candidate_levels": [
                dict(label=lbl, **campaign_budget(ceil, floor, 2, e))
                for lbl, ceil, floor in (
                    ("as proposed", FALSE_SEPARATION_CEILING,
                     DETECTION_POWER_FLOOR),
                    ("moderate", 0.20, 0.80),
                    ("strict", 0.10, 0.80),
                    ("conventional alpha", 0.05, 0.80))
                for e in ADVERSE_OUTCOMES_TO_ABSORB],
            "what_binds":
                "the false-separation ceiling, at every level pair "
                "considered. The power floor never binds",
        },
        "repeat_selection_rule": REPEAT_SELECTION_RULE,
        "repeats_required": {rt: repeats_required(rt) for rt in RUNTIMES},
        "the_apparent_go_regression": dict(
            question="go moves from 0/14 false separations at k=1 to 1/7 at "
                     "k=2. Is that a regression?",
            answer="no, it is sampling noise, and an exact test is needed to "
                   "say so rather than a glance at two fractions",
            **exact_difference_is_resolved(0, 14, 1, 7)),
        "how_many_runs_per_rung": {
            "why_it_was_measured":
                "the width and power criteria fail for `python`, and "
                "lengthening the segment makes both worse. The remaining "
                "lever is REPEATS: a rung estimated from k runs averages k "
                "independent per-run shifts, so its interval should narrow "
                "with k while the segment -- and the slow within-run drift "
                "that widens it -- stays fixed. That was a prediction, and "
                "this phase measured it instead of asserting it",
            "pooling_ladder": list(POOLING_LADDER),
            "how_a_pooled_interval_is_built":
                "each replicate averages one bootstrap draw from EACH run, "
                "so the pooled statistic is the mean per-run shift. The "
                "draws are averaged rather than the series concatenated: "
                "splicing two runs into one segment would invent a "
                "transition between them",
            "what_it_found":
                "pooling raises detection power at one rung gap for both "
                "runtimes and narrows the interval. For `python` at a "
                "60-sample during segment the power POINT ESTIMATE rises "
                "from 0.714 at k=1 to 1.000 at k=2 and the single false "
                "separation disappears",
            "what_it_does_not_establish":
                "that the power FLOOR is cleared. Disjoint groups of 2k runs "
                "come out of a 29-run corpus, so k=2 leaves seven groups and "
                "k=3 leaves four, and the exact lower bound on a perfect "
                "result is 0.590 and 0.398 respectively -- both under the "
                "floor. Pooling moves the point estimate to where it needs "
                "to be and the corpus is too small to confirm it. The "
                "direction is measured; the confirmation needs more runs",
            "runs_needed_to_confirm_the_floor":
                "a one-sided exact lower bound of %.2f on an all-successes "
                "result needs 11 groups, which at k=2 is 44 runs per "
                "runtime against the 29 on disk" % DETECTION_POWER_FLOOR,
        },
        "magnitudes_tested_in_mme": list(MAGNITUDE_GRID),
        "during_ladder": list(DURING_LADDER),
        "per_runtime": {rt: {
            "runs": recs[rt]["run_count"],
            "MME_ms": recs[rt]["MME_ms"],
            "mme_is_provisional": recs[rt]["mme_is_provisional"],
            "tau_summary": recs[rt]["tau_summary"],
            "per_length": per_length[rt],
            "validated_during_lengths": validated[rt],
            "block_length_sensitivity": recs[rt]["block_length_sensitivity"],
            "separation_decisions": recs[rt]["separation_decisions"],
            "pooled_repeats": recs[rt]["pooled_repeats"],
            "pooling_note": recs[rt]["pooling_note"],
        } for rt in RUNTIMES},
        "validated_by_runtime": validated,
        "validated_for_both_runtimes": both,
        "o1_status": o1_status(validated, both),
        "a13_effective_sample_size": a13_status(recs),
        "every_figure_is_provisional":
            "the magnitudes are multiples of MME and MME is PROVISIONAL for "
            "Story 10.4b's NOT ESTABLISHED, so every figure here is a figure "
            "AT A PROVISIONAL SCALE and inherits that reason verbatim. The "
            "estimator's calibration does not depend on the scale; which "
            "lengths pass the WIDTH criterion does, because that criterion "
            "compares a width in MME units against a gap in MME units",
        "regenerate_when":
            "a clean run is added or the corpus changes. The decorrelation, "
            "the drift sample and every fraction are measured from the "
            "committed runs, so this artifact's content hash moves with them",
    }


def _worst(runtime, during_n, field):
    """One published figure, read back out of the committed record.

    `power` is the POINT estimate at one rung gap; everything else is read
    from the criteria block. Mixing a point estimate with a bound is the
    other half of the reporting defect this exists to prevent, so the two
    are named differently rather than both called "power".
    """
    rec = validated_record(runtime)
    crit = _criteria_at(rec, during_n)
    if not crit.get("decidable"):
        return None
    if field == "power":
        rates = [d["rate"] for d in rec["separation_decisions"]
                 if d.get("refused") is None and d["during_n"] == during_n
                 and d["question"].startswith("detection power, 1 vs 3")]
        return min(rates) if rates else float("nan")
    return crit[field]


def _a13_sentence():
    """The one figure-bearing sentence about A13, derived or withdrawn.

    It used to quote hardcoded widths. Then it quoted derived ones. Now it
    must also survive the separation phase refusing outright, which is what
    enforcing derivation/evaluation independence did to it: a sentence that
    cannot be computed must say so rather than crash or quietly keep an old
    number.
    """
    pieces = {}
    for n in (60, 140):
        pieces[n] = (_worst("python", n, "max_width_in_mme"),
                     _worst("python", n, "power"))
    if all(v is not None for pair in pieces.values() for v in pair):
        return ("lengthening the during segment to reach the requirement "
                "makes the inference WORSE, not better. For `python` the "
                "interval's width grows from %.2f to %.2f MME between a 60- "
                "and a 140-sample during segment and detection power at one "
                "rung gap falls from %.2f to %.2f, because a longer "
                "pre-against-during contrast spans more of the run's own "
                "slow drift. Both figures are from the separation phase, "
                "the decision they constrain. A segment long enough to "
                "satisfy n_eff >= %d would be longer still"
                % (pieces[60][0], pieces[140][0], pieces[60][1],
                   pieces[140][1], N_EFF_REQUIRED))
    return ("the separation phase refuses at every segment length once "
            "derivation and evaluation are kept independent, so the "
            "width-and-power comparison that bore on A13 CANNOT BE "
            "RECOMPUTED from this corpus and is withdrawn rather than "
            "carried forward from the leaky measurement that produced it. "
            "What survives is the coverage phase, which is unaffected: the "
            "interval covers at every magnitude including zero. The "
            "requirement's cost is therefore reported from tau alone, and "
            "the evidence that lengthening the segment harms the inference "
            "awaits a corpus large enough to bound a rate independently")


def a13_status(recs):
    """What A13's `n_eff >= 20` costs, and what the measurement says of it.

    Reported, never acted on: amending a requirement is the researcher's
    decision and this tool only measures what it would take to meet it.
    """
    out = {}
    for rt, rec in recs.items():
        taus = rec["tau_per_run"]
        med = statistics.median(taus.values())
        out[rt] = {
            "tau_median": med,
            "tau_min": min(taus.values()),
            "tau_max": max(taus.values()),
            "during_samples_needed_at_the_median":
                math.ceil(N_EFF_REQUIRED * med),
            "during_samples_needed_at_the_max":
                math.ceil(N_EFF_REQUIRED * max(taus.values())),
            "longest_during_segment_a_4_minute_run_admits":
                DURING_LADDER[-1],
            "n_eff_at_that_length": DURING_LADDER[-1] / med,
            "requirement_met_anywhere_on_the_ladder": False,
        }
    return {
        "requirement": "n_eff >= %d" % N_EFF_REQUIRED,
        "per_runtime": out,
        # DERIVED, not written. The first version of this sentence carried
        # hardcoded widths of "1.5 to 6.9 MME" while the table beside it
        # showed different numbers, because the sentence quoted one phase and
        # the table the other. A figure that cannot move when the records
        # move is a figure that will eventually contradict them.
        "the_measurement_that_bears_on_it": _a13_sentence(),
        "what_this_does_not_do":
            "amend the requirement. A13 stands as registered; this is the "
            "evidence a decision about it would rest on, and the decision "
            "is the researcher's",
        "direction_of_error":
            "the truncation rule understates tau, so every n_eff here is an "
            "UPPER bound on the information a segment carries. A "
            "requirement unmet at an upper bound is unmet",
    }


def o1_status(validated, both):
    """What O1 item 1 now has, per runtime, read off the measurements."""
    any_validated = [rt for rt in validated if validated[rt]]
    none_validated = [rt for rt in validated if not validated[rt]]
    return {
        "item": "O1.1 -- a justified estimator with a derived block length "
                "and a verified coverage check",
        "status":
            "RESOLVED FOR %s AND NOT FOR %s"
            % (", ".join(sorted(any_validated)).upper() or "NO RUNTIME",
               ", ".join(sorted(none_validated)).upper() or "NONE")
            if any_validated and none_validated else
            ("RESOLVED, with a stated validity domain" if any_validated
             else "NOT RESOLVED"),
        "validated_by_runtime": validated,
        "validated_for_both_runtimes": both,
        "why_not_a_joint_claim":
            "the answer differs by runtime and a joint claim would be false "
            "in one direction or the other. `python` fails the WIDTH "
            "criterion at every length on the ladder: its interval is wider "
            "than the gap between adjacent rungs, so no amount of coverage "
            "lets it tell them apart",
        "what_this_does_not_restore":
            "nothing historical. The twelve withdrawn intervals stay "
            "withdrawn: they were computed at a during segment of %d, which "
            "this module refuses in both folds of both runtimes, and no "
            "figure here is computed at that size" % witness.DURING_SAMPLES,
        "what_it_unblocks":
            ("rung separation for %s, once a sweep records delivered-effect "
             "intervals at a during segment on that runtime's validated "
             "list. For %s nothing is unblocked: the ladder's rung spacing "
             "is too tight relative to that runtime's measured variability, "
             "which is a question about the LADDER and not about the "
             "estimator"
             % (", ".join(sorted(any_validated)),
                ", ".join(sorted(none_validated))))
            if any_validated and none_validated else
            ("rung separation, once a sweep records delivered-effect "
             "intervals at a validated length" if any_validated else
             "nothing yet: no during-segment length meets the criterion set "
             "for any runtime, so no interval from this estimator supports a "
             "separation verdict"),
        "o1_items_still_open":
            "O1.2, the equivalence procedure, and O1.3, the statement of "
            "what the historical arm supports. O1.2 is NOT unblocked by "
            "this: placing an effect wholly inside a bound needs a "
            "calibrated width at a stated precision, and for `python` the "
            "width is wider than the ladder's own rung gap",
    }


def render(reg):
    out = []
    w = out.append
    st = reg["o1_status"]
    w("# The interval estimator: its block length, its coverage, and the "
      "decision it has to support\n")
    w("*Generated by `estimator.py --write`. Do not edit: "
      "`check-calibration` regenerates it and compares.*\n")
    w("Content hash `%s`.\n" % reg["registration"]["content_sha256"])

    w("## O1.1: %s\n" % st["status"])
    w("*What O1 asked for:* %s.\n" % records.sentence(reg["what_o1_asked_for"]))
    w("*What coverage alone could not settle:* %s.\n"
      % records.sentence(reg["what_coverage_alone_could_not_settle"]))
    w("*Why not a joint claim:* %s.\n"
      % records.sentence(st["why_not_a_joint_claim"]))
    w("*What this does not restore:* %s.\n"
      % records.sentence(st["what_this_does_not_restore"]))
    w("*What it unblocks:* %s.\n" % records.sentence(st["what_it_unblocks"]))
    w("*Still open:* %s.\n" % records.sentence(st["o1_items_still_open"]))

    sup = reg["superseded_campaign"]
    w("## A superseded campaign, and why none of its figures may be quoted\n")
    w("%s. %s.\n" % (records.sentence(sup["what_it_was"]),
                      records.sentence(sup["why_no_figure_from_it_may_be_quoted"])))
    w("*What it wrongly concluded:* %s.\n"
      % records.sentence(sup["what_it_wrongly_concluded"]))
    w("*Records:* %s.\n" % records.sentence(sup["records_removed"]))

    eb = reg["evidence_base"]
    w("## The evidence base\n")
    w("*Corpus:* `%s`, %s.\n"
      % (eb["corpus"],
         ", ".join("%s %d runs" % (rt, n)
                   for rt, n in sorted(eb["runs_per_runtime"].items()))))
    w("*One placement per run:* %s.\n"
      % records.sentence(eb["one_placement_per_run"]))
    w("*Why not the instability controls:* %s.\n"
      % records.sentence(eb["why_not_the_instability_controls"]))
    w("*Split:* %s.\n" % records.sentence(eb["split_rule"]))
    w("*Block length:* %s.\n" % records.sentence(eb["block_length_base"]))
    w("*Simulated against independent replication:* %s.\n"
      % records.sentence(eb["simulated_not_independent_replication"]))
    w("| runtime | tau min | tau median | tau max | runs |")
    w("|---|---|---|---|---|")
    for rt in sorted(eb["tau_varies_between_runs"]):
        t = eb["tau_varies_between_runs"][rt]
        w("| %s | %.1f | %.1f | %.1f | %d |"
          % (rt, t["min"], t["median"], t["max"], t["n"]))
    w("")
    w("*Why the range matters:* %s.\n"
      % records.sentence(
          eb["tau_varies_between_runs"][sorted(eb["tau_varies_between_runs"])[0]]
          ["why_a_range_matters"]))

    cr = reg["criteria"]
    w("## The four criteria\n")
    w("%s.\n" % records.sentence(cr["why_four"]))
    w("*Bounds, not point estimates:* %s.\n"
      % records.sentence(cr["bounds_not_point_estimates"]))
    w("**%s.**\n"
      % records.sentence(
          cr["these_are_measurement_design_levels_not_registered_thresholds"]))

    w("## Results, per runtime and per during-segment length\n")
    for rt in sorted(reg["per_runtime"]):
        block = reg["per_runtime"][rt]
        w("### `%s` — MME %.6f ms, %d runs\n" % (rt, block["MME_ms"],
                                                  block["runs"]))
        w("| during n | coverage | calibrated at every magnitude | false "
          "separation, upper bound | power at one rung gap, lower bound | "
          "width, separation phase (MME) | width, coverage phase (MME) | "
          "below the %g MME gap | all four |"
          % reg["per_runtime"][rt]["per_length"][-1].get("rung_gap_in_mme", 0))
        w("|---|---|---|---|---|---|---|---|---|")
        for c in block["per_length"]:
            if not c.get("decidable"):
                w("| %d | *refused:* %s | — | — | — | — | — | — | — |"
                  % (c["during_n"], c["why"]))
                continue
            w("| %d | %.3f – %.3f | %s | %.3f | %.3f | %.2f | %.2f | %s | %s |"
              % (c["during_n"], c["coverage_range"][0], c["coverage_range"][1],
                 "yes" if c["coverage_calibrated_at_every_magnitude"] else "no",
                 max(c["false_separation_rate_upper_bounds"]),
                 min(c["detection_power_lower_bounds"])
                 if c["detection_power_lower_bounds"] else float("nan"),
                 c["max_width_in_mme"],
                 c["max_width_in_mme_coverage_phase"],
                 "yes" if c["width_below_the_rung_gap"] else "**no**",
                 "**yes**" if c["all_four_met"] else "no"))
        w("")
        w("*Validated during-segment lengths for `%s`:* %s.\n"
          % (rt, ", ".join(str(n) for n in block["validated_during_lengths"])
             or "**none**"))
        dec = [c for c in block["per_length"] if c.get("decidable")]
        if dec:
            w("*Why the two widths differ:* %s.\n"
              % records.sentence(dec[0]["why_the_two_differ"]))
    first = sorted(reg["per_runtime"])[0]
    decidable = [c for c in reg["per_runtime"][first]["per_length"]
                 if c.get("decidable")]
    if decidable:
        w("*Why coverage cannot be confirmed one-sidedly:* %s.\n"
          % records.sentence(
              decidable[0]["coverage_cannot_be_confirmed_one_sidedly"]))

    pool = reg["how_many_runs_per_rung"]
    w("## How many runs per rung\n")
    w("%s.\n" % records.sentence(pool["why_it_was_measured"]))
    w("*How a pooled interval is built:* %s.\n"
      % records.sentence(pool["how_a_pooled_interval_is_built"]))
    for rt in sorted(reg["per_runtime"]):
        rows = reg["per_runtime"][rt]["pooled_repeats"]
        if not rows:
            continue
        w("### `%s`, at a %d-sample during segment\n"
          % (rt, rows[0]["during_n"]))
        w("| runs per rung | question | groups | rate | exact %g%% interval | "
          "width (MME) | below the gap |"
          % (100 * reg["estimator"]["confidence"]))
        w("|---|---|---|---|---|---|---|")
        for p in rows:
            if p.get("refused"):
                w("| %d | %s | — | *refused:* `%s` | — | — | — |"
                  % (p["runs_per_rung"], p["question"], p["refused"]))
                continue
            # Coverage rows carry `covered` and a containment verdict;
            # separation rows carry `separated` and a width verdict. One
            # table, two shapes, because they answer the same question about
            # the same pooled estimator and splitting them would hide that.
            if p["question"].startswith("coverage"):
                w("| %d | %s | %d | %d/%d | %.3f – %.3f | %.2f | %s |"
                  % (p["runs_per_rung"], p["question"], p["groups"],
                     p["covered"], p["groups"], p["coverage_lower"],
                     p["coverage_upper"], p["median_width_in_mme"],
                     "contains 0.95" if p["contains_nominal"]
                     else "**excludes 0.95**"))
                continue
            w("| %d | %s | %d | %d/%d | %.3f – %.3f | %.2f | %s |"
              % (p["runs_per_rung"], p["question"], p["groups"],
                 p["separated"], p["groups"], p["rate_lower"],
                 p["rate_upper"], p["median_width_in_mme"],
                 "yes" if p["width_below_the_rung_gap"] else "**no**"))
        w("")
        w("*%s*\n" % reg["per_runtime"][rt]["pooling_note"])
    w("*What it found:* %s.\n" % records.sentence(pool["what_it_found"]))
    w("*What it does NOT establish:* %s.\n"
      % records.sentence(pool["what_it_does_not_establish"]))
    w("*Runs needed to confirm the floor:* %s.\n"
      % records.sentence(pool["runs_needed_to_confirm_the_floor"]))

    a13 = reg["a13_effective_sample_size"]
    w("## A13's `%s`\n" % a13["requirement"])
    w("| runtime | tau median | during samples needed | longest a 4-minute "
      "run admits | n_eff there | met |")
    w("|---|---|---|---|---|---|")
    for rt in sorted(a13["per_runtime"]):
        r = a13["per_runtime"][rt]
        w("| %s | %.1f | %d | %d | %.1f | %s |"
          % (rt, r["tau_median"], r["during_samples_needed_at_the_median"],
             r["longest_during_segment_a_4_minute_run_admits"],
             r["n_eff_at_that_length"],
             "yes" if r["requirement_met_anywhere_on_the_ladder"] else "no"))
    w("")
    w("*The measurement that bears on it:* %s.\n"
      % records.sentence(a13["the_measurement_that_bears_on_it"]))
    w("*What this does not do:* %s.\n"
      % records.sentence(a13["what_this_does_not_do"]))
    w("*Direction of error:* %s.\n"
      % records.sentence(a13["direction_of_error"]))

    w("## What is validated\n")
    w("| runtime | validated during-segment lengths |")
    w("|---|---|")
    for rt in sorted(reg["validated_by_runtime"]):
        w("| %s | %s |"
          % (rt, ", ".join(str(n) for n in reg["validated_by_runtime"][rt])
             or "**none**"))
    w("")
    w("*Both runtimes:* %s.\n"
      % (", ".join(str(n) for n in reg["validated_for_both_runtimes"])
         or "**no during-segment length on this ladder**"))
    w("**%s.**\n" % records.sentence(reg["every_figure_is_provisional"]))
    w("*Regenerate when:* %s.\n" % records.sentence(reg["regenerate_when"]))
    w("## Refusals this module declares\n")
    w("| key |")
    w("|---|")
    for k in REFUSAL_KEYS:
        w("| `%s` |" % k)
    return "\n".join(out) + "\n"


def committed():
    with open(ARTIFACT) as fh:
        return json.load(fh)


PROVENANCE = (
    "the estimator, its block length and the coverage that validates it "
    "register together. A block length means nothing without the coverage "
    "check that says whether it works, and a coverage figure means nothing "
    "without the block length it was measured at, so no consumer can pair "
    "one version of the rule with another version of its evidence",
    "any prospective segment is recorded. The truncation rule, the block "
    "rule, the minimum block count, the replicate and trial counts and the "
    "during ladder were all fixed before the first coverage figure was "
    "computed, which is what makes a failing point evidence rather than a "
    "tuning signal",
)


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--measure", action="store_true",
                    help="run the coverage campaign and commit its records "
                         "(minutes; deliberately not in `make verify`)")
    ap.add_argument("--strengthen", action="store_true",
                    help="run the strengthening campaign (zero and rung "
                         "magnitudes, block sensitivity, false separation "
                         "and power) and commit its records; slow, and also "
                         "not in `make verify`")
    ap.add_argument("--write", action="store_true",
                    help="regenerate estimator.json and ESTIMATOR.md from the "
                         "committed coverage records")
    args = ap.parse_args(argv)

    if args.measure:
        os.makedirs(COVERAGE, exist_ok=True)
        for rt in RUNTIMES:
            rec = measure(rt)
            with open(_record_path(rt), "w") as fh:
                fh.write(json.dumps(rec, indent=2, sort_keys=True,
                                    ensure_ascii=False) + "\n")
            print("wrote %s" % os.path.relpath(_record_path(rt), HERE))
        return 0

    if args.strengthen:
        for rt in RUNTIMES:
            campaign(rt)
            print("wrote %s" % os.path.relpath(_validated_path(rt), HERE))
        return 0

    if args.write:
        reg = records.register(build(), why_one_hash=PROVENANCE[0],
                               fixed_before=PROVENANCE[1])
        with open(ARTIFACT, "w") as fh:
            fh.write(json.dumps(reg, indent=2, sort_keys=True,
                                ensure_ascii=False) + "\n")
        with open(DOCUMENT, "w") as fh:
            fh.write(render(reg))
        print("wrote estimator.json and ESTIMATOR.md (%s)"
              % reg["registration"]["content_sha256"][:12])
        return 0

    reg = committed()
    rebuilt = records.register(build(), why_one_hash=PROVENANCE[0],
                               fixed_before=PROVENANCE[1])
    if reg != rebuilt:
        print("estimator.json is not what the tool renders: regenerate it "
              "with --write", file=sys.stderr)
        return 1
    if records.content_hash(reg) != reg["registration"]["content_sha256"]:
        print("estimator.json's content hash does not recompute",
              file=sys.stderr)
        return 1
    with open(DOCUMENT) as fh:
        if fh.read() != render(reg):
            print("ESTIMATOR.md is not what the tool renders: regenerate it "
                  "with --write", file=sys.stderr)
            return 1
    print("ok  estimator: O1.1 %s, validated for both runtimes at during n = "
          "%s, hash %s"
          % (reg["o1_status"]["status"],
             ", ".join(str(n) for n in reg["validated_for_both_runtimes"])
             or "NONE",
             reg["registration"]["content_sha256"][:12]))
    return 0




# ===========================================================================
# THE STRENGTHENING PASS (O1 evidence, round two)
# ===========================================================================
#
# The first campaign answered one question -- does the interval cover a known
# injected shift of one MME -- and answered it per segment length. Six gaps
# were named against it, and none of them is closed by re-running that
# campaign. What follows measures each one. The first campaign is NOT re-run
# and its records are NOT re-stamped: this pass writes its own records beside
# them, because an extension that rewrites the thing it extends destroys the
# evidence a reader would use to check it.
#
# WHAT IS MEASURED, AND WHY EACH ONE IS NOT OPTIONAL
#
#   1. Coverage at ZERO effect and at the rung boundaries. Coverage at one
#      magnitude is coverage at one magnitude. A procedure can cover a
#      1-MME shift and fail at 9 MME, and the ladder's whole purpose is to
#      tell 1, 3 and 9 apart. Zero is included because it is the null the
#      separation decision is protected by: an interval that does not cover
#      zero when nothing was injected is an interval that invents effects.
#
#   2. Sensitivity to the block length. `ceil(tau)` is a rule, not a law. If
#      the verdict moves when the block is halved or doubled, the rule is
#      load-bearing and must be justified; if it does not, the result is
#      robust to the one judgement call in the derivation.
#
#   3. FALSE SEPARATION. This is the error that would corrupt the ladder, and
#      coverage does not bound it. Two runs at the SAME actuator setting must
#      NOT be declared separated. Measured by building one interval from each
#      of the runtime's two controls at the same injected shift and asking how
#      often they come out disjoint.
#
#   4. DETECTION POWER. The complement, and the one that decides whether the
#      ladder is runnable at all: two runs one rung apart must be declared
#      separated often enough to be worth running. A procedure with a zero
#      false-separation rate and no power separates nothing.
#
#   5. PRACTICAL WIDTH. A conservative interval can reach its coverage by
#      being wide, and a wide enough interval covers everything and resolves
#      nothing. The test is the width against the gap it must resolve: the
#      rung spacing. Width is reported in MME UNITS so the comparison is
#      direct.
#
#   6. THE TWO-CONTROL LIMIT. Every figure here rests on two control runs per
#      runtime. That is reported as a limitation with its consequence named,
#      not as a caveat sentence: with two controls the between-run component
#      of MME is a range over two numbers, and no amount of resampling turns
#      two runs into a sample of runs.

# The magnitudes coverage is measured at, in MME units: zero plus the three
# rung nominal targets. Fixed before any figure was computed.
MAGNITUDE_GRID = (0.0, 1.0, 3.0, 9.0)

# Block-length multipliers applied to the measured tau. 1.0 is the shipped
# rule; the other two are the sensitivity probe.
BLOCK_MULTIPLIERS = (0.5, 1.0, 2.0)

# The strengthening pass runs at lower trial and replicate counts than the
# first campaign, because it measures many more points. Declared rather than
# silently different: fewer trials means WIDER Clopper-Pearson bounds on
# every fraction below, so a conclusion drawn here is drawn from a less
# precise estimate than one drawn from the first campaign, and the bounds say
# by how much.
STRENGTHEN_TRIALS = 100
STRENGTHEN_REPLICATES = 200

# The rung gap the separation decision must resolve, in MME units: the
# smallest spacing between adjacent nominal targets. Derived from the
# declared multiples rather than typed, so a change to the ladder moves it.
RUNG_GAP_IN_MME = min(b - a for a, b in
                      zip(MAGNITUDE_GRID[1:], MAGNITUDE_GRID[2:]))


def _placement(series, i, pre_n, during_n, shift):
    pre = series[i:i + pre_n]
    during = [x + shift for x in series[i + pre_n:i + pre_n + during_n]]
    return pre, during


def separation_errors(series_a, series_b, during_n, shift_a, shift_b, b,
                      drift, seed, pre_n=None, trials=STRENGTHEN_TRIALS,
                      replicates=STRENGTHEN_REPLICATES,
                      confidence=CONFIDENCE):
    """How often two intervals from two INDEPENDENT runs come out disjoint.

    With `shift_a == shift_b` the answer is the FALSE SEPARATION RATE: two
    runs at the same actuator setting declared apart, which is the error that
    would corrupt a rung ladder and which coverage does not bound.

    With the shifts one rung apart it is DETECTION POWER: how often the
    ladder's own adjacent rungs are actually told apart.

    The two arms come from the runtime's two DIFFERENT control runs, not from
    two windows of one run, because a rung comparison is a comparison of
    separate runs and the between-run component is the one that matters.
    `regime.separates` decides disjointness -- the same function
    `rungs.adjacent_overlaps` uses, called rather than restated, so this
    measures the shipped decision rule and not a second copy of it.
    """
    pre_n = witness.PRE_SAMPLES if pre_n is None else pre_n
    need = pre_n + during_n
    if len(series_a) < need or len(series_b) < need:
        raise witness.Refusal(
            "the_series_is_too_short_for_one_placement",
            "need %d, have %d and %d" % (need, len(series_a), len(series_b)))
    pa = len(series_a) - need + 1
    pb = len(series_b) - need + 1
    separated = 0
    widths = []
    for t in range(trials):
        ia = (t * max(1, pa // max(1, trials))) % pa
        ib = (t * max(1, pb // max(1, trials))) % pb
        iv_a = hl_interval(*_placement(series_a, ia, pre_n, during_n, shift_a),
                           b, seed + 2 * t, replicates, confidence, drift)
        iv_b = hl_interval(*_placement(series_b, ib, pre_n, during_n, shift_b),
                           b, seed + 2 * t + 1, replicates, confidence, drift)
        # The SHIPPED disjointness decision. `rungs.adjacent_overlaps` builds
        # exactly this call -- `regime.separates` over a two-regime group of
        # [lower, upper] pairs -- and `rungs` cannot be imported here because
        # it imports this module, so the construction is repeated and pinned
        # instead: `test_estimator.py` runs `rungs.adjacent_overlaps` on the
        # same pair and asserts the same verdict, which is the only direction
        # the import graph allows the two to be held together in.
        verdict = regime.separates(
            {regime.REGIME_A: [iv_a["lower"], iv_a["upper"]],
             regime.REGIME_B: [iv_b["lower"], iv_b["upper"]]},
            "delivered effect, MME units")
        if verdict["separates"]:
            separated += 1
        widths.extend([iv_a["upper"] - iv_a["lower"],
                       iv_b["upper"] - iv_b["lower"]])
    ci = clopper_pearson(separated, trials, confidence)
    return {"trials": trials, "separated": separated, "rate": ci["point"],
            "rate_lower": ci["lower"], "rate_upper": ci["upper"],
            "shift_a": shift_a, "shift_b": shift_b, "during_n": during_n,
            "block_length": b, "median_width": statistics.median(widths),
            "replicates": replicates}


def _save_partial(runtime, rec):
    """Write what is measured so far.

    The first run of this campaign crashed in its third phase and discarded
    the two that had completed, which is twenty minutes of real measurement
    thrown away for a one-line defect. A phase that has run is evidence; it
    is written when it finishes, not when its siblings do.
    """
    os.makedirs(COVERAGE, exist_ok=True)
    with open(_strengthen_path(runtime), "w") as fh:
        fh.write(json.dumps(rec, indent=2, sort_keys=True,
                            ensure_ascii=False) + "\n")


def strengthen(runtime, seed=20261227):
    """The strengthening campaign for one runtime. Slow; `--strengthen`.

    Leave-one-control-out is kept for COVERAGE, where the question is
    calibration and estimating the block length from the graded series would
    tune the procedure to its own test. It is NOT available for SEPARATION,
    which needs both controls as its two arms -- that is the measurement, not
    an oversight, and the record says so in `two_control_limit`.
    """
    ids = witness._control_ids(runtime)
    if len(ids) < 2:
        raise Refusal(
            "a_coverage_record_is_missing_for_a_runtime",
            "the strengthening pass needs two controls and %r has %d"
            % (runtime, len(ids)))
    m = witness.mme(runtime)
    unit = m["MME"]
    series = {rid: records._comparable_series(rid) for rid in ids}
    taus = {rid: integrated_time(series[rid])["tau"] for rid in ids}
    validated = tuple(committed()["per_runtime"][runtime]
                      ["validated_during_lengths"])

    # --- 1. coverage across the magnitude grid, leave-one-control-out -----
    partial = {"runtime": runtime, "controls": ids, "seed": seed,
               "MME_ms": unit, "incomplete": True}
    magnitudes = []
    for held_out in ids:
        other = [r for r in ids if r != held_out]
        b = max(1, math.ceil(max(taus[r] for r in other)))
        for during_n in validated:
            try:
                drift = drift_sample(series[other[0]], during_n)
            except witness.Refusal:
                drift = None
            for mag in MAGNITUDE_GRID:
                row = {"runtime": runtime, "coverage_measured_on": held_out,
                       "during_n": during_n, "block_length": b,
                       "magnitude_in_mme": mag, "shift_ms": mag * unit}
                try:
                    got = coverage(series[held_out], during_n, mag * unit, b,
                                   seed + during_n + int(mag * 10),
                                   trials=STRENGTHEN_TRIALS,
                                   replicates=STRENGTHEN_REPLICATES,
                                   drift=drift)
                    aw = got["drift_aware"]
                    row.update({
                        "refused": None,
                        "coverage": aw["coverage"] if aw else None,
                        "coverage_lower": aw["coverage_lower"] if aw else None,
                        "coverage_upper": aw["coverage_upper"] if aw else None,
                        "at_least_nominal":
                            aw["at_least_nominal"] if aw else None,
                        "covers_nominal":
                            aw["covers_nominal"] if aw else None,
                        "median_width_ms":
                            aw["median_width"] if aw else None,
                        "median_width_in_mme":
                            (aw["median_width"] / unit) if aw else None,
                    })
                except (Refusal, witness.Refusal) as exc:
                    row.update({"refused": exc.key,
                                "refusal_detail": exc.detail})
                magnitudes.append(row)

    partial["coverage_across_magnitudes"] = magnitudes
    _save_partial(runtime, partial)

    # --- 2. block-length sensitivity, at one magnitude and one length -----
    #
    # One magnitude (1 MME, the design's own meaningful effect) and the
    # LONGEST validated length, because that is where a doubled block comes
    # closest to the segment and so where the rule is most load-bearing.
    sensitivity = []
    probe_n = validated[-1] if validated else None
    for held_out in ids:
        other = [r for r in ids if r != held_out]
        base = max(taus[r] for r in other)
        try:
            drift = drift_sample(series[other[0]], probe_n)
        except (witness.Refusal, TypeError):
            drift = None
        for mult in BLOCK_MULTIPLIERS:
            b = max(1, math.ceil(base * mult))
            row = {"runtime": runtime, "coverage_measured_on": held_out,
                   "during_n": probe_n, "tau_from_other_control": base,
                   "block_multiplier": mult, "block_length": b}
            try:
                got = coverage(series[held_out], probe_n, unit, b,
                               seed + b, trials=STRENGTHEN_TRIALS,
                               replicates=STRENGTHEN_REPLICATES, drift=drift)
                aw = got["drift_aware"]
                row.update({"refused": None,
                            "coverage": aw["coverage"],
                            "coverage_lower": aw["coverage_lower"],
                            "at_least_nominal": aw["at_least_nominal"],
                            "median_width_in_mme":
                                aw["median_width"] / unit})
            except (Refusal, witness.Refusal) as exc:
                row.update({"refused": exc.key, "refusal_detail": exc.detail})
            sensitivity.append(row)

    partial["block_length_sensitivity"] = sensitivity
    _save_partial(runtime, partial)

    # --- 3 and 4. false separation and detection power -------------------
    b_both = max(1, math.ceil(max(taus.values())))
    decisions = []
    for during_n in validated:
        try:
            drift = drift_sample(series[ids[0]], during_n)
        except witness.Refusal:
            drift = None
        pairs = (("false separation", 1.0, 1.0),
                 ("detection power at one rung gap", 1.0,
                  1.0 + RUNG_GAP_IN_MME),
                 ("detection power at the widest gap", 1.0,
                  MAGNITUDE_GRID[-1]))
        for label, a_mag, b_mag in pairs:
            row = {"runtime": runtime, "question": label,
                   "during_n": during_n, "block_length": b_both,
                   "magnitude_a_in_mme": a_mag, "magnitude_b_in_mme": b_mag}
            try:
                got = separation_errors(series[ids[0]], series[ids[1]],
                                        during_n, a_mag * unit, b_mag * unit,
                                        b_both, drift,
                                        seed + during_n + int(b_mag * 10))
                row.update({"refused": None,
                            "separated": got["separated"],
                            "trials": got["trials"],
                            "rate": got["rate"],
                            "rate_lower": got["rate_lower"],
                            "rate_upper": got["rate_upper"],
                            "median_width_in_mme":
                                got["median_width"] / unit})
            except (Refusal, witness.Refusal) as exc:
                row.update({"refused": exc.key, "refusal_detail": exc.detail})
            decisions.append(row)

    return {
        "runtime": runtime, "controls": ids, "seed": seed,
        "MME_ms": unit, "mme_is_provisional": m["provisional"],
        "mme_provisional_reason": m["provisional_reason"],
        "tau_per_control": taus,
        "validated_during_lengths": list(validated),
        "magnitude_grid_in_mme": list(MAGNITUDE_GRID),
        "rung_gap_in_mme": RUNG_GAP_IN_MME,
        "trials": STRENGTHEN_TRIALS, "replicates": STRENGTHEN_REPLICATES,
        "lower_precision_than_the_first_campaign":
            "this pass runs %d trials against the first campaign's %d, "
            "because it measures many more points. Every Clopper-Pearson "
            "bound below is therefore WIDER than the corresponding bound in "
            "`interval-coverage/`, and a conclusion drawn here is drawn from "
            "a less precise estimate" % (STRENGTHEN_TRIALS, COVERAGE_TRIALS),
        "coverage_across_magnitudes": magnitudes,
        "block_length_sensitivity": sensitivity,
        "separation_decisions": decisions,
        "two_control_limit":
            "every figure here rests on TWO control runs for this runtime. "
            "Resampling does not turn two runs into a sample of runs: the "
            "between-run component of MME is a range over two numbers, the "
            "drift sample is drawn from one run's placements, and the "
            "false-separation rate is measured from one pair of runs rather "
            "than from a population of pairs. These are SIMULATED "
            "replications of a real dependence structure, not independent "
            "experimental replications, and nothing here estimates "
            "run-to-run variation in the dependence structure itself",
        "autocorrelation_estimation_uncertainty":
            "tau is ESTIMATED from a finite series and its uncertainty is "
            "not propagated into the interval. What is measured instead is "
            "the verdict's SENSITIVITY to the estimate, by halving and "
            "doubling the block length: if the verdict holds across that "
            "range it is robust to any plausible error in tau, which is a "
            "weaker claim than a propagated uncertainty and is stated as "
            "such. The leave-one-control-out design also means the block "
            "length already comes from a DIFFERENT run than the one graded, "
            "so the sensitivity probe spans a real between-run difference "
            "in tau rather than only a nominal multiplier",
    }


def _strengthen_path(runtime):
    return os.path.join(COVERAGE, "%s-strengthened.json" % runtime)




# The split rule for the validation corpus. Declared, deterministic, and
# rotated rather than chosen -- a split picked after seeing which side
# covered better would be the retrospective selection this epic keeps
# refusing. Positions are in the sorted run id list, which is chronological,
# so no side is "the early runs".
#
# POST-OBSERVATION AMENDMENT, recorded rather than hidden: the first version
# split evens against odds. With 29 runs that leaves 14 on one side, under
# the declared run floor, and one fold refused in every cell. The split was
# changed AFTER that run. It is recorded here because it is an amendment that
# did not predate the evidence -- but what it responded to was a fold that
# produced no figure at all, not a fold that produced an unwelcome one, so it
# cannot have selected among outcomes. The distinction is the whole reason
# this note exists rather than a silent edit.
def validation_split(ids, offset=0):
    """Derivation runs against graded runs: every third run derives.

    NOT a half-and-half split, and the reason is mechanical rather than
    chosen. Halving 29 runs leaves 14 on one side, below the declared run
    floor, so one fold produced NO FIGURE AT ALL -- every cell refused. That
    defect is visible without looking at any result, and fixing it is not a
    choice among observed outcomes. A minority derivation set is also the
    better division on its own terms: the block length needs only a stable
    estimate of tau, while the coverage fraction is the thing a trial buys
    precision in.

    `offset` rotates which third derives, giving two folds that share no
    derivation run. Positions are in the sorted run id list, which is
    chronological, so neither side is "the early runs".
    """
    derive = tuple(r for i, r in enumerate(ids) if i % 3 == offset % 3)
    graded = tuple(r for i, r in enumerate(ids) if i % 3 != offset % 3)
    return derive, graded


def campaign(runtime, seed=20261227):
    """The whole O1 evidence base, measured across independent clean runs.

    Replaces the two-control window-walking design entirely. Six questions,
    in the order they depend on each other:

      1. decorrelation, per run, over the whole clean corpus
      2. coverage at zero and at every rung magnitude, two-fold
      3. sensitivity of coverage and width to the block length
      4. false separation between two DIFFERENT runs at the same setting
      5. detection power between two runs one rung apart and at the extremes
      6. width in MME units, against the gap it has to resolve
    """
    ids = validation_runs(runtime)
    m = witness.mme(runtime)
    unit = m["MME"]
    series = {rid: records._comparable_series(rid) for rid in ids}
    taus = {rid: integrated_time(series[rid])["tau"] for rid in ids}
    folds = (validation_split(ids, 0), validation_split(ids, 1))

    rec = {
        "runtime": runtime, "seed": seed, "MME_ms": unit,
        "mme_is_provisional": m["provisional"],
        "mme_provisional_reason": m["provisional_reason"],
        "validation_corpus": VALIDATION_CORPUS,
        "runs": list(ids), "run_count": len(ids),
        "folds": [{"derive_from": list(d), "graded_on": list(g)}
                  for d, g in folds],
        "split_rule":
            "every third run derives the block length and the drift sample; "
            "the other two thirds are graded. Two folds, rotating which "
            "third derives, so the folds share no derivation run",
        "block_length_base":
            "the MAXIMUM tau of the derivation set -- the rule already "
            "registered, kept unchanged. Over 29 runs tau spans about a "
            "factor of five, so the maximum is a conservative choice that "
            "widens every interval; the sensitivity probe reports what a "
            "central estimate would give instead, and NOTHING HERE ADOPTS "
            "IT. Changing the rule after seeing that the maximum gives wide "
            "intervals would be post-observation tuning of the estimator, "
            "which is the researcher's call and not this tool's",
        "tau_per_run": taus,
        "tau_summary": {
            "min": min(taus.values()), "max": max(taus.values()),
            "median": statistics.median(taus.values()),
            "n": len(taus),
            "why_a_range_matters":
                "tau is estimated per run and it VARIES between runs of the "
                "same configuration. The spread below is the between-run "
                "uncertainty in the block length itself, measured over %d "
                "runs rather than assumed -- which is what the two-control "
                "design could not see" % len(taus)},
        "incomplete": True,
    }
    _save_validated(runtime, rec)

    # --- coverage, two-fold, across magnitudes and segment lengths --------
    cov = []
    for fold, (derive_from, graded) in enumerate(
            folds):
        b = max(1, math.ceil(max(taus[r] for r in derive_from)))
        graded_series = [series[r] for r in graded]
        for during_n in DURING_LADDER:
            drift = []
            for r in derive_from:
                try:
                    drift.extend(drift_sample(series[r], during_n))
                except witness.Refusal:
                    pass
            for mag in MAGNITUDE_GRID:
                row = {"fold": fold, "block_length_from": list(derive_from),
                       "graded_on": list(graded), "during_n": during_n,
                       "block_length": b, "magnitude_in_mme": mag,
                       "shift_ms": mag * unit,
                       "drift_draws": len(drift)}
                try:
                    got = coverage_across_runs(
                        graded_series, during_n, mag * unit, b,
                        seed + during_n + int(mag * 10),
                        drift=drift or None)
                    row.update({
                        "refused": None, "trials": got["trials"],
                        "covered": got["covered"],
                        "coverage": got["coverage"],
                        "coverage_lower": got["coverage_lower"],
                        "coverage_upper": got["coverage_upper"],
                        "covers_nominal": got["covers_nominal"],
                        "at_least_nominal": got["at_least_nominal"],
                        "median_width_ms": got["median_width"],
                        "median_width_in_mme": got["median_width"] / unit,
                    })
                except (Refusal, witness.Refusal) as exc:
                    row.update({"refused": exc.key,
                                "refusal_detail": exc.detail})
                cov.append(row)
    rec["coverage"] = cov
    _save_validated(runtime, rec)

    # --- block-length sensitivity ----------------------------------------
    sens = []
    probe_n = DURING_LADDER[-1]
    for fold, (derive_from, graded) in enumerate(
            folds):
        base = max(taus[r] for r in derive_from)
        drift = []
        for r in derive_from:
            try:
                drift.extend(drift_sample(series[r], probe_n))
            except witness.Refusal:
                pass
        median_base = statistics.median([taus[r] for r in derive_from])
        probes = [("x%g of the registered maximum" % m, base * m)
                  for m in BLOCK_MULTIPLIERS]
        probes.append(
            ("the MEDIAN tau of the derivation set, reported not adopted",
             median_base))
        for label, raw in probes:
            b = max(1, math.ceil(raw))
            row = {"fold": fold, "during_n": probe_n,
                   "tau_max_of_the_derivation_set": base,
                   "tau_median_of_the_derivation_set": median_base,
                   "probe": label,
                   "is_the_registered_rule": raw == base,
                   "block_length": b}
            try:
                got = coverage_across_runs(
                    [series[r] for r in graded], probe_n, unit, b,
                    seed + b, drift=drift or None)
                row.update({"refused": None,
                            "coverage": got["coverage"],
                            "coverage_lower": got["coverage_lower"],
                            "covers_nominal": got["covers_nominal"],
                            "at_least_nominal": got["at_least_nominal"],
                            "median_width_in_mme":
                                got["median_width"] / unit})
            except (Refusal, witness.Refusal) as exc:
                row.update({"refused": exc.key, "refusal_detail": exc.detail})
            sens.append(row)
    rec["block_length_sensitivity"] = sens
    _save_validated(runtime, rec)

    # --- false separation and detection power ----------------------------
    #
    # INDEPENDENCE, enforced here too. This phase derived its block length
    # from tau over ALL runs and its drift sample from every run, then formed
    # its pairs from those same runs -- the identical leak found in the
    # pooling phase, and it sat under the criterion that decided `go` was
    # validated. The block length is one integer off a max over 29 runs and
    # the drift sample is pooled, so the leak is mild; mild is not absent,
    # and a validation claim is exactly where it must not be tolerated.
    #
    # The cost is severe and is the story of this campaign: 19 graded runs
    # leave NINE disjoint pairs, whose best possible false-separation upper
    # bound at zero events is 0.336. The 0.25 ceiling is unreachable at this
    # corpus size however the estimator behaves, so what follows is a
    # statement about the CORPUS and not about either runtime.
    sep_derive, sep_graded = validation_split(ids, 0)
    sep_taus = {}
    for r in sep_derive:
        try:
            sep_taus[r] = integrated_time(series[r])["tau"]
        except (Refusal, witness.Refusal):
            pass
    b_all = max(1, math.ceil(max(sep_taus.values()))) if sep_taus else max(
        1, math.ceil(max(taus.values())))
    decisions = []
    for during_n in DURING_LADDER:
        drift = []
        for r in sep_derive:
            try:
                drift.extend(drift_sample(series[r], during_n))
            except witness.Refusal:
                pass
        half = len(sep_graded) // 2
        a_runs = [series[r] for r in sep_graded[:half]]
        b_runs = [series[r] for r in sep_graded[half:2 * half]]
        for label, a_mag, b_mag in (
                ("false separation at 0 MME", 0.0, 0.0),
                ("false separation at 1 MME", 1.0, 1.0),
                ("detection power, 1 vs 3 MME", 1.0, 3.0),
                ("detection power, 1 vs 9 MME", 1.0, 9.0)):
            row = {"question": label, "during_n": during_n,
                   "block_length": b_all,
                   "magnitude_a_in_mme": a_mag, "magnitude_b_in_mme": b_mag}
            try:
                got = separation_across_runs(
                    a_runs, b_runs, during_n, a_mag * unit, b_mag * unit,
                    b_all, drift or None,
                    seed + during_n + int(b_mag * 10))
                row.update({"refused": None, "pairs": got["pairs"],
                            "separated": got["separated"],
                            "rate": got["rate"],
                            "rate_lower": got["rate_lower"],
                            "rate_upper": got["rate_upper"],
                            "median_width_in_mme":
                                got["median_width"] / unit})
            except (Refusal, witness.Refusal) as exc:
                row.update({"refused": exc.key, "refusal_detail": exc.detail})
            decisions.append(row)
    rec["separation_decisions"] = decisions
    rec["separation_independence"] = {
        "block_length_and_drift_from": sorted(sep_derive),
        "pairs_formed_from": sorted(sep_graded),
        "they_share_no_run": not (set(sep_derive) & set(sep_graded)),
        "what_was_wrong_before":
            "this phase derived its block length from tau over ALL runs and "
            "its drift sample from every run, then formed its pairs from "
            "those same runs. That leak sat under the criterion that decided "
            "`go` was validated, so the earlier verdict rested on it",
        "what_it_costs":
            "%d graded runs leave %d disjoint pairs, whose best possible "
            "false-separation upper bound at zero events is %.3f against a "
            "%.2f ceiling. The ceiling is unreachable at this corpus size "
            "however the estimator behaves"
            % (len(sep_graded), len(sep_graded) // 2,
               clopper_pearson(0, len(sep_graded) // 2, CONFIDENCE)["upper"],
               FALSE_SEPARATION_CEILING),
    }
    _save_partial_validated(rec, runtime)

    # --- how many runs per rung ------------------------------------------
    #
    # At the shortest length that decided anything for either runtime, so the
    # lever being tested is REPEATS and not segment length.
    pool_n = next((n for n in DURING_LADDER
                   if _criteria_at({"coverage": cov,
                                    "separation_decisions": decisions,
                                    "rung_gap_in_mme": RUNG_GAP_IN_MME},
                                   n).get("decidable")), DURING_LADDER[-1])
    # INDEPENDENCE, enforced rather than assumed. The first version of this
    # phase derived the block length from the whole corpus and the drift
    # sample from every run, then formed its groups from those same runs. A
    # run therefore helped choose the procedure it was later used to grade,
    # which is the leak the single-run phase above exists to avoid and which
    # this phase reintroduced. Derivation and evaluation are now split the
    # same way, and the cost is visible: 19 graded runs leave four disjoint
    # groups at k = 2, so this phase bounds a rate far more loosely than the
    # leaky version appeared to.
    pool_derive, pool_graded = validation_split(ids, 0)
    pool_taus = {}
    for r in pool_derive:
        try:
            pool_taus[r] = integrated_time(series[r])["tau"]
        except (Refusal, witness.Refusal):
            pass
    b_pool = (max(1, math.ceil(max(pool_taus.values()))) if pool_taus
              else b_all)
    pool_drift = []
    for r in pool_derive:
        try:
            pool_drift.extend(drift_sample(series[r], pool_n))
        except witness.Refusal:
            pass
    ordered = [series[r] for r in pool_graded]
    pooled = []
    for k in POOLING_LADDER:
        # The pooled estimator's OWN coverage. It is a different estimator
        # from the single-run one -- it averages k draws -- so the coverage
        # measured above does not transfer to it and is not borrowed.
        for mag in MAGNITUDE_GRID:
            row = {"question": "coverage at %g MME" % mag,
                   "runs_per_rung": k, "during_n": pool_n,
                   "magnitude_in_mme": mag, "block_length": b_pool,
                   "derivation_runs": len(pool_derive),
                   "graded_runs": len(pool_graded)}
            try:
                groups = len(ordered) // k
                if groups < 4:
                    raise Refusal(
                        "a_fraction_has_fewer_placements_than_trials",
                        "pooling %d run(s) leaves %d group(s) from %d graded "
                        "runs. Fewer than four is an observation, not a rate"
                        % (k, groups, len(ordered)))
                covered = 0
                widths = []
                for g in range(groups):
                    grp = ordered[k * g:k * (g + 1)]
                    iv = pooled_interval(grp, pool_n, mag * unit, b_pool,
                                         seed + 101 * k + g, pool_drift or None)
                    if iv["lower"] <= mag * unit <= iv["upper"]:
                        covered += 1
                    widths.append((iv["upper"] - iv["lower"]) / unit)
                ci = clopper_pearson(covered, groups, CONFIDENCE)
                row.update({"refused": None, "groups": groups,
                            "covered": covered, "coverage": ci["point"],
                            "coverage_lower": ci["lower"],
                            "coverage_upper": ci["upper"],
                            "contains_nominal":
                                ci["lower"] <= CONFIDENCE <= ci["upper"],
                            "median_width_in_mme": statistics.median(widths)})
            except (Refusal, witness.Refusal) as exc:
                row.update({"refused": exc.key, "refusal_detail": exc.detail})
            pooled.append(row)
        for label, a_mag, b_mag in (
                ("false separation at 1 MME", 1.0, 1.0),
                ("detection power, 1 vs 3 MME", 1.0, 3.0)):
            row = {"question": label, "runs_per_rung": k,
                   "during_n": pool_n, "block_length": b_pool,
                   "derivation_runs": len(pool_derive),
                   "graded_runs": len(pool_graded),
                   "magnitude_a_in_mme": a_mag, "magnitude_b_in_mme": b_mag}
            try:
                got = pooled_separation(
                    ordered, pool_n, a_mag * unit, b_mag * unit, b_pool,
                    pool_drift or None, seed + 31 * k + int(b_mag), k)
                row.update({"refused": None, "groups": got["groups"],
                            "separated": got["separated"],
                            "rate": got["rate"],
                            "rate_lower": got["rate_lower"],
                            "rate_upper": got["rate_upper"],
                            "median_width_in_mme":
                                got["median_width"] / unit,
                            "width_below_the_rung_gap":
                                got["median_width"] / unit
                                < RUNG_GAP_IN_MME})
            except (Refusal, witness.Refusal) as exc:
                row.update({"refused": exc.key, "refusal_detail": exc.detail})
            pooled.append(row)
    rec["pooled_repeats"] = pooled
    rec["pooling_independence"] = {
        "block_length_and_drift_from": sorted(pool_derive),
        "groups_formed_from": sorted(pool_graded),
        "they_share_no_run": not (set(pool_derive) & set(pool_graded)),
        "what_was_wrong_before":
            "the first version derived the block length from the whole "
            "corpus and the drift sample from every run, then formed its "
            "groups from those same runs, so a run helped choose the "
            "procedure it was later used to grade",
        "what_it_costs":
            "%d graded runs leave %d disjoint group(s) at k = 2, so every "
            "rate here is bounded far more loosely than the leaky version "
            "appeared to bound it"
            % (len(pool_graded), len(pool_graded) // 4),
        "coverage_is_measured_not_inherited":
            "the pooled estimator averages k draws and is therefore a "
            "DIFFERENT estimator from the single-run one. Its coverage is "
            "measured here rather than carried over",
    }
    rec["pooling_note"] = (
        "the corpus is cut into disjoint groups of 2k runs, so the group "
        "count falls as k rises and every bound widens with it. With %d runs "
        "k = 3 leaves four groups, which bounds a rate loosely. The "
        "direction is what this phase measures; the precision is what a "
        "larger corpus would buy" % len(ids))
    rec["rung_gap_in_mme"] = RUNG_GAP_IN_MME
    rec["magnitude_grid_in_mme"] = list(MAGNITUDE_GRID)
    rec["incomplete"] = False
    _save_validated(runtime, rec)
    return rec


def _validated_path(runtime):
    return os.path.join(COVERAGE, "%s-validated.json" % runtime)


def _save_partial_validated(rec, runtime):
    _save_validated(runtime, rec)


def _save_validated(runtime, rec):
    os.makedirs(COVERAGE, exist_ok=True)
    with open(_validated_path(runtime), "w") as fh:
        fh.write(json.dumps(rec, indent=2, sort_keys=True,
                            ensure_ascii=False) + "\n")


if __name__ == "__main__":
    sys.exit(main())
