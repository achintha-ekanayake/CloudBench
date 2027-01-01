#!/usr/bin/env python3
"""Story 10.4d: the detection ladder's rungs, declared on the MME axis.

THE SWEEP IS NOT RUN. Nothing here starts a cluster, measures a rung or
publishes a floor. What ships is the set of DECLARATIONS a calibration sweep
would be graded by, implemented as called functions and graded on a checkout
with no cluster:

  * the magnitude axis, in units of the runtime's minimum meaningful effect
    (`witness.magnitude_in_mme_units`, called from here and not restated);
  * the three rung targets, at nominally 1x, 3x and 9x MME;
  * assignment by CALIBRATED NOMINAL TARGET, with assignment by measured
    effect refused rather than merely discouraged;
  * the retry limit and which verdicts a retry is permitted for;
  * adjacent-rung separation, and the state a rung pair is in when no
    validated interval estimator exists.

WHY THE MAGNITUDE AXIS NEEDED A FUNCTION AT ALL
-----------------------------------------------
Before this story a rung's magnitude existed only as an offered-req/s literal
in shell -- `run-instability-ladder.sh`'s `A_MAGNITUDES="20 40 80"` and
`B_MAGNITUDES="8 16 32"`. Offered req/s is an ACTUATOR SETTING, not a
delivered effect, and the 10.4b evidence shows the two are not monotonically
related: A40-r1 delivered 2.384x what A20-r2 did at half the nominal setting
up the ladder, so the rungs inverted in the quantity actually reaching the
detector. A ladder graded on the actuator is ungraded.

WHAT STATE A RUNG PAIR IS IN TODAY
----------------------------------
`UNDECIDABLE`, and acceptance is BLOCKED. Separation is a statement about two
INTERVALS, and the repository has no validated interval estimator: the
proposal's moving-block bootstrap was degenerate on the historical segments
(the block exceeded the 15-sample during segment, so only the pre segment
varied) and every interval resting on it is withdrawn. O1 requires a
justified estimator WITH a coverage check before any claim rests on one, so
`VALIDATED_INTERVAL_ESTIMATORS` is empty and `ADMITTED` is unreachable. An
absent estimator reads as undecided, never as a separated rung -- which is
the whole point of carrying the state rather than a boolean.
"""

import argparse
import json
import math
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import classify_instability  # noqa: E402
import estimator  # noqa: E402  -- O1.1's artifact, which fills the registry
import records  # noqa: E402
import regime  # noqa: E402
import validation_plan  # noqa: E402
import witness  # noqa: E402

HERE = os.path.dirname(os.path.abspath(__file__))
ARTIFACT = os.path.join(HERE, "rungs.json")
DOCUMENT = os.path.join(HERE, "RUNGS.md")


class Refusal(Exception):
    """Raised rather than returning a rung that is not graded."""

    def __init__(self, key, detail=""):
        super().__init__("%s: %s" % (key, detail) if detail else key)
        self.key = key
        self.detail = detail


REFUSAL_KEYS = (
    "a_rung_may_not_be_assigned_by_its_measured_effect",
    "a_rung_target_is_not_a_declared_nominal_multiple",
    "a_rung_slot_has_exhausted_its_retries",
    "a_separation_state_is_not_in_the_declared_precedence",
    "a_separation_verdict_needs_one_interval_per_rung",
    "a_usable_verdict_may_not_be_retried",
    "a_verdict_is_in_neither_declared_vocabulary",
    "adjacent_rungs_deliver_overlapping_effects",
    "an_interval_is_not_ordered",
    "an_unvalidated_interval_estimator_may_not_be_used",
    "an_interval_is_from_an_unvalidated_segment_length",
    "a_rung_verdict_needs_an_intervention_type",
    "an_intervention_type_is_not_declared",
    "rung_evidence_may_not_be_pooled_across_intervention_types",
    "a_rung_verdict_needs_a_runtime",
    "a_runtime_is_not_declared",
    "an_evidence_interval_carries_no_intervention_type",
    "an_evidence_interval_carries_no_runtime",
    "rung_evidence_may_not_be_pooled_across_runtimes",
    "an_evidence_interval_is_malformed",
    "an_evidence_interval_contradicts_itself",
    "an_evidence_interval_bound_is_not_representable",
    "rung_evidence_is_not_a_sequence_of_intervals",
)

# What each declared refusal refuses, in one clause. This exists because the
# enforcement surface the story is ABOUT -- the adjacent-overlap refusal --
# appeared twice in rungs.json and not once in RUNGS.md: a reader of the
# document could not see that the ladder is refused when rungs overlap, which
# is the only thing I4 asks for. `build` renders this table, and the guard
# below means a key added without a gloss fails at import rather than
# shipping a blank row.
REFUSAL_GLOSSES = {
    "a_rung_may_not_be_assigned_by_its_measured_effect":
        "a rung is assigned by its calibrated nominal target. Re-binning by "
        "the delivered effect converts a non-monotone response into a "
        "monotone one by moving the bins",
    "a_rung_target_is_not_a_declared_nominal_multiple":
        "a rung outside the declared ladder is not a rung of this ladder",
    "a_rung_slot_has_exhausted_its_retries":
        "a slot gets at most the declared number of retries. An unbounded "
        "retry is sampling until the answer is convenient",
    "a_separation_state_is_not_in_the_declared_precedence":
        "an acceptance verdict follows from a declared state only. An "
        "undeclared state is neither a pass nor a refusal",
    "a_separation_verdict_needs_one_interval_per_rung":
        "a separation verdict over a partial ladder says nothing about the "
        "pairs it omits",
    "a_usable_verdict_may_not_be_retried":
        "re-running a slot that already produced a result is fishing for a "
        "different one",
    "a_verdict_is_in_neither_declared_vocabulary":
        "a verdict outside both of classify_instability's vocabularies is "
        "covered by no retry rule. Distinct from the key above: that one "
        "says stop, this one says fix the classifier",
    "adjacent_rungs_deliver_overlapping_effects":
        "a run at the lower rung may have delivered more than a run at the "
        "upper one, so the ladder is UNGRADED. It is re-calibrated, and the "
        "runs are NOT re-binned by measured effect (I4)",
    "an_interval_is_not_ordered":
        "an interval whose lower bound exceeds its upper would read as "
        "disjoint from everything",
    "an_unvalidated_interval_estimator_may_not_be_used":
        "an interval whose coverage is unverified is not evidence (O1)",
    "an_interval_is_from_an_unvalidated_segment_length":
        "the estimator's coverage was validated PER during-segment length, "
        "so a name alone does not license an interval. This refuses one "
        "measured at a length no fold checked -- which is what the twelve "
        "withdrawn historical intervals were",
    "a_rung_verdict_needs_an_intervention_type":
        "AC-4 asks for separation evidence per runtime AND per intervention "
        "type. A verdict that does not say which intervention delivered the "
        "effects describes neither type, and cannot be shown not to have "
        "pooled them",
    "an_intervention_type_is_not_declared":
        "an intervention outside the declared arm is not an intervention of "
        "this campaign, so evidence from it is graded by no rule here",
    "rung_evidence_may_not_be_pooled_across_intervention_types":
        "an offered-rate step and a co-scheduled CPU competitor are "
        "different actuators with different response curves. Pooling their "
        "intervals averages two ladders into one that neither type was "
        "calibrated against, and can separate rungs that neither type "
        "separates on its own",
    "a_rung_verdict_needs_a_runtime":
        "a rung target is a multiple of the RUNTIME's own MME, so a verdict "
        "that does not name the runtime is a verdict in no units",
    "a_runtime_is_not_declared":
        "a runtime outside the validation plan's own list is graded by no "
        "rule here and has no MME to place a rung on",
    "an_evidence_interval_carries_no_intervention_type":
        "a bare numeric pair is not authoritative evidence. An interval that "
        "does not say which actuator produced it was taken as whatever the "
        "caller named, which is the pooling hole one level below the verdict",
    "an_evidence_interval_carries_no_runtime":
        "the same, for the runtime. An interval that does not say whose MME "
        "axis it is on cannot be checked against the runtime being graded",
    "rung_evidence_may_not_be_pooled_across_runtimes":
        "`go` and `python` have different MMEs, so a magnitude in one "
        "runtime's units is a different effect in the other's. Grading one "
        "runtime's ladder on another's intervals compares nothing",
    "an_evidence_interval_is_malformed":
        "an interval must carry two finite numeric bounds. Missing bounds "
        "raised an unhandled KeyError, and non-numeric ones ordered under "
        "string comparison and produced a GRADED overlap verdict from "
        "garbage -- worse than a crash, because it looked like a result",
    "an_evidence_interval_contradicts_itself":
        "an interval that states its bounds twice, differently, does not "
        "state one pair of bounds. It was graded on whichever spelling was "
        "read first, so a ladder that overlaps under `lower`/`upper` was "
        "ADMITTED under `interval`",
    "an_evidence_interval_bound_is_not_representable":
        "a bound outside the range of a float cannot be compared, rendered "
        "or registered. An exact integer of 10**400 is finite and is still "
        "not a magnitude this axis can carry",
    "rung_evidence_is_not_a_sequence_of_intervals":
        "a scalar, a string, or one interval mapping passed alone, is not a "
        "ladder. A scalar crashed the walk and a string walked character by "
        "character, refusing the character rather than the mistake",
}

if tuple(sorted(REFUSAL_GLOSSES)) != tuple(sorted(REFUSAL_KEYS)):
    raise AssertionError(
        "every declared refusal key needs a gloss for RUNGS.md: %s"
        % sorted(set(REFUSAL_KEYS) ^ set(REFUSAL_GLOSSES)))


# --- the declarations ------------------------------------------------------

# Three rungs, spanning an order of magnitude with one rung near the
# threshold. NOMINAL: these are multiples of the runtime's own MME, so the
# ladder is the same ladder for every runtime on the axis the detector sees,
# and a different actuator setting on every runtime.
NOMINAL_MULTIPLES = (1.0, 3.0, 9.0)

# The intervention types the ladder is calibrated and graded PER, DERIVED
# from the validation plan's own arm rather than typed here. AC-4 asks for
# separation evidence "per runtime AND per intervention type", and before
# this the module keyed on runtime alone: `declared_rungs` returned one block
# per runtime, `assign_rung`/`adjacent_overlaps`/`rung_separation` took no
# intervention identifier at all, and nothing refused a verdict whose
# intervals had been pooled across A and B. That is ledger entry DW-143.
#
# Derived, because `validation_plan.calibration_sweep()` already sizes the
# arm per type (`LADDER_MAGNITUDES * INTERVENTION_TYPES`). A second list
# written by hand here could disagree with the one the sweep is sized from,
# and the disagreement would be invisible: the count would still multiply.
INTERVENTION_TYPES = tuple(
    i["id"] for i in validation_plan.instability_arm()["interventions"])

# The count is the plan's, so a type added there without resizing the sweep
# fails at IMPORT rather than shipping a ladder sized for fewer types than
# exist. The same guard shape as `REFUSAL_GLOSSES` above.
if len(INTERVENTION_TYPES) != validation_plan.INTERVENTION_TYPES:
    raise AssertionError(
        "the declared intervention ids %s do not match the plan's declared "
        "count %d -- the sweep would be sized for a different number of "
        "types than the ladder grades"
        % (list(INTERVENTION_TYPES), validation_plan.INTERVENTION_TYPES))

# What each intervention actuates, carried so RUNGS.md can say why pooling
# them is refused rather than merely that it is. Derived with the ids.
INTERVENTION_WHAT = {
    i["id"]: i["what"]
    for i in validation_plan.instability_arm()["interventions"]}


def check_intervention_type(intervention_type):
    """Refuse a missing or undeclared intervention identity.

    Missing and undeclared are DIFFERENT refusals on purpose. `None` means
    the caller never said which actuator produced the evidence, which is the
    pooling hole this guard closes; an unknown id means it said something
    this campaign does not grade. Reporting both as one key would hide which
    mistake was made, and they have different remedies.
    """
    if intervention_type is None:
        raise Refusal(
            "a_rung_verdict_needs_an_intervention_type",
            "no intervention type was named. AC-4 requires separation "
            "evidence per runtime AND per intervention type, and the "
            "declared types are %s. A verdict that does not name one "
            "describes neither and cannot be shown not to have pooled them"
            % (list(INTERVENTION_TYPES),))
    if intervention_type not in INTERVENTION_TYPES:
        raise Refusal(
            "an_intervention_type_is_not_declared",
            "%r is not one of the declared intervention types %s. An "
            "intervention outside the declared arm is graded by no rule here"
            % (intervention_type, list(INTERVENTION_TYPES)))
    return intervention_type


def check_runtime(runtime):
    """Refuse a missing or undeclared runtime.

    A rung target is a multiple of the runtime's OWN MME, so a verdict that
    does not name the runtime is a verdict in no units. Missing and
    undeclared are separate keys for the same reason the intervention pair
    are: different mistakes, different remedies.
    """
    if runtime is None:
        raise Refusal(
            "a_rung_verdict_needs_a_runtime",
            "no runtime was named. A rung target is a multiple of the "
            "runtime's own MME, and the declared runtimes are %s"
            % (list(validation_plan.RUNTIMES),))
    if runtime not in validation_plan.RUNTIMES:
        raise Refusal(
            "a_runtime_is_not_declared",
            "%r is not one of the declared runtimes %s"
            % (runtime, list(validation_plan.RUNTIMES)))
    return runtime


def _bounds_of(rung, iv):
    """The two bounds of one evidence interval, or a declared refusal.

    Both spellings are accepted -- `interval: (lo, hi)` and `lower`/`upper`
    -- so the refusal is about MISSING bounds and not about which key names
    them. Everything else is malformed: a mapping with no bounds at all
    raised an unhandled `KeyError`, and a pair of strings ordered fine under
    string comparison and reached the overlap arithmetic, which produced a
    GRADED verdict from garbage.

    An interval that carries BOTH spellings must carry the same bounds in
    each. Codex's review of d312aad found that it did not have to: the
    `interval` pair was read and the `lower`/`upper` pair ignored, so a rung
    whose `lower`/`upper` bounds overlap its neighbour's was ADMITTED on the
    strength of its `interval` bounds. Agreement is accepted, because when
    the two say the same thing it does not matter which is read; only
    disagreement is refused, and it is refused rather than resolved in
    either direction, because choosing one of two stated pairs is the
    caller's arithmetic and not this module's.
    """
    stated = {}
    if "interval" in iv:
        pair = iv["interval"]
        if (isinstance(pair, (str, bytes, dict))
                or not isinstance(pair, (tuple, list)) or len(pair) != 2):
            raise Refusal(
                "an_evidence_interval_is_malformed",
                "rung %d's `interval` is %r, which is not a two-element "
                "sequence of bounds" % (rung, pair))
        stated["interval"] = (pair[0], pair[1])
    if "lower" in iv and "upper" in iv:
        stated["lower/upper"] = (iv["lower"], iv["upper"])
    elif ("lower" in iv or "upper" in iv) and "interval" in iv:
        # Half a second statement of the bounds. Not a contradiction -- there
        # is no second pair to disagree with -- but a construction error in
        # whatever produced the record, and one that would otherwise be
        # silently dropped in favour of `interval`.
        raise Refusal(
            "an_evidence_interval_is_malformed",
            "rung %d carries `interval` and half of the `lower`/`upper` "
            "spelling (%s). Half a second statement of the bounds is not a "
            "second statement of them"
            % (rung, ", ".join(sorted(k for k in ("lower", "upper")
                                      if k in iv))))
    if not stated:
        raise Refusal(
            "an_evidence_interval_is_malformed",
            "rung %d carries no bounds: it has neither `interval` nor both "
            "of `lower` and `upper`. Its keys are %s" % (rung, sorted(iv)))
    read = {}
    for spelling in sorted(stated):
        lo, hi = stated[spelling]
        read[spelling] = tuple(
            _bound(rung, spelling, name, value)
            for name, value in (("lower", lo), ("upper", hi)))
    if len(read) == 2 and read["interval"] != read["lower/upper"]:
        raise Refusal(
            "an_evidence_interval_contradicts_itself",
            "rung %d states its bounds twice and differently: `interval` "
            "says %r and `lower`/`upper` says %r. An interval that states "
            "two different pairs of bounds states neither, and grading it "
            "on whichever spelling is read first is a choice this module "
            "may not make for the caller"
            % (rung, read["interval"], read["lower/upper"]))
    return read[sorted(read)[0]]


def _bound(rung, spelling, name, value):
    """One bound as a float, or a declared refusal naming what is wrong.

    Three refusals, in order, because they are three different mistakes in
    whatever produced the record: not a number at all, a number outside the
    float range, and a float that is not finite. `bool` is an `int` in
    Python, and a bound of `True` is a typing accident rather than a
    magnitude of 1.0. `10**400` is an exact, finite integer that `float()`
    cannot hold -- it raised an unhandled `OverflowError` -- and it is a
    separate key from `inf`, which is a float that says "unbounded".
    """
    where = "rung %d's %s bound" % (rung, name)
    if spelling == "lower/upper":
        where = "rung %d's `%s` bound" % (rung, name)
    if isinstance(value, bool) or not isinstance(value, (int, float)):
        raise Refusal(
            "an_evidence_interval_is_malformed",
            "%s is %r, which is not a number. A non-numeric bound ordered "
            "under string comparison and reached the overlap arithmetic, "
            "producing a graded verdict from garbage" % (where, value))
    try:
        number = float(value)
    except OverflowError:
        raise Refusal(
            "an_evidence_interval_bound_is_not_representable",
            "%s is an integer of %d digits, which is outside the range of a "
            "float. It cannot be compared against another interval, "
            "rendered into the document or registered in the artifact"
            % (where, len(str(abs(value))))) from None
    if not math.isfinite(number):
        raise Refusal(
            "an_evidence_interval_is_malformed",
            "%s is %r, which is not finite. An infinite or nan bound cannot "
            "be compared against another interval" % (where, value))
    return number


def check_evidence_sequence(intervals):
    """Refuse evidence that is not a sequence of intervals at all.

    `rung_separation(True)` and `rung_separation(1)` raised an unhandled
    `TypeError` from inside the dict-detection walk, and `"ab"` -- which IS
    iterable -- walked character by character and refused rung 1 for
    carrying no intervention type, which describes the character and not the
    mistake. One interval mapping passed alone iterated as its KEY STRINGS
    and did the same.

    An iterator is materialised rather than refused: a generator of intervals
    is a sequence that has not been spelled out yet, and refusing it would be
    a rule about types rather than about evidence. Materialising it also
    fixes a real bug -- the dict-detection walk consumed it, so the ladder
    that followed was empty.
    """
    if isinstance(intervals, dict):
        raise Refusal(
            "rung_evidence_is_not_a_sequence_of_intervals",
            "one interval mapping was passed where a ladder was expected. "
            "Iterating it walks its KEY STRINGS, which refused the key and "
            "not the mistake. Its keys are %s" % (sorted(intervals),))
    if isinstance(intervals, (str, bytes)):
        raise Refusal(
            "rung_evidence_is_not_a_sequence_of_intervals",
            "%r is a string, which iterates character by character. Each "
            "character then refuses for carrying no intervention type, "
            "which describes the character and not the mistake"
            % (intervals,))
    try:
        return tuple(intervals)
    except TypeError:
        raise Refusal(
            "rung_evidence_is_not_a_sequence_of_intervals",
            "%r is a %s, which is not iterable. A scalar is not a ladder, "
            "and it is not `None` either: `None` means no sweep has produced "
            "an interval, and is UNDECIDABLE"
            % (intervals, type(intervals).__name__)) from None


def identified_evidence(intervals, runtime, intervention_type):
    """Normalise authoritative evidence, refusing anything unidentified.

    EVERY interval must say what produced it: its own `runtime` and its own
    `intervention_type`, both declared and both matching the pair being
    graded. A bare `(lo, hi)` pair is NOT authoritative evidence and is
    refused -- it was previously taken as "whatever the caller just named",
    which is the pooling hole one level below the verdict. Codex's review of
    e56f4fc reproduced all of it under an injected validated estimator:
    untagged pairs, `None` tags, absent tags and python-tagged evidence
    graded as `go` every one reached ADMITTED.

    Returns the bounds in rung order, validated.
    """
    check_intervention_type(intervention_type)
    check_runtime(runtime)
    out = []
    foreign_types, foreign_runtimes = [], []
    for rung, iv in enumerate(intervals, start=1):
        if not isinstance(iv, dict):
            raise Refusal(
                "an_evidence_interval_carries_no_intervention_type",
                "rung %d is %r -- a bare numeric pair, which is not "
                "authoritative evidence. Every interval must carry its own "
                "`runtime` and `intervention_type`, because an interval that "
                "does not say what produced it was taken as whatever the "
                "caller named" % (rung, iv))
        tag = iv.get("intervention_type")
        if tag is None:
            raise Refusal(
                "an_evidence_interval_carries_no_intervention_type",
                "rung %d carries no intervention type (keys: %s). A missing "
                "or null tag is not the graded type by default"
                % (rung, sorted(iv)))
        if tag not in INTERVENTION_TYPES:
            raise Refusal(
                "an_intervention_type_is_not_declared",
                "rung %d carries intervention type %r, which is not one of "
                "%s" % (rung, tag, list(INTERVENTION_TYPES)))
        rt = iv.get("runtime")
        if rt is None:
            raise Refusal(
                "an_evidence_interval_carries_no_runtime",
                "rung %d carries no runtime (keys: %s). An interval that "
                "does not say whose MME axis it is on cannot be checked "
                "against the runtime being graded" % (rung, sorted(iv)))
        if rt not in validation_plan.RUNTIMES:
            raise Refusal(
                "a_runtime_is_not_declared",
                "rung %d carries runtime %r, which is not one of %s"
                % (rung, rt, list(validation_plan.RUNTIMES)))
        if tag != intervention_type:
            foreign_types.append((rung, tag))
        if rt != runtime:
            foreign_runtimes.append((rung, rt))
        out.append(_bounds_of(rung, iv))
    # Runtime pooling is reported FIRST when both are wrong: a magnitude in
    # another runtime's MME units is not the same quantity at all, while a
    # pooled intervention is at least the same quantity from a different
    # actuator.
    if foreign_runtimes:
        raise Refusal(
            "rung_evidence_may_not_be_pooled_across_runtimes",
            "a verdict for runtime %r was handed interval(s) measured on "
            "another runtime's MME axis: %s. `go` and `python` have "
            "different MMEs, so a magnitude in one runtime's units is a "
            "different effect in the other's"
            % (runtime, ", ".join("rung %d is %r" % (i, r)
                                  for i, r in foreign_runtimes)))
    if foreign_types:
        raise Refusal(
            "rung_evidence_may_not_be_pooled_across_intervention_types",
            "a verdict for intervention %r was handed interval(s) from "
            "another intervention: %s. An offered-rate step and a "
            "co-scheduled CPU competitor are different actuators with "
            "different response curves, so pooling them grades a ladder "
            "neither type was calibrated against"
            % (intervention_type,
               ", ".join("rung %d is type %r" % (i, t)
                         for i, t in foreign_types)))
    return tuple(out)


def check_bare_bounds(intervals):
    """Validate plain `(lo, hi)` pairs for the ARITHMETIC surface.

    `adjacent_overlaps` is the non-overlap arithmetic and is reachable with
    already-identified bounds; this keeps garbage out of it without making it
    re-do the identification `rung_separation` has already done.
    """
    return tuple(
        _bounds_of(rung,
                   iv if isinstance(iv, dict) else {"interval": tuple(iv)})
        for rung, iv in enumerate(intervals, start=1))


# The frozen plan sizes the ladder by a COUNT (`LADDER_MAGNITUDES = 3`), and a
# count agrees with any three numbers at all. Checked on import so the values
# here and the arm the plan sized cannot describe different ladders: a fourth
# multiple added here without the plan's count moving would size an arm for
# three rungs and declare four.
if len(NOMINAL_MULTIPLES) != validation_plan.LADDER_MAGNITUDES:
    raise AssertionError(
        "rungs declares %d nominal multiple(s) and the frozen plan sizes the "
        "ladder at %d magnitude(s); they must be the same ladder"
        % (len(NOMINAL_MULTIPLES), validation_plan.LADDER_MAGNITUDES))

# Pre-declared by the proposal (P1). DECLARED HERE AND NOT YET ENFORCED BY
# THE DRIVER: `run-instability-ladder.sh` retries a slot without counting the
# retries, bounded only by the fail-fast after 3 CONSECUTIVE failed attempts,
# which is a different rule -- it stops a broken pipeline, not a slot that
# keeps coming back ineffective. Honouring this limit in the driver is part
# of the sweep, which is not run. Saying "declared" here and "implemented" in
# a document would be the overstatement this story exists to correct.
MAX_RETRIES_PER_SLOT = 2

# A retry is permitted only for a FAILED ATTEMPT, never for a scientific
# result. Imported from classify_instability rather than restated: the same
# two tuples decide what a resumed campaign re-runs, and a second copy here
# is how a MISSED DETECTION -- which IS the floor -- gets re-run until it
# comes out the other way.
RETRYABLE_VERDICTS = classify_instability.RETRY_VERDICTS
USABLE_VERDICTS = classify_instability.USABLE_VERDICTS

# Interval estimators whose dependence assumptions have been validated AND
# whose nominal coverage has been checked against a known injected shift.
#
# DERIVED from `estimator.json`, never typed here. O1.1 is what fills this
# set, and the artifact that resolves it is the artifact that must say so:
# a name written in by hand would be a claim about coverage made in a file
# that measures none.
#
# The plain moving-block bootstrap at L = 2W is deliberately NOT a member and
# never becomes one. It was degenerate on the historical segments, and the
# campaign that resolved O1.1 measured it under-covering at every segment
# length on the ladder (0.000 to 0.780 against a nominal 0.95), because the
# dominant uncertainty in a delivered effect is BETWEEN-window drift and a
# within-placement resample cannot see any of it. What is validated is the
# DRIFT-AWARE variant, which convolves the measured between-window term.
ESTIMATOR_NAME = "drift-aware moving-block bootstrap"

# The during-segment lengths at which that estimator's coverage was measured
# to be at least nominal in EVERY leave-one-control-out fold of EVERY runtime
# with a magnitude axis. Membership is a condition of use, not a note: an
# interval from a shorter segment is refused, which is what stops the
# historical 15-sample segment -- the one O1 withdrew twelve intervals over
# -- from being readmitted through a validated estimator's name.
# PER RUNTIME. The first version of this read
# `validated_for_both_runtimes` and registered one global list, which was a
# claim about `python` that the independently replicated campaign does not
# support: `python` fails the WIDTH criterion at every length on the ladder,
# because its interval is wider than the gap between adjacent rungs. A global
# registry would have licensed a separation verdict on a runtime where the
# procedure cannot tell adjacent rungs apart at all.
VALIDATED_SEGMENT_LENGTHS_BY_RUNTIME = {
    rt: tuple(ns) for rt, ns
    in estimator.committed()["validated_by_runtime"].items()}

# Kept for the callers that ask the question without naming a runtime: the
# lengths validated for EVERY runtime with a magnitude axis. It is empty, and
# it being empty is the correct conservative answer to a question asked
# without a runtime.
VALIDATED_SEGMENT_LENGTHS = tuple(
    estimator.committed()["validated_for_both_runtimes"])

VALIDATED_INTERVAL_ESTIMATORS = (
    (ESTIMATOR_NAME,)
    if any(VALIDATED_SEGMENT_LENGTHS_BY_RUNTIME.values()) else ())


def validated_segment_lengths(runtime=None):
    """The validated lengths for one runtime, or the intersection if none.

    A caller that does not name a runtime gets the intersection, which is
    empty: asking whether an interval is admissible without saying whose
    interval it is cannot be answered in the affirmative.
    """
    if runtime is None:
        return VALIDATED_SEGMENT_LENGTHS
    if runtime not in VALIDATED_SEGMENT_LENGTHS_BY_RUNTIME:
        raise Refusal(
            "an_unvalidated_interval_estimator_may_not_be_used",
            "%r has no validation record. The estimator is validated per "
            "runtime and a runtime nothing measured is not a runtime it "
            "works for" % (runtime,))
    return VALIDATED_SEGMENT_LENGTHS_BY_RUNTIME[runtime]

# WHAT A VALIDATED ESTIMATOR HERE DOES AND DOES NOT LICENSE. Its coverage is
# CONSERVATIVE, not calibrated: it covers at least the nominal rate at every
# validated length and is calibrated at none of them. That is sufficient for
# this module's only question -- whether two adjacent rungs' intervals are
# DISJOINT -- because a too-wide interval can only fail to separate two rungs
# and never separate two that overlap, so the error it bounds is the error
# that would corrupt a separation verdict. It is NOT sufficient for O1.2's
# equivalence procedure, which places an effect wholly inside a bound and
# needs a calibrated width rather than a wide one.
# CORRECTED. The first version of this said the interval was conservative
# rather than calibrated, and argued that a conservative interval is
# automatically safe for a disjointness verdict because a too-wide interval
# can only fail to separate. Both halves were wrong. The conservatism was an
# artifact of pseudo-replication -- overlapping windows of two runs counted
# as independent trials -- and under independent replication the coverage is
# CALIBRATED. The safety argument was wrong in a more important way: a
# too-wide interval does not merely fail to separate, it makes the ladder
# UNRUNNABLE, which for `python` is exactly what happens.
SEPARATION_RESTS_ON_FOUR_MEASURED_CRITERIA = (
    "a validated length is one where coverage is CALIBRATED at every "
    "magnitude including zero, the false-separation rate's exact upper bound "
    "is within the declared ceiling, detection power at one rung gap clears "
    "its floor, and the interval is NARROWER THAN THE RUNG GAP. The fourth "
    "is the one coverage cannot see and the one that fails first: for "
    "`python` the interval is wider than the gap between adjacent rungs at "
    "every length on the ladder, so coverage is beside the point. O1.2's "
    "equivalence procedure is still unserved, because placing an effect "
    "wholly inside a bound needs a width this does not guarantee")

# The house vocabulary, in the same precedence order `profiles/criteria.py`
# declares. Stated here rather than imported across components -- `calibration`
# does not otherwise depend on `profiles`, and a runtime import would make the
# calibration gate fail on a defect in a load-profile tool. The two copies are
# held together by a case in `test_rungs.py` that reads criteria.py's own
# tuple, so they cannot drift silently.
STATE_PRECEDENCE = ("INVALID", "REFUSED", "UNDECIDABLE", "ADMITTED")

# Which state each refusal key puts a separation question in. INVALID is "not
# a well-formed question"; REFUSED is "asked, answered, and the answer is that
# the ladder is ungraded".
REFUSAL_STATES = {
    "a_separation_verdict_needs_one_interval_per_rung": "INVALID",
    "an_interval_is_not_ordered": "INVALID",
    "an_unvalidated_interval_estimator_may_not_be_used": "INVALID",
    "an_interval_is_from_an_unvalidated_segment_length": "INVALID",
    "adjacent_rungs_deliver_overlapping_effects": "REFUSED",
    # DW-143. All three are INVALID rather than REFUSED: they say the
    # QUESTION was malformed -- no actuator named, an actuator this campaign
    # does not grade, or evidence from two actuators at once -- not that a
    # well-posed ladder failed to separate. `REFUSED` is reserved for the
    # latter, and conflating them would report a caller's mistake as a
    # property of the ladder.
    "a_rung_verdict_needs_an_intervention_type": "INVALID",
    "an_intervention_type_is_not_declared": "INVALID",
    "rung_evidence_may_not_be_pooled_across_intervention_types": "INVALID",
    # The identity and well-formedness refusals, all INVALID for the same
    # reason: they say the EVIDENCE was not evidence, not that a well-posed
    # ladder failed to separate.
    "a_rung_verdict_needs_a_runtime": "INVALID",
    "a_runtime_is_not_declared": "INVALID",
    "an_evidence_interval_carries_no_intervention_type": "INVALID",
    "an_evidence_interval_carries_no_runtime": "INVALID",
    "rung_evidence_may_not_be_pooled_across_runtimes": "INVALID",
    "an_evidence_interval_is_malformed": "INVALID",
    # Codex's second review, of d312aad. The same reason again: a
    # contradiction states no bounds, an unrepresentable bound is no
    # magnitude, and a scalar is no ladder.
    "an_evidence_interval_contradicts_itself": "INVALID",
    "an_evidence_interval_bound_is_not_representable": "INVALID",
    "rung_evidence_is_not_a_sequence_of_intervals": "INVALID",
}


# --- the axis, and the targets on it ---------------------------------------


def delivered_magnitude(shift, runtime, measured=None):
    """A delivered effect on the magnitude axis.

    A one-line passthrough ON PURPOSE: the axis has exactly one
    implementation, in `witness`, beside the two terms it divides. This
    module calls it and defines no arithmetic of its own, so a change to MME
    cannot be honoured in one place and missed in the other.
    """
    return witness.magnitude_in_mme_units(shift, runtime, measured)


def rung_targets(runtime, measured=None):
    """This runtime's three rung targets, in MME units and in milliseconds.

    Each target carries MME's `provisional` and `provisional_reason`
    VERBATIM. A rung is published as provisional for the same reason MME is,
    and dropping the reason would publish a figure that looks settled.
    """
    m = measured if measured is not None else witness.mme(runtime)
    out = []
    for i, mult in enumerate(NOMINAL_MULTIPLES, start=1):
        target_ms = mult * m["MME"]
        # `target_mme_units` is the axis READ BACK, through the same function
        # a delivered effect goes through -- not a copy of `mult`. It is
        # therefore the axis's own arithmetic and can differ from the nominal
        # multiple in the last place: at MME=0.1 the 3x rung reads back
        # 3.0000000000000004, because `3*0.1/0.1` is not exactly 3 in binary
        # floating point. NOTHING COMPARES THE TWO, and an earlier comment
        # here claimed a mismatch "must surface" -- it did not and would not,
        # since the only mismatch reachable from this code is that rounding,
        # and refusing on it would refuse a correct target. The claim is
        # withdrawn rather than implemented: a real disagreement between the
        # axis and the targets is a defect in `magnitude_in_mme_units`, which
        # `test_rungs.py` grades directly against hand-computed values.
        axis = delivered_magnitude(target_ms, runtime, m)
        out.append({
            "rung": i,
            "nominal_multiple": mult,
            # The axis read back, not a copy of `nominal_multiple`: see the
            # comment above for why the two can differ in the last place.
            "target_mme_units": axis["magnitude_mme_units"],
            "target_ms": target_ms,
            "MME_ms": m["MME"],
            "binding_term": m["binding_term"],
            "provisional": m["provisional"],
            "provisional_reason": m["provisional_reason"],
        })
    return out


def assign_rung(nominal_multiple=None, intervention_type=None,
                measured_effect=None):
    """Which rung a run belongs to, from its CALIBRATED NOMINAL TARGET.

    `intervention_type` is REQUIRED and refused when absent. A rung is a
    calibrated actuator setting, and the setting that delivers 3x MME
    through an offered-rate step is not the setting that delivers it through
    a co-scheduled CPU competitor. A rung number without the actuator that
    produced it names a slot in two different ladders at once.

    `measured_effect` exists only to be refused. Re-binning runs by the
    effect they turned out to deliver is retrospective selection: it is how a
    non-monotone response gets rescued into a monotone one after the fact,
    and the proposal refuses it in terms. Taking the argument and refusing it
    makes the mistake unrepresentable rather than merely documented -- a
    caller that has a measured effect and wants a rung gets a refusal naming
    what it did, instead of an answer.
    """
    if measured_effect is not None:
        raise Refusal(
            "a_rung_may_not_be_assigned_by_its_measured_effect",
            "a rung is assigned by its calibrated nominal target, fixed "
            "before any detection run. Re-binning by the delivered effect "
            "(%r MME units here) is post hoc selection: it converts a "
            "non-monotone response into a monotone one by moving the bins"
            % (measured_effect,))
    # AFTER the measured-effect refusal and BEFORE the multiple is read. The
    # post hoc re-binning is the worse mistake and keeps its key whichever
    # other argument is also wrong; a caller that supplies both gets told
    # about the re-binning first.
    check_intervention_type(intervention_type)
    if nominal_multiple is None or nominal_multiple not in NOMINAL_MULTIPLES:
        raise Refusal(
            "a_rung_target_is_not_a_declared_nominal_multiple",
            "%r is not one of the declared nominal multiples %s. A rung "
            "outside the ladder is not a rung of this ladder"
            % (nominal_multiple, list(NOMINAL_MULTIPLES)))
    return NOMINAL_MULTIPLES.index(nominal_multiple) + 1


# --- retries ---------------------------------------------------------------


def may_retry(verdict, attempts_so_far):
    """Whether a slot may be retried, and refusing both ways it must not be.

    `attempts_so_far` counts attempts ALREADY MADE, so the first attempt
    passes 1 and the limit permits two more.
    """
    if verdict in USABLE_VERDICTS:
        raise Refusal(
            "a_usable_verdict_may_not_be_retried",
            "%r is a scientific RESULT, not a failed attempt. Re-running it "
            "until it comes out the other way is fishing -- and MISSED "
            "DETECTION in particular is what a detection floor is made of"
            % verdict)
    if verdict not in RETRYABLE_VERDICTS:
        # Its OWN key. This branch shared
        # `a_usable_verdict_may_not_be_retried` until the two conditions were
        # found indistinguishable to a caller matching on `exc.key`: "running
        # this again is fishing" and "this verdict is in neither vocabulary"
        # call for opposite responses -- accept the result, or fix the
        # classifier.
        raise Refusal(
            "a_verdict_is_in_neither_declared_vocabulary",
            "%r is neither a declared result (%s) nor a declared failed "
            "attempt (%s), so no retry rule covers it. The two vocabularies "
            "are classify_instability's and are not extended here"
            % (verdict, ", ".join(USABLE_VERDICTS),
               ", ".join(RETRYABLE_VERDICTS)))
    if attempts_so_far > MAX_RETRIES_PER_SLOT:
        raise Refusal(
            "a_rung_slot_has_exhausted_its_retries",
            "%d attempt(s) already made at this slot against a pre-declared "
            "limit of %d retries. A rung exhausting its retries with every "
            "attempt ineffective is reported INEFFECTIVE AT THAT RUNG, and "
            "the floor is NOT ESTABLISHED at or below it"
            % (attempts_so_far, MAX_RETRIES_PER_SLOT))
    return True


# --- separation ------------------------------------------------------------


def check_intervals_are_ordered(intervals):
    """Refuse an interval whose lower bound exceeds its upper.

    Split out of `adjacent_overlaps` so `rung_separation` can run it BEFORE
    the estimator branch. It used to run only inside the overlap arithmetic,
    which the no-estimator path never reaches -- so an unordered interval
    came back `UNDECIDABLE` while `REFUSAL_STATES` maps its key to `INVALID`
    and the artifact publishes `INVALID > REFUSED > UNDECIDABLE > ADMITTED`.
    With no validated estimator in the repository the no-estimator path is
    the ONLY reachable one, so that was the only path the precedence had to
    hold on, and it was the one it did not hold on.
    """
    for i, iv in enumerate(intervals, start=1):
        lo, hi = iv
        if not lo <= hi:
            raise Refusal(
                "an_interval_is_not_ordered",
                "rung %d carries the interval [%r, %r], whose lower bound "
                "exceeds its upper. An unordered interval would read as "
                "disjoint from everything" % (i, lo, hi))


def adjacent_overlaps(intervals, intervention_type=None, runtime=None):
    """Which adjacent rung pairs fail to separate, and why.

    `intervention_type` is REQUIRED: the pairs compared here are a single
    ladder's, and a ladder belongs to one actuator. Passing tagged intervals
    from two types is refused by `identified_evidence` before any arithmetic
    runs, so a pooled overlap verdict cannot be produced at all.

    The non-overlap test is `regime.separates`, CALLED rather than
    reimplemented: it is this repository's only numeric range non-overlap
    primitive, and it already distinguishes `contained` from merely
    `overlapping` -- the distinction a set-disjointness test got wrong once
    and reported two fully overlapping regimes as separated. Each adjacent
    pair is handed to it as the two groups it compares.
    """
    check_intervention_type(intervention_type)
    check_runtime(runtime)
    # Identified evidence is re-checked here; plain bounds (the arithmetic
    # surface -- `test_estimator`'s cross-check of the two disjointness
    # constructions) are validated for well-formedness only. Either way
    # garbage cannot reach `regime.separates`.
    intervals = check_evidence_sequence(intervals)
    if any(isinstance(iv, dict) for iv in intervals):
        intervals = identified_evidence(intervals, runtime, intervention_type)
    else:
        intervals = check_bare_bounds(intervals)
    check_intervals_are_ordered(intervals)
    out = []
    for i in range(len(intervals) - 1):
        lo_a, hi_a = intervals[i]
        lo_b, hi_b = intervals[i + 1]
        verdict = regime.separates(
            {regime.REGIME_A: [lo_a, hi_a], regime.REGIME_B: [lo_b, hi_b]},
            "delivered effect, MME units")
        out.append({
            "lower_rung": i + 1,
            "upper_rung": i + 2,
            "intervention_type": intervention_type,
            "runtime": runtime,
            "lower_interval": [lo_a, hi_a],
            "upper_interval": [lo_b, hi_b],
            "separates": verdict["separates"],
            "why": verdict["why"],
        })
    return out


def rung_separation(intervals=None, estimator=None, during_samples=None,
                    runtime=None, intervention_type=None):
    """Whether this ladder's rungs are separated in delivered effect.

    `intervention_type` is REQUIRED and refused when absent, because AC-4
    asks for evidence per runtime AND per intervention type. It is checked
    FIRST -- before the interval count, before the estimator, before any
    arithmetic -- so a caller that never named the actuator is told that
    rather than receiving a verdict attributed to no intervention. Tagged
    intervals from a second type are refused by `identified_evidence`.

    `intervals` are per-rung delivered-effect intervals on the magnitude
    axis, in rung order. `estimator` names the interval estimator they came
    from and MUST be a member of `VALIDATED_INTERVAL_ESTIMATORS`.
    `during_samples` is the during-segment length they were measured at and
    MUST be a member of `VALIDATED_SEGMENT_LENGTHS`: the estimator's coverage
    was validated per segment length, not once, and a name alone would let an
    interval from a segment too short to resample back in.

    Returns a verdict for `UNDECIDABLE` and `ADMITTED`; RAISES for the two
    definitive states, because an unanswerable question and an ungraded
    ladder are not results a caller should be able to ignore by reading a
    field. `separation_state` is the same decision with the refusals mapped
    back onto the precedence order, for a caller that wants all four.

    `estimator=None` -- no estimator available -- is UNDECIDABLE and blocks
    acceptance. It is NOT `ADMITTED` by default and it is not an error
    either: the rungs may well be separated, and nothing can currently say.
    """
    # FIRST, before the interval count and before the estimator. A verdict
    # attributed to no intervention is the defect this guard exists for, and
    # ordering it after the count would let a caller with three intervals
    # and no named actuator get all the way to the estimator branch.
    check_intervention_type(intervention_type)
    check_runtime(runtime)
    if intervals is None:
        # NO EVIDENCE, which is the state on disk: no sweep has produced an
        # interval for any runtime or any intervention type. Distinct from an
        # EMPTY list, which is a ladder with missing rungs and therefore
        # INVALID. The previous code expressed "no evidence" as three fake
        # `(0.0, 0.0)` pairs, which is now refused as unidentified -- and was
        # always a worse way to say it.
        return {
            "state": "UNDECIDABLE",
            "acceptance_blocked": True,
            "estimator": estimator,
            "runtime": runtime,
            "intervention_type": intervention_type,
            "pairs": [],
            "why":
                "no delivered-effect evidence exists for runtime %r under "
                "intervention %r, because no calibration sweep has been run. "
                "Adjacent-rung separation cannot be evaluated from no "
                "measurements" % (runtime, intervention_type),
            "never_admitted_by_default":
                "the absence of evidence is undecided, not separated. "
                "Reading it as ADMITTED would publish a graded ladder on the "
                "strength of having nothing to grade",
        }
    intervals = check_evidence_sequence(intervals)
    intervals = identified_evidence(intervals, runtime, intervention_type)
    if len(intervals) != len(NOMINAL_MULTIPLES):
        raise Refusal(
            "a_separation_verdict_needs_one_interval_per_rung",
            "%d interval(s) for a %d-rung ladder under intervention %r. A "
            "separation verdict over a partial ladder says nothing about "
            "the pairs it omits"
            % (len(intervals), len(NOMINAL_MULTIPLES), intervention_type))
    # BEFORE the estimator branch, deliberately. An unordered interval is
    # INVALID and the artifact publishes INVALID > REFUSED > UNDECIDABLE >
    # ADMITTED; this check used to run only inside `adjacent_overlaps`, which
    # the `estimator is None` path returns before reaching, so
    # `rung_separation([(5.0, 1.0), ...])` answered UNDECIDABLE. With no
    # validated estimator in the repository that path is the ONLY reachable
    # one, so the declared precedence held on no reachable path at all.
    check_intervals_are_ordered(intervals)
    if estimator is None:
        return {
            "state": "UNDECIDABLE",
            "acceptance_blocked": True,
            "estimator": None,
            "runtime": runtime,
            "intervention_type": intervention_type,
            "pairs": [],
            "why":
                "no validated interval estimator exists, so the ladder's "
                "delivered-effect intervals do not exist either and "
                "adjacent-rung separation cannot be evaluated. O1 requires a "
                "justified estimator with a coverage check -- a simulation on "
                "control data with a known injected shift, confirming the "
                "nominal 95% interval covers at about 95% -- before any claim "
                "rests on one. An interval whose coverage is unverified is "
                "not evidence",
            "never_admitted_by_default":
                "the absence of an estimator is undecided, not separated. "
                "Reading it as ADMITTED would publish a graded ladder on the "
                "strength of having no way to grade it",
        }
    # Ordered before the arithmetic: an unvalidated estimator must refuse
    # BEFORE any interval is read, or a reader sees a separation verdict and
    # infers the estimator behind it was acceptable.
    if estimator not in VALIDATED_INTERVAL_ESTIMATORS:
        raise Refusal(
            "an_unvalidated_interval_estimator_may_not_be_used",
            "%r is not a validated interval estimator. The validated set is "
            "%s -- empty, because O1 is unresolved: the proposal's "
            "moving-block bootstrap at L = 2W was degenerate on the "
            "historical segments and every interval resting on it is "
            "withdrawn" % (estimator, list(VALIDATED_INTERVAL_ESTIMATORS)))
    # Ordered after the name and before the arithmetic, for the same reason:
    # the name says the ESTIMATOR was validated, this says it was validated
    # AT THIS LENGTH, and only the pair of them licenses reading an interval.
    admissible = validated_segment_lengths(runtime)
    if during_samples not in admissible:
        raise Refusal(
            "an_interval_is_from_an_unvalidated_segment_length",
            "%r is not one of the during-segment lengths %r at which %s met "
            "all four criteria for runtime %r -- calibrated coverage at "
            "every magnitude, a bounded false-separation rate, detection "
            "power at one rung gap, and a width below the rung gap. "
            "Validation is per runtime AND per length, so a verdict "
            "elsewhere rests on an interval nothing has checked, which is "
            "what the twelve historical intervals were"
            % (during_samples, list(admissible), estimator, runtime))
    pairs = adjacent_overlaps(intervals, intervention_type, runtime)
    bad = [p for p in pairs if not p["separates"]]
    if bad:
        raise Refusal(
            "adjacent_rungs_deliver_overlapping_effects",
            "rung pair(s) %s deliver overlapping effects, so the ladder is "
            "UNGRADED for intervention %r: a run at the lower rung may have "
            "delivered more than a run at the upper one. The ladder is "
            "re-calibrated before any detection run; the runs are NOT "
            "re-binned by measured effect"
            % (", ".join("%d/%d (%s)" % (p["lower_rung"], p["upper_rung"],
                                         p["why"]) for p in bad),
               intervention_type))
    return {
        "state": "ADMITTED",
        "acceptance_blocked": False,
        "estimator": estimator,
        "runtime": runtime,
        "intervention_type": intervention_type,
        "pairs": pairs,
        "why": "every adjacent rung pair's delivered-effect intervals are "
               "disjoint under a validated estimator, for intervention "
               "%s alone -- this verdict makes no claim about any other "
               "intervention type" % (intervention_type,),
    }


def separation_state(intervals, estimator=None, during_samples=None,
                     runtime=None, intervention_type=None):
    """`rung_separation` with its refusals mapped onto the precedence order.

    One decision, two surfaces -- the refusal path is `rung_separation`'s, so
    there is no second implementation of the overlap test to drift.
    """
    try:
        return rung_separation(intervals, estimator, during_samples,
                               runtime, intervention_type)
    except Refusal as exc:
        state = REFUSAL_STATES.get(exc.key)
        if state is None:
            raise
        return {"state": state, "acceptance_blocked": True,
                "estimator": estimator, "runtime": runtime,
                "intervention_type": intervention_type, "pairs": [],
                "refusal_key": exc.key, "why": exc.detail}


def acceptance(separation):
    """Whether the ladder may be accepted, given a separation verdict.

    ADMITTED is the only state that does not block. UNDECIDABLE blocks: a
    floor read off rungs that cannot be shown to be separated is a floor
    attributed to a magnitude that may not have been the magnitude.
    """
    state = separation["state"]
    if state not in STATE_PRECEDENCE:
        # Its OWN key. This raised
        # `a_separation_verdict_needs_one_interval_per_rung` -- a key about
        # the SHAPE of the question -- with a detail about the precedence
        # order, which describes neither the condition nor the remedy.
        raise Refusal(
            "a_separation_state_is_not_in_the_declared_precedence",
            "state %r is not in the declared precedence order %s, so no "
            "acceptance verdict follows from it: an undeclared state is "
            "neither a pass nor a refusal and must not default to either"
            % (state, list(STATE_PRECEDENCE)))
    blocked = state != "ADMITTED"
    return {
        "state": state,
        "acceptance": "BLOCKED" if blocked else "NOT BLOCKED",
        "why": ("the ladder is not graded, so no floor may be read off it"
                if blocked else
                "the rungs are separated under a validated estimator"),
    }


# --- the registered artifact -----------------------------------------------


def magnitude_axis():
    return {
        "statistic":
            "|HL shift| divided by the runtime's MME, where the HL shift is "
            "the median of all pairwise during-minus-pre differences",
        "implemented_as":
            "`witness.magnitude_in_mme_units`, CALLED from "
            "`rungs.delivered_magnitude` and restated nowhere",
        "unsigned":
            "the axis is a distance from an undisturbed run, and P3's "
            "verified-disturbance condition is |HL| >= MME, so a fall of one "
            "MME and a rise of one MME are one magnitude. The SIGNED ratio is "
            "published beside it, because an absolute value alone would make "
            "warm-up and saturation the same observation",
        "reads_no_threshold":
            "nothing on this axis reads a gate threshold or a gate verdict, "
            "so the axis a gate is graded on cannot be circular with the gate",
        "what_it_replaces":
            "offered req/s. run-instability-ladder.sh's A_MAGNITUDES and "
            "B_MAGNITUDES are ACTUATOR SETTINGS, and the 10.4b evidence shows "
            "they are not monotone in delivered effect: A40-r1 delivered "
            "2.384x what A20-r2 did, so the rungs inverted in the quantity "
            "reaching the detector. A ladder graded on the actuator is "
            "ungraded",
        "every_magnitude_is_provisional":
            "MME is provisional for Story 10.4b's NOT ESTABLISHED, and the "
            "reason travels with every figure on this axis verbatim",
    }


def declared_rungs():
    """The three targets per runtime, or the refusal that stands in for them.

    A runtime whose MME cannot be measured gets its refusal KEY recorded
    rather than a target of zero or an omitted row: java and node have no
    second clean run in any one regime, so S(R) and therefore MME do not
    exist for them, and a ladder cannot be declared on an axis that does not
    exist.
    """
    out = {}
    for runtime in validation_plan.RUNTIMES:
        try:
            targets = rung_targets(runtime)
            out[runtime] = {
                "targets": targets,
                # The TARGET is a magnitude on the runtime's MME axis and is
                # therefore the same number for both interventions. The
                # ACTUATOR SETTING that delivers it is not, and neither is
                # the evidence that the rungs it produces are separated --
                # which is what AC-4 asks for per type. So the targets are
                # carried once and the per-type rows carry the setting and
                # the separation evidence, both absent.
                "per_intervention_type": {
                    t: {
                        "intervention": INTERVENTION_WHAT[t],
                        "calibrated_setting": None,
                        "calibrated_setting_is_absent_because":
                            "no calibration sweep has been run, so no "
                            "actuator setting has been calibrated to any "
                            "rung target for this intervention",
                        "delivered_effect_intervals": None,
                        "separation_state": "UNDECIDABLE",
                        "separation_is_undecidable_because":
                            "this intervention has no delivered-effect "
                            "intervals, so its adjacent rungs cannot be "
                            "compared. The verdict is per type and is NOT "
                            "inherited from the other one",
                    }
                    for t in INTERVENTION_TYPES
                },
                "evidence_is_per_intervention_type":
                    "AC-4 requires separation evidence per runtime AND per "
                    "intervention type. A verdict for one type makes no "
                    "claim about the other, and `rung_separation` refuses "
                    "both a missing type and intervals pooled across two",
            }
        except (witness.Refusal, records.Refusal) as exc:
            # The REFUSAL'S OWN detail, not a stock sentence. A hardcoded
            # explanation about "no second admissible clean run" shipped here
            # first, and it was published under whatever `exc.key` turned out
            # to be -- so any other refusal would have been registered in this
            # artifact under an explanation that was not its own.
            out[runtime] = {
                "targets": None,
                "refused": exc.key,
                "detail": exc.detail,
                "why_no_ladder":
                    "a ladder cannot be declared on an axis that does not "
                    "exist. Whatever refused the MME refuses the rungs with "
                    "it, and the refusal above is the one that fired",
            }
    return out


def assignment_rule():
    return {
        "rule": "a rung is assigned by its CALIBRATED NOMINAL TARGET, fixed "
                "before any detection run",
        "nominal_multiples": list(NOMINAL_MULTIPLES),
        "why_three": "three rungs span an order of magnitude with one rung "
                     "near the threshold, and a ladder's monotone structure "
                     "corroborates across rungs in a way repeats at a single "
                     "magnitude cannot",
        "measured_effect_is_recorded_never_assigned_on":
            "every detection run's measured delivered effect is recorded on "
            "the axis and published in the response curve. It does not decide "
            "which rung the run belongs to. Re-binning by measured effect "
            "converts a non-monotone response into a monotone one by moving "
            "the bins, which is retrospective selection",
        "enforced_by":
            "`assign_rung` refuses a measured effect outright, raising "
            "`a_rung_may_not_be_assigned_by_its_measured_effect`, so the "
            "mistake is unrepresentable rather than merely documented",
        "an_undeclared_multiple_is_refused":
            "`a_rung_target_is_not_a_declared_nominal_multiple`. A rung "
            "outside the declared ladder is not a rung of this ladder",
    }


def retry_rule():
    return {
        "max_retries_per_slot": MAX_RETRIES_PER_SLOT,
        "retryable_verdicts": list(RETRYABLE_VERDICTS),
        "never_retried": list(USABLE_VERDICTS),
        "why": "a retry is permitted only for a FAILED ATTEMPT. MISSED "
               "DETECTION and FALSE POSITIVE are RESULTS -- the first is what "
               "a detection floor is made of -- and re-running either until it "
               "came out the other way is fishing",
        "vocabularies_imported":
            "both lists are classify_instability's, imported rather than "
            "restated: the same two tuples decide what a resumed campaign "
            "re-runs, and a second copy is how a result becomes retryable",
        "exhaustion":
            "a rung exhausting its retries with every attempt ineffective is "
            "reported INEFFECTIVE AT THAT RUNG, and the floor is NOT "
            "ESTABLISHED at or below it",
        "DECLARED_NOT_ENFORCED":
            "the LIMIT is declared here and is NOT honoured by "
            "run-instability-ladder.sh, which retries a slot without counting "
            "the retries. Its fail-fast after 3 CONSECUTIVE failed attempts is "
            "a different rule: it stops a broken pipeline, not a slot that "
            "keeps coming back ineffective. Enforcing this limit in the driver "
            "is part of the sweep, which is not run",
    }


def separation_rule():
    # Named, because `rung_separation` now refuses an unnamed intervention
    # AND an unnamed runtime. The artifact's own "today" row therefore goes
    # through the same guards every caller does, and a type or runtime
    # removed from the plan breaks the build here rather than silently
    # publishing an unidentified verdict.
    #
    # `intervals=None` -- NO EVIDENCE -- rather than three fake `(0.0, 0.0)`
    # pairs. The probe now STATES the absence of evidence instead of
    # fabricating some, which is both more honest and the only shape that
    # survives the identification guard.
    undecided = rung_separation(None,
                                runtime=validation_plan.RUNTIMES[0],
                                intervention_type=INTERVENTION_TYPES[0])
    return {
        "rule": "adjacent rungs' delivered-effect intervals must be disjoint, "
                "PER RUNTIME AND PER INTERVENTION TYPE. If any adjacent pair "
                "overlaps the ladder is REFUSED AS UNGRADED and re-calibrated "
                "before any detection run",
        "evidence_is_keyed_by_runtime_and_intervention_type":
            "AC-4's wording is 'per runtime and per intervention type', and "
            "both halves are now enforced. `rung_separation`, "
            "`adjacent_overlaps` and `assign_rung` all REQUIRE an "
            "intervention identity and refuse a missing one "
            "(`a_rung_verdict_needs_an_intervention_type`) or an undeclared "
            "one (`an_intervention_type_is_not_declared`); "
            "`identified_evidence` requires BOTH identities on EVERY "
            "evidence interval and refuses one tagged with a type other "
            "than the one being graded "
            "(`rung_evidence_may_not_be_pooled_across_intervention_types`) "
            "or measured on another runtime's MME axis "
            "(`rung_evidence_may_not_be_pooled_across_runtimes`). Before "
            "this the module keyed on runtime alone and a pooled A/B "
            "verdict was representable -- ledger entry DW-143",
        "intervention_types": list(INTERVENTION_TYPES),
        "intervention_types_are_derived":
            "from `validation_plan.instability_arm()['interventions']`, the "
            "same arm `calibration_sweep()` sizes per type, and checked on "
            "import against the plan's declared count. A list typed here by "
            "hand could disagree with the one the sweep is sized from and "
            "the disagreement would not show: the count would still multiply",
        "why_pooling_is_refused_rather_than_averaged":
            "an offered-rate step and a co-scheduled CPU competitor are "
            "different actuators with different response curves. Pooling "
            "their intervals grades a ladder neither type was calibrated "
            "against, and can separate rungs that neither separates alone",
        "non_overlap_primitive":
            "`regime.separates`, called per adjacent pair. It is this "
            "repository's only numeric range non-overlap test and it already "
            "distinguishes a contained range from a merely overlapping one -- "
            "the distinction a set-disjointness test got wrong once, and "
            "reported two fully overlapping regimes as separated",
        "overlap_refusal_key": "adjacent_rungs_deliver_overlapping_effects",
        "runs_are_not_re_binned":
            "if delivered effects still overlap during validation the ladder "
            "is reported as RUNGS NOT SEPARATED, the floor is NOT ESTABLISHED "
            "BY RUNG, and the response curve is published on measured effect "
            "as an EXPLORATORY result. The runs are not re-binned",
        "state_precedence": list(STATE_PRECEDENCE),
        "refusal_states": dict(REFUSAL_STATES),
        "validated_interval_estimators": list(VALIDATED_INTERVAL_ESTIMATORS),
        "validated_segment_lengths": list(VALIDATED_SEGMENT_LENGTHS),
        "separation_rests_on_four_measured_criteria":
            SEPARATION_RESTS_ON_FOUR_MEASURED_CRITERIA,
        "validated_segment_lengths_by_runtime":
            {k: list(v) for k, v in
             sorted(VALIDATED_SEGMENT_LENGTHS_BY_RUNTIME.items())},
        "the_registry_is_derived":
            "both lists above are read from `estimator.json`, the artifact "
            "that measured the coverage, and are not typed here. A name "
            "written in by hand would be a claim about coverage made in a "
            "file that measures none",
        "today": {
            "state": undecided["state"],
            "acceptance": acceptance(undecided)["acceptance"],
            "why": undecided["why"],
            "never_admitted_by_default":
                undecided["never_admitted_by_default"],
            "admitted_is_unreachable":
                "CORRECTED 2027-01-01, ledger entry DW-143. This field "
                "used to assert that O1.1 had been settled, that a validated "
                "estimator therefore existed and that ADMITTED was "
                "reachable. The withdrawn wording is deliberately NOT "
                "reproduced, so a search for it over the artifact and the "
                "document finds nothing. That was PR #63's conclusion and "
                "commit 620a935 WITHDREW it: the campaign rested on a "
                "derivation/evaluation leak, and with the leak closed 19 "
                "graded runs leave 9 disjoint pairs against a declared floor "
                "of 10, so no separation rate can be bounded and NO runtime "
                "validates. `estimator.json` carries empty validated lists "
                "for both runtimes, so `VALIDATED_INTERVAL_ESTIMATORS` is "
                "EMPTY and ADMITTED is UNREACHABLE on the real registry. The "
                "suite reaches it only against an INJECTED stand-in registry",
            "why_it_is_still_undecidable":
                "two independent reasons, and closing either alone changes "
                "nothing. (1) No validated interval estimator exists, so the "
                "estimator branch refuses before any arithmetic. (2) Even "
                "with one, no calibration sweep has been run, so no "
                "delivered-effect "
                "interval exists for any intervention type to compare under "
                "any estimator. An estimator without measurements grades "
                "nothing, exactly as measurements without an estimator did",
        },
        "what_the_estimator_half_still_needs":
            "O1.1 is NOT RESOLVED, for either runtime. This field used to "
            "assert the opposite -- that measurement had settled it and the "
            "drift-aware variant covered at least nominally -- which "
            "RUNGS.md then published beside a list of validated lengths that "
            "was EMPTY, a claim of validation at no lengths at all. The "
            "withdrawn wording is deliberately NOT reproduced here, so that "
            "a search for it over the artifact and the document finds "
            "nothing. Commit 620a935 withdrew the "
            "result it rested on: the campaign's separation phase took its "
            "block length and its drift sample from the same runs it formed "
            "its pairs from, and with that leak closed 19 graded runs leave "
            "9 disjoint pairs against a declared floor of 10, so no "
            "separation rate can be bounded and no runtime validates. What "
            "it needs is a corpus large enough to carry the four criteria at "
            "once -- calibrated coverage at every magnitude including zero, "
            "a false-separation rate whose exact upper bound is within its "
            "ceiling, detection power above its lower-bound floor, and an "
            "interval narrower than the rung gap. That is a statement about "
            "the CORPUS, not about the estimator or the runtimes",
        "the_plain_bootstrap_stays_rejected":
            "the plain moving-block bootstrap under-covered at every length "
            "(0.000 to 0.780 against a nominal 0.95) and is rejected on "
            "evidence rather than pending. The drift-aware variant is the "
            "one under test, and it is under test rather than adopted",
        "what_resolves_the_remaining_half":
            "a calibration sweep. Until one runs there are no "
            "delivered-effect intervals, and AC-4 stays UNMET",
        "superseded_what_resolves_it":
            "O1. A justified estimator for the prospective segments, its block "
            "length derived from the measured decorrelation of that runtime's "
            "own controls, AND a coverage check: a simulation on control data "
            "with a known injected shift, confirming the nominal 95% interval "
            "covers at about 95%. No estimator is adopted whose dependence "
            "assumptions have not been validated",
    }


def ac_4_status():
    """AC-4's status, reported rather than inferred from a green gate.

    The acceptance criterion is the sprint change proposal's: *a calibration
    sweep publishes rung-separation evidence per runtime and per intervention
    type, and the ladder is refused if rungs overlap (I4)*. Half of that
    ships here. The half that needs a cluster does not, and a green
    `make verify` is not evidence of it.
    """
    return {
        "criterion":
            "a calibration sweep publishes rung-separation evidence per "
            "runtime and per intervention type, and the ladder is refused if "
            "rungs overlap (I4)",
        "status": "UNMET",
        "what_shipped":
            "the declarations and their enforcement: the magnitude axis as a "
            "called function, the three rung targets carrying MME's "
            "provisionality, assignment by calibrated nominal target with "
            "assignment by measured effect refused, the retry vocabulary, "
            "the adjacent-overlap refusal with its UNDECIDABLE state, and -- "
            "added 2027-01-01 for ledger entry DW-143 -- the PER "
            "INTERVENTION TYPE dimension the criterion's own wording "
            "requires, with a missing intervention identity, an undeclared "
            "one and evidence pooled across two all refused. All of it "
            "graded on a checkout with no cluster",
        "the_per_type_half_of_the_wording":
            "AC-4 says 'per runtime AND per intervention type'. The runtime "
            "half was keyed from the start; the intervention half was NOT, "
            "and a pooled A/B verdict was representable until DW-143 was "
            "implemented. The dimension now exists and is enforced, which "
            "does NOT make AC-4 met: the evidence it keys is still absent",
        "what_did_not":
            "the sweep itself. No calibration run exists, no actuator setting "
            "has been calibrated to any rung target FOR EITHER INTERVENTION "
            "TYPE, no delivered-effect interval has been measured, no "
            "response curve has been published and no detection floor has a "
            "value. Keying the evidence by intervention type does not "
            "produce any",
        "prerequisites_of_the_sweep": [
            "O1 -- a justified interval estimator with a verified coverage "
            "check. Rung separation is a statement about intervals, and "
            "without one the verdict is UNDECIDABLE whatever the sweep "
            "measures. This is the named prerequisite: the sweep can be run "
            "without it and cannot be GRADED without it",
            "the deferral itself -- live runs are deferred by user decision "
            "2026-12-26 (ledger entry 142) until measurement trustworthiness "
            "is established, via Phase 2b or another justified investigation",
            "I2 -- the between-run regime shift. A ladder run across an "
            "unidentified regime change cannot be interpreted: a rung's "
            "delivered effect and the regime shift are confounded. It is also "
            "what makes MME provisional, and every rung target inherits that",
            "I3 -- ratification of the statistical design (MME estimator, "
            "segment lengths, block length, equivalence rule, retry limits, "
            "rung assignment). Fixing these after seeing results is the "
            "retrofit the design exists to refuse",
            "O2 -- the 6-minute protocol against the 4-minute admissibility "
            "requirement. P2's 130 s injection needs about 6 m of recording, "
            "and all 58 clean runs, all 32 counted instability runs and both "
            "frozen thresholds were established at 4 m -- where 58 counts the "
            "two COMPLETED clean arms (29 go + 29 python) and is NOT the 60 "
            "that validation-plan.json's `superseded_registrations` counts "
            "for the same corpus, which is all four runtimes and therefore "
            "includes the node and java arms that stopped at their first "
            "joint-gate failure. Two populations, one corpus, stated here "
            "because the two numbers sit in the same artifact pair",
        ],
        "this_story_does_not_close_10_4d":
            "AC-4 is unmet, so Story 10.4d stays open. A green `make verify` "
            "says the declarations are consistent and enforced; it says "
            "nothing about a sweep that was never run",
    }


def what_is_not_claimed():
    return [
        "no rung is separated. Separation is UNDECIDABLE for every ladder "
        "AND for every intervention type, because no validated interval "
        "estimator exists and no sweep has produced an interval to compare",
        "no intervention type has been calibrated, graded or compared. The "
        "per-type dimension is declared and enforced; every cell of it is "
        "empty, and a verdict for one type would make no claim about the "
        "other even if one existed",
        "no detection floor has a value, by rung or otherwise",
        "no response curve is published",
        "no calibration run exists. `calibration-run` is a declared class "
        "with no member on disk, and the class routes to a corpus barred from "
        "the clean arm, the band fit and every published baseline",
        "no rung target is final. Every one carries MME's provisional reason "
        "verbatim, and MME cannot be finalised while Story 10.4b's regime "
        "question is NOT ESTABLISHED",
        "the retry LIMIT is not enforced by the ladder driver, only declared",
    ]


def refusal_table():
    """Every declared refusal, its gloss, and the state it puts a separation
    question in. Rendered into RUNGS.md: a refusal that exists only in the
    JSON is an enforcement surface a reader of the document cannot see."""
    return [
        {"key": key,
         "refuses": REFUSAL_GLOSSES[key],
         "separation_state": REFUSAL_STATES.get(key),
         "about_separation": key in REFUSAL_STATES}
        for key in REFUSAL_KEYS
    ]


def build():
    return {
        "story": "Story 10.4d -- calibration sweep and rung separation "
                 "evidence (I4, P1), spec-calibration-records",
        "the_sweep_is_not_run":
            "nothing in this artifact was measured by a calibration sweep. "
            "What is registered here is what a sweep would be graded by",
        "magnitude_axis": magnitude_axis(),
        "rungs": declared_rungs(),
        "assignment": assignment_rule(),
        "retries": retry_rule(),
        "separation": separation_rule(),
        "run_class": {
            "class": "calibration-run",
            "corpus": records.CORPUS_CALIBRATION,
            "declared_in": "records.RUN_CLASSES, imported by every consumer",
            "barred_from":
                "the detection corpus, the clean corpus, the band fit and "
                "every published baseline. No calibration run contributes to "
                "a response curve, a floor or an MME",
        },
        "refusals": refusal_table(),
        "ac_4": ac_4_status(),
        "what_is_not_claimed": what_is_not_claimed(),
        "regenerate_when":
            "MME moves. The rung targets are multiples of a MEASURED MME, so "
            "a change to the clean or instability corpus moves this artifact's "
            "content hash and `check-calibration` fails until it is "
            "regenerated. That coupling is deliberate: a rung target that "
            "outlived the MME it was derived from is a target in no units",
    }


def render(reg):
    out = []
    w = out.append
    w("# The detection ladder's rungs, on the MME axis\n")
    w("*Generated by `rungs.py --write`. Do not edit: `check-calibration` "
      "regenerates it and compares.*\n")
    w("Content hash `%s`.\n" % reg["registration"]["content_sha256"])
    w("**%s.**\n" % records.sentence(reg["the_sweep_is_not_run"]))

    ac = reg["ac_4"]
    w("## AC-4: %s\n" % ac["status"])
    w("*Criterion:* %s.\n" % records.sentence(ac["criterion"]))
    w("*What shipped:* %s.\n" % records.sentence(ac["what_shipped"]))
    w("*What did not:* %s.\n" % records.sentence(ac["what_did_not"]))
    w("*Prerequisites of the sweep:*\n")
    for p in ac["prerequisites_of_the_sweep"]:
        w("- %s." % records.sentence(p))
    w("")
    w("**%s.**\n" % records.sentence(ac["this_story_does_not_close_10_4d"]))

    ax = reg["magnitude_axis"]
    w("## The magnitude axis\n")
    w("*Statistic:* %s.\n" % records.sentence(ax["statistic"]))
    w("*Implemented as:* %s.\n" % records.sentence(ax["implemented_as"]))
    w("*What it replaces:* %s.\n" % records.sentence(ax["what_it_replaces"]))
    w("*Unsigned:* %s.\n" % records.sentence(ax["unsigned"]))
    w("*Reads no threshold:* %s.\n" % records.sentence(ax["reads_no_threshold"]))
    w("*Every magnitude is provisional:* %s.\n"
      % records.sentence(ax["every_magnitude_is_provisional"]))

    w("## The three rung targets\n")
    w("Nominally %s x MME. Every figure below is **provisional** for the "
      "reason MME is.\n"
      % ", ".join("%g" % m for m in reg["assignment"]["nominal_multiples"]))
    # Header and rows GENERATED from the targets. Both were hardcoded --
    # `rung 1 (1x) | rung 2 (3x) | rung 3 (9x)` and `ts[0]/ts[1]/ts[2]` -- so
    # changing NOMINAL_MULTIPLES to anything else of length three still
    # satisfied the LADDER_MAGNITUDES guard and rendered a document that
    # misstated every rung.
    declared = [reg["rungs"][rt]["targets"] for rt in sorted(reg["rungs"])
                if reg["rungs"][rt]["targets"] is not None]
    shape = declared[0] if declared else []
    heads = ["rung %d (%gx)" % (t["rung"], t["nominal_multiple"])
             for t in shape]
    w("| runtime | MME | %s |" % " | ".join(heads))
    w("|---%s|" % ("|---" * (len(heads) + 1)))
    for rt in sorted(reg["rungs"]):
        block = reg["rungs"][rt]
        if block["targets"] is None:
            w("| %s | — | *refused: `%s`*%s |"
              % (rt, block["refused"], " |" * (len(heads) - 1)))
            continue
        ts = block["targets"]
        w("| %s | %.6f ms | %s |"
          % (rt, ts[0]["MME_ms"],
             " | ".join("%.6f ms" % t["target_ms"] for t in ts)))
    w("")
    # Each refused runtime's OWN detail. This printed `refused[0]`'s detail
    # for every refused runtime, so a second runtime refused for a different
    # reason was published under the first one's explanation.
    for rt in sorted(reg["rungs"]):
        block = reg["rungs"][rt]
        if block["targets"] is None:
            w("No rung target is declarable for `%s`. Refused: `%s` "
              "(detail: `%s`). %s.\n"
              % (rt, block["refused"], block["detail"],
                 records.sentence(block["why_no_ladder"])))

    # The per-intervention-type dimension AC-4 asks for, rendered so a
    # reader of the document can see that the evidence is keyed by type and
    # that every cell of it is empty. A dimension present only in the JSON
    # is a dimension a reader cannot check.
    w("### Per intervention type\n")
    sep_pre = reg["separation"]
    w("%s.\n"
      % records.sentence(
          sep_pre["evidence_is_keyed_by_runtime_and_intervention_type"]))
    w("| runtime | intervention | what it actuates | calibrated setting "
      "| delivered-effect intervals | separation |")
    w("|---|---|---|---|---|---|")
    for rt in sorted(reg["rungs"]):
        block = reg["rungs"][rt]
        per = block.get("per_intervention_type")
        if not per:
            w("| %s | — | *no magnitude axis: `%s`* | — | — | — |"
              % (rt, block.get("refused", "")))
            continue
        for t in sorted(per):
            row = per[t]
            w("| %s | %s | %s | %s | %s | `%s` |"
              % (rt, t, row["intervention"].split(",")[0],
                 "**none**" if row["calibrated_setting"] is None
                 else row["calibrated_setting"],
                 "**none**" if row["delivered_effect_intervals"] is None
                 else row["delivered_effect_intervals"],
                 row["separation_state"]))
    w("")
    w("*Why pooling is refused rather than averaged:* %s.\n"
      % records.sentence(sep_pre["why_pooling_is_refused_rather_than_averaged"]))

    asg = reg["assignment"]
    w("## Assignment\n")
    w("*Rule:* %s.\n" % records.sentence(asg["rule"]))
    w("*Measured effect:* %s.\n"
      % records.sentence(asg["measured_effect_is_recorded_never_assigned_on"]))
    w("*Enforced by:* %s.\n" % asg["enforced_by"])
    w("*An undeclared multiple is refused:* %s.\n"
      % records.sentence(asg["an_undeclared_multiple_is_refused"]))

    rr = reg["retries"]
    w("## Retries\n")
    w("*Limit:* **%d** per slot. *Retryable:* %s. *Never retried:* %s.\n"
      % (rr["max_retries_per_slot"],
         ", ".join("`%s`" % v for v in rr["retryable_verdicts"]),
         ", ".join("`%s`" % v for v in rr["never_retried"])))
    w("*Why:* %s.\n" % records.sentence(rr["why"]))
    w("*Declared, not enforced:* %s.\n"
      % records.sentence(rr["DECLARED_NOT_ENFORCED"]))

    sep = reg["separation"]
    w("## Rung separation\n")
    w("*Rule:* %s.\n" % records.sentence(sep["rule"]))
    w("*Non-overlap primitive:* %s.\n" % sep["non_overlap_primitive"])
    w("*Overlap refusal key:* `%s`.\n" % sep["overlap_refusal_key"])
    w("*Runs are not re-binned:* %s.\n"
      % records.sentence(sep["runs_are_not_re_binned"]))
    w("*States, in precedence order:* %s.\n"
      % " > ".join("`%s`" % s for s in sep["state_precedence"]))
    w("*Validated interval estimators:* %s.\n"
      % (", ".join("`%s`" % e for e in sep["validated_interval_estimators"])
         or "**none**"))
    today = sep["today"]
    w("**Today the state is `%s` and acceptance is %s.** %s.\n"
      % (today["state"], today["acceptance"],
         records.sentence(today["why"])))
    w("*Never admitted by default:* %s.\n"
      % records.sentence(today["never_admitted_by_default"]))
    w("*`ADMITTED` is unreachable:* %s.\n"
      % records.sentence(today["admitted_is_unreachable"]))
    w("*Why it is still undecidable:* %s.\n"
      % records.sentence(today["why_it_is_still_undecidable"]))
    w("*Validated estimator:* %s, at during-segment lengths %s.\n"
      % (", ".join("`%s`" % e for e in sep["validated_interval_estimators"])
         or "**none**",
         ", ".join(str(n) for n in sep["validated_segment_lengths"])
         or "**none**"))
    w("*What a validated length means:* %s.\n"
      % records.sentence(sep["separation_rests_on_four_measured_criteria"]))
    w("*Validated per runtime:* %s.\n"
      % "; ".join("`%s` at %s" % (rt, ", ".join(str(n) for n in ns) or "**no "
                                  "length**")
                  for rt, ns in sorted(
                      sep["validated_segment_lengths_by_runtime"].items())))
    w("*What the estimator half still needs:* %s.\n"
      % records.sentence(sep["what_the_estimator_half_still_needs"]))
    w("*The plain bootstrap stays rejected:* %s.\n"
      % records.sentence(sep["the_plain_bootstrap_stays_rejected"]))
    w("*What resolves the remaining half:* %s.\n"
      % records.sentence(sep["what_resolves_the_remaining_half"]))

    w("## Refusals\n")
    w("Every refusal this module declares, and -- for the four that decide a "
      "separation question -- the state it puts that question in. The "
      "precedence above is what makes the state column mean something: a "
      "refusal mapped to `INVALID` outranks the `UNDECIDABLE` that no "
      "estimator produces, so an unordered interval is refused on the "
      "no-estimator path rather than reported as undecided.\n")
    w("| refusal key | separation state | refuses |")
    w("|---|---|---|")
    for r in reg["refusals"]:
        w("| `%s` | %s | %s |"
          % (r["key"],
             "`%s`" % r["separation_state"] if r["about_separation"]
             else "—",
             r["refuses"]))
    w("")

    rc = reg["run_class"]
    w("## The fourth run class\n")
    w("`%s` routes to the `%s` corpus, and is barred from %s.\n"
      % (rc["class"], rc["corpus"], rc["barred_from"][0].lower()
         + rc["barred_from"][1:]))
    w("*Declared in:* %s.\n" % rc["declared_in"])

    w("## What is not claimed\n")
    for item in reg["what_is_not_claimed"]:
        w("- %s." % records.sentence(item))
    w("")
    w("*Regenerate when:* %s.\n" % records.sentence(reg["regenerate_when"]))
    return "\n".join(out) + "\n"


# This artifact's OWN provenance sentences. `records.register`'s defaults
# describe the reference load and the selection rule -- neither of which is
# registered here -- and its `fixed_before` claims everything predates a
# measurement, which this artifact's own `regenerate_when` contradicts: the
# rung targets are multiples of a MEASURED MME.
WHY_ONE_HASH = (
    "the magnitude axis and the rungs measured on it register together. A "
    "rung target means nothing without the axis its multiple is taken on, "
    "and the axis means nothing without the ladder it grades, so no consumer "
    "can pair one version of the axis with another version of the ladder. "
    "The separation rule joins them because it is the only thing that says "
    "whether the ladder those targets describe is gradeable at all")
FIXED_BEFORE = (
    "any calibration sweep -- which is the whole of what was fixed in "
    "advance here, and it is less than `records.json`'s default sentence "
    "claims. The assignment rule, the retry limit, the overlap refusal and "
    "the state precedence all predate every sweep run, because no sweep run "
    "exists. The TARGETS do not: they are multiples of an MME measured by "
    "Story 10.4c from runs already taken, and they move when it moves (see "
    "`regenerate_when`). The nominal multiples 1x/3x/9x predate the "
    "measurement; the millisecond figures they resolve to do not")


def registered_rungs():
    """`build()` stamped with THIS artifact's provenance sentences."""
    return records.register(build(), WHY_ONE_HASH, FIXED_BEFORE)


def committed():
    with open(ARTIFACT) as fh:
        return json.load(fh)


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--write", action="store_true",
                    help="regenerate rungs.json and RUNGS.md")
    args = ap.parse_args(argv)

    if args.write:
        reg = registered_rungs()
        with open(ARTIFACT, "w") as fh:
            fh.write(json.dumps(reg, indent=2, sort_keys=True,
                                ensure_ascii=False) + "\n")
        with open(DOCUMENT, "w") as fh:
            fh.write(render(reg))
        print("wrote rungs.json and RUNGS.md (%s)"
              % reg["registration"]["content_sha256"][:12])
        return 0

    reg = committed()
    rebuilt = registered_rungs()
    if reg != rebuilt:
        print("rungs.json is not what the tool renders: regenerate it with "
              "--write", file=sys.stderr)
        return 1
    if records.content_hash(reg) != reg["registration"]["content_sha256"]:
        print("rungs.json's content hash does not recompute", file=sys.stderr)
        return 1
    with open(DOCUMENT) as fh:
        if fh.read() != render(reg):
            print("RUNGS.md is not what the tool renders: regenerate it with "
                  "--write", file=sys.stderr)
            return 1
    print("ok  rungs: AC-4 %s, separation %s, acceptance %s, %d validated "
          "interval estimator(s), hash %s"
          % (reg["ac_4"]["status"], reg["separation"]["today"]["state"],
             reg["separation"]["today"]["acceptance"],
             len(reg["separation"]["validated_interval_estimators"]),
             reg["registration"]["content_sha256"][:12]))
    return 0


if __name__ == "__main__":
    sys.exit(main())
