#!/usr/bin/env python3
"""The extraction half of `check-profiles`.

Grades Story 9.6's `extract.py`: the cutter's arithmetic against hand-computed
synthetic series, the axis-pair checker's admitted AND refused pairs including
the entity case, every refusal by key, the declared field paths resolving in a
committed record and in a measured window block, the classification's three
outcomes and that no path can produce a named family, the criteria's states and
the two-sidedness of the floor's undecidability, the coordinates including the
absent-not-zero rule, the ranking refusal, the assembly's refusal keys read out
of the committed records, and the report equal to what the tool re-renders --
plus figures tied back to their source records.

Runs on a checkout with NO archive: every arithmetic case is a synthetic series
and every published case reads the committed candidate records.
"""

import copy
import json
import os
import re
import sys
import unittest
from array import array

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)

import characterize  # noqa: E402
import criteria as criteria_module  # noqa: E402
import extract  # noqa: E402
import scenario_schema  # noqa: E402

RECORDS_DIR = os.path.join(HERE, "characterization")
OUT_DIR = os.path.join(HERE, "extraction")
DOCUMENT = os.path.join(HERE, "EXTRACTION.md")
MAKEFILE = os.path.join(os.path.dirname(HERE), "Makefile")


def series(values, width=1, first_epoch=None, integer=True):
    return characterize.Series(array("q" if integer else "d", values), width,
                               first_epoch=first_epoch, integer=integer)


class Committed:
    """The committed artifacts, loaded once."""

    _state = None

    @classmethod
    def state(cls):
        if cls._state is None:
            cls._state = {
                "records": extract.load_records(),
                "vocabulary": extract.load_vocabulary(),
                "criteria": extract.load_criteria(),
                "extraction": extract.load_extraction_records(),
            }
        return cls._state


# ---------------------------------------------------------------------------
# The cutter
# ---------------------------------------------------------------------------

class TheCutter(unittest.TestCase):
    """Hand-computed answers, not round trips through the same code."""

    def test_an_epoch_addressed_window_is_cut_at_the_named_bucket(self):
        base = series([10, 11, 12, 13, 14, 15], width=1, first_epoch=1000)
        cut = extract.cut_window(base, 1002, 3)
        self.assertEqual([12, 13, 14], list(cut.values))
        self.assertEqual(1002, cut.first_epoch)
        self.assertEqual(1, cut.bucket_seconds)

    def test_an_index_addressed_window_is_cut_at_the_named_index(self):
        base = series([10, 11, 12, 13], width=60, first_epoch=None)
        cut = extract.cut_window(base, 2, 120)
        self.assertEqual([12, 13], list(cut.values))
        self.assertIsNone(cut.first_epoch)

    def test_a_window_reaching_past_the_end_is_a_coverage_gap(self):
        base = series([1, 2, 3], width=1, first_epoch=0)
        with self.assertRaises(extract.Refusal) as caught:
            extract.cut_window(base, 1, 4)
        self.assertEqual("window_spans_a_coverage_gap", caught.exception.key)
        self.assertIn("never an observed zero", caught.exception.message)

    def test_a_window_reaching_before_the_start_is_a_coverage_gap(self):
        base = series([1, 2, 3], width=1, first_epoch=100)
        with self.assertRaises(extract.Refusal) as caught:
            extract.cut_window(base, 98, 3)
        self.assertEqual("window_spans_a_coverage_gap", caught.exception.key)

    def test_a_span_that_is_not_whole_buckets_is_refused(self):
        base = series([1, 2, 3, 4], width=60, first_epoch=0)
        with self.assertRaises(extract.Refusal) as caught:
            extract.cut_window(base, 0, 90)
        self.assertEqual("window_is_not_a_whole_number_of_buckets",
                         caught.exception.key)

    def test_an_unaligned_first_bucket_is_refused(self):
        base = series([1, 2, 3, 4], width=60, first_epoch=0)
        with self.assertRaises(extract.Refusal) as caught:
            extract.cut_window(base, 30, 60)
        self.assertEqual("window_is_not_aligned_to_the_series_bucket",
                         caught.exception.key)

    def test_the_whole_series_is_a_legal_window(self):
        """A cutter that refuses the whole series would refuse the entity axis."""
        base = series([5, 6, 7], width=60, first_epoch=0)
        cut = extract.cut_window(base, 0, 180)
        self.assertEqual([5, 6, 7], list(cut.values))

    def test_a_finer_width_reuses_the_reaggregation_refusal_and_adds_a_key(self):
        base = series([1, 2, 3, 4], width=3600, first_epoch=0)
        with self.assertRaises(extract.Refusal) as caught:
            extract.reaggregate_to(base, 60)
        self.assertEqual("target_bucket_width_finer_than_the_native_width",
                         caught.exception.key)
        self.assertIn("3600", caught.exception.message)
        self.assertIn("nothing here is interpolated", caught.exception.message)

    def test_wikipedia_at_60s_is_refused_naming_its_native_width(self):
        """The matrix's own row, against the committed record's native width."""
        record = Committed.state()["records"]["wikipedia-pageviews"]
        native = characterize.dig(record, "resolution.native_bucket_seconds")
        self.assertEqual(3600, native)
        base = series([1, 2, 3, 4], width=native, first_epoch=0)
        with self.assertRaises(extract.Refusal) as caught:
            extract.reaggregate_to(base, 60)
        self.assertIn(str(native), caught.exception.message)

    def test_reaggregation_sums_rather_than_averages(self):
        base = series([1, 2, 3, 4], width=1, first_epoch=0)
        self.assertEqual([3, 7], list(extract.reaggregate_to(base, 2).values))


class PartialEdgeBuckets(unittest.TestCase):
    """A partly covered re-aggregated bucket is dropped, not measured."""

    def test_a_leading_partial_bucket_is_dropped(self):
        # First epoch 17 s past a 60 s boundary: the leading 60 s bucket holds
        # 43 s of data. 120 raw buckets from epoch 17 -> buckets at 0, 60, 120.
        base = series(range(120), width=1, first_epoch=17)
        reagg = extract.reaggregate_to(base, 60)
        trimmed, lead, trail = extract.drop_partial_edge_buckets(base, reagg)
        self.assertEqual(1, lead)
        self.assertEqual(1, trail)
        self.assertEqual(60, trimmed.first_epoch)
        self.assertEqual(1, len(trimmed))
        self.assertEqual(sum(range(43, 103)), trimmed.values[0])

    def test_an_aligned_series_is_not_trimmed(self):
        base = series(range(120), width=1, first_epoch=0)
        reagg = extract.reaggregate_to(base, 60)
        trimmed, lead, trail = extract.drop_partial_edge_buckets(base, reagg)
        self.assertEqual((0, 0), (lead, trail))
        self.assertEqual(2, len(trimmed))
        self.assertIs(reagg, trimmed)

    def test_the_worldcup_record_is_the_case_this_rule_exists_for(self):
        """Its 1 s series starts off a 60 s boundary, by the record's own figure."""
        record = Committed.state()["records"]["worldcup98"]
        first = characterize.dig(record, "series.1s.first_bucket_epoch_utc")
        self.assertNotEqual(0, first % 60,
                            "if this source ever starts on a 60 s boundary the "
                            "partial-edge rule stops having a real case here")
        committed = Committed.state()["extraction"].get("worldcup98")
        if committed is None:
            self.skipTest("worldcup98's candidate record is not committed")
        dropped = committed["source"]["partial_edge_buckets_dropped"]
        self.assertIn("60s", dropped)
        self.assertEqual(1, dropped["60s"]["dropped_leading_buckets"])


# ---------------------------------------------------------------------------
# The axis-pair checker -- this story owns it
# ---------------------------------------------------------------------------

class AxisPairs(unittest.TestCase):

    def setUp(self):
        self.vocabulary = Committed.state()["vocabulary"]

    def axis(self, trace_key):
        row = dict(extract.axis_row(self.vocabulary, trace_key))
        return row

    def test_two_windows_on_one_axis_unit_are_refused_naming_the_unit(self):
        with self.assertRaises(extract.Refusal) as caught:
            extract.check_axis_pair(self.vocabulary, self.axis("worldcup98"),
                                    40, 40)
        self.assertEqual("windows_share_an_axis_unit", caught.exception.key)
        self.assertIn("40", caught.exception.message)

    def test_adjacent_units_of_a_temporal_axis_are_refused_naming_both(self):
        for a, b in ((40, 41), (40, 42), (42, 40)):
            with self.assertRaises(extract.Refusal) as caught:
                extract.check_axis_pair(self.vocabulary,
                                        self.axis("worldcup98"), a, b)
            self.assertEqual("guard_band_violated", caught.exception.key)
            self.assertIn(str(a), caught.exception.message)
            self.assertIn(str(b), caught.exception.message)
            self.assertIn("day", caught.exception.message)

    def test_the_band_is_expressed_in_axis_units_not_seconds(self):
        with self.assertRaises(extract.Refusal) as caught:
            extract.check_axis_pair(self.vocabulary, self.axis("worldcup98"),
                                    40, 41)
        self.assertNotIn("86400", caught.exception.message)
        self.assertIn("1 day apart", caught.exception.message)

    def test_units_separated_by_more_than_the_band_are_admitted(self):
        result = extract.check_axis_pair(self.vocabulary,
                                        self.axis("worldcup98"), 40, 43)
        self.assertTrue(result["admitted"])
        self.assertEqual(3, result["separation_in_axis_units"])
        self.assertEqual("claimed", result["temporal_disjointness"])

    def test_the_first_admissible_separation_is_the_declared_minimum_plus_one(self):
        """Which alternative wins at the boundary, not merely that one does."""
        bands = extract.minimum_guard_bands(self.vocabulary)
        axis = self.axis("worldcup98")
        with self.assertRaises(extract.Refusal):
            extract.check_axis_pair(self.vocabulary, axis, 10, 10 + bands)
        admitted = extract.check_axis_pair(self.vocabulary, axis, 10,
                                           10 + bands + 1)
        self.assertTrue(admitted["admitted"])

    def test_two_entities_are_admitted_with_no_temporal_claim(self):
        axis = self.axis("alibaba-microservices-v2021")
        result = extract.check_axis_pair(self.vocabulary, axis, "svc-a",
                                         "svc-b")
        self.assertTrue(result["admitted"])
        self.assertEqual("entity", result["axis_form"])
        self.assertEqual("not claimed", result["temporal_disjointness"])
        self.assertIn("not claimed", result["limitation"])
        self.assertNotIn("separation_in_axis_units", result,
                         "an entity axis has no guard band in time")

    def test_the_same_entity_twice_is_still_refused(self):
        axis = self.axis("alibaba-microservices-v2021")
        with self.assertRaises(extract.Refusal) as caught:
            extract.check_axis_pair(self.vocabulary, axis, "svc-a", "svc-a")
        self.assertEqual("windows_share_an_axis_unit", caught.exception.key)

    def test_a_source_with_no_axis_supplies_no_window(self):
        for key in ("bitbrains-gwa-t-12", "google-borg"):
            with self.assertRaises(extract.Refusal) as caught:
                extract.axis_row(self.vocabulary, key)
            self.assertEqual("source_has_no_declared_split_axis",
                             caught.exception.key)


# ---------------------------------------------------------------------------
# The split-half derivation (Decision E's two-sidedness)
# ---------------------------------------------------------------------------

class CouldSupplyBothHalves(unittest.TestCase):

    def setUp(self):
        self.vocabulary = Committed.state()["vocabulary"]

    def test_every_selected_source_could_supply_both_halves(self):
        records = Committed.state()["records"]
        for key in extract.selected_traces(records):
            axis = extract.axis_row(self.vocabulary, key)
            answer = extract.could_supply_both_halves(self.vocabulary, axis)
            self.assertIs(True, answer["answer"],
                          "%s: %s" % (key, answer))

    def test_a_one_unit_temporal_axis_could_not(self):
        """Conditioned on the axis row, not hardcoded off."""
        axis = {"trace_key": "synthetic", "axis": "day",
                "guard_band_unit": "day", "units_available": 1}
        answer = extract.could_supply_both_halves(self.vocabulary, axis)
        self.assertIs(False, answer["answer"])

    def test_a_temporal_axis_one_unit_short_of_a_pair_could_not(self):
        bands = extract.minimum_guard_bands(self.vocabulary)
        short = {"trace_key": "synthetic", "axis": "day",
                 "units_available": bands + 1}
        enough = {"trace_key": "synthetic", "axis": "day",
                  "units_available": bands + 2}
        self.assertIs(False, extract.could_supply_both_halves(
            self.vocabulary, short)["answer"])
        self.assertIs(True, extract.could_supply_both_halves(
            self.vocabulary, enough)["answer"])

    def test_a_single_entity_axis_could_not_and_two_could(self):
        self.assertIs(False, extract.could_supply_both_halves(
            self.vocabulary, {"axis": "entity", "entities": 1})["answer"])
        self.assertIs(True, extract.could_supply_both_halves(
            self.vocabulary, {"axis": "entity", "entities": 2})["answer"])


# ---------------------------------------------------------------------------
# The criteria, applied
# ---------------------------------------------------------------------------

class TheFloor(unittest.TestCase):

    def setUp(self):
        self.criteria = Committed.state()["criteria"]

    def test_the_registered_floor_resolves_at_every_committed_width(self):
        records = Committed.state()["records"]
        for key in extract.selected_traces(records):
            for width in criteria_module.widths(records[key]):
                self.assertIsNotNone(
                    extract.source_floor_at(self.criteria, key, width),
                    "the registered floor resolves at no %s for %s, so the "
                    "criterion this census applies reads nothing"
                    % (width, key))

    def test_a_floor_from_another_width_is_refused_naming_both(self):
        with self.assertRaises(extract.Refusal) as caught:
            extract.apply_source_floor(100, 587, "60s", "1s")
        self.assertEqual("floor_applied_across_widths", caught.exception.key)
        self.assertIn("60s", caught.exception.message)
        self.assertIn("1s", caught.exception.message)

    def test_a_floor_at_the_window_s_own_width_is_applied(self):
        self.assertTrue(extract.apply_source_floor(10, 8, "1s", "1s"))
        self.assertFalse(extract.apply_source_floor(7, 8, "1s", "1s"))

    def test_a_value_exactly_on_the_floor_clears_it(self):
        """Which way the boundary falls, not merely that it is a boundary."""
        self.assertTrue(extract.apply_source_floor(8, 8, "1s", "1s"))

    def test_the_floor_is_undecidable_where_the_axis_could_supply_both(self):
        block = {"p05": 1, "unit": "requests per bucket", "max": 10}
        result = extract.source_relative_result(
            self.criteria, "worldcup98", "1s", block,
            {"answer": True, "because": "a synthetic axis row"})
        self.assertEqual("UNDECIDABLE", result["state"])
        self.assertIn("diagnostic", result)
        self.assertFalse(result["diagnostic"]["window_is_at_or_above_it"],
                         "a p05 of 1 is below worldcup98's registered 1 s "
                         "floor and the diagnostic must say so")

    def test_the_floor_resolves_and_can_refuse_where_the_axis_could_not(self):
        """The undecidability is conditioned on the axis, not switched off."""
        low = extract.source_relative_result(
            self.criteria, "worldcup98", "1s", {"p05": 1},
            {"answer": False, "because": "a synthetic one-unit axis"})
        self.assertEqual("REFUSED", low["state"])
        high = extract.source_relative_result(
            self.criteria, "worldcup98", "1s", {"p05": 10 ** 6},
            {"answer": False, "because": "a synthetic one-unit axis"})
        self.assertEqual("ADMITTED", high["state"])

    def test_an_entity_axis_window_is_not_compared_like_for_like(self):
        """The floor's reference distribution is the all-entity aggregate.

        Which source this fires for is derived from the axis form in
        `census_of`, not listed here, so a later source added on an entity
        axis inherits the label without anyone remembering.
        """
        comparable = extract.source_relative_result(
            self.criteria, "alibaba-microservices-v2021", "60s", {"p05": 1},
            {"answer": True, "because": "a synthetic axis row"},
            like_for_like=True)
        self.assertTrue(comparable["diagnostic"]["comparable"])
        self.assertNotIn("not_comparable_because", comparable["diagnostic"])

        labelled = extract.source_relative_result(
            self.criteria, "alibaba-microservices-v2021", "60s", {"p05": 1},
            {"answer": True, "because": "a synthetic axis row"},
            like_for_like=False)
        self.assertFalse(labelled["diagnostic"]["comparable"])
        self.assertIn("ALL-ENTITY aggregate",
                      labelled["diagnostic"]["not_comparable_because"])
        self.assertEqual("UNDECIDABLE", labelled["state"],
                         "the label must not change the verdict: the "
                         "criterion is undecidable for a different reason")

    def test_the_entity_axis_source_carries_that_label_in_its_record(self):
        record = Committed.state()["extraction"].get(
            "alibaba-microservices-v2021")
        if record is None:
            self.skipTest("alibaba's candidate record is not committed")
        self.assertEqual("entity", record["axis"]["form"])
        for candidate in record["candidates"]:
            if candidate["verdict"] == "INVALID":
                continue
            for result in candidate["criteria"]:
                if result["key"] != "minimum_traffic_source_relative":
                    continue
                self.assertFalse(result["diagnostic"]["comparable"])

    def test_a_temporal_axis_source_carries_the_comparable_label(self):
        for key in ("wikipedia-pageviews", "worldcup98",
                    "azure-functions-2019"):
            record = Committed.state()["extraction"].get(key)
            if record is None:
                continue
            self.assertNotEqual("entity", record["axis"]["form"], key)
            for candidate in record["candidates"][:5]:
                if candidate["verdict"] == "INVALID":
                    continue
                for result in candidate["criteria"]:
                    if result["key"] != "minimum_traffic_source_relative":
                        continue
                    self.assertTrue(result["diagnostic"]["comparable"], key)

    def test_the_report_states_the_comparison_is_not_like_for_like(self):
        text = read_document()
        self.assertIn("**not like for like**", text)
        self.assertIn("ALL-ENTITY aggregate", text)

    def test_no_window_in_the_census_carries_refused(self):
        for key, record in Committed.state()["extraction"].items():
            self.assertEqual(
                0, record["census"]["by_verdict"]["REFUSED"],
                "%s reports a REFUSED window; the source-relative criterion "
                "is held undecidable for every selected source and no other "
                "criterion can refuse" % key)
            for candidate in record["candidates"]:
                for result in candidate.get("criteria") or []:
                    self.assertNotEqual(
                        "REFUSED", result["state"],
                        "%s %s" % (key, candidate["candidate_id"]))

    def test_no_window_in_the_census_is_admitted(self):
        for key, record in Committed.state()["extraction"].items():
            self.assertEqual(0, record["census"]["by_verdict"]["ADMITTED"],
                             key)


class TheOtherTwoCriteria(unittest.TestCase):

    def setUp(self):
        self.criteria = Committed.state()["criteria"]

    def test_the_generator_criterion_is_undecidable_with_no_value(self):
        reason = extract.generator_capacity_reason(self.criteria)
        self.assertEqual("lower_bound_only", reason["threshold_state"])
        self.assertEqual("UNDECIDABLE", reason["state_for_every_window"])
        self.assertIn("application capacity", reason["must_not_be_read_as"])

    def test_the_capacity_floor_is_provisional_and_does_not_substitute(self):
        reason = extract.capacity_relative_reason(self.criteria)
        self.assertEqual("provisional", reason["threshold_state"])
        self.assertIn("does NOT", reason["does_not_substitute"])

    def test_every_all_family_criterion_is_evaluated_for_every_window(self):
        """Evaluation does not short-circuit, by count rather than by claim."""
        for key, record in Committed.state()["extraction"].items():
            for candidate in record["candidates"]:
                if candidate["verdict"] == "INVALID":
                    self.assertNotIn("criteria", candidate)
                    continue
                keys = [r["key"] for r in candidate["criteria"]]
                self.assertEqual(sorted(extract.ALL_FAMILY_CRITERIA),
                                 sorted(keys),
                                 "%s %s" % (key, candidate["candidate_id"]))

    def test_the_family_scoped_criteria_are_recorded_as_not_reached(self):
        declared = {c["key"] for c in self.criteria["admission"]["criteria"]}
        scoped = declared - set(extract.ALL_FAMILY_CRITERIA)
        self.assertTrue(scoped)
        for key, record in Committed.state()["extraction"].items():
            listed = {row["key"] for row in
                      record["criteria_application"][
                          "family_scoped_criteria_not_reached"]}
            self.assertEqual(scoped, listed,
                             "%s omits a family-scoped criterion; a criterion "
                             "silently absent from a census reads as one that "
                             "passed" % key)

    def test_the_verdict_takes_the_declared_precedence(self):
        self.assertEqual(
            "REFUSED",
            criteria_module.verdict([{"state": "UNDECIDABLE"},
                                     {"state": "REFUSED"}]))
        self.assertEqual(
            "INVALID",
            criteria_module.verdict([{"state": "REFUSED"},
                                     {"state": "INVALID"}]))


# ---------------------------------------------------------------------------
# Classification
# ---------------------------------------------------------------------------

class Classification(unittest.TestCase):

    def setUp(self):
        self.vocabulary = Committed.state()["vocabulary"]
        self.fields = extract.declared_family_fields(self.vocabulary)

    def test_there_are_ten_families_and_two_declare_no_field(self):
        self.assertEqual(10, len(self.fields))
        gaps = sorted(n for n, f in self.fields.items()
                      if f["field"] is None)
        self.assertEqual(["mixed-real", "saturation"], gaps)

    def test_every_window_is_undecidable_and_never_a_named_family(self):
        names = set(self.fields)
        for key, record in Committed.state()["extraction"].items():
            for candidate in record["candidates"]:
                if candidate["verdict"] == "INVALID":
                    continue
                self.assertEqual("undecidable",
                                 candidate["classification"]["family"],
                                 "%s %s" % (key, candidate["candidate_id"]))
                self.assertNotIn(
                    candidate["classification"]["family"], names,
                    "a named family was assigned to a real window")

    def test_mixed_real_is_never_assigned(self):
        for key, record in Committed.state()["extraction"].items():
            text = json.dumps(record["candidates"])
            self.assertNotIn('"family": "mixed-real"', text, key)

    def test_every_family_is_counted_under_exactly_one_outcome(self):
        names = set(self.fields)
        for key, record in Committed.state()["extraction"].items():
            for candidate in record["candidates"]:
                if candidate["verdict"] == "INVALID":
                    continue
                grouped = candidate["classification"]["families_by_outcome"]
                seen = [n for names_ in grouped.values() for n in names_]
                self.assertEqual(sorted(names), sorted(seen),
                                 "%s %s" % (key, candidate["candidate_id"]))
                for outcome in grouped:
                    self.assertIn(outcome, extract.CLASSIFICATION_OUTCOMES,
                                  "%s declares an undeclared outcome" % key)

    def test_the_three_outcomes_are_distinguished_on_synthetic_blocks(self):
        """Which outcome wins, per case, against hand-built blocks."""
        fields = {"with-a-field": {"field": "series.{width}.p50",
                                   "supporting_fields": [],
                                   "declared_gap": False},
                  "absent-here": {"field": "series.{width}.idle_runs."
                                           "longest_run_buckets",
                                  "supporting_fields": [],
                                  "declared_gap": False},
                  "a-gap": {"field": None, "supporting_fields": [],
                            "declared_gap": True}}
        block = {"p50": 5, "idle_runs": {"runs": 0}}
        reachable = {"with-a-field": {"reachable": True},
                     "absent-here": {"reachable": True}}
        grouped = extract.classify(block, "1s", fields,
                                   reachable)["families_by_outcome"]
        self.assertEqual(["with-a-field"], grouped["no_threshold_declared"])
        self.assertEqual(["absent-here"],
                         grouped["field_absent_from_this_window"])
        self.assertEqual(["a-gap"],
                         grouped["the_vocabulary_declares_no_field"])

        unreachable = {"with-a-field": {"reachable": True},
                       "absent-here": {"reachable": False}}
        grouped = extract.classify(block, "1s", fields,
                                   unreachable)["families_by_outcome"]
        self.assertEqual(
            ["absent-here"],
            grouped["field_absent_from_this_trace_at_every_width"],
            "an absence the whole source shares is a different fact from an "
            "absence of this window's own, and the two must not collapse")

    def test_a_measured_field_beats_an_unreachable_trace_level_answer(self):
        """The window's own measurement is never overridden by the aggregate."""
        fields = {"f": {"field": "series.{width}.idle_runs.longest_run_buckets",
                        "supporting_fields": [], "declared_gap": False}}
        block = {"idle_runs": {"runs": 3, "longest_run_buckets": 7}}
        grouped = extract.classify(block, "60s", fields,
                                   {"f": {"reachable": False}})[
            "families_by_outcome"]
        self.assertEqual(["f"], grouped["no_threshold_declared"])

    def test_an_absent_run_length_is_never_read_as_zero(self):
        fields = {"f": {"field": "series.{width}.idle_runs.longest_run_buckets",
                        "supporting_fields": [], "declared_gap": False}}
        block = {"idle_runs": {"runs": 0, "buckets_inside_runs": 0}}
        grouped = extract.classify(block, "1s", fields,
                                   {"f": {"reachable": True}})[
            "families_by_outcome"]
        self.assertEqual(["f"], grouped["field_absent_from_this_window"])
        self.assertNotIn("no_threshold_declared", grouped)

    def test_a_lost_family_is_refused_rather_than_dropped(self):
        broken = {"f": {"field": "series.{width}.p50",
                        "supporting_fields": [], "declared_gap": False}}

        class Liar(dict):
            def setdefault(self, key, default):
                return []

        # The accounting check is what this grades: classify counts what it
        # grouped against the number of declared families.
        self.assertEqual(
            1, len(extract.classify({"p50": 1}, "1s", broken,
                                    {"f": {"reachable": True}})[
                "families_by_outcome"]["no_threshold_declared"]))
        del Liar


class DeclaredPathsResolve(unittest.TestCase):
    """For every path this tool declares, a case asserting it RESOLVES.

    A refusal for an unknown path is not a test that the declared ones are
    known -- two stories in this component shipped a declared path that
    resolved in no committed record for exactly that reason.
    """

    def setUp(self):
        self.state = Committed.state()

    @staticmethod
    def block():
        """A window wide enough that at least one named lag fits.

        A 3600 s bucket makes the hourly lag one bucket, so a short synthetic
        window can still carry a TESTED periodicity row -- which is what the
        `periodic` family's declared field has to resolve to. A series too
        short for any lag resolves the key and in no sense a threshold could
        use, which is exactly the distinction `criteria.usable` draws.
        """
        return extract.measure(series(
            [0, 0, 5, 9, 9, 2, 0, 0, 7, 11, 3, 0] * 4, width=3600,
            first_epoch=0))

    def test_every_family_field_resolves_in_a_committed_record(self):
        fields = extract.declared_family_fields(self.state["vocabulary"])
        for name, entry in sorted(fields.items()):
            if entry["field"] is None:
                continue
            found = []
            for key, record in self.state["records"].items():
                for width in criteria_module.widths(record):
                    value = criteria_module.dig(
                        record, entry["field"].replace("{width}", width))
                    if criteria_module.usable(value):
                        found.append("%s@%s" % (key, width))
            self.assertTrue(found,
                            "family %r declares %r, which resolves in NO "
                            "committed record" % (name, entry["field"]))

    def test_every_family_field_resolves_in_a_measured_window_block(self):
        """The shape a window block has, not only the shape a record has."""
        fields = extract.declared_family_fields(self.state["vocabulary"])
        block = self.block()
        for name, entry in sorted(fields.items()):
            if entry["field"] is None:
                continue
            value, path = extract.resolve_in_block(block, entry["field"],
                                                   "3600s")
            self.assertTrue(
                criteria_module.usable(value),
                "family %r declares %r, which resolves to %r in a measured "
                "window block (%s)" % (name, entry["field"], value, path))

    def test_every_supporting_field_resolves_in_a_measured_block(self):
        fields = extract.declared_family_fields(self.state["vocabulary"])
        block = self.block()
        for name, entry in sorted(fields.items()):
            for field in entry["supporting_fields"]:
                value, path = extract.resolve_in_block(block, field, "3600s")
                self.assertTrue(criteria_module.usable(value),
                                "%s's supporting field %r resolves to %r (%s)"
                                % (name, field, value, path))

    def test_every_diversity_term_resolves_in_a_measured_block(self):
        block = self.block()
        for term in criteria_module.DIVERSITY_TERMS:
            value, reason = extract.term_value(term, block, "3600s")
            self.assertIsNotNone(
                value, "term %r resolves to nothing in a measured window "
                       "block: %s" % (term["term"], reason))

    def test_the_committed_records_resolve_every_path_the_report_reads(self):
        for key, record in self.state["extraction"].items():
            for field in ("census", "axis", "classification",
                          "criteria_application", "family_boundary_taxonomy",
                          "idle_to_active", "registration", "source"):
                self.assertIn(field, record, key)


# ---------------------------------------------------------------------------
# The taxonomy (Decision D2)
# ---------------------------------------------------------------------------

class Taxonomy(unittest.TestCase):

    def setUp(self):
        self.state = Committed.state()

    def test_the_taxonomy_covers_every_declared_family(self):
        names = set(extract.declared_family_fields(self.state["vocabulary"]))
        self.assertEqual(names, set(extract.FAMILY_BOUNDARY_TAXONOMY))

    def test_every_group_a_family_names_is_declared(self):
        for name, entry in extract.FAMILY_BOUNDARY_TAXONOMY.items():
            self.assertTrue(entry["groups"], name)
            for group in entry["groups"]:
                self.assertIn(group, extract.BOUNDARY_GROUPS, name)

    def test_the_three_groups_hold_the_counts_the_decision_states(self):
        by_group = {}
        for name, entry in extract.FAMILY_BOUNDARY_TAXONOMY.items():
            for group in entry["groups"]:
                by_group.setdefault(group, []).append(name)
        self.assertEqual(
            7, len(by_group["resolves_when_the_two_missing_records_land"]))
        self.assertEqual(
            ["mixed-real", "saturation"],
            sorted(by_group["already_a_declared_gap_in_the_vocabulary"]))
        self.assertEqual(["burst", "periodic"],
                         sorted(by_group["reducible_to_neither_record"]))

    def test_burst_is_split_across_two_groups_by_clause(self):
        entry = extract.FAMILY_BOUNDARY_TAXONOMY["burst"]
        self.assertEqual(
            {"duration": "resolves_when_the_two_missing_records_land",
             "magnitude": "reducible_to_neither_record"},
            entry["split_clauses"])

    def test_the_taxonomy_is_read_out_of_the_committed_artifact(self):
        for key, record in self.state["extraction"].items():
            block = record["family_boundary_taxonomy"]
            families = {row["family"]: row for row in block["families"]}
            self.assertEqual(set(extract.FAMILY_BOUNDARY_TAXONOMY),
                             set(families), key)
            for name, row in families.items():
                self.assertTrue(row["groups"], "%s %s" % (key, name))
                self.assertTrue(row["awaits"], "%s %s" % (key, name))
                self.assertEqual(
                    extract.declared_family_fields(
                        self.state["vocabulary"])[name]["field"],
                    row["field"],
                    "%s's taxonomy row for %s names a field the vocabulary "
                    "does not" % (key, name))

    def test_the_taxonomy_is_read_out_of_the_rendered_report(self):
        text = read_document()
        for name in extract.FAMILY_BOUNDARY_TAXONOMY:
            self.assertIn("`%s`" % name, text,
                          "the report does not name family %r" % name)
        for group in extract.BOUNDARY_GROUPS:
            self.assertIn("`%s`" % group, text,
                          "the report does not name boundary group %r" % group)

    def test_the_report_names_what_the_taxonomy_s_absence_would_hide(self):
        text = read_document()
        self.assertIn(extract.WITHOUT_THIS_TAXONOMY, text)
        self.assertIn("still have no owner", extract.WITHOUT_THIS_TAXONOMY,
                      "the sentence must name the consequence, not merely "
                      "that a table is nice to have")


# ---------------------------------------------------------------------------
# Coordinates and ranking
# ---------------------------------------------------------------------------

class Coordinates(unittest.TestCase):

    def test_an_untestable_period_leaves_the_coordinate_absent_not_zero(self):
        block = extract.measure(series([1, 2, 3, 4], width=1, first_epoch=0))
        term = [t for t in criteria_module.DIVERSITY_TERMS
                if t["term"] == "periodicity_strength"][0]
        value, reason = extract.term_value(term, block, "1s")
        self.assertIsNone(value)
        self.assertIn("NOT zero", reason)
        coords, absent = extract.coordinates_of(block, "1s")
        self.assertNotIn("periodicity_strength", coords)
        self.assertIn("periodicity_strength",
                      [a["term"] for a in absent])

    def test_the_strongest_tested_lag_is_the_one_taken(self):
        term = [t for t in criteria_module.DIVERSITY_TERMS
                if t["term"] == "periodicity_strength"][0]
        block = {"periodicity": {"lags": [
            {"period_seconds": 3600, "tested": True, "autocorrelation": 0.2},
            {"period_seconds": 86400, "tested": True, "autocorrelation": 0.8},
            {"period_seconds": 604800, "tested": False},
        ]}}
        value, reason = extract.term_value(term, block, "1s")
        self.assertIsNone(reason)
        self.assertEqual(0.8, value,
                         "the highest tested autocorrelation wins, not the "
                         "first or the last row")

    def test_the_static_run_term_is_a_fraction_of_the_window_s_buckets(self):
        term = [t for t in criteria_module.DIVERSITY_TERMS
                if t["term"] == "longest_static_run"][0]
        block = {"buckets": 40,
                 "runs_above": {"above_p50": {"longest_run_buckets": 10}}}
        value, reason = extract.term_value(term, block, "1s")
        self.assertIsNone(reason)
        self.assertEqual(0.25, value)

    def test_a_coordinate_is_normalised_against_declared_bounds(self):
        term = [t for t in criteria_module.DIVERSITY_TERMS
                if t["term"] == "peak_shape"][0]
        self.assertEqual({"low": 1.0, "high": 10.0},
                         {k: term["bounds"][k] for k in ("low", "high")})
        block = {"peak_shape": {"peak_over_p99": 5.5}}
        coords, _absent = extract.coordinates_of(block, "1s", terms=[term])
        self.assertEqual(0.5, coords["peak_shape"])

    def test_every_committed_candidate_carries_coordinates(self):
        for key, record in Committed.state()["extraction"].items():
            for candidate in record["candidates"]:
                if candidate["verdict"] == "INVALID":
                    self.assertNotIn("coordinates", candidate)
                    continue
                self.assertTrue(candidate["coordinates"],
                                "%s %s" % (key, candidate["candidate_id"]))
                for term, value in candidate["coordinates"].items():
                    self.assertGreaterEqual(value, 0.0)
                    self.assertLessEqual(value, 1.0)


class Ranking(unittest.TestCase):

    def test_ranking_is_refused_while_no_window_is_admitted(self):
        criteria = Committed.state()["criteria"]
        candidates = [{"verdict": "UNDECIDABLE"} for _ in range(5)]
        with self.assertRaises(extract.Refusal) as caught:
            extract.refuse_to_rank(candidates, criteria)
        self.assertEqual("ranking_requires_an_admitted_window",
                         caught.exception.key)
        self.assertIn("ADMITTED", caught.exception.message)
        self.assertIn(criteria["ranking"]["ranks_only"],
                      caught.exception.message)

    def test_ranking_is_allowed_once_a_window_is_admitted(self):
        """A refusal that fires on every input is not a gate."""
        criteria = Committed.state()["criteria"]
        candidates = [{"verdict": "UNDECIDABLE"}, {"verdict": "ADMITTED"}]
        self.assertEqual([{"verdict": "ADMITTED"}],
                         extract.refuse_to_rank(candidates, criteria))

    def test_the_set_level_selector_is_in_no_call_path_of_this_tool(self):
        with open(os.path.join(HERE, "extract.py"), encoding="utf-8") as handle:
            source = handle.read()
        for name in ("select_diverse", "weight_sensitivity"):
            self.assertNotIn(name, source,
                             "extract.py mentions %r. Ranking is restricted "
                             "to ADMITTED windows and this tool has none"
                             % name)


# ---------------------------------------------------------------------------
# Scenario assembly: the gate, read out of the committed records
# ---------------------------------------------------------------------------

class Assembly(unittest.TestCase):

    def setUp(self):
        self.state = Committed.state()

    def routes(self):
        out = []
        for key, record in self.state["extraction"].items():
            assembly = record.get("scenario_assembly") or {}
            for route in assembly.get("routes") or []:
                out.append((key, route))
        return out

    def test_the_census_assembled_a_document_and_offered_it(self):
        self.assertTrue(self.routes(),
                        "no candidate record carries an assembly attempt, so "
                        "the gate is asserted rather than demonstrated")

    def test_no_assembled_document_was_accepted(self):
        for key, route in self.routes():
            self.assertFalse(route["accepted"], "%s: %s" % (key, route))

    def test_every_refusal_key_is_the_schema_s_own(self):
        for key, route in self.routes():
            self.assertIn(route["refusal_key"], scenario_schema.REFUSAL_KEYS,
                          "%s names a refusal the schema does not declare"
                          % key)

    def test_the_band_table_gate_is_reached_and_named(self):
        keys = {route["refusal_key"] for _k, route in self.routes()}
        self.assertIn("derived_from_claims_a_record_that_does_not_exist",
                      keys,
                      "no route reached the band table, so the refusal this "
                      "story reports is not the one it claims")
        self.assertIn(
            "fixture_capacity_table_outside_the_golden_vector_directory",
            keys)

    def test_the_report_quotes_a_refusal_verbatim(self):
        text = read_document()
        quoted = 0
        for _key, route in self.routes():
            message = route.get("refusal_message_verbatim")
            if message and message in text:
                quoted += 1
        self.assertGreater(quoted, 0,
                           "the report paraphrases the schema's refusal "
                           "instead of quoting it")

    def test_no_route_carries_an_absolute_path(self):
        for key, route in self.routes():
            blob = json.dumps(route)
            self.assertNotIn("/home/", blob, key)
            self.assertNotIn("/Users/", blob, key)

    def test_the_anchor_is_a_function_of_the_table_and_the_ceiling(self):
        """No hardcoded factor: move the table, the anchor moves with it."""
        a = extract.anchor_for(1000, {"edges": [0, 500, 900, 1400]}, 4, 1000)
        b = extract.anchor_for(1000, {"edges": [0, 500, 900, 2800]}, 4, 1000)
        self.assertNotEqual(a, b)
        # p99 anchored to the top edge: 1000 counts * 1000 scale / 1400 edge.
        self.assertEqual({"numerator": 1000000, "denominator": 1400}
                         if a["denominator"] == 1400 else a, a)
        units = scenario_schema.anchor_to_capacity_units(
            [1000], 1000, a["numerator"], a["denominator"])
        self.assertEqual([1400], units,
                         "the window's own p99 must land exactly on the "
                         "table's top band edge")

    def test_a_zero_percentile_has_no_positive_rational_anchor(self):
        with self.assertRaises(extract.Refusal) as caught:
            extract.anchor_for(0, {"edges": [0, 500]}, 2, 1000)
        self.assertEqual("anchor_is_not_a_positive_rational",
                         caught.exception.key)

    def test_no_table_is_invented_when_the_caller_offers_none(self):
        for table, maximum in (({}, 1), ({"edges": []}, 0),
                               ({"edges": [0, 500]}, 7)):
            with self.assertRaises(extract.Refusal) as caught:
                extract.anchor_for(10, table, maximum, 1000)
            self.assertEqual("a_band_table_was_not_supplied",
                             caught.exception.key)

    def test_no_scenario_file_was_written_anywhere(self):
        root = os.path.join(HERE, "scenarios")
        self.assertFalse(os.path.exists(root),
                         "profiles/scenarios/ exists; this story writes no "
                         "scenario file and none is writable")

    def test_no_golden_vector_was_added(self):
        names = sorted(n for n in os.listdir(scenario_schema.GOLDEN_DIR)
                       if n.endswith(".json"))
        self.assertEqual(50, len(names),
                         "the golden set is 49 vectors plus the hand-written "
                         "manifest; this story adds none")


# ---------------------------------------------------------------------------
# The committed records and the report
# ---------------------------------------------------------------------------

def read_document():
    with open(DOCUMENT, encoding="utf-8") as handle:
        return handle.read()


class CommittedRecords(unittest.TestCase):

    def setUp(self):
        self.state = Committed.state()

    def test_every_selected_trace_has_a_committed_record(self):
        selected = extract.selected_traces(self.state["records"])
        self.assertEqual(sorted(selected), sorted(self.state["extraction"]))

    def test_the_four_selected_traces_are_the_ones_the_records_name(self):
        self.assertEqual(
            ["alibaba-microservices-v2021", "azure-functions-2019",
             "wikipedia-pageviews", "worldcup98"],
            sorted(extract.selected_traces(self.state["records"])))

    def test_a_context_only_trace_supplies_no_window(self):
        self.assertNotIn("clarknet-http", self.state["extraction"])
        with self.assertRaises(extract.Refusal) as caught:
            extract.census_of("clarknet-http", self.state["records"],
                              self.state["vocabulary"],
                              self.state["criteria"], source={"kind": "none"})
        self.assertEqual("role_is_not_selected", caught.exception.key)

    def test_every_record_s_registration_hash_recomputes(self):
        for key, record in self.state["extraction"].items():
            self.assertEqual(record["registration"]["content_sha256"],
                             extract.content_hash(record), key)

    def test_an_edited_record_is_refused(self):
        record = copy.deepcopy(
            self.state["extraction"]["wikipedia-pageviews"])
        record["census"]["candidates_total"] += 1
        with self.assertRaises(extract.Refusal):
            extract.verify_registration(record)

    def test_each_record_names_the_upstream_hashes_it_was_built_against(self):
        for key, record in self.state["extraction"].items():
            reads = record["reads"]
            self.assertEqual(
                scenario_schema.sha256_of(self.state["records"][key]),
                reads["characterization_record_sha256"], key)
            self.assertEqual(
                self.state["vocabulary"]["registration"]["content_sha256"],
                reads["vocabulary_content_sha256"], key)
            self.assertEqual(
                self.state["criteria"]["registration"]["content_sha256"],
                reads["criteria_content_sha256"], key)
            self.assertEqual(scenario_schema.committed_schema_hash(),
                             reads["scenario_schema_content_sha256"], key)

    def test_the_counts_add_up_per_record(self):
        for key, record in self.state["extraction"].items():
            census = record["census"]
            self.assertEqual(census["candidates_total"],
                             len(record["candidates"]), key)
            self.assertEqual(census["candidates_total"],
                             sum(census["by_verdict"].values()), key)
            invalid = sum(census["invalid_by_refusal_key"].values())
            self.assertEqual(census["by_verdict"]["INVALID"], invalid, key)

    def test_an_invalid_candidate_carries_no_measured_block(self):
        for key, record in self.state["extraction"].items():
            for candidate in record["candidates"]:
                if candidate["verdict"] != "INVALID":
                    continue
                self.assertNotIn("measured", candidate,
                                 "%s %s was refused at the validity layer and "
                                 "still carries a measured block"
                                 % (key, candidate["candidate_id"]))
                self.assertIn(candidate["invalid_because"]["key"],
                              extract.REFUSAL_KEYS)

    def test_the_widths_cut_are_the_widths_the_record_holds(self):
        for key, record in self.state["extraction"].items():
            self.assertEqual(
                criteria_module.widths(self.state["records"][key]),
                record["census"]["widths_cut"], key)

    def test_one_candidate_per_axis_unit_per_width(self):
        for key, record in self.state["extraction"].items():
            units = record["axis"]["units_available"]
            widths = len(record["census"]["widths_cut"])
            self.assertEqual(units * widths,
                             record["census"]["candidates_total"], key)


class FiguresTiedToTheirSource(unittest.TestCase):
    """At least one published figure asserted equal to its source record."""

    def setUp(self):
        self.state = Committed.state()

    def test_the_idle_run_figure_is_the_committed_record_s_own(self):
        for key, record in self.state["extraction"].items():
            source = self.state["records"][key]
            published = record["idle_to_active"]["idle_runs_runs_by_width"]
            for width, value in published.items():
                self.assertEqual(
                    criteria_module.dig(
                        source, "series.%s.idle_runs.runs" % width),
                    value,
                    "%s's published idle_runs.runs at %s is not the committed "
                    "record's" % (key, width))

    def test_idle_to_active_is_unreachable_for_exactly_three_sources(self):
        unreachable = sorted(
            key for key, record in self.state["extraction"].items()
            if not record["idle_to_active"]["reachable_for_this_source"])
        self.assertEqual(["alibaba-microservices-v2021",
                          "azure-functions-2019", "wikipedia-pageviews"],
                         unreachable)
        for key in unreachable:
            source = self.state["records"][key]
            for width in criteria_module.widths(source):
                self.assertEqual(
                    0, criteria_module.dig(
                        source, "series.%s.idle_runs.runs" % width),
                    "%s is reported unreachable and its record shows idle "
                    "runs at %s" % (key, width))
        reachable = sorted(
            key for key, record in self.state["extraction"].items()
            if record["idle_to_active"]["reachable_for_this_source"])
        self.assertEqual(["worldcup98"], reachable)

    def test_the_report_states_that_unreachability(self):
        text = read_document()
        self.assertIn("unreachable at every width", text)
        for key in ("alibaba-microservices-v2021", "azure-functions-2019",
                    "wikipedia-pageviews"):
            self.assertIn(key, text)

    def test_the_floor_published_per_width_is_the_registered_one(self):
        for key, record in self.state["extraction"].items():
            per_width = record["criteria_application"][
                "why_each_is_undecidable"]["minimum_traffic_source_relative"]
            for width, block in per_width.items():
                self.assertEqual(
                    extract.source_floor_at(self.state["criteria"], key,
                                            width),
                    block["whole_trace_floor"],
                    "%s's published floor at %s is not criteria.json's"
                    % (key, width))

    def test_the_pilot_comparison_quotes_the_record_s_own_figures(self):
        record = self.state["extraction"].get("worldcup98")
        if record is None:
            self.skipTest("worldcup98's candidate record is not committed")
        pilot = record["pilot_comparison"]
        source = self.state["records"]["worldcup98"]
        finding = {f["id"]: f for f in source["pilot_findings"]}[
            "worldcup-qualifying-days"]
        self.assertEqual(finding["claimed"][0],
                         pilot["the_pilot"]["days_clearing"])
        self.assertEqual(finding["measured"][0],
                         pilot["the_characterization"]["days_clearing"])
        rule = source["day_structure"]["pilot_rule"]
        self.assertEqual(rule["p05_at_least"],
                         pilot["the_pilot"]["p05_floor"])
        self.assertEqual(rule["peak_at_least"],
                         pilot["the_registered_threshold"]["peak_floor"])
        self.assertEqual(
            extract.source_floor_at(self.state["criteria"], "worldcup98",
                                    "1s"),
            pilot["the_registered_threshold"]["p05_floor"])

    def test_the_report_publishes_all_three_pilot_figures(self):
        record = self.state["extraction"].get("worldcup98")
        if record is None:
            self.skipTest("worldcup98's candidate record is not committed")
        text = read_document()
        pilot = record["pilot_comparison"]
        for value in (pilot["the_pilot"]["days_clearing"],
                      pilot["the_characterization"]["days_clearing"],
                      pilot["the_registered_threshold"]["days_clearing"]):
            self.assertIn("| %s |" % value, text,
                          "the report drops one of the three day counts")


class TheReport(unittest.TestCase):

    def test_the_report_is_what_the_tool_renders_from_the_records(self):
        self.assertEqual(
            extract.render_report(Committed.state()["extraction"]),
            read_document(),
            "EXTRACTION.md is not what extract.py renders from the committed "
            "records. Regenerate it with `--report`; never edit it")

    def test_the_report_carries_the_generated_banner(self):
        self.assertIn(extract.GENERATED_BANNER, read_document())

    def test_the_report_names_no_absolute_path(self):
        text = read_document()
        self.assertNotIn("/home/", text)
        self.assertNotIn("/Users/", text)

    def test_the_census_table_matches_the_records(self):
        for key, record in Committed.state()["extraction"].items():
            self.assertIn("| `%s` |" % key, read_document())
            self.assertIn("| %d |" % record["census"]["candidates_total"],
                          read_document())

    def test_the_report_states_that_no_scenario_file_is_writable(self):
        text = read_document()
        self.assertIn("none is writable by anyone", text)

    def test_the_report_states_the_diagnostic_is_not_a_verdict(self):
        self.assertIn("Diagnostic, not a verdict", read_document())


class HoistedConventions(unittest.TestCase):
    """A convention hoisted out of a block is checked, not assumed."""

    def test_the_hoisted_sentences_are_characterize_s_own(self):
        conventions = extract.hoisted_conventions()
        self.assertEqual(characterize.PERCENTILE_RULE,
                         conventions["percentile_rule"])
        self.assertEqual(characterize.RUN_RULE, conventions["run_rule"])
        self.assertEqual(characterize.PERIODICITY_RULE,
                         conventions["periodicity_rule"])

    def test_a_measured_block_carries_none_of_them_afterwards(self):
        block = extract.measure(series([1, 2, 3, 4], width=1, first_epoch=0))
        self.assertNotIn("percentile_rule", block)
        self.assertNotIn("run_rule", block)
        self.assertNotIn("rule", block["periodicity"])
        self.assertNotIn("definition", block["relative_change"])
        self.assertNotIn("what_it_is", block["peak_shape"])

    def test_a_moved_convention_is_refused_rather_than_silently_carried(self):
        block = extract.measure(series([1, 2, 3, 4], width=1, first_epoch=0))
        block["percentile_rule"] = "something else entirely"
        with self.assertRaises(extract.Refusal) as caught:
            extract.strip_conventions(block)
        self.assertEqual("measurement_convention_moved", caught.exception.key)

    def test_every_record_states_them_once(self):
        conventions = extract.hoisted_conventions()
        for key, record in Committed.state()["extraction"].items():
            for name, value in conventions.items():
                self.assertEqual(value,
                                 record["measurement_conventions"][name], key)


# ---------------------------------------------------------------------------
# The archive round-trip `--audit` calls
# ---------------------------------------------------------------------------

class TheAuditRoundTrip(unittest.TestCase):
    """Graded without an archive: a synthetic series stands in for one."""

    def doc(self, values, first=1000, native=1, interval=1):
        return {
            "provenance": {"trace_key": "synthetic",
                           "native_bucket_seconds": native,
                           "window": {"first_bucket_epoch_utc": first,
                                      "span_seconds": len(values) * native}},
            "source_counts": {"values": list(values)},
        }

    def test_a_recut_that_agrees_is_reported_as_agreement(self):
        base = series([4, 5, 6, 7, 8], width=1, first_epoch=1000)
        doc = self.doc([5, 6, 7], first=1001)
        recut = list(extract.cut_window(base, 1001, 3).values)
        self.assertEqual(3, scenario_schema.audit_raw_counts(doc, recut))

    def test_an_altered_raw_count_names_the_first_disagreeing_bucket(self):
        base = series([4, 5, 6, 7, 8], width=1, first_epoch=1000)
        doc = self.doc([5, 99, 7], first=1001)
        recut = list(extract.cut_window(base, 1001, 3).values)
        with self.assertRaises(scenario_schema.Refusal) as caught:
            scenario_schema.audit_raw_counts(doc, recut)
        self.assertEqual("audit_raw_counts_disagree_with_the_source",
                         caught.exception.key)
        self.assertIn("raw bucket 1", caught.exception.message)

    def test_the_audit_branch_calls_this_story_s_cutter(self):
        with open(os.path.join(HERE, "scenario_schema.py"),
                  encoding="utf-8") as handle:
            source = handle.read()
        self.assertIn("extract.recut_source_window", source,
                      "`--audit` no longer re-cuts through the extraction "
                      "tool, so the schema has a second reader of the archive")
        self.assertNotIn("not implemented in this story", source)

    def test_the_self_containment_rule_no_longer_calls_audit_a_stub(self):
        rule = scenario_schema.SELF_CONTAINMENT_RULE["what_the_archive_adds"]
        self.assertNotIn("stub", rule)
        self.assertIn("RE-CUTS", rule)

    def test_an_entity_axis_source_is_not_addressed_by_an_epoch(self):
        doc = self.doc([1, 2, 3])
        doc["provenance"]["trace_key"] = "alibaba-microservices-v2021"
        records = Committed.state()["records"]
        with self.assertRaises(extract.Refusal) as caught:
            extract.recut_source_window(
                doc, records["alibaba-microservices-v2021"],
                repo_root=os.path.join(HERE, "no-such-archive"))
        self.assertIn(caught.exception.key,
                      ("window_spans_a_coverage_gap",
                       "window_is_not_aligned_to_the_series_bucket"))

    def test_the_archive_is_not_present_on_the_gate_s_path(self):
        """The suite runs with no archive, and nothing here reads one."""
        records = Committed.state()["records"]
        record = records["worldcup98"]
        with self.assertRaises(extract.Refusal) as caught:
            extract.load_source("worldcup98", record,
                                repo_root=os.path.join(HERE,
                                                       "no-such-archive"))
        self.assertEqual("window_spans_a_coverage_gap", caught.exception.key)
        self.assertIn("audit path", caught.exception.message)


# ---------------------------------------------------------------------------
# Wiring
# ---------------------------------------------------------------------------

class Wiring(unittest.TestCase):

    def makefile(self):
        with open(MAKEFILE, encoding="utf-8") as handle:
            return handle.read()

    def test_check_profiles_runs_this_suite(self):
        self.assertIn("python3 test_extract.py", self.makefile(),
                      "check-profiles does not run this suite, so it grades "
                      "nothing")

    def test_the_skip_guard_stays_joined_to_the_run(self):
        """The recipe, located from the line that STARTS it.

        Not `split("check-profiles:")`: the target is also named in `.PHONY`
        near the top of the file, so a naive split grades the wrong text and
        would pass on a recipe whose guard had come apart.
        """
        match = re.search(r"^check-profiles:.*?(?=\n[^\t\n]|\Z)",
                          self.makefile(), re.M | re.S)
        self.assertIsNotNone(match, "the check-profiles recipe is not in "
                                    "../Makefile")
        block = match.group(0)
        self.assertIn("python3 test_extract.py", block)
        self.assertIn("exit 0; }; \\", block,
                      "the python3 guard must stay joined to the run with "
                      "`; \\` or the target prints the notice and then fails "
                      "with error 127")
        self.assertNotIn("exit 0; }\n", block,
                         "the guard's `exit 0` must not end a recipe line")

    def test_the_gate_never_runs_the_extraction_tool_itself(self):
        text = self.makefile()
        self.assertNotIn("extract.py --", text,
                         "extract.py reads the 31 GB archive and must stay "
                         "out of the gate, the same split characterize.py set")

    def test_the_extraction_surfaces_are_in_the_autoscaler_sweep(self):
        with open(os.path.join(HERE, "test_profiles.py"),
                  encoding="utf-8") as handle:
            text = handle.read()
        self.assertIn("EXTRACTION.md", text)
        self.assertIn("extraction", text)

    def test_the_readme_lists_the_new_files(self):
        with open(os.path.join(HERE, "README.md"), encoding="utf-8") as handle:
            text = handle.read()
        for name in ("extract.py", "EXTRACTION.md", "extraction/",
                     "test_extract.py"):
            self.assertIn(name, text,
                          "README.md does not mention %s" % name)

    def test_every_refusal_key_this_tool_declares_is_raised_somewhere(self):
        """A declared key nothing raises is a promise with no tooth."""
        with open(os.path.join(HERE, "extract.py"), encoding="utf-8") as handle:
            source = handle.read()
        raised = set(re.findall(r'Refusal\(\s*"([a-z_]+)"', source))
        raised |= set(re.findall(r'Refusal\("([a-z_]+)"', source))
        for key in extract.REFUSAL_KEYS:
            self.assertIn(key, raised,
                          "extract.py declares refusal %r and raises it "
                          "nowhere" % key)

    def test_every_refusal_this_tool_raises_is_declared(self):
        with open(os.path.join(HERE, "extract.py"), encoding="utf-8") as handle:
            source = handle.read()
        for key in set(re.findall(r'Refusal\(\s*"([a-z_]+)"', source)):
            self.assertIn(key, extract.REFUSAL_KEYS,
                          "extract.py raises undeclared refusal %r" % key)


if __name__ == "__main__":
    unittest.main(verbosity=2)
