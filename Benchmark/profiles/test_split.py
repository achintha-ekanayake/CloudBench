#!/usr/bin/env python3
"""test_split.py -- the split half of `check-profiles` (Story 9.8).

What this suite grades, and why each case is shaped the way it is:

*   every refusal key the tool declares, BY KEY, with a module-level teardown
    asserting each one was actually raised by some case -- a declared key
    nothing raises is a key that grades nothing;

*   that the guard band is ENFORCED ELSEWHERE and merely called here. The
    proof is a stand-in `check_axis_pair` whose verdict differs from the real
    one: if the band were restated in `split.py`, the stand-in would make no
    difference and the case fails. An assertion that the refusal fires cannot
    tell a call from a copy;

*   the first admissible separation, PINNED. `check_axis_pair` refuses when
    `separation <= bands`, so with two guard bands the first admissible pair
    is `i` and `i+3`. Days 10360 and 10362 are two apart and are refused --
    the committed vectors are themselves that pair, so the case reads it out
    of real files rather than a fixture;

*   that the barred-unit list is READ from the committed fit records rather
    than re-derived, proved by a case where the records and a re-derivation
    disagree: the suite asserts the RECORDS' answer comes back. Two calls
    agreeing would prove nothing here;

*   the statistic-disjointness rule in all THREE directions -- enforced,
    refused, and undecidable -- because the committed vectors' unit indices
    and the barred list are not in the same numbering, so a bare membership
    test could never fire and a suite that only checked "a barred unit is
    refused" would pass against a rule that never runs;

*   the near-duplicate rule as two separate things: an exact duplicate
    refused with no threshold consulted, and a merely similar pair reported
    UNDECIDABLE. Both halves matter -- a rule that refused only exact
    duplicates while claiming to catch near ones would pass a weaker suite;

*   that a provisional threshold without its declared RELATIONSHIP is refused
    as unfinished, in all three ways it can be incomplete, because Decision B
    turns on the relationship being present rather than merely on a source
    being named;

*   that a similarity threshold cannot be typed in: a bare number injected
    under a non-exempt key fails the artifact's own check, and the case
    asserts the check PASSES on the committed artifact first, so it is not
    vacuously failing everything;

*   the freeze's provisional refusal read out of the THREE REAL accepted
    vectors, not a fixture, since "no set is freezable today" is the story's
    published result and must rest on committed files;

*   published-output completeness: the relationship, the CAP-6-incomplete
    statement and the numbering mismatch are read out of the committed
    artifact AND the rendered document, because a value a decision requires
    the artifact to report must be IN the artifact.

The accepted vectors are reached by globbing `golden/accept-*.json`. The
hand-written golden manifest is not named in this file at all -- not even in a
comment -- because another suite holds every file under `Benchmark/` that
mentions it by name to a closed allow-list, and a mention in prose counts.
"""

import contextlib
import copy
import glob
import hashlib
import io
import json
import os
import re
import sys
import tempfile
import unittest
from unittest import mock

HERE = os.path.dirname(os.path.abspath(__file__))
BENCHMARK = os.path.dirname(HERE)
GOLDEN = os.path.join(HERE, "golden")
FITS = os.path.join(HERE, "fits")
sys.path.insert(0, HERE)

import criteria as criteria_module                # noqa: E402
import extract                                    # noqa: E402
import generate                                   # noqa: E402
import scenario_schema as ss                      # noqa: E402
import split                                      # noqa: E402

LOOKUP_GAP = "accept-worldcup98-day10360-lookup-gap.json"
ON_THE_EDGE = "accept-worldcup98-day10362-on-the-edge.json"
CLARKNET = "accept-clarknet-day9375-floor-rounding.json"

RAISED = set()
EXECUTED = set()


def read(path):
    with open(path, encoding="utf-8") as handle:
        return handle.read()


def golden(name):
    with open(os.path.join(GOLDEN, name), encoding="utf-8") as handle:
        return json.load(handle)


def accepted_vectors():
    """The accepted vectors, by glob rather than out of the manifest."""
    return sorted(os.path.basename(p)
                  for p in glob.glob(os.path.join(GOLDEN, "accept-*.json")))


def vocabulary():
    return ss.load_vocabulary()


def fit_records():
    return split.load_fit_records(FITS)


def at_unit(doc, unit, scenario_id=None):
    """A copy of a scenario moved to another axis unit."""
    moved = copy.deepcopy(doc)
    moved["provenance"]["split_axis"]["unit_index"] = unit
    if scenario_id is not None:
        moved["scenario_id"] = scenario_id
    return moved


def run_cli(argv):
    with contextlib.redirect_stderr(io.StringIO()), \
            contextlib.redirect_stdout(io.StringIO()):
        return split.main(argv)


def cli_output(argv):
    """`main`'s exit code with both streams, for the commands that report."""
    out, err = io.StringIO(), io.StringIO()
    with contextlib.redirect_stderr(err), contextlib.redirect_stdout(out):
        code = split.main(argv)
    return code, out.getvalue(), err.getvalue()


def corpus_of(root, placement):
    """Write accepted vectors into a three-set corpus on disk."""
    for set_name in split.SET_NAMES:
        os.makedirs(os.path.join(root, set_name), exist_ok=True)
    for set_name, names in placement.items():
        for name in names:
            path = os.path.join(root, set_name, name + ".json")
            with open(path, "w", encoding="utf-8") as handle:
                json.dump(golden(name), handle)
    return root


class Case(unittest.TestCase):
    """Records that the case was ATTEMPTED, so a narrowed run is detectable.

    Recorded in `run` rather than `setUp`: a test skipped by decorator never
    reaches `setUp`, so counting there would let one future `skipUnless`
    quietly drop the module below its declared total and disable the
    refusal-key coverage check on a full run.
    """

    def run(self, result=None):
        EXECUTED.add(self.id())
        return super().run(result)


def tearDownModule():
    """Every declared refusal key must have been raised by some case.

    A module-level teardown rather than a test, because a test would depend on
    the order unittest happens to run the classes in. It asserts only when the
    module ran WHOLE, so a narrowed run stays silent instead of forcing the
    check to be weakened to suit both.
    """
    declared_here = unittest.defaultTestLoader.loadTestsFromModule(
        sys.modules[__name__]).countTestCases()
    if len(EXECUTED) < declared_here:
        return
    declared = set(split.REFUSAL_KEYS)
    if declared != RAISED:
        raise AssertionError(
            "declared but never raised: %s; raised but not declared: %s"
            % (sorted(declared - RAISED), sorted(RAISED - declared)))


def refuses(case, call, key):
    """Run `call`, assert it refused with `key`, and record the key."""
    with case.assertRaises(split.Refusal) as caught:
        call()
    case.assertEqual(key, caught.exception.key,
                     "refused %r, expected %r: %s"
                     % (caught.exception.key, key, caught.exception.message))
    RAISED.add(key)
    return caught.exception


# ---------------------------------------------------------------------------


class Registration(Case):
    """One artifact, one hash, and a document generated from it."""

    def test_the_committed_hash_recomputes(self):
        registered = json.loads(read(split.ARTIFACT))
        stated, recomputed, ok = split.verify_registration(registered)
        self.assertTrue(ok, "stated %s, recomputed %s" % (stated, recomputed))

    def test_the_document_equals_what_the_tool_renders(self):
        registered = json.loads(read(split.ARTIFACT))
        self.assertEqual(read(split.DOCUMENT), split.render(registered),
                         "SPLIT.md is not what split.py renders from "
                         "split.json; re-run the tool rather than editing it")

    def test_the_artifact_equals_what_the_tool_builds(self):
        rebuilt = split.register(split.build(vocabulary(), fit_records()))
        self.assertEqual(json.loads(read(split.ARTIFACT)), rebuilt,
                         "split.json is not what the tool builds from the "
                         "committed vocabulary and fit records")

    def test_a_falsified_hash_is_refused(self):
        registered = json.loads(read(split.ARTIFACT))
        registered["registration"]["content_sha256"] = "0" * 64
        _, _, ok = split.verify_registration(registered)
        self.assertFalse(ok, "a falsified content hash was accepted")

    def test_an_artifact_with_no_registration_block_is_refused(self):
        refuses(self, lambda: split.verify_registration({"schema_version": 1}),
                "edited_after_registration")

    def test_an_artifact_with_no_stated_hash_is_refused(self):
        refuses(self,
                lambda: split.verify_registration({"registration": {}}),
                "edited_after_registration")

    def test_the_check_flag_passes_against_the_committed_pair(self):
        self.assertEqual(0, run_cli(["--check"]))


class DeclaredPathsResolve(Case):
    """Every path the tool declares, asserted to resolve upstream.

    This project's pitfall list records two stories that shipped a declared
    path resolving in no committed record, because each tool refused UNKNOWN
    paths while nothing asserted the DECLARED ones were known.
    """

    def test_every_axis_field_resolves_in_the_registered_vocabulary(self):
        voc = vocabulary()
        self.assertIn("split_axis", voc)
        axis_block = voc["split_axis"]
        for field in ("per_trace", "guard_band", "entity_axis_limitation",
                      "minimum_guard_bands_for_a_temporal_axis"):
            self.assertIn(field, axis_block,
                          "split.py declares split_axis.%s and the committed "
                          "vocabulary does not carry it" % field)
        for row in axis_block["per_trace"]:
            self.assertIn("trace_key", row)
            self.assertIn("axis", row)

    def test_the_barred_field_resolves_in_every_committed_fit_record(self):
        records = fit_records()
        self.assertTrue(records, "no committed fit record was found")
        for name, record in sorted(records.items()):
            self.assertIn("barred_from_the_held_out_set", record,
                          "fit record %r carries no barred list" % name)

    def test_the_occupancy_fields_resolve_in_every_accepted_vector(self):
        for name in accepted_vectors():
            doc = golden(name)
            block = doc.get("band_occupancy")
            self.assertIsNotNone(block, name)
            self.assertIn("buckets_by_required_replicas", block, name)
            self.assertIn("total_buckets", block, name)
            # And the metric actually forms from them.
            self.assertGreater(len(split.occupancy_distribution(doc)), 0, name)

    def test_the_set_directories_come_from_the_schema(self):
        self.assertEqual(tuple(ss.NAMING_CONVENTION["set_directories"]),
                         split.SET_NAMES,
                         "split.py's set names have drifted from the schema's")

    def test_the_state_precedence_comes_from_criteria(self):
        registered = json.loads(read(split.ARTIFACT))
        self.assertEqual(list(criteria_module.STATE_PRECEDENCE),
                         registered["states"]["precedence"],
                         "the artifact's precedence is not criteria.py's")

    def test_a_scenario_with_no_split_axis_is_refused(self):
        doc = golden(LOOKUP_GAP)
        doc["provenance"].pop("split_axis")
        refuses(self, lambda: split.scenario_axis(doc),
                "a_scenario_carries_no_split_axis")

    def test_a_scenario_with_no_band_occupancy_is_refused(self):
        """All three ways the block can be unusable, not just the denominator.

        The first version of this case set `total_buckets = 0` only, and an
        empty counts block then returned `{}` silently -- a scenario with no
        occupancy at all measured 0.5 against a real vector and was reported
        UNDECIDABLE rather than refused.
        """
        with self.subTest(how="total_buckets is zero"):
            doc = golden(LOOKUP_GAP)
            doc["band_occupancy"]["total_buckets"] = 0
            refuses(self, lambda: split.occupancy_distribution(doc),
                    "a_scenario_carries_no_band_occupancy")
        with self.subTest(how="the counts block is empty"):
            doc = golden(LOOKUP_GAP)
            doc["band_occupancy"]["buckets_by_required_replicas"] = {}
            refuses(self, lambda: split.occupancy_distribution(doc),
                    "a_scenario_carries_no_band_occupancy")
        with self.subTest(how="the counts do not sum to the total"):
            doc = golden(LOOKUP_GAP)
            doc["band_occupancy"]["buckets_by_required_replicas"] = {"1": 99}
            refuses(self, lambda: split.occupancy_distribution(doc),
                    "a_scenario_carries_no_band_occupancy")

    def test_a_count_must_be_a_cardinality(self):
        """A negative count can sum to the right total and break the bound.

        `{"1": -5, "2": 15}` over 10 buckets measured 1.5 against a real
        vector -- a number the declaration says cannot occur -- and the
        counts-sum check alone passed it.
        """
        for how, counts, total in (
                ("a negative count", {"1": -5, "2": 15}, 10),
                ("a fractional count", {"1": 2.5, "2": 7.5}, 10),
                ("a boolean denominator", {"1": True}, True)):
            with self.subTest(how=how):
                doc = golden(LOOKUP_GAP)
                doc["band_occupancy"] = {
                    "buckets_by_required_replicas": counts,
                    "total_buckets": total}
                refuses(self, lambda: split.occupancy_distribution(doc),
                        "a_scenario_carries_no_band_occupancy")

    def test_a_negative_count_cannot_reach_the_metric(self):
        """The bound, proved against the pair that broke it."""
        left, right = golden(LOOKUP_GAP), golden(CLARKNET)
        left["band_occupancy"] = {
            "buckets_by_required_replicas": {"1": -5, "2": 15},
            "total_buckets": 10}
        right["band_occupancy"] = {
            "buckets_by_required_replicas": {"9": 10}, "total_buckets": 10}
        refuses(self, lambda: split.band_occupancy_distance(left, right),
                "a_scenario_carries_no_band_occupancy")

    def test_the_declared_bound_cannot_be_exceeded(self):
        """The published `[0, 1]` claim, enforced rather than asserted.

        Before the counts-sum check, two scenarios whose counts summed to 3x
        their stated total measured 3.0 -- a number the declaration says
        cannot occur.
        """
        left = golden(LOOKUP_GAP)
        right = copy.deepcopy(left)
        right["scenario_id"] = "inflated"
        for doc, band in ((left, "1"), (right, "9")):
            doc["band_occupancy"]["buckets_by_required_replicas"] = {band: 36}
            doc["band_occupancy"]["total_buckets"] = 12
        refuses(self, lambda: split.band_occupancy_distance(left, right),
                "a_scenario_carries_no_band_occupancy")

    def test_absence_of_a_demand_series_is_not_a_duplicate(self):
        """The one refusal that must rest on positive evidence."""
        bare_left = {"scenario_id": "x",
                     "band_occupancy": golden(LOOKUP_GAP)["band_occupancy"]}
        bare_right = {"scenario_id": "y",
                      "band_occupancy": golden(CLARKNET)["band_occupancy"]}
        self.assertFalse(split.is_exact_duplicate(bare_left, bare_right),
                         "two documents carrying no demand block were called "
                         "an identical demand series")
        self.assertEqual("UNDECIDABLE",
                         split.near_duplicate_result(bare_left,
                                                     bare_right)["state"])

    def test_two_empty_series_are_not_an_identical_series(self):
        """`[] == []` is the same absence of evidence as `None == None`."""
        left, right = golden(LOOKUP_GAP), golden(CLARKNET)
        for doc in (left, right):
            doc["demand"] = {"values": [], "scale": 1000}
        self.assertFalse(split.is_exact_duplicate(left, right))

    def test_equal_values_at_unequal_scales_are_not_duplicates(self):
        """`scale` is load-bearing, and no case varied it.

        The series is fixed-point: 1900 at scale 1000 is 1.900 capacity units
        and at scale 100 it is 19.00. Dropping the scale term from the
        comparison left all nine suites green while two genuinely different
        windows would be refused as identical.
        """
        left = golden(LOOKUP_GAP)
        right = copy.deepcopy(left)
        right["scenario_id"] = "same-values-other-scale"
        right["demand"]["scale"] = left["demand"]["scale"] // 2
        self.assertEqual(left["demand"]["values"],
                         right["demand"]["values"],
                         "this case no longer varies scale alone")
        self.assertFalse(split.is_exact_duplicate(left, right))
        self.assertEqual("UNDECIDABLE",
                         split.near_duplicate_result(left, right)["state"])

    def test_an_imported_refusal_cannot_escape_under_a_foreign_key(self):
        """Every refusal out of this module is one it declares.

        `extract.axis_row` raises its own exception type, and before the
        wrapper an unregistered trace key escaped `check_pair` as an
        `extract.Refusal` the suite's key contract could not see.
        """
        doc = golden(LOOKUP_GAP)
        doc["provenance"]["trace_key"] = "not-a-registered-trace"
        other = copy.deepcopy(doc)
        other["scenario_id"] = "other"
        caught = refuses(self,
                         lambda: split.check_pair(vocabulary(), doc, other),
                         "an_imported_check_refused")
        self.assertIn("characterization", caught.message,
                      "the original key is not quoted in the message")

    def test_a_scenario_with_no_observation_interval_is_refused(self):
        doc = golden(LOOKUP_GAP)
        doc.pop("observation_interval_seconds")
        refuses(self,
                lambda: split.assign({"tuning": [doc]}, vocabulary(),
                                      fit_records()),
                "a_scenario_carries_no_observation_interval")


class AxisPairs(Case):
    """Temporal and event-structure disjointness, admitted and refused."""

    def test_the_committed_vectors_are_themselves_a_guard_band_violation(self):
        """Read out of real files: 10360 and 10362 are two apart."""
        voc = vocabulary()
        left, right = golden(LOOKUP_GAP), golden(ON_THE_EDGE)
        self.assertEqual(
            2, abs(left["provenance"]["split_axis"]["unit_index"]
                   - right["provenance"]["split_axis"]["unit_index"]),
            "the two worldcup vectors are no longer two units apart, so this "
            "case no longer pins the boundary it was written for")
        refuses(self, lambda: split.check_pair(voc, left, right),
                "guard_band_violated")

    def test_the_first_admissible_separation_is_pinned(self):
        voc = vocabulary()
        bands = extract.minimum_guard_bands(voc)
        base = golden(LOOKUP_GAP)
        for separation in range(1, bands + 1):
            with self.subTest(separation=separation):
                other = at_unit(base, 10360 + separation, "other")
                refuses(self, lambda: split.check_pair(voc, base, other),
                        "guard_band_violated")
        admitted = split.check_pair(voc, base,
                                    at_unit(base, 10360 + bands + 1, "far"))
        self.assertTrue(admitted["admitted"])
        self.assertEqual(bands + 1, admitted["separation_in_axis_units"],
                         "the first admissible separation is not bands + 1")

    def test_two_scenarios_in_one_axis_unit_are_refused(self):
        voc = vocabulary()
        base = golden(LOOKUP_GAP)
        refuses(self,
                lambda: split.check_pair(voc, base, at_unit(base, 10360, "b")),
                "windows_share_an_axis_unit")

    def test_two_sources_are_not_a_pair_at_all(self):
        self.assertIsNone(
            split.check_pair(vocabulary(), golden(LOOKUP_GAP),
                             golden(CLARKNET)),
            "two scenarios of different sources were treated as an axis pair")

    def test_the_band_is_called_not_restated(self):
        """A stand-in whose verdict differs must change split's answer.

        If `split.py` restated the guard band, the stand-in would make no
        difference and this case would fail -- which is the point. Asserting
        only that the refusal fires cannot tell a call from a copy.
        """
        voc = vocabulary()
        left, right = golden(LOOKUP_GAP), golden(ON_THE_EDGE)
        sentinel = {"admitted": True, "axis_form": "day",
                    "units": [10360, 10362], "stand_in": True}
        with mock.patch.object(extract, "check_axis_pair",
                               return_value=sentinel) as stub:
            got = split.check_pair(voc, left, right)
        self.assertTrue(stub.called,
                        "split.check_pair never called extract.check_axis_pair")
        self.assertEqual(sentinel, got,
                         "split.check_pair did not return the stand-in's "
                         "verdict, so it is not delegating the band check")


class StatisticDisjointness(Case):
    """Story 9.7's carried rules, enforced from the committed list."""

    def test_the_barred_list_is_read_from_the_records_not_rederived(self):
        """The records and a re-derivation disagree; the records must win."""
        records = {"fake": {"barred_from_the_held_out_set": [1, 2, 3]}}
        self.assertEqual([1, 2, 3], split.barred_units_from_fits(records))
        self.assertNotEqual(
            sorted(generate.barred_units()),
            split.barred_units_from_fits(records),
            "the fixture no longer disagrees with the re-derivation, so this "
            "case no longer proves which source was read")

    def test_the_committed_records_agree_with_the_declaration(self):
        self.assertEqual(sorted(generate.barred_units()),
                         split.barred_units_from_fits(fit_records()),
                         "the committed fit records and generate.py's "
                         "declaration disagree about the barred units")

    def test_a_broken_fits_directory_is_not_reported_as_a_leak(self):
        """Three corpus-integrity failures, under their own key.

        All three used to raise `held_out_unit_supplied_fitting_data`, whose
        only published meaning is a scenario sitting on a barred unit -- so
        the matrix could not tell a leak from an unreadable fits directory.
        """
        for how, records in (
                ("no records at all", {}),
                ("a record with no barred list", {"a": {}}),
                ("records that disagree",
                 {"a": {"barred_from_the_held_out_set": [1]},
                  "b": {"barred_from_the_held_out_set": [2]}})):
            with self.subTest(how=how):
                refuses(self, lambda: split.barred_units_from_fits(records),
                        "the_barred_list_cannot_be_read")

    def test_a_barred_unit_in_the_held_out_set_is_refused(self):
        voc = vocabulary()
        barred = split.barred_units_from_fits(fit_records())
        offered = at_unit(golden(LOOKUP_GAP), barred[0], "on-a-barred-unit")
        refuses(self,
                lambda: split.check_statistic_disjointness([offered], barred,
                                                           voc),
                "held_out_unit_supplied_fitting_data")

    def test_a_clear_unit_is_enforced_and_passes(self):
        voc = vocabulary()
        barred = split.barred_units_from_fits(fit_records())
        clear = max(barred) + 10
        self.assertNotIn(clear, barred)
        result = split.check_statistic_disjointness(
            [at_unit(golden(LOOKUP_GAP), clear, "clear")], barred, voc)
        self.assertEqual("ENFORCED", result["state"])
        self.assertEqual(1, result["scenarios_checked"])

    def test_an_empty_check_is_not_an_enforced_one(self):
        """The freeze's own principle, applied to this rule.

        An empty held-out set used to report plain ENFORCED, which says the
        rule bit when it had no subject.
        """
        voc = vocabulary()
        barred = split.barred_units_from_fits(fit_records())
        empty = split.check_statistic_disjointness([], barred, voc)
        self.assertEqual("ENFORCED_VACUOUSLY", empty["state"])
        self.assertEqual(0, empty["scenarios_checked"])

    def test_an_unchecked_trace_is_reported_not_passed_over(self):
        voc = vocabulary()
        barred = split.barred_units_from_fits(fit_records())
        result = split.check_statistic_disjointness([golden(CLARKNET)],
                                                     barred, voc)
        self.assertEqual("ENFORCED_VACUOUSLY", result["state"])
        self.assertIn("clarknet-http", result["traces_not_checked"],
                      "a scenario of another source was skipped silently")

    def test_the_committed_vectors_numbering_is_undecidable(self):
        """The rule must not report a pass it cannot have checked."""
        voc = vocabulary()
        barred = split.barred_units_from_fits(fit_records())
        refuses(self,
                lambda: split.check_statistic_disjointness(
                    [golden(LOOKUP_GAP)], barred, voc),
                "statistic_disjointness_is_undecidable_the_numberings_differ")

    def test_commensurability_is_derived_from_the_axis_row(self):
        voc = vocabulary()
        barred = split.barred_units_from_fits(fit_records())
        available = extract.axis_row(voc, "worldcup98")["units_available"]
        inside, _ = split.units_are_commensurable(voc, "worldcup98", barred,
                                                  available - 1)
        outside, why = split.units_are_commensurable(voc, "worldcup98", barred,
                                                     available + 1)
        self.assertIs(True, inside)
        self.assertIs(False, outside)
        self.assertIn(str(available), why,
                      "the explanation does not quote the declared unit "
                      "count it was derived from")

    def test_the_fitted_units_argument_has_no_default(self):
        """A default of `previous_units` silently disabled the rule.

        The units a fit READ are a committed fact; the units the tuning set
        currently holds are not the same thing, and defaulting one to the
        other made `removed` always empty for any caller that omitted it.
        """
        refuses(self,
                lambda: split.check_tuning_change(
                    previous_units=[6, 7, 8], proposed_units=[6],
                    held_out_allocated=False),
                "narrowing_invalidates_every_fitted_range")

    def test_widening_before_allocation_is_permitted(self):
        change = split.check_tuning_change([6, 7], [6, 7, 8], False,
                                           fitted_units=[6, 7])
        self.assertEqual([8], change["added"])

    def test_widening_after_allocation_is_refused(self):
        refuses(self,
                lambda: split.check_tuning_change([6, 7], [6, 7, 8], True,
                                                   fitted_units=[6, 7]),
                "tuning_widened_after_held_out_allocation")

    def test_an_unidentifiable_numbering_is_not_the_known_mismatch(self):
        """Two different undecidables must not share one key.

        `if same is not True` folded both together, so an unreadable axis row
        was reported as Story 9.14's registered provider-day/UTC question --
        hiding a broken input behind a known gap. Changing the branch to
        `is False` left all nine suites green, and an entity-axis source at
        unit 999 then reported a clean ENFORCED.
        """
        voc = vocabulary()
        entity_trace = "alibaba-microservices-v2021"
        row = extract.axis_row(voc, entity_trace)
        self.assertIsNone(row.get("units_available"),
                          "this trace now carries units_available, so the "
                          "case no longer reaches the branch it was written "
                          "for -- pick another row with none")
        verdict, _ = split.units_are_commensurable(voc, entity_trace, [6], 10)
        self.assertIsNone(verdict)
        doc = at_unit(golden(LOOKUP_GAP), 999, "entity-axis")
        doc["provenance"]["trace_key"] = entity_trace
        refuses(self,
                lambda: split.check_statistic_disjointness(
                    [doc], [6], voc, trace_key=entity_trace),
                "statistic_disjointness_numbering_cannot_be_identified")

    def test_an_empty_barred_list_cannot_police_anything(self):
        """An empty list would make the rule unfireable while passing."""
        voc = vocabulary()
        verdict, why = split.units_are_commensurable(voc, "worldcup98", [], 10)
        self.assertIsNone(verdict)
        self.assertIn("empty", why)

    def test_narrowing_is_refused_whenever_it_happens(self):
        for allocated in (False, True):
            with self.subTest(held_out_allocated=allocated):
                refuses(self,
                        lambda: split.check_tuning_change(
                            [6, 7, 8], [6, 7], allocated,
                            fitted_units=[6, 7, 8]),
                        "narrowing_invalidates_every_fitted_range")


class NearDuplicates(Case):
    """Exact refused with no threshold; near reported UNDECIDABLE."""

    def test_an_identical_series_is_refused_with_no_threshold(self):
        left = golden(LOOKUP_GAP)
        right = copy.deepcopy(left)
        right["scenario_id"] = "a-different-name-same-series"
        refuses(self, lambda: split.near_duplicate_result(left, right),
                "exact_duplicate_across_sets")

    def test_a_distinct_pair_is_undecidable_and_reports_its_distance(self):
        result = split.near_duplicate_result(golden(LOOKUP_GAP),
                                             golden(CLARKNET))
        self.assertEqual("UNDECIDABLE", result["state"])
        self.assertEqual(split.SIMILARITY_METRIC["name"], result["metric"])
        self.assertIsInstance(result["distance"], float)

    def test_the_metric_is_bounded_and_two_sided(self):
        left, right = golden(LOOKUP_GAP), golden(CLARKNET)
        self.assertEqual(0.0, split.band_occupancy_distance(left, left),
                         "identical occupancy is not distance zero")
        distance = split.band_occupancy_distance(left, right)
        self.assertGreater(distance, 0.0)
        self.assertLessEqual(distance, 1.0)

    def test_disjoint_occupancy_is_distance_one(self):
        left = golden(LOOKUP_GAP)
        right = copy.deepcopy(left)
        right["scenario_id"] = "disjoint"
        right["band_occupancy"]["buckets_by_required_replicas"] = {
            "97": right["band_occupancy"]["total_buckets"]}
        self.assertEqual(1.0, split.band_occupancy_distance(left, right),
                         "two occupancy distributions sharing no band are not "
                         "distance one, so the far end of the rule is not "
                         "where the declaration says it is")

    def test_a_threshold_with_no_relationship_is_refused(self):
        bad = dict(split.NEAR_DUPLICATE_THRESHOLD)
        bad.pop("relationship")
        refuses(self, lambda: split.check_relationship_is_declared(bad),
                "relationship_to_the_calibration_statistic_is_not_declared")

    def test_a_threshold_naming_no_record_is_refused(self):
        for field in ("awaits_record", "awaits_field", "awaits_statistic"):
            with self.subTest(field=field):
                bad = dict(split.NEAR_DUPLICATE_THRESHOLD)
                bad[field] = None
                refuses(self,
                        lambda: split.check_relationship_is_declared(bad),
                        "relationship_to_the_calibration_statistic_is_not_"
                        "declared")

    def test_a_provisional_threshold_carrying_a_value_is_refused(self):
        bad = dict(split.NEAR_DUPLICATE_THRESHOLD)
        bad["value"] = 0.1
        refuses(self, lambda: split.check_relationship_is_declared(bad),
                "relationship_to_the_calibration_statistic_is_not_declared")

    def test_the_committed_threshold_is_provisional_and_valueless(self):
        registered = json.loads(read(split.ARTIFACT))
        threshold = registered["near_duplicate_threshold"]
        self.assertEqual("provisional", threshold["state"])
        self.assertIsNone(threshold["value"])


class ResolvedThreshold(Case):
    """Resolving the threshold must be a DATA change, not a code change.

    With no resolved branch, a threshold that had acquired its value was
    still reported UNDECIDABLE "because it carries no value" -- a sentence
    contradicted by the value sitting beside it.
    """

    @staticmethod
    def resolved(value):
        threshold = dict(split.NEAR_DUPLICATE_THRESHOLD)
        threshold["state"] = "resolved"
        threshold["value"] = value
        return threshold

    def test_a_pair_beyond_the_threshold_is_admitted(self):
        row = split.near_duplicate_result(golden(LOOKUP_GAP), golden(CLARKNET),
                                          threshold=self.resolved(0.1))
        self.assertEqual("ADMITTED", row["state"])
        self.assertEqual(0.1, row["threshold"])
        self.assertGreater(row["distance"], 0.1)

    def test_a_pair_at_or_under_the_threshold_is_refused(self):
        caught = refuses(
            self,
            lambda: split.near_duplicate_result(
                golden(LOOKUP_GAP), golden(CLARKNET),
                threshold=self.resolved(0.9)),
            "near_duplicate_across_sets")
        self.assertIn("0.9", caught.message)

    def test_the_boundary_belongs_to_the_refusal_side(self):
        """Which alternative wins at exactly the threshold."""
        distance = split.band_occupancy_distance(golden(LOOKUP_GAP),
                                                  golden(CLARKNET))
        refuses(self,
                lambda: split.near_duplicate_result(
                    golden(LOOKUP_GAP), golden(CLARKNET),
                    threshold=self.resolved(distance)),
                "near_duplicate_across_sets")

    def test_a_resolved_threshold_with_no_value_is_refused(self):
        for value in (None, "0.1", True):
            with self.subTest(value=value):
                refuses(self,
                        lambda: split.near_duplicate_result(
                            golden(LOOKUP_GAP), golden(CLARKNET),
                            threshold=self.resolved(value)),
                        "relationship_to_the_calibration_statistic_is_not_"
                        "declared")

    def test_the_committed_threshold_still_takes_the_provisional_branch(self):
        """The resolved branch must not fire for the shipped declaration."""
        row = split.near_duplicate_result(golden(LOOKUP_GAP), golden(CLARKNET))
        self.assertEqual("UNDECIDABLE", row["state"])
        self.assertNotIn("threshold", row)


class NoInventedThreshold(Case):
    """A similarity threshold cannot be typed in while describing one."""

    def test_the_committed_artifact_passes_the_check(self):
        registered = json.loads(read(split.ARTIFACT))
        self.assertEqual([], split.check_no_similarity_threshold(registered),
                         "the committed artifact fails its own check")

    def test_a_bare_number_under_a_non_exempt_key_fails(self):
        registered = json.loads(read(split.ARTIFACT))
        registered["similarity_metric"]["near_enough"] = 0.05
        errors = split.check_no_similarity_threshold(registered)
        self.assertTrue(errors, "a bare similarity threshold was accepted")
        self.assertIn("near_enough", errors[0])

    def test_a_number_nested_under_an_exempt_key_still_fails(self):
        """The exemption covers the scalar, never the subtree.

        `units` is exempt, and skipping its subtree let
        `similarity_metric.units.secret_threshold = 0.07` through the check
        entirely while three documents said such a number fails the gate.
        """
        registered = json.loads(read(split.ARTIFACT))
        registered["similarity_metric"]["units"] = {"secret_threshold": 0.07}
        errors = split.check_no_similarity_threshold(registered)
        self.assertTrue(errors,
                        "a threshold nested under an exempt key was accepted")
        self.assertIn("secret_threshold", errors[0])

    def test_an_exemption_is_scoped_to_its_path_not_its_name(self):
        """`units` is a count in one place and a threshold in another.

        Exempting the bare name exempted it at every depth, so
        `near_duplicate_threshold.units = 0.05` was an invented threshold the
        gate could not see -- an acceptance criterion defeated by a key name.
        """
        registered = json.loads(read(split.ARTIFACT))
        registered["near_duplicate_threshold"]["units"] = 0.05
        errors = split.check_no_similarity_threshold(registered)
        self.assertTrue(errors, "a number under a borrowed count name passed")
        self.assertTrue(
            any("near_duplicate_threshold.units" in e for e in errors),
            "the error does not name the path the number sits at: %s" % errors)

    def test_an_exemption_that_covers_nothing_is_refused(self):
        """A dead exemption is an open door, and one was shipped.

        `entities` was exempt and no value in the artifact sat under it.
        """
        registered = json.loads(read(split.ARTIFACT))
        self.assertEqual([], split.check_no_similarity_threshold(registered))
        with mock.patch.dict(split.THRESHOLD_CHECK_EXEMPT_PATHS,
                             {"nothing.sits.here": "a dead hatch"}):
            errors = split.check_no_similarity_threshold(registered)
        self.assertTrue(errors, "an exemption covering nothing was accepted")
        self.assertIn("nothing.sits.here", errors[0])

    def test_every_shipped_exemption_covers_a_real_value(self):
        """The committed artifact, held to the same rule."""
        registered = json.loads(read(split.ARTIFACT))
        present = {split.normalize_path(p)
                   for p in split._exempt_paths_present(registered)}
        self.assertEqual(set(split.THRESHOLD_CHECK_EXEMPT_PATHS), present)

    def test_the_exemption_admits_the_count_it_names(self):
        """The other direction: the mechanism must actually exempt."""
        registered = json.loads(read(split.ARTIFACT))
        self.assertEqual([], split.check_no_similarity_threshold(registered))
        registered["tuning_sub_range"]["first_unit"] = 99
        self.assertEqual([], split.check_no_similarity_threshold(registered),
                         "an exempt scalar count was reported as a threshold, "
                         "so the exemption mechanism does not work at all")

    def test_an_exempt_count_is_allowed_and_named_with_its_reason(self):
        for key, why in split.THRESHOLD_CHECK_EXEMPT_KEYS.items():
            with self.subTest(key=key):
                self.assertTrue(why.strip(),
                                "exempt key %r carries no reason" % key)

    def test_a_boolean_is_not_a_number(self):
        registered = json.loads(read(split.ARTIFACT))
        registered["similarity_metric"]["enabled"] = True
        self.assertEqual([], split.check_no_similarity_threshold(registered))


class Freeze(Case):
    """Nothing is freezable today, proved against the real vectors."""

    def test_every_accepted_vector_is_refused_as_provisional(self):
        names = accepted_vectors()
        self.assertTrue(names, "no accepted vector was found")
        with tempfile.TemporaryDirectory() as root:
            os.makedirs(os.path.join(root, "tuning"))
            for name in names:
                with self.subTest(vector=name):
                    refuses(self,
                            lambda: split.freeze("tuning", [golden(name)],
                                                  corpus_root=root),
                            "freeze_refuses_a_provisional_scenario")

    def test_provisionality_is_derived_not_read_from_the_carried_list(self):
        """Stripping `awaiting` must not make a scenario freezable."""
        doc = golden(LOOKUP_GAP)
        doc.pop("awaiting", None)
        doc["provisional"] = False
        with tempfile.TemporaryDirectory() as root:
            os.makedirs(os.path.join(root, "tuning"))
            refuses(self,
                    lambda: split.freeze("tuning", [doc], corpus_root=root),
                    "freeze_refuses_a_provisional_scenario")

    def test_an_absent_corpus_is_refused_naming_the_ladder(self):
        caught = refuses(
            self,
            lambda: split.freeze("tuning", [golden(LOOKUP_GAP)],
                                  corpus_root=os.path.join(HERE, "no-corpus")),
            "no_corpus_to_freeze")
        self.assertIn("capacity ladder", caught.message)
        self.assertIn("9.14", caught.message)

    def test_an_empty_set_is_not_a_frozen_set(self):
        with tempfile.TemporaryDirectory() as root:
            os.makedirs(os.path.join(root, "tuning"))
            refuses(self,
                    lambda: split.freeze("tuning", [], corpus_root=root),
                    "no_corpus_to_freeze")

    def test_the_held_out_set_is_unreachable_without_being_named(self):
        with tempfile.TemporaryDirectory() as root:
            os.makedirs(os.path.join(root, split.HELD_OUT))
            refuses(self,
                    lambda: split.freeze(split.HELD_OUT, [], corpus_root=root),
                    "held_out_not_requested_by_name")

    def test_an_unknown_set_name_is_refused(self):
        refuses(self, lambda: split.check_set_name("training"),
                "unknown_set_name")

    def test_the_cli_refuses_a_freeze_and_exits_non_zero(self):
        self.assertEqual(1, run_cli(["--freeze", "tuning"]))
        self.assertEqual(1, run_cli(["--freeze", split.HELD_OUT]))

    def test_no_corpus_directory_is_committed(self):
        self.assertFalse(
            os.path.isdir(split.CORPUS_ROOT),
            "a scenarios/ directory exists. No scenario file is writable by "
            "anyone until the capacity ladder lands and Story 9.14 emits one")

    def test_a_corpus_loads_from_the_declared_layout(self):
        """The loader is real, so the freeze's refusal is reached honestly."""
        with tempfile.TemporaryDirectory() as root:
            target = os.path.join(root, "tuning")
            os.makedirs(target)
            with open(os.path.join(target, "a.json"), "w",
                      encoding="utf-8") as handle:
                json.dump(golden(LOOKUP_GAP), handle)
            loaded = split.load_corpus("tuning", corpus_root=root)
            self.assertEqual(1, len(loaded))
            self.assertEqual([], split.load_corpus("selection",
                                                   corpus_root=root))


class FreezeSucceeds(Case):
    """The one positive output the freeze exists to produce.

    Every other Freeze case ends in a refusal, so line-for-line the hash
    itself was observed by nothing: replacing it with a sha256 of the empty
    string and a member count of zero left all nine suites green.
    """

    @staticmethod
    def _non_provisional():
        """Make the corpus freezable without weakening the real derivation."""
        return mock.patch.object(
            ss, "derive_dependencies",
            lambda doc: {"provisional": False, "unresolved": []})

    def test_the_hash_is_over_the_members_own_content_hashes(self):
        docs = [golden(LOOKUP_GAP), golden(CLARKNET)]
        with tempfile.TemporaryDirectory() as root:
            os.makedirs(os.path.join(root, "tuning"))
            with self._non_provisional():
                result = split.freeze("tuning", docs, corpus_root=root)
        expected = hashlib.sha256(json.dumps(
            sorted(ss.scenario_content_hash(d) for d in docs),
            separators=(",", ":")).encode("utf-8")).hexdigest()
        self.assertEqual(expected, result["content_sha256"])
        self.assertEqual(len(docs), result["members"])
        self.assertEqual("tuning", result["set"])
        self.assertNotEqual(hashlib.sha256(b"").hexdigest(),
                            result["content_sha256"])

    def test_swapping_a_member_changes_the_hash(self):
        with tempfile.TemporaryDirectory() as root:
            os.makedirs(os.path.join(root, "tuning"))
            with self._non_provisional():
                one = split.freeze("tuning", [golden(LOOKUP_GAP)],
                                    corpus_root=root)["content_sha256"]
                two = split.freeze("tuning", [golden(CLARKNET)],
                                    corpus_root=root)["content_sha256"]
                both = split.freeze("tuning", [golden(LOOKUP_GAP),
                                               golden(CLARKNET)],
                                    corpus_root=root)["content_sha256"]
        self.assertNotEqual(one, two, "the hash ignores which member it has")
        self.assertNotEqual(one, both, "the hash ignores how many it has")

    def test_the_hash_is_over_membership_not_file_order(self):
        """`os.listdir` order must not move a frozen set's hash.

        The payload was unsorted, so renaming a scenario file would have
        changed a frozen hash without changing one member -- and an analysis
        plan citing the old hash would read as falsified.
        """
        docs = [golden(LOOKUP_GAP), golden(CLARKNET)]
        with tempfile.TemporaryDirectory() as root:
            os.makedirs(os.path.join(root, "tuning"))
            with self._non_provisional():
                forward = split.freeze("tuning", docs, corpus_root=root)
                backward = split.freeze("tuning", list(reversed(docs)),
                                         corpus_root=root)
        self.assertEqual(forward["content_sha256"],
                         backward["content_sha256"])

    def test_a_corpus_member_that_is_not_an_object_is_refused(self):
        with tempfile.TemporaryDirectory() as root:
            os.makedirs(os.path.join(root, "tuning"))
            with open(os.path.join(root, "tuning", "bad.json"), "w",
                      encoding="utf-8") as handle:
                handle.write('["not an object"]')
            refuses(self,
                    lambda: split.load_corpus("tuning", corpus_root=root),
                    "no_corpus_to_freeze")


class Assignment(Case):
    """The whole run, over the real vectors and commensurable moves."""

    def test_a_set_mixing_observation_intervals_is_refused(self):
        refuses(self,
                lambda: split.assign(
                    {"tuning": [golden(LOOKUP_GAP), golden(CLARKNET)]},
                    vocabulary(), fit_records()),
                "incomparable_observation_intervals")

    def test_the_two_sources_do_carry_different_intervals(self):
        self.assertNotEqual(
            golden(LOOKUP_GAP)["observation_interval_seconds"],
            golden(CLARKNET)["observation_interval_seconds"],
            "the two sources no longer differ in interval, so the pooling "
            "case above no longer pins anything")

    def test_an_admissible_assignment_reports_every_rule(self):
        barred = split.barred_units_from_fits(fit_records())
        clear = max(barred) + 10
        tuning = at_unit(golden(ON_THE_EDGE), barred[0], "tuning-on-a-fit")
        held = at_unit(golden(LOOKUP_GAP), clear, "held-out-clear")
        result = split.assign({"tuning": [tuning], split.HELD_OUT: [held]},
                              vocabulary(), fit_records(),
                              named_explicitly=(split.HELD_OUT,))
        self.assertEqual("ENFORCED",
                         result["statistic_disjointness"]["state"])
        self.assertTrue(result["held_out_requested_by_name"])
        self.assertEqual(1, len(result["pairs"]))
        self.assertEqual("UNDECIDABLE",
                         result["pairs"][0]["near_duplicate"]["state"])

    def test_assignment_refuses_the_held_out_set_unless_named(self):
        refuses(self,
                lambda: split.assign({split.HELD_OUT: [golden(LOOKUP_GAP)]},
                                      vocabulary(), fit_records()),
                "held_out_not_requested_by_name")

    def test_source_disjointness_is_stated_where_unavailable(self):
        one = split.source_disjointness(
            {"selection": [golden(LOOKUP_GAP)],
             split.HELD_OUT: [golden(ON_THE_EDGE)]})
        self.assertEqual("STATED LIMITATION", one["state"])
        self.assertFalse(one["available"])
        self.assertIn("tuning set is", one["scope"],
                      "the result does not say which sets the rule reads, so "
                      "a reader cannot tell the tuning set was not one")

    def test_a_keyless_scenario_is_not_a_second_source(self):
        """`None` counted as a source and `sorted` then raised TypeError."""
        keyless = golden(LOOKUP_GAP)
        keyless["provenance"].pop("trace_key")
        refuses(self,
                lambda: split.source_disjointness(
                    {"selection": [keyless], split.HELD_OUT: [golden(CLARKNET)]}),
                "a_scenario_carries_no_split_axis")

    def test_the_source_rule_does_not_claim_to_cover_tuning(self):
        """Scoped as CAP-6 scopes it, and saying so rather than implying it."""
        with_tuning = split.source_disjointness(
            {"tuning": [golden(CLARKNET)],
             "selection": [golden(LOOKUP_GAP)],
             split.HELD_OUT: [golden(ON_THE_EDGE)]})
        self.assertEqual("STATED LIMITATION", with_tuning["state"])
        self.assertNotIn("clarknet-http", with_tuning["sources"],
                         "the tuning set's source leaked into a rule CAP-6 "
                         "scopes to selection and held-out")
        self.assertIn("statistic-disjointness", with_tuning["scope"])

    def test_source_disjointness_is_satisfied_across_two_sources(self):
        two = split.source_disjointness(
            {"selection": [golden(CLARKNET)],
             split.HELD_OUT: [golden(LOOKUP_GAP)]})
        self.assertEqual("SATISFIED", two["state"])

    def test_source_disjointness_is_not_satisfied_when_a_source_is_shared(self):
        shared = split.source_disjointness(
            {"selection": [golden(CLARKNET), golden(LOOKUP_GAP)],
             split.HELD_OUT: [golden(ON_THE_EDGE), golden(CLARKNET)]})
        self.assertEqual("NOT SATISFIED", shared["state"])
        self.assertIn("clarknet-http", shared["shared_sources"])

    def test_an_entity_axis_carries_the_limitation_verbatim(self):
        voc = vocabulary()
        entity = copy.deepcopy(golden(LOOKUP_GAP))
        entity["provenance"]["trace_key"] = "alibaba-microservices-v2021"
        rows = split.temporal_claim(voc, [entity])
        row = [r for r in rows
               if r["trace_key"] == "alibaba-microservices-v2021"][0]
        self.assertEqual("entity", row["axis"])
        self.assertEqual("not claimed", row["temporal_disjointness"])
        self.assertEqual(voc["split_axis"]["entity_axis_limitation"],
                         row["limitation"],
                         "the limitation is paraphrased rather than carried "
                         "verbatim from the registered vocabulary")
        self.assertIn("not_refused_because", row)

    def test_two_entities_of_one_source_are_admitted_with_no_temporal_claim(
            self):
        voc = vocabulary()
        row = extract.axis_row(voc, "alibaba-microservices-v2021")
        admitted = extract.check_axis_pair(voc, row, "svc-a", "svc-b")
        self.assertTrue(admitted["admitted"])
        self.assertEqual("not claimed", admitted["temporal_disjointness"])


class CommandLine(Case):
    """Every rule is reachable from a command, not only from this suite.

    `assign` was declared, documented, graded here and reachable from no
    command line at all -- a value computed and never published, which is the
    third entry on this repository's own pitfall list.
    """

    def test_assign_is_a_command(self):
        with tempfile.TemporaryDirectory() as root:
            corpus_of(root, {"tuning": [LOOKUP_GAP],
                             split.HELD_OUT: [CLARKNET]})
            code, out, err = cli_output(
                ["--assign", "--held-out", "--corpus", root])
            self.assertEqual(0, code, err)
            report = json.loads(out)
        for required in ("pairs", "statistic_disjointness",
                         "source_disjointness", "temporal_claims",
                         "observation_interval_seconds",
                         "held_out_requested_by_name"):
            self.assertIn(required, report,
                          "the command does not report %r, so that rule runs "
                          "nowhere a reader can see" % required)
        self.assertTrue(report["held_out_requested_by_name"])

    def test_a_cross_source_pair_is_not_published_as_a_bare_null(self):
        """`None` means "no claim" in the library and "pass" in a report."""
        with tempfile.TemporaryDirectory() as root:
            corpus_of(root, {"tuning": [LOOKUP_GAP],
                             split.HELD_OUT: [CLARKNET]})
            code, out, _ = cli_output(
                ["--assign", "--held-out", "--corpus", root])
            self.assertEqual(0, code)
            report = json.loads(out)
        self.assertEqual(1, len(report["pairs"]))
        verdict = report["pairs"][0]["axis_pair"]
        self.assertIsNotNone(verdict)
        self.assertEqual("NOT APPLICABLE", verdict["state"])
        self.assertIn("different sources", verdict["because"])
        self.assertEqual("UNDECIDABLE",
                         report["pairs"][0]["near_duplicate"]["state"])

    def test_assign_refuses_a_corpus_that_is_entirely_empty(self):
        with tempfile.TemporaryDirectory() as root:
            corpus_of(root, {})
            code, _, err = cli_output(["--assign", "--corpus", root])
        self.assertEqual(1, code,
                         "a corpus with no scenario in it reported success")
        self.assertIn("empty corpus is never an empty success", err)

    def test_assign_refuses_an_absent_corpus(self):
        code, _, err = cli_output(
            ["--assign", "--corpus", os.path.join(HERE, "no-corpus")])
        self.assertEqual(1, code)
        self.assertIn("no_corpus_to_freeze", err)

    def test_assign_cannot_reach_the_held_out_set_unasked(self):
        with tempfile.TemporaryDirectory() as root:
            corpus_of(root, {"tuning": [LOOKUP_GAP],
                             split.HELD_OUT: [CLARKNET]})
            code, out, _ = cli_output(["--assign", "--corpus", root])
            self.assertEqual(0, code)
            report = json.loads(out)
        self.assertNotIn(split.HELD_OUT, report["sets"],
                         "the held-out set was read without being named")
        self.assertFalse(report["held_out_requested_by_name"])

    def test_assign_and_freeze_are_two_commands(self):
        """Supplying both ran the report and silently skipped the freeze."""
        with tempfile.TemporaryDirectory() as root:
            corpus_of(root, {"tuning": [LOOKUP_GAP]})
            code, _, err = cli_output(
                ["--assign", "--freeze", "tuning", "--corpus", root])
        self.assertEqual(1, code)
        self.assertIn("two commands", err)

    def test_a_malformed_corpus_file_prints_refused_not_a_traceback(self):
        """The uniform contract, for the failures that reach arithmetic."""
        with tempfile.TemporaryDirectory() as root:
            os.makedirs(os.path.join(root, "tuning"))
            with open(os.path.join(root, "tuning", "bad.json"), "w",
                      encoding="utf-8") as handle:
                handle.write('["not an object"]')
            code, _, err = cli_output(["--freeze", "tuning", "--corpus", root])
        self.assertEqual(1, code)
        self.assertTrue(err.startswith("REFUSED:"),
                        "the command printed something other than this "
                        "component's uniform refusal line: %r" % err[:120])
        self.assertNotIn("Traceback", err)

    def test_the_band_violation_is_refused_from_the_command_line(self):
        """The two committed WorldCup vectors, as a user would hit it."""
        with tempfile.TemporaryDirectory() as root:
            corpus_of(root, {"tuning": [LOOKUP_GAP, ON_THE_EDGE]})
            code, _, err = cli_output(["--assign", "--corpus", root])
        self.assertEqual(1, code)
        self.assertIn("guard_band_violated", err)


class PublishedOutput(Case):
    """What a decision requires the artifact to report must be IN it."""

    def setUp(self):
        self.registered = json.loads(read(split.ARTIFACT))
        self.document = read(split.DOCUMENT)

    def test_the_relationship_is_published_in_both(self):
        threshold = self.registered["near_duplicate_threshold"]
        self.assertTrue(threshold["relationship"].strip())
        self.assertIn(split.sentence(threshold["relationship"]),
                      self.document,
                      "SPLIT.md does not carry the declared relationship, so "
                      "a reader cannot apply the rule it states")

    def test_the_tuning_only_evidence_rule_is_published(self):
        threshold = self.registered["near_duplicate_threshold"]
        for field in ("why_this_relationship_and_not_a_fitted_one",
                      "evidence_used_to_establish_it"):
            self.assertTrue(threshold[field].strip(), field)
            self.assertIn(split.sentence(threshold[field]),
                          self.document, field)

    def test_the_freeze_blocker_on_story_9_12_is_published(self):
        self.assertIn("9.12", self.registered["near_duplicate_threshold"][
            "blocks"])
        self.assertIn("9.12", self.document,
                      "the document does not say the threshold blocks 9.12")
        self.assertIn("9.12", self.registered["freeze"][
            "additionally_blocked_by"])

    def test_cap_6_is_reported_incomplete(self):
        claim = self.registered["freeze"][
            "cap_6_is_not_complete_on_this_story"]
        self.assertIn("provisional", claim)
        self.assertIn(claim, self.document)

    def test_cap_6_is_held_on_both_open_checks_not_only_one(self):
        """CAP-6 stays incomplete until BOTH checks resolve (user direction).

        `additionally_blocked_by` named the near-duplicate threshold alone,
        which left statistic disjointness published as a consequence and not
        as a thing that holds the capability open.
        """
        blocked = self.registered["freeze"]["additionally_blocked_by"]
        self.assertIn("near-duplicate", blocked)
        self.assertIn("statistic disjointness", blocked)
        self.assertIn("neither substitutes for the other", blocked.lower())
        self.assertIn(blocked, self.document)

    def test_every_completion_condition_is_open_and_says_why(self):
        conditions = self.registered["freeze"]["cap_6_completion_conditions"]
        self.assertEqual(3, len(conditions))
        self.assertEqual([], [c for c in conditions if c["met"]],
                         "a condition reports met: true, so CAP-6 would be "
                         "claimable -- nothing in this story closes one")
        for condition in conditions:
            with self.subTest(condition=condition["condition"]):
                for field in ("because", "awaits", "owned_by",
                              "observable_when_fixed"):
                    self.assertTrue(condition[field].strip(),
                                    "%s is empty" % field)
                # Published, not merely computed.
                self.assertIn(condition["condition"], self.document)
                self.assertIn(condition["observable_when_fixed"],
                              self.document)

    def test_the_two_measured_conditions_name_their_owners(self):
        """The statistic one is 9.14's; the duplicate one is 9.12's."""
        by_owner = {c["condition"]: c["owned_by"]
                    for c in self.registered["freeze"][
                        "cap_6_completion_conditions"]}
        statistic = [v for k, v in by_owner.items()
                     if "statistic disjointness" in k]
        duplicate = [v for k, v in by_owner.items()
                     if "near-duplicate" in k]
        self.assertEqual(1, len(statistic))
        self.assertEqual(1, len(duplicate))
        self.assertIn("9.14", statistic[0])
        self.assertIn("BEFORE ADMISSION", statistic[0])
        self.assertIn("9.12", duplicate[0])

    def test_the_document_reports_how_many_conditions_are_met(self):
        self.assertIn("0 of 3 met. CAP-6 is INCOMPLETE.", self.document)

    def test_the_incompleteness_statement_is_greppable_as_cap_6(self):
        """`capitalize()` rendered the label "Cap 6" and hid the sentence."""
        line = [l for l in self.document.splitlines()
                if self.registered["freeze"][
                    "cap_6_is_not_complete_on_this_story"] in l]
        self.assertEqual(1, len(line))
        self.assertIn("CAP-6", line[0],
                      "the one sentence three other artifacts say must not be "
                      "lost does not carry the string readers grep for")

    def test_the_both_halves_verdict_is_published_not_only_its_prose(self):
        rows = self.registered["axis_table_read_from_the_vocabulary"]
        undecidable = [r for r in rows
                       if r["could_supply_both_halves"].get("answer") is None]
        self.assertTrue(undecidable,
                        "no axis row carries a null both-halves answer, so "
                        "this case no longer pins the distinction it was "
                        "written for")
        self.assertIn("Both halves?", self.document,
                      "the rendered axis table has no verdict column, so a "
                      "null answer reads like a positive one")

    def test_the_numbering_mismatch_is_published(self):
        rule = [r for r in self.registered["rules"]
                if r["rule"] == "statistic disjointness"][0]
        note = rule["undecidable_today_for_worldcup98"]
        self.assertIn("provider", note.lower())
        self.assertIn("9.14", note)
        self.assertIn(
            "statistic_disjointness_is_undecidable_the_numberings_differ",
            self.registered["refusal_keys"])

    def test_every_rule_names_its_other_side(self):
        for rule in self.registered["rules"]:
            with self.subTest(rule=rule["rule"]):
                self.assertTrue(rule["other_side"].strip(),
                                "a rule with no stated other side drives the "
                                "corpus into the opposite degenerate end")
                self.assertIn(rule["other_side"], self.document)

    def test_the_barred_list_is_published_and_matches_the_records(self):
        self.assertEqual(split.barred_units_from_fits(fit_records()),
                         self.registered["barred_from_the_held_out_set"])
        for unit in self.registered["barred_from_the_held_out_set"]:
            self.assertIn(str(unit), self.document)

    def test_the_first_admissible_pair_is_explained_in_the_document(self):
        bands = self.registered["minimum_guard_bands"]
        self.assertIn("i+%s" % (bands + 1), self.document,
                      "the document does not state the first admissible "
                      "separation, which is the boundary readers get wrong")

    def test_the_document_is_marked_generated(self):
        self.assertIn("Do not edit by hand", self.document)

    def test_the_artifact_says_it_writes_no_scenario_file(self):
        self.assertIn("9.14", self.registered["writes_no_scenario_file"])


class Wiring(Case):
    """That the gate runs this suite, and names what it runs."""

    def recipe(self):
        makefile = read(os.path.join(BENCHMARK, "Makefile"))
        start = makefile.index("check-profiles: ")
        rest = makefile[start:]
        end = rest.index("\n\n") if "\n\n" in rest else len(rest)
        return rest[:end]

    def test_the_gate_runs_this_suite(self):
        self.assertIn("python3 test_split.py", self.recipe(),
                      "check-profiles does not run this suite")

    def test_the_gates_description_names_the_current_number_of_suites(self):
        makefile = read(os.path.join(BENCHMARK, "Makefile"))
        suites = re.findall(r"python3 (test_\w+\.py)", self.recipe())
        # No literal count here: the word is derived from the list below, and
        # a hardcoded total beside that derivation is the stale-count defect
        # this component kept hitting. Story 9.13 removed the `9` this line
        # carried when it added the tenth suite.
        self.assertEqual(sorted(set(suites)), sorted(suites),
                         "a suite is listed twice in the recipe")
        # Every count sentence in the file, not just one somewhere in it:
        # `assertIn` over the whole Makefile passed while a SECOND, stale
        # count sentence sat elsewhere in the same file.
        words = {8: "eight", 9: "nine", 10: "ten", 11: "eleven",
                 12: "twelve"}
        self.assertIn(len(suites), words,
                      "the suite count reached %d and this table stops short "
                      "of it. Add the word rather than deleting the "
                      "assertion" % len(suites))
        expected = "%s suites" % words[len(suites)]
        # Only NUMBER words: "the Python suites" on the verify target is a
        # description, not a count, and must not be read as one.
        number_words = set(words.values()) | {
            "two", "three", "four", "five", "six", "seven", "thirteen",
            "fourteen", "fifteen"}
        stated = [w for w in re.findall(r"(\w+) suites", makefile)
                  if w.lower() in number_words]
        self.assertTrue(stated,
                        "the Makefile states no suite count at all")
        wrong = [w for w in stated if "%s suites" % w != expected]
        self.assertEqual([], wrong,
                         "check-profiles runs %d suites (%s) and the Makefile "
                         "also says %s somewhere in it"
                         % (len(suites), expected,
                            ", ".join("%r suites" % w for w in wrong)))
        for suite in suites:
            self.assertTrue(os.path.exists(os.path.join(HERE, suite)), suite)

    def test_the_skip_guard_stays_joined_to_the_run(self):
        guard = [line for line in self.recipe().splitlines()
                 if "python3 not found" in line]
        self.assertEqual(1, len(guard))
        self.assertTrue(guard[0].rstrip().endswith("; \\"),
                        "the skip guard must stay joined to its run with "
                        "`; \\` or the suites run anyway and fail with 127")

    def test_the_skip_notice_names_the_split(self):
        guard = [line for line in self.recipe().splitlines()
                 if "python3 not found" in line][0]
        self.assertIn("split", guard,
                      "the skip notice does not say the split assignment went "
                      "unverified in a run without python3")

    def test_the_readme_documents_the_split(self):
        readme = read(os.path.join(HERE, "README.md"))
        for name in ("split.py", "split.json", "SPLIT.md", "test_split.py"):
            self.assertIn(name, readme, name)
        for claim in ("provisional", "held-out", "generated"):
            self.assertIn(claim, readme, claim)


if __name__ == "__main__":
    unittest.main(verbosity=2)
