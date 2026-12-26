#!/usr/bin/env python3
"""Grades `estimator.py`: the arithmetic against series whose answers are
known in closed form, every declared refusal, and the report against the
committed coverage records.

The coverage campaign itself is NOT re-run here -- `--measure` takes about an
hour -- so what is graded is the arithmetic that produces a coverage figure
and the consistency of the committed records with the rendered document. That
split is `profiles/characterize.py`'s, for the same reason.
"""

import json
import math
import os
import statistics
import subprocess
import sys
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)
import estimator  # noqa: E402
import records  # noqa: E402
import validation_plan  # noqa: E402
import witness  # noqa: E402

RAISED = set()
_real_refusal_init = estimator.Refusal.__init__


def _tracking_init(self, key, detail=""):
    RAISED.add(key)
    _real_refusal_init(self, key, detail)


estimator.Refusal.__init__ = _tracking_init


def tearDownModule():
    """Every declared refusal key must be raised by some case, and every key
    raised must be declared. Both directions: an undeclared key is a refusal
    no reader of REFUSAL_KEYS can discover, and a declared key nothing raises
    is a refusal that may not work."""
    declared = set(estimator.REFUSAL_KEYS)
    missing = sorted(declared - RAISED)
    undeclared = sorted(RAISED - declared)
    problems = []
    if missing:
        problems.append("declared but never raised by any case: %s" % missing)
    if undeclared:
        problems.append("raised but not in REFUSAL_KEYS: %s" % undeclared)
    if problems:
        raise AssertionError("; ".join(problems))


def ar1(phi, n, seed=1, scale=1.0):
    """An AR(1) series, whose integrated autocorrelation time is known in
    closed form: tau = (1 + phi) / (1 - phi)."""
    rng = estimator.LCG(seed)
    x, out = 0.0, []
    for _ in range(n):
        u = (rng.next_u32() / 2 ** 32) - 0.5
        x = phi * x + u
        out.append(x * scale)
    return out


class TheDecorrelationTimeIsMeasuredNotAsserted(unittest.TestCase):
    """tau is the one measurement both O1's block length and A13's n_eff
    reduce to, so it is graded against series whose answer is known."""

    def test_an_independent_series_has_tau_of_one(self):
        series = [(i * 37 % 101) / 101.0 for i in range(500)]
        self.assertAlmostEqual(estimator.integrated_time(series)["tau"], 1.0,
                               places=6)

    def test_an_ar1_series_recovers_its_closed_form_tau(self):
        """tau = (1 + phi) / (1 - phi). Checked at two values of phi so a
        constant that happened to match one of them fails the other."""
        for phi, want in ((0.8, 9.0), (0.5, 3.0)):
            got = estimator.integrated_time(ar1(phi, 4000, seed=11))["tau"]
            self.assertLess(
                abs(got - want) / want, 0.20,
                "phi=%s: tau measured %.3f against a closed form of %.1f"
                % (phi, got, want))

    def test_a_stronger_dependence_measures_a_longer_time(self):
        """The direction, independently of any one value."""
        weak = estimator.integrated_time(ar1(0.3, 4000, seed=5))["tau"]
        strong = estimator.integrated_time(ar1(0.9, 4000, seed=5))["tau"]
        self.assertLess(weak, strong)

    def test_the_autocorrelation_is_normalised_at_lag_zero(self):
        series = ar1(0.7, 600, seed=3)
        rho = estimator.autocorrelation(series, max_lag=5)
        self.assertLessEqual(abs(rho[0]), 1.0)
        self.assertGreater(rho[0], 0.5)

    def test_scaling_the_series_does_not_move_tau(self):
        """tau is a property of the dependence, not of the units -- the
        series here is a latency in ms and a figure that moved with the unit
        would be a figure about the unit."""
        base = ar1(0.75, 2000, seed=9)
        scaled = [x * 1000.0 for x in base]
        self.assertAlmostEqual(estimator.integrated_time(base)["tau"],
                               estimator.integrated_time(scaled)["tau"],
                               places=6)

    def test_a_flat_series_is_refused_rather_than_called_independent(self):
        with self.assertRaises(estimator.Refusal) as caught:
            estimator.integrated_time([0.5] * 100)
        self.assertEqual(caught.exception.key,
                         "a_series_has_no_variance_to_decorrelate")

    def test_a_one_sample_series_is_refused(self):
        with self.assertRaises(estimator.Refusal) as caught:
            estimator.autocorrelation([0.5])
        self.assertEqual(caught.exception.key,
                         "a_series_is_too_short_for_its_own_autocorrelation")

    def test_a_lag_window_too_short_for_the_decay_is_refused(self):
        """The hazard the refusal exists for: a window that ends while every
        rho is still positive. tau would then be a function of how far we
        looked rather than of the dependence, and the block length would
        inherit that. A strongly dependent series' ACF is positive well past
        lag 5, so asking inside that window must refuse.

        A monotone ramp does NOT exercise this -- its ACF crosses zero at
        long lag -- which is what the first version of this case got wrong."""
        series = ar1(0.9, 4000, seed=2)
        self.assertTrue(
            all(r > 0 for r in estimator.autocorrelation(series, max_lag=5)),
            "the fixture no longer has a wholly positive window at lag 5")
        with self.assertRaises(estimator.Refusal) as caught:
            estimator.integrated_time(series, max_lag=5)
        self.assertEqual(
            caught.exception.key,
            "an_autocorrelation_never_leaves_the_positive_sequence")

    def test_a_window_long_enough_for_the_decay_is_admitted(self):
        """The discriminating half: a refusal that fired on every window
        would pass the case above and make tau unobtainable."""
        series = ar1(0.9, 4000, seed=2)
        self.assertGreater(estimator.integrated_time(series)["tau"], 1.0)


class EffectiveSampleSizeIsTauReadTheOtherWay(unittest.TestCase):

    def test_n_eff_is_n_over_tau(self):
        series = ar1(0.8, 4000, seed=11)
        tau = estimator.integrated_time(series)["tau"]
        got = estimator.effective_sample_size(series, n=120)
        self.assertAlmostEqual(got["n_eff"], 120 / tau, places=9)

    def test_an_independent_series_is_worth_its_own_length(self):
        series = [(i * 37 % 101) / 101.0 for i in range(500)]
        self.assertAlmostEqual(
            estimator.effective_sample_size(series, n=50)["n_eff"], 50.0,
            places=4)

    def test_the_requirement_is_a13s_twenty(self):
        self.assertEqual(estimator.N_EFF_REQUIRED, 20)

    def test_the_requirement_verdict_follows_the_number(self):
        """Both directions, so a verdict hardcoded either way fails."""
        dependent = ar1(0.9, 4000, seed=2)
        self.assertFalse(
            estimator.effective_sample_size(dependent, n=15)
            ["meets_requirement"])
        independent = [(i * 37 % 101) / 101.0 for i in range(500)]
        self.assertTrue(
            estimator.effective_sample_size(independent, n=400)
            ["meets_requirement"])

    def test_the_samples_needed_figure_would_actually_meet_it(self):
        """Not merely reported: the figure is asserted sufficient."""
        series = ar1(0.85, 4000, seed=4)
        got = estimator.effective_sample_size(series, n=15)
        need = got["samples_needed_for_requirement"]
        self.assertGreaterEqual(
            estimator.effective_sample_size(series, n=need)["n_eff"],
            estimator.N_EFF_REQUIRED)

    def test_the_understatement_direction_is_published(self):
        """The truncation rule understates tau, so n_eff is an upper bound.
        A reader who does not know that reads a ceiling as a measurement."""
        got = estimator.effective_sample_size(ar1(0.8, 2000, seed=6), n=60)
        self.assertIn("UPPER", got["understates_tau"].upper())


class TheBlockLengthComesFromTheDecorrelationAndNothingElse(unittest.TestCase):

    def test_the_block_length_is_ceil_tau(self):
        series = ar1(0.8, 4000, seed=11)
        tau = estimator.integrated_time(series)["tau"]
        self.assertEqual(estimator.block_length(series)["block_length"],
                         math.ceil(tau))

    def test_a_block_longer_than_its_segment_is_refused(self):
        """O1's withdrawal, as code: the historical during segment is 15 and
        the measured block length exceeds it."""
        with self.assertRaises(estimator.Refusal) as caught:
            estimator.check_resamplable([0.1] * 15, 20, "during")
        self.assertEqual(caught.exception.key,
                         "a_block_is_longer_than_the_segment_it_resamples")

    def test_a_segment_with_too_few_blocks_is_refused(self):
        """Equal lengths are not the only degeneracy: a segment one sample
        longer than its block admits two starts and is still the segment
        repeated."""
        with self.assertRaises(estimator.Refusal) as caught:
            estimator.check_resamplable([0.1] * 16, 15, "during")
        self.assertEqual(caught.exception.key,
                         "a_segment_yields_too_few_blocks")

    def test_the_floor_admits_a_segment_one_block_past_it(self):
        """The discriminating half: a floor that refused everything would
        pass the two cases above and be useless."""
        n = 15 + estimator.MIN_BLOCKS - 1
        self.assertEqual(estimator.check_resamplable([0.1] * n, 15, "during"),
                         estimator.MIN_BLOCKS)

    def test_the_historical_segment_cannot_carry_an_interval(self):
        """The whole of O1's finding, asserted end to end on the real sizes:
        a block measured from a real control exceeds a 15-sample during
        segment, so `hl_interval` refuses rather than returning one."""
        series = ar1(0.9, 2000, seed=7)
        b = estimator.block_length(series)["block_length"]
        self.assertGreater(b, witness.DURING_SAMPLES)
        with self.assertRaises(estimator.Refusal) as caught:
            estimator.hl_interval([0.1] * 100, [0.1] * witness.DURING_SAMPLES,
                                  b, seed=1, replicates=5)
        self.assertEqual(caught.exception.key,
                         "a_block_is_longer_than_the_segment_it_resamples")


class TheIntervalBracketsWhatItShould(unittest.TestCase):

    def setUp(self):
        self.pre = ar1(0.6, 400, seed=21, scale=0.01)
        self.during = [x + 0.5 for x in ar1(0.6, 200, seed=22, scale=0.01)]

    def test_the_point_estimate_is_witness_hl_shift(self):
        iv = estimator.hl_interval(self.pre, self.during, 4, seed=1,
                                   replicates=40)
        self.assertEqual(iv["point"],
                         witness.hl_shift(self.pre, self.during))

    def test_an_additive_shift_passes_through_the_statistic_exactly(self):
        """The property the coverage check rests on: HL is a location
        estimator, so injecting a constant moves the estimate by exactly
        that constant. If this were only approximate, coverage of a known
        injected shift would not be a well-posed question."""
        raw = ar1(0.5, 60, seed=31, scale=0.01)
        pre = ar1(0.5, 100, seed=32, scale=0.01)
        base = witness.hl_shift(pre, raw)
        moved = witness.hl_shift(pre, [x + 0.25 for x in raw])
        self.assertAlmostEqual(moved - base, 0.25, places=12)

    def test_the_interval_contains_its_own_point_estimate(self):
        iv = estimator.hl_interval(self.pre, self.during, 4, seed=2,
                                   replicates=200)
        self.assertLessEqual(iv["lower"], iv["point"])
        self.assertLessEqual(iv["point"], iv["upper"])

    def test_the_same_seed_gives_the_same_interval(self):
        a = estimator.hl_interval(self.pre, self.during, 4, 5, replicates=50)
        b = estimator.hl_interval(self.pre, self.during, 4, 5, replicates=50)
        self.assertEqual((a["lower"], a["upper"]), (b["lower"], b["upper"]))

    def test_a_different_seed_gives_a_different_interval(self):
        """The discriminating half of determinism: identical output for every
        seed would also satisfy the case above."""
        a = estimator.hl_interval(self.pre, self.during, 4, 5, replicates=50)
        b = estimator.hl_interval(self.pre, self.during, 4, 6, replicates=50)
        self.assertNotEqual((a["lower"], a["upper"]), (b["lower"], b["upper"]))

    def test_a_confidence_outside_zero_to_one_is_refused(self):
        for bad in (0.0, 1.0, 1.5, -0.1):
            with self.assertRaises(estimator.Refusal) as caught:
                estimator.hl_interval(self.pre, self.during, 4, 1,
                                      replicates=5, confidence=bad)
            self.assertEqual(caught.exception.key,
                             "a_confidence_is_not_a_probability")

    def test_a_wider_confidence_gives_a_wider_interval(self):
        narrow = estimator.hl_interval(self.pre, self.during, 4, 3,
                                       replicates=400, confidence=0.50)
        wide = estimator.hl_interval(self.pre, self.during, 4, 3,
                                     replicates=400, confidence=0.99)
        self.assertLess(narrow["upper"] - narrow["lower"],
                        wide["upper"] - wide["lower"])


class TheDriftTermIsTheDominantOne(unittest.TestCase):
    """The finding that decides which estimator O1 justifies."""

    def test_the_drift_sample_is_the_signed_sham_placement_set(self):
        """`witness.sham_placements` is the same placements with the sign
        taken off, so the two must agree in magnitude placement for
        placement -- a second placement rule would make F(R) and this
        interval disagree about which windows were compared."""
        series = ar1(0.7, 300, seed=41, scale=0.01)
        signed = estimator.drift_sample(series, 60, pre_n=100)
        absed = witness.sham_placements(series, pre_n=100, during_n=60)
        self.assertEqual([abs(x) for x in signed], absed)

    def test_a_series_too_short_for_a_placement_is_refused(self):
        with self.assertRaises(witness.Refusal) as caught:
            estimator.drift_sample([0.1] * 50, 60, pre_n=100)
        self.assertEqual(caught.exception.key,
                         "the_series_is_too_short_for_one_placement")

    def test_the_drift_term_widens_the_interval(self):
        """A drift draw is added to every replicate, so the interval can only
        get wider -- and must, or passing the sample changed nothing."""
        pre = ar1(0.6, 400, seed=51, scale=0.01)
        during = [x + 0.5 for x in ar1(0.6, 200, seed=52, scale=0.01)]
        drift = [0.3, -0.3, 0.25, -0.25, 0.2, -0.2]
        plain = estimator.hl_interval(pre, during, 4, 7, replicates=300)
        aware = estimator.hl_interval(pre, during, 4, 7, replicates=300,
                                      drift=drift)
        self.assertGreater(aware["upper"] - aware["lower"],
                           plain["upper"] - plain["lower"])
        self.assertTrue(aware["drift_aware"])
        self.assertFalse(plain["drift_aware"])

    def test_the_drift_term_is_recorded_as_used(self):
        pre = ar1(0.6, 200, seed=61, scale=0.01)
        during = ar1(0.6, 100, seed=62, scale=0.01)
        aware = estimator.hl_interval(pre, during, 4, 7, replicates=20,
                                      drift=[0.1, -0.1])
        self.assertEqual(aware["drift_draws"], 2)


class TheClopperPearsonIntervalIsExact(unittest.TestCase):

    def test_it_reproduces_a_published_interval(self):
        """k=5, n=10 at 95% is [0.187, 0.813] in every table of it."""
        got = estimator.clopper_pearson(5, 10)
        self.assertAlmostEqual(got["lower"], 0.187, places=3)
        self.assertAlmostEqual(got["upper"], 0.813, places=3)

    def test_the_lower_end_is_below_the_upper_end(self):
        """The first draft bisected the wrong way and returned lower=1.0 with
        upper=0.491, which every other case here passed."""
        for k, n in ((0, 10), (1, 10), (5, 10), (9, 10), (10, 10),
                     (190, 200), (200, 200)):
            got = estimator.clopper_pearson(k, n)
            self.assertLessEqual(got["lower"], got["upper"],
                                 "k=%d n=%d inverted" % (k, n))
            self.assertLessEqual(got["lower"], got["point"])
            self.assertLessEqual(got["point"], got["upper"])

    def test_the_ends_are_pinned_at_the_degenerate_outcomes(self):
        self.assertEqual(estimator.clopper_pearson(0, 20)["lower"], 0.0)
        self.assertEqual(estimator.clopper_pearson(20, 20)["upper"], 1.0)

    def test_it_agrees_with_the_registered_plans_own_zero_event_bound(self):
        """`validation_plan.exact_upper_bound` is the closed form of this
        same end at zero events -- one-sided, so the two agree when this
        two-sided interval is asked at the matching level. Tying them
        together is what stops a second, differently-wrong bound from
        shipping beside the one already in the registered plan."""
        n = 29
        two_sided = estimator.clopper_pearson(0, n, confidence=0.95)["upper"]
        one_sided = validation_plan.exact_upper_bound(n, confidence=0.975)
        self.assertAlmostEqual(two_sided, one_sided, places=9)

    def test_more_trials_narrow_the_interval(self):
        wide = estimator.clopper_pearson(19, 20)
        narrow = estimator.clopper_pearson(190, 200)
        self.assertLess(narrow["upper"] - narrow["lower"],
                        wide["upper"] - wide["lower"])

    def test_an_impossible_outcome_is_refused(self):
        for k, n in ((5, 4), (-1, 10), (0, 0)):
            with self.assertRaises(estimator.Refusal) as caught:
                estimator.clopper_pearson(k, n)
            self.assertEqual(
                caught.exception.key,
                "a_bound_was_asked_for_more_events_than_trials")

    def test_a_confidence_outside_zero_to_one_is_refused(self):
        with self.assertRaises(estimator.Refusal) as caught:
            estimator.clopper_pearson(5, 10, confidence=1.0)
        self.assertEqual(caught.exception.key,
                         "a_confidence_is_not_a_probability")


class TheCoverageCheckIsWellPosed(unittest.TestCase):
    """Graded on synthetic series, cheaply: the real campaign is `--measure`."""

    def test_a_known_shift_is_covered_on_an_undrifting_series(self):
        """The sanity direction. On a series with no between-window drift the
        within-placement interval should cover the injected shift at about
        the nominal rate -- if it did not, the arithmetic would be wrong
        before any real series was involved."""
        series = ar1(0.5, 600, seed=71, scale=0.001)
        got = estimator.coverage(series, 60, 0.05, 4, seed=3, pre_n=100,
                                 trials=30, replicates=120)
        self.assertGreater(got["coverage"], 0.80)

    def test_the_coverage_fraction_is_the_counted_one(self):
        got = estimator.coverage(ar1(0.5, 600, seed=72, scale=0.001), 60,
                                 0.05, 4, seed=4, pre_n=100, trials=25,
                                 replicates=60)
        self.assertEqual(got["coverage"], got["covered"] / got["trials"])

    def test_the_drift_arm_is_absent_unless_a_drift_sample_is_given(self):
        got = estimator.coverage(ar1(0.5, 600, seed=73, scale=0.001), 60,
                                 0.05, 4, seed=5, pre_n=100, trials=10,
                                 replicates=40)
        self.assertIsNone(got["drift_aware"])

    def test_the_drift_arm_is_measured_when_one_is(self):
        series = ar1(0.5, 600, seed=74, scale=0.001)
        got = estimator.coverage(series, 60, 0.05, 4, seed=6, pre_n=100,
                                 trials=10, replicates=40,
                                 drift=[0.001, -0.001, 0.0005])
        self.assertIsNotNone(got["drift_aware"])
        self.assertEqual(got["drift_aware"]["drift_draws"], 3)
        self.assertGreaterEqual(got["drift_aware"]["median_width"],
                                got["median_width"])

    def test_a_series_too_short_for_a_placement_is_refused(self):
        with self.assertRaises(witness.Refusal) as caught:
            estimator.coverage([0.1] * 50, 60, 0.01, 4, seed=1, pre_n=100,
                               trials=2, replicates=2)
        self.assertEqual(caught.exception.key,
                         "the_series_is_too_short_for_one_placement")


class TheLcgIsPinnedToTheOneAlreadyDeclared(unittest.TestCase):

    def test_it_matches_gen_trace_s_own_stream(self):
        """Executed, not read: `trace-replay/gen-trace.py`'s class is run and
        1,000 draws are compared, exactly as `profiles/generate.py` pins its
        own copy. A re-declared stream that drifted would make a committed
        coverage record unreproducible."""
        path = os.path.join(os.path.dirname(HERE), "trace-replay",
                            "gen-trace.py")
        if not os.path.exists(path):
            self.skipTest("gen-trace.py not present")
        ns = {"__name__": "_pinned_gen_trace"}
        with open(path) as fh:
            src = fh.read()
        exec(compile(src, path, "exec"), ns)  # noqa: S102
        theirs = ns["LCG"](12345)
        mine = estimator.LCG(12345)
        for i in range(1000):
            self.assertEqual(mine.next_u32(), theirs.next_u32(),
                             "the two LCG streams diverge at draw %d" % i)

    def test_below_is_within_range_and_uses_the_whole_of_it(self):
        rng = estimator.LCG(99)
        seen = set()
        for _ in range(4000):
            v = rng.below(7)
            self.assertTrue(0 <= v < 7)
            seen.add(v)
        self.assertEqual(seen, set(range(7)))

    def test_below_zero_is_not_a_range(self):
        with self.assertRaises(ValueError):
            estimator.LCG(1).below(0)


class ThisModuleDoesNotCollideWithTheOtherCoverageTool(unittest.TestCase):
    """`coverage.py` answers O1 for a different interval. The two must stay
    distinguishable: a records directory that shadowed that module would make
    `import coverage` resolve to a folder of JSON."""

    def test_the_records_directory_does_not_shadow_the_coverage_module(self):
        import coverage as other
        self.assertTrue(hasattr(other, "measured_coverage"))
        self.assertNotEqual(
            os.path.basename(estimator.COVERAGE.rstrip(os.sep)), "coverage")

    def test_the_two_tools_are_about_two_different_intervals(self):
        """Read out of the shipped docstrings, so a later edit that made one
        claim to supersede the other fails here."""
        self.assertIn("DELIVERED EFFECT", estimator.__doc__)
        self.assertIn("neither supersedes the other", estimator.__doc__)


class AMissingRecordIsRefused(unittest.TestCase):
    """Its own class, because it must run whether or not the artifact is
    committed: as a case inside the artifact-dependent class below it was
    skipped on a fresh checkout and so never exercised the refusal it
    covers."""

    def test_a_missing_coverage_record_is_refused(self):
        real = estimator.COVERAGE
        estimator.COVERAGE = tempfile.mkdtemp()
        try:
            with self.assertRaises(estimator.Refusal) as caught:
                estimator.committed_coverage("go")
            self.assertEqual(caught.exception.key,
                             "a_coverage_record_is_missing_for_a_runtime")
        finally:
            estimator.COVERAGE = real

    def test_a_runtime_with_one_control_cannot_be_measured(self):
        """`measure` needs two controls for leave-one-control-out, and the
        same key reports that -- a single-control runtime has no honest
        campaign, not a smaller one."""
        real = witness._control_ids
        witness._control_ids = lambda rt: ["only-one"]
        try:
            with self.assertRaises(estimator.Refusal) as caught:
                estimator.measure("go")
            self.assertEqual(caught.exception.key,
                             "a_coverage_record_is_missing_for_a_runtime")
        finally:
            witness._control_ids = real


class TheCommittedRecordsAndTheReportAgree(unittest.TestCase):

    @classmethod
    def setUpClass(cls):
        if not os.path.exists(estimator.ARTIFACT):
            raise unittest.SkipTest("estimator.json not committed yet")
        cls.reg = estimator.committed()

    def test_every_runtime_has_a_committed_coverage_record(self):
        for rt in estimator.RUNTIMES:
            rec = estimator.committed_coverage(rt)
            self.assertEqual(rec["runtime"], rt)
            self.assertGreaterEqual(len(rec["controls"]), 2)

    def test_every_fold_derives_its_block_from_the_other_control(self):
        """Leave-one-control-out, read out of the committed records rather
        than trusted: a fold whose block length came from the series it was
        graded on would be tuned to its own test."""
        for rt in estimator.RUNTIMES:
            rec = estimator.committed_coverage(rt)
            for fold in rec["folds"]:
                self.assertNotIn(fold["coverage_measured_on"],
                                 fold["block_length_from"])
                for p in fold["points"]:
                    src = p.get("drift_sample_from")
                    if src is not None:
                        self.assertNotEqual(src,
                                            fold["coverage_measured_on"])

    def test_the_historical_during_length_is_on_the_ladder(self):
        """The record must carry the degeneracy as a measurement, not as
        prose, so the historical size has to be measured at."""
        self.assertIn(witness.DURING_SAMPLES, estimator.DURING_LADDER)
        for rt in estimator.RUNTIMES:
            rec = estimator.committed_coverage(rt)
            for fold in rec["folds"]:
                lengths = [p["during_n"] for p in fold["points"]]
                self.assertIn(witness.DURING_SAMPLES, lengths)

    def test_the_validated_lengths_follow_the_drift_aware_arm(self):
        """Recomputed from the committed points by an independent walk, not
        compared to the artifact's own summary of itself."""
        for rt in estimator.RUNTIMES:
            rec = estimator.committed_coverage(rt)
            per_fold = []
            for fold in rec["folds"]:
                ok = set()
                for p in fold["points"]:
                    if p.get("refused") is not None:
                        continue
                    aware = p.get("drift_aware")
                    # `at_least_nominal`, the CONSERVATIVE criterion, which
                    # is the declared rule. Spelled out here rather than
                    # taken from the tool, so a silent switch to the other
                    # criterion fails this case.
                    if aware and aware.get("at_least_nominal"):
                        ok.add(p["during_n"])
                per_fold.append(ok)
            want = sorted(set.intersection(*per_fold)) if per_fold else []
            self.assertEqual(
                self.reg["per_runtime"][rt]["validated_during_lengths"], want)

    def test_the_two_criteria_disagree_on_this_data(self):
        """Which criterion is load-bearing, proved rather than assumed: the
        calibrated one admits nothing on the committed records, so a tool
        using it would publish an empty validity domain. If the two ever
        agreed, the distinction the artifact rests on would be untestable
        here and this case says so."""
        calibrated_any = False
        conservative_any = False
        for rt in estimator.RUNTIMES:
            for fold in estimator.committed_coverage(rt)["folds"]:
                for p in fold["points"]:
                    a = p.get("drift_aware") or {}
                    calibrated_any |= bool(a.get("covers_nominal"))
                    conservative_any |= bool(a.get("at_least_nominal"))
        self.assertFalse(
            calibrated_any,
            "a point is now calibrated, so the artifact's claim that no "
            "length is calibrated is stale and must be regenerated")
        self.assertTrue(conservative_any)

    def test_no_length_is_published_as_calibrated(self):
        """The over-claim this whole distinction exists to prevent."""
        self.assertIn("CONSERVATIVE",
                      self.reg["coverage_check"]["two_criteria_reported"])
        self.assertIn(
            "not a 95% width",
            self.reg["coverage_check"]["what_conservative_does_not_license"])

    def test_a_length_validated_in_one_fold_only_is_not_validated(self):
        """The rule that makes two controls honest, proved on a constructed
        record rather than asserted: one fold covering and the other not must
        yield nothing."""
        rec = {"folds": [
            {"points": [{"during_n": 60, "refused": None,
                         "drift_aware": {"covers_nominal": True}}]},
            {"points": [{"during_n": 60, "refused": None,
                         "drift_aware": {"covers_nominal": False}}]},
        ]}
        self.assertEqual(estimator._validated_at(rec), [])

    def test_mmes_provisionality_travels_into_every_record(self):
        for rt in estimator.RUNTIMES:
            rec = estimator.committed_coverage(rt)
            self.assertTrue(rec["mme_is_provisional"])
            self.assertEqual(rec["mme_provisional_reason"],
                             witness.PROVISIONAL_REASON)

    def test_the_shift_is_one_mme_recomputed_from_witness(self):
        for rt in estimator.RUNTIMES:
            rec = estimator.committed_coverage(rt)
            self.assertAlmostEqual(
                rec["shift_ms"],
                estimator.COVERAGE_SHIFT_IN_MME * witness.mme(rt)["MME"],
                places=12)

    def test_the_o1_verdict_follows_the_measurements(self):
        st = self.reg["o1_status"]
        both = self.reg["validated_for_both_runtimes"]
        self.assertEqual(st["status"],
                         "RESOLVED, with a stated validity domain" if both
                         else "NOT RESOLVED")

    def test_nothing_historical_is_restored(self):
        st = self.reg["o1_status"]
        self.assertIn("withdrawn", st["what_this_does_not_restore"])
        self.assertIn(str(witness.DURING_SAMPLES),
                      st["what_this_does_not_restore"])

    def test_the_content_hash_recomputes(self):
        self.assertEqual(records.content_hash(self.reg),
                         self.reg["registration"]["content_sha256"])

    def test_the_document_is_what_the_tool_renders(self):
        with open(estimator.DOCUMENT) as fh:
            self.assertEqual(fh.read(), estimator.render(self.reg))

    def test_the_bare_gate_refuses_a_stale_document(self):
        with open(estimator.DOCUMENT) as fh:
            original = fh.read()
        try:
            with open(estimator.DOCUMENT, "w") as fh:
                fh.write(original.replace("Content hash", "Content hsah", 1))
            proc = subprocess.run(
                [sys.executable, os.path.join(HERE, "estimator.py")],
                capture_output=True, text=True)
            self.assertEqual(proc.returncode, 1)
            self.assertIn("--write", proc.stderr)
        finally:
            with open(estimator.DOCUMENT, "w") as fh:
                fh.write(original)

    def test_the_bare_gate_passes_unfalsified(self):
        """The discriminating half: a gate that always failed would pass the
        case above."""
        proc = subprocess.run(
            [sys.executable, os.path.join(HERE, "estimator.py")],
            capture_output=True, text=True)
        self.assertEqual(proc.returncode, 0, proc.stderr)
        self.assertIn("ok  estimator", proc.stdout)

    def test_every_published_figure_appears_in_the_document(self):
        """Computing a figure is not publishing it: each runtime's tau and
        the validated lengths must be readable in the rendered document."""
        with open(estimator.DOCUMENT) as fh:
            doc = fh.read()
        for rt in estimator.RUNTIMES:
            block = self.reg["per_runtime"][rt]
            for rid, d in block["decorrelation"].items():
                self.assertIn(rid, doc)
                self.assertIn("%.2f" % d["tau"], doc)

    def test_the_document_states_the_understatement_direction(self):
        with open(estimator.DOCUMENT) as fh:
            doc = fh.read()
        self.assertIn("UPPER bound", doc)


if __name__ == "__main__":
    unittest.main(verbosity=2)
