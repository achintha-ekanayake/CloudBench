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
import argparse
import math
import os
import statistics
import sys
import textwrap

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import classify_instability  # noqa: E402
import records  # noqa: E402
import regime  # noqa: E402

HERE = os.path.dirname(os.path.abspath(__file__))
DOCUMENT = os.path.join(HERE, "WITNESS.md")
RUNTIMES_WITH_AN_AXIS = ("go", "python")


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


# --- the generated document ------------------------------------------------
#
# WITNESS.md is GENERATED from this module, like RECORDS.md, VALIDATION-PLAN.md
# and RUNGS.md. It was hand-written until the generator below was added, and a
# hand-written document drifts: an earlier draft of its header claimed to be
# generated when nothing generated it, and its margin sentence claimed S bound
# "by more than an order of magnitude" when the measured ratios are 4.91x and
# 2.58x. Every figure in the measured-values table now comes from
# `within_run_floor`, `between_run_floor` and `mme` at render time, so a figure
# cannot be stale: the bare invocation refuses a document that differs from
# what the module renders.
#
# No `witness.json` and no content hash: the requirement is a reproducibly
# generated document, and a registered artifact would be a second thing to keep
# in step.

# The proposal's own figures for F, kept so the discrepancy section can state
# both sides. DECLARED, not measured -- they are what the sprint change
# proposal says, and the whole point of the section is that this module does
# not reproduce them.
PROPOSAL_PLACEMENTS_PER_RUNTIME = 172
PROPOSAL_PLACEMENTS_PER_RUN = 86
PROPOSAL_F = {"go": 0.000376, "python": 0.006245}

# Story 10.4b's outcome, cited rather than measured here: this module reads no
# diagnostic run. `PROVISIONAL_REASON` above carries the attempt count in the
# sentence every MME travels with; these two are for the prose that explains
# it.
REGIME_B_ATTEMPTS = 24
CANDIDATE_PREDICTOR_FIELDS = 18

# The retired margin claim, quoted inside its own retraction. It appears in the
# document exactly once, bound to the denial: asserting it merely absent would
# be satisfied by deleting the correction.
RETIRED_MARGIN_CLAIM = "by more than an order of magnitude in each case"

# The 10.4c status table. Declarations, not measurements -- each row is a
# statement about what shipped. The two rows Story 10.4d corrected carry the
# superseded reading as well as the current one, so the correction is readable
# rather than silent.
STATUS_ROWS = [
    ("The effect witness (HL shift)", "**implemented**",
     "A pure function. Graded against hand-computed synthetic series, "
     "including the case that discriminates it from a difference of means."),
    ("`F(R)`, the within-run floor", "**measured**",
     "The two admissible negative controls per runtime already exist."),
    ("`S(R)`, the between-run floor", "**measured**",
     "The %(clean)s admissible clean runs per runtime already exist."),
    ("`MME(R) = max(F, S)`", "**measured, PROVISIONAL**",
     "See below. The value computes; it cannot be finalised."),
    ("The magnitude axis (P1)",
     "**declared at 10.4c, implemented at 10.4d**",
     "This row read a bare **implemented** until Story 10.4d, and it "
     "overstated what had shipped: the UNIT was declared and no function "
     "divided the witness by the MME, so every rung magnitude in the "
     "repository was still an offered-req/s literal in "
     "`run-instability-ladder.sh`. `witness.magnitude_in_mme_units` is that "
     "function, and `rungs.py` calls it."),
    ("The floor **definition** (P3)", "declarable",
     "A definition needs no run."),
    ("A floor **value** (P3)", "**blocked**",
     "Needs the ladder -- Story 10.4e."),
    ("`calibration-run` as a run class", "**added at 10.4d**",
     "This row read **blocked, by choice** until Story 10.4d, on the grounds "
     "that an unused class would put a member in the exclusivity rules that "
     "no run carries and no case could exercise. That is true of the "
     "exclusivity rule and false of everything else: the two sites that "
     "`KeyError` on a fourth class -- `run_corpus`'s terminal map and "
     "`_corpus_index`'s corpus tuple -- are reachable from a synthetic record "
     "with no cluster, and were the actual defect. No calibration run exists; "
     "the class is declared and has no member on disk."),
    ("The calibration sweep, the response curve", "**blocked**",
     "Live runs -- 10.4d, deferred 2026-12-26 (ledger entry 142). **AC-4 is "
     "UNMET**; see `RUNGS.md`."),
]


def _fill(text, bullet=""):
    """One paragraph, wrapped deterministically at 79 columns.

    The prose is stored unwrapped and wrapped here, so a reworded sentence
    re-flows instead of leaving a ragged line for someone to tidy by hand --
    which is how a generated document starts being edited.
    """
    # break_on_hyphens=False, because the default splits `check-calibration`
    # across a line break inside its own backticks, and a reader copying the
    # identifier gets half of it. break_long_words=False for the same reason.
    return textwrap.fill(text, width=79, initial_indent=bullet,
                         subsequent_indent=" " * len(bullet),
                         break_on_hyphens=False, break_long_words=False)


# Small numbers are spelled, because "more than 2 controls" reads as a
# placeholder where "more than two controls" reads as a sentence. Only the
# counts the prose spells out are here; every figure in the measured-values
# table stays a numeral.
_SPELLED = {1: "one", 2: "two", 3: "three"}


def _spell(n):
    return _SPELLED.get(n, str(n))


def _and_list(parts):
    """`a`, `b` and `c` -- an English list, not a comma-joined one."""
    parts = list(parts)
    if len(parts) < 2:
        return "".join(parts)
    return "%s and %s" % (", ".join(parts[:-1]), parts[-1])


def measured_values(runtimes=RUNTIMES_WITH_AN_AXIS):
    """Every figure the document publishes, measured now.

    One call per runtime through `mme`, which calls `within_run_floor` and
    `between_run_floor`. Nothing in the renderer may type a figure: a typed
    one survives a change to the corpus, which is exactly the drift this
    generator exists to stop.
    """
    return [mme(rt) for rt in runtimes]


def render(runtimes=RUNTIMES_WITH_AN_AXIS):
    """The whole of WITNESS.md, from this module's measured values and
    declarations."""
    rows = measured_values(runtimes)
    by_runtime = {m["runtime"]: m for m in rows}
    clean = records.admissible_runs(records.CORPUS_CLEAN)
    clean_counts = sorted({len(clean.get(rt, [])) for rt in runtimes})
    clean_text = (str(clean_counts[0]) if len(clean_counts) == 1
                  else "%d-%d" % (clean_counts[0], clean_counts[-1]))
    go_f = by_runtime[runtimes[0]]["F_detail"]

    out = []
    w = out.append

    w("# The effect witness and the minimum meaningful effect\n")
    w(_fill(
        "Story 10.4c, P1/P2. **Generated by `witness.py --write`. Do not "
        "edit: `check-calibration` regenerates it and compares.** Every "
        "figure in the measured-values table is read from `within_run_floor`, "
        "`between_run_floor` and `mme` at render time, and "
        "`test_witness.py` -- in `make verify` via `check-calibration` -- "
        "grades the generator and asserts the retired claims retired. An "
        "earlier draft of this document was hand-written, and a later one "
        "said so in a header that then had to be corrected twice; the "
        "document is now reproducible from the module instead.") + "\n")
    w(_fill(
        "The rung declarations built on this axis are in **`RUNGS.md`** "
        "(`rungs.py`), which is generated the same way. Read it before "
        "quoting anything about a rung: **AC-4 is UNMET**, no sweep has been "
        "run, and rung separation is `UNDECIDABLE` for want of a validated "
        "interval estimator.") + "\n")

    w("## What is implementable from existing evidence, and what is not\n")
    w(_fill(
        "The user asked which parts of 10.4c can be implemented and verified "
        "using existing evidence and synthetic tests. The answer, item by "
        "item:") + "\n")
    w("| 10.4c item | status | why |")
    w("|---|---|---|")
    for item, status, why in STATUS_ROWS:
        w("| %s | %s | %s |" % (item, status, why % {"clean": clean_text}))
    w("")

    w("## Measured values\n")
    w("| runtime | F(R) | S(R) | MME(R) | binding term |")
    w("|---|---|---|---|---|")
    for m in rows:
        w("| %s | %.6f ms | %.6f ms (regime %s, n=%d) | **%.6f ms** | %s, %s |"
          % (m["runtime"], m["F"], m["S"], m["S_detail"]["regime"],
             m["S_detail"]["n"], m["MME"], m["binding_term"],
             m["binding_reading"]))
    w("")
    bindings = sorted({m["binding_reading"] for m in rows})
    w(_fill(
        "%s runtime%s bound by the **%s** term: MME is set by run-to-run "
        "variation of the published figure, not by within-run wobble."
        % ("Both" if len(rows) == 2 else "Every",
           "s are" if len(rows) == 2 else " is",
           "/".join(bindings))) + "\n")

    margins = _and_list(
        "**%.2fx** for `%s`" % (m["S"] / m["F"], m["runtime"]) for m in rows)
    w(_fill(
        "**By how much S binds, stated as the measured ratio.** `S/F` is %s. "
        "An earlier draft of this document said S bound \"%s\"; it does not, "
        "and `python`'s margin is not even half an order. The correction "
        "changes no figure above -- S still binds both runtimes, which is the "
        "claim the next section rests on -- but the margin is now the number "
        "rather than a word, and "
        "`test_the_margin_by_which_S_binds_is_not_an_order_of_magnitude` "
        "fails if the retired wording returns."
        % (margins, RETIRED_MARGIN_CLAIM)) + "\n")

    w(_fill(
        "The negative controls F is measured over are selected by **what each "
        "run's own record declares** -- `intervention-control` at "
        "`magnitude-0`, read through `classify_instability._declared`, the "
        "same reader the ladder's intervention verification uses. Not by "
        "`\"control0\"` appearing in the run id: that is a naming convention, "
        "it admits any future run whose id happens to contain the substring, "
        "and it misses a control named anything else. A run declaring "
        "`intervention-control` at a non-zero magnitude is refused rather "
        "than pooled into the undisturbed wobble F is made of.") + "\n")

    smaller = [m for m in rows
               if m["S_detail"]["n"] == min(d["S_detail"]["n"] for d in rows)]
    w(_fill(
        "`S(R)` takes the **largest** regime spread, not the spread of the "
        "regime with more runs -- picking by *n* is the retrospective "
        "selection the proposal removed. For `%s` that means regime %s at "
        "*n*=%d, the **smaller** regime, and the test asserts the discarded "
        "regime is the larger one so the case actually discriminates. A range "
        "is not comparable across regimes of different *n*, so a smaller "
        "regime's spread is reported as a **lower bound** on its true spread."
        % (smaller[0]["runtime"], smaller[0]["S_detail"]["regime"],
           smaller[0]["S_detail"]["n"])) + "\n")

    w("## Two things that do not match the proposal\n")
    per_run = sorted(set(go_f["placements_per_run"].values()))
    series = sorted({len(records._comparable_series(rid))
                     for rid in go_f["placements_per_run"]})
    w(_fill(
        "**1. F's placement count.** The proposal states %d sham values per "
        "runtime from %d placements across two controls. The committed "
        "controls carry **%d** comparable samples each, which at the declared "
        "%d-pre/%d-during sizes gives **%d** placements per run and **%d** "
        "per runtime. %d implies a %d-sample series that is not in the "
        "records. The recomputed F values are therefore %s, against the "
        "proposal's %s."
        % (PROPOSAL_PLACEMENTS_PER_RUNTIME, PROPOSAL_PLACEMENTS_PER_RUN,
           series[0], PRE_SAMPLES, DURING_SAMPLES, per_run[0],
           go_f["placements"], PROPOSAL_PLACEMENTS_PER_RUN,
           PROPOSAL_PLACEMENTS_PER_RUN + PRE_SAMPLES + DURING_SAMPLES - 1,
           _and_list("**%.6f** (%s)" % (m["F"], m["runtime"])
                     for m in rows),
           _and_list("%g" % PROPOSAL_F[m["runtime"]] for m in rows))))
    w("")
    w(_fill(
        "**This moves no published figure**, because F is not the binding "
        "term for either runtime -- MME is `max(F, S)`, and S binds both "
        "under the **proposal's** F (%s) exactly as it does under the "
        "recomputed one, so `max(F, S)` is the same figure either way. That "
        "conclusion rests on the ordering, not on the size of the gap: the "
        "margins are %s, and "
        "`test_the_f_discrepancy_still_moves_no_published_figure` asserts the "
        "ordering under both sets of F values. The discrepancy is recorded "
        "rather than reconciled, because reconciling it means deciding which "
        "%d of %d samples the proposal used, and nothing in the records says."
        % (_and_list("%g" % PROPOSAL_F[m["runtime"]] for m in rows),
           _and_list("%.2fx" % (m["S"] / m["F"]) for m in rows),
           PROPOSAL_PLACEMENTS_PER_RUN + PRE_SAMPLES + DURING_SAMPLES - 1,
           series[0])) + "\n")

    w(_fill(
        "**2. F is not a test.** The proposal already withdrew the "
        "\"one-sided test at ~5%%\" reading. `within_run_floor` publishes "
        "`is_a_test: %s`, the control count, the placement count and the "
        "**%s** between-run degree of freedom two controls leave. No error "
        "rate is claimed. Restoring a test claim needs more than %s controls "
        "and the coverage work in `COVERAGE.md`."
        % (go_f["is_a_test"],
           _spell(go_f["between_run_degrees_of_freedom"]),
           _spell(go_f["controls"]))) + "\n")

    w("## Why MME cannot be finalised\n")
    w(_fill("The proposal made MME provisional pending I2:") + "\n")
    w("> if I2 shows the regime shift is a measurement artifact rather than a "
      "change\n> in the service, S(R) is measuring the artifact and must be "
      "re-derived\n")
    w(_fill(
        "**Story 10.4b ran that investigation and returned NOT ESTABLISHED.** "
        "Regime %s was never reached in %d attempts, so the shift was neither "
        "reproduced nor refuted, and all %d candidate predictor fields were "
        "untestable for want of a second regime to separate."
        % (regime.REGIME_B, REGIME_B_ATTEMPTS,
           CANDIDATE_PREDICTOR_FIELDS)) + "\n")
    w(_fill(
        "S(R) is the largest within-regime range of the published figure. For "
        "`%s` it is measured **inside regime %s** -- the very regime whose "
        "status is unsettled. So S may be measuring an artifact and may be "
        "measuring a real change, and nothing in the repository can currently "
        "tell them apart."
        % (smaller[0]["runtime"], smaller[0]["S_detail"]["regime"])) + "\n")
    w(_fill(
        "MME is therefore reported as **PROVISIONAL with that reason "
        "attached**. It is not defaulted, not quietly finalised, and not "
        "re-derived on an assumption about which way I2 would have gone. A "
        "later story that finalises MME without settling the regime question "
        "has reintroduced the hole, and "
        "`test_every_mme_is_provisional_and_says_why` fails if the reason is "
        "dropped.") + "\n")

    w("## Unresolved limitations, stated plainly\n")
    limits = [
        "**MME is provisional** for the reason above, and every figure "
        "derived from it inherits that.",
        "**F rests on %s controls**, so its between-run component has %s "
        "degree of freedom."
        % (_spell(go_f["controls"]),
           _spell(go_f["between_run_degrees_of_freedom"])),
        "**F does not reproduce the proposal's figures**, for the reason "
        "above.",
        "**S binds by %s**, not by an order of magnitude. The ordering is "
        "what the argument above needs, and it holds; the margin is narrower "
        "than the first draft claimed."
        % _and_list("%.2fx" % (m["S"] / m["F"]) for m in rows),
        "**No detection floor exists.** The definition is available; "
        "establishing a value needs 10.4d and 10.4e.",
        "**`%s`'s S is measured at *n*=%d** and is a lower bound on that "
        "regime's true spread."
        % (smaller[0]["runtime"], smaller[0]["S_detail"]["n"]),
        "**The magnitude axis is a function with nothing measured on it.** "
        "`magnitude_in_mme_units` ships and is called, and the three rung "
        "targets it carries are computed -- but no calibration sweep has been "
        "run, so no actuator setting has been calibrated to any of them and "
        "no delivered effect has been placed on the axis. **AC-4 is UNMET**; "
        "see `RUNGS.md`.",
        "**Rung separation is `UNDECIDABLE` and blocks acceptance.** It is a "
        "statement about intervals and no validated interval estimator "
        "exists (O1). An absent estimator is never read as a separated rung.",
        "**%s have no magnitude axis at all**, because S(R) needs two "
        "admissible clean runs inside one regime and neither runtime has "
        "them. No rung target is declarable for either."
        # Which runtimes those are is READ FROM THE CORPUS, not typed: a
        # runtime is without an axis exactly when it has clean runs and no
        # regime with two of them, which is a fact about the runs on disk.
        % _and_list("`%s`" % rt for rt in sorted(set(clean) - set(runtimes))),
    ]
    for item in limits:
        w(_fill(item, bullet="- "))
    return "\n".join(out) + "\n"


def report(out=None, runtimes=RUNTIMES_WITH_AN_AXIS):
    # `out=sys.stdout` as a DEFAULT binds the stream at import, so
    # `contextlib.redirect_stdout` around a call that omits `out` captures
    # nothing and the summary leaks past the harness. Resolved per call.
    out = sys.stdout if out is None else out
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


def committed_document():
    with open(DOCUMENT) as fh:
        return fh.read()


def main(argv=None):
    """The regenerate-or-refuse gate, exactly as `rungs.py`'s is.

    BARE is the gate: `python3 witness.py` compares the committed WITNESS.md
    against `render()` and exits non-zero naming `--write` when they differ.
    The human summary `report()` prints is still reachable, on `--summary`,
    so nothing that calls `report()` loses it -- but it is not what the
    Makefile runs, because a summary cannot refuse a stale document.
    """
    ap = argparse.ArgumentParser(description="the effect witness and the "
                                             "minimum meaningful effect")
    ap.add_argument("--write", action="store_true",
                    help="regenerate WITNESS.md from this module")
    ap.add_argument("--summary", action="store_true",
                    help="print the human summary instead of checking the "
                         "document")
    args = ap.parse_args(argv)

    if args.summary:
        report()
        return 0

    rendered = render()
    if args.write:
        with open(DOCUMENT, "w") as fh:
            fh.write(rendered)
        print("wrote WITNESS.md")
        return 0

    if committed_document() != rendered:
        print("WITNESS.md is not what the tool renders: regenerate it with "
              "--write", file=sys.stderr)
        return 1
    rows = measured_values()
    print("ok  witness: %s, every MME PROVISIONAL"
          % ", ".join("%s MME=%.6f ms (%s binds)"
                      % (m["runtime"], m["MME"], m["binding_term"])
                      for m in rows))
    return 0


if __name__ == "__main__":
    sys.exit(main())
