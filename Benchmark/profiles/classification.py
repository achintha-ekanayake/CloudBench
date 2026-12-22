#!/usr/bin/env python3
"""Declare the numeric boundary that assigns a window to each of the ten families.

One declaration, one artifact, one content hash, and the refusals that enforce
it -- the fifth registered declaration this component carries, after the
vocabulary, the criteria, the scenario schema and the split.

**Why this tool exists.** `vocabulary.py` declares what each family is *scored
on* and refuses to carry a threshold. The admission story declared the seven
ADMISSION thresholds and its frozen scope excluded classifying a real window.
So no family boundary existed anywhere, every one of the census's measured
windows reports `family: undecidable`, and the admission layer -- which the
spec requires to be per family -- had nothing to dispatch on. The census
published WHICH boundary is missing for WHICH reason, in
`family_boundary_taxonomy`; this tool reads that taxonomy rather than
restating it, and fills in the one part the taxonomy says reduces to no
record at all.

**Boundaries are CLAUSE SETS, not single numbers.** The census already splits
`burst` into a duration clause (a delay percentile) and a magnitude clause (no
record at all); one number per family cannot express that. Clause sets also
make the two-sidedness `vocabulary.json` declares in `degenerate_when`
representable: each side is a clause, and a family with one side unresolved is
honestly undecidable rather than partly admitted. **A family resolves only
when every clause of it resolves.**

**This story resolves NO boundary, and that is the measured result.** Seven
families' clauses await the capacity ladder or the actuation-delay
distribution; two are the vocabulary's own declared gaps; and the two
sub-clauses that reduce to neither record are fitted here by a derived rule
and *neither is adopted*:

  * `periodic`'s strength clause is REFUSED at both widths by the
    extreme-index guard -- the largest gap in the tuning sub-range's
    autocorrelation distribution sits between the single lowest value and the
    other thirteen at `1s` and at `60s` alike, so the cut would separate one
    outlier and call 13 of 14 windows periodic.
  * `burst`'s magnitude clause COMPUTES a cut at both widths and is held
    provisional on the leave-one-out evidence published beside it. At `1s` the
    largest gap is only slightly larger than the next and a single deletion
    moves the boundary by more than half; at `60s` the value is robust under
    every deletion but its EXISTENCE rests on exactly two of fourteen windows.

A computed cut that is not adopted is stated as such. Neither clause is forced
to a threshold and the sub-range is NOT widened to rescue one: widening would
read held-out units, which the split's statistic-disjointness rule refuses.

**What this tool does not do.** It declares and classifies. It does not re-run
the extraction census, rewrite a candidate record, move an existing content
hash, declare an admission criterion, cut a window, emit a scenario or rank
anything. The census keeps reporting `undecidable` until the emission story
re-emits it.

Like `vocabulary.py`, `criteria.py`, `scenario_schema.py`, `compile.py` and
`split.py` -- and unlike `characterize.py`, `extract.py` and `generate.py`'s
`--fit` -- this tool runs inside `make verify`: it reads committed artifacts
and never the 31 GB audit path.

Stdlib only.
"""

import argparse
import hashlib
import json
import os
import re
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

import criteria as criteria_module               # noqa: E402
import generate                                  # noqa: E402
import vocabulary as vocabulary_module           # noqa: E402

HERE = os.path.dirname(os.path.abspath(__file__))
RECORDS_DIR = os.path.join(HERE, "characterization")
EXTRACTION_DIR = os.path.join(HERE, "extraction")
VOCABULARY = os.path.join(HERE, "vocabulary.json")
ARTIFACT = os.path.join(HERE, "classification.json")
DOCUMENT = os.path.join(HERE, "CLASSIFICATION.md")

SCHEMA_VERSION = 1

# The two records every unfitted clause waits on. The delay record is IMPORTED
# from `criteria.py`, which owns its wording; the ladder is named with the
# same string `criteria.py` uses for it and `test_classification.py` holds the
# two together by reading that file, so a rename cannot leave this tool
# naming a record the criteria artifact does not.
DELAY_RECORD = criteria_module.DELAY_RECORD["record"]
LADDER_RECORD = "the per-pod capacity ladder (AD-29 step 4)"

# `criteria.threshold` takes a record, a FIELD of it and a STATISTIC over that
# field, and publishes all three. Passing the statistic as both made every
# `awaits_field` a duplicate of its own `awaits_statistic` -- two keys saying
# one thing, so a reader could not tell what quantity is awaited from how it
# would be summarised. The field is a property of the record, so it is
# declared once per record here rather than per clause; the wording follows
# `criteria.py`'s own (`criteria.py:572`) for the ladder.
RECORD_FIELDS = {
    LADDER_RECORD: "required replica count at a given demand level",
    DELAY_RECORD: "the measured actuation delay, per scaling condition",
}


def plural(count, singular, many):
    """`many` unless there is exactly one of it.

    The published stability sentences are read by people, and "1 move it" or
    "rests on the 2 window(s) above it" reads as a template that nobody
    finished. The counts themselves are derived, so the agreement may as well
    be too.
    """
    return singular if count == 1 else many


class Refusal(Exception):
    """An exit with a message and a KEY.

    The key is what the suite's matrix names, so a test grades WHICH refusal
    fired rather than merely that something did -- the construction
    `extract.Refusal`, `scenario_schema.Refusal` and `split.Refusal` all use,
    restated here for the same reason theirs are: this tool stays
    independently runnable.
    """

    def __init__(self, key, message):
        super().__init__("%s: %s" % (key, message))
        self.key = key
        self.message = message


REFUSAL_KEYS = {
    "field_resolves_in_no_committed_record":
        "a clause declares a field path that resolves in no committed "
        "characterization record. Refusing an UNKNOWN path is not a check "
        "that the DECLARED ones are known -- two stories in this epic "
        "shipped a path that resolved nowhere -- so every declared path is "
        "resolved at build time and the build fails if one does not",
    "clause_reads_a_field_the_vocabulary_does_not_declare":
        "a clause reads a dotted path that `vocabulary.json` declares for no "
        "family, as neither a `field` nor a `supporting_fields` entry. The "
        "vocabulary is the only declaration of what a family is scored on, "
        "and a boundary over a path it does not declare is a second, "
        "undeclared vocabulary",
    "clause_is_not_fitted_at_this_bucket_width":
        "a fitted clause was asked for at a bucket width the declared tuning "
        "sub-range carries no window at, or fewer than two of them. A cut is "
        "a property of a distribution and the sub-range has none at that "
        "width; the widths it does carry are named in the message",
    "fitted_outside_the_declared_tuning_sub_range":
        "a fit was asked for over an axis unit, or a trace, outside the "
        "declared tuning-only sub-range. Refused BEFORE any value is read, "
        "because reading a held-out unit is the leakage the split refuses "
        "and a value already read cannot be unread",
    "a_declared_bound_the_records_contradict":
        "a statistic's declared lower or upper bound is contradicted by a "
        "value in a committed measured window, or resolves against no "
        "measured value at all. A bound is published as a property of the "
        "statistic and a later tool picks a gap scale from it, so it is "
        "resolved against every value every window carries at that path -- "
        "not against whatever a reducer selects out of them",
    "a_boundary_carries_an_unsourced_number":
        "the artifact carries a bare number under a path it does not exempt. "
        "A boundary is read from a committed record or derived from one by "
        "the declared cut rule; a number typed in is the invented figure "
        "this component refuses",
    "a_family_no_clause_of_which_can_bite":
        "a family declares no clause that can be compared against a window -- "
        "every one of them is enforced upstream, or it declares none at all. "
        "A family like that matches every window it is shown, so `classify` "
        "refuses the declaration rather than naming it for each window",
    "a_window_matches_more_than_one_family":
        "one window satisfies every clause of two or more families. The "
        "families are reported together and the match is never silently "
        "tie-broken: a tie-break here would encode a precedence this "
        "declaration does not have",
    "the_statistics_scale_is_not_declared":
        "a clause was fitted on a statistic whose scale this tool does not "
        "declare. Whether a gap is measured relatively or absolutely follows "
        "from the statistic's own scale, and reading it from a registry is "
        "what keeps that from becoming a per-case choice",
    "a_cut_over_fewer_than_two_values_is_not_a_cut":
        "the derived cut was asked for over fewer than two values, so the "
        "distribution has no gap at all. Not a declined fit -- there is "
        "nothing to decline",
    "a_declined_fit_has_no_stability_result":
        "a leave-one-out check was asked for over a cut the guards declined. "
        "There is no boundary to delete an observation from. Its own key, "
        "because the no-gap case above says in as many words that it is not "
        "this one, and a shared key would have made the artifact's refusal "
        "table describe a condition it is not raised for",
    "the_clause_is_not_a_fitted_clause":
        "a distribution or a cut was asked for over a clause whose resolution "
        "is not `fitted`. A clause awaiting a record has no distribution and "
        "drawing one for it would be fitting a boundary the record is "
        "supposed to supply",
    "the_clause_declaration_is_inconsistent":
        "the clause sets themselves do not hold together: a family declares "
        "only one of the two roles, the family list disagrees with "
        "`vocabulary.py`'s, a clause names an undeclared resolution, or a "
        "group the committed census names for a family is answered by no "
        "clause of it. A declaration that does not hold together is refused "
        "before anything is written, because every later reader takes it as "
        "the declaration",
    "a_relative_gap_needs_a_positive_lower_value":
        "a relative gap was asked for across a value at or below zero, where "
        "the ratio is undefined or infinite. A ratio statistic is bounded "
        "below by construction, so a non-positive value is a malformed "
        "record rather than a small one",
    "edited_after_registration":
        "the artifact's stated content hash does not match a hash recomputed "
        "over its own body, so it was edited after it was registered. "
        "Regenerate it; never hand-edit it",
}


# ---------------------------------------------------------------------------
# Decision B: the derived cut, and the two guards
#
# The cut is DERIVED, never chosen: the boundary is the smallest value above
# the distribution's largest gap. What makes it a rule rather than a choice is
# that the gap's SCALE is read from the statistic rather than picked per case,
# and that the two cases where a largest gap is not a population boundary are
# refused rather than broken.
# ---------------------------------------------------------------------------

FIT_GUARDS = {
    "tie_between_two_largest_gaps":
        "two gaps are exactly the largest, so the rule names two boundaries. "
        "Refused rather than broken: a tie-break would be the chosen number "
        "the derived rule exists to avoid. This component already refuses to "
        "tie-break elsewhere and this guard restates that constraint rather "
        "than introducing one",
    "break_at_an_extreme_index":
        "the largest gap sits between the single lowest value and all the "
        "rest, or between the single highest and all the rest. Refused "
        "because it separates an OUTLIER rather than a population, and a "
        "boundary that admits all but one window, or only one, "
        "discriminates nothing. This guard restates the two-sidedness "
        "constraint this component already holds: a boundary with one side "
        "effectively absent is the one-sided rule the criteria declaration "
        "refuses",
}

ADOPTION_RULE = (
    "adopting a cut the rule resolves is a RECORDED DECISION and is "
    "deliberately not automated. An automatic rule -- adopt when the margin "
    "over the next-largest gap exceeds some figure, or when no more than some "
    "number of deletions move the boundary -- would be a chosen threshold on "
    "the stability figures, which is exactly the invented number this "
    "component refuses, one level up. So this tool computes the cut, computes "
    "the stability result, publishes both, and adopts nothing: `adopted` is "
    "false on every path here by construction, and the artifact says why "
    "rather than leaving a reader to infer it from a value that never "
    "changes. The decision for both of the clauses below was taken on the "
    "evidence published beside them and is recorded in this story's spec as "
    "decision D. Whoever revisits one revisits that decision, against these "
    "figures, and records the new one the same way"
)

CUT_RULE = {
    "rule": "the boundary is the smallest value strictly above the "
            "distribution's largest gap. Which side of it satisfies the "
            "clause is the CLAUSE's to declare, not this rule's: a clause "
            "declares `>=` or `<=` and the published support count is "
            "counted on that side. Stating `at or above` here was wrong for "
            "any `<=` clause, in the headline sentence a reader quotes",
    "scale_rule": "the gap is measured RELATIVELY for a ratio statistic, "
                  "which is unbounded above, and ABSOLUTELY for a bounded "
                  "one. Which applies is read from the statistic's own "
                  "declared scale below rather than picked per case, so the "
                  "rule is the same rule wherever it is applied",
    "guards": FIT_GUARDS,
    "provenance_of_the_guards":
        "recorded because it affects how much they can be trusted. The two "
        "guards were NOT specified in advance. They were introduced during "
        "planning, after the bare largest-gap rule had been run against the "
        "tuning sub-range and seen to put `periodic`'s cut between one "
        "outlier and the other thirteen. They are therefore a data-dependent "
        "addition -- researcher degrees of freedom -- and the honest "
        "statement is that the rule was adjusted in response to the data it "
        "was about to be applied to. Two things bound the damage and neither "
        "removes it: the data examined was TUNING-ONLY, the sub-range "
        "permanently barred from the held-out set, so no held-out or "
        "selection evidence informed them; and each guard restates a "
        "constraint this component already held independently -- "
        "two-sidedness, and refusing to tie-break -- rather than introducing "
        "a new criterion chosen to produce a wanted answer. A reader "
        "comparing boundaries across stories should know the guards post-date "
        "the first look at the distribution",
    "adoption_rule": ADOPTION_RULE,
    "stability_rule": "a cut the rule resolves is published with a "
                      "leave-one-out result beside it: how far the largest "
                      "gap stands above the next, how many single-window "
                      "deletions reproduce the boundary, which move it and "
                      "by how much, and which leave the fit refused. A "
                      "boundary nothing has stress-tested is a number with a "
                      "source but no standing, so the stability result is "
                      "part of the declaration rather than a note about it",
}

# The scale of every statistic a clause may be fitted on, keyed by the
# vocabulary's own field path. A statistic absent from this registry cannot be
# fitted: the gap scale would have to be chosen for it.
STATISTIC_SCALES = {
    "series.{width}.peak_shape.peak_over_p99": {
        "kind": "ratio_unbounded_above",
        "gap_measured": "relatively",
        "bounds": "at least one by construction -- the peak is a member of "
                  "the series the percentile is drawn from -- and unbounded "
                  "above",
        "lower_bound": 1,
        "upper_bound": None,
        "why": "a ratio has no top, so an absolute gap between two large "
               "values and the same absolute gap between two small ones are "
               "not comparable quantities. The ratio of consecutive values "
               "is the gap on this statistic's own scale",
    },
    "series.{width}.periodicity.lags": {
        "kind": "bounded_correlation",
        "gap_measured": "absolutely",
        "bounds": "an autocorrelation, within [-1, 1] by construction, with "
                  "the strongest tested lag taken as the window's strength. "
                  "The bound is NOT the unit interval and this declaration "
                  "said so wrongly until it was resolved against the records. "
                  "A negative autocorrelation is a measurement -- demand that "
                  "alternates about its own mean at the lag asked about -- "
                  "not a floor artifact; how many of the census's tested lags "
                  "are negative is counted in `negative_tested_lags` below "
                  "rather than written into this sentence, because the census "
                  "is re-emitted by a later story and a typed figure would "
                  "drift. "
                  "`check_declared_bounds_resolve` now resolves every "
                  "declared bound against every committed measured window, so "
                  "a bound the records contradict fails the build rather than "
                  "shipping as a property of a statistic",
        "lower_bound": -1,
        "upper_bound": 1,
        "why": "the statistic is bounded at both ends, so an absolute "
               "difference is the same quantity everywhere on it. A relative "
               "gap on a bounded statistic is dominated by whichever pair "
               "sits nearest the bottom, which is a property of the scale "
               "and not of the distribution",
    },
}


# The closed registry of how a clause reads its statistic out of a measured
# block. A clause names a reducer; there is no default and no fallback.
def _reduce_value(found):
    return found if isinstance(found, (int, float)) \
        and not isinstance(found, bool) else None


def _reduce_strongest_tested_autocorrelation(found):
    """The strongest autocorrelation among the lags the window could test.

    A lag the series cannot carry is recorded `tested: false` with its reason,
    never as absent and never as zero -- so a window that could test no named
    lag reduces to None and is undecidable for this clause rather than
    scoring the bottom of the scale.
    """
    if not isinstance(found, list):
        return None
    tested = [row["autocorrelation"] for row in found
              if isinstance(row, dict) and row.get("tested")
              and isinstance(row.get("autocorrelation"), (int, float))
              and not isinstance(row.get("autocorrelation"), bool)]
    return max(tested) if tested else None


REDUCERS = {
    "value": {
        "reads": "the field's own value",
        "function": _reduce_value,
    },
    "strongest_tested_autocorrelation": {
        "reads": "the largest `autocorrelation` among the `lags` rows the "
                 "window reports `tested: true` for. A lag the series cannot "
                 "carry is a recorded refusal, not a zero",
        "function": _reduce_strongest_tested_autocorrelation,
    },
}


def _bound_candidates(found, reducers):
    """Every number a declared bound must hold for, at one window and path.

    A bound is a property of the STATISTIC, so it has to hold for each value
    the window carries at that path -- not merely for whatever each reducer
    selects out of them. For a scalar the two are the same; for the lag list
    they are not, and that difference is what let a tested autocorrelation
    below the lower bound pass while the window's `max` sat inside it.
    """
    values = []
    if isinstance(found, list):
        for row in found:
            if isinstance(row, dict) and row.get("tested") \
                    and isinstance(row.get("autocorrelation"), (int, float)) \
                    and not isinstance(row.get("autocorrelation"), bool):
                values.append(row["autocorrelation"])
    for reducer in reducers:
        value = reducer(found)
        if isinstance(value, (int, float)) and not isinstance(value, bool) \
                and value not in values:
            values.append(value)
    return values


def negative_tested_lags(extraction):
    """How many committed tested autocorrelations are below zero.

    DERIVED, because it is the evidence the correlation bound rests on and it
    was typed into a prose string for three published figures. The census is
    re-emitted by a later story, so a typed figure drifts and nothing here
    could see it -- `check_no_unsourced_numbers` walks numeric JSON values
    and never numbers inside strings.
    """
    read_as = measured_path("series.{width}.periodicity.lags")
    tested, negative, lowest = 0, 0, None
    for trace_key in sorted(extraction):
        for candidate in extraction[trace_key]["candidates"]:
            if candidate.get("measured") is None:
                continue
            for value in _bound_candidates(
                    dig_measured(candidate["measured"], read_as), []):
                tested += 1
                if value < 0:
                    negative += 1
                    lowest = value if lowest is None else min(lowest, value)
    return {
        "tested": tested,
        "negative": negative,
        "lowest": lowest,
        "counted_from": "every `tested: true` lag of every measured window "
                        "the census committed, walked here rather than "
                        "quoted, so the figures cannot drift when the census "
                        "is re-emitted",
    }


def check_declared_bounds_resolve(extraction):
    """Every declared bound, resolved against every committed measured window.

    A bound is a published property of a statistic, and a reader -- or a later
    tool choosing a gap scale -- takes it as true. Declaring one and never
    resolving it is the same hole the epic's pitfall list records for field
    paths: this declaration said an autocorrelation lies in the unit interval
    while the census's own tested lags include negatives. Resolving it is
    cheap and it is the only thing that makes the bound a measurement rather
    than an assumption.
    """
    errors = []
    for path, scale in sorted(STATISTIC_SCALES.items()):
        # EVERY fitted clause on this path, not the last one the loop saw: a
        # second clause reading one path left the first unresolved. A clause
        # declaring no reducer is refused rather than indexed, because
        # `REDUCERS[None]` is a KeyError with no key.
        reducers = []
        for clause in CLAUSES:
            if clause["reads"] != path or clause["resolution"] != "fitted":
                continue
            if clause["reducer"] not in REDUCERS:
                errors.append(
                    "%s.%s is fitted on %s and declares reducer %r, which is "
                    "not in the closed registry"
                    % (clause["family"], clause["clause"], path,
                       clause["reducer"]))
                continue
            reducers.append(REDUCERS[clause["reducer"]]["function"])
        if not reducers:
            errors.append(
                "%s declares a scale and no fitted clause reads it, so the "
                "bound is resolved against nothing" % path)
            continue
        read_as = measured_path(path)
        low, high, seen = scale.get("lower_bound"), scale.get("upper_bound"), 0
        for trace_key in sorted(extraction):
            for candidate in extraction[trace_key]["candidates"]:
                if candidate.get("measured") is None:
                    continue
                found = dig_measured(candidate["measured"], read_as)
                # EVERY value the window carries at this path, not only what
                # the reducer selects. `strongest_tested_autocorrelation` is
                # a `max`, so resolving the bound against its output checked
                # the single largest tested lag per window and a value below
                # the lower bound anywhere else passed clean. Today every
                # window tests exactly one of its three declared lags, which
                # is the only reason the 101 negatives were visible at all.
                values = _bound_candidates(found, reducers)
                for value in values:
                    seen += 1
                    if low is not None and value < low:
                        errors.append(
                            "%s declares a lower bound of %r and %s unit %s "
                            "at %s measures %r. A bound the committed "
                            "records contradict is not a property of the "
                            "statistic"
                            % (path, low, trace_key,
                               candidate["axis_unit"]["index"],
                               candidate["width"], value))
                    if high is not None and value > high:
                        errors.append(
                            "%s declares an upper bound of %r and %s unit %s "
                            "at %s measures %r"
                            % (path, high, trace_key,
                               candidate["axis_unit"]["index"],
                               candidate["width"], value))
        if not seen:
            errors.append(
                "%s's bound was resolved against no measured value at all, so "
                "it is declared and unchecked" % path)
    return errors


def dig_measured(measured, path):
    """`criteria.dig`, named here so the bound check reads like the fit."""
    return criteria_module.dig(measured, path)


def gaps_of(values, scale_kind):
    """Consecutive gaps over a sorted distribution, on the statistic's scale."""
    if len(values) < 2:
        raise Refusal("a_cut_over_fewer_than_two_values_is_not_a_cut",
                      "a distribution of %d value(s) has no gap to cut at"
                      % len(values))
    relative = scale_kind == "ratio_unbounded_above"
    out = []
    for index in range(len(values) - 1):
        low, high = values[index], values[index + 1]
        if relative:
            if low <= 0:
                raise Refusal(
                    "a_relative_gap_needs_a_positive_lower_value",
                    "the value at sorted index %d is %r, and a relative gap "
                    "across it is undefined. This statistic is bounded below "
                    "by construction, so the record is malformed rather than "
                    "small" % (index, low))
            out.append(high / low)
        else:
            out.append(high - low)
    return out


def derived_cut(rows, scale_kind, admits_when=">="):
    """Decision B's cut over `[(value, label), ...]`, or a declined fit.

    Returns the whole reckoning either way -- the largest gap, where it sits,
    how far it stands above the next -- because a declined fit is a result to
    publish and not an absence.
    """
    ordered = sorted(rows, key=lambda row: row[0])
    values = [value for value, _label in ordered]
    gaps = gaps_of(values, scale_kind)
    largest = max(gaps)
    winners = [index for index, gap in enumerate(gaps) if gap == largest]
    others = [gap for index, gap in enumerate(gaps) if index != winners[0]]
    next_largest = max(others) if others else None
    out = {
        "gap_measured": STATISTIC_SCALES_BY_KIND[scale_kind],
        "largest_gap": largest,
        "at_index": winners[0],
        "next_largest_gap": next_largest,
        # `is None` and not falsiness: a next-largest gap of exactly zero is
        # reachable -- two equal values, which a bounded statistic invites --
        # and it means the largest gap stands unboundedly above the next, not
        # that there is no next.
        "margin_over_the_next_largest": (
            None if next_largest is None
            else ("unbounded" if next_largest == 0
                  else largest / next_largest)),
        # Published on the declined branch too: the side a clause admits on
        # is the clause's declaration, whether or not a cut was drawn, and a
        # key present on one branch only cannot be asserted uniformly.
        "admits_when": admits_when,
        "fitted": False,
        "declined": None,
    }
    if len(winners) > 1:
        out["declined"] = {
            "guard": "tie_between_two_largest_gaps",
            "why": "gaps at sorted indices %s are all exactly %r, so the rule "
                   "names %d boundaries rather than one"
                   % (", ".join(str(w) for w in winners), largest,
                      len(winners)),
        }
        out["at_index"] = None
        return out
    if winners[0] == 0 or winners[0] == len(gaps) - 1:
        side = "lowest" if winners[0] == 0 else "highest"
        out["declined"] = {
            "guard": "break_at_an_extreme_index",
            "why": "the largest gap sits between the single %s value and the "
                   "other %d, so the cut would separate one outlier rather "
                   "than a population and would place %d of %d windows on one "
                   "side of it"
                   % (side, len(values) - 1, len(values) - 1, len(values)),
        }
        return out
    boundary = values[winners[0] + 1]
    out["fitted"] = True
    out["boundary"] = boundary
    # The clause's OWN relation, never a hardcoded `>=`. Both fitted clauses
    # are floors today, so every published count would be right either way --
    # which is exactly why this was worth passing through: the first `<=`
    # clause to be fitted would otherwise publish an inverted support count
    # inside the very sentence used to withhold or grant adoption.
    out["admits_when"] = admits_when
    out["admits"] = sum(1 for value in values
                        if RELATIONS[admits_when](value, boundary))
    return out


# Named here so the cut's own report says which scale it used without
# restating the registry's wording.
STATISTIC_SCALES_BY_KIND = {
    "ratio_unbounded_above": "relatively",
    "bounded_correlation": "absolutely",
}


def leave_one_out(rows, scale_kind, admits_when=">="):
    """Delete each observation in turn and recompute the cut.

    Published beside any cut the rule resolves. What it reports is not
    `stable`/`unstable` -- a verdict here would be a second chosen threshold --
    but the three things a reader needs: how many deletions reproduce the
    boundary, which move it and by how much, and which leave the fit refused.
    """
    base = derived_cut(rows, scale_kind, admits_when=admits_when)
    if not base["fitted"]:
        raise Refusal(
            "a_declined_fit_has_no_stability_result",
            "a leave-one-out check was asked for over a declined fit (%s). "
            "There is no boundary to delete an observation from"
            % base["declined"]["guard"])
    reproduce, moved, refused = 0, [], []
    for dropped in range(len(rows)):
        remaining = [row for index, row in enumerate(rows) if index != dropped]
        label = rows[dropped][1]
        try:
            result = derived_cut(remaining, scale_kind,
                                 admits_when=admits_when)
        except Refusal as refusal:
            refused.append({"dropped": label, "guard": refusal.key})
            continue
        if not result["fitted"]:
            refused.append({"dropped": label,
                            "guard": result["declined"]["guard"]})
        elif result["boundary"] == base["boundary"]:
            reproduce += 1
        else:
            # ONE change block, always the same shape, so the exemption
            # that covers its number is never "an exemption covering
            # nothing". Two alternative keys put the absolute branch's number
            # at a path no exemption could name without being inert on every
            # other run, which made that branch unpublishable.
            delta = result["boundary"] - base["boundary"]
            if base["boundary"] > 0:
                change = {"kind": "relative",
                          "value": delta / base["boundary"],
                          "why_this_kind":
                              "the base boundary is positive, so the move is "
                              "reported as a fraction of it"}
            else:
                # Reachable on a bounded statistic: `bounded_correlation`'s
                # lower bound is -1 and 101 committed tested lags are
                # negative. Dividing by a NEGATIVE base inverts the sign of
                # the reported change, so a rise reads as a fall; dividing by
                # zero raises outright. Neither is reported as a ratio.
                change = {"kind": "absolute", "value": delta,
                          "why_this_kind":
                              "a change relative to a base boundary of %r is "
                              "%s, so the absolute move is reported instead. "
                              "On a bounded statistic a measured zero or "
                              "negative value is a measurement, not a missing "
                              "one"
                              % (base["boundary"],
                                 "undefined" if base["boundary"] == 0
                                 else "sign-inverting")}
            moved.append({"dropped": label, "boundary": result["boundary"],
                          "change": change})
    return {
        "deletions": len(rows),
        "reproduce_the_boundary": reproduce,
        "move_the_boundary": moved,
        "leave_the_fit_refused": refused,
        "windows_on_the_admitting_side": base["admits"],
        "which_side_that_is": admits_when,
        "what_this_measures": "whether the boundary is a property of the "
                              "distribution or of a few observations in it. A "
                              "cut whose existence rests on the observations "
                              "on its ADMITTING side -- whichever side the "
                              "clause declares, reported beside the count as "
                              "`which_side_that_is` -- has a source but not "
                              "standing",
    }


# ---------------------------------------------------------------------------
# The clause declaration
#
# One entry per clause. `role` is what the clause is for: a FLOOR on the
# family's own defining behaviour, so the window really is an instance of it,
# or an EXCLUSION of the degenerate case `vocabulary.json` declares for it.
# Two-sidedness is structural: `check_two_sided` refuses a family that
# declares only one of the two, which is the predecessor failure the criteria
# declaration already records -- a rule naming only the flat-and-idle end
# drives the corpus into the faster-than-provisionable end.
#
# `reads` is a dotted path the VOCABULARY declares, as some family's `field`
# or `supporting_fields` entry. It is checked against the vocabulary at build
# time, so a boundary can never be drawn over a path the vocabulary does not
# know; and it is resolved against the committed characterization records, so
# a declared path that resolves nowhere fails the build rather than defaulting.
# ---------------------------------------------------------------------------

FLOOR = "floor_on_the_behaviour"
EXCLUDES = "excludes_the_degenerate_case"

# A clause whose behaviour no declared field carries and no record supplies.
UNEXPRESSIBLE = "unexpressible_from_the_committed_fields"

CLAUSES = [
    # --- static -----------------------------------------------------------
    {
        "family": "static", "clause": "hold_length", "role": FLOOR,
        "reads": "series.{width}.runs_above.above_p50.longest_run_buckets",
        "reducer": "value", "admits_when": ">=",
        "resolution": "awaits_record", "record": DELAY_RECORD,
        "statistic": "the hold-length percentile for the scale-up condition",
        "why": "how long a run at one level must be to count as HELD is a "
               "length measured against the actuation delay: a level held for "
               "less than the delay was never held as far as any consumer of "
               "this demand could tell",
    },
    {
        "family": "static", "clause": "level_does_not_move", "role": EXCLUDES,
        "reads": "series.{width}.relative_change.p50",
        "reducer": "value", "admits_when": "<=",
        "resolution": "awaits_record", "record": LADDER_RECORD,
        "statistic": "the demand span of one replica band",
        "why": "this family is scored on the REQUIRED REPLICA COUNT not "
               "moving, and whether bucket-to-bucket movement crosses a band "
               "edge is a property of the ladder. Without it the clause would "
               "be a bound on demand movement wearing a replica-count name",
    },
    {
        "family": "static", "clause": "holds_a_real_level", "role": FLOOR,
        "reads": "series.{width}.zero_bucket_fraction",
        "reducer": "value", "admits_when": "<=",
        "resolution": "awaits_record", "record": LADDER_RECORD,
        "statistic": "the demand at which the first replica is required",
        "why": "a floor on the behaviour, read off the declared degenerate "
               "case from the other side: a stretch of zero demand holds "
               "still perfectly and tests nothing about holding a LEVEL, so "
               "this family needs a level to hold and not only an absence of "
               "change -- which is what `two_sided_because` says in as many "
               "words. The floor is on the LEVEL and the comparison is "
               "therefore a ceiling on the window's zero-bucket fraction; "
               "what separates a held level from an empty window is whether "
               "the demand requires a replica at all, which only the ladder "
               "says",
    },
    # --- step-up ----------------------------------------------------------
    {
        "family": "step-up", "clause": "transition_moves_the_count",
        "role": FLOOR,
        "reads": "series.{width}.signed_change.rise_p99",
        "reducer": "value", "admits_when": ">=",
        "resolution": "awaits_record", "record": LADDER_RECORD,
        "statistic": "the demand span of one replica band",
        "why": "a step that does not change the required replica count is a "
               "static window with a bump in it. How big a relative change "
               "has to be to cross a band edge is the ladder's to say",
    },
    {
        "family": "step-up", "clause": "transition_is_followable",
        "role": EXCLUDES,
        "reads": "series.{width}.signed_change.rise_p99",
        "reducer": "value", "admits_when": "<=",
        "resolution": "awaits_record", "record": DELAY_RECORD,
        "statistic": "the scale-up actuation-delay percentile",
        "why": "the declared degenerate case: a transition faster than "
               "provisioning can follow measures the provisioning delay "
               "rather than responsiveness to a step",
    },
    {
        "family": "step-up", "clause": "levels_are_held", "role": FLOOR,
        "reads": "series.{width}.runs_above.above_p50.longest_run_buckets",
        "reducer": "value", "admits_when": ">=",
        "resolution": "awaits_record", "record": DELAY_RECORD,
        "statistic": "the settle-time percentile for the scale-up condition",
        "why": "the second half of the declared degenerate case: a level not "
               "held long enough either side of the transition never lets the "
               "response settle, so the window measures the transient and not "
               "the step",
    },
    {
        "family": "step-up", "clause": "the_transition_is_upward",
        "role": FLOOR,
        "reads": "series.{width}.signed_change.transitions_upward",
        "reducer": "value", "admits_when": ">=",
        "resolution": "resolved_by_measurement",
        "boundary": 1,
        "boundary_source": "not a fitted threshold and not a record: a "
                           "family declared as a single UPWARD transition "
                           "requires at least one upward transition, which "
                           "is a reading of the declaration rather than a "
                           "measured cut. One is the smallest count that "
                           "makes the declaration true and no distribution "
                           "was consulted to choose it",
        "why": "RESOLVED 2026-12-23 by Story 9.15, which measured the sign. "
               "Until then nothing in the committed fields carried the "
               "direction of a transition, so this clause read `None` and "
               "`step-up`'s clause set was a strict SUBSET of `step-down`'s "
               "-- the same paths with the same relations, minus "
               "`step-down`'s `landing_above_idle`. Every window satisfying "
               "`step-down` would also have satisfied `step-up` and "
               "`classify` would have refused "
               "`a_window_matches_more_than_one_family` for it, which reads "
               "as a tool defect rather than as the missing measurement it "
               "was. The two families now read opposite halves of the same "
               "transition distribution -- `rise_*` against `fall_*` -- and "
               "are separable on measured evidence",
    },
    # --- step-down --------------------------------------------------------
    {
        "family": "step-down", "clause": "transition_moves_the_count",
        "role": FLOOR,
        "reads": "series.{width}.signed_change.fall_p99",
        "reducer": "value", "admits_when": ">=",
        "resolution": "awaits_record", "record": LADDER_RECORD,
        "statistic": "the demand span of one replica band",
        "why": "read the same way as `step-up` and declared separately, "
               "because the vocabulary records that recovery is not the "
               "mirror of response and the two are reported apart",
    },
    {
        "family": "step-down", "clause": "transition_is_followable",
        "role": EXCLUDES,
        "reads": "series.{width}.signed_change.fall_p99",
        "reducer": "value", "admits_when": "<=",
        "resolution": "awaits_record", "record": DELAY_RECORD,
        "statistic": "the scale-DOWN actuation-delay percentile, which the "
                     "delay record states separately from scale-up",
        "why": "the delay record is per condition and scale-down is its own "
               "condition. A clause that reused the scale-up percentile here "
               "would be asserting the two are equal",
    },
    {
        "family": "step-down", "clause": "levels_are_held", "role": FLOOR,
        "reads": "series.{width}.runs_above.above_p50.longest_run_buckets",
        "reducer": "value", "admits_when": ">=",
        "resolution": "awaits_record", "record": DELAY_RECORD,
        "statistic": "the settle-time percentile for the scale-down condition",
        "why": "the same hold length as `step-up`, read on the scale-down "
               "side, which the delay record states separately",
    },
    {
        "family": "step-down", "clause": "landing_above_idle", "role": EXCLUDES,
        "reads": "series.{width}.minimum",
        "reducer": "value", "admits_when": ">=",
        "resolution": "awaits_record", "record": LADDER_RECORD,
        "statistic": "the demand at which the first replica is required",
        "why": "the declared degenerate case: a step down that lands at zero "
               "is an idle-to-active window in reverse rather than a recovery "
               "to a lower LEVEL. Where 'lands at zero' stops and 'lands "
               "lower' starts is the ladder's first band edge",
    },
    {
        "family": "step-down", "clause": "the_transition_is_downward",
        "role": FLOOR,
        "reads": "series.{width}.signed_change.transitions_downward",
        "reducer": "value", "admits_when": ">=",
        "resolution": "resolved_by_measurement",
        "boundary": 1,
        "boundary_source": "a reading of the declaration, as `step-up`'s "
                           "mirror: a family declared as a single DOWNWARD "
                           "transition requires at least one. No "
                           "distribution was consulted",
        "why": "RESOLVED 2026-12-23 by Story 9.15. The stated reason for "
               "reporting the two step families separately was always that "
               "`recovery is not the mirror of response`; before the sign "
               "was measured the component could not honour it, because "
               "both families named the same unsigned field. They now read "
               "opposite halves of the transition distribution, and on "
               "`worldcup98` at 60 s those halves differ -- rise_p99 "
               "0.552182 against fall_p99 0.355217, where the unsigned p99 "
               "was a single 0.462217 lying between them. The separation is "
               "measured, not assumed",
    },
    {
        "family": "ramp", "clause": "movement_is_sustained_in_one_direction",
        "role": FLOOR,
        "reads": "series.{width}.signed_change."
                 "longest_directional_run_transitions",
        "reducer": "value", "admits_when": ">=",
        "resolution": "awaits_record", "record": DELAY_RECORD,
        "statistic": "the actuation-delay percentile, in buckets",
        "why": "EXPRESSIBLE as of 2026-12-23 (Story 9.15) and still awaiting "
               "a record, which are two different gaps and the artifact now "
               "distinguishes them. The behaviour is a RUN of same-signed "
               "transitions and the declaration does not say which "
               "direction, so the field is the direction-agnostic run: the "
               "longer of the two sides, never their sum, because a rise of "
               "three followed by a fall of three is two runs of three and "
               "summing them would assert sustained movement straight "
               "through a reversal. How long a run has to be to be a ramp "
               "rather than a step is the delay record's to say: a run no "
               "consumer could have followed is a step wearing a ramp's "
               "name, which is this family's own declared degenerate case",
    },
    {
        "family": "ramp", "clause": "slope_moves_the_count",
        "role": EXCLUDES,
        "reads": "series.{width}.relative_change.p50",
        "reducer": "value", "admits_when": ">=",
        "resolution": "awaits_record", "record": LADDER_RECORD,
        "statistic": "the demand span of one replica band",
        "why": "the declared degenerate case at the low end: a ramp so "
               "gradual that the required replica count never changes is a "
               "static window with a slope, and only the ladder can tell the "
               "two apart",
    },
    {
        "family": "ramp", "clause": "slope_is_followable", "role": EXCLUDES,
        "reads": "series.{width}.relative_change.p90",
        "reducer": "value", "admits_when": "<=",
        "resolution": "awaits_record", "record": DELAY_RECORD,
        "statistic": "the scale-up actuation-delay percentile, as a rate the "
                     "climb is measured against",
        "why": "the declared degenerate case at the high end: a ramp steep "
               "enough that provisioning cannot keep up is a step wearing a "
               "ramp's name",
    },
    # --- burst ------------------------------------------------------------
    {
        "family": "burst", "clause": "magnitude", "role": FLOOR,
        "reads": "series.{width}.peak_shape.peak_over_p99",
        "reducer": "value", "admits_when": ">=",
        "resolution": "fitted",
        "taxonomy_clause": "magnitude",
        "statistic": "the measured distribution of `peak_over_p99` over the "
                     "declared tuning sub-range",
        "why": "how far above the window's own p99 a peak must sit to be a "
               "burst rather than a busy period reduces to NEITHER record. "
               "`peak_over_p99` is measured for every window in the census "
               "and nothing says where on that distribution the line falls, "
               "so it is fitted by the derived cut above or it carries no "
               "value at all",
    },
    {
        "family": "burst", "clause": "duration_floor", "role": FLOOR,
        "reads": "series.{width}.peak_shape.buckets_above_p99",
        "reducer": "value", "admits_when": ">=",
        "resolution": "awaits_record", "record": DELAY_RECORD,
        "taxonomy_clause": "duration",
        "statistic": "the scale-up actuation-delay percentile",
        "why": "the declared degenerate case at the low end: an excursion of "
               "one bucket is a SAMPLE rather than a burst and cannot be "
               "followed at any provisioning speed. How many buckets make it "
               "reachable is a delay percentile",
    },
    {
        "family": "burst", "clause": "duration_ceiling", "role": EXCLUDES,
        "reads": "series.{width}.peak_shape.buckets_above_p99",
        "reducer": "value", "admits_when": "<=",
        "resolution": "awaits_record", "record": DELAY_RECORD,
        "taxonomy_clause": "duration",
        "statistic": "the settle-time percentile for the scale-up condition",
        "why": "the declared degenerate case at the high end: an excursion "
               "long enough to be the window's new level is a `step-up`. The "
               "two ends are one taxonomy clause and two boundaries, which is "
               "why both are declared rather than one",
    },
    # --- periodic ---------------------------------------------------------
    {
        "family": "periodic", "clause": "strength", "role": FLOOR,
        "reads": "series.{width}.periodicity.lags",
        "reducer": "strongest_tested_autocorrelation", "admits_when": ">=",
        "resolution": "fitted",
        "statistic": "the measured distribution of the strongest tested "
                     "autocorrelation over the declared tuning sub-range",
        "why": "how strong an autocorrelation at a named calendar lag makes a "
               "window periodic reduces to NEITHER record. Autocorrelation is "
               "bounded by construction and measured at every lag the window "
               "can carry, and no calibration record implies a strength "
               "boundary, so it is fitted by the derived cut above or it "
               "carries no value at all",
    },
    {
        "family": "periodic", "clause": "period_is_followable", "role": EXCLUDES,
        "reads": "series.{width}.periodicity.strongest_named_period_seconds",
        "reducer": "value", "admits_when": ">=",
        "resolution": "awaits_record", "record": DELAY_RECORD,
        "statistic": "the scale-up actuation-delay percentile",
        "why": "the declared degenerate case: a period shorter than "
               "provisioning can follow makes the window a fluctuation case, "
               "which is another family's question",
    },
    {
        "family": "periodic", "clause": "enough_whole_periods", "role": FLOOR,
        "reads": "series.{width}.periodicity.periods_tested_seconds",
        "reducer": "value", "admits_when": "declared elsewhere",
        "resolution": "enforced_elsewhere",
        "where_enforced": "the characterization's own testing convention: a "
                          "named calendar lag is tested only where it fits in "
                          "HALF the series, so a window covering fewer than "
                          "two whole periods reports that lag `tested: false` "
                          "with its reason and carries no autocorrelation to "
                          "compare at all. The second half of the declared "
                          "degenerate case therefore needs no boundary here: "
                          "a window that covers too few whole periods for the "
                          "repetition to be exploitable has nothing for the "
                          "strength clause to read",
        "why": "declared rather than omitted, because a reader checking this "
               "family against its `degenerate_when` sentence would otherwise "
               "find one of its two halves missing and could not tell an "
               "enforcement elsewhere from an oversight",
    },
    # --- fluctuation ------------------------------------------------------
    {
        "family": "fluctuation", "clause": "movement_moves_the_count",
        "role": FLOOR,
        "reads": "series.{width}.relative_change.p90",
        "reducer": "value", "admits_when": ">=",
        "resolution": "awaits_record", "record": LADDER_RECORD,
        "statistic": "the demand span of one replica band",
        "why": "a floor on the behaviour, read off the declared degenerate "
               "case from the other side: movement small enough that the "
               "required replica count never moves makes the family "
               "indistinguishable from `static`, so this family needs "
               "movement that actually moves the count. The role and the "
               "sentence are deliberately aligned -- `check_two_sided` is "
               "structural, and a clause tagged as a floor whose reason calls "
               "it an exclusion would let the check pass on a label",
    },
    {
        "family": "fluctuation", "clause": "crossings_are_not_thrash",
        "role": EXCLUDES,
        "reads": "series.{width}.runs_above.above_p50.longest_run_buckets",
        "reducer": "value", "admits_when": ">=",
        "resolution": "awaits_record", "record": DELAY_RECORD,
        "statistic": "the percentile below which a segment is untrackable",
        "why": "the declared degenerate case at the high end: movement that "
               "crosses a band edge repeatedly makes the window a thrash test "
               "rather than a resistance test. How short a segment must be to "
               "be untrackable is the delay percentile this family is defined "
               "against",
    },
    {
        "family": "fluctuation", "clause": "range_stays_narrow", "role": EXCLUDES,
        "reads": "series.{width}.peak_to_mean",
        "reducer": "value", "admits_when": "<=",
        "resolution": "awaits_record", "record": LADDER_RECORD,
        "statistic": "the demand span of one replica band",
        "why": "this family is movement that goes nowhere, so the window's "
               "overall range must stay narrow while its body moves. Narrow "
               "is measured in replica bands, which is the ladder again and "
               "not a bound on the ratio itself",
    },
    # --- idle-to-active ---------------------------------------------------
    {
        "family": "idle-to-active", "clause": "quiet_length", "role": FLOOR,
        "reads": "series.{width}.idle_runs.longest_run_buckets",
        "reducer": "value", "admits_when": ">=",
        "resolution": "awaits_record", "record": DELAY_RECORD,
        "statistic": "the scale-up actuation-delay percentile, measured from "
                     "a scaled-to-zero or minimum-replica start",
        "why": "how long the quiet stretch must be for the return to demand "
               "to be the question is a delay percentile. A quiet stretch "
               "shorter than the delay is a gap in traffic, not an idle "
               "period a consumer could have scaled into",
    },
    {
        "family": "idle-to-active", "clause": "active_requires_more",
        "role": FLOOR,
        "reads": "series.{width}.peak_to_mean",
        "reducer": "value", "admits_when": ">=",
        "resolution": "awaits_record", "record": LADDER_RECORD,
        "statistic": "the demand span of one replica band",
        "why": "the return to demand has to require MORE replicas than the "
               "quiet stretch did, or the window is quiet throughout. Turning "
               "a demand ratio into a replica count is the ladder's job and "
               "nothing else's",
    },
    {
        "family": "idle-to-active", "clause": "the_quiet_is_not_the_whole_window",
        "role": EXCLUDES,
        "reads": "series.{width}.zero_bucket_fraction",
        "reducer": "value", "admits_when": "<=",
        "resolution": "awaits_record", "record": LADDER_RECORD,
        "statistic": "the demand at which the first replica is required, "
                     "which is what makes the remainder of the window ACTIVE "
                     "rather than merely non-empty",
        "why": "the degenerate end this family would otherwise have none of: "
               "a window that is quiet throughout has a return to demand "
               "nowhere in it, and the quiet stretch is then the whole "
               "subject rather than its first half. This clause exists "
               "because the family's only other exclusion is enforced "
               "upstream and therefore cannot bite on any window that reaches "
               "classification -- a two-sidedness check satisfied by such a "
               "clause is satisfied by a label",
    },
    {
        "family": "idle-to-active", "clause": "quiet_is_measured_not_unobserved",
        "role": EXCLUDES,
        "reads": "series.{width}.zero_bucket_fraction",
        "reducer": "value", "admits_when": "declared elsewhere",
        "resolution": "enforced_elsewhere",
        "where_enforced": "the extraction's validity layer, which refuses a "
                          "window spanning a coverage gap "
                          "(`window_spans_a_coverage_gap`) before any value of "
                          "it is read. A covered bucket recording no demand "
                          "is measured zero demand and a gap is absence of "
                          "measurement; the component's 'a missing "
                          "observation is never an observed zero' convention "
                          "is what keeps the two apart, and it is enforced "
                          "upstream of any boundary rather than by one",
        "why": "the declared degenerate case for this family is a quiet "
               "stretch that is unobserved rather than measured. It is the "
               "one degenerate case in the ten that is NOT a boundary: it is "
               "a question about whether the window is a well-formed "
               "measurement at all, which the validity layer already answers. "
               "Declared here so the family's two sides are both accounted "
               "for and neither is silently dropped",
    },
    # --- saturation -------------------------------------------------------
    {
        "family": "saturation", "clause": "demand_reaches_the_ceiling",
        "role": FLOOR,
        "reads": None, "reducer": None, "admits_when": ">=",
        "resolution": "declared_gap",
        "why": "the vocabulary declares this family a gap and names no field: "
               "the ceiling is a measured capacity figure, the records carry "
               "demand rather than demand against capacity, and no field in "
               "them can express 'above the ceiling'. A window cannot be "
               "scored for this family from the records alone",
    },
    {
        "family": "saturation", "clause": "demand_leaves_the_ceiling",
        "role": EXCLUDES,
        "reads": None, "reducer": None, "admits_when": "<=",
        "resolution": "declared_gap",
        "why": "the other side of the same gap, declared because the "
               "vocabulary states it: a saturation window that never reaches "
               "the ceiling tests nothing and one that never leaves it tests "
               "only the ceiling. Both bounds are needed and neither can be "
               "written down before the ladder exists",
    },
    # --- mixed-real -------------------------------------------------------
    {
        "family": "mixed-real", "clause": "more_than_one_behaviour",
        "role": FLOOR,
        "reads": None, "reducer": None, "admits_when": ">=",
        "resolution": "declared_gap",
        "why": "the vocabulary declares this family a gap and names no field: "
               "composition is a property of a SEQUENCE of segments and no "
               "segment labelling exists. The records describe each series as "
               "a whole, so no single field can say 'these behaviours, in "
               "this order'",
    },
    {
        "family": "mixed-real", "clause": "segments_are_connected",
        "role": EXCLUDES,
        "reads": None, "reducer": None, "admits_when": "<=",
        "resolution": "declared_gap",
        "why": "the other side of the same gap: a composition of unrelated "
               "segments with no transition between them is several scenarios "
               "in one file rather than a production-like one. Scored only on "
               "how many behaviours appear, the family rewards stitching",
    },
]

RESOLUTIONS = {
    "resolved_by_measurement":
        "the clause reads a field that resolves in every committed record "
        "and its boundary follows from the family's own DECLARATION rather "
        "than from a record or a fitted cut. Added 2026-12-23 with the two "
        "direction clauses: `a single upward transition` requires at least "
        "one upward transition, which is a reading of the declaration and "
        "not a measured threshold -- no distribution was consulted to "
        "choose it, which is why it is not `fitted`. A clause here is "
        "RESOLVED: it contributes no open dependency to any downstream "
        "story, and a family all of whose clauses resolve stops being "
        "UNDECIDABLE",
    # `unexpressible_from_the_committed_fields` was declared here until
    # 2026-12-23 and is REMOVED, not retained as an unused word: Story 9.15
    # measured the sign and no clause carries that resolution any more. The
    # machinery stays -- the UNEXPRESSIBLE constant, and
    # `check_every_gap_has_an_owner` in both directions -- so the kind
    # re-arms the moment a clause needs it, and the suite injects a stand-in
    # to keep both guards graded while nothing live uses them. Declaring a
    # resolution kind nothing uses is how this artifact would come to
    # describe states it cannot reach.
    "awaits_record": "the boundary follows from a calibration record that "
                     "does not exist. The clause names the record, the field "
                     "and the statistic and carries NO value. It resolves by "
                     "itself on the day the record lands",
    "fitted": "the boundary reduces to no record at all and is fitted to a "
              "measured distribution by the declared cut rule, over the "
              "declared tuning-only sub-range. A fit the guards decline, or "
              "one the stability result does not support, carries no value "
              "either",
    "declared_gap": "`vocabulary.json` declares this family a gap and names "
                    "no field, so there is no statistic to draw a boundary "
                    "over. Nothing here narrows it",
    "enforced_elsewhere": "the declared degenerate case is not a boundary: it "
                          "is already refused upstream, by the validity layer "
                          "or by a measurement convention. The clause names "
                          "where, and counts as resolved because no window "
                          "reaching classification can be in it",
}

# ---------------------------------------------------------------------------
# Who owns each thing that is missing
# ---------------------------------------------------------------------------
#
# Declaring that a clause awaits something is not the same as saying who owes
# it. Eight families await a calibration record and three await a statistic
# nobody measures; without this registry a reader of CLASSIFICATION.md knows
# only that the boundary is open, and the downstream stories (9.14's emission,
# 9.10's replay, 9.11's discriminability, 9.12's freeze) each inherit an open
# dependency with no addressee. Every entry names a story, says what arriving
# looks like from here, and is CHECKED against the clauses: a clause awaiting
# something this registry does not place refuses the build.

AWAITED_RECORD_OWNERS = {
    LADDER_RECORD: {
        "owner_story": "Story 10.8 of spec-calibration-records",
        "owner_capability": "CAL-8",
        "ad_29_step": "step 4",
        "owner_is_not_this_epic":
            "Epic 9 CONSUMES this record and may never measure one. "
            "spec-load-profiles' own scope exclusions forbid it",
        "becomes_observable_here_as":
            "every clause reading a replica-band or first-replica quantity "
            "resolves, and the families whose remaining clauses are all "
            "resolved change state from UNDECIDABLE to RESOLVED without an "
            "edit to this tool",
        "and_moves_more_than_this":
            "a ladder shifts band edges, hence required replica counts, "
            "occupancy, run lengths and trackability -- Story 9.14's pool is "
            "expected to MOVE rather than merely materialise, so the census "
            "re-run decision C deferred is reopened by its arrival, not by a "
            "later reading of this artifact",
    },
    DELAY_RECORD: {
        "owner_story": "Story 10.9 of spec-calibration-records",
        "owner_capability": "CAL-9",
        "ad_29_step": "step 6",
        "owner_is_not_this_epic":
            "same exclusion as the ladder: this epic consumes delay "
            "percentiles and measures none",
        "becomes_observable_here_as":
            "every clause reading a delay, settle-time or hold-length "
            "percentile resolves, including `periodic`'s degenerate case, "
            "which is a period shorter than provisioning can follow",
        "inherited_attribution_was_corrected_upstream_2026_12_23":
            "the record STRING above is imported verbatim from "
            "`criteria.DELAY_RECORD` and named `AD-29 step 7, the timebase` "
            "until 2026-12-23 -- step 7's record, not this one. SPEC.md "
            "fixes CAL-9, the per-condition delay distribution, at step 6 "
            "(Story 10.9) and CAL-10, the timebase, at step 7 (Story 10.10), "
            "so a reader chasing the string was sent to the wrong story. "
            "Story 9.13 published the correct step beside the wrong string "
            "rather than forking the wording, and asserted that the string "
            "still carried `step 7` so this note would be flagged stale the "
            "day it was fixed. Story 9.15 fixed it upstream, in the same "
            "pass as the other hash-moving corrections, and this note "
            "records the history rather than an open defect"
    },
}

# The three clauses that await no record at all, because the statistic their
# behaviour needs is measured nowhere. These are not waiting on Epic 10; they
# are waiting on a characterization field that does not exist.
# CLOSED 2026-12-23 by Story 9.15, and closed BY THE BUILD rather than by
# anyone remembering to come back. `check_every_gap_has_an_owner` refuses an
# owner entry for a gap no clause declares unexpressible, so the moment the
# three direction clauses started reading `signed_change` the build refused
# until this entry was deleted. That direction of the check was written when
# the entry was added, for exactly this: a registry that keeps describing
# work nobody owes is worse than no registry.
#
# What closed it: `characterize.py` now measures `signed_change` beside
# `|relative change|`, under identical exclusion rules, and the vocabulary
# declares the `rise_*`, `fall_*` and directional-run fields. `step-up` and
# `step-down` read opposite halves of one transition distribution and are no
# longer the same clause set. `ramp`'s run is expressible and still awaits
# the delay record -- an `awaits_record` gap, which is a different kind of
# gap and is placed with Story 10.9 above.
UNEXPRESSIBLE_OWNERS = {}


def check_every_gap_has_an_owner(clauses):
    """Every awaited record is placed, and every unexpressible clause owned.

    The epic's own recorded pitfall, one level up: a declared path that
    resolves in no record shipped twice because each tool refused UNKNOWN
    paths while nothing asserted the DECLARED ones were known. The same hole
    exists for ownership -- a clause can name a record nobody owes.
    """
    errors = []
    owned = set()
    for row in UNEXPRESSIBLE_OWNERS.values():
        owned.update(row["clauses"])
    awaited = {clause["record"] for clause in clauses
               if clause["resolution"] == "awaits_record"}
    for clause in clauses:
        name = "%s.%s" % (clause["family"], clause["clause"])
        if clause["resolution"] == "awaits_record":
            if clause["record"] not in AWAITED_RECORD_OWNERS:
                errors.append(
                    "%s awaits %r and no entry in AWAITED_RECORD_OWNERS "
                    "places it. A clause that names a record nobody owes is "
                    "an open dependency with no addressee"
                    % (name, clause["record"]))
            if clause["record"] not in RECORD_FIELDS:
                # Without this the build died with a bare `KeyError` naming
                # only the record string -- no refusal key, no clause -- at
                # `criteria.threshold(field=RECORD_FIELDS[...])`.
                errors.append(
                    "%s awaits %r and RECORD_FIELDS declares no field of it. "
                    "`criteria.threshold` publishes a record, a FIELD of it "
                    "and a statistic over that field, so a record with no "
                    "declared field cannot go through the threshold model"
                    % (name, clause["record"]))
        if clause["resolution"] == UNEXPRESSIBLE and name not in owned:
            errors.append(
                "%s is declared unexpressible and no entry in "
                "UNEXPRESSIBLE_OWNERS owns it" % name)
    # The reverse direction for BOTH registries, which is what the artifact
    # and the README claim. Only the unexpressible half had it.
    for record in sorted(set(AWAITED_RECORD_OWNERS) - awaited):
        errors.append(
            "AWAITED_RECORD_OWNERS places %r and no clause awaits it. An "
            "owner for a record nobody needs is how published ownership "
            "comes to describe work nobody owes" % record)
    for record in sorted(set(RECORD_FIELDS) - awaited):
        errors.append(
            "RECORD_FIELDS declares a field of %r and no clause awaits that "
            "record" % record)
    for need, row in UNEXPRESSIBLE_OWNERS.items():
        declared = {"%s.%s" % (c["family"], c["clause"]) for c in clauses
                    if c["resolution"] == UNEXPRESSIBLE}
        stale = sorted(set(row["clauses"]) - declared)
        if stale:
            errors.append(
                "UNEXPRESSIBLE_OWNERS[%r] claims %s, which no clause declares "
                "unexpressible. An owner for a gap that closed is how a "
                "ledger comes to describe work nobody owes"
                % (need, ", ".join(stale)))
    return errors


# The partition of RESOLUTIONS, asserted at import rather than merely
# written down: both tuples were read by no code and no test, so a resolution
# added to RESOLUTIONS and to neither tuple went unnoticed.
RESOLVING_RESOLUTIONS = ("enforced_elsewhere",)
PROVISIONAL_RESOLUTIONS = ("awaits_record", "fitted", "declared_gap",
                           UNEXPRESSIBLE)

# The resolutions that can ever yield a boundary a window is compared against.
# `enforced_elsewhere` cannot, because it is refused upstream of any window
# that reaches classification; `declared_gap` and `unexpressible_...` cannot,
# because neither names a field to read. The distinction is load-bearing
# twice: a family whose side rests only on a non-biting clause is two-sided by
# label and not in substance, and a family with NO biting clause would match
# every window `classify` is given.
BOUNDARY_BEARING_RESOLUTIONS = ("awaits_record", "fitted")


def two_sidedness_of(family_name, clauses, vocabulary_field):
    """Whether each side of this family rests on a clause that can ever bite.

    `check_two_sided` refuses a family that declares no clause of a role at
    all. This reports the weaker failure it cannot refuse: a role whose only
    clauses are gaps or upstream enforcements is two-sided by LABEL, because
    no window will ever be judged by that side. It is reported rather than
    refused because for `ramp` it is TRUE of the records -- the family is
    scored on sustained movement in one direction and no declared field
    carries direction -- so refusing it would be refusing to describe the
    component as it is.
    """
    out = {}
    for role in (FLOOR, EXCLUDES):
        biting = [clause["clause"] for clause in clauses
                  if clause["role"] == role
                  and clause["resolution"] in BOUNDARY_BEARING_RESOLUTIONS]
        out[role] = {
            "clauses_that_can_bite": biting,
            "rests_on_a_clause_that_can_bite": bool(biting),
        }
    weak = [role for role in (FLOOR, EXCLUDES)
            if not out[role]["rests_on_a_clause_that_can_bite"]]
    # PER ROLE, so the sentence is about the side it sits under and the
    # document can render one row per weak side. One shared sentence had to
    # name the weak roles itself, which produced "the `a` and `b` side rests"
    # -- plural subject, singular verb -- and claimed "the clause set says
    # which half is missing" on the path where BOTH halves are.
    for role in weak:
        out[role]["limitation"] = (
            "this family declares the %s role and no clause of it can ever be "
            "compared against a window: every one is a declared gap, a "
            "behaviour the committed fields cannot express, or a case already "
            "refused upstream. The role is therefore satisfied in the "
            "declaration and NOT in substance%s%s"
            % (role,
               " -- and so is the other role, so the family is two-sided by "
               "label alone" if len(weak) == 2 else
               ", while the other role does rest on a clause that can bite",
               ". This is a true statement about the records rather than a "
               "gap in the tooling: `vocabulary.json` names no field for this "
               "family at all"
               if vocabulary_field is None else
               ". The clause naming what would have to be measured is in the "
               "set above"))
    out["both_roles_are_label_only"] = len(weak) == 2
    out["roles_that_cannot_bite"] = weak
    return out


def check_two_sided(clauses):
    """Every family declares both a floor and an exclusion.

    Structural rather than editorial, for the reason the criteria declaration
    already records: a rule naming only the flat-and-idle end drives the
    corpus into the faster-than-provisionable end, which is the predecessor
    failure this component exists not to repeat. The two declared GAPS are
    held to it too -- `vocabulary.json` states both of their sides, so a
    one-sided gap would be dropping half of what it declares.
    """
    errors = []
    by_family = {}
    for clause in clauses:
        by_family.setdefault(clause["family"], []).append(clause)
    for family, rows in sorted(by_family.items()):
        roles = {row["role"] for row in rows}
        for required in (FLOOR, EXCLUDES):
            if required not in roles:
                errors.append(
                    "family %r declares no clause with role %r. Every "
                    "boundary here is two-sided: a family with a floor and no "
                    "exclusion admits its own degenerate case, and one with "
                    "an exclusion and no floor admits anything quiet enough"
                    % (family, required))
    return errors


# ---------------------------------------------------------------------------
# Reading the committed artifacts
# ---------------------------------------------------------------------------

def load_vocabulary(path=None):
    path = path or VOCABULARY
    if not os.path.exists(path):
        raise Refusal("field_resolves_in_no_committed_record",
                      "%s is not committed. It is the only declaration of the "
                      "ten families and of every field path a clause may "
                      "read" % os.path.relpath(path, HERE))
    with open(path, encoding="utf-8") as handle:
        return json.load(handle)


def load_extraction_records(directory=None):
    """The committed candidate records, by trace key."""
    directory = directory or EXTRACTION_DIR
    if not os.path.isdir(directory):
        raise Refusal("field_resolves_in_no_committed_record",
                      "%s does not exist; the committed candidate records are "
                      "the only measured windows this tool reads"
                      % os.path.relpath(directory, HERE))
    out = {}
    for name in sorted(os.listdir(directory)):
        if not name.endswith(".json"):
            continue
        with open(os.path.join(directory, name), encoding="utf-8") as handle:
            record = json.load(handle)
        if record["trace_key"] in out:
            raise Refusal(
                "field_resolves_in_no_committed_record",
                "two committed candidate records carry trace key %r (%s is "
                "the second). Collapsing them would silently drop a trace's "
                "windows from every count this artifact publishes"
                % (record["trace_key"], name))
        out[record["trace_key"]] = record
    if not out:
        raise Refusal("field_resolves_in_no_committed_record",
                      "%s holds no candidate records"
                      % os.path.relpath(directory, HERE))
    return out


def declared_paths(vocabulary):
    """Every dotted path `vocabulary.json` declares, and which family declares it."""
    out = {}
    for family in vocabulary["family_vocabulary"]["families"]:
        if family.get("field"):
            out.setdefault(family["field"], []).append(
                "%s.field" % family["name"])
        for row in family.get("supporting_fields") or []:
            out.setdefault(row["field"], []).append(
                "%s.supporting_fields" % family["name"])
    return out


def resolve_declared_path(path, records):
    """Where a declared path resolves in the committed characterization records.

    Refusing an UNKNOWN path is not a check that the DECLARED ones are known.
    This resolves each declared path and refuses when it resolves nowhere,
    which is the check the epic's pitfall list says two stories shipped
    without.
    """
    found = []
    for trace_key in sorted(records):
        record = records[trace_key]
        for width in criteria_module.widths(record):
            value = criteria_module.dig(record, path.replace("{width}", width))
            if criteria_module.usable(value):
                found.append({"trace_key": trace_key,
                              "resolved_as": path.replace("{width}", width)})
    if not found:
        raise Refusal(
            "field_resolves_in_no_committed_record",
            "the declared path %r resolves in none of the %d committed "
            "characterization records (%s). A clause over a path that "
            "resolves nowhere measures nothing"
            % (path, len(records), ", ".join(sorted(records))))
    return found


def measured_path(path):
    """A vocabulary path, as it reads inside one window's `measured` block.

    A candidate record's `measured` block IS one width's series, so the
    `series.{width}.` prefix the vocabulary carries is not part of the path
    there. Derived rather than declared twice.
    """
    prefix = "series.{width}."
    if not path.startswith(prefix):
        raise Refusal(
            "clause_reads_a_field_the_vocabulary_does_not_declare",
            "the declared path %r does not begin with %r, so it cannot be "
            "read out of a window's measured block" % (path, prefix))
    return path[len(prefix):]


def width_of(measured):
    """The window's own bucket width, read from its measured content.

    Derived rather than accepted as an argument: a width passed in is a claim
    about the window from outside it, and this tool classifies a window from
    nothing but what was measured of it.
    """
    seconds = measured.get("bucket_seconds")
    if not isinstance(seconds, int) or isinstance(seconds, bool) \
            or seconds <= 0:
        raise Refusal(
            "field_resolves_in_no_committed_record",
            "the measured block carries bucket_seconds=%r, so the window "
            "cannot say what width it was cut at and no declared path can be "
            "resolved against it" % (seconds,))
    return "%ds" % seconds


# ---------------------------------------------------------------------------
# The fit, confined to the declared tuning-only sub-range
# ---------------------------------------------------------------------------

def check_in_sub_range(trace_key, units):
    """Refuse a trace or a unit outside the sub-range BEFORE any value is read.

    The order matters and is the whole point: reading a held-out unit is the
    leakage the split refuses, and a value already read cannot be unread.
    """
    sub_range = generate.TUNING_SUB_RANGE
    if trace_key != sub_range["trace_key"]:
        raise Refusal(
            "fitted_outside_the_declared_tuning_sub_range",
            "a fit was asked for over %r and the declared tuning sub-range is "
            "%r, axis %r, units %d..%d. No value of another trace is read"
            % (trace_key, sub_range["trace_key"], sub_range["axis_form"],
               sub_range["first_unit"], sub_range["last_unit"]))
    outside = sorted(set(units) - set(sub_range["units"]))
    if outside:
        raise Refusal(
            "fitted_outside_the_declared_tuning_sub_range",
            "units %s are outside the declared tuning sub-range %d..%d of "
            "%r's %r axis. Those units are barred from fitting and refused "
            "before any value of them is read"
            % (", ".join(str(u) for u in outside), sub_range["first_unit"],
               sub_range["last_unit"], sub_range["trace_key"],
               sub_range["axis_form"]))


def sub_range_windows(extraction, width, units=None):
    """The sub-range's measured windows at one width, as `[(unit, measured)]`.

    Sorted by axis unit so the distribution a cut is drawn over is a function
    of the records and not of directory order.
    """
    sub_range = generate.TUNING_SUB_RANGE
    trace_key = sub_range["trace_key"]
    requested = sorted(units) if units is not None \
        else list(sub_range["units"])
    check_in_sub_range(trace_key, requested)
    record = extraction.get(trace_key)
    if record is None:
        raise Refusal(
            "field_resolves_in_no_committed_record",
            "no committed candidate record for %r, so the declared tuning "
            "sub-range carries no measured window at all" % trace_key)
    wanted = set(requested)
    rows = [(candidate["axis_unit"]["index"], candidate["measured"])
            for candidate in record["candidates"]
            if candidate.get("measured") is not None
            and candidate.get("width") == width
            and candidate["axis_unit"]["index"] in wanted]
    # One window per (axis unit, width), as the census cuts them. A repeated
    # pair inflates the distribution a cut is drawn over and makes the
    # withheld cut look MORE stable than it was measured to be -- the
    # cross-file `trace_key` guard catches nothing here, because both
    # candidates live in one record.
    units = [unit for unit, _ in rows]
    repeated = sorted({u for u in units if units.count(u) > 1})
    if repeated:
        raise Refusal(
            "field_resolves_in_no_committed_record",
            "%r carries more than one measured window at %s for axis unit%s "
            "%s. The distribution a cut is drawn over would count it twice, "
            "which makes the cut look more stable than it was measured to be"
            % (trace_key, width, "" if len(repeated) == 1 else "s",
               ", ".join(str(u) for u in repeated)))
    return sorted(rows, key=lambda row: row[0])


def sub_range_widths(extraction, units=None):
    """Every width the sub-range carries at least two measured windows at.

    Goes through `check_in_sub_range` for the same reason `sub_range_windows`
    does, and this is not belt and braces: `fit_clause` calls THIS function
    first, so a guard only on the other reader would let a held-out unit reach
    the candidate list before anything refused. A value already read cannot be
    unread.
    """
    sub_range = generate.TUNING_SUB_RANGE
    requested = sorted(units) if units is not None \
        else list(sub_range["units"])
    check_in_sub_range(sub_range["trace_key"], requested)
    record = extraction.get(sub_range["trace_key"]) or {}
    wanted = set(requested)
    counts = {}
    for candidate in record.get("candidates") or []:
        if candidate.get("measured") is None:
            continue
        if candidate["axis_unit"]["index"] not in wanted:
            continue
        counts[candidate["width"]] = counts.get(candidate["width"], 0) + 1
    for name in counts:
        if not re.fullmatch(r"\d+s", name):
            raise Refusal(
                "field_resolves_in_no_committed_record",
                "a committed candidate carries width %r, which is not "
                "<digits>s. Widths are parsed, not guessed -- the rule "
                "`criteria.widths` already applies to a characterization "
                "record" % name)
    return sorted((w for w, n in counts.items() if n >= 2),
                  key=lambda name: int(name[:-1]))


def fit_distribution(clause, extraction, width, units=None):
    """One fitted clause's distribution over the sub-range at one width."""
    if clause["resolution"] != "fitted":
        raise Refusal(
            "the_clause_is_not_a_fitted_clause",
            "clause %s.%s is declared %r and is not a fitted clause, so it "
            "has no distribution to draw a cut over"
            % (clause["family"], clause["clause"], clause["resolution"]))
    scale = STATISTIC_SCALES.get(clause["reads"])
    if scale is None:
        raise Refusal(
            "the_statistics_scale_is_not_declared",
            "clause %s.%s is fitted on %r and this tool declares no scale for "
            "that statistic. Whether a gap is measured relatively or "
            "absolutely follows from the statistic's scale and is never "
            "chosen per case"
            % (clause["family"], clause["clause"], clause["reads"]))
    windows = sub_range_windows(extraction, width, units=units)
    if len(windows) < 2:
        carried = sub_range_widths(extraction, units=units)
        raise Refusal(
            "clause_is_not_fitted_at_this_bucket_width",
            "the declared tuning sub-range carries %d measured window(s) at "
            "%s, and a cut is a property of a distribution. This clause is "
            "fitted at %s and refused at every other width"
            % (len(windows), width,
               ", ".join(carried) if carried else "no width at all"))
    reducer = REDUCERS[clause["reducer"]]["function"]
    path = measured_path(clause["reads"])
    rows, unreadable = [], []
    for unit, measured in windows:
        value = reducer(criteria_module.dig(measured, path))
        if value is None:
            unreadable.append(unit)
        else:
            rows.append((value, unit))
    if len(rows) < 2:
        raise Refusal(
            "clause_is_not_fitted_at_this_bucket_width",
            "%d of the sub-range's %d measured windows at %s carry no value "
            "for %r, leaving %d to cut over"
            % (len(unreadable), len(windows), width, clause["reads"],
               len(rows)))
    return {"scale_kind": scale["kind"], "rows": rows,
            "unreadable_units": sorted(unreadable), "width": width}


def fit_clause(clause, extraction, units=None):
    """A fitted clause at every width the sub-range carries, with stability."""
    # `.get` and the declared refusal, not `[...]`: a bare KeyError here
    # made `the_statistics_scale_is_not_declared` -- which this artifact
    # publishes in its refusal table -- unreachable from the build, because
    # this lookup runs before `fit_distribution` raises it.
    scale = STATISTIC_SCALES.get(clause["reads"])
    if scale is None:
        raise Refusal(
            "the_statistics_scale_is_not_declared",
            "clause %s.%s is fitted on %r and this tool declares no scale for "
            "that statistic. Whether a gap is measured relatively or "
            "absolutely follows from the statistic's scale and is never "
            "chosen per case"
            % (clause["family"], clause["clause"], clause["reads"]))
    widths = sub_range_widths(extraction, units=units)
    at_width = []
    for width in widths:
        distribution = fit_distribution(clause, extraction, width, units=units)
        rows = distribution["rows"]
        # The clause's OWN relation. Passing it was the whole point of the
        # parameter: without it the only production caller took the `">="`
        # default, so `cut.admits_when`, `cut.admits` and
        # `leave_one_out.which_side_that_is` were all the default's --
        # published beside `clause_block`'s own `admits_when`, from which
        # they could silently disagree.
        cut = derived_cut(rows, distribution["scale_kind"],
                          admits_when=clause["admits_when"])
        row = {
            "width": width,
            "window_count": len(rows),
            "windows": [{"unit": unit, "value": value}
                        for value, unit in sorted(rows,
                                                  key=lambda r: (r[0], r[1]))],
            "unreadable_units": distribution["unreadable_units"],
            "cut": cut,
        }
        if cut["fitted"]:
            row["leave_one_out"] = leave_one_out(
                rows, distribution["scale_kind"],
                admits_when=clause["admits_when"])
        at_width.append(row)
    return {
        "family": clause["family"],
        "clause": clause["clause"],
        "statistic": clause["statistic"],
        "field": clause["reads"],
        "read_as": measured_path(clause["reads"]),
        "reducer": clause["reducer"],
        "scale": scale,
        "fitted_at_widths": widths,
        "refused_at_every_other_width":
            "a cut is fitted PER bucket width and is never borrowed across "
            "widths: this clause carries one independently derived cut for "
            "each width the sub-range holds a distribution at, and no cut at "
            "any other. Asked for at a width the sub-range carries no "
            "distribution at, this clause refuses "
            "`clause_is_not_fitted_at_this_bucket_width` rather than "
            "borrowing another width's figure -- per-bucket demand scales "
            "with the width, so the two compare quantities a factor apart",
        "at_width": at_width,
    }


def judge_fitted_clause(fit):
    """Whether a fitted clause is ADOPTED, with the evidence either way.

    A cut the guards decline carries no value. A cut they resolve is judged on
    its published stability result, and the judgement is stated with the
    figures that produced it rather than as a verdict a reader has to trust.
    """
    declined = [row for row in fit["at_width"] if not row["cut"]["fitted"]]
    resolved = [row for row in fit["at_width"] if row["cut"]["fitted"]]
    if not resolved:
        guards = sorted({row["cut"]["declined"]["guard"] for row in declined})
        return {
            "adopted": False,
            "state": "provisional",
            "no_value_because":
                "the derived cut is declined at every width the sub-range "
                "carries (%s), by %s. The clause is not forced to a "
                "threshold and the sub-range is NOT widened to rescue it: "
                "widening would read units outside the declared tuning-only "
                "range, which is the leakage the split's "
                "statistic-disjointness rule refuses"
                % (", ".join(row["width"] for row in declined),
                   " and ".join("`%s`" % g for g in guards)),
            "declined_by_guards": guards,
        }
    reasons = []
    for row in resolved:
        stability = row["leave_one_out"]
        margin = row["cut"]["margin_over_the_next_largest"]
        moved = stability["move_the_boundary"]
        # Only the moves that carry a relative change contribute to the "the
        # largest by N%" clause. A move off a zero boundary carries an
        # absolute change instead and is counted but not ranked.
        relative_moves = [m for m in moved
                          if m["change"]["kind"] == "relative"]
        rests_on = stability["windows_on_the_admitting_side"]
        reasons.append(
            "at %s the cut is %r: the largest gap stands %s above the next, "
            "%d of %d single-window deletions reproduce the boundary, %d %s "
            "it%s, and %d %s the fit refused -- %s. Its existence rests on "
            "the %d %s on the admitting side"
            % (row["width"], row["cut"]["boundary"],
               ("unboundedly" if margin == "unbounded"
                else "no times" if margin is None else "%.2fx" % margin),
               stability["reproduce_the_boundary"], stability["deletions"],
               len(moved), plural(len(moved), "moves", "move"),
               (" (the largest by %.1f%%)"
                % (100 * max(abs(m["change"]["value"])
                             for m in relative_moves))
                if relative_moves else ""),
               len(stability["leave_the_fit_refused"]),
               plural(len(stability["leave_the_fit_refused"]),
                      "leaves", "leave"),
               ", ".join("dropping unit %s refuses the fit (`%s`)"
                         % (m["dropped"], m["guard"])
                         for m in stability["leave_the_fit_refused"])
               or "none",
               rests_on, plural(rests_on, "window", "windows")))
    return {
        "adopted": False,
        "state": "provisional",
        "no_value_because":
            "the derived cut RESOLVES and is not adopted. %s A boundary "
            "whose existence rests on a handful of the observations the "
            "sub-range carries (%s) is an estimate with a source "
            "but not with standing, and a cut whose largest gap barely "
            "exceeds the next names a boundary the next observation could "
            "move. The computed figures are published above so the decision "
            "can be revisited against them rather than silently re-derived"
            # Each reason is capitalised and ended, because they are joined
            # as separate SENTENCES. Capitalising and then joining with "; "
            # produced "...above it; At 60s the cut is..." -- a capital in the
            # middle of a clause, in a sentence published verbatim in the
            # document and in the artifact.
            % (" ".join(sentence(reason) + "." for reason in reasons),
               # The per-width reasons above already state their own counts;
               # this outer figure said "at this width" while taking the max
               # across widths, which is only correct while they agree.
               " and ".join(
                   "%d at %s" % (row["leave_one_out"]["deletions"],
                                 row["width"]) for row in resolved)),
        "declined_by_guards": sorted(
            {row["cut"]["declined"]["guard"] for row in declined}),
        "computed_but_not_adopted_at_widths":
            [row["width"] for row in resolved],
    }


# ---------------------------------------------------------------------------
# Building the declaration
# ---------------------------------------------------------------------------

def clause_block(clause, vocabulary, records, declared, fits):
    """One clause, resolved or provisional, with where its number comes from."""
    out = {
        "clause": clause["clause"],
        "role": clause["role"],
        "resolution": clause["resolution"],
        "admits_when": clause["admits_when"],
        "why": clause["why"],
    }
    if clause.get("taxonomy_clause"):
        out["taxonomy_clause"] = clause["taxonomy_clause"]
    if clause["reads"] is None:
        out["reads"] = None
        out["read_as"] = None
        out["declared_by"] = None
    else:
        if clause["reads"] not in declared:
            raise Refusal(
                "clause_reads_a_field_the_vocabulary_does_not_declare",
                "clause %s.%s reads %r, which vocabulary.json declares for no "
                "family as either a `field` or a `supporting_fields` entry. "
                "The declared paths are: %s"
                % (clause["family"], clause["clause"], clause["reads"],
                   ", ".join(sorted(declared))))
        out["reads"] = clause["reads"]
        out["read_as"] = measured_path(clause["reads"])
        out["declared_by"] = sorted(declared[clause["reads"]])
        out["reducer"] = clause["reducer"]
        out["resolves_in"] = resolve_declared_path(clause["reads"], records)
    if clause["resolution"] == "awaits_record":
        out["threshold"] = criteria_module.threshold(
            name="%s.%s" % (clause["family"], clause["clause"]),
            evidence_class="application",
            record=clause["record"],
            field=RECORD_FIELDS[clause["record"]],
            statistic=clause["statistic"],
            why=clause["why"])
        out["resolves"] = False
    elif clause["resolution"] == "fitted":
        fit = fits["%s.%s" % (clause["family"], clause["clause"])]
        out["fit"] = fit["judgement"]
        out["statistic"] = clause["statistic"]
        out["resolves"] = bool(fit["judgement"]["adopted"])
        if out["resolves"]:
            # Only an ADOPTED cut publishes a boundary a window is judged
            # against. A computed-but-declined cut carries its figures under
            # `fitted_clauses` for a reader to revisit and nothing here, so no
            # consumer can reach past the judgement to the number. Built from
            # the fit's own per-width rows rather than from the judgement, so
            # the branch is coherent on the day a cut is adopted -- reading it
            # off a key the judgement does not carry would have raised a
            # KeyError the first time anyone adopted one.
            #
            # A LIST of rows, not a width-keyed dict: `normalize_path` strips
            # `[0]` and cannot generalise a DICT key, so a width-keyed map
            # needed one literal exemption per width and the first adoption
            # would have failed the unsourced-number gate instead. "Coherent
            # on the day a cut is adopted" was not true of the dict.
            # A REFERENCE, not a copy of the number. Publishing the
            # boundary again under the clause put the same derived figure at
            # a second path, which then needed its own exemption -- and an
            # exemption for a path only an adopted cut reaches reads as
            # covering nothing, so the adopted branch could not be published
            # at all. `classify` resolves this reference against the
            # artifact's own `fitted_clauses`, so there is exactly one copy
            # of every boundary and the two cannot drift.
            out["boundary_from_fitted_clause"] = "%s.%s" % (
                clause["family"], clause["clause"])
    elif clause["resolution"] == "declared_gap":
        gap = next(f for f in vocabulary["family_vocabulary"]["families"]
                   if f["name"] == clause["family"])["declared_gap"]
        out["declared_gap"] = gap
        out["resolves"] = False
    elif clause["resolution"] == UNEXPRESSIBLE:
        out["needs"] = clause["needs"]
        out["resolves"] = False
    elif clause["resolution"] == "enforced_elsewhere":
        out["where_enforced"] = clause["where_enforced"]
        out["resolves"] = True
    elif clause["resolution"] == "resolved_by_measurement":
        # The boundary is carried here rather than referenced, because it
        # comes from the family's DECLARATION and not from a record or a
        # fitted distribution -- there is no upstream path to point at. It
        # must still name where it came from: `boundary_source` is required,
        # so a bare number cannot arrive under this resolution, and the
        # unsourced-number gate reads it like any other.
        out["boundary"] = clause["boundary"]
        out["boundary_source"] = clause["boundary_source"]
        out["resolves"] = True
    else:
        raise Refusal(
            "the_clause_declaration_is_inconsistent",
            "clause %s.%s declares resolution %r, which is not one of %s"
            % (clause["family"], clause["clause"], clause["resolution"],
               ", ".join(sorted(RESOLUTIONS))))
    return out


# Which clause resolution answers which of the census's three boundary groups.
# Read forwards only, and the asymmetry is deliberate -- see
# `clauses_beyond_the_census_groups` below.
RESOLUTION_ANSWERING_GROUP = {
    "resolves_when_the_two_missing_records_land": "awaits_record",
    "reducible_to_neither_record": "fitted",
    "already_a_declared_gap_in_the_vocabulary": "declared_gap",
}


def census_group_coverage(family_name, groups, clauses):
    """Which clause answers each group the census names, and what is beyond it.

    Checked in ONE direction and published in the other, because the two
    statements are not the same statement. The census grouped each family by
    what the boundary on its OWN declared field reduces to; a clause set also
    honours `degenerate_when`, whose cases can reach a record the census's
    one-line `awaits` sentence never had reason to name. So every group the
    census names must be answered by some clause -- under-coverage would mean
    this declaration quietly dropped a boundary the census measured as
    missing -- while a clause beyond those groups is reported rather than
    refused.
    """
    covered, errors = {}, []
    for group in groups:
        wanted = RESOLUTION_ANSWERING_GROUP.get(group)
        if wanted is None:
            errors.append(
                "the committed census puts %r in group %r and this tool "
                "declares no clause resolution that answers it"
                % (family_name, group))
            continue
        answering = [clause["clause"] for clause in clauses
                     if clause["resolution"] == wanted]
        if not answering:
            errors.append(
                "the committed census puts %r in group %r, which is answered "
                "by a %r clause, and its clause set declares none. A boundary "
                "the census measured as missing would have been dropped here"
                % (family_name, group, wanted))
        covered[group] = answering
    answered = {RESOLUTION_ANSWERING_GROUP[g] for g in groups
                if g in RESOLUTION_ANSWERING_GROUP}
    beyond = [clause["clause"] for clause in clauses
              if clause["resolution"] not in answered]
    return covered, beyond, errors


def taxonomy_from_the_census(extraction):
    """The census's own taxonomy of what each family's boundary awaits.

    Read from the committed candidate records rather than restated: the census
    measured it and publishing it twice would be two places for it to drift.
    Every record carries the same block, and a disagreement between them is
    refused rather than resolved by taking the first.
    """
    seen = {}
    for trace_key in sorted(extraction):
        block = extraction[trace_key].get("family_boundary_taxonomy")
        if block is None:
            raise Refusal(
                "field_resolves_in_no_committed_record",
                "the committed candidate record for %r carries no "
                "`family_boundary_taxonomy`, which is the census's own "
                "statement of what each boundary awaits" % trace_key)
        seen[trace_key] = json.dumps(block, sort_keys=True)
    distinct = set(seen.values())
    if len(distinct) > 1:
        raise Refusal(
            "field_resolves_in_no_committed_record",
            "the committed candidate records state %d different family "
            "boundary taxonomies. The taxonomy is a property of the "
            "declaration and not of a trace, so a disagreement is refused "
            "rather than resolved by taking one of them" % len(distinct))
    return extraction[sorted(extraction)[0]]["family_boundary_taxonomy"]


def build(vocabulary, records, extraction):
    errors = check_two_sided(CLAUSES) + check_every_gap_has_an_owner(CLAUSES)
    if errors:
        raise Refusal("the_clause_declaration_is_inconsistent",
                      " ".join(errors))
    declared = declared_paths(vocabulary)
    taxonomy = taxonomy_from_the_census(extraction)
    taxonomy_by_family = {row["family"]: row for row in taxonomy["families"]}

    names = [family["name"] for family in vocabulary_module.FAMILIES]
    declared_families = sorted({clause["family"] for clause in CLAUSES})
    if sorted(names) != declared_families:
        raise Refusal(
            "the_clause_declaration_is_inconsistent",
            "this tool declares clause sets for %s and vocabulary.py declares "
            "the families %s. All ten are declared or none is"
            % (", ".join(declared_families), ", ".join(sorted(names))))

    fits = {}
    for clause in CLAUSES:
        if clause["resolution"] != "fitted":
            continue
        fit = fit_clause(clause, extraction)
        fit["judgement"] = judge_fitted_clause(fit)
        fits["%s.%s" % (clause["family"], clause["clause"])] = fit

    families = []
    for name in names:
        source = next((f for f in vocabulary["family_vocabulary"]["families"]
                       if f["name"] == name), None)
        if source is None:
            raise Refusal(
                "field_resolves_in_no_committed_record",
                "vocabulary.py declares the family %r and vocabulary.json's "
                "registered family list does not carry it. The two halves of "
                "one declaration disagree and this tool reads both" % name)
        rows = [clause_block(clause, vocabulary, records, declared, fits)
                for clause in CLAUSES if clause["family"] == name]
        unresolved = [row["clause"] for row in rows if not row["resolves"]]
        taxonomy_row = taxonomy_by_family.get(name)
        if taxonomy_row is None:
            raise Refusal(
                "field_resolves_in_no_committed_record",
                "the committed census taxonomy names no entry for family %r, "
                "so this tool cannot read what its boundary awaits. Every "
                "family the vocabulary declares has a taxonomy row"
                % name)
        covered, beyond, coverage_errors = census_group_coverage(
            name, taxonomy_row["groups"], rows)
        if coverage_errors:
            raise Refusal("the_clause_declaration_is_inconsistent",
                          " ".join(coverage_errors))
        families.append({
            "name": name,
            "extends_shape": source["extends_shape"],
            "scored_on": source["scored_on"],
            "degenerate_when": source["degenerate_when"],
            "two_sided_because": source["two_sided_because"],
            "field": source["field"],
            "census_groups": taxonomy_row["groups"],
            "census_awaits": taxonomy_row["awaits"],
            "census_groups_answered_by": covered,
            "clauses_beyond_the_census_groups": beyond,
            "clause_count": len(rows),
            "clauses": rows,
            "two_sidedness": two_sidedness_of(name, [
                clause for clause in CLAUSES if clause["family"] == name],
                source["field"]),
            "state": "RESOLVED" if not unresolved else "UNDECIDABLE",
            "unresolved_clauses": unresolved,
        })

    # IN the build, because the artifact says "a bound the records
    # contradict fails the build". It used to run in `main` only, after
    # `build` returned, so `classify`, any importer and every suite calling
    # `build` directly resolved no bound at all. It runs AFTER the
    # declaration-consistency checks, because dropping a clause breaks both
    # and the inconsistency is the more specific diagnosis.
    bound_errors = check_declared_bounds_resolve(extraction)
    if bound_errors:
        raise Refusal("a_declared_bound_the_records_contradict",
                      " ".join(bound_errors))

    resolved = [family["name"] for family in families
                if family["state"] == "RESOLVED"]
    coverage = classification_coverage(extraction, families)

    # DERIVED, not asserted. The first draft of this sentence carried the
    # literal "seven await the capacity ladder or the actuation-delay
    # distribution" and undercounted: eight families carry an `awaits_record`
    # clause. A summary sentence that disagrees with the table under it is
    # worse than no summary, so the counts come off the clause blocks.
    by_reason = {name: [] for name in RESOLUTIONS}
    for family in families:
        for row in family["clauses"]:
            if row["resolves"]:
                continue
            if family["name"] not in by_reason[row["resolution"]]:
                by_reason[row["resolution"]].append(family["name"])
    reason_counts = {name: len(by_reason[name]) for name in sorted(by_reason)}
    return {
        "schema_version": SCHEMA_VERSION,
        "declares": "the numeric boundary that assigns a measured window to "
                    "each of the ten declared families, as a CLAUSE SET per "
                    "family rather than one number. It declares no admission "
                    "criterion, cuts no window, emits no scenario and ranks "
                    "nothing",
        "family_count": len(families),
        "clause_count": len(CLAUSES),
        "families": families,
        "resolved_family_count": len(resolved),
        "how_many_of_the_ten_resolve":
            "%s. %s of the ten families %s a resolvable boundary today, and "
            "the reasons differ: %s await a record that does not exist yet "
            "(the per-pod capacity ladder or the actuation-delay "
            "distribution), %s %s the vocabulary's own declared gaps, and %s "
            "%s a sub-clause that reduces to neither record, fitted by the "
            "declared cut rule and not adopted (%s). No family any longer "
            "declares a clause no committed field can express: Story 9.15 "
            "measured the sign on 2026-12-23 and the three direction "
            "clauses that did now read it. This sentence is "
            "stated rather than left to be "
            "counted, because a reader counting `UNDECIDABLE` rows could "
            "mistake an incomplete artifact for a partly resolved one. Its "
            "counts are derived from the clause blocks below, not written "
            "here by hand: a family is counted once per reason it carries, so "
            "the figures overlap and do not sum to ten"
            % ("NONE" if not resolved else "%s OF TEN" % len(resolved),
               "Not one" if not resolved
               else "Only %s" % len(resolved),
               "has" if len(resolved) <= 1 else "have",
               reason_counts["awaits_record"],
               reason_counts["declared_gap"],
               "is" if reason_counts["declared_gap"] == 1 else "are",
               reason_counts["fitted"],
               "carries" if reason_counts["fitted"] == 1 else "carry",
               # DERIVED from the judgements. This tail used to be a literal
               # -- "one declined by a guard at both widths, one computed and
               # held provisional" -- sitting beside counts that were
               # derived, which is the same drift the derivation exists to
               # stop.
               "; ".join(
                   "`%s.%s` %s" % (
                       row["family"], row["clause"],
                       ("is declined by %s at %s"
                        % (" and ".join("`%s`" % g
                                        for g in row["judgement"][
                                            "declined_by_guards"]),
                           ", ".join(row["at_width"][i]["width"]
                                     for i in range(len(row["at_width"]))))
                        if row["judgement"]["declined_by_guards"]
                        else "computes a cut at %s and is held provisional "
                             "on its own stability result"
                             % ", ".join(row["judgement"][
                                 "computed_but_not_adopted_at_widths"])))
                   for row in (fits[key] for key in sorted(fits)))),
        "reasons_no_family_resolves": [
            {"resolution": name, "families": by_reason[name],
             "family_count": reason_counts[name],
             "means": RESOLUTIONS[name]}
            for name in sorted(by_reason) if by_reason[name]],
        "resolution_kinds": RESOLUTIONS,
        "a_family_resolves_when":
            "EVERY clause of it resolves. A family with one provisional "
            "clause is UNDECIDABLE, not partly admitted: the clauses are "
            "conjunctive by construction, because each one excludes a "
            "different degenerate case and dropping any of them readmits it",
        "two_sidedness":
            "every family declares at least one clause of each role -- a "
            "floor on its own defining behaviour and an exclusion of the "
            "degenerate case `vocabulary.json` declares for it. `%s` refuses "
            "a family that declares only one of the two, which is structural "
            "and not editorial: a `burst` rule that only excludes busy "
            "periods admits one-bucket samples, and those cannot be followed "
            "at any provisioning speed" % "check_two_sided",
        "clause_roles": {
            FLOOR: "a floor on the family's own defining behaviour, so the "
                   "window really is an instance of it rather than a quiet "
                   "window that fails to contradict it",
            EXCLUDES: "an exclusion of the degenerate case the vocabulary "
                      "declares for this family, read from its own "
                      "`degenerate_when` sentence",
        },
        "cut_rule": CUT_RULE,
        "statistic_scales": [dict(row, statistic=field) for field, row
                             in sorted(STATISTIC_SCALES.items())],
        "negative_tested_lags": negative_tested_lags(extraction),
        "reducers": {name: row["reads"] for name, row in REDUCERS.items()},
        "who_owes_what_is_missing": {
            "why_this_block_exists":
                "declaring that a clause awaits something is not the same as "
                "saying who owes it. Every awaited record and every "
                "unexpressible clause is placed here, each with the story "
                "that owes it; as of 2026-12-23 none is unassigned, the "
                "signed change statistic having been scheduled as Story "
                "9.15 rather than left as a named vacancy. The build "
                "refuses a "
                "clause whose gap this block does not place, so a downstream "
                "story inherits an addressee or a named vacancy rather than "
                "an open dependency",
            "awaited_records": [
                dict(row, record=record) for record, row
                in sorted(AWAITED_RECORD_OWNERS.items())],
            "unexpressible_statistics": [
                dict(row, statistic_needed=need) for need, row
                in sorted(UNEXPRESSIBLE_OWNERS.items())],
            "ownership_is_checked_not_asserted":
                "`check_every_gap_has_an_owner` runs inside the build in "
                "both directions: a clause awaiting an unplaced record "
                "refuses, and an owner claiming a clause that is no longer "
                "unexpressible refuses too, so this block cannot come to "
                "describe work nobody owes",
        },
        "fitted_clauses": [fits[key] for key in sorted(fits)],
        "tuning_sub_range": {
            "trace_key": generate.TUNING_SUB_RANGE["trace_key"],
            "axis_form": generate.TUNING_SUB_RANGE["axis_form"],
            "first_unit": generate.TUNING_SUB_RANGE["first_unit"],
            "last_unit": generate.TUNING_SUB_RANGE["last_unit"],
            "unit_count": generate.TUNING_SUB_RANGE["unit_count"],
            "units": list(generate.TUNING_SUB_RANGE["units"]),
            "read_from": "generate.py's TUNING_SUB_RANGE, imported rather "
                         "than restated. It was fixed before any range was "
                         "computed and the committed fit records bar its "
                         "units from the held-out set",
            "why_a_fit_is_confined_to_it":
                "fitting against a held-out unit is the leakage the split's "
                "statistic-disjointness rule refuses. A boundary fitted over "
                "the whole trace would encode the held-out half's values, "
                "which no later tool can repair",
        },
        "census_taxonomy": {
            "groups": taxonomy["groups"],
            "read_from": "the `family_boundary_taxonomy` block every "
                         "committed candidate record carries. The census "
                         "measured which boundary is missing for which "
                         "reason; this tool reads that rather than restating "
                         "it, and a disagreement between the records is "
                         "refused",
            "answered_by": {key: value for key, value
                            in RESOLUTION_ANSWERING_GROUP.items()},
            "checked_in_one_direction_only":
                "every group the census names for a family is answered by "
                "some clause of that family, and the build fails if one is "
                "not: under-coverage would mean this declaration dropped a "
                "boundary the census measured as missing. The reverse is "
                "REPORTED rather than refused, per family in "
                "`clauses_beyond_the_census_groups`. The census grouped each "
                "family by what the boundary on its OWN declared field "
                "reduces to, while a clause set also honours "
                "`degenerate_when` -- whose cases can reach a record the "
                "census's one-line `awaits` sentence had no reason to name, "
                "or no record at all. `periodic` is the clear case: the "
                "census names only the fitted strength boundary, and its "
                "`degenerate_when` also names a period shorter than "
                "provisioning can follow, which is a delay percentile",
        },
        "classification_coverage": coverage,
        "states": {
            "precedence": list(criteria_module.STATE_PRECEDENCE),
            "read_from": "criteria.py's STATE_PRECEDENCE, imported rather "
                         "than restated. A second copy of the order would be "
                         "a second place for it to drift",
            "undecidable_means": "the family applies and at least one clause "
                                 "of it does not resolve. Neither a match nor "
                                 "a non-match, and never silently assigned",
        },
        "reads": {
            "vocabulary.json": "the ten family names, every field path a "
                               "clause may read, each family's "
                               "`degenerate_when` and `two_sided_because`, "
                               "and the two declared gaps",
            "characterization/*.json": "every declared path is resolved "
                                       "against these, so a path that "
                                       "resolves nowhere fails the build",
            "extraction/*.json": "the census's own boundary taxonomy, and "
                                 "every measured window the fit and the "
                                 "coverage report read",
            "criteria.py": "the resolved/provisional threshold model, the "
                           "state precedence and the delay record's wording",
            "generate.py": "the declared tuning-only sub-range",
            "vocabulary.py": "the family list",
        },
        "writes_no_scenario_and_no_census": "this tool declares and "
                                            "classifies. It does not re-run "
                                            "the census, rewrite a candidate "
                                            "record or move an existing "
                                            "content hash, so the gate stays "
                                            "runnable on a checkout with no "
                                            "archive. The census keeps "
                                            "reporting `undecidable` until "
                                            "the emission story re-emits it",
        "refusal_keys": REFUSAL_KEYS,
    }


# ---------------------------------------------------------------------------
# Classifying one measured window
# ---------------------------------------------------------------------------

RELATIONS = {
    ">=": lambda value, boundary: value >= boundary,
    "<=": lambda value, boundary: value <= boundary,
}

_DEFAULT_DECLARATION = []


def _default_declaration():
    """The registered declaration, built once.

    `classify` defaults to it, and building it runs the whole coverage walk
    over all the committed measured windows -- which itself calls `classify`.
    Rebuilding per call made a bare `classify(measured)` quadratic in the
    census, so a caller classifying windows in a loop did the census's work
    once per window. The result is immutable as far as this module is
    concerned; the suite clears the cache when it substitutes inputs.
    """
    if not _DEFAULT_DECLARATION:
        _DEFAULT_DECLARATION.append(
            register(build(load_vocabulary(),
                           criteria_module.load_records(),
                           load_extraction_records())))
    return _DEFAULT_DECLARATION[0]


def _boundary_for(row, width, declaration):
    """The boundary one resolved clause judges a window at, at one width.

    Either carried inline -- which only a synthetic declaration does, and the
    suite relies on it to reach branches no committed clause reaches -- or
    resolved by reference against the artifact's own `fitted_clauses`, which
    is how a real adopted cut is read. A reference rather than a copy, so the
    number exists once.
    """
    inline = row.get("boundary_at_width")
    if inline is not None:
        return next((r["boundary"] for r in inline
                     if r["width"] == width), None)
    key = row.get("boundary_from_fitted_clause")
    if key is None:
        return None
    family, clause = key.split(".", 1)
    for fit in declaration.get("fitted_clauses") or []:
        if fit["family"] != family or fit["clause"] != clause:
            continue
        if not fit["judgement"]["adopted"]:
            return None
        return next((r["cut"]["boundary"] for r in fit["at_width"]
                     if r["width"] == width and r["cut"]["fitted"]), None)
    return None


def classify(measured, declaration=None):
    """The family one measured window belongs to, or `undecidable`.

    Takes a window's `measured` block and nothing else about the window: the
    family comes from measured content and is never accepted as an argument.
    `declaration` is the clause declaration to judge against, not a claim
    about this window; it defaults to the registered one and the suite passes
    a synthetic one to reach the branches no committed clause can reach today.
    """
    if declaration is None:
        declaration = _default_declaration()
    width = width_of(measured)
    # A family whose every clause is `enforced_elsewhere` (or which declares
    # none) has nothing to compare and would match EVERY window handed to
    # `classify` -- silently, since `open_clauses` and `unsatisfied` are both
    # empty. `two_sidedness_of` only REPORTS that; nothing refused it.
    ghosts = [family["name"] for family in declaration["families"]
              if not [row for row in family["clauses"]
                      if row["resolution"] != "enforced_elsewhere"]]
    if ghosts:
        raise Refusal(
            "a_family_no_clause_of_which_can_bite",
            "%s declare%s no clause this tool can compare against a window: "
            "every clause is enforced upstream, or there are none. Such a "
            "family matches every window it is shown, which is not a "
            "classification"
            % (" and ".join(repr(name) for name in ghosts),
               "s" if len(ghosts) == 1 else ""))
    matched, unresolved, failed = [], {}, {}
    for family in declaration["families"]:
        open_clauses = [row["clause"] for row in family["clauses"]
                        if not row["resolves"]]
        if open_clauses:
            unresolved[family["name"]] = open_clauses
            continue
        unsatisfied = []
        for row in family["clauses"]:
            if row["resolution"] == "enforced_elsewhere":
                continue
            boundary = _boundary_for(row, width, declaration)
            if boundary is None:
                unsatisfied.append("%s (no boundary at %s)"
                                   % (row["clause"], width))
                continue
            found = REDUCERS[row["reducer"]]["function"](
                criteria_module.dig(measured, row["read_as"]))
            if found is None:
                unsatisfied.append("%s (%s resolves in no measured value of "
                                   "this window)" % (row["clause"],
                                                     row["read_as"]))
            elif not RELATIONS[row["admits_when"]](found, boundary):
                unsatisfied.append("%s (%r %s %r is false)"
                                   % (row["clause"], found,
                                      row["admits_when"], boundary))
        if unsatisfied:
            failed[family["name"]] = unsatisfied
        else:
            matched.append(family["name"])
    if len(matched) > 1:
        raise Refusal(
            "a_window_matches_more_than_one_family",
            "the window at width %s satisfies every clause of %s. The "
            "families are reported together rather than tie-broken: a "
            "precedence between them is not something this declaration has"
            % (width, " and ".join(repr(name) for name in sorted(matched))))
    return {
        "width": width,
        "family": matched[0] if matched else "undecidable",
        "matched": sorted(matched),
        "unresolved_clauses": unresolved,
        "clauses_not_satisfied": failed,
    }


def classification_coverage(extraction, families):
    """`classify` over every measured window the census committed.

    Decision C: this story classifies and does not re-run the census, so the
    coverage is reported here instead of being written back into the candidate
    records. Reading it is how a reader sees that the declaration was applied
    to real windows rather than only declared over them.
    """
    declaration = {"families": families}
    by_trace, outcomes = [], {}
    for trace_key in sorted(extraction):
        record = extraction[trace_key]
        windows, undecidable, named = 0, 0, 0
        for candidate in record["candidates"]:
            if candidate.get("measured") is None:
                continue
            windows += 1
            try:
                result = classify(candidate["measured"],
                                  declaration=declaration)
            except Refusal as refusal:
                # Without the candidate id the whole artifact simply becomes
                # unbuildable with no way to find the window that did it.
                raise Refusal(
                    refusal.key,
                    "%s (classifying candidate %r of trace %r)"
                    % (refusal.message,
                       candidate.get("candidate_id", "<unidentified>"),
                       trace_key))
            except (KeyError, TypeError, ValueError, AttributeError) as bad:
                # The malformed-record case is exactly the one the id exists
                # for, and it does not arrive as a Refusal.
                raise Refusal(
                    "field_resolves_in_no_committed_record",
                    "%s: %s (classifying candidate %r of trace %r)"
                    % (type(bad).__name__, bad,
                       candidate.get("candidate_id", "<unidentified>"),
                       trace_key))
            outcomes[result["family"]] = outcomes.get(result["family"], 0) + 1
            if result["family"] == "undecidable":
                undecidable += 1
            else:
                named += 1
        by_trace.append({"trace_key": trace_key, "measured_windows": windows,
                         "undecidable": undecidable, "named_a_family": named})
    return {
        "by_trace": by_trace,
        "by_outcome": [{"outcome": name, "windows": outcomes[name]}
                       for name in sorted(outcomes)],
        "what_this_shows":
            "every measured window the census committed, classified against "
            "the declaration in this artifact. All of them are `undecidable` "
            "and every one of them names the clauses that left it so, which "
            "is the same outcome the census already publishes and reached by "
            "a different route: the census found no boundary declared at all, "
            "and this declaration exists and resolves none of its clauses",
        "the_census_is_not_rewritten":
            "no candidate record is touched and no content hash moves. The "
            "census keeps reporting `undecidable` under "
            "`no_threshold_declared` and `the_vocabulary_declares_no_field` "
            "until the emission story re-emits it against a declaration that "
            "resolves",
    }


# ---------------------------------------------------------------------------
# Registration
# ---------------------------------------------------------------------------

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
        "covers": "the ten clause sets, the cut rule and the fitted clauses "
                  "together, because a consumer that reads one boundary must "
                  "know which version of the rule the others were drawn under",
        "hashed_over": "this artifact with the `registration` block removed, "
                       "serialized with sorted keys and no insignificant "
                       "whitespace. Strip the block, hash what is left, "
                       "compare",
        "derived_from": "vocabulary.json, the committed characterization "
                        "records and the committed candidate records, which "
                        "is why check-profiles can rebuild and compare this "
                        "artifact without the source archives",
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
# The unsourced-number check
#
# Every bare number in this artifact is either read from a committed record or
# derived from the committed records by the declared cut rule. Anything else
# is the invented boundary this component refuses, and prose alone would not
# catch it. Exemptions are keyed by FULL PATH and never by a bare key name:
# the split declaration learned that twice, once when an exemption on a
# container let a number through inside it and once when the same bare key
# meant two different things in two places.
# ---------------------------------------------------------------------------

THRESHOLD_CHECK_EXEMPT_PATHS = {
    "schema_version":
        "this artifact's own version",
    "family_count":
        "how many families the vocabulary declares, counted from it",
    "reasons_no_family_resolves[].family_count":
        "how many families carry at least one clause with this resolution, "
        "counted from the clause blocks in this artifact. Derived, so that "
        "the summary sentence above cannot drift from the table below it",
    "clause_count":
        "how many clauses this artifact declares, counted from them",
    "resolved_family_count":
        "how many of the ten resolve, counted from the clause states",
    "families[].clause_count":
        "how many clauses this family declares, counted from them",
    "families[].clauses[].boundary":
        "only reachable under `resolved_by_measurement`, where the boundary "
        "follows from the family's own DECLARATION rather than from a record "
        "or a fitted cut -- `a single upward transition` requires at least "
        "one upward transition, and no distribution was consulted to choose "
        "it. The exemption is narrow in the way this gate demands: the "
        "branch REQUIRES `boundary_source` beside the number, so a bare "
        "figure cannot arrive under it, and every other resolution reaches "
        "its boundary through `threshold` or "
        "`boundary_from_fitted_clause` and is checked there. It is not a "
        "licence for a number nobody sourced; it is the one place where the "
        "source is a sentence rather than a path",
    "tuning_sub_range.first_unit":
        "read from generate.py's declaration",
    "tuning_sub_range.last_unit":
        "read from generate.py's declaration",
    "tuning_sub_range.unit_count":
        "read from generate.py's declaration",
    "tuning_sub_range.units":
        "the sub-range's membership, read from generate.py",
    "negative_tested_lags.tested":
        "how many `tested: true` lags the committed measured windows carry, "
        "counted from them",
    "negative_tested_lags.negative":
        "how many of those are below zero, counted from them",
    "negative_tested_lags.lowest":
        "the lowest of them, read from the committed record it sits in",
    "statistic_scales[].lower_bound":
        "a mathematical property of the statistic, not a boundary -- and not "
        "taken on trust: `check_declared_bounds_resolve` resolves it against "
        "every measured window the census committed, so a bound the records "
        "contradict fails the build. This declaration claimed the unit "
        "interval for an autocorrelation until that check was written, and "
        "101 of the committed tested lags are negative",
    "statistic_scales[].upper_bound":
        "the other end of the same declared property, resolved the same way. "
        "`None` where the statistic is unbounded above, which is the "
        "difference the gap scale turns on",
    "fitted_clauses[].scale.lower_bound":
        "the same declared property, read from the scale registry above and "
        "carried with the fit that reads it so a reader of one clause need "
        "not cross-reference the registry. Resolved against every committed "
        "measured window by `check_declared_bounds_resolve`, like its source",
    "fitted_clauses[].scale.upper_bound":
        "the other end of that same bound, read and resolved the same way",
    "fitted_clauses[].at_width[].window_count":
        "how many windows the sub-range carries at this width, counted from "
        "the committed candidate records",
    "fitted_clauses[].at_width[].windows[].unit":
        "the axis unit of one window in the sub-range, read from the "
        "committed candidate record",
    "fitted_clauses[].at_width[].windows[].value":
        "the measured statistic of one window, read from the committed "
        "candidate record's own measured block",
    "fitted_clauses[].at_width[].unreadable_units":
        "the sub-range units whose measured block carries no value for this "
        "statistic, counted from the committed records",
    "fitted_clauses[].at_width[].cut.largest_gap":
        "the largest gap in the measured distribution, computed from the "
        "committed records by the declared cut rule",
    "fitted_clauses[].at_width[].cut.at_index":
        "where that gap sits in the sorted distribution, computed the same "
        "way. The extreme-index guard reads it",
    "fitted_clauses[].at_width[].cut.next_largest_gap":
        "the second-largest gap, computed the same way. It is the margin's "
        "denominator and is published so a reader can recompute the margin",
    "fitted_clauses[].at_width[].cut.margin_over_the_next_largest":
        "the largest gap divided by the next, computed from the two gaps "
        "above. A ratio of two measured gaps, not a bound on either",
    "fitted_clauses[].at_width[].cut.boundary":
        "the smallest measured value above the largest gap -- a value READ "
        "from a committed record and selected by the declared rule, never a "
        "number typed in. Published whether or not the clause is adopted, so "
        "a declined cut can be revisited against its own figures",
    "fitted_clauses[].at_width[].cut.admits":
        "how many of the sub-range's windows sit at or above that value, "
        "counted from the committed records",
    "fitted_clauses[].at_width[].leave_one_out.deletions":
        "how many single-window deletions the stability check ran, counted "
        "from the committed records -- it is the window count",
    "fitted_clauses[].at_width[].leave_one_out.reproduce_the_boundary":
        "how many of those deletions reproduce the boundary, counted",
    "fitted_clauses[].at_width[].leave_one_out."
    "windows_on_the_admitting_side":
        "how many windows the boundary's existence rests on, counted",
    "fitted_clauses[].at_width[].leave_one_out.move_the_boundary[].dropped":
        "the axis unit whose deletion moves the boundary, read from the "
        "committed record",
    "fitted_clauses[].at_width[].leave_one_out.move_the_boundary[].boundary":
        "where the boundary moves to -- again a value read from a committed "
        "record and selected by the declared rule",
    "fitted_clauses[].at_width[].leave_one_out.move_the_boundary[]."
    "change.value":
        "how far the boundary moves, computed from the two boundaries above. "
        "ONE path for both kinds -- a fraction of the base boundary when that "
        "base is positive, the absolute difference when it is zero or "
        "negative, with `change.kind` saying which was read. Two alternative "
        "keys put the absolute branch's number at a path no exemption could "
        "name without being inert on every other run, so that branch could "
        "not be published at all",
    "fitted_clauses[].at_width[].leave_one_out.leave_the_fit_refused[]."
    "dropped":
        "the axis unit whose deletion leaves the fit refused, read from the "
        "committed record",
    "classification_coverage.by_trace[].measured_windows":
        "how many measured windows the census committed for this trace, "
        "counted from the record",
    "classification_coverage.by_trace[].undecidable":
        "how many of them this declaration leaves undecidable, counted",
    "classification_coverage.by_trace[].named_a_family":
        "how many of them it assigns a family, counted",
    "classification_coverage.by_outcome[].windows":
        "how many windows reached this outcome, counted",
}


def normalize_path(path):
    """`a[3].b` -> `a[].b`, so one exemption covers a list of rows."""
    return re.sub(r"\[\d+\]", "[]", path)


def _is_scalar_or_scalar_list(value):
    if isinstance(value, bool):
        return True
    if isinstance(value, (int, float, str)) or value is None:
        return True
    if isinstance(value, list):
        return all(v is None or isinstance(v, (int, float, str, bool))
                   for v in value)
    return False


def iter_numbers(node, path="", exempt=None):
    """Every int or float the artifact carries that is not an exempt LEAF.

    An exemption covers one scalar, or one flat list of them, at one path --
    never a subtree. Matching on the full path is what keeps a number written
    deeper inside an exempt container from passing unchecked.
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


def _covers_a_number(value):
    """Whether an exemption at this value actually suppresses a number.

    The same condition `iter_numbers` applies, plus the obvious one it does
    not need: a lone string, `None` or bool at an exempt path suppresses
    nothing. Without this, an exemption pointing at a dict or at a label
    counted as used and the "covers nothing" check -- the only thing standing
    between a stale exemption and the next number written under it -- passed
    on it.

    An EMPTY flat list is deliberately treated as covered. It is a typed
    container whose emptiness is itself a published fact (`unreadable_units`
    is empty because every sub-range window reads), and `iter_numbers` would
    suppress a number written into it tomorrow. Calling it uncovered would
    force the exemption out and make an honest data condition -- one
    unreadable window -- fail the gate.
    """
    if not _is_scalar_or_scalar_list(value):
        return False
    def is_number(v):
        return isinstance(v, (int, float)) and not isinstance(v, bool)
    if isinstance(value, list):
        # An EMPTY list counts (see above). A non-empty one counts only if it
        # actually holds a number: a list of labels suppresses nothing, which
        # is the same hole as a lone label and was not covered.
        return not value or any(is_number(v) for v in value)
    return is_number(value)


def _exempt_paths_present(node, path=""):
    if isinstance(node, dict):
        for key, value in node.items():
            here = "%s.%s" % (path, key) if path else key
            if normalize_path(here) in THRESHOLD_CHECK_EXEMPT_PATHS \
                    and _covers_a_number(value):
                yield here
            yield from _exempt_paths_present(value, here)
    elif isinstance(node, list):
        for index, value in enumerate(node):
            yield from _exempt_paths_present(value, "%s[%d]" % (path, index))


def check_no_unsourced_numbers(registered):
    """No bare number under a path this artifact does not exempt."""
    errors = []
    used = {normalize_path(p) for p in _exempt_paths_present(registered)}
    for path in sorted(set(THRESHOLD_CHECK_EXEMPT_PATHS) - used):
        errors.append(
            "%s is exempted from the unsourced-number check and no value in "
            "the artifact sits at that path. An exemption that covers "
            "nothing is an open door: remove it, or the first number written "
            "there ships unchecked" % path)
    for path, value in iter_numbers(registered):
        errors.append(
            "a_boundary_carries_an_unsourced_number: "
            "%s carries the bare number %r under a path this artifact does "
            "not exempt. A boundary is read from a committed record or "
            "derived from one by the declared cut rule; a figure read from "
            "upstream must be listed in THRESHOLD_CHECK_EXEMPT_PATHS with "
            "the reason it is a measurement rather than a bound"
            % (path, value))
    return errors


# ---------------------------------------------------------------------------
# The generated document
# ---------------------------------------------------------------------------

GENERATED_BANNER = (
    "<!-- Generated by classification.py from classification.json. Do not "
    "edit by hand: check-profiles re-renders this file and fails on any "
    "difference, and re-running the tool overwrites it. -->")


def sentence(text):
    return text[:1].upper() + text[1:] if text else text


def escape(text):
    return str(text).replace("|", "\\|")


def cell(value):
    if value is None:
        return "—"
    if isinstance(value, bool):
        return "yes" if value else "no"
    return "`%s`" % value


def table(headers, rows):
    lines = ["| " + " | ".join(escape(h) for h in headers) + " |",
             "|" + "---|" * len(headers)]
    for row in rows:
        lines.append("| " + " | ".join(escape(c) for c in row) + " |")
    return lines


def render(registered):
    reg = registered["registration"]
    lines = [
        "# Family classification boundaries",
        "",
        GENERATED_BANNER,
        "",
        sentence(registered["declares"]) + ".",
        "",
        "## How many of the ten resolve",
        "",
        sentence(registered["how_many_of_the_ten_resolve"]) + ".",
        "",
        "A family resolves when " + registered["a_family_resolves_when"]
        + ".",
        "",
        "Two-sidedness: " + registered["two_sidedness"] + ".",
        "",
    ]
    lines += table(
        ["Why no boundary", "Families", "What the resolution means"],
        [[cell(row["family_count"]) + " \u00d7 `" + row["resolution"] + "`",
          ", ".join("`%s`" % name for name in row["families"]),
          row["means"]]
         for row in registered["reasons_no_family_resolves"]])
    lines += ["",
              "A family is counted once per reason it carries, so the rows "
              "overlap.",
              ""]
    lines += table(
        ["Family", "State", "Clauses", "Unresolved", "Census group(s)"],
        [[family["name"], "`%s`" % family["state"],
          cell(family["clause_count"]),
          ", ".join("`%s`" % c for c in family["unresolved_clauses"]) or "—",
          ", ".join("`%s`" % g for g in family["census_groups"])]
         for family in registered["families"]])
    lines += ["",
              "## The derived cut, and the two guards",
              "",
              sentence(registered["cut_rule"]["rule"]) + ".",
              "",
              sentence(registered["cut_rule"]["scale_rule"]) + ".",
              ""]
    lines += table(["Guard", "What it refuses"],
                   [["`%s`" % key, value]
                    for key, value in sorted(
                        registered["cut_rule"]["guards"].items())])
    lines += ["",
              "**Provenance of the guards.** "
              + sentence(registered["cut_rule"]["provenance_of_the_guards"])
              + ".",
              "",
              "**Stability.** "
              + sentence(registered["cut_rule"]["stability_rule"]) + ".",
              "",
              "**Adoption.** "
              + sentence(registered["cut_rule"]["adoption_rule"]) + ".",
              ""]
    lines += table(["Statistic", "Scale", "Bounds", "Gap measured", "Why"],
                   [["`%s`" % row["statistic"], "`%s`" % row["kind"],
                     row["bounds"], row["gap_measured"], row["why"]]
                    for row in registered["statistic_scales"]])
    lines += ["", "## The fitted clauses", ""]
    for fit in registered["fitted_clauses"]:
        judgement = fit["judgement"]
        lines += ["### `%s.%s`" % (fit["family"], fit["clause"]),
                  "",
                  "Fitted to %s, read from `%s` as `%s` by the `%s` reducer. "
                  "Fitted at %s."
                  % (fit["statistic"], fit["field"], fit["read_as"],
                     fit["reducer"],
                     ", ".join("`%s`" % w for w in fit["fitted_at_widths"])),
                  "",
                  "Adopted: **%s**. %s."
                  % ("yes" if judgement["adopted"] else "no",
                     sentence(judgement["no_value_because"])),
                  ""]
        rows = []
        for row in fit["at_width"]:
            cut = row["cut"]
            rows.append([
                "`%s`" % row["width"], cell(row["window_count"]),
                cut["gap_measured"], cell(cut["largest_gap"]),
                cell(cut["at_index"]), cell(cut["next_largest_gap"]),
                cell(cut.get("boundary")),
                # The Boundary column alone read as a boundary in force. The
                # cut is computed and NOT adopted, and the only place the
                # document said so was a sentence above the table, so a reader
                # quoting the row quoted a threshold this artifact declares
                # nobody may use.
                ("—" if not cut["fitted"]
                 else "in force" if judgement["adopted"] else "not adopted"),
                cut["declined"]["guard"] if cut["declined"] else "—",
            ])
        lines += table(["Width", "Windows", "Gap", "Largest gap", "At index",
                        "Next largest", "Boundary", "Standing",
                        "Declined by"], rows)
        lines += [""]
        for row in fit["at_width"]:
            if "leave_one_out" not in row:
                continue
            stability = row["leave_one_out"]
            lines += [
                "Leave-one-out at `%s`: %s of %s deletions reproduce the "
                "boundary, %d %s it, %d %s the fit refused, and its "
                "existence rests on %s %s on the admitting side (`%s`)."
                % (row["width"], cell(stability["reproduce_the_boundary"]),
                   cell(stability["deletions"]),
                   len(stability["move_the_boundary"]),
                   plural(len(stability["move_the_boundary"]),
                          "moves", "move"),
                   len(stability["leave_the_fit_refused"]),
                   plural(len(stability["leave_the_fit_refused"]),
                          "leaves", "leave"),
                   cell(stability["windows_on_the_admitting_side"]),
                   plural(stability["windows_on_the_admitting_side"],
                          "window", "windows"),
                   stability["which_side_that_is"]),
                ""]
            if stability["move_the_boundary"]:
                lines += table(
                    ["Dropped unit", "Boundary becomes", "Change", "Kind"],
                    [[cell(move["dropped"]), cell(move["boundary"]),
                      cell(move["change"]["value"]),
                      move["change"]["kind"]]
                     for move in stability["move_the_boundary"]])
                lines += [""]
            if stability["leave_the_fit_refused"]:
                lines += table(
                    ["Dropped unit", "Guard that then refuses the fit"],
                    [[cell(row2["dropped"]), "`%s`" % row2["guard"]]
                     for row2 in stability["leave_the_fit_refused"]])
                lines += [""]
    lines += ["## The clause sets", ""]
    for family in registered["families"]:
        lines += ["### `%s`" % family["name"],
                  "",
                  "Extends the `%s` shape. Scored on %s."
                  % (family["extends_shape"], family["scored_on"]),
                  "",
                  "Degenerate when %s." % family["degenerate_when"],
                  "",
                  "Two-sided because %s." % family["two_sided_because"],
                  "",
                  "State: **%s**. The census records that this family's "
                  "boundary awaits %s."
                  % (family["state"], family["census_awaits"]),
                  ""]
        if family["clauses_beyond_the_census_groups"]:
            lines += [
                "Beyond the groups the census names for this family: %s. See "
                "`census_taxonomy.checked_in_one_direction_only` for why that "
                "is reported rather than refused."
                % ", ".join("`%s`" % c for c in
                            family["clauses_beyond_the_census_groups"]),
                ""]
        rows = []
        for clause in family["clauses"]:
            awaits = "—"
            if clause["resolution"] == "awaits_record":
                awaits = "`%s`" % clause["threshold"]["awaits_record"]
            elif clause["resolution"] == "declared_gap":
                awaits = "`%s`" % clause["declared_gap"]["needs"]
            elif clause["resolution"] == "fitted":
                awaits = "the fit above, which is not adopted"
            elif clause["resolution"] == UNEXPRESSIBLE:
                awaits = "`%s`" % clause["needs"]
            elif clause["resolution"] == "enforced_elsewhere":
                awaits = "nothing: already refused upstream"
            rows.append([
                "`%s`" % clause["clause"], "`%s`" % clause["role"],
                "`%s`" % clause["resolution"],
                cell(clause["reads"]), clause["admits_when"],
                "yes" if clause["resolves"] else "no", awaits,
            ])
        lines += table(["Clause", "Role", "Resolution", "Reads", "Admits when",
                        "Resolves", "Awaits"], rows)
        lines += [""]
        for clause in family["clauses"]:
            lines += ["- **`%s`** — %s." % (clause["clause"], clause["why"])]
            if clause["resolution"] == "enforced_elsewhere":
                lines += ["  Enforced by %s." % clause["where_enforced"]]
        lines += [""]
    lines += ["## Coverage: the declaration applied to the committed census",
              "",
              sentence(
                  registered["classification_coverage"]["what_this_shows"])
              + ".",
              "",
              sentence(registered["classification_coverage"][
                  "the_census_is_not_rewritten"]) + ".",
              ""]
    lines += table(["Trace", "Measured windows", "Undecidable", "Named a family"],
                   [[row["trace_key"], cell(row["measured_windows"]),
                     cell(row["undecidable"]), cell(row["named_a_family"])]
                    for row in registered["classification_coverage"][
                        "by_trace"]])
    lines += [""]
    lines += table(["Outcome", "Windows"],
                   [["`%s`" % row["outcome"], cell(row["windows"])]
                    for row in registered["classification_coverage"][
                        "by_outcome"]])
    owners = registered["who_owes_what_is_missing"]
    weak = [(family["name"], role, family["two_sidedness"][role])
            for family in registered["families"]
            for role in ("floor_on_the_behaviour",
                         "excludes_the_degenerate_case")
            if not family["two_sidedness"][role][
                "rests_on_a_clause_that_can_bite"]]
    lines += ["",
              "## Two-sided by label, and not in substance",
              "",
              "Every family declares both roles. These do not rest on a "
              "clause that can ever be compared against a window, so the "
              "role is satisfied structurally and not in substance -- the "
              "weaker failure the structural check cannot refuse.",
              ""]
    lines += table(
        ["Family", "Role", "Why it cannot bite"],
        [["`%s`" % name, "`%s`" % role, row["limitation"]]
         for name, role, row in weak])
    lines += ["",
              "## Who owes what is missing",
              "",
              sentence(owners["why_this_block_exists"]) + ".",
              ""]
    lines += table(
        ["Awaited record", "Owner", "AD-29", "What its arrival looks like "
         "from here"],
        [[row["record"], row["owner_story"], row["ad_29_step"],
          row["becomes_observable_here_as"]]
         for row in owners["awaited_records"]])
    for row in owners["awaited_records"]:
        for key, label in (("inherited_attribution_is_wrong_and_is_not_"
                            "corrected_here", "Attribution defect"),
                           ("and_moves_more_than_this", "Also moves")):
            if row.get(key):
                lines += ["", "**%s** (`%s`): %s."
                          % (label, row["record"], sentence(row[key]))]
    lines += [""]
    lines += table(
        ["Statistic nobody measures", "Clauses", "Owner", "Blocks"],
        [[row["statistic_needed"],
          ", ".join("`%s`" % c for c in row["clauses"]),
          row["owner_story"], row["blocks"]]
         for row in owners["unexpressible_statistics"]])
    for row in owners["unexpressible_statistics"]:
        lines += ["",
                  "**What would have to exist** (%s): %s."
                  % (row["statistic_needed"],
                     sentence(row["what_would_have_to_exist"])),
                  "",
                  "**Why it is not worked around here**: %s."
                  % sentence(row["why_it_cannot_be_worked_around_here"])]
    lines += ["",
              sentence(owners["ownership_is_checked_not_asserted"]) + ".",
              ""]
    lines += ["",
              "## The tuning sub-range a fit is confined to",
              "",
              "`%s`, axis `%s`, units `%d..%d` (%d units). %s."
              % (registered["tuning_sub_range"]["trace_key"],
                 registered["tuning_sub_range"]["axis_form"],
                 registered["tuning_sub_range"]["first_unit"],
                 registered["tuning_sub_range"]["last_unit"],
                 registered["tuning_sub_range"]["unit_count"],
                 # NOT `sentence()`: the text begins with a module name, so
                 # capitalising it rendered "Generate.py's TUNING_SUB_RANGE"
                 # -- a file that does not exist under that name.
                 "Read from " + registered["tuning_sub_range"]["read_from"]),
              "",
              sentence(registered["tuning_sub_range"][
                  "why_a_fit_is_confined_to_it"]) + ".",
              "",
              "## What this tool does not do",
              "",
              sentence(registered["writes_no_scenario_and_no_census"]) + ".",
              "",
              "## Refusals",
              ""]
    lines += table(["Key", "What it means"],
                   [["`%s`" % key, value] for key, value
                    in sorted(registered["refusal_keys"].items())])
    lines += ["",
              "## Registration",
              "",
              "`%s`" % reg["content_sha256"],
              "",
              sentence(reg["hashed_over"]) + ".",
              "",
              sentence(reg["covers"]) + ".",
              "",
              sentence(reg["derived_from"]) + ".",
              ""]
    return "\n".join(lines)


def main(argv=None):
    parser = argparse.ArgumentParser(
        description="Declare the ten families' classification boundaries.")
    parser.add_argument("--records", default=RECORDS_DIR)
    parser.add_argument("--extraction", default=EXTRACTION_DIR)
    parser.add_argument("--vocabulary", default=VOCABULARY)
    parser.add_argument("--artifact", default=ARTIFACT)
    parser.add_argument("--document", default=DOCUMENT)
    parser.add_argument("--check", action="store_true",
                        help="rebuild and compare instead of writing")
    parser.add_argument("--classify", metavar="RECORD",
                        help="classify every measured window of one committed "
                             "candidate record and report")
    args = parser.parse_args(argv)

    if args.check and args.classify:
        # split.py's two-command rule, for the same reason: `--classify`
        # returns before the comparison, so accepting both would report a
        # classification and silently never check the committed files -- a
        # gate invocation that passes without checking anything.
        print("REFUSED: --check and --classify are two commands, not one. "
              "--classify returns before the committed artifact is compared, "
              "so a run asking for both would report a classification and "
              "check nothing", file=sys.stderr)
        return 2

    refusals = (Refusal, criteria_module.Refusal, json.JSONDecodeError, OSError,
                TypeError, ValueError, AttributeError, KeyError, StopIteration)
    try:
        vocabulary = load_vocabulary(args.vocabulary)
        records = criteria_module.load_records(args.records)
        extraction = load_extraction_records(args.extraction)
        registered = register(build(vocabulary, records, extraction))
    except refusals as refusal:
        print("REFUSED: %s" % refusal, file=sys.stderr)
        return 1

    # `check_declared_bounds_resolve` is not called here: it runs inside
    # `build` above, so a contradicted bound refuses before anything is
    # registered rather than after.
    errors = check_no_unsourced_numbers(registered)
    if errors:
        for error in errors:
            print("REFUSED: %s" % error, file=sys.stderr)
        return 1

    if args.classify:
        try:
            with open(args.classify, encoding="utf-8") as handle:
                record = json.load(handle)
            report = []
            for candidate in record["candidates"]:
                if candidate.get("measured") is None:
                    continue
                result = classify(candidate["measured"],
                                  declaration=registered)
                report.append({"candidate_id": candidate["candidate_id"],
                               "width": result["width"],
                               "family": result["family"],
                               "unresolved_clauses":
                                   result["unresolved_clauses"]})
        except refusals as refusal:
            print("REFUSED: %s" % refusal, file=sys.stderr)
            return 1
        if not report:
            print("REFUSED: %s carries no measured window, so nothing was "
                  "classified. An empty report is never an empty success"
                  % args.classify, file=sys.stderr)
            return 1
        print(json.dumps(report, indent=1, ensure_ascii=False,
                         sort_keys=True))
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
