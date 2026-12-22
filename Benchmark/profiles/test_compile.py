#!/usr/bin/env python3
"""test_compile.py -- the compiler half of `check-profiles` (Story 9.9).

What this suite grades, and why each case is shaped the way it is:

*   the arithmetic, against values computed by hand from the committed vectors
    rather than against a second call to the compiler;
*   the formatting rule, by the cases that DISCRIMINATE it -- an integral rate
    must come out `18` and not `18.0`, a non-terminating one must come out at
    full round-trip precision and not truncated to six significant figures, and
    a rate past 1e+06 must stay positional, which is where a `%g`-shaped
    implementation would diverge;
*   each of the seven refusal keys the compiler declares, BY KEY, with every
    one of them reached by some case -- a declared key nothing raises is a key
    that grades nothing;
*   the floor suppression, asserted as "which alternative wins": a stage below
    the request interval is ALSO below the composed floor arithmetically, and
    the case asserts the request-interval key is what comes back and that
    `below_composed_floor` is False while the raw inequality is True;
*   the two hedges, asserted to be two: a composed-floor refusal at a later
    stage must NOT carry the unknown-predecessor sentence, and one at the
    first stage must carry both;
*   that the floors are REUSED, not restated -- by injecting a stand-in module
    and watching the compiler's verdict change with it, and by asserting the
    source declares no wake period of its own;
*   the hand-written expected profile, byte for byte, which is the only pin
    that an independent artifact rather than a second call provides;
*   that the emitted key set is a subset of the runner's own json tags, parsed
    out of its source -- the profile is decoded with strict unmarshalling, so
    one stray key is a hard parse error this suite would otherwise miss;
*   that every scenario field path the compiler DECLARES resolves in a
    committed vector, not merely that an unknown one is refused;
*   that the zero-demand refusal is the runner's `rate > 0` rule, read out of
    the runner's own source, so a later reader cannot mistake it for a bug to
    fix here.

The floor fixtures are built by copying a committed accepted vector and
changing the two fields that set a stage's rate and length, so every key in
them is a key the real vectors use. The unmutated copy is compiled through the
same function in the same case, which is what makes the mutation the only
difference.

The hand-written golden manifest is not named in this file at all -- not even
in a comment -- because `test_scenario_schema.py` holds every file under
`Benchmark/` that mentions it by name to a closed allow-list, and a mention in
prose counts. The accepted vectors are reached by globbing
`golden/accept-*.json` instead, which needs nothing from the manifest.
"""

import contextlib
import copy
import glob
import importlib.util
import json
import io
import os
import re
import shutil
import sys
import tempfile
import unittest
from fractions import Fraction

import compile as compiler
import scenario_schema as ss

HERE = os.path.dirname(os.path.abspath(__file__))
BENCHMARK = os.path.dirname(HERE)
GOLDEN = os.path.join(HERE, "golden")
RUNNER = os.path.join(BENCHMARK, "cmd", "profile-runner", "main.go")
GEN_TRACE = os.path.join(BENCHMARK, "trace-replay", "gen-trace.py")
EXPECTED_PROFILE = os.path.join(
    GOLDEN, "expected-profile-worldcup98-day10360.yaml")

LOOKUP_GAP = "accept-worldcup98-day10360-lookup-gap.json"
CLARKNET = "accept-clarknet-day9375-floor-rounding.json"
ON_THE_EDGE = "accept-worldcup98-day10362-on-the-edge.json"

# Every refusal key some case in this suite actually raised. Asserted against
# the compiler's declared set at the end, so a key that grades nothing fails.
RAISED = set()


def read(path):
    with open(path, encoding="utf-8") as handle:
        return handle.read()


def accepted_vectors():
    """The accepted vectors, by glob rather than by name.

    Deliberately not read out of the hand-written golden manifest: naming that
    file here, even in a comment, would put this suite on a closed allow-list
    in another one.
    """
    return sorted(os.path.basename(p)
                  for p in glob.glob(os.path.join(GOLDEN, "accept-*.json")))


def golden(name):
    with open(os.path.join(GOLDEN, name), encoding="utf-8") as handle:
        return json.load(handle)


def gen_trace_module():
    spec = importlib.util.spec_from_file_location("gt_for_tests", GEN_TRACE)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


GT = gen_trace_module()


def run_cli(argv):
    """`main()` with its progress line swallowed, so the suite stays readable."""
    with contextlib.redirect_stderr(io.StringIO()):
        return compiler.main(argv)


# Which test ids actually ran, so the coverage check below can tell a whole
# run from a narrowed one. `Case` is the only reason every class here derives
# from something other than `unittest.TestCase` directly.
EXECUTED = set()


class Case(unittest.TestCase):
    """The suite's base case: records that it was ATTEMPTED, and nothing else.

    Recorded in `run`, not in `setUp`. A test skipped by decorator never
    reaches `setUp` -- `TestCase.run` short-circuits before it -- so counting
    in `setUp` would let one future `skipUnless` quietly drop the module below
    its own declared total and disable the refusal-key coverage check on a full
    run. `run` is entered for a skipped test as well, so a skip costs the check
    nothing.
    """

    def run(self, result=None):
        EXECUTED.add(self.id())
        return super().run(result)


def tearDownModule():
    """Every declared refusal key must have been raised by some case.

    A module-level teardown rather than a test, because a test would depend on
    the order unittest happens to run the classes in -- and a coverage check
    that silently runs before half the suite is a check that grades nothing.

    It asserts only when the module ran WHOLE. `python3 -m unittest
    test_compile.Formatting` raises no refusal at all, and comparing a narrowed
    run against the full declared set would fail every one of them -- so the
    check would have to be weakened to suit both. Counting what ran keeps it
    exact on a full run and silent on a partial one instead. "Ran" means
    attempted, skips included, so a skip narrows nothing (see `Case.run`).
    """
    declared_here = unittest.defaultTestLoader.loadTestsFromModule(
        sys.modules[__name__]).countTestCases()
    if len(EXECUTED) < declared_here:
        return
    declared = set(compiler.COMPILER_REFUSAL_KEYS)
    if declared != RAISED:
        raise AssertionError(
            "declared but never raised: %s; raised but not declared: %s"
            % (sorted(declared - RAISED), sorted(RAISED - declared)))


def refuses(case, call, key):
    """Run `call`, assert it refused with `key`, and record the key."""
    with case.assertRaises(ss.Refusal) as caught:
        call()
    case.assertEqual(key, caught.exception.key,
                     "refused %r, expected %r: %s"
                     % (caught.exception.key, key, caught.exception.message))
    RAISED.add(key)
    return caught.exception


class Arithmetic(Case):
    """The conversion, against hand-computed values.

    The lookup-gap vector's own raw counts make the check two-sided: bucket 0
    carries 900 milli-units at a 200-count anchor over 10 s, so 18 req/s, and
    the ten raw 1 s counts it was aggregated from sum to 180 requests -- 18
    req/s for 10 s is exactly that. The derived series and the raw series agree
    there, so a wrong factor of ten or a wrong denominator cannot pass.
    """

    HAND_COMPUTED = {
        # value * numerator / (scale * denominator * target_bucket_seconds)
        LOOKUP_GAP: [18, 38, 38, 40, 52, 54, 54, 68, 68, 40, 18, 18],
        CLARKNET: [Fraction(99900, 5000), Fraction(279900, 5000),
                   Fraction(379800, 5000), Fraction(379800, 5000),
                   Fraction(561000, 5000), Fraction(799800, 5000),
                   Fraction(1005000, 5000), Fraction(199800, 5000)],
    }

    def test_every_bucket_compiles_to_its_hand_computed_rate(self):
        for name, expected in self.HAND_COMPUTED.items():
            compiled = compiler.compile_file(os.path.join(GOLDEN, name))
            got = [stage["rate"] for stage in compiled["stages"]]
            self.assertEqual([Fraction(e) for e in expected], got, name)

    def test_the_rate_is_an_exact_rational_not_a_float_product(self):
        """Exactness is the property, so the type is asserted too.

        `333 * 300 / (1000 * 1 * 5)` is 19.98, which no binary float
        represents; carrying it as a Fraction is what lets the formatter decide
        the rounding once, at the end, rather than inheriting whatever order
        the four factors happened to be multiplied in.
        """
        rate = compiler.rate_of(333, 1000, 300, 1, 5)
        self.assertIsInstance(rate, Fraction)
        self.assertEqual(Fraction(99900, 5000), rate)
        self.assertEqual(Fraction(999, 50), rate)

    def test_the_compiled_rate_reproduces_the_windows_own_raw_counts(self):
        """Bucket by bucket, where the anchoring lost nothing.

        Tied back to the source record rather than to the compiler: each
        bucket's rate times its duration must equal the sum of the raw 1 s
        counts that bucket was aggregated from.
        """
        doc = golden(LOOKUP_GAP)
        raw = doc["source_counts"]["values"]
        factor = doc["reaggregation"]["factor"]
        compiled = compiler.compile_file(os.path.join(GOLDEN, LOOKUP_GAP))
        for index, stage in enumerate(compiled["stages"]):
            want = sum(raw[index * factor:(index + 1) * factor])
            self.assertEqual(
                want, stage["rate"] * stage["duration_seconds"],
                "bucket %d compiles to %s req/s for %d s, which is not the %d "
                "requests its raw counts hold"
                % (index, stage["rate_text"], stage["duration_seconds"], want))

    def test_the_anchoring_floor_is_not_undone_by_the_compiler(self):
        """clarknet is the other side of the same check.

        Its buckets were floored on the way into capacity units, so the
        compiled rate is BELOW the raw count -- by less than one source count
        per bucket, and never above it. A compiler that reached past the
        derived series to the raw counts would score exact here, which is the
        failure this case exists to catch: the compiler is a function of the
        DERIVED series, the one a synthetic scenario also carries.
        """
        doc = golden(CLARKNET)
        raw = doc["source_counts"]["values"]
        factor = doc["reaggregation"]["factor"]
        compiled = compiler.compile_file(os.path.join(GOLDEN, CLARKNET))
        strictly_below = 0
        for index, stage in enumerate(compiled["stages"]):
            want = sum(raw[index * factor:(index + 1) * factor])
            served = stage["rate"] * stage["duration_seconds"]
            self.assertLessEqual(served, want, "bucket %d" % index)
            self.assertGreater(served, want - 1, "bucket %d" % index)
            if served < want:
                strictly_below += 1
        self.assertGreater(strictly_below, 0,
                           "no bucket of %s lost anything to the anchoring "
                           "floor, so this case proves nothing" % CLARKNET)


class Formatting(Case):
    """The decimal rule, by the cases that discriminate it."""

    def test_an_integral_rate_carries_no_trailing_zero(self):
        """`18`, not `18.0`. Both round-trip; the rule says the shortest."""
        self.assertEqual("18", compiler.format_rate(Fraction(18)))
        self.assertEqual("201", compiler.format_rate(Fraction(1005000, 5000)))
        self.assertNotEqual("18.0", compiler.format_rate(Fraction(18)))

    def test_a_non_terminating_rate_is_accepted_at_round_trip_precision(self):
        text = compiler.format_rate(Fraction(50, 3))
        self.assertEqual("16.666666666666668", text)
        self.assertEqual(float(Fraction(50, 3)), float(text),
                         "the emitted text does not read back as the double "
                         "the exact rational is nearest to")

    def test_the_formatter_is_not_six_significant_figures(self):
        """A `%g`-shaped implementation would write `16.6667` here."""
        text = compiler.format_rate(Fraction(50, 3))
        self.assertNotEqual("16.6667", text)
        self.assertGreater(len(text.replace(".", "")), 6)

    def test_the_formatter_never_switches_to_exponent_form(self):
        """Where `%g` with precision -1 and `repr` disagree.

        Go's 'g' verb goes exponential at 1e+06 and Python's `repr` does not
        until 1e+16, so a rate in between is where two implementations that
        agree about the DIGITS still produce different bytes. The rule is the
        shortest digit sequence written positionally, so neither does.
        """
        self.assertEqual("1234567", compiler.format_rate(Fraction(1234567)))
        self.assertEqual("100000000000000000",
                         compiler.format_rate(Fraction(10) ** 17))
        self.assertEqual("0.125", compiler.format_rate(Fraction(1, 8)))

    def test_every_emitted_rate_round_trips_to_its_own_double(self):
        for name in (LOOKUP_GAP, CLARKNET):
            compiled = compiler.compile_file(os.path.join(GOLDEN, name))
            for stage in compiled["stages"]:
                self.assertEqual(float(stage["rate"]),
                                 float(stage["rate_text"]), name)

    def test_a_duration_is_a_whole_number_of_seconds(self):
        self.assertEqual("10s", compiler.format_duration(10))
        self.assertEqual("5s", compiler.format_duration(5))


class Floors(Case):
    """The three floors, reused from `gen-trace.py` and refused here.

    Each fixture is a copy of the lookup-gap vector with its observation
    interval (and the re-aggregation target width the schema pins to it)
    changed to 1 s and its demand series replaced. Every key is a key the real
    vector uses. `test_the_unmutated_copy_still_compiles` is what makes the
    mutation the only difference between a pass and a refusal.
    """

    def fixture(self, values, interval=1):
        doc = copy.deepcopy(golden(LOOKUP_GAP))
        doc["observation_interval_seconds"] = interval
        doc["reaggregation"]["target_bucket_seconds"] = interval
        doc["demand"]["values"] = list(values)
        return doc

    def test_the_unmutated_copy_still_compiles(self):
        doc = copy.deepcopy(golden(LOOKUP_GAP))
        compiled = compiler.compile_document(doc)
        self.assertEqual(12, len(compiled["stages"]))
        self.assertEqual("18", compiled["stages"][0]["rate_text"])

    def test_a_stage_below_the_request_interval_is_refused(self):
        """4 milli-units at a 200-count anchor over 1 s is 0.8 req/s, so one
        request interval is 1.25 s and a 1 s stage fires nothing."""
        exc = refuses(
            self, lambda: compiler.compile_document(self.fixture([4])),
            "measurement_stage_below_the_request_interval_floor")
        self.assertIn("0.8 req/s", exc.message)
        self.assertIn("1.25 s", exc.message)
        self.assertIn("stage 1 (bucket 0)", exc.message)
        self.assertIn("1 s", exc.message)

    def test_a_stage_below_the_wake_period_is_refused(self):
        """Graded on the predicate, because no file can reach it.

        A validated scenario's observation interval is a whole number of
        seconds, so every compiled stage clears the 100 ms wake period ten
        times over; the next case asserts that rather than leaving it implied.
        A stage of 0.05 s at 100 req/s clears the request interval (0.01 s) and
        sits below the wake period, which is the only shape that reaches this
        floor alone.
        """
        exc = refuses(
            self,
            lambda: compiler.floor_check(0, 100.0, 0.05, None, GT),
            "measurement_stage_below_the_wake_period_floor")
        self.assertIn("0.1 s wake period", exc.message)
        self.assertIn("may never take effect", exc.message)
        self.assertIn("stage 1 (bucket 0) holds 100 req/s for 0.05 s",
                      exc.message)

    def test_the_wake_period_floor_is_unreachable_from_a_validated_file(self):
        """Stated as a case, not as a comment.

        Two halves: every committed accepted vector holds each stage for at
        least a second, and the schema refuses an interval that is not a
        positive whole number of seconds -- so there is no validated file in
        which a stage is shorter than the 100 ms wake period.
        """
        for name in accepted_vectors():
            interval = golden(name)["observation_interval_seconds"]
            self.assertTrue(ss.is_int(interval), name)
            self.assertGreaterEqual(interval, 1, name)
            self.assertGreater(interval, GT.WAKE_PERIOD_SECONDS, name)
        doc = copy.deepcopy(golden(LOOKUP_GAP))
        doc["observation_interval_seconds"] = 0.05
        # Re-stamped, so the refusal reached is the interval rule and not the
        # edited-after-registration one that otherwise fires first.
        doc["registration"]["content_sha256"] = ss.scenario_content_hash(doc)
        with self.assertRaises(ss.Refusal) as caught:
            ss.validate(doc, os.path.join(GOLDEN, LOOKUP_GAP))
        self.assertEqual("missing_observation_interval_seconds",
                         caught.exception.key)

    def test_a_stage_below_the_composed_floor_is_refused(self):
        """5 milli-units over 1 s is exactly 1 req/s.

        One request interval is 1.0 s, so the stage clears the first floor by
        nothing at all; the preceding stage runs at 20 req/s, whose wake period
        is 0.05 s, and 1.0 s does not clear 1.05 s.
        """
        exc = refuses(
            self, lambda: compiler.compile_document(self.fixture([100, 5])),
            "measurement_stage_below_the_composed_floor")
        self.assertIn("stage 2 (bucket 1)", exc.message)
        self.assertIn("the preceding stage's 0.05 s wake period", exc.message)
        self.assertIn(compiler.COMPOSED_FLOOR_HEDGE, exc.message)
        self.assertNotIn(compiler.UNKNOWN_PREDECESSOR_HEDGE, exc.message,
                         "a later stage's predecessor IS known, so the "
                         "unknown-predecessor hedge does not belong here")

    def test_the_first_stage_carries_both_hedges_and_neither_is_the_other(self):
        """The composed floor is always a "may"; the first stage adds a second,
        independent reason to hedge, and the two are not collapsed."""
        exc = refuses(
            self, lambda: compiler.compile_document(self.fixture([5])),
            "measurement_stage_below_the_composed_floor")
        self.assertIn("stage 1 (bucket 0)", exc.message)
        self.assertIn(compiler.COMPOSED_FLOOR_HEDGE, exc.message)
        self.assertIn(compiler.UNKNOWN_PREDECESSOR_HEDGE, exc.message)
        self.assertIn("MAY fire no requests", exc.message)
        self.assertIn("up to a 0.1 s wake period", exc.message)
        self.assertNotEqual(compiler.COMPOSED_FLOOR_HEDGE,
                            compiler.UNKNOWN_PREDECESSOR_HEDGE)
        self.assertNotIn(compiler.COMPOSED_FLOOR_HEDGE,
                         compiler.UNKNOWN_PREDECESSOR_HEDGE,
                         "one hedge contains the other, so they are not two "
                         "statements")
        self.assertNotIn(compiler.UNKNOWN_PREDECESSOR_HEDGE,
                         compiler.COMPOSED_FLOOR_HEDGE,
                         "one hedge contains the other, so they are not two "
                         "statements")

    def test_the_composed_floor_is_suppressed_by_the_request_interval(self):
        """Which alternative wins, asserted rather than assumed.

        The same stage is below BOTH: 1 s does not clear its 1.25 s request
        interval, and it does not clear 1.25 s plus the predecessor's 0.05 s
        either. The raw inequality is asserted True here, the suppressed flag
        False, and the key that comes back is the request interval's -- so a
        suppression that stopped working would fail this case rather than
        quietly print two refusals' worth of reasoning.
        """
        report = GT.floors(0.8, 1, previous_rate=20.0)
        self.assertTrue(report["below_request_interval"])
        self.assertLess(1, report["request_interval_seconds"]
                        + report["previous_wake_period_seconds"])
        self.assertFalse(report["below_composed_floor"],
                         "`floors()` reported the composed floor for a stage "
                         "already below the request interval, so the "
                         "suppression the runner applies is not applied here")
        exc = refuses(
            self, lambda: compiler.compile_document(self.fixture([100, 4])),
            "measurement_stage_below_the_request_interval_floor")
        self.assertNotIn(compiler.COMPOSED_FLOOR_HEDGE, exc.message)

    def test_the_composed_floor_band_at_a_one_second_interval(self):
        """Where the composed floor does and does not bite, pinned.

        At a 1 s interval and a known 0.05 s predecessor wake period it fires
        for a rate in [1, 1/0.95) and not outside it, so the band is a measured
        consequence of the two definitions rather than a threshold anyone
        chose.
        """
        self.assertTrue(GT.floors(1.0, 1, previous_rate=20.0)
                        ["below_composed_floor"])
        self.assertFalse(GT.floors(1.06, 1, previous_rate=20.0)
                         ["below_composed_floor"])
        self.assertFalse(GT.floors(0.9, 1, previous_rate=20.0)
                         ["below_composed_floor"],
                         "a stage below the request interval is suppressed, "
                         "not reported as a composed-floor stage")

    def validating_floor_a_fixture(self):
        """A floor-A breach the SCHEMA accepts, built from a committed vector.

        The fixtures above mutate `demand.values` without touching
        `source_counts`, so the validator would refuse them -- which is fine
        for grading the predicate but leaves the harder question open: can a
        genuinely VALIDATED scenario reach floor A at all, or is the floor
        unreachable the way the wake period is? It can, and the reachability
        turns on the anchor rather than on the interval.

        `clarknet`'s anchor is 300 source counts per capacity unit at a scale
        of 1000, so one count floors to `floor(1000/300) = 3` milli-units and
        the floor loses 1/3 of a count. Three milli-units over a 5 s bucket is
        0.18 req/s, whose request interval is 5.56 s -- longer than the 5 s the
        stage is held for. The schema pins `target_bucket_seconds` to
        `observation_interval_seconds` -- asserted directly by
        `SchemaPropertiesThisCompilerRestsOn`, not merely cited -- so rate
        times duration is just the bucket's own count: floor A fires exactly
        where the ANCHORING floor has eaten a bucket down below one count.
        With `worldcup98`'s 200-count anchor, 1000 divides evenly, nothing is
        lost, and the floor cannot fire for any non-zero bucket -- which is
        why this fixture is built from clarknet and not from the lookup-gap
        vector the other cases use.

        Only `source_counts`, `demand.values` and the hash move; the band
        lookup puts 3 milli-units in the same `[0, 1000)` band the original
        666 sat in, so `required_replicas`, `band_occupancy`,
        `longest_static_run` and `replica_bounds` are all unchanged.
        """
        doc = copy.deepcopy(golden(CLARKNET))
        factor = doc["reaggregation"]["factor"]
        doc["source_counts"]["values"][-factor:] = [1] + [0] * (factor - 1)
        doc["demand"]["values"][-1] = 3
        doc["registration"]["content_sha256"] = ss.scenario_content_hash(doc)
        return doc

    def test_a_validated_scenario_can_reach_the_request_interval_floor(self):
        """The floor is reachable from a file, not only from a mutation.

        Asserted in both halves: the schema ACCEPTS this document, and the
        compiler then refuses it on floor A. Without the first half the case
        would prove only what the other fixtures already prove -- that the
        predicate fires on a document nothing would have accepted.

        The path handed to `validate` is inside `golden/` and no file is
        written there: `replica_bands.derived_from` is flagged a fixture, and
        the schema admits a fixture capacity table only on a golden-vector
        path (checked on the flag AND the path). That is also why this case
        stops at `compile_document` rather than running the CLI -- a
        floor-breaching scenario FILE would have to be committed under
        `golden/`, and this story commits no scenario.
        """
        doc = self.validating_floor_a_fixture()
        ss.validate(doc, os.path.join(GOLDEN, "probe-floor-a.json"))
        self.assertFalse(
            os.path.exists(os.path.join(GOLDEN, "probe-floor-a.json")),
            "the reachability probe wrote a scenario file into golden/")
        exc = refuses(self, lambda: compiler.compile_document(doc),
                      "measurement_stage_below_the_request_interval_floor")
        self.assertIn("0.18 req/s", exc.message)
        self.assertIn("stage 8 (bucket 7)", exc.message)

    def test_no_profile_is_written_when_a_floor_refuses(self):
        """The refusal's other half: nothing is left on disk.

        The rendered profile is built whole before any file is opened, so a
        refusal cannot leave a partial one behind. Driven here in the order
        `main()` performs it -- compile, then render, then write -- over a
        document the schema accepts, so the no-partial-file guarantee is
        shown for a FLOOR refusal and not only for the zero-demand one.
        """
        out = os.path.join(self.tmp, "never-written.yaml")
        doc = self.validating_floor_a_fixture()
        with self.assertRaises(ss.Refusal) as caught:
            compiler.write_profile(
                compiler.render_profile(compiler.compile_document(doc)), out)
        self.assertEqual("measurement_stage_below_the_request_interval_floor",
                         caught.exception.key)
        RAISED.add(caught.exception.key)
        self.assertFalse(os.path.exists(out),
                         "a floor-refused scenario left a profile behind")

    def setUp(self):
        self.tmp = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.tmp)

    def test_every_stage_of_every_accepted_vector_clears_every_floor(self):
        """Every vector that compiles at all, and the refusal named for the
        rest.

        A vector that does not compile is handled by its refusal KEY rather
        than by its filename: a second zero-demand vector added later would
        otherwise error here instead of being accounted for, and the only
        refusal admissible at this point is the quiet-stage one, which is
        reached before any floor runs.
        """
        compiled_any = False
        for name in accepted_vectors():
            try:
                compiled = compiler.compile_file(os.path.join(GOLDEN, name))
            except ss.Refusal as exc:
                self.assertEqual("bucket_carries_no_demand", exc.key,
                                 "%s is an accepted vector refused for a "
                                 "reason other than the quiet stage: %s"
                                 % (name, exc.message))
                continue
            compiled_any = True
            for stage in compiled["stages"]:
                for flag in ("below_request_interval", "below_wake_period",
                             "below_composed_floor"):
                    self.assertFalse(stage["floors"][flag],
                                     "%s stage %d: %s"
                                     % (name, stage["bucket"] + 1, flag))
        self.assertTrue(compiled_any,
                        "no accepted vector compiled, so nothing was checked "
                        "against a floor")


class FloorsAreReusedNotRestated(Case):
    """That the compiler CALLS the shared definitions, with teeth."""

    class StandIn:
        """A floor module that reports one fixed answer.

        If the compiler restated the floors instead of calling what it was
        handed, the good vector would still compile and this case would pass
        for the wrong reason -- which is why the assertion is that the verdict
        CHANGES.
        """
        WAKE_PERIOD_SECONDS = 0.1

        @staticmethod
        def floors(rate, duration_seconds, previous_rate=None):
            return {
                "request_interval_seconds": 1.0 / rate,
                "below_request_interval": True,
                "below_wake_period": False,
                "previous_wake_period_seconds": 0.1,
                "previous_rate_known": previous_rate is not None,
                "below_composed_floor": False,
            }

    def test_the_compiler_uses_the_floor_module_it_is_handed(self):
        path = os.path.join(GOLDEN, LOOKUP_GAP)
        self.assertEqual(12, len(compiler.compile_file(path)["stages"]))
        with self.assertRaises(ss.Refusal) as caught:
            compiler.compile_file(path, floors_module=self.StandIn)
        self.assertEqual("measurement_stage_below_the_request_interval_floor",
                         caught.exception.key)

    def test_the_compiler_declares_no_floor_of_its_own(self):
        source = read(os.path.join(HERE, "compile.py"))
        self.assertNotIn("def floors(", source,
                         "the compiler defines its own floor predicate; the "
                         "three floors are reused, not restated")
        self.assertNotIn("WAKE_PERIOD_SECONDS =", source,
                         "the compiler declares its own wake period, which can "
                         "drift from the runner's")
        self.assertNotIn("def wake_period(", source)

    def test_the_floor_definitions_are_loaded_from_the_shared_file(self):
        module = compiler._load_floor_definitions()
        self.assertEqual(GT.WAKE_PERIOD_SECONDS, module.WAKE_PERIOD_SECONDS)
        self.assertEqual(GT.WAKE_MIN_SECONDS, module.WAKE_MIN_SECONDS)
        self.assertEqual(GT.floors(18.0, 10, previous_rate=None),
                         module.floors(18.0, 10, previous_rate=None))

    def test_an_unreadable_floor_definition_refuses(self):
        refuses(self,
                lambda: compiler._load_floor_definitions(
                    os.path.join(HERE, "no-such-floors.py")),
                "the_floor_definitions_are_not_readable")


class ZeroDemand(Case):
    """One of the three accepted vectors is uncompilable, correctly."""

    def test_the_on_the_edge_vector_is_refused(self):
        exc = refuses(
            self,
            lambda: compiler.compile_file(os.path.join(GOLDEN, ON_THE_EDGE)),
            "bucket_carries_no_demand")
        self.assertIn("bucket 0", exc.message)
        self.assertIn("exactly 0", exc.message)
        self.assertIn("rate > 0", exc.message)

    def test_a_negative_bucket_is_refused_under_the_same_key(self):
        """Non-positive, not merely zero -- and the floors cannot catch it.

        A negative demand value compiles to a negative rate, whose request
        interval `1/rate` is negative too, so no stage is ever shorter than it
        and every floor passes silently. The schema refuses such a series, but
        `compile_document` is reachable without re-validation and already
        re-checks integrality for that reason, so the same standard applies
        here. Asserted through the arithmetic rather than by inspection: the
        same document with the sign flipped back compiles.
        """
        doc = copy.deepcopy(golden(LOOKUP_GAP))
        doc["demand"]["values"][2] = -38
        exc = refuses(self, lambda: compiler.compile_document(doc),
                      "bucket_carries_no_demand")
        self.assertIn("bucket 2", exc.message)
        self.assertIn("-38", exc.message)
        self.assertIn("below 0", exc.message)
        doc["demand"]["values"][2] = 38
        self.assertEqual(12, len(compiler.compile_document(doc)["stages"]),
                         "the sign was the only thing wrong with it, so this "
                         "case did not catch what it claims to")

    def test_each_anchor_term_alone_can_turn_the_rate_non_positive(self):
        """The reason the guard is on the computed rate, not on the demand.

        A rate's sign is the product of five fields. Guarding the demand value
        alone left four ways to compile a NEGATIVE-rate profile that cleared
        every floor silently -- `floors()` derives `1.0/rate`, which goes
        negative with it, so no stage is ever shorter than its own interval.
        Each of the four is driven here, and `numerator = 0` with it, which
        reached `floors()` as a raw ZeroDivisionError before.
        """
        cases = {
            "denominator": ("anchoring",
                            "source_counts_per_capacity_unit", -1),
            "numerator": ("anchoring",
                          "source_counts_per_capacity_unit", -200),
            "zero numerator": ("anchoring",
                               "source_counts_per_capacity_unit", 0),
            "scale": ("demand", None, -1000),
        }
        for label, (block, sub, value) in cases.items():
            doc = copy.deepcopy(golden(LOOKUP_GAP))
            target = doc[block][sub] if sub else doc[block]
            field = "scale" if label == "scale" else label.split()[-1]
            self.assertIn(field, target, label)
            target[field] = value
            with self.subTest(label):
                exc = refuses(self, lambda d=doc: compiler.compile_document(d),
                              "bucket_carries_no_demand")
                self.assertIn("bucket 0", exc.message)

    def test_the_vector_really_opens_with_a_zero_over_zero_source_counts(self):
        doc = golden(ON_THE_EDGE)
        self.assertEqual(0, doc["demand"]["values"][0])
        factor = doc["reaggregation"]["factor"]
        self.assertEqual([0] * factor,
                         doc["source_counts"]["values"][:factor],
                         "the zero bucket is not backed by genuinely zero "
                         "source counts, so this is not the case it claims")

    def test_the_rule_is_the_runners_and_the_suite_reads_it_there(self):
        """Not a compiler defect, and the claim is grounded in the source.

        The runner rejects `rate <= 0` with no lower bound beneath it, so it
        cannot express a quiet stage at all. Read out of its own file rather
        than asserted here, so a later reader cannot mistake the refusal for a
        bug to fix in the compiler.
        """
        source = read(RUNNER)
        self.assertIn("func validatePositiveRate(", source)
        self.assertIn("if rate <= 0 {", source)
        self.assertRegex(source, r"must be > 0")
        self.assertNotRegex(
            source, r"rate\s*<\s*minRate",
            "the runner grew a lower bound below which a rate is clamped; the "
            "zero-demand refusal's reasoning needs rechecking")

    def test_the_output_file_is_not_written_when_a_scenario_is_refused(self):
        out = os.path.join(self.tmp, "never-written.yaml")
        self.assertEqual(1, run_cli([os.path.join(GOLDEN, ON_THE_EDGE),
                                     "-o", out]))
        self.assertFalse(os.path.exists(out),
                         "a refused scenario left a profile behind")

    def setUp(self):
        self.tmp = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.tmp)


class Output(Case):
    """The emitted profile: byte-identity, determinism, and the key set."""

    def test_the_compiled_profile_equals_the_hand_written_one(self):
        text = compiler.render_profile(
            compiler.compile_file(os.path.join(GOLDEN, LOOKUP_GAP)))
        self.assertEqual(read(EXPECTED_PROFILE), text,
                         "the compiled profile differs from the hand-written "
                         "expected profile. That file is committed and "
                         "generated by nothing: if the compiler is right, the "
                         "change belongs in neither and needs a human")

    def test_two_compilations_to_separate_files_are_byte_identical(self):
        first = os.path.join(self.tmp, "one.yaml")
        second = os.path.join(self.tmp, "two.yaml")
        for out in (first, second):
            self.assertEqual(
                0, run_cli([os.path.join(GOLDEN, LOOKUP_GAP), "-o", out]))
        self.assertEqual(read(first), read(second))
        self.assertEqual(read(EXPECTED_PROFILE), read(first))

    def test_an_existing_output_file_is_never_overwritten(self):
        """The pin's only mechanical protection.

        `test_the_compiled_profile_equals_the_hand_written_one` compares the
        committed file against compiled output, so a REGENERATED file matches
        by construction and that case passes while pinning nothing. Nothing can
        detect the loss afterwards, so the write refuses beforehand -- here
        against the committed pin itself, whose bytes are asserted unchanged
        after the attempt.
        """
        before = read(EXPECTED_PROFILE)
        refuses(self,
                lambda: compiler.write_profile("anything", EXPECTED_PROFILE),
                "the_output_file_already_exists")
        self.assertEqual(before, read(EXPECTED_PROFILE),
                         "the refused write still touched the file")
        out = os.path.join(self.tmp, "fresh.yaml")
        self.assertEqual(0, run_cli([os.path.join(GOLDEN, LOOKUP_GAP),
                                     "-o", out]))
        self.assertEqual(1, run_cli([os.path.join(GOLDEN, LOOKUP_GAP),
                                     "-o", out]),
                         "the second compile to the same path was allowed")

    def test_with_no_output_flag_the_profile_goes_to_stdout(self):
        """The documented default, which both other CLI cases bypass."""
        captured = io.StringIO()
        with contextlib.redirect_stdout(captured):
            with contextlib.redirect_stderr(io.StringIO()):
                rc = compiler.main([os.path.join(GOLDEN, LOOKUP_GAP)])
        self.assertEqual(0, rc)
        self.assertEqual(read(EXPECTED_PROFILE), captured.getvalue())

    def test_the_profile_names_the_scenario_by_id_and_hash_not_by_path(self):
        """So the output is a function of the scenario's content.

        The same bytes under a different filename must compile to the same
        profile; a path in the header would make that false.
        """
        doc = golden(LOOKUP_GAP)
        text = compiler.render_profile(compiler.compile_document(doc))
        self.assertEqual(read(EXPECTED_PROFILE), text,
                         "compiling the document alone, with no path in hand "
                         "at all, produced different bytes from compiling the "
                         "file -- so the output is not a function of the "
                         "scenario's content")
        self.assertIn(doc["registration"]["content_sha256"], text)
        self.assertIn(doc["scenario_id"], text)
        self.assertNotIn(LOOKUP_GAP, text,
                         "the profile names the scenario's filename, so a "
                         "renamed copy of the same bytes would compile to a "
                         "different profile")
        self.assertNotIn(GOLDEN, text)

    def test_the_emitted_keys_are_a_subset_of_the_runners_json_tags(self):
        """Strict unmarshalling turns one stray key into a parse failure.

        Scoped to the `Stage` struct's own body, which is the only struct
        `Profile.Stages` decodes into. Scraped from the whole file, `rate` and
        `duration` are also supplied by `NamedStage` and `RampStage` -- so a
        rename of `Stage`'s tags alone would leave this green while every
        compiled profile became a hard parse error, which is the one failure
        this case exists to catch.
        """
        source = read(RUNNER)
        stage_body = re.search(r"\ntype Stage struct \{(.*?)\n\}",
                               source, re.DOTALL)
        self.assertIsNotNone(stage_body,
                             "no `type Stage struct` was found in %s; the "
                             "output contract has moved" % RUNNER)
        tags = {match.group(1).split(",")[0]
                for match in re.finditer(r'json:"([^"]+)"',
                                         stage_body.group(1))}
        self.assertTrue(tags, "no json tags were parsed out of Stage")
        self.assertNotIn("from", tags,
                         "the scrape reached past Stage into RampStage, so it "
                         "is not scoped to the struct it claims")

        profile_body = re.search(r"\ntype Profile struct \{(.*?)\n\}",
                                 source, re.DOTALL)
        self.assertIsNotNone(profile_body, "no `type Profile struct` in %s"
                             % RUNNER)
        tags |= {match.group(1).split(",")[0]
                 for match in re.finditer(r'json:"([^"]+)"',
                                          profile_body.group(1))}
        self.assertIn("stages", tags)

        text = read(EXPECTED_PROFILE)
        body = [line for line in text.splitlines()
                if line and not line.lstrip().startswith("#")]
        emitted = set()
        for line in body:
            top = re.match(r"^([A-Za-z_][\w-]*):", line)
            if top:
                emitted.add(top.group(1))
            emitted.update(re.findall(r"[{,]\s*([A-Za-z_][\w-]*)\s*:", line))
        self.assertEqual({"stages", "rate", "duration"}, emitted,
                         "the emitted key set changed")
        self.assertTrue(emitted <= tags,
                        "the profile emits %s, which the runner's structs do "
                        "not declare -- strict unmarshalling makes that a hard "
                        "parse error" % sorted(emitted - tags))

    def test_the_profile_carries_one_stage_per_bucket_in_series_order(self):
        doc = golden(LOOKUP_GAP)
        text = read(EXPECTED_PROFILE)
        stages = re.findall(r"^  - \{rate: ([^,]+), duration: \"([^\"]+)\"\}$",
                            text, re.MULTILINE)
        self.assertEqual(len(doc["demand"]["values"]), len(stages))
        self.assertEqual(
            [compiler.format_rate(
                compiler.rate_of(value, doc["demand"]["scale"], 200, 1, 10))
             for value in doc["demand"]["values"]],
            [rate for rate, _ in stages])
        self.assertEqual({"10s"}, {duration for _, duration in stages})

    def test_the_header_states_the_scenarios_own_anchor_numbers(self):
        """The formula line is what a reader checks the rates against.

        Nothing read those four numbers back against the scenario, and for the
        pinned vector `scale` is 1000 while `denominator` is 1 -- so swapping
        the two is invisible in the committed bytes while making the published
        arithmetic wrong. Each is asserted in its own position, and the whole
        line is rebuilt from the document and compared.
        """
        doc = golden(LOOKUP_GAP)
        anchor = doc["anchoring"]["source_counts_per_capacity_unit"]
        line = [l for l in read(EXPECTED_PROFILE).splitlines()
                if "rate of bucket i:" in l]
        self.assertEqual(1, len(line), "no single anchor-formula line")
        self.assertEqual(
            "# rate of bucket i: demand.values[i] * %d / (%d * %d * %d) req/s,"
            % (anchor["numerator"], doc["demand"]["scale"],
               anchor["denominator"],
               doc["reaggregation"]["target_bucket_seconds"]),
            line[0])
        self.assertNotEqual(
            doc["demand"]["scale"], anchor["denominator"],
            "scale and denominator are equal in this vector, so their order in "
            "the header is untested and this case proves nothing")

    def test_the_profile_states_that_it_is_generated(self):
        text = read(EXPECTED_PROFILE)
        self.assertIn("GENERATED by profiles/compile.py", text)
        self.assertIn("do not edit", text)

    def setUp(self):
        self.tmp = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.tmp)


class DeclaredPaths(Case):
    """Every path the compiler declares it reads, asserted to resolve.

    A refusal for an unresolvable path is not a test that the declared ones
    resolve: two earlier stories in this component shipped a declared path that
    resolved in no committed record because each tool refused only UNKNOWN
    paths.
    """

    def test_every_declared_path_resolves_in_every_accepted_vector(self):
        self.assertTrue(accepted_vectors(), "no accepted vectors were found")
        for name in accepted_vectors():
            doc = golden(name)
            for path in sorted(compiler.SCENARIO_PATHS):
                self.assertTrue(
                    ss.has_path(doc, path),
                    "`%s` is declared read by the compiler and resolves in no "
                    "committed vector (%s)" % (path, name))
                self.assertIsNotNone(ss.dig(doc, path), "%s in %s"
                                     % (path, name))

    def test_every_declared_path_has_a_reason(self):
        for path, why in compiler.SCENARIO_PATHS.items():
            self.assertTrue(why.strip(), path)

    def test_an_absent_declared_field_refuses_naming_itself(self):
        doc = copy.deepcopy(golden(LOOKUP_GAP))
        del doc["reaggregation"]["target_bucket_seconds"]
        exc = refuses(self, lambda: compiler.compile_document(doc),
                      "a_declared_scenario_field_does_not_resolve")
        self.assertIn("reaggregation.target_bucket_seconds", exc.message)

    def test_a_fractional_or_non_positive_interval_refuses(self):
        """Truncation is the failure, not an invalid value.

        `format_duration` emits whole seconds, so 10.5 used to render
        `duration: "10s"` while the floor check ran at the true 10.5 -- the
        profile and the judgement that admitted it described different runs --
        and 0.5 rendered `"0s"`, which the runner rejects outright. Both are
        refused before anything is rendered.
        """
        for bad in (10.5, 0.5, 0, -10):
            doc = copy.deepcopy(golden(LOOKUP_GAP))
            doc["observation_interval_seconds"] = bad
            doc["reaggregation"]["target_bucket_seconds"] = bad
            with self.subTest(interval=bad):
                exc = refuses(
                    self, lambda d=doc: compiler.compile_document(d),
                    "the_observation_interval_is_not_a_positive_whole_"
                    "number_of_seconds")
                self.assertIn(repr(bad), exc.message)

    def test_a_demand_series_that_is_not_a_non_empty_list_refuses(self):
        for bad in (5, {}, [], None):
            doc = copy.deepcopy(golden(LOOKUP_GAP))
            doc["demand"]["values"] = bad
            with self.subTest(values=bad):
                refuses(self, lambda d=doc: compiler.compile_document(d),
                        "the_demand_series_is_not_a_non_empty_list")

    def test_an_uncomputable_rate_refuses_rather_than_raising(self):
        """Every failure of this component is one keyed refusal.

        Three raw exceptions escaped the contract on the library path: a zero
        anchor denominator (ZeroDivisionError out of `Fraction`), a fractional
        anchor term (TypeError, since `Fraction` takes no float -- the anchor,
        not the width, because a fractional WIDTH is caught one step earlier by
        the interval rule), and a demand value too large for any double
        (OverflowError on the conversion the floor check needs).
        """
        mutations = {
            "zero denominator": lambda d: d["anchoring"][
                "source_counts_per_capacity_unit"].update(denominator=0),
            "fractional anchor term": lambda d: d["anchoring"][
                "source_counts_per_capacity_unit"].update(numerator=200.5),
            "a magnitude no double holds": lambda d: d["demand"][
                "values"].__setitem__(0, 10 ** 400),
        }
        for label, mutate in mutations.items():
            doc = copy.deepcopy(golden(LOOKUP_GAP))
            mutate(doc)
            with self.subTest(label):
                refuses(self, lambda d=doc: compiler.compile_document(d),
                        "the_rate_is_not_computable_from_the_declared_fields")

    def test_a_non_integer_demand_value_refuses_naming_its_index(self):
        doc = copy.deepcopy(golden(LOOKUP_GAP))
        doc["demand"]["values"][3] = 2000.5
        exc = refuses(
            self, lambda: compiler.compile_document(doc),
            "a_demand_bucket_is_not_a_whole_number_at_the_declared_scale")
        self.assertIn("[3]", exc.message)


class RefusalKeys(Case):
    """The compiler's keys are its own, closed, and all of them grade."""

    def test_the_compiler_never_extends_the_schemas_key_set(self):
        overlap = set(compiler.COMPILER_REFUSAL_KEYS) & set(ss.REFUSAL_KEYS)
        self.assertEqual(set(), overlap,
                         "the compiler and the schema share the refusal key(s) "
                         "%s, so a caller cannot tell which tool refused"
                         % sorted(overlap))

    def test_the_readme_carries_every_refusal_key_the_tool_can_raise(self):
        """A refusal a reader cannot look up is a refusal nobody can act on.

        The same standard `test_scenario_schema.py` holds `SCHEMA.md` to. This
        component has no generated document for the compiler, so the README's
        compiler section is where a key is published.
        """
        readme = read(os.path.join(HERE, "README.md"))
        missing = [key for key in compiler.COMPILER_REFUSAL_KEYS
                   if key not in readme]
        self.assertEqual([], missing,
                         "profiles/README.md does not document %s" % missing)

    def test_every_declared_key_has_a_reason(self):
        for key, why in compiler.COMPILER_REFUSAL_KEYS.items():
            self.assertTrue(why.strip(), key)
            self.assertGreater(len(why), 40, key)

    def test_a_schema_refusal_propagates_with_the_schemas_own_key(self):
        """A file the schema refuses is refused under the SCHEMA's key.

        Re-reporting it under a compiler key would hide which rule was broken,
        and would make the compiler look like the thing that failed.
        """
        name = "refuse-recomputed-series-disagrees.json"
        path = os.path.join(GOLDEN, name)
        self.assertTrue(os.path.exists(path), path)
        with self.assertRaises(ss.Refusal) as caught:
            compiler.compile_file(path)
        self.assertIn(caught.exception.key, ss.REFUSAL_KEYS)
        self.assertNotIn(caught.exception.key, compiler.COMPILER_REFUSAL_KEYS)

    def test_the_declared_keys_are_the_ones_the_source_raises(self):
        """Nothing is refused under an undeclared key.

        The complement -- that every declared key is actually reached -- is
        `tearDownModule`, which runs after the whole suite rather than at
        whatever position unittest would schedule a test case in.
        """
        source = read(os.path.join(HERE, "compile.py"))
        raised = set(re.findall(r'Refusal\(\s*\n?\s*"([a-z_]+)"', source))
        self.assertTrue(raised, "no refusal keys were parsed out of compile.py")
        self.assertEqual(
            set(), raised - set(compiler.COMPILER_REFUSAL_KEYS),
            "the compiler raises undeclared key(s) %s"
            % sorted(raised - set(compiler.COMPILER_REFUSAL_KEYS)))


class ControlStageClauseIsUnexercised(Case):
    """CAP-7's labelled-control-stage clause has no input, and says so.

    CAP-7 permits a stage explicitly labelled a control stage to sit below a
    floor. The schema declares no such field and no committed scenario carries
    one, so the clause cannot be exercised and this story does not claim it. A
    future control stage needs a declared schema field first, and asserting the
    absence here is what will fail when one arrives without this being revisited.
    """

    def test_the_schema_declares_no_control_stage_field(self):
        names = ss.structural_field_names()
        self.assertEqual(
            [], [n for n in names if "control" in n.lower()],
            "the schema grew a control-stage field; the compiler's floor "
            "refusal is unconditional and now needs the labelled exception")

    def test_no_committed_vector_carries_a_control_stage(self):
        for name in accepted_vectors():
            text = read(os.path.join(GOLDEN, name))
            self.assertNotIn("control_stage", text, name)
            self.assertNotIn("control stage", text.lower(), name)


class SchemaPropertiesThisCompilerRestsOn(Case):
    """Schema guarantees the compiler's published reasoning depends on.

    Asserted here in the manner of `ControlStageClauseIsUnexercised`: if the
    schema relaxes one of them, this fails rather than three documents quietly
    becoming wrong.
    """

    def test_the_schema_pins_the_target_width_to_the_observation_interval(self):
        """The step that makes `rate x duration` the bucket's own count.

        The compiler divides by `reaggregation.target_bucket_seconds` and holds
        each stage for `observation_interval_seconds`. Those are two fields, and
        the whole floor-A reachability argument published in README.md,
        compile.py and this story's record collapses if they can differ. The
        schema refuses a file where they do, and the refusal key is asserted
        rather than a line number cited -- a line number goes stale silently.
        """
        for name in accepted_vectors():
            doc = golden(name)
            self.assertEqual(doc["observation_interval_seconds"],
                             doc["reaggregation"]["target_bucket_seconds"],
                             name)
        doc = copy.deepcopy(golden(LOOKUP_GAP))
        doc["reaggregation"]["target_bucket_seconds"] = \
            doc["observation_interval_seconds"] * 2
        doc["registration"]["content_sha256"] = ss.scenario_content_hash(doc)
        with self.assertRaises(ss.Refusal) as caught:
            ss.validate(doc, os.path.join(GOLDEN, LOOKUP_GAP))
        self.assertEqual("span_interval_and_series_length_disagree",
                         caught.exception.key,
                         "the schema no longer pins the target bucket width to "
                         "the observation interval, so `rate x duration` is no "
                         "longer the bucket's own source count and three "
                         "documents now say something false")

    def test_the_compiler_refuses_a_document_where_the_two_differ(self):
        """The compiler's own half of the pin, on the path that does not
        re-validate.

        Asserted by consequence as well as by key: a target width of 5 s
        against a 10 s interval doubles every rate while the emitted duration
        still says 10 s, so the profile would state a demand the scenario does
        not carry.
        """
        doc = copy.deepcopy(golden(LOOKUP_GAP))
        doc["reaggregation"]["target_bucket_seconds"] = 5
        exc = refuses(self, lambda: compiler.compile_document(doc),
                      "the_target_bucket_width_is_not_the_observation_interval")
        self.assertIn("5", exc.message)
        self.assertIn("10", exc.message)
        self.assertEqual(
            Fraction(36),
            compiler.rate_of(900, 1000, 200, 1, 5),
            "the ratio this refusal prevents is not the one the case assumes")


class Provisionality(Case):
    """Provisionality gates the freeze, not compilation."""

    def test_a_provisional_scenario_still_compiles(self):
        doc = golden(LOOKUP_GAP)
        self.assertTrue(doc["provisional"],
                        "the vector is no longer provisional, so this case no "
                        "longer shows that provisionality does not gate "
                        "compilation")
        self.assertEqual(
            12,
            len(compiler.compile_file(os.path.join(GOLDEN, LOOKUP_GAP))
                ["stages"]))

    def test_the_compiler_reads_neither_provisional_nor_awaiting(self):
        for path in compiler.SCENARIO_PATHS:
            self.assertNotIn(path.split(".")[0], ("provisional", "awaiting"))
        source = read(os.path.join(HERE, "compile.py"))
        for forbidden in ('"provisional"', "'provisional'",
                          '"awaiting"', "'awaiting'"):
            self.assertNotIn(forbidden, source,
                             "the compiler reads %s to decide whether to "
                             "compile; provisionality gates the freeze, not "
                             "compilation" % forbidden)


class Wiring(Case):
    """That the gate actually runs this suite, and names what it runs.

    The suite COUNT is graded here rather than only in the Makefile's prose,
    against the recipe's actual suite list -- the thing that can go stale --
    rather than against a number on its own. Story 9.7's own wiring case used
    to pin the stale string `seven suites`; Story 9.8 changed it to read the
    list too, so the count is now graded in two places and neither is a word.
    """

    def recipe(self):
        makefile = read(os.path.join(BENCHMARK, "Makefile"))
        start = makefile.index("check-profiles: ")
        rest = makefile[start:]
        end = rest.index("\n\n") if "\n\n" in rest else len(rest)
        return rest[:end]

    def test_the_gate_runs_this_suite(self):
        self.assertIn("python3 test_compile.py", self.recipe(),
                      "check-profiles does not run this suite")

    def test_the_gates_description_names_the_current_number_of_suites(self):
        """Derived from the recipe's own list, never from a literal.

        This case pinned `9` and the string `"nine suites"` until Story 9.13
        added the tenth suite and moved it to the derivation
        `test_generate.py` and `test_split.py` already used. A hardcoded count
        beside a derivation is the stale-count defect this component kept
        hitting: it fails for the right reason exactly once and then has to be
        edited by hand in every later story.
        """
        makefile = read(os.path.join(BENCHMARK, "Makefile"))
        recipe = self.recipe()
        suites = re.findall(r"python3 (test_\w+\.py)", recipe)
        self.assertEqual(sorted(set(suites)), sorted(suites),
                         "a suite is listed twice in the recipe")
        words = {8: "eight", 9: "nine", 10: "ten", 11: "eleven", 12: "twelve"}
        self.assertIn(len(suites), words,
                      "check-profiles runs %d suites and this case has no "
                      "word for that count; extend the table rather than "
                      "deleting the assertion" % len(suites))
        self.assertIn("%s suites" % words[len(suites)], makefile,
                      "check-profiles runs %d suites (%s) and the Makefile's "
                      "own description does not say so" % (len(suites), suites))
        for suite in suites:
            self.assertTrue(os.path.exists(os.path.join(HERE, suite)), suite)

    def test_the_skip_guard_stays_joined_to_the_run(self):
        guard = [line for line in self.recipe().splitlines()
                 if "python3 not found" in line]
        self.assertEqual(1, len(guard))
        self.assertTrue(guard[0].rstrip().endswith("; \\"),
                        "the skip guard must stay joined to its run with "
                        "`; \\` or the suites run anyway and fail with 127")

    def test_the_skip_notice_names_the_compiler(self):
        guard = [line for line in self.recipe().splitlines()
                 if "python3 not found" in line][0]
        self.assertIn("compiler", guard,
                      "the skip notice does not say the compiler went "
                      "unverified in a run without python3")

    def test_the_readme_documents_the_compiler(self):
        readme = read(os.path.join(HERE, "README.md"))
        for name in ("compile.py", "test_compile.py", "expected-profile-",
                     "bucket_carries_no_demand"):
            self.assertIn(name, readme, name)
        for claim in ("generated output",
                      "hand-written",
                      "unexercised",
                      "round-trips to the same IEEE-754 double"):
            self.assertIn(claim, readme, claim)


if __name__ == "__main__":
    unittest.main(verbosity=2)
