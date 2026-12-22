#!/usr/bin/env python3
"""compile.py -- one validated scenario file down to one `stages:` profile.

Story 9.9, CAP-7. A scenario carries demand in replica-capacity units; the
profile runner this repository already ships accepts a `stages:` profile in
absolute requests per second. Nothing turned one into the other, so no
scenario could be replayed. This tool is that conversion, and nothing else.

It is a PURE FUNCTION of the scenario file. Absolute req/s comes from the
scenario's own `anchoring.source_counts_per_capacity_unit` -- the anchor that
already carries the capacity table's contribution, which is exactly what keeps
compilation a function of the file rather than of whatever table happens to be
on disk. The same scenario compiles byte for byte the same way, in this
language or another.

Four things are deliberately NOT here.

*   A second validator. `scenario_schema.validate` is the only one; this tool
    imports it and lets its refusals through unchanged, carrying the schema's
    own key rather than re-reporting them under one of this tool's.
*   A second definition of the pacing floors. The three floors are the ones
    `trace-replay/gen-trace.py` already pins -- the per-request interval, the
    100 ms wake period, and the two composed -- loaded by path and CALLED, not
    restated. A floor restated here could drift from the runner's own
    predicate, and then the two would answer different questions.
*   An invented rate, floor threshold or per-pod capacity figure. Every number
    emitted is read out of the scenario or refused.
*   A change to the runner. If a compiled scenario is something the runner
    cannot carry, that is a finding reported upward for the runner's own spec,
    not a workaround applied here. One of the three committed accepted vectors
    is uncompilable for exactly that reason; see `bucket_carries_no_demand`.

Usage:
    python3 -I compile.py golden/accept-worldcup98-day10360-lookup-gap.json
    python3 -I compile.py <scenario.json> -o <profile.yaml>
"""

import argparse
import importlib.util
import os
import sys
from decimal import Decimal
from fractions import Fraction

HERE = os.path.dirname(os.path.abspath(__file__))
if HERE not in sys.path:                       # `-I` drops the script's own dir
    sys.path.insert(0, HERE)

import scenario_schema                          # noqa: E402

BENCHMARK = os.path.dirname(HERE)
GEN_TRACE = os.path.join(BENCHMARK, "trace-replay", "gen-trace.py")

# The component's existing refusal, imported rather than redeclared: a schema
# refusal and a compiler refusal are the same kind of event to a caller, and
# the keys are what tell them apart. `scenario_schema.REFUSAL_KEYS` is NOT
# extended -- see COMPILER_REFUSAL_KEYS below.
Refusal = scenario_schema.Refusal


def _load_floor_definitions(path=None):
    """`gen-trace.py`'s floor predicates, loaded by path.

    The filename is hyphenated, so it is not importable by name. Loading it is
    the point: `floors()` there is the definition `cmd/profile-runner`'s
    `warnShortStages` is matched against, including the suppression rule that
    makes the composed floor a different question from the other two. A second
    copy here would be a second definition.
    """
    target = path or GEN_TRACE
    if not os.path.exists(target):
        raise Refusal("the_floor_definitions_are_not_readable",
                      "%s does not exist. The three pacing floors are read "
                      "from it, never restated here, so there is nothing to "
                      "check a stage against" % target)
    spec = importlib.util.spec_from_file_location("gen_trace_floors", target)
    module = importlib.util.module_from_spec(spec)
    try:
        spec.loader.exec_module(module)
    except Exception as exc:                   # a broken file, not a missing one
        # Deliberately broad: anything the import raises -- a SyntaxError, an
        # ImportError, a failure in its own module body -- leaves this tool
        # with no floor definitions, which is the one fact a caller needs and
        # the one this key states. Existing-but-unloadable and absent are the
        # same outcome here, so they carry the same key.
        raise Refusal("the_floor_definitions_are_not_readable",
                      "%s exists but could not be loaded (%s: %s). The three "
                      "pacing floors are read from it, never restated here, so "
                      "there is nothing to check a stage against"
                      % (target, type(exc).__name__, exc))
    return module


# ---------------------------------------------------------------------------
# What this tool reads out of a scenario
#
# Declared, so the suite can assert that every one of them RESOLVES in a
# committed vector. A tool that refuses an unknown path has not shown that its
# own declared paths are known -- two earlier stories shipped a path that
# resolved in nothing.
# ---------------------------------------------------------------------------

SCENARIO_PATHS = {
    "scenario_id": "the compiled profile names the scenario it came from",
    "registration.content_sha256": "the compiled profile carries the "
                                   "scenario's content hash, so a reader can "
                                   "tell which scenario produced it",
    "demand.values": "the per-bucket demand series, one stage each",
    "demand.scale": "the fixed-point scale the series is carried at",
    "anchoring.source_counts_per_capacity_unit.numerator":
        "source counts in one target bucket per replica-capacity unit",
    "anchoring.source_counts_per_capacity_unit.denominator":
        "the other half of the same exact rational",
    "reaggregation.target_bucket_seconds":
        "the width one demand bucket covers, which is what turns counts per "
        "bucket into counts per second",
    "observation_interval_seconds": "how long one compiled stage is held",
}

# ---------------------------------------------------------------------------
# This tool's own refusal keys.
#
# A NEW set, never added to `scenario_schema.REFUSAL_KEYS`: that set is held to
# appearing in SCHEMA.md and to having a golden vector per key (or a place on
# an exemption list whose length is asserted), so a compiler key there would
# break two passing checks and would claim the schema refuses something it does
# not. A caller tells the two apart by key, which is why both sets are closed.
# ---------------------------------------------------------------------------

COMPILER_REFUSAL_KEYS = {
    "bucket_carries_no_demand":
        "a demand bucket is zero or negative, and the runner's own rule is "
        "`rate > 0` with no lower bound beneath it, so it cannot express a "
        "quiet stage at all and a negative rate is not a rate. "
        "This is REPORTED, not worked around: inventing a floor rate would "
        "publish demand the scenario does not carry, and dropping the bucket "
        "would silently shorten the window and change what was measured. A "
        "missing observation is never an observed zero, and an observed zero "
        "is not a rate the runner can hold",
    "measurement_stage_below_the_request_interval_floor":
        "a measurement-carrying stage is held for less than one request "
        "interval (1/rate), so it fires no requests at all. Refused rather "
        "than warned about: the runner warns because a short stage is "
        "legitimate in a replayed trace, but a compiled scenario's every stage "
        "carries measurement",
    "measurement_stage_below_the_wake_period_floor":
        "a measurement-carrying stage is shorter than the generator's wake "
        "period, so its rate may never take effect and the preceding stage's "
        "may run in its place while the artifact records it as its own. NOT "
        "REACHABLE through a validated scenario today -- the observation "
        "interval is a whole number of seconds and the wake period is 100 ms, "
        "so every compiled stage clears it by a factor of ten at least. The "
        "check is kept because this document may be compiled without being "
        "re-validated, and the suite grades the predicate directly and says "
        "why it cannot be driven from a file",
    "measurement_stage_below_the_composed_floor":
        "a measurement-carrying stage clears one request interval but not that "
        "interval plus the PRECEDING stage's wake period, so it may fire no "
        "requests at all -- the pacer's epoch restarts on its next wake-up, not "
        "when the rate lands. Reported only where neither documented floor "
        "already fired, matching the runner's own suppression",
    "the_floor_definitions_are_not_readable":
        "the file the three pacing floors are defined in could not be loaded, "
        "so no stage can be checked against them. Compiling without the floor "
        "check is what this refusal exists to prevent",
    "a_demand_bucket_is_not_a_whole_number_at_the_declared_scale":
        "a demand value is not an integer at the series' own fixed-point "
        "scale, so the conversion is not integer arithmetic and two "
        "implementations can disagree on the same bytes. The schema refuses "
        "this too; this tool refuses it again because it is reached on the "
        "path that does not re-validate",
    "a_declared_scenario_field_does_not_resolve":
        "a field this compiler declares it reads is absent from the scenario. "
        "Named rather than defaulted: a tool that refuses an UNKNOWN path has "
        "not shown that its own DECLARED paths are known, which is how two "
        "earlier stories shipped a path that resolved in nothing",
    "the_observation_interval_is_not_a_positive_whole_number_of_seconds":
        "the interval each stage is held for is fractional, zero or negative. "
        "The emitted duration is a whole number of seconds, so a fractional "
        "interval would be silently TRUNCATED into the profile while the floor "
        "check ran at the true value -- the profile and the judgement that "
        "admitted it would then describe different runs",
    "the_target_bucket_width_is_not_the_observation_interval":
        "the width one demand bucket covers is not the width one stage is held "
        "for. The two are separate fields and the schema pins them equal; "
        "their equality is what makes rate * duration the bucket's own source "
        "count, which is the step the whole floor argument rests on. A "
        "document where they differ compiles to a rate scaled by their ratio "
        "and states the wrong duration beside it",
    "the_demand_series_is_not_a_non_empty_list":
        "`demand.values` resolves to something that is not a non-empty list of "
        "buckets, so there is no series to compile. Refused by shape rather "
        "than discovered by iterating it, which is how a non-sequence reaches "
        "the arithmetic as a raw TypeError",
    "the_rate_is_not_computable_from_the_declared_fields":
        "the exact rational the rate is computed as could not be formed or "
        "converted from the values the file carries -- a zero or non-integer "
        "anchor term, or a magnitude no float can hold. Reported as one keyed "
        "refusal because every failure of this component is one, including on "
        "the library path where no validator has run first",
    "the_output_file_already_exists":
        "the profile would overwrite a file that is already there. Refused "
        "outright: `golden/expected-profile-*.yaml` is a HAND-WRITTEN pin and "
        "regenerating it replaces the independent artifact with this tool's "
        "own output, after which the byte-identity check compares the compiler "
        "against itself. Delete the file deliberately if that is really what "
        "is wanted",
}

# ---------------------------------------------------------------------------
# The two hedges, kept separate.
#
# The composed floor is ALWAYS a "may": whether anything fires depends on where
# the wake-up lands. The FIRST stage adds a SECOND, independent hedge -- the
# rate in effect before the run is not knowable, because the generator's
# Start() does not reset the interval, so the worst case is assumed and said
# so. Collapsing the two into one sentence would lose the fact that the first
# stage is uncertain for a reason the others are not.
# ---------------------------------------------------------------------------

COMPOSED_FLOOR_HEDGE = ("it MAY fire no requests at all, depending on where "
                        "the pacing loop's wake-up lands")
UNKNOWN_PREDECESSOR_HEDGE = (
    "the rate in effect before the first stage is not knowable to the runner "
    "-- starting the generator does not reset its interval -- so the worst "
    "case is assumed here, as the runner itself assumes it")

PROFILE_BANNER = (
    "# GENERATED by profiles/compile.py from the scenario named below -- do "
    "not edit,\n# and never hand-author. Compiling that scenario again "
    "reproduces this file\n# byte for byte, so a change belongs in the "
    "scenario and not here.")


def rate_of(value, scale, numerator, denominator, target_bucket_seconds):
    """One bucket's absolute rate, as an EXACT rational.

    `demand.values[i]` is a fixed-point count of replica-capacity units at
    `demand.scale`; the anchor says how many source counts in ONE target bucket
    equal one unit; the target width says how many seconds that bucket covers.
    So the counts per second are

        values[i] * numerator / (scale * denominator * target_bucket_seconds)

    and nothing is rounded until the result is formatted. A float here would
    make the output depend on the order the four factors were multiplied in.
    """
    return Fraction(value * numerator,
                    scale * denominator * target_bucket_seconds)


def format_rate(rate):
    """The shortest decimal string that round-trips to the same float64.

    Declared, because byte-identity depends on it. The rate is an exact
    rational; what is emitted is the nearest double to it, written with the
    fewest digits that read back as that same double. The runner stores a
    float64 regardless, so nothing downstream carries more precision than this.

    `repr(float(x))` is Python's shortest round-trip form; the digits are then
    written positionally, so the string is the shortest DIGIT SEQUENCE in plain
    decimal notation and never a power-of-ten shorthand. Go reproduces it with
    `strconv.FormatFloat(f, 'f', -1, 64)` alone: at precision -1 that already
    returns "18" for 18.0, so there is nothing to trim -- the trailing `.0`
    trim below is a Python-side artifact of `repr`, not a step the rule has.
    'f' rather than 'g' deliberately: 'g' with precision -1 switches to
    exponent form at 1e+06 while Python's `repr` does not switch until 1e+16,
    and two implementations that disagree about which form to write do not
    produce the same bytes even when they agree about the digits.

    A rate with no terminating decimal form is ACCEPTED under this rule rather
    than refused: 50/3 compiles to `16.666666666666668`, which is the double
    the runner would have held for any spelling of that number. `%g`-style
    truncation at six significant figures is never used, and no fixed decimal
    precision is chosen -- a precision would be an invented constant.
    """
    return _shortest_decimal(rate)


def _shortest_decimal(value):
    """The mechanic behind `format_rate`, shared with the floor messages.

    Separate only so a duration in a refusal message is written the same way a
    rate is, without a second rounding rule appearing in a message.
    """
    text = format(Decimal(repr(float(value))), "f")
    if text.endswith(".0"):
        text = text[:-2]
    return text


def format_duration(seconds):
    """A whole number of seconds, in the runner's own duration spelling.

    The observation interval is a positive whole number of seconds -- the
    schema refuses anything else -- so this never needs a fractional form and
    never invents one. A refusal message about a stage shorter than that uses
    `_shortest_decimal` instead, because the floor predicates are gradeable at
    durations no scenario can carry.
    """
    return "%ds" % seconds


def read_anchor(doc):
    """The five numbers the conversion needs, read or refused.

    Every one of them is a path in SCENARIO_PATHS. They are read here rather
    than inline so there is exactly one reader and the suite can point at it.
    """
    missing = [path for path in sorted(SCENARIO_PATHS)
               if not scenario_schema.has_path(doc, path)]
    if missing:
        raise Refusal("a_declared_scenario_field_does_not_resolve",
                      "the scenario carries no %s. Every field this compiler "
                      "reads is declared, and a declared field that does not "
                      "resolve is a refusal rather than a default"
                      % ", ".join("`%s`" % path for path in missing))
    return {
        "values": scenario_schema.dig(doc, "demand.values"),
        "scale": scenario_schema.dig(doc, "demand.scale"),
        "numerator": scenario_schema.dig(
            doc, "anchoring.source_counts_per_capacity_unit.numerator"),
        "denominator": scenario_schema.dig(
            doc, "anchoring.source_counts_per_capacity_unit.denominator"),
        "target_bucket_seconds": scenario_schema.dig(
            doc, "reaggregation.target_bucket_seconds"),
        "interval": scenario_schema.dig(doc, "observation_interval_seconds"),
    }


def floor_check(index, rate, duration_seconds, previous_rate, floors_module):
    """One stage against the three floors, refusing the first that fires.

    The predicates are `gen-trace.py`'s, called rather than copied. The ORDER
    is the runner's own: the request interval first, the wake period second,
    and the composed floor only where NEITHER of the documented two fired --
    the suppression `floors()` already encodes, and the reason it has to is
    that the runner suppresses its third warning the same way. Two predicates
    that differ on the suppression are answering different questions.

    Every compiled stage carries measurement, so a stage below any floor is
    refused outright. The runner only warns, and it is right to: a replayed
    trace is legitimately made of very short stages. A compiled scenario is
    not. (CAP-7 also permits a stage explicitly LABELLED a control stage to sit
    below a floor; the scenario schema declares no such field and no committed
    scenario carries one, so that clause has no input here and is left
    unexercised rather than claimed.)

    Which of the three can actually fire from a VALIDATED scenario, today:

    *   the request interval, yes -- but through the ANCHOR, not through the
        observation resolution. The schema pins the target bucket width to the
        observation interval, so rate * duration reduces to the bucket's own
        source count, and this floor fires exactly where the ANCHORING floor
        has already rounded a bucket below one count. That needs a numerator
        that does not divide scale * denominator: a 300-count anchor at scale
        1000 floors one count to 3 milli-units (0.18 req/s over 5 s, against a
        5.56 s interval), while a 200-count anchor divides exactly and cannot
        put a non-zero bucket here. An anchored-down quiet stretch is where
        this lands, and the rounding loss is what puts it there.
    *   the wake period, no. The interval is a whole number of seconds and the
        wake period is 100 ms, so every compiled stage clears it ten times
        over. The predicate is kept and graded directly; it is not reachable
        from a file, and saying so is better than implying it guards something.
    *   the composed floor, yes, in a narrow band -- one whose upper end MOVES
        with the preceding stage's rate. At an interval of D seconds it fires
        for a rate in [1/D, 1/(D - prev_wake)), where one request interval fits
        and one interval plus the predecessor's wake period does not. At a 1 s
        interval that is [1, 1/(1 - prev_wake)), so the band is [1, 1.0526)
        against the 20 req/s predecessor the suite's own fixture uses
        (prev_wake 0.05 s) and [1, 1.111) only for the FIRST stage, whose
        predecessor is unknown and therefore assumed to be the worst case
        (prev_wake 0.1 s). A single figure quoted without its predecessor is
        wrong for every other predecessor.
    """
    report = floors_module.floors(rate, duration_seconds,
                                  previous_rate=previous_rate)
    interval = _shortest_decimal(report["request_interval_seconds"])
    where = ("stage %d (bucket %d) holds %s req/s for %s s"
             % (index + 1, index, format_rate(rate),
                _shortest_decimal(duration_seconds)))
    if report["below_request_interval"]:
        raise Refusal("measurement_stage_below_the_request_interval_floor",
                      "%s, which is shorter than one request interval (%s s). "
                      "It fires no requests at all, and every compiled stage "
                      "carries measurement" % (where, interval))
    if report["below_wake_period"]:
        raise Refusal("measurement_stage_below_the_wake_period_floor",
                      "%s, which is shorter than the generator's %s s wake "
                      "period. Its rate may never take effect and the "
                      "preceding stage's may run instead, while the artifact "
                      "records the stage as if it ran at its own"
                      % (where,
                         _shortest_decimal(
                             floors_module.WAKE_PERIOD_SECONDS)))
    if report["below_composed_floor"]:
        prev_wake = _shortest_decimal(report["previous_wake_period_seconds"])
        if report["previous_rate_known"]:
            because = "the preceding stage's %s s wake period" % prev_wake
        else:
            because = ("up to a %s s wake period -- %s"
                       % (prev_wake, UNKNOWN_PREDECESSOR_HEDGE))
        raise Refusal("measurement_stage_below_the_composed_floor",
                      "%s, which clears one request interval (%s s) but not "
                      "that plus %s, so %s"
                      % (where, interval, because, COMPOSED_FLOOR_HEDGE))
    return report


def compile_document(doc, floors_module=None):
    """A VALIDATED scenario document to its stage list.

    Split from `compile_file` so the two halves are gradeable apart: this one
    is arithmetic plus the floor check over a document, and takes no path. It
    does NOT validate -- `compile_file` is the entry point that does, and a
    caller reaching here with an unvalidated document has skipped the only
    validator this component has.

    `provisional` and `awaiting` are deliberately not read. Provisionality
    gates the FREEZE, not compilation: a provisional scenario compiles to the
    profile its own content implies, and whether that scenario may be published
    is a different question answered elsewhere.
    """
    floors_module = floors_module or _load_floor_definitions()
    anchor = read_anchor(doc)
    values = anchor["values"]
    interval = anchor["interval"]

    # The interval is emitted as a whole number of seconds, so a fractional one
    # would be truncated into the profile while the floor check ran at the true
    # value -- the file and the judgement that admitted it would describe
    # different runs. The schema refuses this too; it is re-checked because
    # this function is reachable without re-validation.
    if not scenario_schema.is_int(interval) or interval <= 0:
        raise Refusal(
            "the_observation_interval_is_not_a_positive_whole_number_of_seconds",
            "`observation_interval_seconds` is %r. Each stage is held for a "
            "whole number of seconds and nothing rounds it" % (interval,))

    # Two separate fields, pinned equal by the schema -- and their equality is
    # what makes `rate * duration` the bucket's own source count, the step the
    # published floor argument rests on. A document where they differ compiles
    # to a rate scaled by their ratio with the wrong duration beside it.
    if anchor["target_bucket_seconds"] != interval:
        raise Refusal(
            "the_target_bucket_width_is_not_the_observation_interval",
            "one demand bucket covers %r s and one stage is held for %r s. "
            "The rate would be scaled by their ratio and the duration beside "
            "it would be the other number"
            % (anchor["target_bucket_seconds"], interval))

    if not isinstance(values, list) or not values:
        raise Refusal("the_demand_series_is_not_a_non_empty_list",
                      "`demand.values` is %r. Refused by shape, because a "
                      "non-sequence otherwise reaches the arithmetic as a raw "
                      "exception rather than as a refusal" % (values,))

    stages = []
    previous_rate = None
    for index, value in enumerate(values):
        if not scenario_schema.is_int(value):
            raise Refusal(
                "a_demand_bucket_is_not_a_whole_number_at_the_declared_scale",
                "`demand.values[%d]` is %r. The series is fixed-point integers "
                "at the declared scale and nothing rounds" % (index, value))
        # Compute first, then judge the RATE rather than the demand value. The
        # sign of a rate is the product of five fields -- the bucket and the
        # four anchor terms -- and any one of them can turn it negative, at
        # which point every floor passes silently because `floors()` derives
        # `1.0/rate` and nothing is ever shorter than a negative duration. One
        # guard on the result subsumes all five.
        try:
            rate = rate_of(value, anchor["scale"], anchor["numerator"],
                           anchor["denominator"],
                           anchor["target_bucket_seconds"])
            as_double = float(rate)
        except (ZeroDivisionError, TypeError, ValueError, OverflowError) as exc:
            raise Refusal(
                "the_rate_is_not_computable_from_the_declared_fields",
                "bucket %d: %s * %r / (%r * %r * %r) could not be computed "
                "(%s: %s)"
                % (index, value, anchor["numerator"], anchor["scale"],
                   anchor["denominator"], anchor["target_bucket_seconds"],
                   type(exc).__name__, exc))
        if rate <= 0:
            raise Refusal(
                "bucket_carries_no_demand",
                "bucket %d carries %r units and compiles to %s req/s, which is "
                "%s 0. The runner's own rule is `rate > 0`, with no lower "
                "bound beneath it, so it cannot express a quiet stage at all, "
                "and a negative rate is not a rate at all -- this is a finding "
                "about the runner, reported upward for its own spec, and not a "
                "defect in this compiler. Inventing a floor rate would publish "
                "demand the scenario does not carry; dropping the bucket would "
                "shorten the window and change what was measured"
                % (index, value, format_rate(rate),
                   "below" if rate < 0 else "exactly"))
        report = floor_check(index, as_double, interval, previous_rate,
                             floors_module)
        stages.append({
            "bucket": index,
            "units": value,
            "rate": rate,
            "rate_text": format_rate(rate),
            "duration_text": format_duration(interval),
            "duration_seconds": interval,
            "floors": report,
        })
        previous_rate = as_double

    return {
        "scenario_id": doc["scenario_id"],
        "content_sha256": scenario_schema.dig(doc,
                                              "registration.content_sha256"),
        "anchor": anchor,
        "stages": stages,
    }


def render_profile(compiled):
    """The `stages:` profile, hand-written rather than serialized.

    This component carries no third-party runtime dependency and the schema
    tool is stdlib-only; `gen-trace.py`'s own emitter is the precedent. The
    emitted mapping keys are `rate` and `duration` and nothing else: the runner
    decodes with strict unmarshalling, so one unknown key is a hard parse error
    rather than a field quietly ignored.

    The scenario is named by id and content hash rather than by path, so the
    output is a function of the scenario's CONTENT -- compiling a copy of the
    same file under a different name produces the same bytes.
    """
    anchor = compiled["anchor"]
    lines = [
        PROFILE_BANNER,
        "#",
        "# scenario_id:     %s" % compiled["scenario_id"],
        "# content_sha256:  %s" % compiled["content_sha256"],
        "# stages:          %d x %s, one per demand bucket, in series order"
        % (len(compiled["stages"]), format_duration(anchor["interval"])),
        "# rate of bucket i: demand.values[i] * %d / (%d * %d * %d) req/s,"
        % (anchor["numerator"], anchor["scale"], anchor["denominator"],
           anchor["target_bucket_seconds"]),
        "#                  computed as an exact rational and emitted as the "
        "shortest",
        "#                  decimal that round-trips to the same float64.",
        "#",
        "# Every stage here carries measurement, and none of them sits below "
        "the three",
        "# pacing floors trace-replay/ pins -- one request interval, the 100 "
        "ms wake",
        "# period, and that interval plus the preceding stage's wake period. "
        "A stage",
        "# that did would have been refused rather than written.",
        "stages:",
    ]
    for stage in compiled["stages"]:
        lines.append('  - {rate: %s, duration: "%s"}'
                     % (stage["rate_text"], stage["duration_text"]))
    return "\n".join(lines) + "\n"


def compile_file(path, records=None, vocabulary=None,
                 schema_content_sha256=scenario_schema.COMMITTED_SCHEMA,
                 floors_module=None):
    """Validate one scenario file, then compile it.

    The schema's refusals propagate UNCHANGED, carrying the schema's own key:
    a file this component will not accept is not a compiler problem, and
    re-reporting it under a compiler key would hide which rule was broken.
    """
    doc = scenario_schema.load_json(path, "the scenario to compile")
    scenario_schema.validate(doc, path, records=records,
                             vocabulary=vocabulary,
                             schema_content_sha256=schema_content_sha256)
    return compile_document(doc, floors_module=floors_module)


def write_profile(text, out_path):
    """Write the rendered profile, never over an existing file.

    Reached only after every refusal has not fired -- the render is complete
    before anything is opened, so a refused scenario leaves no partial file
    behind.

    An existing path is REFUSED rather than truncated. The one profile this
    repository commits, `golden/expected-profile-worldcup98-day10360.yaml`, is
    a hand-written pin, and compiling over it would quietly replace the
    independent artifact with this tool's own output -- after which the
    byte-identity check compares the compiler against itself and passes by
    construction. No suite can catch that after the fact, so the write refuses
    it before the fact.
    """
    if os.path.exists(out_path):
        raise Refusal("the_output_file_already_exists",
                      "%s is already there and this tool will not overwrite "
                      "it. A committed expected profile is a HAND-WRITTEN pin; "
                      "replacing it with compiled output makes the "
                      "byte-identity check compare this tool against itself. "
                      "Remove the file first if overwriting is really intended"
                      % out_path)
    with open(out_path, "w", encoding="utf-8") as handle:
        handle.write(text)
    return out_path


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("scenario", help="the scenario file to compile")
    parser.add_argument("-o", "--output", default=None,
                        help="write the profile here instead of stdout")
    args = parser.parse_args(argv)

    # The write is inside the handled region, not after it: an unwritable
    # `-o` path is a failure of this run like any other and gets the same
    # one-line form, never a traceback. ZeroDivisionError is caught for the
    # same reason -- a scenario carrying `demand.scale: 0` reaches the
    # arithmetic, and the schema that would have refused it is not on every
    # caller's path.
    try:
        compiled = compile_file(args.scenario)
        text = render_profile(compiled)
        if args.output:
            write_profile(text, args.output)
            print("   wrote %s" % args.output, file=sys.stderr)
        else:
            sys.stdout.write(text)
    except (Refusal, OSError, ValueError, ZeroDivisionError) as exc:
        print("REFUSED: %s" % exc, file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
