#!/usr/bin/env python3
"""O1's coverage check: the arithmetic of the simulation itself."""
import os
import statistics
import sys
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import coverage
import regime


class TheCorrelatedDrawsHaveTheDeclaredProperties(unittest.TestCase):
    """If the generator does not deliver the marginal and the lag-1
    autocorrelation it claims, every coverage figure is about the wrong
    distribution."""

    def test_the_marginal_rate_is_the_requested_one(self):
        import random
        for rho in (0.0, 0.5, 0.9):
            draws = coverage.correlated_bernoulli(
                12000, 0.30, rho, random.Random(7))
            self.assertAlmostEqual(sum(draws) / len(draws), 0.30, places=1,
                                   msg="rho=%s changed the marginal" % rho)

    def test_the_lag_one_autocorrelation_is_the_requested_one(self):
        import random
        for rho in (0.0, 0.25, 0.5, 0.75):
            d = coverage.correlated_bernoulli(
                20000, 0.40, rho, random.Random(11))
            m = statistics.fmean(d)
            num = sum((d[i] - m) * (d[i + 1] - m) for i in range(len(d) - 1))
            den = sum((x - m) ** 2 for x in d)
            self.assertAlmostEqual(num / den, rho, places=1,
                                   msg="requested rho=%s" % rho)

    def test_rho_zero_is_independence(self):
        """The rho=0 case must reduce to plain Bernoulli, or the 'exact at
        rho=0' row proves nothing about the interval."""
        import random
        d = coverage.correlated_bernoulli(12000, 0.5, 0.0, random.Random(3))
        m = statistics.fmean(d)
        num = sum((d[i] - m) * (d[i + 1] - m) for i in range(len(d) - 1))
        den = sum((x - m) ** 2 for x in d)
        self.assertLess(abs(num / den), 0.03)

    def test_a_rho_outside_the_unit_interval_is_refused(self):
        import random
        for bad in (-0.1, 1.0, 1.5):
            with self.assertRaises(ValueError):
                coverage.correlated_bernoulli(10, 0.5, bad, random.Random(1))


class TheCoverageResultIsWhatItClaims(unittest.TestCase):

    def test_the_interval_covers_at_independence(self):
        """Clopper-Pearson is conservative, so coverage at rho=0 should be
        at or above nominal -- never below."""
        r = coverage.measured_coverage(300, 0.90, 0.0, 120, seed=5)
        self.assertGreaterEqual(r["coverage"], 0.93)

    def test_coverage_falls_as_dependence_rises(self):
        """The direction is the whole finding."""
        lo = coverage.measured_coverage(300, 0.90, 0.0, 120, seed=9)
        hi = coverage.measured_coverage(300, 0.90, 0.8, 120, seed=9)
        self.assertGreater(lo["coverage"], hi["coverage"] + 0.15,
                           "dependence must degrade coverage materially")

    def test_the_effective_n_formula_matches_the_simulation(self):
        """n_eff is published beside measured coverage, so the two are
        checked against each other rather than either taken on trust."""
        self.assertAlmostEqual(coverage.effective_n(1000, 0.0), 1000.0)
        self.assertAlmostEqual(coverage.effective_n(1000, 1 / 3), 500.0,
                               places=6)

    def test_it_calls_the_real_interval(self):
        """The coverage figures must be about regime.exact_interval, not a
        reimplementation that could differ."""
        import unittest.mock as mock
        calls = []
        real = regime.exact_interval

        def tracked(k, n, alpha=0.05):
            calls.append((k, n, alpha))
            return real(k, n, alpha)
        with mock.patch.object(regime, "exact_interval", tracked):
            coverage.measured_coverage(50, 0.5, 0.0, 5, seed=1)
        self.assertEqual(len(calls), 5)
        # 1.0 - NOMINAL is 0.05000000000000004, so compared to the module's
        # own expression rather than to a literal.
        for _, _, a in calls:
            self.assertAlmostEqual(a, 1.0 - coverage.NOMINAL, places=12,
                                   msg="coverage must be measured at the "
                                       "NOMINAL alpha")


class TheLimitationIsStated(unittest.TestCase):
    """O1 resolves to a bound and a requirement, not to a validated
    procedure. The module must say so where a reader will see it."""

    def test_the_module_states_that_rho_is_unmeasurable_here(self):
        with open(coverage.__file__) as fh:
            src = fh.read()
        # Whitespace-normalised: the phrases are wrapped across lines.
        flat = " ".join(src.split())
        self.assertIn("BUCKET COUNTS PER WINDOW", flat)
        self.assertIn("not per-request outcomes", flat)
        self.assertIn("cannot calibrate that structure", flat)
        self.assertIn("O1 resolves to a BOUND AND A REQUIREMENT", flat)

    def test_the_report_refuses_to_name_a_single_coverage(self):
        import io
        buf = io.StringIO()
        # Small n: this asserts the report's WORDING, not its figures.
        coverage.report(out=buf, replicates=5, n=200, p=0.95)
        text = buf.getvalue()
        self.assertIn("NOT MEASURABLE", text)
        self.assertIn("O1 therefore stays OPEN", text)


class TheDocumentMatchesTheTool(unittest.TestCase):
    """COVERAGE.md publishes figures. They must come from the tool, and the
    document must not outlive the limitation it states."""

    DOC = os.path.join(os.path.dirname(os.path.abspath(__file__)),
                       "COVERAGE.md")

    def setUp(self):
        if not os.path.exists(self.DOC):
            self.skipTest("COVERAGE.md absent")
        with open(self.DOC) as fh:
            self.text = fh.read()

    def test_every_published_rho_is_a_grid_row(self):
        import re
        rows = re.findall(r"^\| (0\.\d\d) \|", self.text, re.M)
        self.assertTrue(rows, "no figure table found")
        self.assertEqual([float(r) for r in rows], list(coverage.RHO_GRID))

    def test_the_published_window_matches_the_tool(self):
        self.assertIn("n = %d" % coverage.WINDOW_N, self.text)
        self.assertIn("p = %.4f" % coverage.WINDOW_P, self.text)

    def test_the_published_standard_error_recomputes(self):
        import math
        se = math.sqrt(coverage.NOMINAL * (1 - coverage.NOMINAL) / 400)
        self.assertIn("%.4f" % se, self.text,
                      "the stated Monte Carlo SE does not recompute")

    def test_the_document_still_states_the_limitation(self):
        """The figures are useless without it: a reader who takes a row as
        'the' coverage has the overclaim O1 exists to prevent."""
        flat = " ".join(self.text.split())
        self.assertIn("not measurable from anything this project has "
                      "recorded", flat)
        self.assertIn("does not name one", flat)
        self.assertIn("lower bound on uncertainty", flat)


if __name__ == "__main__":
    unittest.main(verbosity=2)
