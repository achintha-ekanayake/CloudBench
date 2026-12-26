#!/usr/bin/env python3
"""Story 10.4c, P1/P2: the witness and the two MME terms."""
import os
import sys
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import records
import witness

_RAISED = set()
_orig = witness.Refusal.__init__


def _track(self, key, detail=""):
    _RAISED.add(key)
    _orig(self, key, detail)


witness.Refusal.__init__ = _track


def tearDownModule():
    missing = sorted(set(witness.REFUSAL_KEYS) - _RAISED)
    if missing:
        raise AssertionError(
            "declared refusal keys that no case raises: " + ", ".join(missing))
    extra = sorted(_RAISED - set(witness.REFUSAL_KEYS))
    if extra:
        raise AssertionError(
            "raised but undeclared, so no consumer can enumerate them: "
            + ", ".join(extra))


class TheHodgesLehmannShiftIsWhatItClaims(unittest.TestCase):

    def test_it_is_the_median_of_all_pairwise_differences(self):
        # pre (1,2), during (5,6) -> diffs 4,3,5,4 -> sorted 3,4,4,5 -> 4.0
        self.assertEqual(witness.hl_shift([1, 2], [5, 6]), 4.0)

    def test_it_is_signed(self):
        """A falling level must read negative. An absolute value here would
        make warm-up and saturation the same observation -- the exact
        conflation the researcher directed against."""
        self.assertLess(witness.hl_shift([5, 6], [1, 2]), 0)
        self.assertGreater(witness.hl_shift([1, 2], [5, 6]), 0)

    def test_it_is_not_the_difference_of_means(self):
        """The discriminating case: one excursion moves a mean difference
        and must not move this. If someone replaces it with
        mean(during)-mean(pre), this fails."""
        pre = [1.0, 1.0, 1.0, 1.0, 1.0]
        during = [2.0, 2.0, 2.0, 2.0, 100.0]
        self.assertEqual(witness.hl_shift(pre, during), 1.0)
        mean_diff = (sum(during) / 5) - (sum(pre) / 5)
        self.assertGreater(mean_diff, 19.0, "the fixture must discriminate")

    def test_an_empty_segment_is_refused(self):
        with self.assertRaises(witness.Refusal) as c:
            witness.hl_shift([], [1.0])
        self.assertEqual(c.exception.key,
                         "a_segment_is_shorter_than_the_declared_size")
        with self.assertRaises(witness.Refusal):
            witness.hl_shift([1.0], [])


class ThePercentileFollowsTheProjectConvention(unittest.TestCase):

    def test_it_is_exact_nearest_rank_not_interpolated(self):
        v = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10]
        # ceil(0.95*10) = 10 -> the 10th value
        self.assertEqual(witness.percentile(v, 95), 10)
        # ceil(0.50*10) = 5 -> the 5th value, NOT 5.5
        self.assertEqual(witness.percentile(v, 50), 5)

    def test_it_returns_a_member_of_the_series(self):
        v = [0.1, 0.9, 7.3]
        for pct in (1, 33, 50, 95, 100):
            self.assertIn(witness.percentile(v, pct), v)

    def test_an_empty_series_is_refused(self):
        with self.assertRaises(witness.Refusal) as c:
            witness.percentile([], 95)
        self.assertEqual(c.exception.key,
                         "a_percentile_of_an_empty_series_is_undefined")


class TheShamSlidesAtTheDeclaredSizes(unittest.TestCase):

    def test_the_placement_count_is_the_window_arithmetic(self):
        series = list(range(240))
        p = witness.sham_placements(series)
        self.assertEqual(len(p), 240 - 100 - 15 + 1)

    def test_an_undisturbed_flat_series_yields_zero_wobble(self):
        self.assertEqual(set(witness.sham_placements([3.0] * 200)), {0.0})

    def test_every_value_is_absolute(self):
        """F is a floor on |shift|: a descending series must not cancel an
        ascending one."""
        series = [float(200 - i) for i in range(200)]
        self.assertTrue(all(v >= 0 for v in witness.sham_placements(series)))
        self.assertTrue(any(v > 0 for v in witness.sham_placements(series)))

    def test_a_series_too_short_for_one_placement_is_refused(self):
        with self.assertRaises(witness.Refusal) as c:
            witness.sham_placements([1.0] * 114)
        self.assertEqual(c.exception.key,
                         "the_series_is_too_short_for_one_placement")
        # 115 is exactly one placement and must be admitted.
        self.assertEqual(len(witness.sham_placements([1.0] * 115)), 1)

    def test_the_segment_sizes_are_the_proposal_s(self):
        """Fixed by the proposal, not tuned here: the sham comparison is
        only size-matched if these are the real injections' sizes."""
        self.assertEqual(witness.PRE_SAMPLES, 100)
        self.assertEqual(witness.DURING_SAMPLES, 15)


class TheBetweenRunFloorTakesTheLargestRegimeSpread(unittest.TestCase):

    def test_it_takes_the_largest_spread_not_the_largest_regime(self):
        """The retrospective selection the proposal removed. Graded on the
        real corpus: go's S comes from regime B at n=7, the SMALLER regime,
        because its spread is larger."""
        s = witness.between_run_floor("go")
        self.assertEqual(s["regime"], regime_b())
        self.assertEqual(s["n"], 7)
        other = [v for r, v in s["spreads"].items() if r != s["regime"]]
        self.assertTrue(other, "the fixture needs two regimes")
        self.assertGreater(s["S"], max(o["spread"] for o in other))
        self.assertGreater(max(o["n"] for o in other), s["n"],
                           "the discarded regime must be the LARGER one, or "
                           "this case does not discriminate")

    def test_it_publishes_that_a_smaller_regime_is_a_lower_bound(self):
        """A range is not comparable across regimes of different n."""
        self.assertTrue(witness.between_run_floor(
            "go")["smaller_regimes_are_lower_bounds"])

    def test_an_unknown_runtime_is_refused(self):
        with self.assertRaises(witness.Refusal) as c:
            witness.between_run_floor("rust")
        self.assertEqual(c.exception.key,
                         "a_runtime_has_no_admissible_clean_run")


def regime_b():
    import regime
    return regime.REGIME_B


class TheWithinRunFloorRestsOnTwoControls(unittest.TestCase):

    def test_it_publishes_one_between_run_degree_of_freedom(self):
        """With two controls the between-run component of F has one d.f.,
        which is why the proposal withdrew the ~5% test reading."""
        f = witness.within_run_floor("go")
        self.assertEqual(f["controls"], 2)
        self.assertEqual(f["between_run_degrees_of_freedom"], 1)
        self.assertFalse(f["is_a_test"],
                         "F must not be published as a test")

    def test_an_unknown_runtime_is_refused(self):
        with self.assertRaises(witness.Refusal) as c:
            witness.within_run_floor("rust")
        self.assertEqual(c.exception.key,
                         "a_runtime_has_no_admissible_negative_control")

    def test_the_placement_count_follows_from_the_committed_series(self):
        """The discrepancy with the proposal, asserted rather than
        described: the committed controls carry 240 comparable samples, so
        126 placements each and 252 per runtime. The proposal's 86 and 172
        imply a 200-sample series that the records do not contain."""
        f = witness.within_run_floor("go")
        self.assertEqual(f["placements"], 252)
        for rid, n in f["placements_per_run"].items():
            self.assertEqual(n, 126, rid)
            self.assertEqual(len(records._comparable_series(rid)), 240, rid)
        self.assertNotEqual(f["placements"], 172)


class TheMinimumMeaningfulEffectIsTheMaximumOfBoth(unittest.TestCase):

    def test_it_is_the_maximum_and_names_the_binding_term(self):
        for rt in ("go", "python"):
            m = witness.mme(rt)
            self.assertEqual(m["MME"], max(m["F"], m["S"]))
            self.assertEqual(m["binding_term"],
                             "S" if m["S"] >= m["F"] else "F")

    def test_both_runtimes_are_bound_by_the_between_run_term(self):
        """The substantive reading: MME is set by run-to-run variation of
        the published figure, not by within-run wobble. If this flips, the
        proposal's "binding term" column is wrong."""
        for rt in ("go", "python"):
            m = witness.mme(rt)
            self.assertEqual(m["binding_term"], "S")
            self.assertEqual(m["binding_reading"], "between-run")

    def test_the_ordering_between_runtimes_holds(self):
        """go delivered nothing comparable to python's shifts: python's MME
        is an order of magnitude larger."""
        self.assertGreater(witness.mme("python")["MME"],
                           witness.mme("go")["MME"] * 5)

    def test_every_mme_is_provisional_and_says_why(self):
        """The reason is Story 10.4b's NOT ESTABLISHED. A later story that
        finalises MME without settling that has reintroduced the hole."""
        for rt in ("go", "python"):
            m = witness.mme(rt)
            self.assertTrue(m["provisional"])
            self.assertIn("NOT ESTABLISHED", m["provisional_reason"])
            self.assertIn("regime B was never reached",
                          m["provisional_reason"])

    def test_nothing_here_reads_a_threshold(self):
        """The axis must not be circular with the gate under test."""
        with open(witness.__file__) as fh:
            src = fh.read()
        for banned in ("thresholds/", "p95LatencyMs", "warmjudge",
                       "Judge", "steadinessState"):
            self.assertNotIn(banned, src,
                             "the magnitude axis must not read a threshold "
                             "or a gate verdict: found %r" % banned)


class TheReportStatesTheLimits(unittest.TestCase):

    def test_it_says_every_value_is_provisional(self):
        import io
        buf = io.StringIO()
        witness.report(out=buf)
        text = buf.getvalue()
        self.assertIn("EVERY MME ABOVE IS PROVISIONAL", text)
        self.assertIn("NOT ESTABLISHED", text)
        self.assertIn("MEASUREMENT, not a test", text)

    def test_it_refuses_a_runtime_it_cannot_measure(self):
        import io
        buf = io.StringIO()
        witness.report(out=buf, runtimes=("rust",))
        self.assertIn("REFUSED", buf.getvalue())


class TheRegimeFewerThanTwoRefusalExists(unittest.TestCase):
    """The last declared key, reached by a corpus with a singleton regime."""

    def test_a_regime_with_one_run_cannot_give_a_spread(self):
        import regime as reg
        orig_cls, orig_adm = reg.classify, records.admissible_runs
        try:
            records.admissible_runs = lambda c, r=None: ["only-one"]
            reg.window_mean = lambda rid: 1.0
            reg.classify = lambda v, rt: "A"
            with self.assertRaises(witness.Refusal) as c:
                witness.between_run_floor("go")
            self.assertEqual(c.exception.key,
                             "a_regime_carries_fewer_than_two_runs")
        finally:
            reg.classify, records.admissible_runs = orig_cls, orig_adm


class TheDocumentMatchesTheTool(unittest.TestCase):

    DOC = os.path.join(os.path.dirname(os.path.abspath(__file__)),
                       "WITNESS.md")

    def setUp(self):
        if not os.path.exists(self.DOC):
            self.skipTest("WITNESS.md absent")
        with open(self.DOC) as fh:
            self.flat = " ".join(fh.read().split())

    def test_every_published_figure_recomputes(self):
        for rt in ("go", "python"):
            m = witness.mme(rt)
            for key in ("F", "S", "MME"):
                self.assertIn("%.6f" % m[key], self.flat,
                              "WITNESS.md does not carry %s's %s"
                              % (rt, key))

    def test_the_published_placement_counts_recompute(self):
        f = witness.within_run_floor("go")
        self.assertIn("**%d** placements per run" % 126, self.flat.replace(
            "**126** placements", "**126** placements"))
        self.assertIn(str(f["placements"]), self.flat)

    def test_the_document_still_states_the_provisionality(self):
        self.assertIn("MME cannot be finalised", self.flat)
        self.assertIn("NOT ESTABLISHED", self.flat)
        self.assertIn("Unresolved limitations", self.flat)

    def test_the_document_states_the_discrepancy(self):
        """Removing this section would make the figures look like the
        proposal's when they are not."""
        self.assertIn("do not match the proposal", self.flat)
        self.assertIn("moves no published figure", self.flat)


if __name__ == "__main__":
    unittest.main(verbosity=2)
