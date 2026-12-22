#!/usr/bin/env python3
"""Declare CAP-6's leakage rules, assign scenarios to the three sets, freeze.

One declaration, one artifact, one content hash, and the refusals that enforce
it. The rules are CAP-6's four disjointness requirements -- temporal, event
structure, statistic, source -- plus the near-duplicate rule that catches what
an axis alone cannot: two windows from different days, or two synthetic draws
from different seeds, can be statistically near-identical while every hash and
every seed differs.

**This tool enforces; it does not declare the axis and it does not cut.**
Story 9.3 registered the split axis and said so in as many words -- "the
checker that refuses a violating window pair belongs with the tools that
produce the pairs". Story 9.6 built that checker for one pair. This tool
imports it rather than restating it, and the same holds for the both-halves
derivation, the barred-unit list Story 9.7 carries in every fit record, and
`scenario_schema`'s provisionality derivation. A second copy of any of them
would be a second place for them to drift.

**The freeze cannot complete today and that is the result, not a failure.**
Provisionality is derived from a scenario's own content, the discriminability
block is mandatory, and the capacity ladder and the delay distribution do not
exist -- so every scenario anyone can write is `provisional: true` and the
freeze refuses each one. CAP-6's "each set is frozen by content hash" is
therefore NOT complete on this story, and the artifact says so rather than
reporting a green freeze over an empty corpus.

**The near-duplicate threshold is provisional and carries no value.** The
metric is declared here and is threshold-free; what it awaits is a named
percentile of the actuation-delay distribution, and the RELATIONSHIP between
the two is declared beside it. Naming a statistic is not justifying one: this
epic already records a case where a named, measured source was not enough
because the measurement could not explain its own disagreement. A row naming a
source without the relationship is refused as unfinished, not accepted as
provisional.

Like `vocabulary.py`, `criteria.py`, `scenario_schema.py` and `compile.py` --
and unlike `characterize.py`, `extract.py` and `generate.py`'s `--fit` -- this
tool runs inside `make verify`: it reads committed artifacts and never the
31 GB audit path.

Stdlib only.
"""

import argparse
import contextlib
import hashlib
import json
import os
import re
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

import criteria as criteria_module               # noqa: E402
import extract                                   # noqa: E402
import generate                                  # noqa: E402
import scenario_schema                           # noqa: E402

HERE = os.path.dirname(os.path.abspath(__file__))
FITS_DIR = os.path.join(HERE, "fits")
GOLDEN_DIR = os.path.join(HERE, "golden")
CORPUS_ROOT = os.path.join(HERE, "scenarios")
ARTIFACT = os.path.join(HERE, "split.json")
DOCUMENT = os.path.join(HERE, "SPLIT.md")

SCHEMA_VERSION = 1

# Read from the schema rather than restated, so a layout change cannot leave
# this tool naming sets the rest of the component does not file under.
SET_NAMES = tuple(scenario_schema.NAMING_CONVENTION["set_directories"])
HELD_OUT = "held-out"


class Refusal(Exception):
    """An exit with a message and a KEY.

    The key is what the suite's matrix names, so a test grades WHICH refusal
    fired rather than merely that something did -- the same construction
    `scenario_schema.Refusal` and `extract.Refusal` use, restated here for the
    same reason their registration helpers are: this tool stays independently
    runnable.
    """

    def __init__(self, key, message):
        super().__init__("%s: %s" % (key, message))
        self.key = key
        self.message = message


# Every refusal this tool can raise, with what it means. Two of them are
# RE-RAISED from the module that owns the check rather than reimplemented, and
# the table says which, so a reader is never left wondering whether the guard
# band is enforced in two places.
REFUSAL_KEYS = {
    "windows_share_an_axis_unit":
        "two scenarios fall in the same unit of their source's declared axis, "
        "so they share source data and could not be assigned to different "
        "sets. RAISED BY `extract.check_axis_pair`, re-raised here unchanged",
    "guard_band_violated":
        "two scenarios of one source sit closer than the declared guard band, "
        "and adjacent units of an autocorrelated trace are near-duplicates. "
        "RAISED BY `extract.check_axis_pair`, re-raised here unchanged",
    "incomparable_observation_intervals":
        "one set holds scenarios at two observation intervals. A figure at "
        "one interval is not a figure at another, so a frozen set that mixes "
        "them cannot be summarised at all. RAISED BY "
        "`scenario_schema.refuse_to_pool`, re-raised here unchanged",
    "held_out_unit_supplied_fitting_data":
        "a scenario offered to the held-out set sits on an axis unit that "
        "supplied fitting data. The bar is a property of what was read, not "
        "of what the set is called, and the list is read from the committed "
        "fit records rather than re-derived",
    "tuning_widened_after_held_out_allocation":
        "the tuning set was widened after the held-out set was allocated. By "
        "then the comparison that would detect a leak has already been made, "
        "and adding units cannot be distinguished from choosing units that "
        "flattered the held-out figures",
    "narrowing_invalidates_every_fitted_range":
        "the tuning set was narrowed below the units the committed fits read. "
        "A range fitted over those units is a measurement of them; narrowing "
        "does not make the range narrower, it makes it a figure with no "
        "source",
    "exact_duplicate_across_sets":
        "two scenarios in different sets carry an identical demand series. No "
        "threshold is needed to call this a duplicate and none is used. An "
        "absent or empty series is not an identical one: this refusal rests "
        "on positive evidence, and `scale` is part of it, because the series "
        "is fixed-point and equal values at unequal scales are different "
        "demand",
    "near_duplicate_across_sets":
        "two scenarios in different sets are at or under the RESOLVED "
        "near-duplicate threshold. Unreachable today, because the threshold "
        "is provisional and carries no value -- it is declared and "
        "implemented so that resolving the threshold is a data change rather "
        "than a code change, and so that the resolved branch cannot be "
        "written later under time pressure",
    "freeze_refuses_a_provisional_scenario":
        "a scenario offered to the freeze is provisional. Provisionality is "
        "DERIVED from the file's own content and never read from its carried "
        "`awaiting` list, so omitting the list does not help",
    "no_corpus_to_freeze":
        "the freeze was asked to operate on a corpus that does not exist. An "
        "empty corpus is never an empty success",
    "held_out_not_requested_by_name":
        "the held-out set was reached without being named. It is never "
        "produced by default, by iteration order, or by an all-sets flag",
    "unknown_set_name":
        "a set outside the three the schema declares",
    "relationship_to_the_calibration_statistic_is_not_declared":
        "a threshold names the statistic it awaits but not WHY that statistic "
        "bounds this metric. Naming a source is not justifying one, so the "
        "row is unfinished rather than provisional",
    "statistic_disjointness_numbering_cannot_be_identified":
        "the axis row carries no `units_available`, or the barred list is "
        "empty or lies outside the declared range, so the numbering cannot be "
        "identified at all. Distinct from the mismatch below, which IS "
        "identified: attributing an unreadable input to Story 9.14's known "
        "question would hide a broken input behind a known gap",
    "statistic_disjointness_is_undecidable_the_numberings_differ":
        "a scenario's axis unit index and the barred-unit list are not in the "
        "same numbering, so no comparison between them is meaningful. The "
        "barred list is in the vocabulary's provider-day numbering and a "
        "scenario's index is the schema's UTC `epoch // 86400`; both call the "
        "form `day`. Neither satisfied nor violated -- undecidable, because a "
        "comparison that cannot fire must never be reported as a pass",
    "a_scenario_carries_no_split_axis":
        "a scenario's provenance declares no split axis, so it cannot be "
        "placed on one and no disjointness claim about it can be checked",
    "an_imported_check_refused":
        "a check this tool imports rather than restates refused, under a key "
        "this module does not itself declare. Re-raised under this module's "
        "exception type so a caller matching on it cannot miss the escape, "
        "with the original key quoted in the message",
    "the_barred_list_cannot_be_read":
        "the committed fit records cannot supply one barred-unit list: none "
        "was offered, a record carries none, or the records disagree with "
        "each other. Distinct from a scenario actually sitting on a barred "
        "unit -- a broken fits directory and a leak are different facts",
    "a_scenario_carries_no_observation_interval":
        "a scenario declares no `observation_interval_seconds`. The schema "
        "carries the interval as data rather than assuming it, so a file "
        "without one cannot be compared with any other",
    "a_scenario_carries_no_band_occupancy":
        "a scenario carries no usable band-occupancy block, so the "
        "similarity metric has nothing to read. The metric is computed only "
        "from quantities a scenario already carries and derives none of them",
    "edited_after_registration":
        "the artifact carries no registration block, or none with a stated "
        "content hash, so there is nothing to compare a recomputation "
        "against. A hash that is PRESENT and does not recompute is not raised "
        "here: `verify_registration` returns the stated hash, the recomputed "
        "one and a boolean, so a caller reports both figures rather than one "
        "-- the same contract `vocabulary.py` and `criteria.py` hold",
}


@contextlib.contextmanager
def reraising_extract_refusals():
    """Re-raise `extract.Refusal` under this module's own key.

    Every refusal this tool can produce must be one `REFUSAL_KEYS` declares,
    because the suite's module-level teardown grades that set and a caller
    matching on `split.Refusal` would otherwise miss an escape entirely. The
    imported checks raise their own exception type, so every call into them
    goes through here rather than only the one that was obviously fallible.
    """
    try:
        yield
    except extract.Refusal as refusal:
        if refusal.key in REFUSAL_KEYS:
            raise Refusal(refusal.key, refusal.message) from refusal
        raise Refusal("an_imported_check_refused",
                      "%s: %s" % (refusal.key, refusal.message)) from refusal


# ---------------------------------------------------------------------------
# The three sets
# ---------------------------------------------------------------------------

SETS = {
    "tuning": {
        "what_it_is": "the set every parameter, range and scaling factor may "
                      "be fitted on. It is the ONLY set a statistic may be "
                      "read from",
        "ad_27_name": "training",
        "composition_rule": "a tuning scenario composes a single declared "
                            "behaviour, so one fitted shape per file and the "
                            "whole window carries that family. A tuning file "
                            "exists to move one parameter at a time",
    },
    "selection": {
        "what_it_is": "the set a consumer is compared on while choices are "
                      "still being made. Statistics are not fitted here",
        "ad_27_name": "validation",
        "composition_rule": "a selection scenario composes MORE than one "
                            "behaviour in sequence, because selection is "
                            "where a consumer meets a demand series it was "
                            "not tuned on. The rule DIFFERS from the tuning "
                            "set's deliberately, and the difference is "
                            "recorded rather than implied",
    },
    HELD_OUT: {
        "what_it_is": "the set a reported result is measured on, requested "
                      "explicitly by name and never reachable by default",
        "ad_27_name": "test",
        "composition_rule": "as the selection set, with every unit that "
                            "supplied fitting data permanently barred",
    },
}

REQUESTED_BY_NAME = (
    "the held-out set is produced only when it is named. There is no "
    "`--all-sets`, iteration over the set names does not reach it, and a "
    "freeze that was not given `--held-out` does not write, hash or report "
    "it. A set that can be reached by accident is a set that will be"
)


# ---------------------------------------------------------------------------
# DECISION B -- the similarity metric, and the relationship its threshold awaits
#
# The metric is declared here and is THRESHOLD-FREE: it maps two scenarios to
# a number in [0, 1] and decides nothing. What decides is a threshold, and the
# threshold is provisional, carries no value, and names both the statistic it
# awaits AND why that statistic bounds this metric.
#
# The relationship is ANALYTIC rather than fitted. It is derived from the
# observation convention alone, so establishing it read no window of any set --
# which is stronger than the tuning-only rule requires, and is stated rather
# than left to be inferred.
# ---------------------------------------------------------------------------

SIMILARITY_METRIC = {
    "name": "band_occupancy_distance",
    "is": "half the L1 distance between two scenarios' band-occupancy "
          "distributions -- the fraction of a window's buckets sitting at "
          "each required replica count -- which places the result in [0, 1]",
    "computed_from": "`band_occupancy.buckets_by_required_replicas` and "
                     "`band_occupancy.total_buckets`, both of which a "
                     "scenario already carries. Nothing is re-derived from "
                     "the series and no source archive is read",
    "why_this_quantity": "occupancy is the quantity a consumer's behaviour "
                         "actually turns on, and it is a distribution over "
                         "replica counts rather than a time series, so it is "
                         "comparable across windows of different lengths and "
                         "across sources at different observation intervals. "
                         "Comparing raw series would make two windows look "
                         "different for carrying different numbers of buckets",
    "threshold_free": "the metric maps two scenarios to a number and decides "
                      "nothing. Every decision is the threshold's, and the "
                      "threshold is provisional",
    "two_sided": "a distance near ZERO means the two windows ask for the same "
                 "thing and one of them is redundant; a distance near ONE "
                 "means they share no replica band at all, which makes them "
                 "not independent but INCOMPARABLE -- a held-out set that "
                 "exercises bands the tuning set never reaches measures "
                 "extrapolation rather than generalisation. Both ends are "
                 "refusals and the rule names both",
    "exact_duplicates_need_no_threshold": "two identical demand series are "
                                          "refused outright, before the "
                                          "metric is consulted at all. That "
                                          "refusal is resolved today and is "
                                          "the only half of this rule that "
                                          "bites",
}

NEAR_DUPLICATE_THRESHOLD = {
    "state": "provisional",
    "value": None,
    "awaits_record": "delay_distribution",
    "awaits_field": "a named percentile of the scale-up actuation delay",
    "awaits_statistic": "the delay percentile the timebase names, expressed "
                        "in observation buckets",
    "relationship": "the smallest occupancy difference any consumer can "
                    "ACT on is one replica transition sustained for one "
                    "actuation. Expressed as a fraction of a window, that is "
                    "the delay percentile divided by the observation "
                    "interval, over the window's own bucket count. Two "
                    "scenarios whose occupancy distributions differ by less "
                    "than that differ by less than a single provisioning "
                    "action: no consumer can behave differently on them, so "
                    "they are near-duplicates whatever their hashes say. The "
                    "same quantity sets the far end, where the distributions "
                    "share no band within one actuation of each other",
    "why_this_relationship_and_not_a_fitted_one": "it is derived from the "
                                                  "observation convention "
                                                  "and the delay, not fitted "
                                                  "to any window. "
                                                  "Establishing it therefore "
                                                  "read no scenario of any "
                                                  "set -- stronger than the "
                                                  "tuning-only rule requires, "
                                                  "and recorded so a later "
                                                  "reader does not look for "
                                                  "fitting evidence that was "
                                                  "never needed",
    "evidence_used_to_establish_it": "none from any set. Were a future "
                                     "revision to need fitting evidence, it "
                                     "comes from the declared tuning "
                                     "sub-range and nowhere else",
    "no_value_because": "this threshold's value is read from the actuation "
                        "delay distribution, which does not exist. The "
                        "declaration is complete apart from the number, and "
                        "the number is not invented",
    "blocks": "Story 9.12's freeze. Until this threshold resolves, every "
              "near-duplicate comparison is UNDECIDABLE and the corpus cannot "
              "be shown free of near-duplicates. That is a freeze "
              "prerequisite in addition to the capacity ladder, the delay "
              "percentile and the timebase, and it is recorded in the "
              "deferred-work ledger and in this spec's directing artifacts "
              "rather than here alone",
}


def check_relationship_is_declared(threshold, where="near_duplicate"):
    """A threshold naming a source without a relationship is unfinished.

    This is the check Decision B turns on. `criteria.py` already requires a
    `why`; this requires the stronger thing -- a stated reason the awaited
    statistic BOUNDS this metric -- and refuses the row outright rather than
    accepting it as provisional.
    """
    if threshold.get("state") != "provisional":
        return threshold
    for field in ("awaits_record", "awaits_field", "awaits_statistic"):
        if not threshold.get(field):
            raise Refusal(
                "relationship_to_the_calibration_statistic_is_not_declared",
                "%s's threshold is provisional and carries no %r. A "
                "provisional threshold names the record, the field and the "
                "statistic it awaits" % (where, field))
    if not threshold.get("relationship"):
        raise Refusal(
            "relationship_to_the_calibration_statistic_is_not_declared",
            "%s's threshold names %r but states no relationship between the "
            "metric and that statistic. Naming a source is not justifying "
            "one: say why that statistic bounds this metric, or the row is "
            "unfinished rather than provisional"
            % (where, threshold.get("awaits_record")))
    if threshold.get("value") is not None:
        raise Refusal(
            "relationship_to_the_calibration_statistic_is_not_declared",
            "%s's threshold is marked provisional and carries the value %r. "
            "A provisional threshold carries no value"
            % (where, threshold["value"]))
    return threshold


def occupancy_distribution(doc):
    """The fraction of a window's buckets at each required replica count.

    Validates the WHOLE block, not just the denominator. The published claim
    that the metric lands in [0, 1] holds only if the counts sum to the stated
    total, so that is checked here rather than asserted in the artifact: a
    block whose counts sum to three times its total yields a distance of 3.0,
    which is a number the declaration says cannot occur.
    """
    block = doc.get("band_occupancy") or {}
    counts = block.get("buckets_by_required_replicas")
    total = block.get("total_buckets")
    where = doc.get("scenario_id")
    # `bool` is a subclass of `int`, so `True` passed the old test and was
    # used as a denominator of 1.
    if isinstance(total, bool) or not isinstance(total, int) or total <= 0:
        raise Refusal("a_scenario_carries_no_band_occupancy",
                      "scenario %r carries no usable `band_occupancy."
                      "total_buckets`, so its occupancy distribution cannot "
                      "be formed" % where)
    if not counts:
        raise Refusal("a_scenario_carries_no_band_occupancy",
                      "scenario %r carries no `band_occupancy."
                      "buckets_by_required_replicas`, so there is nothing for "
                      "the metric to read. An absent block is not an empty "
                      "distribution" % where)
    # Negative counts can sum to the right total and still break the bound:
    # `{"1": -5, "2": 15}` over 10 buckets measured 1.5 against a real vector,
    # and the declaration says 1.0 is the maximum. A count is a cardinality.
    bad = {k: v for k, v in counts.items()
           if isinstance(v, bool) or not isinstance(v, int) or v < 0}
    if bad:
        raise Refusal("a_scenario_carries_no_band_occupancy",
                      "scenario %r carries %s under `band_occupancy."
                      "buckets_by_required_replicas`. A bucket count is a "
                      "cardinality: a negative or non-integer one can still "
                      "sum to the stated total and break the metric's "
                      "declared [0, 1] bound"
                      % (where, ", ".join("%s: %r" % kv
                                          for kv in sorted(bad.items()))))
    counted = sum(counts.values())
    if counted != total:
        raise Refusal("a_scenario_carries_no_band_occupancy",
                      "scenario %r states %d total buckets and its occupancy "
                      "counts sum to %d. The metric is a distance between "
                      "DISTRIBUTIONS and its declared [0, 1] bound holds only "
                      "while they are ones" % (where, total, counted))
    return {int(k): v / total for k, v in counts.items()}


def band_occupancy_distance(left, right):
    """Half the L1 distance between two occupancy distributions, in [0, 1].

    Threshold-free by construction: it returns a number and decides nothing.
    """
    a = occupancy_distribution(left)
    b = occupancy_distribution(right)
    bands = set(a) | set(b)
    return sum(abs(a.get(band, 0.0) - b.get(band, 0.0))
               for band in bands) / 2.0


def is_exact_duplicate(left, right):
    """Identical demand series. No threshold is consulted.

    Absence of evidence is not evidence of identity: two documents carrying no
    demand block at all would otherwise compare `None == None` and be called
    duplicates, which is the one refusal here that is supposed to rest on
    positive evidence.
    """
    a, b = left.get("demand") or {}, right.get("demand") or {}
    if not isinstance(a.get("values"), list) \
            or not isinstance(b.get("values"), list):
        return False
    # Two EMPTY series are not an identical series either: `[] == []` is the
    # same absence of evidence as `None == None`, one level down.
    if not a["values"] or not b["values"]:
        return False
    # `scale` is load-bearing, not decoration: the series is fixed-point, so
    # 1900 at scale 1000 is 1.900 capacity units and 1900 at scale 100 is
    # 19.00. Equal values at unequal scales are different demand.
    return (a["values"] == b["values"] and a.get("scale") == b.get("scale"))


def near_duplicate_result(left, right, threshold=None):
    """The pair's state. UNDECIDABLE while the threshold is provisional."""
    if threshold is None:
        threshold = NEAR_DUPLICATE_THRESHOLD
    left_id = left.get("scenario_id")
    right_id = right.get("scenario_id")
    if is_exact_duplicate(left, right):
        raise Refusal(
            "exact_duplicate_across_sets",
            "%r and %r carry an identical demand series. No threshold is "
            "needed to call this a duplicate and none was used"
            % (left_id, right_id))
    distance = band_occupancy_distance(left, right)
    row = {
        "pair": [left_id, right_id],
        "metric": SIMILARITY_METRIC["name"],
        "distance": distance,
    }
    # The resolved branch exists so that resolving the threshold is a data
    # change and not a code change. Without it, a threshold that had acquired
    # its value would still have been reported UNDECIDABLE "because it
    # carries no value" -- a sentence contradicted by the value beside it.
    if threshold.get("state") != "provisional":
        value = threshold.get("value")
        if not isinstance(value, (int, float)) or isinstance(value, bool):
            raise Refusal(
                "relationship_to_the_calibration_statistic_is_not_declared",
                "the near-duplicate threshold states %r rather than "
                "`provisional`, so it must carry a numeric value, and it "
                "carries %r" % (threshold.get("state"), value))
        row["threshold"] = value
        # `<=` is the near-duplicate side: a distance at or under the
        # threshold is too similar to sit in two sets.
        row["state"] = "REFUSED" if distance <= value else "ADMITTED"
        row["because"] = (
            "distance %s against a resolved threshold of %s"
            % (distance, value))
        if row["state"] == "REFUSED":
            raise Refusal(
                "near_duplicate_across_sets",
                "%r and %r are %s apart under `%s`, at or under the resolved "
                "threshold %s. Two sets may not hold near-duplicates"
                % (left_id, right_id, distance,
                   SIMILARITY_METRIC["name"], value))
        return row
    check_relationship_is_declared(threshold)
    row["state"] = "UNDECIDABLE"
    row["because"] = ("the near-duplicate threshold is provisional: it awaits "
                      "%s and carries no value, so the distance is reported "
                      "and nothing is concluded from it"
                      % threshold["awaits_record"])
    return row


# ---------------------------------------------------------------------------
# The four CAP-6 disjointness rules
#
# Each names the artifact field it is read from, the refusal it raises, and
# its OTHER side -- because a rule that only names one degenerate end drives
# the corpus into the other.
# ---------------------------------------------------------------------------

def scenario_axis(doc):
    """The (form, unit) a scenario declares, or a refusal."""
    axis = (doc.get("provenance") or {}).get("split_axis") or {}
    form = axis.get("form")
    unit = axis.get("unit_index")
    if not form or unit is None:
        raise Refusal("a_scenario_carries_no_split_axis",
                      "scenario %r declares no `provenance.split_axis`, so "
                      "it cannot be placed on an axis and no disjointness "
                      "claim about it can be checked"
                      % doc.get("scenario_id"))
    return form, unit


def trace_key_of(doc):
    return (doc.get("provenance") or {}).get("trace_key")


def check_pair(vocabulary, left, right):
    """Temporal and event-structure disjointness, for one pair of one source.

    Both rules are ONE call: the axis the vocabulary registered IS the event
    structure for a source that has one, and the guard band is expressed in
    units of that axis. Delegated to `extract.check_axis_pair` so the band is
    enforced in exactly one place.
    """
    key = trace_key_of(left)
    if key != trace_key_of(right):
        return None
    _, unit_left = scenario_axis(left)
    _, unit_right = scenario_axis(right)
    with reraising_extract_refusals():
        axis = extract.axis_row(vocabulary, key)
        return extract.check_axis_pair(vocabulary, axis, unit_left, unit_right)


def barred_units_from_fits(fit_records):
    """The barred list, read from the committed records, never re-derived.

    Story 9.7 carries `barred_from_the_held_out_set` in EVERY fit record for
    this reason: the bar is a property of what a fit read, and re-deriving it
    here would make this tool's answer depend on re-running the fit.
    """
    if not fit_records:
        raise Refusal("the_barred_list_cannot_be_read",
                      "no fit record was supplied, so the barred list cannot "
                      "be read. It is read from the committed records and "
                      "never re-derived")
    seen = {}
    for name, record in sorted(fit_records.items()):
        barred = record.get("barred_from_the_held_out_set")
        if barred is None:
            raise Refusal(
                "the_barred_list_cannot_be_read",
                "fit record %r carries no `barred_from_the_held_out_set`. "
                "The list is the committed statement of what the fit read "
                "and a record without one cannot be honoured" % name)
        if not barred:
            raise Refusal(
                "the_barred_list_cannot_be_read",
                "fit record %r carries an EMPTY `barred_from_the_held_out_"
                "set`. Every fit read some window, so an empty list is an "
                "unwritten record rather than a fit that read nothing -- and "
                "it would make the rule unfireable while reporting ENFORCED"
                % name)
        seen[name] = tuple(barred)
    distinct = set(seen.values())
    if len(distinct) > 1:
        raise Refusal(
            "the_barred_list_cannot_be_read",
            "the committed fit records disagree about which units supplied "
            "fitting data: %s. One corpus has one barred list"
            % "; ".join("%s=%s" % (n, list(u)) for n, u in sorted(seen.items())))
    return sorted(distinct.pop())


def units_are_commensurable(vocabulary, trace_key, barred, unit):
    """Whether a scenario's unit index and the barred list count the same way.

    They do NOT for `worldcup98`, and a bare `unit in barred` would therefore
    be a refusal that cannot fire. The barred list is in the vocabulary's
    PROVIDER-day numbering -- `generate.TUNING_SUB_RANGE` reads it from the
    committed record, where the axis begins at the provider's own day boundary
    and is numbered from the trace's start -- while a scenario's
    `provenance.split_axis.unit_index` is the schema's UTC `epoch // 86400`.
    Both call the form `day`; they are two numberings of it.

    Derived, not hardcoded: a provider-day index lies in `[0, units_available)`
    and a UTC day number does not, so the incommensurability is read from the
    registered axis row rather than asserted about one trace.
    """
    if not barred:
        # `min()`/`max()` below would raise, and more importantly an empty
        # list makes the whole rule unfireable while reporting ENFORCED.
        return None, ("the barred list is empty, so there is no numbering to "
                      "identify and nothing for the rule to police")
    # `extract.axis_row` raises its own type; every refusal leaving this
    # module is one it declares.
    with reraising_extract_refusals():
        axis = extract.axis_row(vocabulary, trace_key)
    available = axis.get("units_available")
    if not isinstance(available, int):
        return None, ("the axis row carries no `units_available`, so the two "
                      "numberings cannot be compared")
    barred_inside = all(0 <= u < available for u in barred)
    unit_inside = 0 <= unit < available
    if barred_inside and unit_inside:
        return True, "both indices lie in the axis's own unit range"
    if barred_inside and not unit_inside:
        return False, (
            "the barred list %s..%s lies inside %s's %d declared axis units "
            "while the scenario's unit index %s does not, so the two are "
            "numbered differently and no comparison between them is "
            "meaningful"
            % (min(barred), max(barred), trace_key, available, unit))
    return None, ("the barred list itself lies outside the declared unit "
                  "range, so its numbering cannot be identified")


def check_statistic_disjointness(scenarios, barred, vocabulary,
                                 trace_key=None, set_name=HELD_OUT):
    """No scenario of the held-out set sits on a unit that was fitted on.

    Scoped to the trace the tuning sub-range names, because a unit index is
    only meaningful against its own source's axis -- and refused outright
    where the two indices are not even in the same numbering, rather than
    compared anyway and silently passed.
    """
    if trace_key is None:
        trace_key = generate.TUNING_SUB_RANGE["trace_key"]
    offending = []
    undecidable = []
    unidentifiable = []
    for doc in scenarios:
        if trace_key_of(doc) != trace_key:
            continue
        _, unit = scenario_axis(doc)
        same, why = units_are_commensurable(vocabulary, trace_key, barred,
                                            unit)
        if same is False:
            undecidable.append((doc.get("scenario_id"), unit, why))
            continue
        if same is None:
            # A DIFFERENT undecidable: the axis row or the barred list is
            # unreadable, so we cannot even say the numberings differ.
            # Reporting it as Story 9.14's known mismatch would attribute a
            # broken input to a registered declaration question.
            unidentifiable.append((doc.get("scenario_id"), unit, why))
            continue
        if unit in barred:
            offending.append((doc.get("scenario_id"), unit))
    if offending:
        raise Refusal(
            "held_out_unit_supplied_fitting_data",
            "%s offers %s, which sit on %s unit(s) that supplied fitting "
            "data (barred: %s). The bar is a property of what was read, not "
            "of what the set is called"
            % (set_name,
               ", ".join("%r (unit %s)" % pair for pair in offending),
               trace_key, barred))
    if unidentifiable:
        raise Refusal(
            "statistic_disjointness_numbering_cannot_be_identified",
            "%s offers %s of %s and the numbering of the barred list cannot "
            "be identified at all: %s. This is NOT the registered "
            "provider-day/UTC mismatch Story 9.14 carries -- that one is "
            "identified and refused under its own key -- it is an unreadable "
            "axis row or an unusable barred list, and attributing it to the "
            "known question would hide a broken input behind a known gap"
            % (set_name,
               ", ".join("%r (unit %s)" % (i, u)
                         for i, u, _ in unidentifiable),
               trace_key, unidentifiable[0][2]))
    if undecidable:
        raise Refusal(
            "statistic_disjointness_is_undecidable_the_numberings_differ",
            "%s offers %s of %s and the barred list cannot be compared "
            "against it: %s. The rule is NOT satisfied and NOT violated -- it "
            "is undecidable, and a comparison that cannot fire must not be "
            "reported as a pass. Settling it is the registered day-boundary "
            "question Story 9.14 carries, not this tool's to decide"
            % (set_name,
               ", ".join("%r (unit %s)" % (i, u) for i, u, _ in undecidable),
               trace_key, undecidable[0][2]))
    considered = [d for d in scenarios if trace_key_of(d) == trace_key]
    skipped = sorted({trace_key_of(d) for d in scenarios
                      if trace_key_of(d) != trace_key})
    return {"checked_against": sorted(barred), "trace_key": trace_key,
            # An empty check is not an enforced one. The freeze already
            # refuses an empty corpus on this principle; reporting ENFORCED
            # over nothing would say the rule had bitten when it had no
            # subject, which is the same claim in a quieter place.
            "state": "ENFORCED" if considered else "ENFORCED_VACUOUSLY",
            "scenarios_checked": len(considered),
            "traces_not_checked": skipped,
            "only_one_trace_is_checked":
                "the barred list is read from the fit records as ONE list and "
                "the fits name a single trace, so only that trace's scenarios "
                "are compared against it. Scenarios of any other source are "
                "reported here as unchecked rather than passed over silently; "
                "a second source's fit records would need the barred list "
                "keyed per trace before this rule could cover it",
            "read_from": "the committed fit records' "
                         "`barred_from_the_held_out_set`"}


_REQUIRED = object()


def check_tuning_change(previous_units, proposed_units, held_out_allocated,
                        fitted_units=_REQUIRED):
    """Story 9.7's first and third carried rules, enforced here.

    Widening is permitted ONLY before held-out allocation; narrowing below the
    units the fits read is refused outright, whenever it happens.
    """
    # No default. `fitted_units` defaulting to `previous_units` silently
    # disabled the narrowing refusal for any caller that omitted it, and the
    # units a fit READ are not the units the tuning set currently holds.
    if fitted_units is _REQUIRED:
        raise Refusal(
            "narrowing_invalidates_every_fitted_range",
            "`fitted_units` was not supplied. The narrowing rule is about the "
            "units the FITS read, which is a committed fact, not about "
            "whatever the tuning set happens to hold now -- so there is no "
            "safe default and guessing one disables the rule")
    previous = set(previous_units)
    proposed = set(proposed_units)
    fitted = set(fitted_units)
    removed = sorted(fitted - proposed)
    if removed:
        raise Refusal(
            "narrowing_invalidates_every_fitted_range",
            "the proposed tuning set drops unit(s) %s that the committed "
            "fits read. A range fitted over them is a measurement of them; "
            "narrowing does not make the range narrower, it makes it a "
            "figure with no source" % removed)
    added = sorted(proposed - previous)
    if added and held_out_allocated:
        raise Refusal(
            "tuning_widened_after_held_out_allocation",
            "the proposed tuning set adds unit(s) %s and the held-out set is "
            "already allocated. By then the comparison that would detect a "
            "leak has been made, and adding units cannot be distinguished "
            "from choosing units that flattered the held-out figures" % added)
    return {"added": added, "removed": removed,
            "held_out_allocated": bool(held_out_allocated)}


def require_trace_keys(scenarios_by_set, *set_names):
    """Every scenario in the named sets names its source, or refuse.

    `sorted()` over a set holding `None` raises a TypeError, and before that
    `None` counted as a second source and made source disjointness report
    SATISFIED on two keyless files.
    """
    missing = [(name, doc.get("scenario_id"))
               for name in set_names
               for doc in scenarios_by_set.get(name, [])
               if trace_key_of(doc) is None]
    if missing:
        raise Refusal(
            "a_scenario_carries_no_split_axis",
            "%s declare no `provenance.trace_key`, so the source they were "
            "cut from is unknown. An unknown source is not a second source"
            % ", ".join("%r in %r" % (sid, name) for name, sid in missing))


def source_disjointness(scenarios_by_set):
    """CAP-6's fourth rule: available or stated, never silently skipped.

    Enforced only WHERE IT IS AVAILABLE -- which is the requirement's own
    wording. Where one source qualifies, the non-availability is reported as a
    stated limitation rather than passed over.
    """
    require_trace_keys(scenarios_by_set, "selection", HELD_OUT)
    selection = {trace_key_of(d)
                 for d in scenarios_by_set.get("selection", [])}
    held = {trace_key_of(d) for d in scenarios_by_set.get(HELD_OUT, [])}
    shared = sorted(selection & held)
    sources = sorted(selection | held)
    scope = ("CAP-6 scopes this rule to the SELECTION and HELD-OUT sets -- "
             "'the held-out set uses a different window from a different "
             "source than the selection set' -- so the tuning set is "
             "deliberately not read here. Tuning-to-held-out leakage is the "
             "statistic-disjointness rule's, which bars every unit a fit "
             "read; the two rules are not substitutes and neither covers the "
             "other's direction")
    if len(sources) < 2:
        return {
            "available": False,
            "state": "STATED LIMITATION",
            "sources": sources,
            "scope": scope,
            "because": "fewer than two sources are present across the "
                       "selection and held-out sets, so a different source "
                       "cannot be chosen. CAP-6 requires source disjointness "
                       "'where it is available' and this is where it is not",
        }
    if shared:
        return {
            "available": True,
            "state": "NOT SATISFIED",
            "scope": scope,
            "shared_sources": shared,
            "because": "more than one source qualifies and the selection and "
                       "held-out sets still draw on %s. Where a different "
                       "source is available it is used" % shared,
        }
    return {"available": True, "state": "SATISFIED", "sources": sources,
            "scope": scope}


def temporal_claim(vocabulary, scenarios):
    """What may be claimed per source, and the limitation where it may not.

    An entity axis gives disjointness on the entity and on nothing else, so
    the limitation is attached VERBATIM from the vocabulary rather than
    paraphrased, and the source is not refused: refusing it would drop the
    only second source source-disjointness has.
    """
    rows = []
    for key in sorted({trace_key_of(d) for d in scenarios if trace_key_of(d)}):
        axis = extract.axis_row(vocabulary, key)
        row = {"trace_key": key, "axis": axis.get("axis"),
               "temporal_disjointness": axis.get("temporal_disjointness")}
        if not extract.is_temporal_axis(axis.get("axis")):
            row["limitation"] = \
                vocabulary["split_axis"]["entity_axis_limitation"]
            row["not_refused_because"] = (
                "refusing a source whose axis carries no temporal claim "
                "would drop the only second source the held-out set's source "
                "disjointness has. The claim is recorded, not manufactured")
        rows.append(row)
    return rows


# ---------------------------------------------------------------------------
# Assignment and the freeze
# ---------------------------------------------------------------------------

def check_set_name(name, named_explicitly=()):
    if name not in SET_NAMES:
        raise Refusal("unknown_set_name",
                      "%r is not one of the declared set directories (%s)"
                      % (name, ", ".join(SET_NAMES)))
    if name == HELD_OUT and name not in set(named_explicitly):
        raise Refusal("held_out_not_requested_by_name",
                      "the held-out set was reached without being named. %s"
                      % REQUESTED_BY_NAME)
    return name


def assign(scenarios_by_set, vocabulary, fit_records, named_explicitly=(),
           tuning_change=None):
    """Run every rule over a proposed assignment. Refuses or reports."""
    for name in scenarios_by_set:
        check_set_name(name, named_explicitly=named_explicitly)

    everything = [doc for name in sorted(scenarios_by_set)
                  for doc in scenarios_by_set[name]]

    # Interval comparability, per set. A set that mixes intervals cannot be
    # summarised at all, so it is refused before anything is claimed about it.
    intervals = {}
    for name, docs in sorted(scenarios_by_set.items()):
        if not docs:
            continue
        missing = [d.get("scenario_id") for d in docs
                   if "observation_interval_seconds" not in d]
        if missing:
            raise Refusal(
                "a_scenario_carries_no_observation_interval",
                "set %r offers %s, which declare no "
                "`observation_interval_seconds`. The interval is carried as "
                "DATA rather than assumed, so a file without one cannot be "
                "compared with any other" % (name, ", ".join(map(repr,
                                                                 missing))))
        try:
            intervals[name] = scenario_schema.refuse_to_pool(docs)
        except scenario_schema.Refusal as refusal:
            raise Refusal(refusal.key, "set %r: %s" % (name, refusal.message))

    pairs = []
    names = sorted(scenarios_by_set)
    for i, left_set in enumerate(names):
        for right_set in names[i:]:
            for a_index, left in enumerate(scenarios_by_set[left_set]):
                start = a_index + 1 if left_set == right_set else 0
                for right in scenarios_by_set[right_set][start:]:
                    admitted = check_pair(vocabulary, left, right)
                    across = left_set != right_set
                    row = {"sets": [left_set, right_set],
                           "scenarios": [left.get("scenario_id"),
                                         right.get("scenario_id")],
                           # `check_pair` returns None for a pair of two
                           # sources, meaning "this rule makes no claim".
                           # Published as a bare null that reads exactly like
                           # a pass, so the row says which it is.
                           "axis_pair": admitted if admitted is not None else {
                               "state": "NOT APPLICABLE",
                               "because": "%s and %s are windows of different "
                                          "sources, and a guard band is "
                                          "expressed in units of one source's "
                                          "own axis. Source disjointness is "
                                          "the rule that covers this pair"
                                          % (trace_key_of(left),
                                             trace_key_of(right))}}
                    if across:
                        row["near_duplicate"] = near_duplicate_result(left,
                                                                      right)
                    pairs.append(row)

    barred = barred_units_from_fits(fit_records)
    statistic = check_statistic_disjointness(
        scenarios_by_set.get(HELD_OUT, []), barred, vocabulary)

    result = {
        "sets": {name: [d.get("scenario_id") for d in docs]
                 for name, docs in sorted(scenarios_by_set.items())},
        "observation_interval_seconds": intervals,
        "pairs": pairs,
        "statistic_disjointness": statistic,
        "source_disjointness": source_disjointness(scenarios_by_set),
        "temporal_claims": temporal_claim(vocabulary, everything),
        "held_out_requested_by_name": HELD_OUT in set(named_explicitly),
    }
    if tuning_change is not None:
        result["tuning_change"] = check_tuning_change(**tuning_change)
    return result


def freeze(set_name, scenarios, named_explicitly=(), corpus_root=None):
    """Hash a set, or refuse. Nothing is freezable today and that is the point.

    Provisionality is DERIVED from each file's own content via the schema's
    own derivation; the carried `awaiting` list is never read to decide it.
    """
    check_set_name(set_name, named_explicitly=named_explicitly)
    require_corpus_root(corpus_root)
    if not scenarios:
        raise Refusal(
            "no_corpus_to_freeze",
            "the %r set holds no scenario. An empty set is not a frozen set"
            % set_name)
    for doc in scenarios:
        derivation = scenario_schema.derive_dependencies(doc)
        if derivation["provisional"]:
            raise Refusal(
                "freeze_refuses_a_provisional_scenario",
                "scenario %r is provisional: %s do not resolve. The "
                "derivation is over the file's own content and its carried "
                "`awaiting` list was not read"
                % (doc.get("scenario_id"),
                   ", ".join("`%s`" % k for k in derivation["unresolved"])))
    # Sorted, because the hash must be over the set's MEMBERSHIP. The list
    # arrives in `os.listdir` order, so renaming a file would otherwise change
    # a frozen set's hash without changing a single member -- and an analysis
    # plan citing the old hash would look falsified.
    payload = json.dumps(
        sorted(scenario_schema.scenario_content_hash(d) for d in scenarios),
        separators=(",", ":")).encode("utf-8")
    return {"set": set_name, "members": len(scenarios),
            "content_sha256": hashlib.sha256(payload).hexdigest()}


# ---------------------------------------------------------------------------
# The registered declaration
# ---------------------------------------------------------------------------

RULES = [
    {
        "rule": "temporal disjointness",
        "refuses": "two windows of one source closer than the declared guard "
                   "band, because adjacent windows of an autocorrelated "
                   "trace are near-duplicates",
        "read_from": "vocabulary.json, split_axis.guard_band and "
                     "split_axis.minimum_guard_bands_for_a_temporal_axis",
        "enforced_by": "extract.check_axis_pair, imported and not restated",
        "refusal_key": "guard_band_violated",
        "other_side": "a band so wide that one source supplies only one "
                      "window leaves the set with no second source and no "
                      "pool to select from. The band is read from the "
                      "registered axis rather than widened here, and "
                      "`extract.could_supply_both_halves` derives whether a "
                      "source can still supply both halves under it",
        "not_claimed_where": "a source whose axis is the entity. The "
                             "vocabulary states the limitation and this tool "
                             "records it rather than enforcing a property "
                             "that does not hold",
    },
    {
        "rule": "event-structure disjointness",
        "refuses": "two windows sharing one unit of their source's declared "
                   "axis, so that two near-identical windows of one day "
                   "cannot straddle two sets",
        "read_from": "vocabulary.json, split_axis.per_trace[].axis -- the "
                     "three concrete forms are `day`, `day_file` and `entity`",
        "enforced_by": "extract.check_axis_pair, same call as the temporal "
                       "rule, because the registered axis IS the event "
                       "structure for a source that has one",
        "refusal_key": "windows_share_an_axis_unit",
        "other_side": "an axis drawn so finely that every window is its own "
                      "unit makes the rule vacuous. The axis is registered "
                      "before any window is cut, which is what stops it "
                      "being chosen to fit the windows that were",
    },
    {
        "rule": "statistic disjointness",
        "refuses": "a held-out scenario on any axis unit that supplied "
                   "fitting data, whether or not the tuning set is later "
                   "widened",
        "read_from": "the committed fit records' "
                     "`barred_from_the_held_out_set`, which Story 9.7 "
                     "carries in every one of them for this purpose",
        "enforced_by": "this tool, from the committed list. It is never "
                       "re-derived, because re-deriving would make the "
                       "answer depend on re-running the fit",
        "refusal_key": "held_out_unit_supplied_fitting_data",
        "other_side": "barring so much that the held-out set has nothing "
                      "left is a refusal too, not a success. The tuning "
                      "sub-range is confined to fourteen of this source's "
                      "ninety-two units for exactly that reason",
        "also_enforces": "the tuning set may be WIDENED only before held-out "
                         "allocation, and NARROWING it invalidates every "
                         "fitted range. Both are Story 9.7's carried rules "
                         "and both are refusals here",
        "undecidable_today_for_worldcup98": "the barred list is in the "
                                            "vocabulary's PROVIDER-day "
                                            "numbering (units 6..19 of 92) "
                                            "and a scenario's "
                                            "`provenance.split_axis."
                                            "unit_index` is the schema's UTC "
                                            "`epoch // 86400`. Both call the "
                                            "form `day` and they are two "
                                            "numberings of it, so a bare "
                                            "membership test between them "
                                            "could never fire. This tool "
                                            "derives the mismatch from the "
                                            "registered axis row and refuses "
                                            "`statistic_disjointness_is_"
                                            "undecidable_the_numberings_"
                                            "differ` rather than reporting a "
                                            "pass. Settling it is the "
                                            "registered day-boundary "
                                            "question Story 9.14 carries: it "
                                            "edits a content-hashed artifact "
                                            "either way and is a human "
                                            "decision",
    },
    {
        "rule": "source disjointness where it is available",
        "refuses": "a held-out set drawn from the same source as the "
                   "selection set wherever more than one source qualifies",
        "read_from": "each scenario's own provenance.trace_key",
        "enforced_by": "this tool",
        "refusal_key": None,
        "other_side": "requiring it where only one source qualifies would "
                      "empty the held-out set. CAP-6's own wording is 'where "
                      "it is available', so where it is not the tool records "
                      "a STATED LIMITATION and does not pretend the property "
                      "holds",
    },
    {
        "rule": "near-duplicate refusal across sets",
        "refuses": "an identical demand series in two sets outright; a "
                   "merely similar one is UNDECIDABLE while the threshold is "
                   "provisional",
        "read_from": "each scenario's own band_occupancy block",
        "enforced_by": "this tool",
        "refusal_key": "exact_duplicate_across_sets",
        "other_side": "see the metric's own two-sidedness: a distance near "
                      "one means the sets share no replica band and measure "
                      "extrapolation rather than generalisation",
        "why_an_axis_is_not_enough": "two windows from different days, or "
                                     "two synthetic draws from different "
                                     "seeds, can be statistically "
                                     "near-identical while every hash and "
                                     "every seed differs. Distinct bytes are "
                                     "not independence",
    },
]

# CAP-6 is held INCOMPLETE until each of these reports met: true (user
# direction, 2026-12-22). Two of the three are open for reasons this story
# measured rather than inherited, and the third is the structural one. None
# of them is closable here.
CAP_6_COMPLETION_CONDITIONS = [
    {
        "condition": "a non-provisional scenario is writable at all",
        "met": False,
        "state": "UNDECIDABLE",
        "because": "the discriminability block is mandatory and "
                   "provisionality is derived from a file's own content, so "
                   "every scenario anyone can write is `provisional: true` "
                   "and the freeze refuses each one",
        "awaits": "the capacity ladder record and the delay distribution",
        "owned_by": "Story 10.8 of spec-calibration-records, then Story 9.14",
        "observable_when_fixed": "`freeze` stops raising "
                                 "`freeze_refuses_a_provisional_scenario` "
                                 "over the real corpus",
    },
    {
        "condition": "statistic disjointness can be CHECKED for every source "
                     "in the corpus, not merely declared",
        "met": False,
        "state": "UNDECIDABLE",
        "because": "the barred-unit list is in the vocabulary's provider-day "
                   "numbering while a scenario's `unit_index` is the "
                   "schema's UTC `epoch // 86400`, and both are labelled "
                   "`day`. A membership test between them can never fire, so "
                   "the rule that keeps tuning evidence out of the held-out "
                   "set cannot run for `worldcup98` at all. Refused, never "
                   "reported as a pass",
        "awaits": "one numbering for the `day` axis form -- a declaration "
                  "change to either the schema or the vocabulary, both of "
                  "which move a registered content hash",
        "owned_by": "Story 9.14, which carries this as a blocking "
                    "prerequisite BEFORE ADMISSION, not only before emission",
        "observable_when_fixed": "`units_are_commensurable` stops returning "
                                 "false and the UNDECIDABLE case becomes "
                                 "either ENFORCED or "
                                 "`held_out_unit_supplied_fitting_data`",
    },
    {
        "condition": "a merely-similar scenario pair can be judged a "
                     "near-duplicate or not",
        "met": False,
        "state": "UNDECIDABLE",
        "because": "the threshold is provisional and carries no value, so "
                   "only the exact-duplicate half of the rule bites and "
                   "every non-identical pair is UNDECIDABLE",
        "awaits": "the delay distribution record, through the relationship "
                  "declared in `near_duplicate_threshold`. No further "
                  "measurement is needed here: the relationship is analytic",
        "owned_by": "Story 9.12, blocked on it in addition to the three "
                    "calibration records (user decision, 2026-12-22)",
        "observable_when_fixed": "`near_duplicate_result` returns ADMITTED "
                                 "or REFUSED instead of UNDECIDABLE for a "
                                 "pair at a measured distance",
    },
]


FREEZE_DECLARATION = {
    "what_freezing_is": "recording one content hash over the content hashes "
                        "of a set's members, so an analysis plan can cite the "
                        "set before any run",
    "refuses_a_provisional_scenario": "provisionality is DERIVED from each "
                                      "file's own content by "
                                      "`scenario_schema.derive_dependencies` "
                                      "and the carried `awaiting` list is "
                                      "never read to decide it. A tool that "
                                      "read the list would reinstate the "
                                      "hole Story 9.5 closed",
    "held_out_requested_by_name": REQUESTED_BY_NAME,
    "cap_6_is_not_complete_on_this_story": "no set is freezable today, and "
                                           "the reason is structural rather "
                                           "than a missing feature: the "
                                           "discriminability block is "
                                           "mandatory, so every scenario "
                                           "anyone can write is "
                                           "`provisional: true` awaiting the "
                                           "capacity ladder and the delay "
                                           "distribution. The freeze is "
                                           "implemented, exercised and "
                                           "refused -- it is not deferred",
    "additionally_blocked_by": "the near-duplicate threshold, which is "
                               "provisional, AND statistic disjointness, "
                               "which is UNDECIDABLE for `worldcup98`. "
                               "Neither is a missing feature and neither "
                               "substitutes for the other: a corpus cannot "
                               "be shown free of near-duplicates while every "
                               "comparison is UNDECIDABLE, and a set cannot "
                               "be shown free of tuning leakage while the "
                               "rule that would catch one cannot run. Both "
                               "are Story 9.12 prerequisites beyond the "
                               "three calibration records",
    # CAP-6 is a capability, not a file. Stating "not complete" in prose
    # leaves a reader to guess what would complete it, so the conditions are
    # carried as data: each names what it awaits and which story owns it.
    # A consumer that wants to know whether CAP-6 is claimable reads this,
    # and `all_conditions_met` is False while any `met` is False.
    "cap_6_completion_conditions": CAP_6_COMPLETION_CONDITIONS,
    "cap_6_may_be_claimed_when": "every condition below reports `met: true`. "
                                 "Until then CAP-6 is INCOMPLETE, whatever "
                                 "else has shipped. The freeze being "
                                 "implemented and exercised is not one of "
                                 "the conditions -- it is what makes the "
                                 "incompleteness demonstrable rather than "
                                 "asserted",
}

# Numbers that are COUNTS READ FROM UPSTREAM rather than figures chosen here.
# Everything else numeric in the artifact fails the check, which is what keeps
# a similarity threshold from being typed in while describing one.
#
# Keyed by FULL PATH, with `[]` standing for any list index -- not by bare key
# name. A bare name exempted the key wherever it appeared at any depth, so
# `near_duplicate_threshold.units = 0.05` was an invented threshold the gate
# could not see. The name of a count is not a licence to write a number.
THRESHOLD_CHECK_EXEMPT_PATHS = {
    "schema_version": "this artifact's own version",
    "set_count": "how many sets the schema declares",
    "barred_from_the_held_out_set": "read from the committed fit records",
    "minimum_guard_bands": "read from vocabulary.json, not chosen here",
    "tuning_sub_range.units": "the tuning sub-range's membership, read from "
                              "generate.py",
    "tuning_sub_range.first_unit": "read from generate.py's declaration",
    "tuning_sub_range.last_unit": "read from generate.py's declaration",
    "tuning_sub_range.unit_count": "read from generate.py's declaration",
    "axis_table_read_from_the_vocabulary[].could_supply_both_halves."
    "minimum_guard_bands": "read from vocabulary.json's axis row",
    "axis_table_read_from_the_vocabulary[].could_supply_both_halves."
    "units_available": "read from vocabulary.json's axis row",
    "axis_table_read_from_the_vocabulary[].could_supply_both_halves."
    "units_needed": "derived by extract.could_supply_both_halves from the "
                    "guard band, not chosen here",
}

# Kept as a name so the generated document can still list the reasons.
THRESHOLD_CHECK_EXEMPT_KEYS = THRESHOLD_CHECK_EXEMPT_PATHS


def normalize_path(path):
    """`a[3].b` -> `a[].b`, so one exemption covers a list of rows."""
    return re.sub(r"\[\d+\]", "[]", path)


def iter_numbers(node, path="", exempt=None):
    """Every int or float the artifact carries that is not an exempt LEAF.

    An exemption covers one scalar at one path and never a subtree: skipping
    the subtree let `similarity_metric.units.secret_threshold` through,
    because `units` was exempt and the walk stopped there. Matching on the
    full path closes the second half of the same hole -- a number written at
    `near_duplicate_threshold.units` is not the tuning sub-range's membership.
    """
    if exempt is None:
        exempt = THRESHOLD_CHECK_EXEMPT_PATHS
    if isinstance(node, dict):
        for key, value in node.items():
            here = "%s.%s" % (path, key) if path else key
            if normalize_path(here) in exempt \
                    and _is_scalar_or_scalar_list(value):
                continue
            yield from iter_numbers(value, here, exempt)
    elif isinstance(node, list):
        for index, value in enumerate(node):
            yield from iter_numbers(value, "%s[%d]" % (path, index), exempt)
    elif isinstance(node, bool):
        return
    elif isinstance(node, (int, float)):
        yield path, node


def _is_scalar_or_scalar_list(value):
    """A count, or a flat list of them -- never a nested structure."""
    if isinstance(value, bool):
        return True
    if isinstance(value, (int, float, str)) or value is None:
        return True
    if isinstance(value, list):
        return all(isinstance(v, (int, float, str)) and not isinstance(v, bool)
                   or isinstance(v, bool) or v is None for v in value)
    return False


def _exempt_paths_present(node, path=""):
    """Every path in the artifact that an exemption names."""
    if isinstance(node, dict):
        for key, value in node.items():
            here = "%s.%s" % (path, key) if path else key
            if normalize_path(here) in THRESHOLD_CHECK_EXEMPT_PATHS:
                yield here
            yield from _exempt_paths_present(value, here)
    elif isinstance(node, list):
        for index, value in enumerate(node):
            yield from _exempt_paths_present(value, "%s[%d]" % (path, index))


def check_no_similarity_threshold(registered):
    """No bare number under a key this artifact does not exempt.

    The near-duplicate threshold is provisional and carries no value. A number
    written in while describing the metric is exactly the invented figure this
    component refuses, and prose alone would not catch it.
    """
    errors = []
    # An exemption that covers nothing is an escape hatch waiting for a
    # number: `entities` was exempt and no value in the artifact sat under it.
    used = {normalize_path(p) for p in _exempt_paths_present(registered)}
    for path in sorted(set(THRESHOLD_CHECK_EXEMPT_PATHS) - used):
        errors.append(
            "%s is exempted from the similarity-threshold check and no value "
            "in the artifact sits at that path. An exemption that covers "
            "nothing is an open door: remove it, or the first number written "
            "there ships unchecked" % path)
    for path, value in iter_numbers(registered):
        errors.append(
            "%s carries the bare number %r under a key this artifact does "
            "not exempt. A similarity threshold is not chosen here: it is "
            "provisional and carries no value, and a count read from "
            "upstream must be listed in THRESHOLD_CHECK_EXEMPT_KEYS with the "
            "reason it is a measurement rather than a bound" % (path, value))
    return errors


def require_corpus_root(corpus_root=None):
    """The corpus root, or the one refusal both callers share.

    Stated once: `freeze` and `load_corpus` both need it and a second copy of
    the message is a second thing to keep in step.
    """
    root = corpus_root if corpus_root is not None else CORPUS_ROOT
    if not os.path.isdir(root):
        raise Refusal(
            "no_corpus_to_freeze",
            "there is no corpus at %s. No scenario file is writable by "
            "anyone until the capacity ladder exists as a record a scenario "
            "can cite and Story 9.14 emits one, so there is nothing to "
            "freeze. An empty corpus is never an empty success"
            % os.path.relpath(root, HERE))
    return root


def load_corpus(set_name, corpus_root=None):
    """Every scenario filed under one set, in the layout Story 9.5 fixed.

    Returns a list, and raises only for a corpus root that is absent -- an
    empty but existing set directory is the freeze's refusal to make, not
    this loader's.
    """
    root = require_corpus_root(corpus_root)
    directory = os.path.join(root, set_name)
    if not os.path.isdir(directory):
        return []
    scenarios = []
    for name in sorted(os.listdir(directory)):
        if not name.endswith(".json"):
            continue
        path = os.path.join(directory, name)
        with open(path, encoding="utf-8") as handle:
            doc = json.load(handle)
        if not isinstance(doc, dict):
            raise Refusal(
                "no_corpus_to_freeze",
                "%s holds a %s where a scenario object was expected. Every "
                "later step indexes it by field name, so this is refused "
                "here rather than surfacing as a traceback from the hasher"
                % (os.path.join(set_name, name), type(doc).__name__))
        scenarios.append(doc)
    return scenarios


def load_fit_records(directory=FITS_DIR):
    records = {}
    if not os.path.isdir(directory):
        return records
    for name in sorted(os.listdir(directory)):
        if not name.endswith(".json"):
            continue
        with open(os.path.join(directory, name), encoding="utf-8") as handle:
            records[name[:-5]] = json.load(handle)
    return records


def build(vocabulary, fit_records):
    sub_range = generate.TUNING_SUB_RANGE
    axis_rows = []
    for row in vocabulary["split_axis"]["per_trace"]:
        axis_rows.append({
            "trace_key": row["trace_key"],
            "axis": row["axis"],
            "temporal_disjointness": row.get("temporal_disjointness"),
            "could_supply_both_halves": extract.could_supply_both_halves(
                vocabulary, row),
        })
    return {
        "schema_version": SCHEMA_VERSION,
        "declares": "the leakage rules a scenario-to-set assignment is "
                    "refused by, the similarity metric a near-duplicate is "
                    "measured with, and what freezing a set means. It cuts "
                    "no window, fits no range and classifies nothing",
        "set_count": len(SET_NAMES),
        "sets": SETS,
        "rules": RULES,
        "similarity_metric": SIMILARITY_METRIC,
        "near_duplicate_threshold": check_relationship_is_declared(
            NEAR_DUPLICATE_THRESHOLD),
        "freeze": FREEZE_DECLARATION,
        "states": {
            # Read from criteria.py, which owns the precedence. A default
            # here would be a second declaration that could silently diverge
            # -- the exact failure this component's pitfall list records.
            "precedence": list(criteria_module.STATE_PRECEDENCE),
            "read_from": "criteria.py's STATE_PRECEDENCE, imported rather "
                         "than restated. criteria.json already says an "
                         "UNDECIDABLE window is 'refused by the freeze', so "
                         "that sentence and this tool are one declaration",
            "undecidable_means": "the rule applies and its threshold does "
                                 "not resolve. Neither a pass nor a failure, "
                                 "and never silently admitted",
        },
        "axis_table_read_from_the_vocabulary": axis_rows,
        "minimum_guard_bands": extract.minimum_guard_bands(vocabulary),
        "tuning_sub_range": {
            "trace_key": sub_range["trace_key"],
            "axis_form": sub_range["axis_form"],
            "first_unit": sub_range["first_unit"],
            "last_unit": sub_range["last_unit"],
            "unit_count": sub_range["unit_count"],
            "units": list(sub_range["units"]),
            "ratified_here": "Story 9.7 made this split decision "
                             "provisionally, on this story's behalf, and "
                             "said so in the artifact. This story ratifies "
                             "it and enforces its three rules",
        },
        "barred_from_the_held_out_set": barred_units_from_fits(fit_records),
        "refusal_keys": REFUSAL_KEYS,
        "reads": {
            "vocabulary.json": "the registered split axis and guard band",
            "fits/*.json": "the barred-unit list, read and never re-derived",
            "scenario_schema.py": "the set directories, the provisionality "
                                  "derivation and the pooling refusal",
            "extract.py": "the axis-pair checker and the both-halves "
                          "derivation",
        },
        "writes_no_scenario_file": "no scenario is writable by anyone until "
                                   "the capacity ladder exists and Story "
                                   "9.14 emits one. This tool assigns and "
                                   "freezes; it authors nothing",
    }


def canonical(declaration):
    return json.dumps(declaration, sort_keys=True, ensure_ascii=False,
                      separators=(",", ":")).encode("utf-8")


def content_hash(declaration):
    return hashlib.sha256(canonical(declaration)).hexdigest()


def register(declaration):
    digest = content_hash(declaration)
    registered = dict(declaration)
    registered["registration"] = {
        "content_sha256": digest,
        "covers": "the leakage rules, the similarity metric and the freeze "
                  "declaration together, because a consumer that reads one "
                  "must know which version of the others it was fixed against",
        "hashed_over": "this artifact with the `registration` block removed, "
                       "serialized with sorted keys and no insignificant "
                       "whitespace. Strip the block, hash what is left, "
                       "compare",
        "derived_from": "vocabulary.json and the committed fit records under "
                        "fits/, which is why check-profiles can rebuild and "
                        "compare this artifact without the source archives",
    }
    return registered


def verify_registration(registered):
    if "registration" not in registered:
        raise Refusal("edited_after_registration",
                      "the artifact carries no registration block, so its "
                      "content hash cannot be checked")
    block = registered["registration"]
    if "content_sha256" not in block:
        raise Refusal("edited_after_registration",
                      "the registration block carries no content_sha256, so "
                      "there is no stated hash to compare against")
    stated = block["content_sha256"]
    stripped = {k: v for k, v in registered.items() if k != "registration"}
    recomputed = content_hash(stripped)
    return stated, recomputed, stated == recomputed


# ---------------------------------------------------------------------------
# The generated document
# ---------------------------------------------------------------------------

GENERATED_BANNER = (
    "<!-- Generated by split.py from split.json. Do not edit by hand: "
    "check-profiles re-renders this file and fails on any difference, and "
    "re-running the tool overwrites it. -->")


def sentence(text):
    return text[:1].upper() + text[1:] if text else text


def cell(value):
    """`None` must not read the same as a positive answer."""
    if value is None:
        return "—"
    if isinstance(value, bool):
        return "yes" if value else "no"
    return "`%s`" % value


def escape(text):
    return str(text).replace("|", "\\|")


def table(headers, rows):
    lines = ["| " + " | ".join(escape(h) for h in headers) + " |",
             "|" + "---|" * len(headers)]
    for row in rows:
        lines.append("| " + " | ".join(escape(c) for c in row) + " |")
    return lines


def render(registered):
    reg = registered["registration"]
    threshold = registered["near_duplicate_threshold"]
    metric = registered["similarity_metric"]
    lines = [
        "# Split assignment and the leakage refusals",
        "",
        GENERATED_BANNER,
        "",
        sentence(registered["declares"]) + ".",
        "",
        "Registered `%s`." % reg["content_sha256"],
        "",
        "## The three sets",
        "",
    ]
    lines += table(
        ["Set", "AD-27 name", "What it is", "Composition rule"],
        [[name, body["ad_27_name"], body["what_it_is"],
          body["composition_rule"]]
         for name, body in sorted(registered["sets"].items())])
    lines += ["", "## The rules", ""]
    lines += table(
        ["Rule", "Refuses", "Read from", "Enforced by", "Refusal key",
         "The other side"],
        [[r["rule"], r["refuses"], r["read_from"], r["enforced_by"],
          "`%s`" % r["refusal_key"] if r["refusal_key"] else "—",
          r["other_side"]]
         for r in registered["rules"]])
    lines += [
        "",
        "## The similarity metric, and what its threshold awaits",
        "",
        "**`%s`** is %s." % (metric["name"], metric["is"]),
        "",
        "- **Computed from:** %s" % metric["computed_from"],
        "- **Why this quantity:** %s" % metric["why_this_quantity"],
        "- **Threshold-free:** %s" % metric["threshold_free"],
        "- **Two-sided:** %s" % metric["two_sided"],
        "- **Exact duplicates:** %s"
        % metric["exact_duplicates_need_no_threshold"],
        "",
        "The threshold is **%s** and carries **no value**." %
        threshold["state"],
        "",
    ]
    lines += table(
        ["Awaits record", "Awaits field", "Awaits statistic"],
        [["`%s`" % threshold["awaits_record"], threshold["awaits_field"],
          threshold["awaits_statistic"]]])
    lines += [
        "",
        "**The relationship.** %s" % sentence(threshold["relationship"]),
        "",
        "**Why analytic and not fitted.** %s"
        % sentence(threshold["why_this_relationship_and_not_a_fitted_one"]),
        "",
        "**Evidence used to establish it.** %s"
        % sentence(threshold["evidence_used_to_establish_it"]),
        "",
        "**No value because.** %s" % sentence(threshold["no_value_because"]),
        "",
        "**Blocks.** %s" % sentence(threshold["blocks"]),
        "",
        "## Freezing a set",
        "",
    ]
    # Labels are written out rather than derived from the key, because
    # `capitalize()` turned `cap_6_...` into "Cap 6" and made the one sentence
    # three other artifacts say must not be lost un-greppable for `CAP-6`.
    for key, label in (
            ("what_freezing_is", "What freezing is"),
            ("refuses_a_provisional_scenario",
             "Refuses a provisional scenario"),
            ("held_out_requested_by_name", "The held-out set, by name"),
            ("cap_6_is_not_complete_on_this_story",
             "CAP-6 is not complete on this story"),
            ("additionally_blocked_by", "Additionally blocked by"),
            ("cap_6_may_be_claimed_when", "CAP-6 may be claimed when")):
        lines += ["- **%s:** %s" % (label, registered["freeze"][key])]
    conditions = registered["freeze"]["cap_6_completion_conditions"]
    met = sum(1 for c in conditions if c["met"])
    lines += [
        "",
        "### CAP-6's completion conditions",
        "",
        "**%d of %d met. CAP-6 is INCOMPLETE.** Each condition names what it "
        "awaits, who owns it, and how its resolution becomes observable -- "
        "so that closing one is a change someone can verify rather than "
        "assert." % (met, len(conditions)),
        "",
    ]
    lines += table(
        ["Condition", "Met", "State", "Awaits", "Owned by",
         "Observable when fixed"],
        [[c["condition"], cell(c["met"]), "`%s`" % c["state"], c["awaits"],
          c["owned_by"], c["observable_when_fixed"]]
         for c in conditions])
    lines += ["", "Why each is open:", ""]
    for condition in conditions:
        lines += ["- **%s** — %s" % (condition["condition"],
                                     condition["because"])]
    lines += [
        "",
        "## The axis table, read from the registered vocabulary",
        "",
        "Minimum guard bands: `%s`. A pair is admitted when its separation is "
        "MORE than this, so the first admissible pair of a day axis is unit "
        "`i` and unit `i+%s`."
        % (registered["minimum_guard_bands"],
           registered["minimum_guard_bands"] + 1),
        "",
    ]
    lines += table(
        ["Trace", "Axis", "Temporal disjointness", "Both halves?",
         "Units", "Needed", "Why"],
        [[row["trace_key"], "`%s`" % row["axis"],
          row["temporal_disjointness"],
          cell(row["could_supply_both_halves"].get("answer")),
          cell(row["could_supply_both_halves"].get("units_available")),
          cell(row["could_supply_both_halves"].get("units_needed")),
          row["could_supply_both_halves"].get("because", "—")]
         for row in registered["axis_table_read_from_the_vocabulary"]])
    sub = registered["tuning_sub_range"]
    lines += [
        "",
        "## The tuning sub-range, ratified",
        "",
        "`%s`, axis `%s`, units %s..%s (%s units). %s"
        % (sub["trace_key"], sub["axis_form"], sub["first_unit"],
           sub["last_unit"], sub["unit_count"], sub["ratified_here"]),
        "",
        "Barred from the held-out set, permanently: `%s`. Read from the "
        "committed fit records, never re-derived."
        % ", ".join(str(u) for u in
                    registered["barred_from_the_held_out_set"]),
        "",
        "## Refusals",
        "",
    ]
    lines += table(
        ["Key", "What it means"],
        [["`%s`" % key, body]
         for key, body in sorted(registered["refusal_keys"].items())])
    lines += ["", "## What this tool does not write", "",
              sentence(registered["writes_no_scenario_file"]) + ".", ""]
    return "\n".join(lines) + "\n"


# ---------------------------------------------------------------------------
# CLI
# ---------------------------------------------------------------------------

def main(argv=None):
    parser = argparse.ArgumentParser(
        description="Declare CAP-6's leakage rules, assign and freeze.")
    parser.add_argument("--fits", default=FITS_DIR)
    parser.add_argument("--artifact", default=ARTIFACT)
    parser.add_argument("--document", default=DOCUMENT)
    parser.add_argument("--corpus", default=CORPUS_ROOT)
    parser.add_argument("--check", action="store_true",
                        help="rebuild and compare instead of writing")
    parser.add_argument("--assign", action="store_true",
                        help="run every leakage rule over the corpus as it "
                             "stands and report, without freezing anything")
    parser.add_argument("--freeze", metavar="SET",
                        help="freeze one set; refuses a provisional scenario")
    parser.add_argument("--held-out", action="store_true",
                        help="name the held-out set explicitly. It is "
                             "unreachable without this")
    args = parser.parse_args(argv)

    if args.assign and args.freeze:
        # Without this the assign path ran and returned, and the freeze the
        # caller asked for was silently skipped.
        print("REFUSED: --assign and --freeze are two commands. --assign "
              "reports without freezing and --freeze freezes one set; "
              "running both in one invocation would report one and skip the "
              "other", file=sys.stderr)
        return 1

    # Every exception type the imported modules raise, plus a malformed JSON
    # file: a traceback where every other tool in this component prints
    # `REFUSED: ...` and exits 1 is a different contract for the same failure.
    # TypeError/ValueError/AttributeError/KeyError are here because a
    # malformed scenario file reaches arithmetic and indexing before any
    # declared check can see it -- a list where an object belongs used to
    # print an AttributeError traceback where this comment promises `REFUSED`.
    refusals = (Refusal, extract.Refusal, scenario_schema.Refusal,
                json.JSONDecodeError, OSError, TypeError, ValueError,
                AttributeError, KeyError)
    try:
        vocabulary = scenario_schema.load_vocabulary()
        fit_records = load_fit_records(args.fits)
        registered = register(build(vocabulary, fit_records))
    except refusals as refusal:
        print("REFUSED: %s" % refusal, file=sys.stderr)
        return 1

    errors = check_no_similarity_threshold(registered)
    if errors:
        for error in errors:
            print("REFUSED: %s" % error, file=sys.stderr)
        return 1

    if args.assign:
        # The rules exist to be run, not only declared. A checker reachable
        # from no command line is a value computed and never published --
        # this component's own third pitfall -- so `--assign` is the path
        # that applies them to whatever corpus is on disk.
        named = (HELD_OUT,) if args.held_out else ()
        try:
            require_corpus_root(args.corpus)
            by_set = {name: load_corpus(name, corpus_root=args.corpus)
                      for name in SET_NAMES
                      if name != HELD_OUT or HELD_OUT in named}
            report = assign(by_set, vocabulary, fit_records,
                            named_explicitly=named)
        except refusals as refusal:
            print("REFUSED: %s" % refusal, file=sys.stderr)
            return 1
        print(json.dumps(report, indent=1, ensure_ascii=False,
                         sort_keys=True))
        if not any(by_set.values()):
            print("REFUSED: every set the command could read is empty, so "
                  "no rule was applied to anything. An empty corpus is never "
                  "an empty success", file=sys.stderr)
            return 1
        return 0

    if args.freeze:
        named = (HELD_OUT,) if args.held_out else ()
        try:
            check_set_name(args.freeze, named_explicitly=named)
            scenarios = load_corpus(args.freeze, corpus_root=args.corpus)
            result = freeze(args.freeze, scenarios, named_explicitly=named,
                            corpus_root=args.corpus)
        except refusals as refusal:
            print("REFUSED: %s" % refusal, file=sys.stderr)
            return 1
        print("froze %s" % result)
        return 0

    text = json.dumps(registered, indent=1, ensure_ascii=False,
                      sort_keys=True) + "\n"
    document = render(registered)

    if args.check:
        ok = True
        for path, built in ((args.artifact, text), (args.document, document)):
            if not os.path.exists(path):
                print("MISSING: %s" % path, file=sys.stderr)
                ok = False
                continue
            with open(path, encoding="utf-8") as handle:
                existing = handle.read()
            if existing != built:
                print("STALE: %s does not match what the tool builds; re-run "
                      "without --check" % path, file=sys.stderr)
                ok = False
        if ok:
            print("registered %s"
                  % registered["registration"]["content_sha256"])
        return 0 if ok else 1

    with open(args.artifact, "w", encoding="utf-8") as handle:
        handle.write(text)
    with open(args.document, "w", encoding="utf-8") as handle:
        handle.write(document)
    print("   wrote %s" % args.artifact)
    print("   wrote %s" % args.document)
    print("registered %s" % registered["registration"]["content_sha256"])
    return 0


if __name__ == "__main__":
    sys.exit(main())
