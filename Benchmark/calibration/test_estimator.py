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
import re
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
import regime  # noqa: E402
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


class TheSeparationDecisionIsTheShippedOne(unittest.TestCase):
    """`rungs` imports this module, so this module cannot import `rungs`.
    The disjointness construction is therefore repeated rather than called,
    and these cases are what hold the two copies together -- in the only
    direction the import graph allows."""

    PAIRS = (((1.0, 1.2), (2.9, 3.1)),      # clearly disjoint
             ((1.0, 3.0), (2.0, 4.0)),      # overlapping
             ((1.0, 3.0), (3.0, 5.0)),      # touching at an endpoint
             ((1.0, 5.0), (2.0, 3.0)))      # one wholly inside the other

    def test_the_construction_agrees_with_rungs_on_every_shape(self):
        import rungs
        for a, b in self.PAIRS:
            mine = regime.separates(
                {regime.REGIME_A: [a[0], a[1]],
                 regime.REGIME_B: [b[0], b[1]]},
                "delivered effect, MME units")["separates"]
            theirs = rungs.adjacent_overlaps([a, b])[0]["separates"]
            self.assertEqual(mine, theirs,
                             "the two constructions disagree on %r vs %r"
                             % (a, b))

    def test_the_shapes_discriminate(self):
        """A pin that answered the same way on every pair would hold nothing
        together. At least one pair must separate and at least one must
        not."""
        verdicts = {regime.separates(
            {regime.REGIME_A: [a[0], a[1]], regime.REGIME_B: [b[0], b[1]]},
            "x")["separates"] for a, b in self.PAIRS}
        self.assertEqual(verdicts, {True, False})

    def test_a_containment_is_not_a_separation(self):
        """The false positive `regime.separates` exists to prevent, asserted
        here because this module now depends on it."""
        self.assertFalse(regime.separates(
            {regime.REGIME_A: [1.0, 5.0], regime.REGIME_B: [2.0, 3.0]},
            "x")["separates"])


class TheStrengtheningArithmeticIsGraded(unittest.TestCase):

    def setUp(self):
        self.a = ar1(0.5, 400, seed=81, scale=0.001)
        self.b = ar1(0.5, 400, seed=82, scale=0.001)

    def test_identical_effects_are_rarely_separated(self):
        """The false-separation rate: two runs at the SAME setting must
        mostly NOT be declared apart. On series with no injected difference
        the rate must be low, or the decision rule invents rungs."""
        got = estimator.separation_errors(
            self.a, self.b, 60, 0.05, 0.05, 4, None, seed=5, pre_n=100,
            trials=30, replicates=80)
        self.assertLess(got["rate"], 0.5,
                        "two identical effects were separated %.0f%% of the "
                        "time" % (100 * got["rate"]))

    def test_far_apart_effects_are_usually_separated(self):
        """The discriminating half: a rule that never separates anything
        would pass the case above and detect nothing."""
        got = estimator.separation_errors(
            self.a, self.b, 60, 0.05, 0.50, 4, None, seed=5, pre_n=100,
            trials=30, replicates=80)
        self.assertGreater(got["rate"], 0.5)

    def test_the_rate_is_the_counted_fraction(self):
        got = estimator.separation_errors(
            self.a, self.b, 60, 0.05, 0.50, 4, None, seed=7, pre_n=100,
            trials=20, replicates=60)
        self.assertEqual(got["rate"], got["separated"] / got["trials"])

    def test_the_second_arms_own_data_is_read(self):
        """A rung comparison compares separate RUNS, so arm B's series must
        actually enter the answer. Proved by scaling arm B's variability by
        ten and requiring the interval widths to move: a function that built
        both arms from `series_a` would return the same widths.

        Asserted on WIDTH rather than on the separation count, because at
        equal shifts both counts are legitimately zero and comparing them
        proves nothing -- which is how the first version of this case passed
        while asserting 0 == 0."""
        wide_b = [x * 10.0 for x in self.b]
        base = estimator.separation_errors(
            self.a, self.b, 60, 0.05, 0.05, 4, None, seed=9, pre_n=100,
            trials=20, replicates=60)
        scaled = estimator.separation_errors(
            self.a, wide_b, 60, 0.05, 0.05, 4, None, seed=9, pre_n=100,
            trials=20, replicates=60)
        self.assertGreater(scaled["median_width"], base["median_width"] * 2,
                           "arm B's own variability did not reach the "
                           "intervals, so its series is not being read")

    def test_a_wider_second_arm_separates_less_often(self):
        """The consequence, in the direction that matters: a noisier run is
        HARDER to tell apart, never easier. A rule that got more confident as
        the data got worse would be the one error a separation verdict must
        not make."""
        noisy = [x * 20.0 for x in self.b]
        clean = estimator.separation_errors(
            self.a, self.b, 60, 0.05, 0.50, 4, None, seed=11, pre_n=100,
            trials=25, replicates=80)
        loud = estimator.separation_errors(
            self.a, noisy, 60, 0.05, 0.50, 4, None, seed=11, pre_n=100,
            trials=25, replicates=80)
        self.assertLessEqual(loud["rate"], clean["rate"])

    def test_a_series_too_short_for_a_placement_is_refused(self):
        with self.assertRaises(witness.Refusal) as c:
            estimator.separation_errors([0.1] * 50, [0.1] * 50, 60, 0.0, 0.0,
                                        4, None, seed=1, pre_n=100, trials=2,
                                        replicates=2)
        self.assertEqual(c.exception.key,
                         "the_series_is_too_short_for_one_placement")

    def test_the_magnitude_grid_includes_zero_and_the_rung_targets(self):
        """Coverage at one magnitude is coverage at one magnitude. Zero is
        the null the separation decision is protected by."""
        self.assertIn(0.0, estimator.MAGNITUDE_GRID)
        for target in (1.0, 3.0, 9.0):
            self.assertIn(target, estimator.MAGNITUDE_GRID)

    def test_the_rung_gap_is_derived_from_the_grid(self):
        self.assertEqual(estimator.RUNG_GAP_IN_MME, 2.0)

    def test_the_block_multipliers_bracket_the_shipped_rule(self):
        """A sensitivity probe must go both ways: one that only halved the
        block could not see a rule that is too short."""
        self.assertIn(1.0, estimator.BLOCK_MULTIPLIERS)
        self.assertTrue(any(m < 1.0 for m in estimator.BLOCK_MULTIPLIERS))
        self.assertTrue(any(m > 1.0 for m in estimator.BLOCK_MULTIPLIERS))

    def test_the_strengthening_pass_declares_its_lower_precision(self):
        """Fewer trials means wider bounds, and a reader comparing a figure
        here with one from the first campaign must be told."""
        self.assertLess(estimator.STRENGTHEN_TRIALS, estimator.COVERAGE_TRIALS)


class TheRunFloorsAreEnforcedNotNoted(unittest.TestCase):
    """The defect that sank the superseded campaign was a recorded limitation
    nothing refused on. These cases prove the two floors now bite."""

    def test_too_few_runs_cannot_carry_a_coverage_claim(self):
        series = [ar1(0.5, 400, seed=90 + i, scale=0.001) for i in range(5)]
        with self.assertRaises(estimator.Refusal) as c:
            estimator.coverage_across_runs(series, 60, 0.05, 4, seed=1,
                                           pre_n=100, replicates=20)
        self.assertEqual(c.exception.key,
                         "a_run_set_is_too_small_to_validate_against")

    def test_runs_too_short_for_the_segment_count_against_the_floor(self):
        """A run that cannot hold the placement is not a run for this
        purpose, so the floor is counted over USABLE runs."""
        series = ([ar1(0.5, 400, seed=95 + i, scale=0.001) for i in range(3)]
                  + [[0.1] * 50 for _ in range(40)])
        with self.assertRaises(estimator.Refusal) as c:
            estimator.coverage_across_runs(series, 60, 0.05, 4, seed=1,
                                           pre_n=100, replicates=20)
        self.assertEqual(c.exception.key,
                         "a_run_set_is_too_small_to_validate_against")

    def test_enough_runs_is_admitted(self):
        """The discriminating half: a floor that refused everything would
        pass both cases above."""
        series = [ar1(0.5, 400, seed=100 + i, scale=0.001)
                  for i in range(estimator.MIN_RUNS_TO_VALIDATE)]
        got = estimator.coverage_across_runs(series, 60, 0.05, 4, seed=2,
                                            pre_n=100, replicates=20)
        self.assertEqual(got["trials"], estimator.MIN_RUNS_TO_VALIDATE)

    def test_too_few_pairs_cannot_carry_a_rate(self):
        few = [ar1(0.5, 400, seed=110 + i, scale=0.001) for i in range(4)]
        with self.assertRaises(estimator.Refusal) as c:
            estimator.separation_across_runs(few, few, 60, 0.0, 0.0, 4, None,
                                             seed=1, pre_n=100, replicates=20)
        self.assertEqual(c.exception.key,
                         "a_fraction_has_fewer_placements_than_trials")

    def test_the_pair_floor_is_lower_than_the_coverage_floor(self):
        """The asymmetry, asserted rather than assumed: a rate bounded from
        ABOVE needs fewer trials than a level confirmed from below."""
        self.assertLess(estimator.MIN_PAIRS_TO_BOUND_A_RATE,
                        estimator.MIN_RUNS_TO_VALIDATE)

    def test_a_coverage_floor_below_its_own_arithmetic_would_be_useless(self):
        """Why the coverage floor is where it is, checked against the exact
        bound rather than taken on trust: at ten runs a perfect result still
        cannot reach the nominal level."""
        self.assertLess(estimator.clopper_pearson(10, 10)["lower"],
                        estimator.CONFIDENCE)


class TheCommittedRecordsAndTheReportAgree(unittest.TestCase):

    @classmethod
    def setUpClass(cls):
        if not os.path.exists(estimator.ARTIFACT):
            raise unittest.SkipTest("estimator.json not committed yet")
        cls.reg = estimator.committed()

    def test_every_runtime_has_a_complete_validation_record(self):
        for rt in estimator.RUNTIMES:
            rec = estimator.validated_record(rt)
            self.assertEqual(rec["runtime"], rt)
            self.assertFalse(rec.get("incomplete"))
            self.assertGreaterEqual(rec["run_count"],
                                    estimator.MIN_RUNS_TO_VALIDATE)

    def test_a_partial_record_is_refused_not_read(self):
        """A phase that did not run is not a phase that found nothing."""
        path = estimator._validated_path("go")
        with open(path) as fh:
            original = fh.read()
        try:
            rec = json.loads(original)
            rec["incomplete"] = True
            with open(path, "w") as fh:
                fh.write(json.dumps(rec))
            with self.assertRaises(estimator.Refusal) as c:
                estimator.validated_record("go")
            self.assertEqual(c.exception.key,
                             "a_coverage_record_is_missing_for_a_runtime")
        finally:
            with open(path, "w") as fh:
                fh.write(original)

    def test_every_fold_derives_from_runs_it_is_not_graded_on(self):
        """The circularity this design exists to prevent, read out of the
        committed records rather than trusted."""
        for rt in estimator.RUNTIMES:
            rec = estimator.validated_record(rt)
            for fold in rec["folds"]:
                self.assertTrue(fold["derive_from"])
                self.assertTrue(fold["graded_on"])
                self.assertEqual(
                    set(fold["derive_from"]) & set(fold["graded_on"]), set())

    def test_the_two_folds_share_no_derivation_run(self):
        for rt in estimator.RUNTIMES:
            folds = estimator.validated_record(rt)["folds"]
            self.assertEqual(
                set(folds[0]["derive_from"]) & set(folds[1]["derive_from"]),
                set())

    def test_the_trials_are_runs_not_windows(self):
        """The defect that sank the superseded campaign: a trial must be a
        run, so the binomial bound describes a sample size that exists."""
        for rt in estimator.RUNTIMES:
            rec = estimator.validated_record(rt)
            graded = {len(f["graded_on"]) for f in rec["folds"]}
            for p in rec["coverage"]:
                if p.get("refused"):
                    continue
                self.assertIn(p["trials"], graded)

    def test_the_historical_during_length_is_on_the_ladder_and_refuses(self):
        """The record must carry the degeneracy as a measurement. It is
        measured at, and it refuses, in every fold of every runtime."""
        self.assertIn(witness.DURING_SAMPLES, estimator.DURING_LADDER)
        for rt in estimator.RUNTIMES:
            rows = [p for p in estimator.validated_record(rt)["coverage"]
                    if p["during_n"] == witness.DURING_SAMPLES]
            self.assertTrue(rows)
            for p in rows:
                self.assertIsNotNone(p["refused"])

    def test_zero_effect_is_among_the_magnitudes_measured(self):
        """The null the separation decision is protected by: an interval that
        does not cover zero when nothing was injected invents effects."""
        for rt in estimator.RUNTIMES:
            mags = {p["magnitude_in_mme"]
                    for p in estimator.validated_record(rt)["coverage"]}
            self.assertIn(0.0, mags)

    def test_the_validated_lengths_recompute_from_the_records(self):
        """An independent walk over the committed criteria, not a comparison
        with the artifact's own summary of itself."""
        for rt in estimator.RUNTIMES:
            rec = estimator.validated_record(rt)
            want = []
            for n in estimator.DURING_LADDER:
                cov = [p for p in rec["coverage"]
                       if p["during_n"] == n and p.get("refused") is None]
                dec = [p for p in rec["separation_decisions"]
                       if p["during_n"] == n and p.get("refused") is None]
                if not cov or not dec:
                    continue
                fs = [p for p in dec
                      if p["question"].startswith("false separation")]
                pw = [p for p in dec
                      if p["question"] == "detection power, 1 vs 3 MME"]
                ok = (all(p["covers_nominal"] for p in cov)
                      and bool(fs)
                      and all(p["rate_upper"]
                              <= estimator.FALSE_SEPARATION_CEILING
                              for p in fs)
                      and bool(pw)
                      and all(p["rate_lower"]
                              >= estimator.DETECTION_POWER_FLOOR for p in pw)
                      and max(p["median_width_in_mme"] for p in cov)
                      < rec["rung_gap_in_mme"])
                if ok:
                    want.append(n)
            self.assertEqual(
                self.reg["per_runtime"][rt]["validated_during_lengths"], want)

    def test_the_width_criterion_bites_on_real_data(self):
        """It must fail somewhere, or the four-criteria model is decorative."""
        failed = [(rt, c["during_n"])
                  for rt in estimator.RUNTIMES
                  for c in self.reg["per_runtime"][rt]["per_length"]
                  if c.get("decidable") and not c["width_below_the_rung_gap"]]
        self.assertTrue(
            failed,
            "no length fails on width, so the criterion is not exercised by "
            "the committed evidence")

    def test_no_committed_length_covers_while_failing_width(self):
        """Recorded rather than asserted away.

        An earlier version of this suite required a length that covered AND
        failed on width, to prove the criterion independent of coverage. That
        held while width was read from the coverage phase. Once width is read
        from the separation phase -- the decision it actually constrains --
        no committed length does both: `python` at 60 covers and clears the
        gap (it fails on POWER), and at 100 and 140 it fails coverage too.
        So the independence claim cannot be carried by this corpus, and is
        proved against the decision function below instead of being quietly
        dropped."""
        both = [(rt, c["during_n"])
                for rt in estimator.RUNTIMES
                for c in self.reg["per_runtime"][rt]["per_length"]
                if c.get("decidable")
                and c["coverage_calibrated_at_every_magnitude"]
                and not c["width_below_the_rung_gap"]]
        self.assertEqual(
            both, [],
            "a committed length now covers while failing width, so "
            "test_width_alone_can_fail_a_length_that_covers can be restored "
            "and this placeholder removed")

    def test_width_alone_can_fail_a_length_that_covers(self):
        """Independence of the width criterion, proved against the decision
        rule since the corpus cannot carry it: a record that passes the other
        three and fails only on width must not be validated."""
        passing = None
        for rt in estimator.RUNTIMES:
            rec = estimator.validated_record(rt)
            for n in estimator.DURING_LADDER:
                c = estimator._criteria_at(rec, n)
                if c.get("all_four_met"):
                    passing = (rec, n)
        self.assertIsNotNone(passing, "no length passes, so nothing to widen")
        rec, n = passing
        widened = json.loads(json.dumps(rec))
        for row in widened["separation_decisions"]:
            if row.get("refused") is None and row["during_n"] == n:
                row["median_width_in_mme"] = (
                    widened["rung_gap_in_mme"] * 1.5)
        c = estimator._criteria_at(widened, n)
        self.assertTrue(c["coverage_calibrated_at_every_magnitude"])
        self.assertTrue(c["false_separation_within_ceiling"])
        self.assertTrue(c["detection_power_above_floor"])
        self.assertFalse(c["width_below_the_rung_gap"])
        self.assertFalse(
            c["all_four_met"],
            "a length passing the other three and failing only on width was "
            "validated, so width is not load-bearing")

    def test_the_runtimes_do_not_agree(self):
        """The whole reason the artifact reports per runtime."""
        by_rt = self.reg["validated_by_runtime"]
        self.assertTrue(any(by_rt.values()))
        self.assertFalse(all(by_rt.values()))
        self.assertEqual(self.reg["validated_for_both_runtimes"], [])

    def test_mmes_provisionality_travels_into_every_record(self):
        for rt in estimator.RUNTIMES:
            rec = estimator.validated_record(rt)
            self.assertTrue(rec["mme_is_provisional"])
            self.assertEqual(rec["mme_provisional_reason"],
                             witness.PROVISIONAL_REASON)

    def test_the_mme_is_the_one_witness_measures(self):
        for rt in estimator.RUNTIMES:
            self.assertAlmostEqual(
                estimator.validated_record(rt)["MME_ms"],
                witness.mme(rt)["MME"], places=12)

    def test_the_o1_verdict_follows_the_measurements(self):
        st = self.reg["o1_status"]
        by_rt = self.reg["validated_by_runtime"]
        for rt, ns in by_rt.items():
            self.assertEqual(bool(ns), rt.upper() in st["status"].split(
                " AND NOT FOR ")[0])

    def test_nothing_historical_is_restored(self):
        st = self.reg["o1_status"]
        self.assertIn("withdrawn", st["what_this_does_not_restore"])
        self.assertIn(str(witness.DURING_SAMPLES),
                      st["what_this_does_not_restore"])

    def test_the_superseded_campaign_is_reported_not_quoted(self):
        """Its records were removed, and the artifact says what was wrong
        with them. A reader must not be able to find a figure from it."""
        sup = self.reg["superseded_campaign"]
        self.assertIn("ONE distinct placement",
                      sup["why_no_figure_from_it_may_be_quoted"])
        self.assertIn("CONSERVATIVE", sup["what_it_wrongly_concluded"])
        for stale in ("go.json", "python.json", "go-strengthened.json",
                      "python-strengthened.json"):
            self.assertFalse(
                os.path.exists(os.path.join(estimator.COVERAGE, stale)),
                "%s is still committed; a committed figure gets quoted"
                % stale)

    def test_a13_is_reported_and_not_amended(self):
        a13 = self.reg["a13_effective_sample_size"]
        self.assertIn(str(estimator.N_EFF_REQUIRED), a13["requirement"])
        self.assertIn("amend", a13["what_this_does_not_do"])
        for rt, r in a13["per_runtime"].items():
            self.assertFalse(r["requirement_met_anywhere_on_the_ladder"])
            self.assertGreater(r["during_samples_needed_at_the_median"],
                               estimator.DURING_LADDER[-1])

    def test_the_design_levels_are_not_called_registered_thresholds(self):
        cr = self.reg["criteria"]
        self.assertIn(
            "NOT registered",
            cr["these_are_measurement_design_levels_not_registered_thresholds"])

    def test_the_two_width_phases_are_distinguished(self):
        """The reporting defect this fixes: the table came from the coverage
        phase and the prose from the separation phase, and the two use
        different block lengths. Both must be published, each labelled."""
        for rt in estimator.RUNTIMES:
            for c in self.reg["per_runtime"][rt]["per_length"]:
                if not c.get("decidable"):
                    continue
                self.assertIn("whole corpus",
                              c["width_is_from_the_separation_phase"])
                self.assertIn("max_width_in_mme_coverage_phase", c)
                self.assertTrue(c["block_length_separation_phase"])
                self.assertTrue(c["block_length_coverage_phase"])

    def test_the_width_criterion_uses_the_separation_phase(self):
        """Which alternative wins, asserted: the criterion constrains the
        separation decision, so it must be judged on that decision's own
        width. At least one length must have the two phases disagreeing
        about whether the gap is cleared, or this is untested."""
        disagreed = False
        for rt in estimator.RUNTIMES:
            for c in self.reg["per_runtime"][rt]["per_length"]:
                if not c.get("decidable"):
                    continue
                gap = c["rung_gap_in_mme"]
                if ((c["max_width_in_mme"] < gap)
                        != (c["max_width_in_mme_coverage_phase"] < gap)):
                    disagreed = True
                self.assertEqual(c["width_below_the_rung_gap"],
                                 c["max_width_in_mme"] < gap)
        self.assertTrue(
            disagreed,
            "the two phases never disagree about the gap, so which one the "
            "criterion reads is not exercised by the committed evidence")

    def test_the_block_lengths_really_do_differ_between_phases(self):
        """The cause of the discrepancy, read out of the records rather than
        asserted in prose."""
        found = False
        for rt in estimator.RUNTIMES:
            for c in self.reg["per_runtime"][rt]["per_length"]:
                if c.get("decidable") and (
                        set(c["block_length_coverage_phase"])
                        != set(c["block_length_separation_phase"])):
                    found = True
        self.assertTrue(found)

    def test_the_a13_sentence_agrees_with_the_table(self):
        """The reporting defect, guarded.

        The sentence used to carry hardcoded widths from one phase while the
        table beside it showed another phase's. Every number in it must now
        be findable in the committed records."""
        sentence = self.reg["a13_effective_sample_size"][
            "the_measurement_that_bears_on_it"]
        quoted = [float(x) for x in re.findall(r"\d+\.\d+", sentence)]
        self.assertTrue(quoted, "the sentence carries no figures")
        table = set()
        for rt in estimator.RUNTIMES:
            for c in self.reg["per_runtime"][rt]["per_length"]:
                if not c.get("decidable"):
                    continue
                table.add(round(c["max_width_in_mme"], 2))
            for d in self.reg["per_runtime"][rt]["separation_decisions"]:
                if d.get("refused") is None:
                    table.add(round(d["rate"], 2))
        for value in quoted:
            self.assertIn(
                round(value, 2), table,
                "%r appears in the A13 sentence but in no committed width or "
                "rate, which is how the table and the prose came apart"
                % value)

    def test_pooling_is_measured_and_published(self):
        """Computing it is not publishing it."""
        with open(estimator.DOCUMENT) as fh:
            doc = fh.read()
        self.assertIn("How many runs per rung", doc)
        for rt in estimator.RUNTIMES:
            rows = self.reg["per_runtime"][rt]["pooled_repeats"]
            self.assertTrue(rows)
            self.assertEqual(
                sorted({r["runs_per_rung"] for r in rows}),
                list(estimator.POOLING_LADDER))

    def test_pooling_raises_the_power_point_estimate(self):
        """The finding, recomputed from the records by an independent walk."""
        for rt in estimator.RUNTIMES:
            rows = [r for r in self.reg["per_runtime"][rt]["pooled_repeats"]
                    if r.get("refused") is None
                    and r["question"] == "detection power, 1 vs 3 MME"]
            by_k = {r["runs_per_rung"]: r["rate"] for r in rows}
            self.assertGreaterEqual(by_k[2], by_k[1],
                                    "pooling did not help %s" % rt)

    def test_pooling_does_not_claim_the_floor_is_cleared(self):
        """The honest half: with 29 runs k=2 leaves seven groups, so the
        exact lower bound is under the floor however perfect the result."""
        claim = self.reg["how_many_runs_per_rung"]
        self.assertIn("floor", claim["what_it_does_not_establish"].lower())
        for rt in estimator.RUNTIMES:
            for r in self.reg["per_runtime"][rt]["pooled_repeats"]:
                if r.get("refused") or r["runs_per_rung"] == 1:
                    continue
                if r["question"] == "detection power, 1 vs 3 MME":
                    self.assertLess(r["rate_lower"],
                                    estimator.DETECTION_POWER_FLOOR)

    def test_a_pooled_interval_averages_draws_not_series(self):
        """Concatenating two runs would invent a transition between them.
        Proved by shape: pooling k runs must not change the segment length
        the statistic sees."""
        runs = [ar1(0.5, 400, seed=200 + i, scale=0.001) for i in range(3)]
        one = estimator.pooled_interval(runs[:1], 60, 0.05, 4, 1, None,
                                        pre_n=100, replicates=40)
        three = estimator.pooled_interval(runs, 60, 0.05, 4, 1, None,
                                          pre_n=100, replicates=40)
        self.assertEqual(one["runs_pooled"], 1)
        self.assertEqual(three["runs_pooled"], 3)
        self.assertLess(three["upper"] - three["lower"],
                        one["upper"] - one["lower"])

    def test_too_few_groups_refuses_a_pooled_rate(self):
        runs = [ar1(0.5, 400, seed=300 + i, scale=0.001) for i in range(6)]
        with self.assertRaises(estimator.Refusal) as c:
            estimator.pooled_separation(runs, 60, 0.05, 0.15, 4, None, 1, 3,
                                        pre_n=100, replicates=20)
        self.assertEqual(c.exception.key,
                         "a_fraction_has_fewer_placements_than_trials")

    def test_the_content_hash_recomputes(self):
        self.assertEqual(records.content_hash(self.reg),
                         self.reg["registration"]["content_sha256"])

    def test_the_document_is_what_the_tool_renders(self):
        with open(estimator.DOCUMENT) as fh:
            self.assertEqual(fh.read(), estimator.render(self.reg))

    def test_every_runtimes_verdict_appears_in_the_document(self):
        """Computing a verdict is not publishing it -- including the negative
        one."""
        with open(estimator.DOCUMENT) as fh:
            doc = fh.read()
        for rt in estimator.RUNTIMES:
            self.assertIn("`%s`" % rt, doc)
        self.assertIn("**none**", doc)

    def test_every_refusal_key_is_in_the_rendered_document(self):
        with open(estimator.DOCUMENT) as fh:
            doc = fh.read()
        for k in estimator.REFUSAL_KEYS:
            self.assertIn("`%s`" % k, doc)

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
        proc = subprocess.run(
            [sys.executable, os.path.join(HERE, "estimator.py")],
            capture_output=True, text=True)
        self.assertEqual(proc.returncode, 0, proc.stderr)
        self.assertIn("ok  estimator", proc.stdout)


if __name__ == "__main__":
    unittest.main(verbosity=2)
