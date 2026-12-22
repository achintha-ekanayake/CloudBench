#!/usr/bin/env python3
"""Declare the workload family vocabulary and the leakage-split axis.

Two declarations, one artifact, one content hash. They are fixed together
because a consumer that reads the vocabulary must know which version of the
axis it was fixed against; two independently versioned halves would allow
exactly the skew registration exists to prevent.

This tool **declares and derives; it does not threshold, classify, cut or
admit.** It names the behaviour each family is scored on and the committed
record field that behaviour is read from. The numeric boundary that behaviour
must clear belongs to `classification.py` (Story 9.13) and appears nowhere
here -- not as a default, not as an example, not in a comment.
`check_no_thresholds` is the check that keeps that true, and
`test_vocabulary.py` gives it teeth.

CORRECTED 2026-12-22. This docstring used to say the boundary "belongs to the
window-admission story", which was never true: Story 9.4 declared only the
seven *admission* criteria and its frozen Never-list excluded classifying a
window, so until Story 9.13 the family boundary was owned by no story at all --
a gap Story 9.6's census found by applying the vocabulary and publishing the
`family_boundary_taxonomy` block instead of filling it. The owner is now
`classification.py`, which declares all ten families as clause sets.

Two things that sentence's twin still owes, and why this edit is free of them.
A module docstring is NOT part of the hashed body, so correcting it moves no
content hash and re-stamps nothing. The same claim inside `registered_as()`
(`declares_no_thresholds`, below) IS in the body: correcting that moves
`vocabulary.json`'s hash, which every scenario records as
`provenance.vocabulary_content_sha256` *inside its own* hashed body, so all 49
golden vectors would need re-stamping and the three hand-transcribed hashes in
their hand-written manifest re-transcribing by hand. (The manifest is not
named here on purpose: `test_scenario_schema.py` refuses any tool in the
repository that mentions it, because a tool that can write it is a tool the
manifest no longer grades -- and the check cannot tell prose from a write.) `check_no_thresholds`'s
refusal message carries the phrase too; that one is not published into the
artifact either, so it costs only a `test_vocabulary.py` assertion. The
in-body sentence is the whole of the migration debt and it is deliberately
left unpaid here.

Unlike `characterize.py`, this tool **does** run inside `make verify`: its
input is the committed records under `characterization/`, not the 31 GB audit
path, so the gate can rebuild the artifact and compare it without an archive.
That is the whole reason the axis table is derived here rather than restated.

Stdlib only.
"""

import argparse
import hashlib
import json
import os
import re
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
RECORDS_DIR = os.path.join(HERE, "characterization")
ARTIFACT = os.path.join(HERE, "vocabulary.json")
DOCUMENT = os.path.join(HERE, "VOCABULARY.md")

SCHEMA_VERSION = 1


class Refusal(Exception):
    """A condition this tool refuses rather than works around."""


# ---------------------------------------------------------------------------
# The family vocabulary
# ---------------------------------------------------------------------------
#
# The ten names are fixed by the spec's CAP-4 family clause and this tool
# refuses any departure from them: a name outside the ten, or any of the ten
# missing. They extend the five shapes the architecture decision on scenario
# sets already named -- step, ramp, periodic cycle, plateau, bounded random
# walk -- with the behaviours the corpus must also contain.
#
# `idle-to-active` is deliberately among them. It is the one coverage gap the
# predecessor corpus identified in itself and never closed, and the only family
# under which a genuinely quiet stretch is the declared question rather than
# filler.

CAP4_FAMILIES = (
    "static", "step-up", "step-down", "ramp", "burst", "periodic",
    "fluctuation", "idle-to-active", "saturation", "mixed-real",
)

AD27_SHAPES = ("step", "ramp", "periodic cycle", "plateau",
               "bounded random walk")

# Every family states the behaviour it is scored on, the committed record field
# that behaviour is read from, and -- in the same breath -- the behaviour that
# would make it degenerate. The two-sided rule is not advisory: flat-and-idle
# and faster-than-provisioning are both degenerate, and a rule naming only the
# first drives the corpus into the second. The predecessor evidence is on the
# record: a corpus ranked by coverage x change-density x steadiness, all three
# rewarding movement, selected a window with 0 of 240 buckets inside a
# trackable run.
#
# `field` is a dotted path into a committed record. `field: None` means the
# behaviour has no field in the record schema yet, which is a **declared gap**
# carrying what would have to exist -- never a silently prose-only family.

FAMILIES = [
    {
        "name": "static",
        "extends_shape": "plateau",
        "scored_on": "how little the required replica count moves across the "
                     "window: a long run at one level, with bucket-to-bucket "
                     "movement small enough that the level does not change",
        "field": "series.{width}.runs_above.above_p50.longest_run_buckets",
        "supporting_fields": [
            "series.{width}.relative_change.p50",
            "series.{width}.peak_to_mean",
        ],
        "degenerate_when": "the window is static because it is empty. A "
                           "stretch of zero demand holds still perfectly and "
                           "tests nothing about holding a level; that case "
                           "belongs to idle-to-active, which declares the "
                           "quiet stretch as the question",
        "two_sided_because": "a static family scored only on low movement "
                             "ranks an idle window top. The floor is a level "
                             "to hold, not only an absence of change",
    },
    {
        "name": "step-up",
        "extends_shape": "step",
        "scored_on": "a single upward transition between two levels, each "
                     "held either side of it, read from the bucket-to-bucket "
                     "relative-change distribution's upper tail against a "
                     "body that is otherwise quiet",
        # Reads the UPWARD half. Until 2026-12-23 this named
        # `relative_change.p99`, which is unsigned, and `step-down` named the
        # same field -- so the two families declared an identical clause set
        # and `classify` returned a multi-match refusal for any window
        # satisfying either. Story 9.15 measured the sign; this is the field
        # that makes the two families distinguishable at all.
        "field": "series.{width}.signed_change.rise_p99",
        "supporting_fields": [
            "series.{width}.signed_change.rise_p50",
            "series.{width}.signed_change.transitions_upward",
            "series.{width}.peak_shape.buckets_above_p99",
        ],
        "degenerate_when": "the transition is faster than provisioning can "
                           "follow, which measures the provisioning delay "
                           "rather than responsiveness to a step, or the "
                           "level either side is not held long enough for "
                           "the response to settle",
        "two_sided_because": "scored only on the size of the jump, the family "
                             "selects for instantaneous spikes; scored only "
                             "on the settle, it selects for ramps",
    },
    {
        "name": "step-down",
        "extends_shape": "step",
        "scored_on": "a single downward transition between two held levels, "
                     "read the same way as step-up and reported separately "
                     "because recovery is not the mirror of response",
        # Reads the DOWNWARD half, which is why it is no longer the same
        # declaration as `step-up`'s. "Recovery is not the mirror of
        # response" was always the stated reason for reporting the two
        # separately, and before the sign existed the component could not
        # honour it.
        "field": "series.{width}.signed_change.fall_p99",
        "supporting_fields": [
            "series.{width}.signed_change.fall_p50",
            "series.{width}.signed_change.transitions_downward",
            "series.{width}.minimum",
        ],
        "degenerate_when": "the step down lands at zero, making the window an "
                           "idle-to-active case in reverse rather than a "
                           "recovery to a lower level",
        "two_sided_because": "a recovery family that permits a landing at "
                             "zero scores an orderly shutdown as its best "
                             "case, which tests nothing about settling at a "
                             "new level",
    },
    {
        "name": "ramp",
        "extends_shape": "ramp",
        "scored_on": "sustained movement in one direction across many "
                     "buckets, each step small, read from a relative-change "
                     "body that is consistently non-zero without an "
                     "excursion-sized tail",
        # "Sustained movement in one direction" is a RUN of same-signed
        # transitions, and the declaration does not say which direction, so
        # the field is the direction-agnostic run: the longer of the two
        # sides, never their sum. The per-step magnitude stays a supporting
        # field, because a ramp is small steps AND a long run, and before
        # 2026-12-23 only the magnitude half was expressible.
        "field": "series.{width}.signed_change."
                 "longest_directional_run_transitions",
        "supporting_fields": [
            "series.{width}.signed_change.rise_p50",
            "series.{width}.signed_change.p50_directional_run_transitions",
            "series.{width}.peak_to_mean",
        ],
        "degenerate_when": "the ramp is so gradual that the required replica "
                           "count never changes -- a static window with a "
                           "slope -- or so steep that it is a step wearing a "
                           "ramp's name",
        "two_sided_because": "both ends collapse the family into a "
                             "neighbouring one, and only the pair of bounds "
                             "distinguishes gradual adaptation from either",
    },
    {
        "name": "burst",
        "extends_shape": "step",
        "scored_on": "a short excursion far above the window's own body that "
                     "returns to it, read from the peak against the high "
                     "percentile together with how many buckets carry the "
                     "excursion",
        "field": "series.{width}.peak_shape.peak_over_p99",
        "supporting_fields": [
            "series.{width}.peak_shape.buckets_above_p99",
            "series.{width}.peak_shape.peak_share_of_total",
            "series.{width}.peak_to_mean",
        ],
        "degenerate_when": "the excursion is one bucket, which is a sample "
                           "rather than a burst and cannot be followed at any "
                           "provisioning speed, or it is long enough to be "
                           "the window's new level, which makes it a step-up",
        "two_sided_because": "peak-to-mean alone cannot tell a one-bucket "
                             "spike from a sustained busy period: the "
                             "characterization measured 14.2 peak-to-mean on "
                             "a series where one bucket of 721 carried it, "
                             "which is why `peak_shape` exists and why this "
                             "family is scored on it rather than on the ratio",
    },
    {
        "name": "periodic",
        "extends_shape": "periodic cycle",
        "scored_on": "autocorrelation at a named calendar lag -- hourly, "
                     "daily or weekly -- where the series is long enough for "
                     "that lag to be tested at all",
        "field": "series.{width}.periodicity.lags",
        "supporting_fields": [
            "series.{width}.periodicity.periods_tested_seconds",
            "series.{width}.periodicity.strongest_named_period_seconds",
        ],
        "degenerate_when": "the period is shorter than provisioning can "
                           "follow, so the cycle is a fluctuation case, or "
                           "the window covers too few whole periods for the "
                           "repetition to be exploitable at all",
        "two_sided_because": "a family that rewards any detected periodicity "
                             "admits a sub-delay oscillation as its strongest "
                             "example, which is the fluctuation family's "
                             "question and not this one's",
        "note": "a lag the series cannot carry is reported as not tested with "
                "its reason, never as absent. The record's `lags` rows carry "
                "`tested` so a consumer can tell 'no periodicity' from 'not "
                "asked'",
    },
    {
        "name": "fluctuation",
        "extends_shape": "bounded random walk",
        "scored_on": "movement that is continual and bounded -- a "
                     "relative-change body that is substantial while the "
                     "window's overall range stays narrow -- so the demand "
                     "moves without going anywhere",
        "field": "series.{width}.relative_change.p90",
        "supporting_fields": [
            "series.{width}.relative_change.transitions_excluded_zero_previous",
            "series.{width}.peak_to_mean",
        ],
        "degenerate_when": "the movement crosses a band edge repeatedly, "
                           "making the window a thrash test rather than a "
                           "resistance test, or it is small enough that the "
                           "required replica count never moves and the family "
                           "is indistinguishable from static",
        "two_sided_because": "this family requires untrackable segments by "
                             "construction, so it is the one family a window "
                             "refused by the tracking gate is re-offered to; "
                             "scoring it only on movement would make every "
                             "such refusal an automatic admission here",
        "note": "the bucket-to-bucket statistic this family is scored on is "
                "the one carrying an unexplained disagreement between the "
                "measurement and the figure the spec's Assumptions state. "
                "That disagreement blocks fitting a volatility parameter to "
                "the distribution; it does not block naming the distribution "
                "as what this family is read from, which is all this artifact "
                "does. Any later work that turns this field into a number "
                "must clear the dependency first",
    },
    {
        "name": "idle-to-active",
        "extends_shape": "plateau",
        "scored_on": "a genuinely quiet stretch followed by a return to "
                     "demand, read from the length of the runs of empty "
                     "buckets together with the fraction of the window they "
                     "cover",
        "field": "series.{width}.idle_runs.longest_run_buckets",
        "supporting_fields": [
            "series.{width}.zero_bucket_fraction",
            "series.{width}.zero_buckets",
            "series.{width}.relative_change.transitions_excluded_zero_previous",
        ],
        "degenerate_when": "the quiet stretch is unobserved rather than "
                           "measured. A coverage gap is absence of "
                           "measurement and a covered bucket recording no "
                           "demand is measured zero demand; a window built "
                           "from the first manufactures an idle period the "
                           "trace never showed",
        "two_sided_because": "this is the only family under which a quiet "
                             "stretch is the declared question rather than "
                             "filler, so it is the family most exposed to a "
                             "filled gap being mistaken for its subject. The "
                             "component's 'a missing observation is never an "
                             "observed zero' convention is load-bearing here "
                             "rather than incidental",
    },
    {
        "name": "saturation",
        "extends_shape": "plateau",
        "scored_on": "demand above the replica ceiling, which is the point "
                     "at which added replicas stop reducing the shortfall",
        "field": None,
        "gap": {
            "why": "the ceiling is a measured capacity figure and no "
                   "capacity ladder exists. The characterization records "
                   "carry demand, not demand against capacity, so no field "
                   "in them can express 'above the ceiling'",
            "needs": "the capacity ladder as a hashed calibration record, "
                     "which is outside this spec. Until it exists, a window "
                     "cannot be scored for this family from the records "
                     "alone",
            "consequence": "declared and unfillable from real traces today. "
                           "No scenario is required to exercise every "
                           "behaviour, so the family stays in the vocabulary "
                           "rather than being dropped and re-invented later",
        },
        "degenerate_when": "the ceiling is assumed rather than measured, "
                           "which turns the family into a statement about "
                           "the assumption",
        "two_sided_because": "a saturation window that never reaches the "
                             "ceiling tests nothing, and one that never "
                             "leaves it tests only the ceiling; both bounds "
                             "are needed and neither can be written down "
                             "before the ladder exists",
    },
    {
        "name": "mixed-real",
        "extends_shape": "bounded random walk",
        "scored_on": "production-like composition: more than one of the "
                     "behaviours above occurring in sequence within one "
                     "window, as a real trace presents them",
        "field": None,
        "gap": {
            "why": "composition is a property of a sequence of segments, and "
                   "no segment labelling exists yet. The records describe "
                   "each series as a whole, so no single field can say "
                   "'these behaviours, in this order'",
            "needs": "the per-bucket segment labels and change-point "
                     "annotation the scenario schema carries, which the "
                     "extraction story produces",
            "consequence": "declared and unfillable from the records alone "
                           "today. Unlike saturation this needs no external "
                           "measurement, only a later story's own output",
        },
        "degenerate_when": "the composition is a concatenation of unrelated "
                           "segments with no transition between them, which "
                           "is several scenarios in one file rather than a "
                           "production-like one",
        "two_sided_because": "scored only on how many behaviours appear, the "
                             "family rewards stitching; scored only on "
                             "smoothness, it rewards a single behaviour "
                             "wearing a composite label",
    },
]


# ---------------------------------------------------------------------------
# The leakage-split axis
# ---------------------------------------------------------------------------
#
# Assigning splits after windows are cut lets two windows be extracted and only
# then found to overlap. A 09:00-10:00 tuning window and a 09:15-10:15 held-out
# window are different files sharing 45 minutes of the same data: both content
# hashes are honest and neither reveals the overlap. The axis therefore has to
# make the overlapping pair unproducible, not detectable.

AXIS_RULE = (
    "Windows from one source are drawn on that source's declared axis -- a "
    "day, a day file, or an entity -- and never on the bucket, so two windows "
    "sharing source data cannot be produced in the first place. The axis is "
    "chosen per source from what its committed record supports, in this "
    "order: a record carrying its own day structure uses the day; a record "
    "carrying a wall clock uses the day derived from its epoch and span; a "
    "record carrying file structure but no wall clock uses the file; a record "
    "whose span is shorter than two guard bands cannot carry a temporal axis "
    "at all and uses the entity, if it has entities. Each row names the "
    "record field that chose it."
)

GUARD_BAND_RULE = (
    "Windows from one source are separated by a guard band of at least one "
    "diurnal period, because adjacent windows of an autocorrelated trace are "
    "near-duplicates. The band is expressed in units of the axis itself: for "
    "a day axis, whole days; for a day-file axis, whole files, and one file "
    "is one diurnal period. A source with no wall clock has no hours to "
    "express a band in, which is why the unit is the axis and not the clock."
)

ENTITY_AXIS_LIMITATION = (
    "An entity axis does not provide temporal disjointness. Two windows drawn "
    "on different entities of the same source share that source's wall-clock "
    "interval, so they are disjoint on the entity axis and on no other. Where "
    "a source's axis is the entity, temporal disjointness is **not claimed** "
    "for it, and the split-assignment story records that as a stated "
    "limitation rather than enforcing a property that does not hold."
)

# How many guard bands a span must hold before a temporal axis is possible at
# all: one for each side of a single interior boundary. A span shorter than
# this cannot carry two windows separated by a band, which is an arithmetic
# fact about the span and not a threshold anyone chose -- the guard band's own
# length is the diurnal period the rule above names.
MINIMUM_GUARD_BANDS_FOR_A_TEMPORAL_AXIS = 2
DIURNAL_PERIOD_SECONDS = 86400


# ---------------------------------------------------------------------------
# Reading the committed records
# ---------------------------------------------------------------------------

def load_records(directory=RECORDS_DIR):
    """Every committed characterization record, keyed by trace."""
    if not os.path.isdir(directory):
        raise Refusal(
            "%s does not exist, so there are no committed records to derive "
            "the split axis from. Generate them with characterize.py"
            % directory)
    records = {}
    for name in sorted(os.listdir(directory)):
        if not name.endswith(".json"):
            continue
        with open(os.path.join(directory, name), encoding="utf-8") as handle:
            record = json.load(handle)
        records[record["trace_key"]] = record
    if not records:
        raise Refusal("%s holds no .json records" % directory)
    return records


def dig(node, path):
    """Resolve a dotted field path against a record, or None.

    Same helper shape characterize.py uses, so a field path written here reads
    against a record exactly as it reads in the report.
    """
    for part in path.split("."):
        if isinstance(node, dict) and part in node:
            node = node[part]
        elif isinstance(node, list):
            try:
                node = node[int(part)]
            except (ValueError, IndexError):
                return None
        else:
            return None
    return node


def widths(record):
    """A record's series widths, finest first, numerically."""
    return sorted(record.get("series", {}), key=lambda name: int(name[:-1]))


def usable(value):
    """Whether a resolved field carries something a criterion could read.

    A present key is not the same as a usable measurement. An empty list, or a
    list of rows that all say `tested: false`, resolves in the sense that the
    key is there and in no sense a later criterion can use: the vocabulary
    promises a field where the measurement "demonstrably exists", and a
    recorded refusal to measure is not that.
    """
    if value is None:
        return False
    if isinstance(value, list):
        if not value:
            return False
        rows = [v for v in value if isinstance(v, dict) and "tested" in v]
        if rows and not any(row["tested"] for row in rows):
            return False
    return True


def resolve_field(records, path):
    """Which traces carry this field path usably, at which width.

    A path may carry `{width}`, which stands for whichever series width the
    record holds: the vocabulary names a statistic, not a resolution, and the
    resolution a window is cut at is the extraction story's to pick.
    """
    found = []
    for key in sorted(records):
        record = records[key]
        if "{width}" not in path:
            if usable(dig(record, path)):
                found.append({"trace_key": key, "resolved_as": path})
            continue
        for width in widths(record):
            concrete = path.replace("{width}", width)
            value = dig(record, concrete)
            if usable(value):
                entry = {"trace_key": key, "resolved_as": concrete}
                detail = resolution_detail(value)
                if detail:
                    entry["detail"] = detail
                found.append(entry)
    return found


def resolution_detail(value):
    """What a resolved field actually carries, where "present" understates it.

    A list of rows carrying `tested` resolves as soon as one of them is true,
    which is correct -- that row is a measurement -- but a criterion written
    against the field needs to know the rest were refused and why. Reporting
    the split here keeps the resolution honest without excluding a trace that
    genuinely measured one of the periods.
    """
    if not isinstance(value, list):
        return None
    rows = [v for v in value if isinstance(v, dict) and "tested" in v]
    if not rows:
        return None
    tested = [r.get("period_seconds") for r in rows if r["tested"]]
    not_tested = [r.get("period_seconds") for r in rows if not r["tested"]]
    if not not_tested:
        return None
    return {
        "tested": tested,
        "not_tested": not_tested,
        "what_this_means": "this trace carries the field, and some of what "
                           "the field can report was not measurable on it. A "
                           "criterion written against the untested part would "
                           "be reading a recorded refusal, not a measurement",
    }


# ---------------------------------------------------------------------------
# Deriving the per-trace axis table
# ---------------------------------------------------------------------------

def axis_for(key, record):
    """One row of the split-axis table, derived from the record alone."""
    row = {"trace_key": key}

    if not record.get("decoded", True):
        # The record carries this under `not_decoded`. A default here would
        # ship "the record states the reason" in place of the reason, which is
        # exactly the blank the README promises an undecoded trace never is --
        # so there is no default: a record without one is refused.
        reason = dig(record, "not_decoded.reason")
        if not reason:
            raise Refusal(
                "%s is recorded as not decoded and its record carries no "
                "not_decoded.reason, so the axis row would have no reason in "
                "it. An undecoded trace is a row with a reason, never a blank"
                % key)
        row.update({
            "axis": "none",
            "chosen_by": "not_decoded.reason",
            "guard_band_unit": None,
            "temporal_disjointness": "not applicable",
            "why": "the trace is not decoded, so there is no series to draw "
                   "an axis on. %s" % sentence(reason.rstrip(".")) + ".",
        })
        return row

    series = record.get("series", {})
    if not series:
        raise Refusal(
            "%s is recorded as decoded and carries no series, so no axis can "
            "be derived and none may be guessed" % key)

    finest = widths(record)[0]
    span_seconds = dig(record, "series.%s.span_seconds" % finest)
    epoch = dig(record, "series.%s.first_bucket_epoch_utc" % finest)
    if span_seconds is None:
        # Without a span the guard-band arithmetic below cannot run, so a
        # temporal axis would be granted without the test that qualifies one.
        raise Refusal(
            "%s is decoded and its finest series (%s) carries no "
            "span_seconds, so the guard-band arithmetic cannot run and a "
            "temporal axis cannot be qualified. An axis granted without that "
            "test is the thing this derivation exists to prevent"
            % (key, finest))
    day_structure = record.get("day_structure")
    entities = dig(record, "per_entity.entities_total")

    # A span shorter than two guard bands cannot hold two windows separated by
    # one, whatever else the record carries. This is checked before any
    # temporal axis is offered, because it is the condition that disqualifies
    # one rather than a preference between axes.
    needed = (MINIMUM_GUARD_BANDS_FOR_A_TEMPORAL_AXIS
              * DIURNAL_PERIOD_SECONDS)
    if span_seconds < needed:
        if not entities:
            raise Refusal(
                "%s spans %d s, under the %d s that two guard bands of one "
                "diurnal period need, and carries no entities, so it "
                "supports no split axis at all. A source that can supply "
                "only one window is a decision for the split-assignment "
                "story, not something this tool may invent an axis for"
                % (key, span_seconds, needed))  # refusal text, not artifact
        row.update({
            "axis": "entity",
            "chosen_by": "series.%s.span_seconds" % finest,
            "span_seconds": span_seconds,
            "two_guard_bands_seconds": needed,
            "entities": entities,
            "guard_band_unit": "entity",
            "temporal_disjointness": "not claimed",
            "why": "the span is shorter than two guard bands of one diurnal "
                   "period -- both figures are fields of this row -- so no "
                   "temporal axis is possible at all: the arithmetic rules "
                   "one out rather than a preference between axes. The axis "
                   "is therefore the entity. %s" % ENTITY_AXIS_LIMITATION,
        })
        return row

    if day_structure and day_structure.get("day_numbers"):
        # One condition decides the unit and the sentence about it. Driving
        # the unit off `row_label` and the sentence off the epoch let a record
        # with a provider date and no clock claim files, and a day-file record
        # that gained a clock lose the sentence while keeping the file axis.
        per_file_minutes = day_structure.get("minutes_per_day_file")
        is_file_axis = per_file_minutes is not None
        if is_file_axis:
            # "one file is one diurnal period" is the claim the guard band
            # rests on, so it is read from the record rather than asserted.
            # A provider shipping shorter files would make it false.
            if per_file_minutes * 60 != DIURNAL_PERIOD_SECONDS:
                raise Refusal(
                    "%s's day files carry %d minutes each, which is not one "
                    "diurnal period, so a guard band of one file is not a "
                    "guard band of one diurnal period. The rule cannot be "
                    "restated for this source without measuring what a file "
                    "is worth" % (key, per_file_minutes))
            unit = "day file"
            why = ("the record carries its own day-file structure, counted in "
                   "this row's units field, which is the axis the provider "
                   "itself cuts on. Each file covers one diurnal period -- "
                   "read from the record, not assumed -- so a guard band of "
                   "one file is a guard band of one diurnal period, which is "
                   "what lets this source keep a temporal axis without a "
                   "wall clock")
        else:
            unit = "day"
            why = ("the record carries its own day structure, counted in this "
                   "row's units field, which is the axis the provider itself "
                   "cuts on")
        row.update({
            "axis": "day_file" if is_file_axis else "day",
            "chosen_by": ("day_structure.minutes_per_day_file" if is_file_axis
                          else "day_structure.day_numbers"),
            "units_available": day_structure["day_numbers"],
            "guard_band_unit": unit,
            "has_wall_clock": epoch is not None,
            "temporal_disjointness": "claimed",
            "why": why,
        })
        return row

    if epoch is not None and span_seconds:
        row.update({
            "axis": "day",
            "chosen_by": "series.%s.first_bucket_epoch_utc" % finest,
            "span_seconds": span_seconds,
            "units_available": span_seconds // DIURNAL_PERIOD_SECONDS,
            "guard_band_unit": "day",
            "temporal_disjointness": "claimed",
            "why": "the record carries a wall clock and a span, both fields "
                   "of this row, so the day is derived from the epoch rather "
                   "than taken from a day table the record does not have",
        })
        return row

    if entities:
        row.update({
            "axis": "entity",
            "chosen_by": "per_entity.entities_total",
            "entities": entities,
            "guard_band_unit": "entity",
            "temporal_disjointness": "not claimed",
            "why": "the record carries neither a day structure nor a wall "
                   "clock, so no temporal axis can be drawn. %s"
                   % ENTITY_AXIS_LIMITATION,
        })
        return row

    raise Refusal(
        "%s is decoded but carries no day structure, no wall clock and no "
        "entities, so no axis can be derived from it and none may be "
        "assumed" % key)


def axis_table(records):
    return [axis_for(key, records[key]) for key in sorted(records)]


# ---------------------------------------------------------------------------
# Building and registering the artifact
# ---------------------------------------------------------------------------

def check_family_names():
    """The ten names, exactly, or a refusal naming the departure."""
    declared = [family["name"] for family in FAMILIES]
    if len(declared) != len(set(declared)):
        raise Refusal("the vocabulary declares a duplicate family name: %r"
                      % declared)
    outside = [name for name in declared if name not in CAP4_FAMILIES]
    if outside:
        raise Refusal(
            "the vocabulary declares %s, which the spec's family clause does "
            "not name. The ten are fixed: %s"
            % (", ".join(repr(n) for n in outside), ", ".join(CAP4_FAMILIES)))
    missing = [name for name in CAP4_FAMILIES if name not in declared]
    if missing:
        raise Refusal(
            "the vocabulary is missing %s. All ten are declared or none is: a "
            "family dropped here is a family a later story invents a label for"
            % ", ".join(repr(n) for n in missing))


def build_families(records):
    """Each family, with its declared field resolved against the records."""
    check_family_names()
    out = []
    for family in FAMILIES:
        entry = {
            "name": family["name"],
            "extends_shape": family["extends_shape"],
            "scored_on": family["scored_on"],
            "degenerate_when": family["degenerate_when"],
            "two_sided_because": family["two_sided_because"],
        }
        if family.get("note"):
            entry["note"] = family["note"]

        if family["field"] is None:
            entry["field"] = None
            entry["declared_gap"] = family["gap"]
            out.append(entry)
            continue

        entry["field"] = family["field"]
        resolved = resolve_field(records, family["field"])
        if not resolved:
            raise Refusal(
                "family %r is scored on %r, which resolves in no committed "
                "record. A criterion cannot later name a source measurement "
                "that is not there: either the field path is wrong or the "
                "family belongs in the declared-gap form with the reason"
                % (family["name"], family["field"]))
        entry["field_resolves_in"] = resolved
        supporting = []
        for path in family.get("supporting_fields", []):
            found = resolve_field(records, path)
            if not found:
                raise Refusal(
                    "family %r names supporting field %r, which resolves in "
                    "no committed record" % (family["name"], path))
            supporting.append({"field": path,
                               "resolves_in_traces": sorted(
                                   {r["trace_key"] for r in found})})
        if supporting:
            entry["supporting_fields"] = supporting
        out.append(entry)
    return out


def build(records):
    """The whole declaration, before its hash is attached."""
    return {
        "schema_version": SCHEMA_VERSION,
        "what_this_is":
            "the workload family vocabulary and the leakage-split axis, "
            "declared as one artifact and fixed before any window is cut or "
            "any shape generated. It declares and derives; it sets no "
            "threshold, classifies nothing, and admits nothing",
        "declares_no_thresholds":
            "no number in this artifact is a threshold. The counts and spans "
            "here are properties the committed records already measured, and "
            "the one arithmetic constant -- two guard bands to a temporal "
            "axis -- follows from the guard-band rule rather than being "
            "chosen. What a behaviour must clear is "
            "`classification.py`'s to set (Story 9.13), which declares all "
            "ten families as clause sets. CORRECTED 2026-12-23: this read "
            "`the window-admission story's to set`, which was never true -- "
            "Story 9.4 IS that story and its frozen Never-list excluded "
            "classifying a window, so until 9.13 the family boundary was "
            "owned by no story at all. The correction waited for Story "
            "9.15's relocation of the upstream hashes out of a scenario's "
            "hashed body, which is what made moving this artifact's hash "
            "cost one --stamp instead of a hand rebuild of 49 vectors",
        "family_vocabulary": {
            "source": "the spec's CAP-4 family clause; the ten names are "
                      "fixed there and this artifact refuses any departure "
                      "from them",
            "extends": list(AD27_SHAPES),
            "every_family_names_a_field":
                "each family names the committed record field its behaviour "
                "is read from, so a later criterion can attach a threshold "
                "to something that demonstrably exists. A family whose "
                "behaviour has no field yet is a declared gap carrying what "
                "would have to exist, never a prose-only family",
            "width_placeholder":
                "a field path containing {width} stands for whichever series "
                "width the record holds: the vocabulary names a statistic, "
                "not a resolution, and the resolution a window is cut at is "
                "the extraction story's to pick",
            "no_scenario_exercises_every_behaviour":
                "declared by the spec's family clause, and the reason a "
                "family unfillable from today's records stays in the "
                "vocabulary rather than being dropped and re-invented",
            "families": build_families(records),
        },
        "split_axis": {
            "why_before_extraction":
                "assigning splits after windows are cut lets two windows be "
                "extracted and only then found to overlap. A 09:00-10:00 "
                "tuning window and a 09:15-10:15 held-out window are "
                "different files sharing 45 minutes of the same data: both "
                "content hashes are honest and neither reveals the overlap. "
                "The axis makes the overlapping pair unproducible, not "
                "detectable",
            "rule": AXIS_RULE,
            "guard_band": GUARD_BAND_RULE,
            "entity_axis_limitation": ENTITY_AXIS_LIMITATION,
            "minimum_guard_bands_for_a_temporal_axis":
                MINIMUM_GUARD_BANDS_FOR_A_TEMPORAL_AXIS,
            "diurnal_period_seconds": DIURNAL_PERIOD_SECONDS,
            "coverage_gaps_bind_the_axis":
                "a missing observation is never an observed zero, so a "
                "window spanning a coverage gap is refused or cut elsewhere "
                "and never interpolated across. The component README states "
                "the convention and every record carries its own coverage, "
                "so a later tool can check this rather than assume it",
            "enforcement":
                "this artifact declares the axis and derives the table. The "
                "checker that refuses a violating window pair belongs with "
                "the tools that produce the pairs -- extraction and split "
                "assignment -- not here",
            "the_table_is_not_a_candidate_list":
                "every held record gets a row, whatever role it carries. An "
                "axis says how this source would be split if it were split; "
                "it does not say the source supplies windows. Role is read "
                "from characterization/<trace-key>.json and is deliberately "
                "absent here, because carrying it would make this artifact a "
                "second place a role is stated. A consumer selecting sources "
                "reads the role there and the axis here",
            "per_trace": axis_table(records),
        },
    }


def canonical(declaration):
    """The bytes the content hash is taken over.

    Sorted keys and a fixed separator, so the hash is a function of the
    declaration's content and not of how it happened to be serialized.
    """
    return json.dumps(declaration, sort_keys=True, ensure_ascii=False,
                      separators=(",", ":")).encode("utf-8")


def content_hash(declaration):
    return hashlib.sha256(canonical(declaration)).hexdigest()


def register(declaration):
    """Attach the registration block: one artifact, one hash.

    The hash is taken over the declaration *without* this block, which is what
    makes it recomputable from the artifact itself: a reader strips
    `registration`, hashes what is left, and compares.
    """
    digest = content_hash(declaration)
    registered = dict(declaration)
    registered["registration"] = {
        "content_sha256": digest,
        "covers": "both declarations. They are fixed together because a "
                  "consumer that reads the vocabulary must know which "
                  "version of the axis it was fixed against; two "
                  "independently versioned halves would allow exactly the "
                  "skew registration exists to prevent",
        "hashed_over": "this artifact with the `registration` block removed, "
                       "serialized with sorted keys and no insignificant "
                       "whitespace. Strip the block, hash what is left, "
                       "compare",
        "derived_from": "the committed characterization records under "
                        "characterization/, which is why check-profiles can "
                        "rebuild and compare this artifact without the "
                        "source archives",
    }
    return registered


def verify_registration(registered):
    """Recompute the hash and report both, never only one."""
    if "registration" not in registered:
        raise Refusal("the artifact carries no registration block, so its "
                      "content hash cannot be checked")
    block = registered["registration"]
    if "content_sha256" not in block:
        raise Refusal("the registration block carries no content_sha256, so "
                      "there is no stated hash to compare against")
    stated = block["content_sha256"]
    stripped = {k: v for k, v in registered.items() if k != "registration"}
    recomputed = content_hash(stripped)
    return stated, recomputed, stated == recomputed


# ---------------------------------------------------------------------------
# The threshold check
# ---------------------------------------------------------------------------
#
# This story declares and must not threshold. A numeric comparison written into
# a family's declaration is the failure mode, and it is easy to commit by
# accident while describing a behaviour. The check reads the artifact's own
# prose rather than this file, so it also catches a number that arrives via a
# record field.

THRESHOLD_SHAPES = [
    (r"(?:at least|at most|no (?:more|less|fewer) than|minimum of|maximum of|"
     r"greater than|less than|above|below|exceeds?|under|over)\s+"
     r"(?:a\s+|an\s+|the\s+)?[-+]?\d",
     "a numeric bound stated in words"),
    (r"[<>]=?\s*[-+]?\d", "a numeric comparison"),
    (r"\b\d+(?:\.\d+)?\s*%", "a percentage"),
    (r"\bfraction of\s+(?:at least|at most)?\s*[-+]?0?\.\d",
     "a fractional bound"),
]

# Numbers the artifact may legitimately carry: they are measured properties of
# the records or restatements of the guard-band rule, not thresholds anyone
# chose. Each is listed with why, so an exemption is a decision on the record.
THRESHOLD_CHECK_EXEMPT_KEYS = {
    "minimum_guard_bands_for_a_temporal_axis":
        "the arithmetic consequence of the guard-band rule -- one band each "
        "side of one interior boundary -- not a chosen figure",
    "diurnal_period_seconds":
        "the length of a day, restated so the rule is machine-readable",
    "schema_version": "a version, not a measurement",
    "units_available": "a count the committed record already measured",
    "entities": "a count the committed record already measured",
    "span_seconds":
        "the span the committed record already measured, restated in the row "
        "so the prose can refer to it without quoting a digit",
    "two_guard_bands_seconds":
        "the guard-band rule's own arithmetic -- two diurnal periods -- "
        "restated per row so the comparison that chose the axis is legible "
        "rather than hidden in the tool",
    "content_sha256": "a digest",
    "tested":
        "named calendar periods the committed record reports as measured on "
        "that trace -- hourly, daily, weekly in seconds, the same class as "
        "diurnal_period_seconds and not a figure chosen here",
    "not_tested":
        "named calendar periods the committed record reports as not "
        "measurable on that trace, with its own stated reason. Reported so a "
        "criterion is not written against a recorded refusal",
}


def iter_prose(node, path="", exempt=THRESHOLD_CHECK_EXEMPT_KEYS):
    """Every string in the artifact that is not an exempt field's value."""
    if isinstance(node, dict):
        for key, value in node.items():
            if key in exempt:
                continue
            yield from iter_prose(value, "%s.%s" % (path, key) if path else key,
                                  exempt)
    elif isinstance(node, list):
        for index, value in enumerate(node):
            yield from iter_prose(value, "%s[%d]" % (path, index), exempt)
    elif isinstance(node, str):
        yield path, node


def check_no_numeric_leaves(registered, exempt=None):
    """A threshold stored as a number, not written into prose.

    `check_no_thresholds` reads strings, so `{"minimum_buckets": 240}` was
    invisible to it while three documents asserted that any numeric bound
    written into the declaration fails the gate. The exempt-key table is what
    makes this checkable: a number under a named key is a count the records
    already measured, and a number under any other key is a figure somebody
    chose.
    """
    if exempt is None:
        exempt = THRESHOLD_CHECK_EXEMPT_KEYS
    errors = []
    for path, value in iter_numbers(registered, exempt=exempt):
        errors.append(
            "%s carries the bare number %r under a key this artifact does "
            "not exempt. A figure a later story must clear is that story's "
            "to set; a count this one reports must be listed in "
            "THRESHOLD_CHECK_EXEMPT_KEYS with the reason it is a measurement "
            "rather than a bound" % (path, value))
    return errors


def iter_numbers(node, path="", exempt=THRESHOLD_CHECK_EXEMPT_KEYS):
    """Every int or float in the artifact under a non-exempt key."""
    if isinstance(node, dict):
        for key, value in node.items():
            if key in exempt:
                continue
            yield from iter_numbers(value,
                                    "%s.%s" % (path, key) if path else key,
                                    exempt)
    elif isinstance(node, list):
        for index, value in enumerate(node):
            yield from iter_numbers(value, "%s[%d]" % (path, index), exempt)
    elif isinstance(node, bool):
        return
    elif isinstance(node, (int, float)):
        yield path, node


def check_no_thresholds(registered):
    """SPEC boundary: this story declares; it does not threshold."""
    errors = check_no_numeric_leaves(registered)
    for path, text in iter_prose(registered):
        for pattern, what in THRESHOLD_SHAPES:
            match = re.search(pattern, text, re.IGNORECASE)
            if match:
                errors.append(
                    "%s carries %s (%r), which this story's boundary forbids: "
                    "the numeric threshold a behaviour must clear belongs to "
                    "`classification.py` (Story 9.13). Describe the "
                    "behaviour and name the field; let that tool attach the "
                    "number"
                    % (path, what, match.group(0).strip()))
                break
    return errors


# ---------------------------------------------------------------------------
# The generated document
# ---------------------------------------------------------------------------

GENERATED_BANNER = (
    "<!-- Generated by vocabulary.py from vocabulary.json. Do not edit by "
    "hand: check-profiles re-renders this file and fails on any difference, "
    "and re-running the tool overwrites it. -->")


def sentence(text):
    """Upper-case the first character only.

    The stdlib's own title-casing helper lower-cases everything after it,
    which mangles a stored clause the moment it contains a second sentence or
    a proper noun. Same helper characterize.py uses, for the same reason.
    """
    return text[:1].upper() + text[1:] if text else text


def cell(value):
    if value is None:
        return "—"
    if isinstance(value, bool):
        return "yes" if value else "no"
    return "`%s`" % value


def escape(text):
    return text.replace("|", "\\|")


def table(headers, rows):
    lines = ["| " + " | ".join(escape(h) for h in headers) + " |",
             "|" + "---|" * len(headers)]
    for row in rows:
        lines.append("| " + " | ".join(escape(str(c)) for c in row) + " |")
    return lines


def render(registered):
    reg = registered["registration"]
    vocab = registered["family_vocabulary"]
    axis = registered["split_axis"]

    lines = [GENERATED_BANNER, "",
             "# Family vocabulary and the split axis", "",
             sentence(registered["what_this_is"]) + ".", "",
             "Content hash `%s`, over %s" % (reg["content_sha256"],
                                             reg["hashed_over"]) + ".", "",
             "**This artifact declares no thresholds.** "
             + sentence(registered["declares_no_thresholds"]) + ".", "",
             "## The ten families", "",
             sentence(vocab["every_family_names_a_field"]) + ".", "",
             sentence(vocab["width_placeholder"]) + ".", "",
             "They extend " + ", ".join("`%s`" % s for s in vocab["extends"])
             + ". " + sentence(vocab["no_scenario_exercises_every_behaviour"
                            ]) + ".", ""]

    rows = []
    for family in vocab["families"]:
        entries = family.get("field_resolves_in", [])
        traces = {entry["trace_key"] for entry in entries}
        rows.append([
            "`%s`" % family["name"],
            "`%s`" % family["extends_shape"],
            ("`%s`" % family["field"]) if family["field"]
            else "**declared gap**",
            len(traces) if entries else "—",
            len(entries) if entries else "—",
        ])
    lines += table(["Family", "Extends", "Scored on the field", "Traces",
                    "Resolutions"], rows)
    lines += ["",
              "**Traces** counts distinct traces; **Resolutions** counts "
              "trace-and-width pairs, so a trace measured at two widths "
              "contributes two. Neither column says a trace *is* a member of "
              "the family -- only that the field the family is read from is "
              "carried there.", ""]

    for family in vocab["families"]:
        lines += ["### `%s`" % family["name"], "",
                  "**Scored on.** " + sentence(family["scored_on"]) + ".",
                  ""]
        if family["field"]:
            carried = sorted({r["trace_key"]
                              for r in family["field_resolves_in"]})
            lines += ["**Field.** `%s`, which resolves in %s."
                      % (family["field"],
                         ", ".join("`%s`" % t for t in carried)), ""]
            if family.get("supporting_fields"):
                lines += ["Supporting: "
                          + "; ".join("`%s`" % s["field"]
                                      for s in family["supporting_fields"])
                          + ".", ""]
        else:
            gap = family["declared_gap"]
            lines += ["**Declared gap.** No field in the record schema "
                      "expresses this behaviour. " + sentence(gap["why"])
                      + ". Needs: " + gap["needs"] + ". "
                      + sentence(gap["consequence"]) + ".", ""]
        lines += ["**Degenerate when.** "
                  + sentence(family["degenerate_when"]) + ".", "",
                  "**Two-sided because.** "
                  + sentence(family["two_sided_because"]) + ".", ""]
        if family.get("note"):
            lines += ["**Note.** " + sentence(family["note"]) + ".", ""]

    lines += ["## The split axis", "",
              sentence(axis["why_before_extraction"]) + ".", "",
              "**Rule.** " + axis["rule"], "",
              "**Guard band.** " + axis["guard_band"], "",
              "**Entity axis.** " + axis["entity_axis_limitation"], "",
              "**Coverage gaps.** "
              + sentence(axis["coverage_gaps_bind_the_axis"]) + ".", "",
              "**Enforcement.** " + sentence(axis["enforcement"]) + ".", "",
              "### Per-trace axis", "",
              "Each row is derived from that trace's committed record, and "
              "names the field that chose it.", ""]

    rows = []
    for row in axis["per_trace"]:
        rows.append([
            "`%s`" % row["trace_key"],
            "`%s`" % row["axis"],
            cell(row.get("chosen_by")),
            cell(row.get("units_available") or row.get("entities")),
            cell(row.get("guard_band_unit")),
            row["temporal_disjointness"],
        ])
    lines += table(["Trace key", "Axis", "Chosen by", "Units", "Band unit",
                    "Temporal disjointness"], rows)
    lines += [""]
    for row in axis["per_trace"]:
        lines += ["- `%s`: %s" % (row["trace_key"], row["why"].rstrip(".")
                                  + ".")]
    lines += [""]
    return "\n".join(lines) + "\n"


# ---------------------------------------------------------------------------
# Entry point
# ---------------------------------------------------------------------------

def main(argv=None):
    parser = argparse.ArgumentParser(
        description="Declare the family vocabulary and the split axis.")
    parser.add_argument("--records", default=RECORDS_DIR)
    parser.add_argument("--artifact", default=ARTIFACT)
    parser.add_argument("--document", default=DOCUMENT)
    parser.add_argument("--check", action="store_true",
                        help="rebuild and compare instead of writing")
    args = parser.parse_args(argv)

    try:
        records = load_records(args.records)
        registered = register(build(records))
    except Refusal as refusal:
        print("REFUSED: %s" % refusal, file=sys.stderr)
        return 1

    errors = check_no_thresholds(registered)
    if errors:
        for error in errors:
            print("REFUSED: %s" % error, file=sys.stderr)
        return 1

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
                print("STALE: %s does not match what the tool builds from the "
                      "records; re-run without --check" % path,
                      file=sys.stderr)
                ok = False
        if ok:
            print("registered %s" % registered["registration"][
                "content_sha256"])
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
