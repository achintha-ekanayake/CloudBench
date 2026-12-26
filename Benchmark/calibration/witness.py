#!/usr/bin/env python3
"""Story 10.4c, P1/P2: the effect witness and the minimum meaningful effect.

The witness answers "how big was the delivered p95 level shift", on a single
magnitude axis both calibration and validation use, in units of the runtime's
minimum meaningful effect. It is NOT either gate's statistic: nothing here
reads a threshold, so the axis cannot be circular with the thing under test.

    MME(R) = max( F(R), S(R) )

      F(R)  the 95th percentile of |HL shift| over sham injections slid
            across R's ADMISSIBLE negative controls -- the within-run floor.
      S(R)  the largest full range of mean selected-window p95 across R's
            admissible clean runs WITHIN ANY SINGLE REGIME -- the
            between-run floor.

The maximum, because a non-firing gate is only fairly called a miss if the
disturbance exceeded both ordinary within-run wobble and ordinary
between-run variation.

WHAT IS MEASURED HERE AND WHAT IS NOT
-------------------------------------
Everything in this module is computed from runs that already exist. No new
run is needed and none may be started from here. What it CANNOT do is
finalise MME, for a reason Story 10.4b settled in the negative:

    The sprint change proposal made MME provisional pending I2 -- "if I2
    shows the regime shift is a measurement artifact rather than a change in
    the service, S(R) is measuring the artifact and must be re-derived".

    Story 10.4b ran that investigation and returned NOT ESTABLISHED: regime
    B was never reached in 24 attempts, so the shift was neither reproduced
    nor refuted, and all 18 candidate predictor fields were untestable.

So S(R) may be measuring an artifact and may be measuring a real change, and
nothing in the repository can currently tell them apart. MME is therefore
reported as PROVISIONAL with that reason attached -- not defaulted, not
quietly finalised, and not re-derived on an assumption.
"""
import math
import os
import statistics
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import classify_instability  # noqa: E402
import records  # noqa: E402
import regime  # noqa: E402


# Segment sizes, fixed by the proposal and NOT tuned here: the sham
# comparison is only size-matched if the sham segments are exactly the sizes
# the real injections had.
PRE_SAMPLES = 100
DURING_SAMPLES = 15

PROVISIONAL_REASON = (
    "S(R) is the largest within-regime range of the published figure, and "
    "Story 10.4b returned NOT ESTABLISHED on whether the regime shift is a "
    "measurement artifact or a change in the service -- regime B was never "
    "reached in 24 attempts. Until that is settled S(R) may be measuring an "
    "artifact, so MME cannot be finalised."
)


class Refusal(Exception):
    """Raised rather than returning a figure that would be wrong."""

    def __init__(self, key, detail=""):
        super().__init__("%s: %s" % (key, detail) if detail else key)
        self.key = key
        self.detail = detail


REFUSAL_KEYS = (
    "a_segment_is_shorter_than_the_declared_size",
    "a_percentile_of_an_empty_series_is_undefined",
    "a_runtime_has_no_admissible_negative_control",
    "a_runtime_has_no_admissible_clean_run",
    "a_regime_carries_fewer_than_two_runs",
    "the_series_is_too_short_for_one_placement",
    "a_negative_control_declares_a_non_zero_magnitude",
    "a_measured_mme_is_for_another_runtime",
    "an_mme_is_not_a_positive_number",
)

# What a negative control DECLARES. The ladder writes `intervention-control`
# and `magnitude-0` into the run's own conditions, and those two tokens are
# the selector -- see _control_ids for why the run id is not one.
CONTROL_INTERVENTION = "control"
CONTROL_MAGNITUDE = 0.0


def percentile(values, pct):
    """Exact nearest-rank, the convention profiles/README.md declares.

    rank = ceil(pct/100 * n), computed without floating point so the rank is
    exact. Not interpolated: an interpolated percentile of 172 dependent
    sham values would invent precision the placements do not carry.
    """
    if not values:
        raise Refusal("a_percentile_of_an_empty_series_is_undefined")
    if not 0 < pct <= 100:
        raise ValueError("percentile %r is outside (0, 100]" % pct)
    n = len(values)
    rank = -((-pct * n) // 100)
    return sorted(values)[int(rank) - 1]


def hl_shift(pre, during):
    """Hodges-Lehmann shift: the median of all pairwise during-minus-pre
    differences.

    Chosen over a difference of means because the selected-window series is
    a bounded positive latency with occasional excursions, and the median of
    pairwise differences is not moved by one of them. It is a location shift
    of the DURING segment relative to the PRE segment, signed.
    """
    if len(pre) < 1 or len(during) < 1:
        raise Refusal("a_segment_is_shorter_than_the_declared_size",
                      "pre=%d during=%d" % (len(pre), len(during)))
    diffs = [d - p for d in during for p in pre]
    return statistics.median(diffs)


def sham_placements(series, pre_n=PRE_SAMPLES, during_n=DURING_SAMPLES):
    """|HL| at every placement of a size-matched sham injection.

    The sham slides one sample at a time: for each offset the `pre_n`
    samples before it are the pre segment and the `during_n` samples from it
    are the during segment. Nothing is injected -- the run is undisturbed --
    so each value is the wobble an untouched run of this runtime exhibits at
    exactly the segment sizes the real injections used.
    """
    need = pre_n + during_n
    if len(series) < need:
        raise Refusal("the_series_is_too_short_for_one_placement",
                      "have %d, need %d" % (len(series), need))
    out = []
    for i in range(pre_n, len(series) - during_n + 1):
        out.append(abs(hl_shift(series[i - pre_n:i], series[i:i + during_n])))
    return out


def _control_ids(runtime):
    """This runtime's admissible negative controls, from the instability
    corpus, selected by what each run's OWN record declares.

    Admissibility is accept_run's verdict via records, never re-derived here.
    Membership is the run's declared intervention, never its id: `"control0"
    in run_id` is a naming convention, not a condition. It admits any future
    run whose id happens to contain that substring, and misses a control
    named anything else -- the same substring-for-token mistake
    records.RUN_MARKERS records the cost of, and the one
    records.campaign_attempt matches whole tokens to avoid.

    The declaration is read through classify_instability._declared, the same
    reader the ladder's own intervention verification uses, so the selector
    and the verifier cannot drift apart. A run declaring `intervention-
    control` at a magnitude that is not zero is a contradiction -- a control
    injects nothing -- and is refused rather than quietly pooled into the
    undisturbed wobble F is made of.
    """
    ids = records.admissible_runs(records.CORPUS_INSTABILITY, runtime)
    out = []
    for rid in ids:
        kind, mag, _ = classify_instability._declared(records._run_record(rid))
        if kind != CONTROL_INTERVENTION:
            continue
        if mag is not None and float(mag) != CONTROL_MAGNITUDE:
            raise Refusal("a_negative_control_declares_a_non_zero_magnitude",
                          "run %r declares intervention-%s at magnitude-%s; a "
                          "negative control injects nothing" % (rid, kind, mag))
        out.append(rid)
    return out


def within_run_floor(runtime):
    """F(R): the 95th percentile of |HL| over sham placements.

    Reported with the number of controls and placements it rests on, because
    with two controls the between-run component of this estimate has ONE
    degree of freedom. The proposal already withdrew the "one-sided test at
    ~5%" reading of F for exactly that reason; this returns a measurement
    and makes no error-rate claim.
    """
    ids = _control_ids(runtime)
    if not ids:
        raise Refusal("a_runtime_has_no_admissible_negative_control", runtime)
    vals, per_run = [], {}
    for rid in ids:
        series = records._comparable_series(rid)
        p = sham_placements(series)
        per_run[rid] = len(p)
        vals.extend(p)
    return {"runtime": runtime, "F": percentile(vals, 95),
            "controls": len(ids), "placements": len(vals),
            "placements_per_run": per_run,
            "between_run_degrees_of_freedom": len(ids) - 1,
            "is_a_test": False}


def between_run_floor(runtime):
    """S(R): the largest full range of mean selected-window p95 within any
    single regime, over admissible clean runs.

    The LARGEST regime spread, not the spread of the regime with more runs:
    picking by n is the retrospective selection the proposal removed. A
    range is upward-biased in n, which is the conservative direction here --
    a larger MME makes a missed detection harder to claim, so the estimator
    errs against the gate's defender.
    """
    ids = records.admissible_runs(records.CORPUS_CLEAN, runtime)
    if not ids:
        raise Refusal("a_runtime_has_no_admissible_clean_run", runtime)
    by_regime = {}
    for rid in ids:
        v = regime.window_mean(rid)
        by_regime.setdefault(regime.classify(v, runtime), []).append(v)
    spreads = {}
    for reg, vals in by_regime.items():
        if len(vals) < 2:
            continue
        spreads[reg] = {"spread": max(vals) - min(vals), "n": len(vals)}
    if not spreads:
        raise Refusal("a_regime_carries_fewer_than_two_runs", runtime)
    winner = max(spreads, key=lambda r: spreads[r]["spread"])
    return {"runtime": runtime, "S": spreads[winner]["spread"],
            "regime": winner, "n": spreads[winner]["n"],
            "spreads": spreads,
            # A range is not comparable across regimes of different n, so a
            # smaller regime's spread is a LOWER bound on its true spread.
            "smaller_regimes_are_lower_bounds": True}


def mme(runtime):
    """MME(R) = max(F, S), with the binding term named and its provisionality
    carried rather than resolved."""
    f = within_run_floor(runtime)
    s = between_run_floor(runtime)
    value = max(f["F"], s["S"])
    return {"runtime": runtime, "MME": value,
            "F": f["F"], "S": s["S"],
            "binding_term": "S" if s["S"] >= f["F"] else "F",
            "binding_reading": ("between-run" if s["S"] >= f["F"]
                                else "within-run"),
            "F_detail": f, "S_detail": s,
            "provisional": True,
            "provisional_reason": PROVISIONAL_REASON}


def magnitude_in_mme_units(shift, runtime, measured=None):
    """THE MAGNITUDE AXIS (P1): a delivered effect, in units of the runtime's
    minimum meaningful effect.

    Story 10.4c declared this axis and `WITNESS.md` recorded it as
    implemented, but nothing divided the witness by the MME: `hl_shift` and
    `mme` both existed and no function joined them, so every rung magnitude
    in the repository was still an offered-req/s literal in shell
    (`run-instability-ladder.sh`'s `A_MAGNITUDES="20 40 80"`). This is that
    function, and it is CALLED -- `rungs.py` reads nothing else.

    `shift` is a signed HL shift in ms, as `hl_shift` returns it. The axis
    itself is UNSIGNED, because P3's "verified disturbance" condition is
    `|HL| >= MME`: a fall of one MME and a rise of one MME are the same
    distance from an undisturbed run. The signed ratio is published beside
    it so the direction stays readable -- an absolute value alone would make
    warm-up and saturation the same observation.

    `measured` lets a caller pass an MME it already has, so a sweep over
    several rungs of one runtime measures the corpus once instead of once a
    rung. It is not an override, and the check below is what makes that true:
    the only thing it may carry is the output of `mme` FOR THIS RUNTIME, and
    the provisionality below is read out of whatever it carries. Passing
    python's MME under `runtime="go"` returned a block labelled `go` carrying
    a figure nine times go's own -- precisely the mismatch a multi-rung sweep
    invites, since the caller holds one `measured` dict and loops.

    PROVISIONALITY TRAVELS. MME is provisional for Story 10.4b's NOT
    ESTABLISHED, so every magnitude on this axis is provisional for exactly
    that reason, carried verbatim rather than restated.
    """
    m = measured if measured is not None else mme(runtime)
    if m.get("runtime") != runtime:
        raise Refusal(
            "a_measured_mme_is_for_another_runtime",
            "`measured` carries runtime %r and the magnitude was asked for "
            "%r. `measured` is a cache, not an override: scaling one "
            "runtime's shift by another's MME publishes a magnitude in the "
            "wrong units under the right label"
            % (m.get("runtime"), runtime))
    # `not x > 0` is false for zero, for a negative, and for NaN, and the key
    # said "zero" for all three -- so a negative MME was reported as a zero
    # one. The key and detail now cover what the predicate covers.
    if not m["MME"] > 0:
        raise Refusal(
            "an_mme_is_not_a_positive_number",
            "runtime %r measures MME=%r, which is not a positive number. A "
            "magnitude axis in MME units needs one: at zero every shift "
            "reads as infinitely many units including a shift of nothing, a "
            "negative MME inverts the axis so a larger effect reads as a "
            "smaller magnitude, and NaN makes every comparison false so a "
            "ladder would silently grade as separated"
            % (runtime, m["MME"]))
    return {
        "runtime": runtime,
        "shift_ms": shift,
        "MME_ms": m["MME"],
        # The axis. Unsigned, for the reason in the docstring.
        "magnitude_mme_units": abs(shift) / m["MME"],
        "signed_mme_units": shift / m["MME"],
        "direction": ("rise" if shift > 0 else
                      "fall" if shift < 0 else "none"),
        "reads_a_threshold": False,
        "provisional": m["provisional"],
        "provisional_reason": m["provisional_reason"],
    }


def report(out=sys.stdout, runtimes=("go", "python")):
    print("EFFECT WITNESS AND MINIMUM MEANINGFUL EFFECT (Story 10.4c, P1/P2)",
          file=out)
    print("  Measured from runs that already exist. No new run is started.",
          file=out)
    print(file=out)
    rows = []
    for rt in runtimes:
        try:
            m = mme(rt)
        except Refusal as exc:
            print("  %-8s REFUSED %s" % (rt, exc.key), file=out)
            continue
        rows.append(m)
        print("  %-8s F=%.6f ms  S=%.6f ms (regime %s, n=%d)  MME=%.6f ms"
              % (rt, m["F"], m["S"], m["S_detail"]["regime"],
                 m["S_detail"]["n"], m["MME"]), file=out)
        print("           binding term: %s (%s); F rests on %d control(s), "
              "%d placement(s), %d between-run d.f."
              % (m["binding_term"], m["binding_reading"],
                 m["F_detail"]["controls"], m["F_detail"]["placements"],
                 m["F_detail"]["between_run_degrees_of_freedom"]), file=out)
    print(file=out)
    print("  EVERY MME ABOVE IS PROVISIONAL.", file=out)
    for line in _wrap(PROVISIONAL_REASON, 68):
        print("    " + line, file=out)
    print(file=out)
    print("  F is a MEASUREMENT, not a test: no error rate is claimed for "
          "it.", file=out)
    print("  With two controls its between-run component has one degree of",
          file=out)
    print("  freedom, which is why the proposal withdrew the ~5% reading.",
          file=out)
    return rows


def _wrap(text, width):
    words, line, out = text.split(), "", []
    for w in words:
        if len(line) + len(w) + 1 > width:
            out.append(line)
            line = w
        else:
            line = (line + " " + w).strip()
    if line:
        out.append(line)
    return out


def main(argv=None):
    report()
    return 0


if __name__ == "__main__":
    sys.exit(main())
