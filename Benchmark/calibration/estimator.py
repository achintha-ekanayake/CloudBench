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

def _validated_at(rec):
    """The during-segment lengths at which EVERY fold covered nominally.

    Every fold, not the better one: with two controls, an estimator that
    covers when graded on one control and fails on the other is not an
    estimator anyone should rest a verdict on, and averaging the two would
    hide exactly that.
    """
    per_fold = []
    for fold in rec["folds"]:
        ok = set()
        for p in fold["points"]:
            if p.get("refused") is not None:
                continue
            aware = p.get("drift_aware")
            # The DRIFT-AWARE arm decides, on the CONSERVATIVE criterion. The
            # within-placement arm answers a narrower question than a
            # delivered effect, and a length that covers only on that arm is
            # not a length an interval about a delivered effect may be built
            # at. `at_least_nominal` rather than `covers_nominal` because
            # what this validity domain is used for is rung DISJOINTNESS, and
            # there an interval that is too wide errs against the claim. Both
            # figures are recorded, so nobody can read conservative as
            # calibrated.
            if aware and aware.get("at_least_nominal"):
                ok.add(p["during_n"])
        per_fold.append(ok)
    return sorted(set.intersection(*per_fold)) if per_fold else []


def build():
    recs = {rt: committed_coverage(rt) for rt in RUNTIMES}
    validated = {rt: _validated_at(recs[rt]) for rt in RUNTIMES}
    both = sorted(set.intersection(*(set(validated[rt]) for rt in RUNTIMES))) \
        if RUNTIMES else []
    return {
        "story": "O1 and A13 -- the interval estimator, its block length and "
                 "effective sample size, spec-calibration-records",
        "what_o1_asked_for":
            "a justified estimator for the prospective segments, with its "
            "block length derived from the measured decorrelation of that "
            "runtime's own controls and a coverage check: a simulation on "
            "control data with a known injected shift, confirming the nominal "
            "95% interval covers at about 95%. An interval whose coverage is "
            "unverified is not evidence",
        "estimator": {
            "name": "moving-block bootstrap on both segments",
            "statistic": "`witness.hl_shift`, called rather than restated",
            "confidence": CONFIDENCE,
            "replicates": REPLICATES,
            "both_segments_resampled":
                "pre AND during, each with its own blocks. Resampling only "
                "the pre segment is what made the twelve historical "
                "intervals degenerate, and O1 withdrew them for it",
            "determinism":
                "a re-declared numerical-recipes LCG, seeded, with rejection "
                "sampling so a block start is unbiased. Pinned against "
                "`trace-replay/gen-trace.py`'s own class by a case that "
                "executes both and compares 1,000 draws",
        },
        "block_length": {
            "rule": BLOCK_RULE,
            "truncation_rule": TRUNCATION_RULE,
            "why_declared":
                "tau is underdetermined without a truncation rule, and a "
                "Sokal window carries a tuning constant. A constant chosen "
                "after seeing these four series is retrospective fitting, so "
                "the initial positive sequence is used and its known "
                "direction of error is published instead",
            "minimum_blocks": MIN_BLOCKS,
            "refusals":
                "a block longer than its segment, and a segment admitting "
                "fewer than the floor of distinct block starts. These are "
                "O1's withdrawal as code: they fire on the historical "
                "segment sizes rather than being stepped around",
        },
        "effective_sample_size": {
            "definition": "n_eff = n / tau",
            "required_by_a13": N_EFF_REQUIRED,
            "direction_of_error":
                "the truncation rule understates tau, so every n_eff here is "
                "an UPPER bound on the information the segment carries. A "
                "requirement unmet at an upper bound is unmet",
        },
        "coverage_check": {
            "design":
                "control data, a known additive shift of %g MME injected "
                "into the during segment, and the fraction of nominal %g "
                "intervals covering it, with an exact two-sided "
                "Clopper-Pearson interval on that fraction"
                % (COVERAGE_SHIFT_IN_MME, CONFIDENCE),
            "trials_per_point": COVERAGE_TRIALS,
            "two_criteria_reported":
                "CALIBRATED (`covers_nominal`) is two-sided -- the exact "
                "interval on the coverage fraction contains 0.95 -- and "
                "OVER-coverage fails it. CONSERVATIVE "
                "(`at_least_nominal`) is one-sided: coverage is at least "
                "0.95. The validity domain below is the CONSERVATIVE one, "
                "because what it licenses is a rung DISJOINTNESS verdict, "
                "where a too-wide interval can only fail to separate two "
                "rungs and never separate two that overlap. Both are "
                "recorded for every point so no reader can take conservative "
                "for calibrated",
            "what_conservative_does_not_license":
                "any statement of the form `the delivered effect is X plus "
                "or minus Y at 95%`. A conservative interval's width is not "
                "a 95% width, and O1.2's equivalence procedure -- placing an "
                "effect WHOLLY INSIDE a bound -- needs a calibrated interval "
                "rather than a wide one, so it stays unresolved",
            "leave_one_control_out":
                "the block length for a fold comes from the OTHER control, "
                "never from the series coverage is measured on. With two "
                "controls per runtime, deriving b from the graded series "
                "would tune the estimator to its own test",
            "during_ladder": list(DURING_LADDER),
            "why_a_ladder":
                "the historical during segment is first, so the record "
                "carries the degeneracy as a measured refusal rather than as "
                "prose, and the rest climb because A13 asks for an n_eff the "
                "historical size cannot reach. What the ladder answers is "
                "which segment length WOULD serve",
        },
        "per_runtime": {rt: {
            "controls": recs[rt]["controls"],
            "series_length": recs[rt]["series_length"],
            "decorrelation": recs[rt]["decorrelation"],
            "MME_ms": recs[rt]["MME_ms"],
            "shift_ms": recs[rt]["shift_ms"],
            "mme_is_provisional": recs[rt]["mme_is_provisional"],
            "validated_during_lengths": validated[rt],
            "folds": recs[rt]["folds"],
        } for rt in RUNTIMES},
        "validated_for_both_runtimes": both,
        "o1_status": o1_status(validated, both),
        "every_figure_is_provisional":
            "the injected shift is one MME and MME is PROVISIONAL for Story "
            "10.4b's NOT ESTABLISHED, so the coverage figures are coverage "
            "AT A PROVISIONAL SHIFT. The estimator's calibration does not "
            "depend on the shift's size, but the figures below are reported "
            "at this one and inherit its reason verbatim",
        "regenerate_when":
            "a control is added or the corpus changes. The decorrelation is "
            "measured from the controls' own series, so this artifact's "
            "content hash moves with them",
    }


def o1_status(validated, both):
    """What O1 item 1 does and does not now have, read off the measurements."""
    done = bool(both)
    return {
        "item": "O1.1 -- a justified estimator with a derived block length "
                "and a verified coverage check",
        "status": "RESOLVED, with a stated validity domain" if done
                  else "NOT RESOLVED",
        "estimator_exists": True,
        "block_length_derived": True,
        "coverage_measured": True,
        "validated_during_lengths_per_runtime": validated,
        "validated_for_both_runtimes": both,
        "what_this_does_not_restore":
            "nothing historical. The twelve withdrawn intervals stay "
            "withdrawn: they were computed at a during segment of %d, which "
            "this module refuses, and no figure here is computed at that "
            "size" % witness.DURING_SAMPLES,
        "what_it_unblocks":
            ("rung separation can be evaluated once a sweep records "
             "delivered-effect intervals at a during segment of at least %d "
             "samples. Below that length this estimator is not validated and "
             "`rungs.rung_separation` must stay UNDECIDABLE"
             % both[0]) if done else
            "nothing yet: no during-segment length on the measured ladder "
            "covers nominally for both runtimes, so no interval from this "
            "estimator is evidence and rung separation stays UNDECIDABLE",
        "o1_items_still_open":
            "O1.2, the equivalence procedure, and O1.3, the statement of "
            "what the historical arm supports. Neither is an interval "
            "estimator and neither is resolved here",
    }


def render(reg):
    out = []
    w = out.append
    w("# The interval estimator, its block length, and effective sample "
      "size\n")
    w("*Generated by `estimator.py --write`. Do not edit: "
      "`check-calibration` regenerates it and compares.*\n")
    w("Content hash `%s`.\n" % reg["registration"]["content_sha256"])

    st = reg["o1_status"]
    w("## O1.1: %s\n" % st["status"])
    w("*What O1 asked for:* %s.\n" % records.sentence(reg["what_o1_asked_for"]))
    w("*What this does not restore:* %s.\n"
      % records.sentence(st["what_this_does_not_restore"]))
    w("*What it unblocks:* %s.\n" % records.sentence(st["what_it_unblocks"]))
    w("*Still open:* %s.\n" % records.sentence(st["o1_items_still_open"]))

    w("## Measured dependence\n")
    w("Both O1's block length and A13's `n_eff` reduce to one measurement: "
      "the integrated autocorrelation time of each control's own series, "
      "under the **%s** rule.\n" % reg["block_length"]["truncation_rule"])
    w("| runtime | control | rho(1) | tau | truncated at lag | n_eff over the "
      "whole %d-sample series |" % _series_len(reg))
    w("|---|---|---|---|---|---|")
    for rt in sorted(reg["per_runtime"]):
        for rid, d in sorted(reg["per_runtime"][rt]["decorrelation"].items()):
            w("| %s | `%s` | %.3f | %.2f | %d | %.1f |"
              % (rt, rid, d["rho_1"], d["tau"], d["truncated_at_lag"],
                 d["n_eff_at_series_length"]))
    w("")
    w("*Direction of error:* %s.\n"
      % records.sentence(reg["effective_sample_size"]["direction_of_error"]))

    w("## Coverage, per during-segment length\n")
    w("%s. %s.\n" % (records.sentence(reg["coverage_check"]["design"]),
                     records.sentence(
                         reg["coverage_check"]["leave_one_control_out"])))
    for rt in sorted(reg["per_runtime"]):
        block = reg["per_runtime"][rt]
        w("### `%s`\n" % rt)
        w("| during n | n_eff | n_eff >= %d | block | within-placement "
          "coverage | drift-aware coverage | exact %g%% interval | "
          "calibrated | conservative |"
          % (reg["effective_sample_size"]["required_by_a13"],
             100 * reg["estimator"]["confidence"]))
        w("|---|---|---|---|---|---|---|---|---|")
        for fold in block["folds"]:
            for p in fold["points"]:
                if p.get("refused"):
                    w("| %d | %.2f | %s | %d | *refused:* `%s` | — | — | — "
                      "| — |"
                      % (p["during_n"], p["n_eff"],
                         "yes" if p["meets_n_eff_requirement"] else "no",
                         p["block_length"], p["refused"]))
                    continue
                a = p["drift_aware"]
                w("| %d | %.2f | %s | %d | %.3f | %.3f | %.3f – %.3f | %s "
                  "| %s |"
                  % (p["during_n"], p["n_eff"],
                     "yes" if p["meets_n_eff_requirement"] else "no",
                     p["block_length"], p["coverage"], a["coverage"],
                     a["coverage_lower"], a["coverage_upper"],
                     "yes" if a["covers_nominal"] else "no",
                     "**yes**" if a["at_least_nominal"] else "no"))
        w("")
        w("*Validated during-segment lengths for `%s`:* %s.\n"
          % (rt, ", ".join(str(n) for n in block["validated_during_lengths"])
             or "**none**"))

    w("## What is validated\n")
    w("*Criteria:* %s.\n"
      % records.sentence(reg["coverage_check"]["two_criteria_reported"]))
    w("*What conservative does not license:* %s.\n"
      % records.sentence(
          reg["coverage_check"]["what_conservative_does_not_license"]))
    w("*Both runtimes:* %s.\n"
      % (", ".join(str(n) for n in reg["validated_for_both_runtimes"])
         or "**no during-segment length on this ladder**"))
    w("*Refusals:* %s.\n" % records.sentence(reg["block_length"]["refusals"]))
    w("**%s.**\n" % records.sentence(reg["every_figure_is_provisional"]))
    w("*Regenerate when:* %s.\n" % records.sentence(reg["regenerate_when"]))
    return "\n".join(out) + "\n"


def _series_len(reg):
    """The control series' length, read from the records.

    Every committed control is the same length -- a run is the registered
    duration at the registered rate -- and a mixture would make one column
    header false, so a disagreement is refused rather than averaged.
    """
    seen = set()
    for rt in sorted(reg["per_runtime"]):
        seen.update(reg["per_runtime"][rt]["series_length"].values())
    if len(seen) != 1:
        raise Refusal(
            "a_coverage_record_is_missing_for_a_runtime",
            "the controls are not all one length (%s), so no single series "
            "length can head the n_eff column" % sorted(seen))
    return seen.pop()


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


if __name__ == "__main__":
    sys.exit(main())
