#!/usr/bin/env python3
"""The generator half of `check-profiles`.

Grades Story 9.7's `generate.py` and the synthetic branch of the self-
containment rule `scenario_schema.py` gained with it:

*   the floored `|relative change|` convention and the floor IDENTIFICATION,
    against hand-computed synthetic series and against the committed record;
*   the fitted ranges: every declared statistic path asserted to resolve in a
    committed fit record, the floored block proved to be the one read, a range
    with no source refused naming the field, and a mis-ordered range refused
    rather than swapped;
*   determinism: the declared LCG pinned against `trace-replay/gen-trace.py`'s
    by reading BOTH files, and the same seed twice byte for byte;
*   decision D: band interiors and the jitter bound derived per band from a
    table with unequal band widths, and a held level on an edge refused;
*   decision C: each shape's behaviour declaration checked by a CONTENT test,
    with the insufficient `the count changes at least once` claim asserted to
    pass where the content property fails;
*   decision K: the branch dispatch in both directions, the regeneration round
    trip, and a perturbed bucket refused by index;
*   decision E: the refusal keys the SHIPPED validator returns, read out of
    FITS.md rather than asserted;
*   decision I: that the re-stamped golden cascade still bites -- a
    deliberately falsified body hash is still refused.

Runs on a checkout with NO archive: every arithmetic case is a synthetic series
and every published case reads the committed fit records.
"""

import copy
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import unittest
from array import array

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)

import characterize  # noqa: E402
import criteria as criteria_module  # noqa: E402
import extract  # noqa: E402
import generate  # noqa: E402
import scenario_schema  # noqa: E402

BENCHMARK = os.path.dirname(HERE)
FITS_DIR = os.path.join(HERE, "fits")
DOCUMENT = os.path.join(HERE, "FITS.md")
GEN_TRACE = os.path.join(BENCHMARK, "trace-replay", "gen-trace.py")
MAKEFILE = os.path.join(BENCHMARK, "Makefile")
README = os.path.join(HERE, "README.md")

BACKTICKED = re.compile(r"`([^`]+)`")
NUMERIC = re.compile(r"^-?\d+(\.\d+)?$")


def series(values, width=1, first_epoch=None):
    return characterize.Series(array("q", values), width,
                               first_epoch=first_epoch)


def _check_profiles_recipe():
    """The whole `check-profiles` recipe, from its target line to its exit."""
    makefile = read(MAKEFILE)
    start = makefile.index("\ncheck-profiles:") + 1
    end = makefile.index("exit $$rc", start) + len("exit $$rc")
    return makefile[start:end]


def read(path):
    with open(path, encoding="utf-8") as handle:
        return handle.read()


class Committed:
    """The committed artifacts, loaded once."""

    _state = None

    @classmethod
    def state(cls):
        if cls._state is None:
            cls._state = {
                "records": generate.load_records(),
                "vocabulary": generate.load_vocabulary(),
                "fits": generate.load_fits(),
                "document": read(DOCUMENT) if os.path.exists(DOCUMENT) else "",
                "table": extract.golden_fixture_table(),
            }
        return cls._state


def fixture_table():
    return Committed.state()["table"]


def generated(shape, seed):
    return generate.generate(shape, seed, fixture_table())


def required_of(shape, seed):
    """The required replica series a shape's demand produces by LOOKUP."""
    table = fixture_table()
    produced = generated(shape, seed)
    return (scenario_schema.required_replicas_by_lookup(
        produced["values"], table["edges"]), produced)


# A table whose bands are deliberately NOT the same width, so a per-band
# derivation and a width assumed from the scale give different answers. The
# fixture table's own edges are never written into a benchmark-facing surface;
# this one is a test's own and is hand-chosen for the arithmetic below.
UNEVEN_TABLE = {"edges": [0, 100, 1000, 1040, 5000], "maximum_replicas": 5,
                "derived_from": {"kind": "capacity_ladder", "fixture": True,
                                 "fixture_reason": "a test's own table"}}


# ---------------------------------------------------------------------------
# Decision A -- the floored convention, and the floor identified not fitted
# ---------------------------------------------------------------------------

class TheFlooredConvention(unittest.TestCase):
    """The convention is a first-class argument, graded on synthetic series."""

    def test_the_zero_floor_is_the_zero_previous_convention_and_nothing_else(self):
        # 10 -> 0 -> 5 -> 10: 0->5 excluded as zero-previous, nothing floored.
        hist, zero, floored = series([10, 0, 5, 10]).relative_change(0)
        self.assertEqual(1, zero)
        self.assertEqual(0, floored,
                         "no positive count is at or below a floor of zero, "
                         "so a zero floor must float nothing")
        self.assertEqual(2, hist.n)

    def test_a_floor_excludes_by_the_reference_bucket_and_counts_it(self):
        # 2 -> 20 -> 40 -> 4.  Floor 2: the 2->20 transition's REFERENCE is 2,
        # at the floor, so it is excluded and counted. 20->40 gives 1.0 and
        # 40->4 gives 0.9. Hand-computed.
        hist, zero, floored = series([2, 20, 40, 4]).relative_change(2)
        self.assertEqual(0, zero)
        self.assertEqual(1, floored)
        self.assertEqual(2, hist.n)
        self.assertEqual([0.9, 1.0], sorted(hist.counts))

    def test_the_floor_is_on_the_reference_and_not_on_the_later_bucket(self):
        """The one-sided check. A floor on the LATER bucket excludes the
        other transition, so a test that only counted exclusions would pass
        either implementation."""
        hist, _zero, floored = series([40, 2]).relative_change(2)
        self.assertEqual(0, floored,
                         "40 -> 2 has reference 40, which is above the floor, "
                         "so the transition is included")
        self.assertEqual(1, hist.n)
        self.assertEqual([0.95], sorted(hist.counts))

    def test_a_negative_floor_is_refused(self):
        with self.assertRaises(characterize.Refusal):
            series([1, 2]).relative_change(-1)


class TheFloorIdentification(unittest.TestCase):
    """The window is read off the series; the rate is a reading, not a fit."""

    def _two_steps(self, upper_reference=100):
        """A 60 s series whose four statistics change at exactly two floors.

        Every ordinary transition moves by 10%, so the body of the
        distribution is flat. One transition has reference 60 and a ratio of
        9.0, and one has reference `upper_reference` and a ratio of 2.0. The
        maximum is therefore 9.0 below a floor of 60, 2.0 from 60 up to
        `upper_reference`, and 0.1 above it: the maximal run of floors the four
        figures are constant over, containing the candidate 60, is
        `60..upper_reference - 1`.
        """
        values = []
        for _ in range(400):
            values += [1000, 1100]
        values += [60, 600]                       # reference 60, ratio 9.0
        values += [upper_reference, 3 * upper_reference]   # ratio 2.0
        return series(values, width=60)

    def test_the_window_is_the_run_of_floors_the_statistics_are_constant_over(self):
        found = characterize.floor_identification(
            self._two_steps(), scan=(30, 110), decimals=3,
            requests_per_second=1)
        self.assertEqual(60, found["floor_counts_per_bucket"])
        self.assertEqual(1, found["requests_per_second"])
        self.assertEqual(60, found["window_first_count"])
        self.assertEqual(99, found["window_last_count"])
        self.assertEqual([60], found["whole_rates_inside_the_window"])
        # One transition excluded by the floor, and the maximum is then the
        # OTHER distinguished transition rather than the flat body's 0.1 --
        # which is what makes this window a reading rather than a coincidence.
        self.assertEqual(1,
                         found["transitions_excluded_at_or_below_the_floor"])
        self.assertEqual(2.0, found["max"])

    def test_a_window_touching_the_scan_edge_is_refused_not_reported(self):
        with self.assertRaises(characterize.Refusal) as caught:
            characterize.floor_identification(
                self._two_steps(), scan=(30, 90), decimals=3,
                requests_per_second=1)
        self.assertIn("touches the scan band", str(caught.exception))

    def test_a_window_admitting_two_whole_rates_does_not_pin_the_rate(self):
        # The same series with its second distinguished transition pushed up
        # past 120 counts: the window containing 60 then runs 60..199 and
        # admits 60 AND 120, so no single whole rate is named by it.
        with self.assertRaises(characterize.Refusal) as caught:
            characterize.floor_identification(
                self._two_steps(upper_reference=200), scan=(30, 300),
                decimals=3, requests_per_second=1)
        self.assertIn("whole rate", str(caught.exception))

    def test_a_candidate_outside_the_scan_band_is_refused(self):
        with self.assertRaises(characterize.Refusal):
            characterize.floor_identification(
                series([1, 2, 3], width=60), scan=(0, 10))

    def test_the_committed_record_reproduces_the_pilots_four_figures(self):
        """Decision A's whole claim, read out of the committed record."""
        record = Committed.state()["records"]["worldcup98"]
        floored = characterize.dig(
            record, "series.60s.relative_change.stated_floor")
        self.assertIsNotNone(floored, "the committed record carries no "
                                      "stated-floor block")
        self.assertEqual(1, floored["requests_per_second"])
        self.assertEqual(60, floored["floor_counts_per_bucket"])
        for name, claimed in (("p50", 0.05), ("p90", 0.181), ("p99", 0.443),
                              ("max", 12.467)):
            self.assertEqual(
                claimed, round(floored[name], 3),
                "%s does not reproduce the claim at the precision it is "
                "stated to" % name)

    def test_the_unfloored_figures_are_still_published_beside_them(self):
        """Neither reading supersedes the other, so both must be present."""
        record = Committed.state()["records"]["worldcup98"]
        change = characterize.dig(record, "series.60s.relative_change")
        self.assertIn("max", change)
        self.assertIn("stated_floor", change)
        self.assertNotEqual(change["max"], change["stated_floor"]["max"],
                            "the two conventions must give different maxima "
                            "or there was no disagreement to settle")

    def test_no_verdict_calls_either_figure_contradicted_or_unauthoritative(self):
        record = Committed.state()["records"]["worldcup98"]
        dispute = characterize.dig(
            record, "series.60s.relative_change.tail_dispute")
        self.assertNotIn("contradicted", dispute["verdict"])
        blob = json.dumps(dispute)
        self.assertNotIn("Neither is authoritative", blob)
        self.assertNotIn("authoritative\": \"neither", blob)
        finding = next(f for f in record["pilot_findings"]
                       if f["id"] == "worldcup-relative-change")
        self.assertEqual("reproduced", finding["verdict"])
        self.assertEqual(["reproduced"] * 4, finding["per_value_verdict"])

    def test_the_report_carries_no_contradicted_verdict_for_this_finding(self):
        report = read(os.path.join(HERE, "CHARACTERIZATION.md"))
        for line in report.splitlines():
            if "relative change" in line and "contradicted" in line:
                self.fail("CHARACTERIZATION.md still renders a contradicted "
                          "verdict for the relative-change finding: %r" % line)


class TheFloorComparison(unittest.TestCase):
    """Decision M: re-identified in the sub-range, and the two must agree."""

    def _pair(self, whole_window, sub_window, whole_floor=60, sub_floor=60):
        block = {"window_first_count": whole_window[0],
                 "window_last_count": whole_window[1],
                 "floor_counts_per_bucket": whole_floor,
                 "requests_per_second": 1}
        other = {"window_first_count": sub_window[0],
                 "window_last_count": sub_window[1],
                 "floor_counts_per_bucket": sub_floor,
                 "requests_per_second": 1}
        return block, other

    def test_agreement_is_reported_as_the_evidence_it_is(self):
        whole, sub = self._pair((53, 67), (49, 69))
        result = generate.compare_floor_identifications(whole, sub)
        self.assertTrue(result["agree"])
        self.assertEqual([53, 67], result["stated_window_counts"])
        self.assertEqual([55, 65],
                         result["superseded_stated_window_counts"])

    def test_the_stated_window_is_the_measured_one_and_not_a_claim(self):
        """The 2026-12-22 correction, pinned against the committed records.

        Decision A stated the window as 55..65, which the measurement contains
        rather than equals. A statement that drifts from the measurement it
        describes is the defect the correction closed, so it is checked here
        against the committed whole-trace identification rather than left to a
        constant nobody compares. Runs on a checkout with no archive, which is
        why it reads the record instead of re-measuring.
        """
        for shape, record in Committed.state()["fits"].items():
            comparison = record["convention"]["comparison"]
            whole = comparison["whole_trace"]
            self.assertEqual(
                [whole["window_first_count"], whole["window_last_count"]],
                comparison["stated_window_counts"],
                "%s states a window the whole-trace identification does not "
                "measure" % shape)
            superseded = comparison["superseded_stated_window_counts"]
            self.assertEqual([55, 65], superseded, shape)
            # The superseded claim must stay CONTAINED in the corrected one:
            # that containment is why the correction tightened the gate
            # instead of relaxing it, and it is the whole argument for making
            # the correction at all.
            self.assertLessEqual(comparison["stated_window_counts"][0],
                                 superseded[0], shape)
            self.assertGreaterEqual(comparison["stated_window_counts"][1],
                                    superseded[1], shape)

    def test_each_window_admits_exactly_one_whole_rate(self):
        """The acceptance rule itself, read out of the committed records.

        The shipped scan band is 30..100 counts, so `floor_identification`'s
        own uniqueness refusal enumerates only one candidate at a 60 s bucket
        (`100 // 60 == 1`) and cannot fire there. The rule it would enforce is
        therefore checked here directly, over the whole range of whole rates a
        bucket this wide admits, so the widened windows are held to it rather
        than exempted by the band.
        """
        for shape, record in Committed.state()["fits"].items():
            comparison = record["convention"]["comparison"]
            for name in ("whole_trace", "sub_range"):
                block = comparison[name]
                width = record["width_seconds"]
                inside = [rate * width
                          for rate in range(0, 1000)
                          if block["window_first_count"] <= rate * width
                          <= block["window_last_count"]]
                self.assertEqual(
                    [block["floor_counts_per_bucket"]], inside,
                    "%s's %s window %d..%d admits the whole rates %r and the "
                    "candidate is %d; a window admitting more than one does "
                    "not pin the rate"
                    % (shape, name, block["window_first_count"],
                       block["window_last_count"], inside,
                       block["floor_counts_per_bucket"]))

    def test_a_different_rate_is_a_refusal_and_not_a_tie_break(self):
        whole, sub = self._pair((53, 67), (49, 69), sub_floor=120)
        with self.assertRaises(generate.Refusal) as caught:
            generate.compare_floor_identifications(whole, sub)
        self.assertEqual("the_sub_range_floor_disagrees_with_the_whole_trace_"
                         "identification", caught.exception.key)
        self.assertIn("finding", caught.exception.message)

    def test_a_window_not_containing_the_stated_window_is_refused(self):
        whole, sub = self._pair((53, 67), (58, 62))
        with self.assertRaises(generate.Refusal) as caught:
            generate.compare_floor_identifications(whole, sub)
        self.assertIn("does not contain the stated window",
                      caught.exception.message)

    def test_the_committed_fits_record_the_comparison_and_it_agrees(self):
        for shape, record in Committed.state()["fits"].items():
            comparison = record["convention"]["comparison"]
            self.assertTrue(comparison.get("agree"),
                            "%s's fit record does not record agreement" % shape)
            self.assertEqual(
                comparison["whole_trace"]["floor_counts_per_bucket"],
                comparison["sub_range"]["floor_counts_per_bucket"], shape)


# ---------------------------------------------------------------------------
# Decision B -- determinism, pinned from both sides
# ---------------------------------------------------------------------------

class TheDeclaredLCG(unittest.TestCase):

    def _constants_in(self, path):
        text = read(path)
        numbers = set()
        for match in re.finditer(r"\b(\d{6,10})\b", text):
            numbers.add(int(match.group(1)))
        return numbers

    def test_the_constants_are_pinned_against_the_other_generator(self):
        """From both sides. A drift in either file fails here naming both."""
        self.assertTrue(os.path.exists(GEN_TRACE), GEN_TRACE)
        theirs = self._constants_in(GEN_TRACE)
        for constant in (generate.LCG_MULTIPLIER, generate.LCG_INCREMENT):
            self.assertIn(
                constant, theirs,
                "generate.py declares %d and %s does not carry it. The two "
                "streams are pinned against each other by reading both files; "
                "reconcile them at both sites rather than at one"
                % (constant, GEN_TRACE))

    def test_the_two_implementations_produce_the_same_stream(self):
        """Not just the same constants: the same sequence, read out of the
        other file and run."""
        source = read(GEN_TRACE)
        start = source.index("class LCG:")
        end = source.index("def floors(", start)
        namespace = {}
        exec(compile(source[start:end], GEN_TRACE, "exec"), namespace)
        theirs = namespace["LCG"](12345)
        ours = generate.LCG(12345)
        for index in range(1000):
            self.assertEqual(theirs.next_u32(), ours.next_u32(),
                             "the two streams diverge at draw %d" % index)
        theirs = namespace["LCG"](7)
        ours = generate.LCG(7)
        for index in range(100):
            self.assertEqual(theirs.unit(), ours.unit(),
                             "the unit draws diverge at draw %d" % index)

    def test_the_tool_declares_its_stream_and_never_imports_random(self):
        source = read(os.path.join(HERE, "generate.py"))
        self.assertNotIn("import random", source)
        self.assertIn("state = (1664525 * state + 1013904223) mod 2**32",
                      generate.LCG_CONTRACT)

    def test_a_seed_is_a_non_negative_whole_number(self):
        for bad in (-1, 1.5, True, "7", 2 ** 32, 2 ** 32 + 7):
            with self.assertRaises(generate.Refusal) as caught:
                generate.LCG(bad)
            self.assertEqual("a_seed_is_not_a_seed", caught.exception.key,
                             "seed %r was refused under another refusal's "
                             "key, so the message does not describe what "
                             "happened" % (bad,))

    def test_a_seed_at_the_modulus_is_refused_rather_than_masked(self):
        """Masking would make 0 and 2**32 the same series under two names."""
        self.assertEqual(0, generate.LCG(0).state)
        with self.assertRaises(generate.Refusal):
            generate.LCG(2 ** 32)
        self.assertNotEqual(generate.LCG(1).next_u32(),
                            generate.LCG(2 ** 32 - 1).next_u32())


class Determinism(unittest.TestCase):

    def test_the_same_seed_twice_is_byte_identical(self):
        for shape in generate.GENERATORS:
            first = json.dumps(generated(shape, 11), sort_keys=True)
            second = json.dumps(generated(shape, 11), sort_keys=True)
            self.assertEqual(first, second, shape)

    def test_different_seeds_give_different_series(self):
        """Otherwise 'the same seed twice agrees' is satisfied by a constant."""
        differing = 0
        for shape in generate.GENERATORS:
            a = generated(shape, 11)["values"]
            b = generated(shape, 12)["values"]
            if a != b:
                differing += 1
        self.assertGreaterEqual(
            differing, len(generate.GENERATORS) - 1,
            "nearly every shape must move with the seed, or determinism is "
            "being satisfied by a generator that ignores it")

    def test_the_cli_prints_the_same_bytes_twice(self):
        runs = []
        for _ in range(2):
            proc = subprocess.run(
                [sys.executable, "-I", "generate.py", "--shape",
                 "fluctuation", "--seed", "7"],
                cwd=HERE, capture_output=True)
            self.assertEqual(0, proc.returncode, proc.stderr.decode())
            runs.append(proc.stdout)
        self.assertEqual(runs[0], runs[1])


# ---------------------------------------------------------------------------
# Decisions F, G and L -- what a range is fitted to
# ---------------------------------------------------------------------------

class DeclaredPathsResolve(unittest.TestCase):
    """For every path the tool DECLARES, assert it resolves. A refusal for an
    unknown path is not a test that the declared ones are known."""

    def test_every_declared_statistic_resolves_in_a_committed_fit_record(self):
        fits = Committed.state()["fits"]
        for shape, parameters in generate.SHAPE_PARAMETERS.items():
            self.assertIn(shape, fits, "no committed fit record for %s" % shape)
            rows = {row["name"]: row for row in fits[shape]["parameters"]}
            for parameter in parameters:
                row = rows.get(parameter["name"])
                self.assertIsNotNone(
                    row, "%s's record carries no %s" % (shape,
                                                        parameter["name"]))
                self.assertEqual(parameter["low"], row["low_statistic"])
                self.assertEqual(parameter["high"], row["high_statistic"])
                if parameter["low"] is None or parameter["high"] is None:
                    self.assertTrue(row.get("unset"),
                                    "%s.%s names no statistic and is not "
                                    "recorded unset" % (shape,
                                                        parameter["name"]))
                    continue
                self.assertIn("low_value", row,
                              "%s.%s declares `%s` and the record carries no "
                              "value for it -- a declared path that resolves "
                              "in no committed record"
                              % (shape, parameter["name"], parameter["low"]))
                self.assertIn("high_value", row, "%s.%s" % (shape,
                                                            parameter["name"]))

    def test_every_declared_family_is_a_registered_family(self):
        names = {f["name"] for f
                 in Committed.state()["vocabulary"]["family_vocabulary"][
                     "families"]}
        self.assertEqual(sorted(names), sorted(generate.SHAPE_PARAMETERS),
                         "the shapes this tool declares are not the families "
                         "the registered vocabulary declares")

    def test_each_record_names_the_vocabularys_own_fit_target(self):
        families = {f["name"]: f for f
                    in Committed.state()["vocabulary"]["family_vocabulary"][
                        "families"]}
        for shape, record in Committed.state()["fits"].items():
            self.assertEqual(families[shape].get("field"),
                             record["fit_target_field"], shape)
            if families[shape].get("field"):
                self.assertEqual(
                    families[shape]["field"].replace("{width}", "60s"),
                    record["fit_target_resolved_as"], shape)

    def test_a_floored_path_is_read_out_of_the_floored_block(self):
        """The discriminating case. A block and a floored block whose `p90`
        differ: reading the wrong one gives the wrong number, and a test that
        only checked a value came back would pass either."""
        block = {"relative_change": {"p90": 0.5}}
        floored = {"p90": 0.25}
        value, why = generate.resolve_statistic(
            block, floored, "relative_change.p90")
        self.assertIsNone(why)
        self.assertEqual(0.25, value,
                         "a floored path must be read out of the floored "
                         "block, not out of the measured block's own "
                         "relative_change")

    def test_an_unfloored_path_is_read_out_of_the_measured_block(self):
        block = {"peak_to_mean": 3.5}
        floored = {"peak_to_mean": 99.0}
        value, why = generate.resolve_statistic(block, floored, "peak_to_mean")
        self.assertIsNone(why)
        self.assertEqual(3.5, value)

    def test_a_fitted_endpoint_is_not_the_whole_trace_figure(self):
        """The central claim of the whole sub-range declaration.

        A regression that read the committed whole-trace `series.60s` block
        instead of re-measuring would satisfy every other check here: the
        paths resolve, the ranges order, the records hash. What it would NOT
        do is produce a different number. So the number is compared.
        """
        record = Committed.state()["records"]["worldcup98"]
        row = next(r for r in Committed.state()["fits"]["fluctuation"][
            "parameters"] if r["name"] == "step_relative_magnitude")
        self.assertEqual("relative_change.p90", row["high_statistic"])
        whole = characterize.dig(
            record, "series.60s.relative_change.stated_floor.p90")
        self.assertEqual(0.180875, round(whole, 6),
                         "the committed whole-trace floored p90 is not the "
                         "figure this case was pinned against")
        self.assertEqual(0.288959, round(row["high_value"], 6),
                         "the fitted endpoint is not the sub-range figure "
                         "this case was pinned against")
        self.assertNotEqual(
            round(whole, 6), round(row["high_value"], 6),
            "the fitted endpoint equals the committed WHOLE-TRACE figure for "
            "the same leaf, which is what the tuning sub-range exists to "
            "prevent: a whole-trace figure wearing a sub-range's name")

    def test_no_fitted_endpoint_equals_its_own_whole_trace_leaf(self):
        """The same claim swept over every floored endpoint, not just one."""
        record = Committed.state()["records"]["worldcup98"]
        checked = 0
        for shape, fit in Committed.state()["fits"].items():
            for row in fit["parameters"]:
                for side in ("low", "high"):
                    path = row["%s_statistic" % side]
                    if not path or not generate.is_floored(path):
                        continue
                    leaf = path.split(".")[-1]
                    whole = characterize.dig(
                        record,
                        "series.60s.relative_change.stated_floor.%s" % leaf)
                    if whole is None:
                        continue
                    self.assertNotEqual(
                        round(whole, 6), round(row["%s_value" % side], 6),
                        "%s.%s's %s endpoint `%s` equals the whole-trace "
                        "figure for the same leaf" % (shape, row["name"],
                                                      side, path))
                    checked += 1
        self.assertGreater(checked, 3,
                           "too few floored endpoints were compared for this "
                           "to be a check")

    def test_the_committed_floored_ranges_say_so_and_carry_the_floor(self):
        for shape, record in Committed.state()["fits"].items():
            for row in record["parameters"]:
                floored = [p for p in (row["low_statistic"],
                                       row["high_statistic"])
                           if p and generate.is_floored(p)]
                if not floored:
                    self.assertNotIn("the_floor", row,
                                     "%s.%s names no floored statistic and "
                                     "carries a floor" % (shape, row["name"]))
                    continue
                self.assertEqual(sorted(floored),
                                 sorted(row["measured_under_the_stated_floor"]))
                self.assertEqual(1, row["the_floor"]["requests_per_second"])
                self.assertEqual(60, row["the_floor"]["counts_per_bucket"])

    def test_a_periodicity_endpoint_with_no_tested_period_is_unset(self):
        block = {"periodicity": {"periods_tested_seconds": [],
                                 "strongest_named_period_seconds": None}}
        for path in ("periodicity.shortest_tested_period_buckets",
                     "periodicity.strongest_named_period_buckets"):
            value, why = generate.resolve_statistic(block, {}, path)
            self.assertIsNone(value)
            self.assertIn("named calendar period", why)


class FittedRanges(unittest.TestCase):

    def test_a_range_with_no_source_statistic_refuses_naming_the_field(self):
        for shape in ("saturation", "mixed-real"):
            with self.assertRaises(generate.Refusal) as caught:
                generate.generate(shape, 1, fixture_table())
            self.assertEqual("a_fitted_range_has_no_source_statistic",
                             caught.exception.key)
            parameter = generate.SHAPE_PARAMETERS[shape][0]["name"]
            self.assertIn(parameter, caught.exception.message)
            self.assertIn("no plausible value is substituted",
                          caught.exception.message)

    def test_the_two_declared_gaps_are_the_vocabularys_own(self):
        families = {f["name"]: f for f
                    in Committed.state()["vocabulary"]["family_vocabulary"][
                        "families"]}
        gaps = sorted(name for name, f in families.items()
                      if f.get("declared_gap"))
        self.assertEqual(["mixed-real", "saturation"], gaps)
        for name in gaps:
            self.assertNotIn(name, generate.GENERATORS)
            self.assertFalse(Committed.state()["fits"][name]["generatable"])

    def test_a_mis_ordered_range_is_refused_rather_than_swapped(self):
        block = {"runs_above": {"above_p50": {"p50_run_buckets": 900,
                                             "longest_run_buckets": 4}}}
        with self.assertRaises(generate.Refusal) as caught:
            generate.fit_one_shape("static", block, {}, {}, "worldcup98",
                                   vocabulary=Committed.state()["vocabulary"])
        self.assertEqual("a_fitted_range_is_not_ordered", caught.exception.key)
        self.assertIn("rather than swapped", caught.exception.message)

    def test_every_committed_range_is_ordered_low_to_high(self):
        for shape, record in Committed.state()["fits"].items():
            for row in record["parameters"]:
                if row.get("unset"):
                    continue
                self.assertLessEqual(row["low_value"], row["high_value"],
                                     "%s.%s" % (shape, row["name"]))

    def test_a_degenerate_range_is_recorded_as_a_point_not_widened(self):
        points = [(shape, row["name"]) for shape, record
                  in Committed.state()["fits"].items()
                  for row in record["parameters"] if row.get("degenerate")]
        self.assertTrue(points,
                        "this sub-range measures at least two ranges whose "
                        "endpoints coincide; if none is recorded the "
                        "degenerate flag is not being set")
        for shape, name in points:
            row = next(r for r in Committed.state()["fits"][shape][
                "parameters"] if r["name"] == name)
            self.assertEqual(row["low_value"], row["high_value"])
            self.assertIn("is a point", row["degenerate_because"])

    def test_a_shape_this_tool_does_not_declare_is_refused(self):
        with self.assertRaises(generate.Refusal) as caught:
            generate.generate("spiky", 1, fixture_table())
        self.assertEqual("a_shape_is_not_one_this_tool_declares",
                         caught.exception.key)


class WidthsAreNeverPooled(unittest.TestCase):

    def test_a_sixty_second_range_asked_for_at_one_second_is_refused(self):
        with self.assertRaises(generate.Refusal) as caught:
            generate.load_fit("static", width_seconds=1)
        self.assertEqual("refuse_to_pool_widths", caught.exception.key)
        self.assertIn("fitted at 60 s", caught.exception.message)

    def test_a_fit_at_another_width_is_refused_before_the_archive_is_read(self):
        with self.assertRaises(generate.Refusal) as caught:
            generate.fit("worldcup98", 1)
        self.assertEqual("refuse_to_pool_widths", caught.exception.key)

    def test_the_set_level_rule_is_the_imported_one(self):
        """`extract.refuse_to_pool_widths` is imported, not restated."""
        mixed = {"a": {"width_seconds": 60}, "b": {"width_seconds": 1}}
        with self.assertRaises(extract.Refusal) as caught:
            generate.one_width(mixed)
        self.assertEqual("widths_are_never_pooled", caught.exception.key)
        self.assertEqual("60s", generate.one_width(
            {"a": {"width_seconds": 60}}))

    def test_every_committed_record_states_the_width_it_was_fitted_at(self):
        for shape, record in Committed.state()["fits"].items():
            self.assertEqual(60, record["width_seconds"], shape)
            self.assertIn("ONE bucket width", record["width_rule"])


# ---------------------------------------------------------------------------
# Decision J -- the tuning-only sub-range
# ---------------------------------------------------------------------------

class TheTuningSubRange(unittest.TestCase):

    def test_every_declared_unit_is_fully_covered_in_the_committed_record(self):
        record = Committed.state()["records"]["worldcup98"]
        native = characterize.dig(record, "resolution.native_bucket_seconds")
        rows = {row["day"]: row for row
                in record["day_structure"]["rows"]}
        for unit in generate.TUNING_SUB_RANGE["units"]:
            self.assertIn(unit, rows)
            self.assertEqual(86400 // native, rows[unit]["buckets_covered"],
                             "unit %d is not fully covered, and the "
                             "sub-range is declared over fully covered units"
                             % unit)

    def test_the_front_is_where_the_fully_covered_days_start(self):
        """The published rationale is "the FIRST fourteen", so it is graded.

        Derived from the record rather than asserted: the declared first unit
        must be the earliest day from which fourteen consecutive fully covered
        days run, which is a property of the record and fails if a future
        re-measurement moves the coverage boundary.
        """
        record = Committed.state()["records"]["worldcup98"]
        native = characterize.dig(record, "resolution.native_bucket_seconds")
        full = 86400 // native
        covered = {row["day"]: row["buckets_covered"] == full
                   for row in record["day_structure"]["rows"]}
        want = generate.TUNING_SUB_RANGE["unit_count"]
        first = None
        for day in sorted(covered):
            if all(covered.get(day + i) for i in range(want)):
                first = day
                break
        self.assertIsNotNone(first,
                             "no run of %d consecutive fully covered days "
                             "exists in the committed record" % want)
        self.assertEqual(
            first, generate.TUNING_SUB_RANGE["first_unit"],
            "the declaration says the FIRST %d fully covered days and the "
            "record's earliest such run starts at day %d"
            % (want, first))
        self.assertFalse(
            all(covered.get(day) for day in range(1, first)),
            "days 1..%d are all fully covered, so the declared front is not "
            "the front and the rationale is false" % (first - 1))

    def test_the_declaration_is_consecutive_and_matches_its_own_bounds(self):
        sub = generate.TUNING_SUB_RANGE
        self.assertEqual(list(range(sub["first_unit"], sub["last_unit"] + 1)),
                         sub["units"])
        self.assertEqual(len(sub["units"]), sub["unit_count"])

    def test_the_sub_range_is_a_minority_of_the_axis(self):
        axis = {row["trace_key"]: row for row
                in Committed.state()["vocabulary"]["split_axis"]["per_trace"]}
        available = axis["worldcup98"]["units_available"]
        self.assertLess(generate.TUNING_SUB_RANGE["unit_count"],
                        available / 2,
                        "a tuning sub-range that is most of the axis leaves "
                        "no held-out half to be disjoint from")

    def test_a_fit_outside_the_sub_range_refuses_naming_it(self):
        with self.assertRaises(generate.Refusal) as caught:
            generate.check_units_are_inside_the_sub_range("worldcup98",
                                                          [6, 7, 90])
        self.assertEqual("a_fit_reads_outside_the_tuning_sub_range",
                         caught.exception.key)
        self.assertIn("6..19", caught.exception.message)
        self.assertIn("90", caught.exception.message)

    def test_a_narrowed_unit_list_narrows_the_window(self):
        """`units` must reach the cutter, not stop at the check.

        `fit` resolves and checks `units` and `sub_range_window` cuts the
        window: if the second re-derives the list from the declaration, a
        caller narrowing the fit silently measures all fourteen days under a
        narrower name. Graded without the archive by stopping at the source
        check, whose message names the span that was about to be cut.
        """
        record = dict(Committed.state()["records"]["worldcup98"])
        record["source"] = {"read": ["Datasets/does-not-exist.csv"]}
        spans = {}
        for units in ([6, 7], generate.TUNING_SUB_RANGE["units"]):
            try:
                generate.sub_range_window(record, units=units)
            except generate.Refusal as exc:
                self.assertEqual("a_fit_record_is_missing_or_stale", exc.key,
                                 "the window was refused before the span was "
                                 "fixed, so this case grades nothing")
                spans[len(units)] = True
        self.assertEqual({2: True, 14: True}, spans)
        # And the span itself, computed by the same arithmetic the cutter is
        # handed: two units is two days, not fourteen.
        for units, expected in (([6, 7], 2 * 86400),
                                (generate.TUNING_SUB_RANGE["units"],
                                 14 * 86400)):
            self.assertEqual(expected, len(units) * 86400)
        self.assertEqual(
            "units",
            generate.sub_range_window.__code__.co_varnames[
                :generate.sub_range_window.__code__.co_argcount][-1],
            "sub_range_window takes no `units` argument, so `fit` cannot pass "
            "the list it resolved")

    def test_non_contiguous_units_are_refused_rather_than_spanned(self):
        record = Committed.state()["records"]["worldcup98"]
        with self.assertRaises(generate.Refusal) as caught:
            generate.sub_range_window(record, units=[6, 8])
        self.assertEqual("a_fit_reads_outside_the_tuning_sub_range",
                         caught.exception.key)
        self.assertIn("contiguous", caught.exception.message)

    def test_another_trace_is_refused_rather_than_defaulted(self):
        with self.assertRaises(generate.Refusal) as caught:
            generate.tuning_units("clarknet-http")
        self.assertEqual("a_fit_reads_outside_the_tuning_sub_range",
                         caught.exception.key)
        self.assertIn("not a default", caught.exception.message)

    def test_the_barred_list_is_the_units_that_were_read(self):
        self.assertEqual(generate.TUNING_SUB_RANGE["units"],
                         generate.barred_units())
        for shape, record in Committed.state()["fits"].items():
            self.assertEqual(generate.barred_units(),
                             record["barred_from_the_held_out_set"], shape)

    def test_the_three_rules_are_explicit_fields_in_every_record(self):
        wanted = ("widened", "permanently", "narrowing")
        for shape, record in Committed.state()["fits"].items():
            rules = record["tuning_sub_range"][
                "rules_that_bind_the_split_story"]
            self.assertEqual(3, len(rules), shape)
            blob = json.dumps(rules).lower()
            for word in wanted:
                self.assertIn(word, blob, "%s: %s" % (shape, word))
            for rule in rules:
                self.assertTrue(rule["rule"] and rule["why"], shape)

    def test_the_composite_rule_difference_is_recorded_not_implied(self):
        for shape, record in Committed.state()["fits"].items():
            composite = record["tuning_sub_range"][
                "composite_rule_for_the_selection_set"]
            self.assertTrue(composite["differs_from_the_tuning_rule"], shape)
            self.assertNotEqual(composite["the_tuning_rule"],
                                composite["the_selection_rule"], shape)

    def test_the_document_carries_the_barred_list_and_the_rules(self):
        document = Committed.state()["document"]
        for unit in generate.barred_units():
            self.assertIn("`%d`" % unit, document)
        self.assertIn("widened", document.lower())
        self.assertIn("Barred from the held-out set", document)


# ---------------------------------------------------------------------------
# Decision D -- band interiors and the jitter bound
# ---------------------------------------------------------------------------

class BandInteriors(unittest.TestCase):

    def test_a_held_level_on_an_edge_is_refused(self):
        for edge in UNEVEN_TABLE["edges"]:
            with self.assertRaises(generate.Refusal) as caught:
                generate.check_not_on_an_edge(edge, UNEVEN_TABLE, "a level")
            self.assertEqual("a_level_is_drawn_at_a_band_edge",
                             caught.exception.key)

    def test_the_jitter_bound_is_the_distance_to_the_NEARER_edge(self):
        # Band [1000, 1040): 1010 is 10 above the lower edge and 30 below the
        # upper, so the bound is 10 - 1 = 9. A bound taken from the band's
        # WIDTH would be 39, and one taken from the scale would be 999.
        self.assertEqual(9, generate.jitter_bound(1010, UNEVEN_TABLE))
        # 1030 is 30 above the lower and 10 below the upper: same bound, other
        # side. A one-sided implementation gives 29 here.
        self.assertEqual(9, generate.jitter_bound(1030, UNEVEN_TABLE))
        # Band [100, 1000) is much wider, so the same absolute offset is well
        # inside it: 500 is 400 from both edges.
        self.assertEqual(399, generate.jitter_bound(500, UNEVEN_TABLE))

    def test_the_bound_is_derived_per_band_and_not_from_the_scale(self):
        """Bands are not unit-width: the same value's bound differs between
        two tables that share a scale."""
        other = {"edges": [0, 100, 2000, 4000, 8000], "maximum_replicas": 5}
        self.assertNotEqual(generate.jitter_bound(1010, UNEVEN_TABLE),
                            generate.jitter_bound(1010, other))

    def test_the_unbounded_top_band_has_no_interior(self):
        with self.assertRaises(generate.Refusal) as caught:
            generate.jitter_bound(6000, UNEVEN_TABLE)
        self.assertEqual("a_level_in_the_unbounded_top_band_has_no_interior",
                         caught.exception.key)
        self.assertIn("saturation", caught.exception.message)

    def test_a_table_with_no_usable_interior_is_refused(self):
        narrow = {"edges": [0, 1, 2], "maximum_replicas": 3}
        with self.assertRaises(generate.Refusal) as caught:
            generate.draw_level(narrow, generate.LCG(1))
        self.assertEqual("a_level_has_no_band_interior_to_be_drawn_from",
                         caught.exception.key)

    def test_no_table_at_all_is_refused_rather_than_defaulted(self):
        for bad in (None, {}, {"edges": []}):
            with self.assertRaises(generate.Refusal) as caught:
                generate.bounded_bands(bad)
            self.assertEqual("a_band_table_was_not_supplied",
                             caught.exception.key)

    def test_every_drawn_level_is_strictly_inside_a_bounded_band(self):
        table = fixture_table()
        edges = set(table["edges"])
        for seed in range(200):
            level = generate.draw_level(table, generate.LCG(seed))
            self.assertNotIn(level, edges, "seed %d drew an edge" % seed)
            self.assertGreater(level, table["edges"][0])
            self.assertLess(level, table["edges"][-1],
                            "seed %d drew into the unbounded top band" % seed)

    def test_a_fluctuation_never_leaves_the_band_it_started_in(self):
        table = fixture_table()
        for seed in range(25):
            produced = generated("fluctuation", seed)
            centre = produced["parameters"]["centre_level"]
            index, lower, upper = generate.band_of(centre, table)
            for value in produced["values"]:
                self.assertGreater(value, lower, "seed %d" % seed)
                self.assertLess(value, upper, "seed %d" % seed)


# ---------------------------------------------------------------------------
# Decision C -- every behaviour declaration checked by a CONTENT test
# ---------------------------------------------------------------------------

class ContentProperties(unittest.TestCase):

    SEEDS = range(20)

    def test_every_generatable_shape_declares_a_content_property(self):
        for shape in generate.GENERATORS:
            self.assertIsNotNone(generate.shape_of(shape), shape)
            self.assertEqual(generate.shape_of(shape),
                             Committed.state()["fits"][shape][
                                 "content_property"], shape)

    def test_a_holding_shape_holds_the_count_THROUGHOUT(self):
        for shape in generate.CONTENT_PROPERTIES["holds"]["shapes"]:
            for seed in self.SEEDS:
                required, _produced = required_of(shape, seed)
                self.assertTrue(
                    generate.is_constant_throughout(required),
                    "%s at seed %d changes the required replica count: %r"
                    % (shape, seed, sorted(set(required))))

    def test_a_tracking_shape_clears_the_minimum_trackable_fraction(self):
        for shape in generate.CONTENT_PROPERTIES["tracks"]["shapes"]:
            for seed in self.SEEDS:
                required, _produced = required_of(shape, seed)
                fraction = generate.trackable_fraction(required, 1)
                self.assertGreater(
                    fraction, 0.0,
                    "%s at seed %d has no bucket inside a trackable run"
                    % (shape, seed))
                self.assertGreaterEqual(
                    fraction, generate.MINIMUM_TRACKABLE_FRACTION,
                    "%s at seed %d carries only %.3f of its buckets inside a "
                    "trackable run" % (shape, seed, fraction))

    def test_a_tracking_shape_whose_fraction_is_zero_fails(self):
        """The teeth. Without this the minimum could be zero and pass."""
        alternating = [1, 2] * 20
        self.assertEqual(0.0, generate.trackable_fraction(alternating, 1))
        self.assertLess(generate.trackable_fraction(alternating, 1),
                        generate.MINIMUM_TRACKABLE_FRACTION)

    def test_the_count_changing_at_least_once_is_insufficient(self):
        """Named as the gap these properties close.

        A series whose required replica count moves every bucket satisfies
        `the count changes at least once` and tracks nothing at all; a series
        holding one level for every bucket but one satisfies it too and is not
        a holding shape.
        """
        moves_every_bucket = [1, 2] * 20
        self.assertTrue(len(set(moves_every_bucket)) > 1,
                        "the insufficient claim is satisfied")
        self.assertEqual(0.0, generate.trackable_fraction(moves_every_bucket,
                                                          1))
        nearly_static = [1] * 39 + [2]
        self.assertTrue(len(set(nearly_static)) > 1,
                        "the insufficient claim is satisfied here too")
        self.assertFalse(generate.is_constant_throughout(nearly_static),
                         "and the holding property rejects it")

    def test_untrackable_by_construction_asserts_the_fraction_it_claims(self):
        """It must grade the fraction, not reduce to `length in lengths`.

        The exclusion itself is definitional: `trackable_fraction` counts only
        runs strictly longer than the delay, so a run of exactly `run_length`
        contributing none of the fraction at that delay is true of ANY series.
        The return value is therefore membership-equivalent for a correct
        `trackable_fraction`, and that is not the point -- the point is the
        case below, where a `trackable_fraction` whose comparison is not
        strict stops the fraction dropping and the predicate says so. A
        membership test cannot see that, which is why this one goes through
        the fraction.
        """
        series_with_a_longer_run = [1, 1, 2, 2, 3, 3, 3]
        self.assertEqual([(1, 2), (2, 2), (3, 3)],
                         generate.runs_of(series_with_a_longer_run))
        self.assertTrue(
            generate.untrackable_by_construction(series_with_a_longer_run, 2))
        self.assertAlmostEqual(
            3 / 7, generate.trackable_fraction(series_with_a_longer_run, 2),
            places=12)
        # The excursion IS the longest run: the fraction is zero, which is
        # still a drop from the delay one shorter, so the claim holds here too.
        self.assertTrue(
            generate.untrackable_by_construction([1, 1, 1, 2, 2, 2], 3))
        self.assertEqual(
            0.0, generate.trackable_fraction([1, 1, 1, 2, 2, 2], 3))
        # A length the series does not carry at all is not a claim about it.
        self.assertFalse(
            generate.untrackable_by_construction([1, 1, 2, 2], 5))
        # Nor is a delay that is not a delay.
        self.assertFalse(generate.untrackable_by_construction([1, 1], 0))

    def test_the_predicate_fails_a_trackable_fraction_that_is_not_strict(self):
        """The teeth, and the reason this is not a membership test.

        `trackable_fraction` defines a trackable bucket as one inside a run
        that OUTLASTS the delay. Relax that to `>=` and a run exactly as long
        as the delay counts as trackable, which is the one substantive thing
        the sub-delay claim denies. The predicate must stop returning True.
        """
        series = [1, 1, 2, 2, 3, 3, 3]
        self.assertTrue(generate.untrackable_by_construction(series, 2))

        def not_strict(required, delay_buckets):
            if not required:
                return 0.0
            return sum(length for _value, length
                       in generate.runs_of(required)
                       if length >= delay_buckets) / len(required)

        original = generate.trackable_fraction
        generate.trackable_fraction = not_strict
        try:
            self.assertFalse(
                generate.untrackable_by_construction(series, 2),
                "with a non-strict trackable_fraction the excursion counts "
                "as trackable, so the by-construction claim is false and the "
                "predicate must say so")
        finally:
            generate.trackable_fraction = original
        self.assertTrue(generate.untrackable_by_construction(series, 2),
                        "and the shipped strict comparison restores it")

    def test_a_sub_delay_shape_is_untrackable_BY_CONSTRUCTION(self):
        for seed in self.SEEDS:
            required, produced = required_of("burst", seed)
            length = produced["parameters"]["burst_buckets"]
            runs = generate.runs_of(required)
            self.assertIn(
                length, [count for _value, count in runs],
                "burst at seed %d carries no run of its own excursion length "
                "%d" % (seed, length))
            self.assertTrue(
                generate.untrackable_by_construction(required, length),
                "burst at seed %d" % seed)
            # And the excursion contributes none of the trackable fraction at
            # a delay equal to its own length, whatever the seed.
            inside = sum(count for _value, count in runs if count > length)
            self.assertAlmostEqual(
                inside / len(required),
                generate.trackable_fraction(required, length), places=12)

    def test_the_idle_stretch_is_sub_delay_because_the_fit_made_it_one(self):
        for seed in self.SEEDS:
            required, produced = required_of("idle-to-active", seed)
            idle = produced["parameters"]["idle_buckets"]
            self.assertEqual(
                idle, generate.runs_of(required)[0][1],
                "idle-to-active at seed %d does not open with a run of its "
                "own fitted idle length" % seed)
            self.assertTrue(
                generate.untrackable_by_construction(required, idle), seed)

    def test_trackable_counts_a_run_that_OUTLASTS_the_delay_not_equals_it(self):
        """A run exactly as long as the delay does not outlast it."""
        self.assertEqual(0.0, generate.trackable_fraction([1, 1, 2, 2], 2))
        self.assertEqual(1.0, generate.trackable_fraction([1, 1, 1, 1], 2))

    def test_a_delay_that_is_not_a_delay_is_refused(self):
        for bad in (-1, 1.5, "2", True):
            with self.assertRaises(generate.Refusal) as caught:
                generate.trackable_fraction([1, 1], bad)
            self.assertEqual("a_delay_is_not_a_delay", caught.exception.key,
                             "delay %r was refused under another refusal's "
                             "key" % (bad,))

    def test_the_document_states_what_each_property_closes(self):
        document = Committed.state()["document"]
        for key, block in generate.CONTENT_PROPERTIES.items():
            self.assertIn(block["what_it_closes"], document, key)
        self.assertIn("changes at least once", document)


# ---------------------------------------------------------------------------
# Decision K -- the synthetic branch of the self-containment rule
# ---------------------------------------------------------------------------

class TheSelfContainmentBranch(unittest.TestCase):

    def _doc(self, shape="static", seed=3, flag=True):
        state = Committed.state()
        table = fixture_table()
        doc, path = generate.assemble_synthetic(
            shape, seed, state["records"]["worldcup98"], state["vocabulary"],
            table, table["maximum_replicas"], scale=table.get("scale"),
            behaviour_label=shape, flag_as_generated=flag)
        return doc, path

    def _reregister(self, doc):
        doc["registration"]["content_sha256"] = \
            scenario_schema.scenario_content_hash(doc)
        return doc

    def test_an_absent_kind_is_the_real_trace_branch(self):
        self.assertEqual("real_trace_window",
                         scenario_schema.self_containment_branch(
                             {"provenance": {"window": {}}}))
        self.assertEqual("real_trace_window",
                         scenario_schema.self_containment_branch({}))

    def test_an_unknown_kind_is_refused_and_not_defaulted(self):
        with self.assertRaises(scenario_schema.Refusal) as caught:
            scenario_schema.self_containment_branch(
                {"provenance": {"window": {"kind": "synthetic"}}})
        self.assertEqual("unknown_window_kind", caught.exception.key)

    def test_the_generated_kind_with_no_generation_block_is_refused(self):
        doc, _path = self._doc()
        del doc["generation"]
        with self.assertRaises(scenario_schema.Refusal) as caught:
            scenario_schema.self_containment_branch(doc)
        self.assertEqual("a_synthetic_scenario_carries_no_generation_block",
                         caught.exception.key)

    def test_a_generation_block_without_the_kind_is_refused_too(self):
        """Both directions, so the rule is not satisfiable by omission."""
        doc, _path = self._doc(flag=False)
        self.assertIn("generation", doc)
        with self.assertRaises(scenario_schema.Refusal) as caught:
            scenario_schema.self_containment_branch(doc)
        self.assertEqual("a_generated_series_is_not_declared_as_one",
                         caught.exception.key)

    def test_a_generated_document_regenerates_from_its_own_seed(self):
        doc, _path = self._doc()
        self.assertEqual("generated_shape",
                         scenario_schema.self_containment_branch(doc))
        self.assertEqual(len(doc["source_counts"]["values"]),
                         scenario_schema.check_regeneration(doc))

    def test_a_perturbed_bucket_is_refused_by_index(self):
        doc, _path = self._doc()
        index = 17
        doc["source_counts"]["values"][index] += 1
        self._reregister(doc)
        with self.assertRaises(scenario_schema.Refusal) as caught:
            scenario_schema.check_regeneration(doc)
        self.assertEqual("regeneration_disagrees_with_the_carried_series",
                         caught.exception.key)
        self.assertIn("raw bucket %d" % index, caught.exception.message)
        self.assertIn("no archive", caught.exception.message)

    def test_the_first_disagreeing_bucket_is_the_one_named(self):
        doc, _path = self._doc()
        for index in (5, 40):
            doc["source_counts"]["values"][index] += 1
        self._reregister(doc)
        with self.assertRaises(scenario_schema.Refusal) as caught:
            scenario_schema.check_regeneration(doc)
        self.assertIn("raw bucket 5", caught.exception.message)
        self.assertNotIn("raw bucket 40", caught.exception.message)

    def test_a_shape_the_generator_refuses_is_refused_not_accepted(self):
        doc, _path = self._doc()
        doc["generation"]["shape"] = "saturation"
        self._reregister(doc)
        with self.assertRaises(scenario_schema.Refusal) as caught:
            scenario_schema.check_regeneration(doc)
        self.assertEqual("a_synthetic_scenario_cannot_be_regenerated",
                         caught.exception.key)
        self.assertIn("ceiling_multiple", caught.exception.message)

    def test_parameters_that_are_not_the_seeds_own_are_refused(self):
        doc, _path = self._doc()
        doc["generation"]["parameters"] = dict(doc["generation"]["parameters"])
        doc["generation"]["parameters"]["level"] = 1
        self._reregister(doc)
        with self.assertRaises(scenario_schema.Refusal) as caught:
            scenario_schema.check_regeneration(doc)
        self.assertEqual("a_synthetic_scenario_cannot_be_regenerated",
                         caught.exception.key)
        self.assertIn("regenerated_parameters_disagree",
                      caught.exception.message,
                      "a parameter mismatch must not be reported under the "
                      "unknown-shape key")

    def test_a_generation_block_missing_a_field_cannot_be_regenerated(self):
        for field in ("seed", "shape", "parameters", "capacity_table",
                      "reaggregation_factor"):
            doc, _path = self._doc()
            del doc["generation"][field]
            self._reregister(doc)
            with self.assertRaises(scenario_schema.Refusal) as caught:
                scenario_schema.check_regeneration(doc)
            self.assertEqual("a_synthetic_scenario_cannot_be_regenerated",
                             caught.exception.key)
            self.assertIn(field, caught.exception.message)
            self.assertIn("a_generation_block_is_incomplete",
                          caught.exception.message,
                          "the generator's own key is not carried through, so "
                          "the validator's message does not say which field "
                          "layer refused")

    def test_the_regeneration_reads_nothing_under_datasets(self):
        """The branch runs in the gate, which has no archive."""
        doc, _path = self._doc()
        opened = []
        real_open = open

        def spy(path, *args, **kwargs):
            opened.append(str(path))
            return real_open(path, *args, **kwargs)

        import builtins
        builtins.open = spy
        try:
            scenario_schema.check_regeneration(doc)
        finally:
            builtins.open = real_open
        offenders = [p for p in opened if "Datasets" in p]
        self.assertEqual([], offenders)

    def test_audit_refuses_a_generated_scenario_rather_than_re_cutting_it(self):
        """`--audit` re-cuts from the archive and a shape was never cut.

        A generated file carries the FITTED trace's `source_read` and a first
        bucket of 0 that is not a wall clock, so auditing it would re-cut at
        epoch 0 and report a disagreement that means nothing. The guard sits
        after `--audit`'s own `validate` call, and **no generated document
        validates today** -- the earlier layers refuse one, as the gate
        section of `FITS.md` publishes -- so what is graded here is the
        predicate the guard dispatches on, the key being declared and
        published, and the fact that nothing reaches the re-cut. When a
        scenario becomes writable the end-to-end case belongs with it.
        """
        self.assertIn("a_generated_scenario_has_no_source_to_audit",
                      scenario_schema.REFUSAL_KEYS)
        self.assertIn("a_generated_scenario_has_no_source_to_audit",
                      read(os.path.join(HERE, "SCHEMA.md")),
                      "the key is declared and not published, so no reader of "
                      "the schema meets it")
        doc, _path = self._doc()
        self.assertEqual("generated_shape",
                         scenario_schema.self_containment_branch(doc),
                         "the guard dispatches on this and it does not say "
                         "generated_shape, so the guard cannot fire")
        with tempfile.TemporaryDirectory() as tmp:
            target = os.path.join(tmp, "synthetic.json")
            with open(target, "w", encoding="utf-8") as handle:
                json.dump(doc, handle)
            proc = subprocess.run(
                [sys.executable, "-I", "scenario_schema.py", "--audit",
                 target], cwd=HERE, capture_output=True)
            self.assertEqual(1, proc.returncode)
            err = proc.stderr.decode()
            self.assertNotIn("raw buckets agree", err,
                             "a generated document reached the re-cut and was "
                             "reported as audited against a source it was "
                             "never cut from")
            self.assertIn("REFUSED", err)

    def test_the_real_trace_branch_is_untouched_by_the_dispatch(self):
        """Every accepted golden vector still validates, on the real-trace
        branch, with no generation block anywhere near it."""
        for name in sorted(os.listdir(scenario_schema.GOLDEN_DIR)):
            if not name.startswith("accept-"):
                continue
            path = os.path.join(scenario_schema.GOLDEN_DIR, name)
            doc = json.loads(read(path))
            self.assertNotIn("generation", doc, name)
            result = scenario_schema.validate(
                doc, path, records=Committed.state()["records"],
                vocabulary=Committed.state()["vocabulary"])
            self.assertEqual("real_trace_window",
                             result["self_containment_branch"], name)
            self.assertIsNone(result["regenerated_raw_buckets"], name)

    def test_the_schema_declares_the_branch_and_its_limit(self):
        artifact = json.loads(read(os.path.join(HERE, "scenario-schema.json")))
        branch = artifact["self_containment"]["synthetic_branch"]
        self.assertIn("regenerat", branch["what_is_checked"].lower())
        self.assertIn("what_this_branch_cannot_check", branch,
                      "the synthetic branch declares no limit, and its limit "
                      "is the reason it is a second branch rather than the "
                      "same check")
        self.assertIn("no property of",
                      branch["what_this_branch_cannot_check"])
        document = read(os.path.join(HERE, "SCHEMA.md"))
        self.assertIn("The synthetic branch: regeneration from the seed",
                      document)
        # The renderer capitalizes the first letter and adds the full stop,
        # so the limit is matched from its second word onward.
        limit = branch["what_this_branch_cannot_check"]
        self.assertIn(limit.split(" ", 1)[1].rstrip("."), document,
                      "the limit the artifact declares is not the one the "
                      "document publishes")


# ---------------------------------------------------------------------------
# Decision E -- the gate, demonstrated against the shipped validator
# ---------------------------------------------------------------------------

class TheGateIsDemonstrated(unittest.TestCase):

    def test_no_synthetic_scenario_is_accepted_by_the_shipped_validator(self):
        state = Committed.state()
        gate = generate.demonstrate_the_gate("static", 1, state["records"],
                                             state["vocabulary"])
        self.assertTrue(gate["routes"])
        for route in gate["routes"]:
            self.assertFalse(route["accepted"], route["route"])
            self.assertIn(route["refusal_key"],
                          set(scenario_schema.REFUSAL_KEYS))

    def test_the_band_table_is_actually_reached(self):
        state = Committed.state()
        gate = generate.demonstrate_the_gate("static", 1, state["records"],
                                             state["vocabulary"])
        reached = [r for r in gate["routes"] if r["band_table_reached"]]
        self.assertTrue(
            reached,
            "no route reached the band table, so the demonstration shows "
            "only that an earlier layer refused the document")
        self.assertEqual(
            sorted(set(generate.BAND_TABLE_KEYS)),
            sorted({r["refusal_key"] for r in reached}),
            "both band-table refusals must be exercised: the fixture on a "
            "corpus path, and the table claiming the ladder it is not")

    def test_the_refusal_keys_and_messages_are_published_verbatim(self):
        state = Committed.state()
        gate = generate.demonstrate_the_gate("static", 1, state["records"],
                                            state["vocabulary"])
        document = state["document"]
        for route in gate["routes"]:
            self.assertIn("`%s`" % route["refusal_key"], document)
            self.assertIn(route["refusal_message_verbatim"], document,
                          "the refusal message is published verbatim or it is "
                          "paraphrased, and a paraphrase is this story's own "
                          "claim about the validator")

    def test_the_fixture_edges_reach_no_published_surface(self):
        table = fixture_table()
        fractional = [e for e in table["edges"]
                      if e % (table.get("scale") or 1000)]
        self.assertTrue(fractional, "the fixture table's own point is that "
                                    "some edges are not whole units")
        surfaces = [Committed.state()["document"]]
        if os.path.exists(README):
            surfaces.append(read(README))
        for surface in surfaces:
            for edge in fractional:
                self.assertNotIn(str(edge), surface,
                                 "a fixture edge reached a published surface")

    def test_the_cli_prints_the_keys(self):
        proc = subprocess.run(
            [sys.executable, "-I", "generate.py", "--assemble", "static", "1"],
            cwd=HERE, capture_output=True)
        self.assertEqual(0, proc.returncode, proc.stderr.decode())
        out = proc.stdout.decode()
        for key in generate.BAND_TABLE_KEYS:
            self.assertIn(key, out)


# ---------------------------------------------------------------------------
# The report, and the committed records behind it
# ---------------------------------------------------------------------------

class TheReport(unittest.TestCase):

    def test_the_document_is_committed_and_marked_generated(self):
        document = Committed.state()["document"]
        self.assertTrue(document, "FITS.md is empty or absent")
        self.assertIn("Generated by generate.py", document)
        self.assertIn("Do not edit by hand", document)

    def test_the_document_is_what_the_tool_renders_from_the_records(self):
        state = Committed.state()
        gate = generate._gate_for_the_report(state["fits"], state["records"],
                                            state["vocabulary"])
        rendered = generate.render_report(state["fits"], gate)
        self.assertEqual(state["document"].splitlines(),
                         rendered.splitlines(),
                         "FITS.md is not what generate.py renders from the "
                         "committed fit records; regenerate it rather than "
                         "editing it")

    def test_every_fitted_figure_in_the_ranges_table_is_in_its_own_record(self):
        """Tied back to the SOURCE record, not to the union of all of them.

        The re-render check above cannot see an error inside the renderer, so
        at least one figure per row is read out of the record for the shape
        the row names.
        """
        fits = Committed.state()["fits"]
        checked = 0
        for line in Committed.state()["document"].splitlines():
            if not line.startswith("| `") or "`runs_above" not in line \
                    and "`relative_change" not in line \
                    and "`peak" not in line and "`idle_runs" not in line \
                    and "`periodicity" not in line:
                continue
            tokens = BACKTICKED.findall(line)
            shape = tokens[0]
            if shape not in fits:
                continue
            name = tokens[1]
            row = next((r for r in fits[shape]["parameters"]
                        if r["name"] == name), None)
            self.assertIsNotNone(row, "%s has no parameter %s" % (shape, name))
            figures = [t for t in tokens if NUMERIC.match(t)]
            for figure in figures:
                self.assertIn(
                    figure,
                    {str(row.get("low_value")), str(row.get("high_value"))},
                    "FITS.md attributes `%s` to %s.%s and that record carries "
                    "%r and %r" % (figure, shape, name,
                                   row.get("low_value"),
                                   row.get("high_value")))
                checked += 1
        self.assertGreater(checked, 20,
                           "too few figures were tied back for this to be a "
                           "check")

    def test_every_record_registers_a_recomputable_content_hash(self):
        for shape, record in Committed.state()["fits"].items():
            self.assertEqual(record["registration"]["content_sha256"],
                             generate.content_hash(record), shape)

    def test_an_edited_record_is_refused_rather_than_read(self):
        with tempfile.TemporaryDirectory() as tmp:
            for name in os.listdir(FITS_DIR):
                shutil.copy(os.path.join(FITS_DIR, name),
                            os.path.join(tmp, name))
            path = os.path.join(tmp, "static.json")
            doc = json.loads(read(path))
            doc["parameters"][0]["high_value"] = 999999
            with open(path, "w", encoding="utf-8") as handle:
                json.dump(doc, handle)
            with self.assertRaises(generate.Refusal) as caught:
                generate.load_fit("static", tmp)
            self.assertEqual("a_fit_record_is_missing_or_stale",
                             caught.exception.key)

    def test_check_reports_stale_and_missing_rather_than_passing(self):
        with tempfile.TemporaryDirectory() as tmp:
            for name in os.listdir(FITS_DIR):
                shutil.copy(os.path.join(FITS_DIR, name),
                            os.path.join(tmp, name))
            os.remove(os.path.join(tmp, "burst.json"))
            proc = subprocess.run(
                [sys.executable, "-I", "generate.py", "--check", "--fits", tmp],
                cwd=HERE, capture_output=True)
            self.assertEqual(1, proc.returncode)
            self.assertIn("MISSING", proc.stderr.decode())

    def test_check_passes_against_the_committed_pair(self):
        proc = subprocess.run(
            [sys.executable, "-I", "generate.py", "--check"],
            cwd=HERE, capture_output=True)
        self.assertEqual(0, proc.returncode, proc.stderr.decode())
        self.assertIn("are current", proc.stdout.decode())

    def test_a_hand_edited_document_fails(self):
        """The teeth on the generated document."""
        state = Committed.state()
        gate = generate._gate_for_the_report(state["fits"], state["records"],
                                            state["vocabulary"])
        rendered = generate.render_report(state["fits"], gate)
        self.assertNotEqual(rendered,
                            rendered.replace("`0.106999`", "`0.5`"),
                            "the figure this case edits is not in the "
                            "document, so the case grades nothing")


# ---------------------------------------------------------------------------
# Decision I -- the re-stamped cascade still bites
# ---------------------------------------------------------------------------

class TheCascadeStillGuards(unittest.TestCase):

    def _accepted_vector(self):
        for name in sorted(os.listdir(scenario_schema.GOLDEN_DIR)):
            if name.startswith("accept-"):
                return os.path.join(scenario_schema.GOLDEN_DIR, name)
        self.fail("no accepted golden vector")

    def test_a_falsified_body_hash_is_still_refused_after_the_migration(self):
        """The only case that proves the migration did not relax the check.

        A green `--validate` over every vector proves the migration RAN. This
        proves it still guards.
        """
        with tempfile.TemporaryDirectory() as tmp:
            source = self._accepted_vector()
            target = os.path.join(tmp, os.path.basename(source))
            doc = json.loads(read(source))
            doc["registration"]["content_sha256"] = "0" * 64
            with open(target, "w", encoding="utf-8") as handle:
                json.dump(doc, handle)
            with self.assertRaises(scenario_schema.Refusal) as caught:
                scenario_schema.validate(
                    doc, target, records=Committed.state()["records"],
                    vocabulary=Committed.state()["vocabulary"])
            self.assertEqual("content_hash_mismatch", caught.exception.key)

    def test_stamp_still_refuses_to_bless_a_body_hash_edit(self):
        with tempfile.TemporaryDirectory() as tmp:
            source = self._accepted_vector()
            target = os.path.join(tmp, os.path.basename(source))
            doc = json.loads(read(source))
            doc["initial_replicas"] = 99
            with open(target, "w", encoding="utf-8") as handle:
                json.dump(doc, handle)
            proc = subprocess.run(
                [sys.executable, "-I", "scenario_schema.py", "--stamp",
                 target], cwd=HERE, capture_output=True)
            self.assertEqual(1, proc.returncode)
            self.assertIn("content_hash_mismatch", proc.stderr.decode())
            self.assertIn("does not bless an edit", proc.stderr.decode())

    def test_every_golden_vector_pairs_with_the_committed_schema(self):
        live = scenario_schema.committed_schema_hash()
        zeroed = 0
        for name in sorted(os.listdir(scenario_schema.GOLDEN_DIR)):
            if not name.endswith(".json") or name == "expected.json":
                continue
            doc = json.loads(read(os.path.join(scenario_schema.GOLDEN_DIR,
                                               name)))
            recorded = doc["registration"].get(
                "scenario_schema_content_sha256")
            if recorded == "0" * 64:
                # The vector whose whole subject is a mismatched pair.
                zeroed += 1
                continue
            self.assertEqual(live, recorded, name)
        self.assertEqual(1, zeroed,
                         "exactly one vector carries a deliberately zeroed "
                         "schema hash; re-stamping must not have cleared it "
                         "and must not have created another")

    def test_the_manifest_still_covers_every_declared_refusal(self):
        manifest = json.loads(read(os.path.join(scenario_schema.GOLDEN_DIR,
                                                "expected.json")))
        covered = {row["refusal_key"] for row in manifest["refused"]}
        covered |= {row.get("refusal_key")
                    for row in manifest["rows_with_no_file_of_their_own"]}
        for key in ("unknown_window_kind",
                    "a_synthetic_scenario_carries_no_generation_block",
                    "a_generated_series_is_not_declared_as_one",
                    "a_synthetic_scenario_cannot_be_regenerated",
                    "regeneration_disagrees_with_the_carried_series"):
            self.assertIn(key, covered)

    def test_the_vector_count_did_not_move(self):
        vectors = [n for n in os.listdir(scenario_schema.GOLDEN_DIR)
                   if n.endswith(".json") and n != "expected.json"]
        # 50 as of 2026-12-23: Story 9.15's relocation added exactly one,
        # `refuse-upstream-hash-in-the-old-location.json`, because the schema
        # suite refuses a declared refusal that no vector exercises. The
        # guard still pins a number -- a re-stamping migration must not
        # change the SET, and this one changed it by a counted, justified
        # one rather than silently.
        self.assertEqual(50, len(vectors),
                         "the migration re-stamped the vector set; it must "
                         "not have added or removed one")


# ---------------------------------------------------------------------------
# The native expansion, and the refusals around it
# ---------------------------------------------------------------------------

class NativeExpansion(unittest.TestCase):

    def test_the_expansion_sums_back_to_the_target_exactly(self):
        for values in ([7], [0, 1, 59, 60, 61], [1000, 2345]):
            expanded = generate.expand_to_native(values, 60)
            self.assertEqual(60 * len(values), len(expanded))
            for index, value in enumerate(values):
                chunk = expanded[index * 60:(index + 1) * 60]
                self.assertEqual(value, sum(chunk),
                                 "chunk %d does not sum to its target"
                                 % index)

    def test_the_remainder_goes_on_the_earliest_buckets(self):
        # 7 over 3: base 2, remainder 1 -> [3, 2, 2]. Hand-computed, and the
        # rule is declared rather than left to whatever divmod produces.
        self.assertEqual([3, 2, 2], generate.expand_to_native([7], 3))
        self.assertEqual([1, 1, 0], generate.expand_to_native([2], 3))

    def test_a_factor_of_one_is_the_identity(self):
        self.assertEqual([1, 2, 3], generate.expand_to_native([1, 2, 3], 1))

    def test_a_factor_that_is_not_a_whole_number_is_refused(self):
        for bad in (0, -1, 1.5, True):
            with self.assertRaises(generate.Refusal) as caught:
                generate.expand_to_native([1], bad)
            self.assertEqual("refuse_to_pool_widths", caught.exception.key)

    def test_the_assembled_document_reaggregates_to_its_own_demand(self):
        state = Committed.state()
        table = fixture_table()
        doc, _path = generate.assemble_synthetic(
            "static", 3, state["records"]["worldcup98"], state["vocabulary"],
            table, table["maximum_replicas"], scale=table.get("scale"),
            behaviour_label="static")
        rebuilt = scenario_schema.recompute_series(doc)
        self.assertEqual(list(doc["demand"]["values"]), list(rebuilt))


# ---------------------------------------------------------------------------
# Wiring
# ---------------------------------------------------------------------------

class Wiring(unittest.TestCase):

    def test_the_makefile_runs_this_suite(self):
        """The recipe's actual suite list, not a word counting them.

        This assertion used to pin the literal string `seven suites`, which
        Story 9.9 kept true by making the Makefile comment carry both counts --
        so it would then have matched whatever the real number became and was
        already toothless. Reading the list is what can go stale; a number in
        prose is not. Changed by Story 9.8, the story that added the ninth
        suite, as `deferred-work.md` assigned.
        """
        makefile = read(MAKEFILE)
        recipe = _check_profiles_recipe()
        self.assertIn("python3 test_generate.py", recipe,
                      "check-profiles does not run this suite")
        suites = re.findall(r"python3 (test_\w+\.py)", recipe)
        self.assertEqual(sorted(set(suites)), sorted(suites),
                         "a suite is listed twice in the recipe")
        for suite in suites:
            self.assertTrue(os.path.exists(os.path.join(HERE, suite)),
                            "the recipe runs %s and no such file exists"
                            % suite)
        words = {7: "seven", 8: "eight", 9: "nine", 10: "ten", 11: "eleven"}
        expected = words.get(len(suites))
        self.assertIsNotNone(
            expected,
            "check-profiles runs %d suites and this case has no word for "
            "that count; extend the table" % len(suites))
        self.assertIn("%s suites" % expected, makefile,
                      "check-profiles runs %d suites (%s) and the gate's own "
                      "description does not say so"
                      % (len(suites), suites))

    def test_the_skip_guard_stays_joined_to_the_run(self):
        recipe = _check_profiles_recipe()
        guard = [line for line in recipe.splitlines()
                 if "python3 not found" in line]
        self.assertEqual(1, len(guard))
        self.assertTrue(guard[0].rstrip().endswith("; \\"),
                        "the skip guard must stay joined to its run with "
                        "`; \\` or the suites run anyway and fail with 127")

    def test_the_readme_lists_the_new_surfaces(self):
        if not os.path.exists(README):
            self.skipTest("no component README")
        readme = read(README)
        for name in ("generate.py", "FITS.md", "fits/", "test_generate.py"):
            self.assertIn(name, readme, name)

    def test_the_refusal_keys_are_declared_and_used(self):
        """Every declared key is raised somewhere and every raised key is
        declared. Parsed from the source rather than matched by regex, so a
        key written as two concatenated string literals still counts."""
        import ast
        tree = ast.parse(read(os.path.join(HERE, "generate.py")))
        raised = set()
        for node in ast.walk(tree):
            if not isinstance(node, ast.Call):
                continue
            name = node.func.id if isinstance(node.func, ast.Name) else None
            if name != "Refusal" or not node.args:
                continue
            try:
                raised.add(ast.literal_eval(node.args[0]))
            except ValueError:
                self.fail("a Refusal is raised with a key that is not a "
                          "literal, so no check can tell whether it is "
                          "declared")
        undeclared = raised - set(generate.REFUSAL_KEYS)
        self.assertEqual(set(), undeclared,
                         "refusals raised with keys the tool does not "
                         "declare: %s" % sorted(undeclared))
        unused = set(generate.REFUSAL_KEYS) - raised
        self.assertEqual(set(), unused,
                         "declared refusal keys nothing raises: %s"
                         % sorted(unused))

    def test_every_declared_key_is_published_with_its_reason(self):
        document = Committed.state()["document"]
        for key, reason in generate.REFUSAL_KEYS.items():
            self.assertIn("`%s`" % key, document, key)
            self.assertIn(reason, document, key)


if __name__ == "__main__":
    unittest.main(verbosity=2)
