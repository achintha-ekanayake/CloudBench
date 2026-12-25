#!/usr/bin/env python3
"""Grades regime.py and the shared admissible-corpus selector (Story 10.4b)."""

import os
import sys
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

import records
import regime


class TheCorpusIsSelectedInOnePlace(unittest.TestCase):
    """The contamination this closes: three analyses each decided for
    themselves which runs they could read, and three let
    20261223T034309Z-python-validation-r1 -- two restarts, INADMISSIBLE --
    into a statistic. It moved python's regime B spread 17x."""

    @classmethod
    def setUpClass(cls):
        cls.clean = records.admissible_runs(records.CORPUS_CLEAN)
        cls.report = records.admissible_runs_report(records.CORPUS_CLEAN)

    def test_classification_alone_is_not_a_corpus(self):
        """An inadmissible run can still be classed clean, so the selector
        must apply BOTH tests."""
        classed = []
        for rid in records.all_run_ids():
            try:
                if records.run_corpus(records._run_record(rid)) == records.CORPUS_CLEAN:
                    classed.append(rid)
            except Exception:
                pass
        selected = {r for ids in self.clean.values() for r in ids}
        self.assertTrue(set(selected) < set(classed),
                        "the selector must be a STRICT subset of what "
                        "classification alone admits, or it is not filtering")

    def test_the_known_contaminant_is_excluded(self):
        bad = "20261223T034309Z-python-validation-r1"
        self.assertNotIn(bad, self.clean.get("python", []),
                         "a run with two restarts before recording is not "
                         "evidence and must not reach any statistic")
        why = [r["why"] for r in self.report if r["run_id"] == bad]
        self.assertTrue(why, "its exclusion must be reported, not silent")
        self.assertNotEqual(why[0], "admissible")

    def test_every_exclusion_is_reported_with_a_reason(self):
        for row in self.report:
            self.assertTrue(row["why"], "%s has no reason" % row["run_id"])
            if not row["kept"]:
                self.assertNotEqual(row["why"], "admissible")

    def test_the_selector_reproduces_the_corrected_counts(self):
        self.assertEqual(len(self.clean.get("go", [])), 29)
        self.assertEqual(len(self.clean.get("python", [])), 29)

    def test_an_unreadable_run_is_not_counted_as_admissible(self):
        kept = {r["run_id"] for r in self.report if r["kept"]}
        for row in self.report:
            if "unreadable" in row["why"] or "unjudgeable" in row["why"]:
                self.assertNotIn(row["run_id"], kept)

    def test_the_order_is_campaign_order(self):
        for rt, ids in self.clean.items():
            self.assertEqual(ids, sorted(ids),
                             "%s is out of campaign order, and the regime "
                             "split is defined over consecutive runs" % rt)

    def test_no_analysis_re_derives_corpus_membership(self):
        """Structural. Any consumer testing the class marker itself has
        reintroduced the defect."""
        here = os.path.dirname(os.path.abspath(__file__))
        offenders = []
        for name in sorted(os.listdir(here)):
            if not name.endswith((".py", ".sh")) or name.startswith("test_"):
                continue
            if name == "records.py":
                continue
            body = open(os.path.join(here, name), errors="ignore").read()
            if '"validation-run"' in body and " in conds" in body:
                offenders.append(name)
        self.assertEqual(offenders, [], "these classify a corpus themselves")


class TheRegimeDeclarationIsAuditable(unittest.TestCase):

    def test_every_declared_level_recomputes_from_the_corpus(self):
        """A pre-declared constant nobody can re-derive is an assertion."""
        for rt, declared in regime.LEVELS.items():
            got = regime.recompute_levels(rt)
            self.assertIsNotNone(got, rt)
            for key in ("A", "B", "spread_A", "spread_B"):
                self.assertAlmostEqual(
                    declared[key], got[key], places=6,
                    msg="%s.%s declared %r, corpus gives %r"
                        % (rt, key, declared[key], got[key]))

    def test_the_split_is_twenty_two_and_seven(self):
        for rt in ("go", "python"):
            got = regime.recompute_levels(rt)
            self.assertEqual((got["n_A"], got["n_B"]), (22, 7), rt)

    def test_no_threshold_is_tuned_after_the_fact(self):
        self.assertEqual(regime.TOLERANCE, 3.0,
                         "the tolerance is declared; changing it after a "
                         "Phase 2a run is a retrospective selection")


class ARunIsClassifiedByTheDeclaredRule(unittest.TestCase):

    def test_each_reference_level_classifies_as_its_own_regime(self):
        for rt, lv in regime.LEVELS.items():
            self.assertEqual(regime.classify(lv["A"], rt), regime.REGIME_A, rt)
            self.assertEqual(regime.classify(lv["B"], rt), regime.REGIME_B, rt)

    def test_a_value_between_the_levels_is_ambiguous_not_forced(self):
        lv = regime.LEVELS["go"]
        mid = (lv["A"] + lv["B"]) / 2
        self.assertEqual(regime.classify(mid, "go"), regime.AMBIGUOUS,
                         "a value between the two levels belongs to neither "
                         "and must not be coerced into the nearer one")

    def test_a_third_level_is_unseen_not_a_noisy_b(self):
        lv = regime.LEVELS["go"]
        self.assertEqual(regime.classify(lv["B"] * 4, "go"), regime.UNSEEN,
                         "a level outside both intervals and outside the "
                         "span between them falsifies the two-level model "
                         "and must say so")

    def test_the_boundary_is_on_the_inside(self):
        lv = regime.LEVELS["go"]
        edge = lv["A"] + regime.TOLERANCE * lv["spread_A"]
        self.assertEqual(regime.classify(edge, "go"), regime.REGIME_A)
        self.assertNotEqual(
            regime.classify(edge + lv["spread_A"], "go"), regime.REGIME_A)

    def test_an_unknown_runtime_is_unseen_rather_than_guessed(self):
        self.assertEqual(regime.classify(0.5, "java"), regime.UNSEEN)

    def test_every_admissible_run_classifies_into_a_known_regime(self):
        for rt, rows in regime.collect().items():
            for rid, value, reg in rows:
                self.assertIn(reg, (regime.REGIME_A, regime.REGIME_B),
                              "%s classified %s at %r -- the declaration was "
                              "derived from this corpus, so every member of "
                              "it must classify" % (rid, reg, value))


class TransitionsAreCountedOncePerHostEvent(unittest.TestCase):

    def test_one_event_seen_in_both_runtimes_counts_once(self):
        """go and python both stepped on 2026-12-23. Counting two would
        halve the real budget and double-count one piece of evidence."""
        classified = regime.collect()
        found, events = regime.transitions(classified)
        self.assertEqual(len(found), 2, "both runtimes stepped")
        self.assertEqual(len(events), 1,
                         "and it is ONE host event, not two")
        self.assertEqual({t["host_event"] for t in found}, {1})

    def test_brackets_that_do_not_overlap_are_separate_events(self):
        classified = {"go": [
            ("20261223T010000Z-go-validation-r1", 0.242262, regime.REGIME_A),
            ("20261223T020000Z-go-validation-r2", 0.470469, regime.REGIME_B),
            ("20261224T010000Z-go-validation-r3", 0.242262, regime.REGIME_A),
        ]}
        found, events = regime.transitions(classified)
        self.assertEqual(len(events), 2,
                         "a day apart is not one host event")

    def test_an_ambiguous_transition_is_recorded_but_not_counted(self):
        classified = {"go": [
            ("20261223T010000Z-go-validation-r1", 0.242262, regime.REGIME_A),
            ("20261223T020000Z-go-validation-r2", 0.35, regime.AMBIGUOUS),
        ]}
        found, events = regime.transitions(classified)
        self.assertEqual(len(found), 1, "it is still recorded")
        self.assertFalse(found[0]["counted"])
        self.assertEqual(events, [], "and contributes nothing to the rule")

    def test_an_unchanged_regime_is_not_a_transition(self):
        classified = {"go": [
            ("20261223T010000Z-go-validation-r1", 0.242262, regime.REGIME_A),
            ("20261223T020000Z-go-validation-r2", 0.242262, regime.REGIME_A),
        ]}
        found, _ = regime.transitions(classified)
        self.assertEqual(found, [])


class TheFigureIsAFunctionOfTheBucketCounts(unittest.TestCase):
    """The retrospective finding Phase 1 was built to act on."""

    def test_gos_regimes_are_exactly_one_bucket_apart(self):
        lv = regime.LEVELS["go"]
        la, ha, _ = regime.locate_in_bucket(lv["A"])
        lb, hb, _ = regime.locate_in_bucket(lv["B"])
        self.assertEqual(ha, lb,
                         "go's two levels sit in ADJACENT buckets: the 1.94x "
                         "step is one boundary crossing")

    def test_pythons_regimes_are_inside_one_bucket(self):
        lv = regime.LEVELS["python"]
        la, ha, _ = regime.locate_in_bucket(lv["A"])
        lb, hb, _ = regime.locate_in_bucket(lv["B"])
        self.assertEqual((la, ha), (lb, hb),
                         "python's levels share a bucket, so no instrument "
                         "built on these boundaries can resolve its shift")

    def test_the_step_places_no_lower_bound_on_the_real_change(self):
        """Inverting the interpolation is underdetermined: the same reported
        step is reachable from an arbitrarily small movement of mass. This
        is why the counts had to be persisted, and why the mechanism is not
        recoverable from the historical corpus."""
        lv = regime.LEVELS["go"]
        _, _, fa = regime.locate_in_bucket(lv["A"])
        _, _, fb = regime.locate_in_bucket(lv["B"])
        total, target = 2000.0, 1900.0
        # C(0.25) just above the target in A, just below it in B.
        y_a = target + 1e-9
        y_b = target - 1e-9
        moved = (y_a - y_b) / total
        self.assertLess(moved, 1e-6,
                        "the infimum of the required movement is zero, so "
                        "the reported step is no evidence of magnitude")
        self.assertTrue(0 < fa < 1 and 0 < fb < 1,
                        "both levels are interpolated, not bucket edges")

    def test_an_infinite_bucket_reports_no_fraction(self):
        lo, hi, frac = regime.locate_in_bucket(50000.0)
        self.assertEqual(hi, float("inf"))
        self.assertIsNone(frac, "there is no fraction across +Inf")


class SeparationIsNumericNotSetDisjointness(unittest.TestCase):
    """Phase 0's first pass called loadavg a separator because two float
    sets shared no member, while one range sat strictly inside the other."""

    def test_a_contained_range_does_not_separate(self):
        got = regime.separates({"A": [0.51, 1.80, 0.9], "B": [1.31, 1.66]},
                               "loadavg1")
        self.assertFalse(got["separates"])
        self.assertEqual(got["why"], "contained")

    def test_disjoint_ranges_separate(self):
        got = regime.separates({"A": [1.0, 2.0], "B": [3.0, 4.0]}, "x")
        self.assertTrue(got["separates"])

    def test_touching_ranges_do_not_separate(self):
        got = regime.separates({"A": [1.0, 2.0], "B": [2.0, 3.0]}, "x")
        self.assertFalse(got["separates"])

    def test_a_field_with_no_values_does_not_separate(self):
        got = regime.separates({"A": [None, None], "B": [1.0]}, "x")
        self.assertFalse(got["separates"])

    def test_the_historical_load_average_does_not_separate_either_runtime(self):
        """Independently re-checked against the 58 admissible runs: python's
        regime B is n=7, [1.09, 2.40] -- the first pass reported n=8 and
        [0.73, 2.40] by omitting the admissibility filter."""
        for rt in ("go", "python"):
            groups = {}
            for rid, _, reg in regime.collect([rt])[rt]:
                path = os.path.join(records.RUNS, rid, "environment.txt")
                if not os.path.isfile(path):
                    continue
                for line in open(path):
                    if line.startswith("loadavg="):
                        groups.setdefault(reg, []).append(
                            float(line.split("=", 1)[1].split()[0]))
            if len(groups) < 2:
                continue
            got = regime.separates(groups, "loadavg1")
            self.assertFalse(got["separates"],
                             "%s: loadavg must NOT be reported as a "
                             "separator -- %r" % (rt, got.get("ranges")))

    def test_pythons_regime_b_load_average_range(self):
        groups = {}
        for rid, _, reg in regime.collect(["python"])["python"]:
            path = os.path.join(records.RUNS, rid, "environment.txt")
            if not os.path.isfile(path):
                continue
            for line in open(path):
                if line.startswith("loadavg="):
                    groups.setdefault(reg, []).append(
                        float(line.split("=", 1)[1].split()[0]))
        b = groups.get(regime.REGIME_B, [])
        self.assertEqual(len(b), 7, "regime B is 7 admissible runs, not 8")
        self.assertAlmostEqual(min(b), 1.09, places=2)
        self.assertAlmostEqual(max(b), 2.40, places=2)


class EverySuiteIsActuallyRun(unittest.TestCase):
    """A suite absent from the recipe lowers any derived count and agrees
    with itself. profiles/ guards this; calibration/ did not until now."""

    def test_the_gate_runs_every_calibration_suite(self):
        here = os.path.dirname(os.path.abspath(__file__))
        recipe = open(os.path.join(here, os.pardir, "Makefile")).read()
        block = recipe[recipe.index("check-calibration:"):]
        block = block[:block.index("\n\n")] if "\n\n" in block else block
        missing = [n for n in sorted(os.listdir(here))
                   if n.startswith("test_") and n.endswith(".py")
                   and n not in block]
        self.assertEqual(missing, [],
                         "these suites exist but check-calibration never "
                         "runs them")


if __name__ == "__main__":
    unittest.main(verbosity=2)
