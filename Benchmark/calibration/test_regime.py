#!/usr/bin/env python3
"""Grades regime.py and the shared admissible-corpus selector (Story 10.4b)."""

import contextlib
import datetime
import io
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
            with open(os.path.join(here, name), errors="ignore") as fh:
                body = fh.read()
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

    def test_a_value_between_the_levels_is_intermediate_not_forced(self):
        lv = regime.LEVELS["go"]
        mid = (lv["A"] + lv["B"]) / 2
        self.assertEqual(regime.classify(mid, "go"), regime.INTERMEDIATE,
                         "a value between the two levels belongs to neither "
                         "and must not be coerced into the nearer one")

    def test_intermediate_and_ambiguous_are_different_outcomes(self):
        """A third level between A and B is not the same finding as a value
        that satisfies both intervals. Folding them together hid which one
        had occurred."""
        self.assertNotEqual(regime.INTERMEDIATE, regime.AMBIGUOUS)
        for name in (regime.INTERMEDIATE, regime.AMBIGUOUS, regime.UNSEEN):
            self.assertIn(name, regime.NOT_A_KNOWN_REGIME)
        for name in (regime.REGIME_A, regime.REGIME_B):
            self.assertNotIn(name, regime.NOT_A_KNOWN_REGIME)

    def test_a_third_level_is_unseen_not_a_noisy_b(self):
        lv = regime.LEVELS["go"]
        self.assertEqual(regime.classify(lv["B"] * 4, "go"), regime.UNSEEN,
                         "a level outside both intervals and outside the "
                         "span between them falsifies the two-level model "
                         "and must say so")

    def test_the_boundary_is_on_the_inside(self):
        lv = regime.LEVELS["go"]
        edge = lv["A"] + regime.tolerances("go")["A"]
        self.assertEqual(regime.classify(edge, "go"), regime.REGIME_A)
        self.assertNotEqual(
            regime.classify(edge + lv["spread_A"], "go"), regime.REGIME_A)

    def test_the_tolerance_is_a_sigma_not_a_range(self):
        """AMENDMENT 2026-12-26. Multiplying the observed RANGE made the
        tolerance n-dependent: 3 x range is 11.5 sigma at n=22 and 8.1 at
        n=7. For python it reached 47.7% of the whole A-to-B separation."""
        for rt, lv in regime.LEVELS.items():
            tol = regime.tolerances(rt)
            sep = abs(lv["B"] - lv["A"])
            for side in ("A", "B"):
                self.assertLess(
                    tol[side], 0.25 * sep,
                    "%s regime %s tolerance is %.1f%% of the separation -- "
                    "wide enough to absorb a distinct level"
                    % (rt, side, 100 * tol[side] / sep))
            # The two sides must not differ merely because n does. Both
            # regimes have the same TOLERANCE in sigma by construction.
            self.assertAlmostEqual(
                tol["A"] / regime.sigma_from_range(lv["spread_A"], lv["n_A"]),
                tol["B"] / regime.sigma_from_range(lv["spread_B"], lv["n_B"]),
                places=9)

    def test_the_sham_controls_are_not_absorbed_into_regime_a(self):
        """The defect the amendment fixes, pinned against the committed
        runs. Two ADMISSIBLE python sham controls sit 1.35 regime-A widths
        above regime A's observed maximum, at a level found in no clean
        run. The first rule called them regime A, which falsified the
        story's own acceptance criterion."""
        ids = records.admissible_runs(records.CORPUS_CLEAN, "python")
        a_max = max(regime.window_mean(r) for r in ids[:22])
        for rid in ("20261223T153324Z-python-instability-control0-r1",
                    "20261223T154013Z-python-instability-control0-r2"):
            v = regime.window_mean(rid)
            self.assertGreater(v, a_max,
                               "fixture no longer sits above regime A")
            self.assertNotEqual(
                regime.classify(v, "python"), regime.REGIME_A,
                "%s at %.6f is %.6f above regime A's observed maximum and "
                "must not be classified as regime A" % (rid, v, v - a_max))

    def test_the_amendment_leaves_the_historical_classification_intact(self):
        """An amended rule that moved the 22/7 split would invalidate every
        figure derived from it. It must not."""
        for rt in ("go", "python"):
            ids = records.admissible_runs(records.CORPUS_CLEAN, rt)
            got = [regime.classify(regime.window_mean(r), rt) for r in ids]
            self.assertEqual(got.count(regime.REGIME_A), 22, rt)
            self.assertEqual(got.count(regime.REGIME_B), 7, rt)

    def test_an_unknown_runtime_is_unseen_rather_than_guessed(self):
        self.assertEqual(regime.classify(0.5, "java"), regime.UNSEEN)

    def test_every_admissible_run_classifies_into_a_known_regime(self):
        """Weak by construction -- |v - median| <= max-min holds for any
        corpus and any split -- so it is kept only as a smoke check and the
        discriminating cases are the two below."""
        for rt, rows in regime.collect().items():
            for rid, value, reg in rows:
                self.assertIn(reg, (regime.REGIME_A, regime.REGIME_B),
                              "%s classified %s at %r" % (rid, reg, value))

    def test_a_run_just_outside_the_corpus_does_not_classify(self):
        """The discriminating half: a value displaced a little beyond the
        declared tolerance must NOT be absorbed into the regime."""
        for rt, lv in regime.LEVELS.items():
            just_out = lv["A"] + regime.TOLERANCE * lv["spread_A"] * 1.01
            self.assertNotEqual(
                regime.classify(just_out, rt), regime.REGIME_A,
                "%s: a value past 3x spread must not classify as A" % rt)

    def test_the_tolerance_actually_binds(self):
        """If the tolerance were wide enough to swallow the gap, every run
        would classify as A and the tool would be measuring nothing."""
        for rt, lv in regime.LEVELS.items():
            gap = abs(lv["B"] - lv["A"])
            for half in (regime.TOLERANCE * lv["spread_A"],
                         regime.TOLERANCE * lv["spread_B"]):
                self.assertLess(half, gap / 2,
                                "%s: the A and B intervals overlap, so the "
                                "two regimes are not separable by this "
                                "declaration" % rt)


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

    def test_successive_transitions_of_one_runtime_are_separate_events(self):
        """Into a regime, then back out. They share their boundary run, so an
        overlap test that ignored the runtime merged them into one."""
        classified = {"go": [
            ("20261223T010000Z-go-validation-r1", 0.242262, regime.REGIME_A),
            ("20261223T020000Z-go-validation-r2", 0.470469, regime.REGIME_B),
            ("20261224T010000Z-go-validation-r3", 0.242262, regime.REGIME_A),
        ]}
        found, events = regime.transitions(classified)
        self.assertEqual(len(events), 2)

    def test_cross_runtime_brackets_that_do_not_overlap_are_separate(self):
        """THE case the dedup rule actually decides. The earlier fixture was
        single-runtime, so the merge loop short-circuited on the runtime
        check and never reached the bracket comparison at all."""
        classified = {
            "go": [
                ("20261223T010000Z-go-validation-r1", 0.242262, regime.REGIME_A),
                ("20261223T020000Z-go-validation-r2", 0.470469, regime.REGIME_B),
            ],
            "python": [
                ("20261223T100000Z-python-validation-r1", 0.868962, regime.REGIME_A),
                ("20261223T110000Z-python-validation-r2", 0.979196, regime.REGIME_B),
            ],
        }
        found, events = regime.transitions(classified)
        self.assertEqual(len(found), 2)
        self.assertEqual(len(events), 2,
                         "eight hours apart is not one host event")

    def test_cross_runtime_brackets_that_overlap_are_one_event(self):
        classified = {
            "go": [
                ("20261223T010000Z-go-validation-r1", 0.242262, regime.REGIME_A),
                ("20261223T030000Z-go-validation-r2", 0.470469, regime.REGIME_B),
            ],
            "python": [
                ("20261223T020000Z-python-validation-r1", 0.868962, regime.REGIME_A),
                ("20261223T040000Z-python-validation-r2", 0.979196, regime.REGIME_B),
            ],
        }
        found, events = regime.transitions(classified)
        self.assertEqual(len(found), 2)
        self.assertEqual(len(events), 1,
                         "overlapping brackets in two runtimes are ONE "
                         "underlying host transition")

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

    def test_a_third_group_cannot_be_compared_in_place_of_b(self):
        """The defect: taking the first two sorted keys compared A against
        AMBIGUOUS once a third group existed ('A' < 'B' < 'U'), reporting two
        FULLY OVERLAPPING regimes as separated -- the exact false positive
        this function exists to prevent, and it bites as soon as Phase 2a
        produces an ambiguous run, which the classifier is built to do."""
        got = regime.separates(
            {"A": [1.0, 2.0], "B": [1.5, 2.5], "AMBIGUOUS": [10.0, 11.0]},
            "loadavg1")
        self.assertFalse(got["separates"],
                         "A and B overlap completely")
        self.assertEqual(got["why"], "overlapping")
        self.assertEqual(got["ignored_groups"], ["AMBIGUOUS"],
                         "and the ignored group must be named, not dropped")

    def test_separation_needs_both_regimes_present(self):
        got = regime.separates({"A": [1.0, 2.0], "UNSEEN": [9.0]}, "x")
        self.assertFalse(got["separates"])
        self.assertIn("needs both", got["why"])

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
                with open(path) as fh:
                    for line in fh:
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
            with open(path) as fh:
                for line in fh:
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
        with open(os.path.join(here, os.pardir, "Makefile")) as fh:
            recipe = fh.read()
        block = recipe[recipe.index("check-calibration:"):]
        block = block[:block.index("\n\n")] if "\n\n" in block else block
        missing = [n for n in sorted(os.listdir(here))
                   if n.startswith("test_") and n.endswith(".py")
                   and n not in block]
        self.assertEqual(missing, [],
                         "these suites exist but check-calibration never "
                         "runs them")


class ASeparationIsTestedWithinRuntime(unittest.TestCase):
    """N1. Pooling the runtimes made pod-level fields separate A from B when
    all they separate is go from python -- a 2.5x difference in CPU draw at
    the same offered rate."""

    def test_pod_fields_are_marked_and_never_pooled(self):
        classified = {
            "go":     [("g1", 0.242262, "A"), ("g2", 0.470469, "B")],
            "python": [("p1", 0.868962, "A"), ("p2", 0.979196, "B")],
        }
        got = regime.candidate_predictors(classified)
        for c in got:
            self.assertIn(c["runtime"], ("go", "python"),
                          "every result must name the runtime it is within")
        for f in regime.POD_FIELDS:
            self.assertIn(f, regime.ENV_RATE_FIELDS)
            for c in got:
                if c["field"] == f:
                    self.assertTrue(c["pod_level"])

    def test_a_runtime_confounded_field_cannot_separate_by_pooling(self):
        """The defect, built as a fixture: go and python differ on the pod
        field, and the regime groups have different runtime mixes. A pooled
        test calls it separating; a within-runtime test cannot."""
        import unittest.mock as mock
        env = {"go": {"pod_usage_usec": 56800.0},
               "python": {"pod_usage_usec": 141000.0}}
        classified = {"go":     [("g1", 0.242262, "A"), ("g2", 0.242262, "A")],
                      "python": [("p1", 0.979196, "B"), ("p2", 0.979196, "B")]}
        calls = []
        def fake(rid):
            calls.append(rid)
            return env["go" if rid.startswith("g") else "python"]
        with mock.patch.object(regime, "env_summary", fake):
            got = regime.candidate_predictors(classified)
        # A stand-in that is never reached makes this test pass whatever it
        # asserts. Prove it was reached.
        self.assertEqual(len(calls), 4,
                         "the stand-in was called %d time(s); if it is not "
                         "reached the assertion below means nothing"
                         % len(calls))
        for c in got:
            self.assertFalse(
                c["separates"],
                "a field measured only in regime A for go and only in "
                "regime B for python must not read as separating A from B")

    def test_the_family_wise_rate_matches_the_closed_form(self):
        import math
        for m, n in ((3, 3), (3, 4), (4, 4), (5, 5)):
            p1 = 2.0 * math.factorial(m) * math.factorial(n) / math.factorial(m + n)
            want = 1 - (1 - p1) ** 9
            self.assertAlmostEqual(
                regime.family_wise_separation_rate(m, n, 9), want, places=12)
        # The number that matters: stopping at 3 transitions leaves small
        # groups, and that is where a chance separator appears.
        self.assertGreater(regime.family_wise_separation_rate(3, 3, 9), 0.6)


class AVerdictCarriesItsDistance(unittest.TestCase):
    """A bare INTERMEDIATE cannot distinguish a marginal excursion from a
    genuine third level."""

    def test_a_marginal_excursion_and_a_midpoint_are_both_intermediate(self):
        lv = regime.LEVELS["go"]
        near = lv["A"] + 2 * regime.tolerances("go")["A"]
        mid = (lv["A"] + lv["B"]) / 2
        for v in (near, mid):
            self.assertEqual(regime.classify(v, "go"), regime.INTERMEDIATE)
        dn = regime.classify_detail(near, "go")
        dm = regime.classify_detail(mid, "go")
        self.assertEqual(dn["nearest"], "A")
        self.assertLess(dn["sigmas"], 10)
        self.assertGreater(dm["sigmas"], 100,
                           "the midpoint must not read like a 6-sigma "
                           "excursion from regime A")

    def test_the_nearest_level_is_the_nearer_one_in_sigmas_not_units(self):
        """go's two regimes have different sigmas (7.9e-5 and 7.1e-4), so
        nearest-in-units and nearest-in-sigmas are not the same question."""
        lv = regime.LEVELS["go"]
        sa = regime.sigma_from_range(lv["spread_A"], lv["n_A"])
        sb = regime.sigma_from_range(lv["spread_B"], lv["n_B"])
        self.assertNotAlmostEqual(sa, sb)
        v = lv["B"] - 4 * sb
        d = regime.classify_detail(v, "go")
        self.assertEqual(d["nearest"], "B")
        self.assertAlmostEqual(d["sigmas"], 4.0, places=6)

    def test_an_unknown_runtime_carries_no_distance(self):
        d = regime.classify_detail(0.5, "java")
        self.assertEqual(d["verdict"], regime.UNSEEN)
        self.assertIsNone(d["sigmas"])


class TheGapBetweenRunsIsMeasured(unittest.TestCase):
    """The per-run sampler covers 4 minutes of every 30, and the uncovered 26
    is exactly where a bracketed transition must fall. Monotonic counters
    recover it."""

    def test_only_monotonic_counters_are_differenced(self):
        """A mean of two endpoints is not a gap average for a level. cpu_khz
        and thermal_mc must never appear."""
        for f in regime.GAP_COUNTERS:
            self.assertIn(f, regime.ENV_RATE_FIELDS)
        for f in ("cpu_khz", "thermal_mc", "loadavg1"):
            self.assertNotIn(f, regime.GAP_COUNTERS)

    def test_a_real_pair_yields_a_positive_span_and_rate(self):
        ids = records.campaign_runs(runtime="go")
        if len(ids) < 2:
            self.skipTest("fewer than two diagnostic go runs on disk")
        got = [regime.gap_rates(a, b) for a, b in zip(ids, ids[1:])]
        got = [g for g in got if g]
        self.assertTrue(got, "no diagnostic pair was differenceable")
        for g in got:
            self.assertGreater(g["span_seconds"], 0)
            for f in regime.GAP_COUNTERS:
                if f in g:
                    self.assertGreaterEqual(g[f], 0.0)

    def test_a_decreasing_counter_is_refused_not_reported_negative(self):
        """A counter that went backwards means a reboot, not a negative
        rate."""
        import unittest.mock as mock
        a = [{"t": 0, "psi_cpu_some_total": 500, "psi_io_some_total": 10}]
        b = [{"t": 0, "psi_cpu_some_total": 100, "psi_io_some_total": 20}]
        def fake(rid):
            return a if rid.startswith("2026") and rid.endswith("a") else b
        seen = []
        def tracked(rid):
            seen.append(rid)
            return fake(rid)
        with mock.patch.object(regime, "environment_series", tracked):
            with mock.patch.object(regime, "run_time",
                                   lambda r: "20261225T160000Z" if r.endswith("a")
                                   else "20261225T163000Z"):
                g = regime.gap_rates("20261225T160000Z-go-a", "20261225T163000Z-go-b")
        self.assertEqual(len(seen), 2,
                         "the stand-in was called %d time(s), so the refusal "
                         "below is not being exercised" % len(seen))
        self.assertIsNotNone(g)
        self.assertNotIn("psi_cpu_some_total", g,
                         "a counter that decreased must be omitted, not "
                         "reported as a negative rate")
        self.assertIn("psi_io_some_total", g)

    def test_a_reversed_pair_is_refused(self):
        ids = records.campaign_runs(runtime="go")
        if len(ids) < 2:
            self.skipTest("fewer than two diagnostic go runs on disk")
        self.assertIsNone(regime.gap_rates(ids[1], ids[0]),
                          "a pair in reverse order has no forward span")

    def test_the_report_publishes_the_gaps(self):
        """Computing is not publishing."""
        import io
        buf = io.StringIO()
        regime.report(out=buf, corpus=records.CORPUS_DIAGNOSTIC)
        self.assertIn("INTER-RUN GAPS", buf.getvalue())


class TheCoTenantBoundaryIsReportedAsPostHoc(unittest.TestCase):
    """The co-tenant stopped mid-campaign, so the split is an event's choice
    rather than a design's."""

    def test_the_partition_follows_the_run_ids(self):
        classified = {"go": [
            ("20261225T191909Z-go-validation-r107", 0.242299, "A"),
            ("20261225T194909Z-go-validation-r108", 0.242620, "INTERMEDIATE"),
        ]}
        got = regime.condition_split(classified)["go"]
        self.assertEqual(len(got["co_tenant_present"]), 1)
        self.assertEqual(len(got["co_tenant_absent"]), 1)
        self.assertTrue(got["co_tenant_present"][0][0].endswith("r107"))

    def test_the_boundary_is_the_recorded_exit_not_an_attempt_number(self):
        """A hand-maintained attempt list would drift from the evidence."""
        self.assertRegex(regime.CO_TENANT_EXIT, r"^\d{8}T\d{6}Z$")
        # A run started one second after the exit is in the absent half.
        import datetime as dt
        t = dt.datetime.strptime(regime.CO_TENANT_EXIT, "%Y%m%dT%H%M%SZ")
        later = (t + dt.timedelta(seconds=1)).strftime("%Y%m%dT%H%M%SZ")
        earlier = (t - dt.timedelta(seconds=1)).strftime("%Y%m%dT%H%M%SZ")
        c = {"go": [("%s-go-a" % earlier, 0.1, "A"),
                    ("%s-go-b" % later, 0.1, "A")]}
        got = regime.condition_split(c)["go"]
        self.assertTrue(got["co_tenant_present"][0][0].startswith(earlier))
        self.assertTrue(got["co_tenant_absent"][0][0].startswith(later))

    def test_the_chance_of_separation_matches_the_closed_form(self):
        import math
        def rows(vals, present):
            ts = "20261225T160000Z" if present else "20261225T200000Z"
            return [("%s-go-r%d" % (ts, i), v, "A") for i, v in enumerate(vals)]
        # Disjoint, absent higher.
        c = {"go": rows([0.1, 0.11, 0.12], True) + rows([0.2, 0.21, 0.22], False)}
        got = [r for r in regime.condition_summary(c)
               if r["half"] == "__separation__"]
        self.assertEqual(len(got), 1)
        sp = got[0]["separation"]
        self.assertTrue(sp["disjoint"])
        self.assertEqual(sp["higher"], "absent")
        want = 2.0 * math.factorial(3) * math.factorial(3) / math.factorial(6)
        self.assertAlmostEqual(sp["chance_of_separation"], want, places=12)
        self.assertAlmostEqual(sp["chance_of_separation"], 0.10, places=2)

    def test_an_overlapping_pair_is_not_reported_as_separated(self):
        def rows(vals, present):
            ts = "20261225T160000Z" if present else "20261225T200000Z"
            return [("%s-go-r%d" % (ts, i), v, "A") for i, v in enumerate(vals)]
        c = {"go": rows([0.1, 0.3], True) + rows([0.2, 0.4], False)}
        sp = [r for r in regime.condition_summary(c)
              if r["half"] == "__separation__"][0]["separation"]
        self.assertFalse(sp["disjoint"])
        self.assertIsNone(sp["higher"])

    def test_the_direction_of_separation_is_reported(self):
        """Which half is higher matters: removing a competing tenant making
        latency WORSE is a different finding from making it better."""
        def rows(vals, present):
            ts = "20261225T160000Z" if present else "20261225T200000Z"
            return [("%s-go-r%d" % (ts, i), v, "A") for i, v in enumerate(vals)]
        c = {"go": rows([0.5, 0.6], True) + rows([0.1, 0.2], False)}
        sp = [r for r in regime.condition_summary(c)
              if r["half"] == "__separation__"][0]["separation"]
        self.assertTrue(sp["disjoint"])
        self.assertEqual(sp["higher"], "present")

    def test_no_test_statistic_is_computed(self):
        """A p-value over a post-hoc boundary with a handful of runs either
        side is the calibrated-test claim 7.1 already withdrew."""
        import inspect
        src = inspect.getsource(regime.condition_summary)
        for bad in ("pvalue", "p_value", "ttest", "mannwhitney", "significan"):
            self.assertNotIn(bad, src.lower())

    def test_an_empty_half_is_omitted_rather_than_reported_as_zero(self):
        c = {"go": [("20261225T160000Z-go-a", 0.242262, "A")]}
        rows = regime.condition_summary(c)
        self.assertEqual(len(rows), 1)
        self.assertEqual(rows[0]["half"], "co_tenant_present")

    def test_the_report_says_the_split_is_post_hoc(self):
        import io
        buf = io.StringIO()
        regime.report(out=buf, corpus=records.CORPUS_DIAGNOSTIC)
        txt = buf.getvalue()
        self.assertIn("CO-TENANT CONDITION SPLIT", txt)
        self.assertIn("POST-HOC", txt)
        self.assertIn("VIOLATE", txt,
                      "the report must say which half violates the ratified "
                      "isolation condition")


class TheOutcomeIsDerivedNotAsserted(unittest.TestCase):
    """Protocol section 4's row must follow from the data, not from prose."""

    def _rows(self, verdicts):
        base = 1700000000
        return {"go": [("%s-go-r%d" % (
            datetime.datetime.fromtimestamp(base + i * 1800, datetime.timezone.utc)
            .strftime("%Y%m%dT%H%M%SZ"), i), 0.242262, v)
            for i, v in enumerate(verdicts)]}

    def test_too_few_transitions_is_not_established(self):
        got = regime.declared_outcome(self._rows(["A", "A", "A"]))
        self.assertEqual(got["outcome"], regime.OUTCOME_NOT_ESTABLISHED)
        self.assertEqual(got["counted_events"], 0)
        self.assertIn("fewer than", got["why"])

    def test_identifier_validated_is_never_returned(self):
        """It requires Phase 2b, which is gated. A function that could return
        it would let 2a close a gate it cannot reach."""
        for verdicts in (["A", "B", "A", "B", "A", "B", "A"],
                         ["A", "A"], ["A", "B", "A"]):
            got = regime.declared_outcome(self._rows(verdicts))
            self.assertNotEqual(got["outcome"], "IDENTIFIER VALIDATED")
            self.assertFalse(got["identifier_validated_reachable"])

    def test_enough_transitions_without_a_separator_is_still_candidate_only(self):
        got = regime.declared_outcome(
            self._rows(["A", "B", "A", "B", "A", "B", "A"]))
        self.assertGreaterEqual(got["counted_events"], 3)
        self.assertEqual(got["outcome"], regime.OUTCOME_CANDIDATE)
        self.assertEqual(got["separating_fields"], [],
                         "no environment series in the fixture, so no field "
                         "can separate")
        self.assertIn("no field separates", got["why"])

    def test_an_off_regime_run_is_counted_but_not_interpreted(self):
        clean = regime.declared_outcome(self._rows(["A", "A"]))
        self.assertEqual(clean["off_regime_runs"], 0)
        dirty = regime.declared_outcome(self._rows(["A", "INTERMEDIATE"]))
        self.assertEqual(dirty["off_regime_runs"], 1)
        # The count is reported; the inference is not drawn here, because a
        # Phase 2a run is not condition-identical to a historical level.
        self.assertTrue(dirty["off_regime_is_confounded"])

    def test_the_attempt_count_can_be_overridden(self):
        """Classified runs are the ADMISSIBLE ones; the budget counts every
        attempt, including those excluded from analysis."""
        got = regime.declared_outcome(self._rows(["A", "A"]), attempts=24)
        self.assertEqual(got["attempts"], 24)
        self.assertIn("24 attempt", got["why"])

    def test_the_report_publishes_the_outcome(self):
        import io
        buf = io.StringIO()
        regime.report(out=buf, corpus=records.CORPUS_DIAGNOSTIC)
        txt = buf.getvalue()
        self.assertIn("DECLARED OUTCOME", txt)
        self.assertIn("unreachable from Phase 2a", txt)


class AnOffRegimeVerdictIsNotEvidenceOnItsOwn(unittest.TestCase):
    """A Phase 2a run and a historical level are not condition-identical:
    every Phase 2a run declares `env-sampler-5s` and no historical run does.
    So an off-regime verdict has at least two explanations."""

    def test_the_sampler_is_confounded_with_the_campaign(self):
        """The fact that makes the caveat necessary, asserted against the
        committed records rather than stated."""
        with_s, hist_with = 0, 0
        for rid in records.all_run_ids():
            rec = records._run_record(rid)
            if "env-sampler-5s" in str(rec.get("conditions", "")):
                with_s += 1
                if rid < "20261225":
                    hist_with += 1
        self.assertGreater(with_s, 0, "no run declares the sampler")
        self.assertEqual(
            hist_with, 0,
            "a historical run declaring the sampler would BREAK the confound "
            "-- and would also mean the comparability caveat can be dropped")

    def test_the_outcome_does_not_claim_the_model_is_inadequate(self):
        got = regime.declared_outcome({"go": [
            ("20261225T160000Z-go-a", 0.242262, "A"),
            ("20261225T163000Z-go-b", 0.3, "INTERMEDIATE")]})
        self.assertEqual(got["off_regime_runs"], 1)
        self.assertTrue(got["off_regime_is_confounded"])
        self.assertNotIn("two_level_model_adequate", got,
                         "the bare adequacy claim was removed; an off-regime "
                         "verdict is reported, not interpreted")

    def test_the_spread_comparison_restricts_both_sides_to_one_regime(self):
        """The check that would have caught the withdrawn 2.56x claim. The
        historical group is SELECTED within regime A, so comparing it to an
        unselected mixture inflates the ratio automatically."""
        for rt in ("go", "python"):
            d = regime.dispersion_check(rt)
            if d is None:
                self.skipTest("corpus too small")
            if d["dispersion_ratio"] is None:
                continue
            self.assertLessEqual(
                d["n_phase2a_regime_a"], d["n_phase2a_all"],
                "the like-for-like group must be a SUBSET of all attempts")
            # The mixture ratio must be carried under a name that says it is
            # not comparable, so it cannot be quoted as if it were.
            self.assertIn("mixture_ratio_NOT_COMPARABLE", d)
            self.assertIsNot(d["dispersion_ratio"],
                             d["mixture_ratio_NOT_COMPARABLE"])

    def test_a_ratio_is_refused_below_four_runs(self):
        """A range over two observations is not an estimate of a spread: its
        relative SD is ~0.76 against ~0.19 at n=22."""
        d = regime.dispersion_check("python")
        if d is None:
            self.skipTest("corpus too small")
        if d["n_phase2a_regime_a"] < 4:
            self.assertIsNone(
                d["dispersion_ratio"],
                "a ratio was reported on %d run(s); below 4 it is noise with "
                "a number on it" % d["n_phase2a_regime_a"])

    def test_the_tolerance_is_shown_not_to_reject_the_historical_runs(self):
        """If it rejected some, the off-regime rate would be the threshold's
        doing. It rejects none, which is what makes the comparison the
        suspect half."""
        for rt in ("go", "python"):
            d = regime.dispersion_check(rt)
            if d is None:
                self.skipTest("corpus too small")
            self.assertEqual(
                d["historical_runs_the_tolerance_rejects"], 0,
                "%s: the tolerance rejects %d of its own 22 historical runs, "
                "so it is mis-scaled and the off-regime rate is an artifact"
                % (rt, d["historical_runs_the_tolerance_rejects"]))

    def test_the_report_publishes_the_comparability_caveat(self):
        import io
        buf = io.StringIO()
        regime.report(out=buf, corpus=records.CORPUS_DIAGNOSTIC)
        txt = buf.getvalue()
        self.assertIn("COMPARABILITY", txt)
        self.assertIn("env-sampler-5s", txt)
        self.assertIn("not interpreted", txt)

    def test_a_too_small_corpus_returns_none_rather_than_a_figure(self):
        self.assertIsNone(regime.dispersion_check("java"))


class TheUncertaintyProcedureIsExactAndValidated(unittest.TestCase):
    """O1. The twelve moving-block bootstrap intervals were withdrawn: with
    L=20 on a 15-sample segment the resampler returned the segment unchanged
    on every replicate. The replacement does not resample."""

    def test_it_reproduces_the_projects_own_zero_event_figures(self):
        """The validation report publishes 9.81% at n=29 and 7.78% at n=37
        from `1 - alpha**(1/n)`. An independent implementation must agree,
        or one of the two is wrong."""
        for n, want in ((29, 0.09814), (37, 0.07777)):
            _, hi = regime.exact_interval(0, n, alpha=0.10)
            self.assertAlmostEqual(hi, want, places=5, msg="n=%d" % n)
            self.assertAlmostEqual(hi, 1 - 0.05 ** (1.0 / n), places=9)

    def test_zero_and_full_counts_are_one_sided(self):
        lo, hi = regime.exact_interval(0, 100)
        self.assertEqual(lo, 0.0, "no events gives no positive lower bound")
        self.assertGreater(hi, 0.0)
        lo, hi = regime.exact_interval(100, 100)
        self.assertEqual(hi, 1.0)
        self.assertLess(lo, 1.0)

    def test_the_interval_contains_the_estimate_and_narrows_with_n(self):
        prev = None
        for n in (100, 1000, 10000):
            k = int(round(0.95 * n))
            lo, hi = regime.exact_interval(k, n)
            self.assertLessEqual(lo, k / n)
            self.assertGreaterEqual(hi, k / n)
            width = hi - lo
            if prev is not None:
                self.assertLess(width, prev, "more data must narrow it")
            prev = width

    def test_it_needs_no_block_length(self):
        """The point of the replacement: no resampling parameter can be set
        wrongly, because there is no resampling."""
        import inspect
        src = inspect.getsource(regime.exact_interval)
        for bad in ("block", "resample", "bootstrap", "random"):
            self.assertNotIn(bad, src.lower())

    def test_an_empty_window_is_refused_not_defaulted(self):
        with self.assertRaises(ValueError):
            regime.exact_interval(0, 0)

    def test_the_crossing_margin_is_robust_to_the_sampling_error(self):
        """The conclusion that go's step needs a real distributional change
        holds only if the required crossing is large against the interval."""
        trace = {"total": 1799.0, "buckets": {"250": 1795.0}}
        m = regime.crossing_margin(trace)
        width = m["ci"][1] - m["ci"][0]
        self.assertGreater(
            m["must_cross"], 5 * width,
            "the required crossing (%.5f) must exceed the sampling error "
            "(%.5f) by a wide margin, or the inference is not supported"
            % (m["must_cross"], width))

    def test_the_margin_is_none_when_the_boundary_is_absent(self):
        self.assertIsNone(regime.crossing_margin({"total": 0, "buckets": {}}))
        self.assertIsNone(
            regime.crossing_margin({"total": 10, "buckets": {"500": 9}}))

    def test_a_window_already_past_the_boundary_needs_no_crossing(self):
        m = regime.crossing_margin({"total": 1000.0, "buckets": {"250": 900.0}})
        self.assertEqual(m["must_cross"], 0.0,
                         "at p=0.90 the 95th percentile is already above the "
                         "boundary, so nothing needs to cross")


class ASmokeTestIsNotCampaignData(unittest.TestCase):
    """Story 10.4b. A smoke test run before the campaign declares
    `regime-diagnostic`, so it is in the diagnostic CORPUS. It is not a
    scheduled attempt and contaminated every campaign figure: 25 runs for 24,
    a 13th go run where 12 were scheduled, and a 10th transition."""

    def test_the_committed_smoke_test_is_excluded(self):
        ids = {rt: set(v) for rt, v in records.campaign_runs().items()}
        self.assertNotIn("20261225T160146Z-go-validation-r100",
                         ids.get("go", set()))

    def test_the_scheduled_counts_are_twelve_and_twelve(self):
        c = records.campaign_runs()
        self.assertEqual(len(c.get("go", [])), 12)
        self.assertEqual(len(c.get("python", [])), 12)

    def test_the_exclusion_carries_its_reason(self):
        """An exclusion no document records is the contamination from the
        other side."""
        off = records.campaign_excluded()
        rows = [r for rows in off.values() for r in rows]
        self.assertTrue(any("160146Z" in rid for rid, _ in rows))
        why = [w for rid, w in rows if "160146Z" in rid][0]
        self.assertIn("phase-2a", why)

    def test_the_real_smoke_record_contains_the_campaign_substring(self):
        """Context for the discriminating case below: `phase-2a-smoke`
        really does contain `phase-2a`, so the trap is reachable.

        This alone does NOT prove token matching is what excludes it -- the
        committed smoke record carries no `attempt-N` either, so it is
        excluded twice over. The next test isolates the token rule."""
        rec = records.read_run("20261225T160146Z-go-validation-r100")
        self.assertIsNotNone(rec)
        self.assertIn("phase-2a", str(rec.get("conditions", "")))
        self.assertIsNone(records.campaign_attempt(rec))

    def test_the_token_rule_is_what_excludes_a_smoke_test(self):
        """The discriminating case. A record carrying BOTH the smoke token
        and an attempt number is excluded ONLY by exact-token matching: a
        substring test sees `phase-2a` inside `phase-2a-smoke` and admits it.

        Written this way because the first version of this test asserted the
        real record and passed with substring matching restored -- that
        record has no `attempt-N`, so the missing number excluded it and the
        token rule was never exercised."""
        smoke = {"conditions": "regime-diagnostic,phase-2a-smoke,attempt-1"}
        self.assertIsNone(
            records.campaign_attempt(smoke),
            "a substring test admits this; only whole-token matching "
            "rejects it")
        # And the rule is not merely rejecting everything that mentions
        # smoke: the genuine token still resolves.
        real = {"conditions": "regime-diagnostic,phase-2a,attempt-1"}
        self.assertEqual(records.campaign_attempt(real), 1)

    def test_an_attempt_without_the_campaign_token_is_not_scheduled(self):
        self.assertIsNone(records.campaign_attempt(
            {"conditions": "regime-diagnostic,attempt-3"}))

    def test_the_campaign_token_without_an_attempt_is_not_scheduled(self):
        self.assertIsNone(records.campaign_attempt(
            {"conditions": "regime-diagnostic,phase-2a"}))

    def test_a_scheduled_attempt_resolves_to_its_number(self):
        self.assertEqual(records.campaign_attempt(
            {"conditions": "phase-2a,attempt-17"}), 17)

    def test_a_non_numeric_attempt_is_refused(self):
        self.assertIsNone(records.campaign_attempt(
            {"conditions": "phase-2a,attempt-final"}))

    def test_the_campaign_is_ordered_by_attempt_not_by_id(self):
        """Attempt order and lexical id order agree today. They would not if
        a run were re-recorded, so the sort key is asserted directly."""
        ids = records.campaign_runs(runtime="go")
        nums = [records.campaign_attempt(records.read_run(r)) for r in ids]
        self.assertEqual(nums, sorted(nums))


class TheCampaignDriverReportsItsOwnCampaign(unittest.TestCase):
    """The driver ended by running `regime.py` with no --diagnostic, so its
    final report analysed the historical CLEAN corpus -- a different set of
    runs than the campaign it had just produced."""

    def _driver(self):
        p = os.path.join(os.path.dirname(os.path.abspath(__file__)),
                         "run-regime-campaign.sh")
        with open(p) as fh:
            return fh.read()

    def test_the_final_report_selects_the_diagnostic_corpus(self):
        lines = [l for l in self._driver().splitlines()
                 if "regime.py" in l and not l.strip().startswith("#")]
        self.assertTrue(lines, "the driver no longer calls regime.py")
        for l in lines:
            self.assertIn("--diagnostic", l,
                          "the driver's final report would analyse the "
                          "historical clean corpus: %s" % l.strip())

    def test_the_two_corpora_actually_differ(self):
        """Guards against the flag becoming a no-op: if clean and diagnostic
        ever selected the same runs, the assertion above would pass while
        meaning nothing."""
        clean = records.admissible_runs(records.CORPUS_CLEAN, "go")
        diag = records.campaign_runs(runtime="go")
        self.assertNotEqual(set(clean), set(diag))


class TheRoutingIsCentralised(unittest.TestCase):

    def test_the_diagnostic_corpus_routes_to_the_campaign(self):
        self.assertEqual(regime.corpus_runs(records.CORPUS_DIAGNOSTIC, "go"),
                         records.campaign_runs(runtime="go"))

    def test_a_non_diagnostic_corpus_is_untouched(self):
        self.assertEqual(regime.corpus_runs(records.CORPUS_CLEAN, "go"),
                         records.admissible_runs(records.CORPUS_CLEAN, "go"))

    def test_no_test_fixture_reaches_past_the_router_either(self):
        """The suite forbade this in regime.py and did it twice itself, so
        two fixtures still had the smoke test in their input."""
        p = os.path.abspath(__file__)
        with open(p) as fh:
            lines = fh.readlines()
        needle = "admissible_runs(records.CORPUS_DIAGNOSTIC"
        bad = [n for n, l in enumerate(lines, 1)
               if needle in l and not l.lstrip().startswith("#")
               and "needle" not in l]
        self.assertEqual(bad, [],
                         "test fixture(s) select the diagnostic corpus "
                         "directly instead of campaign_runs: lines %s" % bad)

    def test_every_campaign_figure_comes_through_the_router(self):
        """A call site reaching past corpus_runs is how this broke: three did
        and all three inherited the smoke test."""
        import inspect
        src = inspect.getsource(regime)
        body = src.split("def corpus_runs", 1)[1].split("\ndef ", 1)[1]
        self.assertNotIn("records.admissible_runs(corpus", body,
                         "a consumer takes `corpus` straight to "
                         "admissible_runs, bypassing the campaign narrowing")


class TheDriverAndTheSelectorAgreeOnTheTokens(unittest.TestCase):
    """The driver writes the campaign tokens; records.campaign_attempt reads
    them. They are two hand-written copies of the same two strings and
    nothing held them together.

    Change `phase-2a` to `phase2a` in the driver, or drop `attempt-N`, and
    every future run declares `regime-diagnostic` without the campaign
    tokens: campaign_runs returns an empty set and campaign_excluded lists
    them all as off-schedule. No existing test notices, because they all
    read the 24 ALREADY COMMITTED records, which keep their correct tokens
    forever.
    """

    def _conds_literal(self):
        p = os.path.join(os.path.dirname(os.path.abspath(__file__)),
                         "run-regime-campaign.sh")
        with open(p) as fh:
            for line in fh:
                t = line.strip()
                if t.startswith("conds=") and "attempt-" in t:
                    return t.split("=", 1)[1].strip('"')
        self.fail("the driver declares no conds line carrying an attempt")

    def test_the_driver_emits_what_the_selector_accepts(self):
        raw = self._conds_literal()
        # Substitute the shell expansions the driver fills in at runtime.
        conds = (raw.replace("${PLAN_HASH:0:12}", "b080e05fda96")
                    .replace("${SESSION}", "2")
                    .replace("${attempt}", "7"))
        self.assertEqual(
            records.campaign_attempt({"conditions": conds}), 7,
            "the driver's condition string is NOT accepted as a scheduled "
            "attempt by the selector that reads it: %r" % conds)

    def test_the_driver_declares_the_corpus_marker_too(self):
        """Without it the run is not even in the diagnostic corpus, so the
        campaign selector never sees it."""
        conds = self._conds_literal()
        self.assertIn("regime-diagnostic", conds)

    def test_the_substitution_is_what_makes_the_case_meaningful(self):
        """Guards the test above: if the expansions stopped being
        substituted, `attempt-${attempt}` would not parse as a number and
        the case would fail for the wrong reason rather than passing
        vacuously."""
        raw = self._conds_literal()
        self.assertIn("${attempt}", raw)
        self.assertIsNone(records.campaign_attempt({"conditions": raw}),
                          "an unsubstituted literal must NOT resolve")


class ThePublishedCampaignFiguresArePinned(unittest.TestCase):
    """The figures two committed documents state, read out of the committed
    records rather than recomputed in prose.

    Why this exists: every other case graded transition counting and outcome
    derivation on hand-built fixtures, so the CAMPAIGN's own numbers were
    asserted nowhere. Widening the counted rule by one token -- treating
    INTERMEDIATE as a known regime, which the three go INTERMEDIATE runs
    invite -- moves the published result from
    "9 recorded, 0 counted / NOT ESTABLISHED" to
    "9 recorded, 6 counted / CANDIDATE ONLY" with the whole suite green.
    That is the accepted outcome of the story flipping silently.

    RAISING ANY FIGURE HERE IS A DELIBERATE ACT: it contradicts
    `stories/4b-...md` section "Phase 2a result" and `sprint-status.yaml`,
    and both must change with it.
    """

    def setUp(self):
        self.classified = regime.collect(corpus=records.CORPUS_DIAGNOSTIC)

    def test_the_scheduled_set_is_twelve_per_runtime(self):
        self.assertEqual(
            {rt: len(rows) for rt, rows in self.classified.items()},
            {"go": 12, "python": 12})

    def test_nine_transitions_are_recorded_and_none_is_counted(self):
        found, events = regime.transitions(self.classified)
        self.assertEqual(len(found), 9, "the published count is 9 recorded")
        self.assertEqual(
            len(events), 0,
            "the published count is 0 counted host events; a non-zero value "
            "here contradicts the story and the sprint tracker")

    def test_the_derived_outcome_is_not_established(self):
        got = regime.declared_outcome(self.classified)
        self.assertEqual(got["outcome"], regime.OUTCOME_NOT_ESTABLISHED)
        self.assertEqual(got["counted_events"], 0)
        self.assertEqual(got["attempts"], 24)

    def test_no_run_reached_regime_b(self):
        """The substantive finding. If any run ever classifies B, the
        story's central claim is false and must be rewritten."""
        regs = [reg for rows in self.classified.values()
                for _, _, reg in rows]
        self.assertNotIn(regime.REGIME_B, regs,
                         "a Phase 2a run now classifies as regime B; the "
                         "story claims none does")

    def test_the_verdict_tally_is_what_both_documents_state(self):
        tally = {}
        for rt, rows in self.classified.items():
            for _, _, reg in rows:
                tally[(rt, reg)] = tally.get((rt, reg), 0) + 1
        self.assertEqual(tally.get(("go", regime.REGIME_A)), 9)
        self.assertEqual(tally.get(("go", regime.INTERMEDIATE)), 3)
        self.assertEqual(tally.get(("python", regime.REGIME_A)), 5)
        self.assertEqual(tally.get(("python", regime.INTERMEDIATE)), 6)
        self.assertEqual(tally.get(("python", regime.UNSEEN)), 1)

    def test_an_intermediate_transition_is_recorded_and_not_counted(self):
        """The exact widening that flips the outcome, asserted directly on
        the committed data rather than on a fixture: every one of the nine
        recorded transitions touches an off-regime verdict, which is why the
        counted total is zero."""
        found, _ = regime.transitions(self.classified)
        self.assertTrue(found)
        for t in found:
            self.assertFalse(
                t["counted"],
                "transition %s->%s is counted; only A<->B may be"
                % (t["from"], t["to"]))
            self.assertTrue(
                t["from"] in regime.NOT_A_KNOWN_REGIME
                or t["to"] in regime.NOT_A_KNOWN_REGIME,
                "a transition between two known regimes exists and is not "
                "counted -- that is a different defect")


class TheStoppingRuleIsEvaluatedNotImputed(unittest.TestCase):
    """The driver's stopping rule wrapped its evaluation in
    `try/except: print(0)` AND `2>/dev/null || echo 0`. The snippet unpacked
    three values from a two-value return, so every evaluation of the
    2026-12-25 campaign raised ValueError and logged
    "counted host transitions so far: 0" as if it were a reading. The rule
    could not fire for 24 attempts.

    The outcome is unaffected -- the independent final analysis computes a
    genuine 0, because regime B was never reached -- but a masked crash is
    not a measurement, and this is the imputation the rest of the story
    forbids outright.
    """

    def _driver(self):
        p = os.path.join(os.path.dirname(os.path.abspath(__file__)),
                         "run-regime-campaign.sh")
        with open(p) as fh:
            return fh.read()

    def _stopping_block(self):
        """The stopping rule's own lines, comments stripped.

        Comments are stripped because this test's OWN explanatory comment in
        the driver names the masks it forbids, and the first version matched
        that comment and failed on a correct driver.
        """
        src = self._driver()
        start = src.index("transitions=$(python3 -c '")
        # Searched FROM start: the explanatory comment above the rule also
        # contains this phrase, and searching from 0 found the comment,
        # giving an empty block that silently matched nothing.
        end = src.index("counted host transitions so far", start)
        block = src[start:end]
        assert block.strip(), "the stopping-rule block came out empty"
        return "\n".join(l for l in block.split("\n")
                          if not l.strip().startswith("#"))

    def test_the_driver_does_not_swallow_the_evaluation(self):
        block = self._stopping_block()
        for bad in ("except Exception:", "2>/dev" + "/null", "|| echo 0"):
            self.assertNotIn(
                bad, block,
                "the stopping rule's evaluation is masked by %r, which "
                "turns a crash into a count" % bad)

    def test_the_snippet_the_driver_runs_actually_runs(self):
        """The defect was an arity mismatch invisible behind the mask, so
        the snippet is EXECUTED here rather than pattern-matched.

        Anchored on the stopping rule's own assignment: the driver has an
        earlier `python3 -c` for the plan hash, and taking the first match
        ran that one instead.
        """
        block = self._stopping_block()
        snippet = block.split("python3 -c '", 1)[1].split("'", 1)[0]
        self.assertIn("regime.transitions", snippet)
        ns = {}
        # The snippet's whole job is to print a count, so its stdout is
        # captured rather than leaked into the suite's output.
        buf = io.StringIO()
        with contextlib.redirect_stdout(buf):
            exec(compile(snippet, "<driver-snippet>", "exec"), ns)
        self.assertRegex(
            buf.getvalue().strip(), r"^\d+$",
            "the driver's snippet must print a bare count; it printed %r"
            % buf.getvalue())

    def test_transitions_returns_exactly_two_values(self):
        """What the arity mismatch was about. Pinned so a future change to
        the return shape fails here rather than in a masked subprocess."""
        got = regime.transitions({"go": []})
        self.assertEqual(len(got), 2)


class TheToolsLeakNoHandles(unittest.TestCase):
    """A ResourceWarning in a gate's output trains readers to ignore the
    output. It also means a long analysis run can exhaust file descriptors.

    Checked by SOURCE rather than by running under -W error, because the
    suite cannot re-run itself: a bare `open(...)` whose result is read and
    dropped is the pattern that produced 108 of them.
    """

    HERE = os.path.dirname(os.path.abspath(__file__))
    TOOLS = ("regime.py", "records.py", "campaign_ledger.py",
             "test_regime.py", "test_records.py", "test_campaign_ledger.py",
             "test_validation_plan.py")

    def test_no_tool_opens_a_file_without_closing_it(self):
        import re
        # `open(...)` NOT preceded by `with ` and immediately consumed:
        # .read(), .readlines(), or iterated in a for/comprehension.
        bad = re.compile(
            r"(?<!with )\bopen\([^()]*\)\s*\.(read|readlines)\(|"
            r"\bin open\(|"
            r"for [a-z_]+ in open\(")
        offenders = []
        for name in self.TOOLS:
            path = os.path.join(self.HERE, name)
            if not os.path.isfile(path):
                continue
            with open(path) as fh:
                for n, line in enumerate(fh, 1):
                    if line.lstrip().startswith("#"):
                        continue
                    if bad.search(line):
                        offenders.append("%s:%d %s" % (name, n, line.strip()))
        self.assertEqual(offenders, [],
                         "unclosed file handle(s):\n  " +
                         "\n  ".join(offenders))

    def test_the_check_detects_the_pattern_it_is_written_for(self):
        """Proves the regex bites: the guard above is only worth having if
        it would have caught the real offenders."""
        import re
        bad = re.compile(
            r"(?<!with )\bopen\([^()]*\)\s*\.(read|readlines)\(|"
            r"\bin open\(|"
            r"for [a-z_]+ in open\(")
        o = "open(path)"
        for sample in ("    src = %s.read()" % o,
                       "    rows = [l for l in %s]" % o,
                       "    for line in %s:" % o):
            self.assertTrue(bad.search(sample), "missed: %s" % sample)
        for ok in ('    with open(path) as fh:',
                   '        body = fh.read()'):
            self.assertFalse(bad.search(ok), "false positive: %s" % ok)

    def test_no_tool_uses_a_deprecated_datetime_constructor(self):
        offenders = []
        for name in self.TOOLS:
            path = os.path.join(self.HERE, name)
            if not os.path.isfile(path):
                continue
            with open(path) as fh:
                for n, line in enumerate(fh, 1):
                    needles = ("utc" + "now(", "utc" + "fromtimestamp(")
                    if any(nd in line for nd in needles):
                        offenders.append("%s:%d" % (name, n))
        self.assertEqual(offenders, [],
                         "deprecated naive-UTC constructor(s): %s"
                         % ", ".join(offenders))


if __name__ == "__main__":
    unittest.main(verbosity=2)
