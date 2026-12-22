#!/usr/bin/env python3
"""Grade characterize.py -- its arithmetic, its refusals and its report.

stdlib unittest only, by project convention, and run under `make verify` as
the second half of `make check-profiles`.

Two things are graded here and they are deliberately separate:

  * **The tool's arithmetic**, against synthetic series with hand-computed
    answers. A statistics tool whose own arithmetic is ungraded is the
    grader-that-passes-everything in a new costume, and the synthetic cases
    are small enough that the expected values are written out by hand rather
    than produced by the code under test.
  * **The committed report against the committed records.** The report is
    generated, so every backticked figure in it must appear as a number in the
    record for the trace that figure is attributed to. That check is
    structural: it needs no reading, it fails on a hand-edited figure, and it
    runs on a clean checkout because the records are committed and `Datasets/`
    is not.

Nothing here reads `Datasets/`. `make verify` must stay runnable on a checkout
with no archive and no derived series, so the tool's inputs are fixtures built
in a temporary directory and its outputs are the committed artifacts.
"""

import io
import json
import os
import re
import sys
import tarfile
import tempfile
import unittest
from array import array

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)

import characterize as C  # noqa: E402  (after sys.path, by design)

RECORDS_DIR = os.path.join(HERE, "characterization")
REPORT = os.path.join(HERE, "CHARACTERIZATION.md")
README = os.path.join(HERE, "README.md")
REPO_ROOT = os.path.dirname(os.path.dirname(HERE))
PROVENANCE = os.path.join(REPO_ROOT, "Datasets", "PROVENANCE.md")
DICTIONARY = os.path.join(REPO_ROOT, "Datasets", "raw_data_dictionary.md")


def read(path):
    with open(path, encoding="utf-8") as handle:
        return handle.read()


def spellings(value):
    """The forms a document plausibly writes one figure in.

    A document writes 1,303 or 1303; a share as 0.225038 or 0.225 or 22.5%.
    Matching any one of them is enough to show the claim is still the
    document's claim and not only the tool's.
    """
    forms = {str(value)}
    if isinstance(value, int):
        forms.add("{:,}".format(value))
    if isinstance(value, float):
        # Decimal forms only, rounded to each precision a document might
        # state. A percent form (22.5 for 0.225) is deliberately not accepted:
        # two digits of a percentage match far too much prose by coincidence,
        # and this repo's documents write shares as decimals.
        for places in (2, 3, 4, 5, 6):
            forms.add("%.*f" % (places, value))
    return forms


def q_round(value):
    """The tool's own reported form, for comparing against a hand computation."""
    return C.q(value)


def series_of(values, bucket_seconds=1, first_epoch=0, integer=True):
    return C.Series(array("q" if integer else "d", values), bucket_seconds,
                    first_epoch=first_epoch, integer=integer)


# ---------------------------------------------------------------------------
# Exact statistics, against hand-computed answers
# ---------------------------------------------------------------------------

class ExactStatistics(unittest.TestCase):
    """Matrix row: a dense integer series, measured exactly in one pass."""

    def test_percentiles_are_nearest_rank_and_exact(self):
        hist = C.Histogram()
        for value in (1, 2, 3, 4, 5, 6, 7, 8, 9, 10):
            hist.add(value)
        # ceil(q/100 * 10): p50 -> rank 5 -> 5; p90 -> rank 9 -> 9;
        # p99 -> rank 10 (ceil(9.9)) -> 10; p05 -> rank 1 -> 1.
        self.assertEqual(1, hist.percentile(5))
        self.assertEqual(5, hist.percentile(50))
        self.assertEqual(9, hist.percentile(90))
        self.assertEqual(10, hist.percentile(99))
        self.assertEqual(10, hist.percentile(100))

    def test_a_percentile_lands_on_a_value_the_series_holds(self):
        """No interpolation: the answer is always a bucket value."""
        hist = C.Histogram()
        hist.add(0, 3)
        hist.add(100, 1)
        # Four buckets: 0, 0, 0, 100. ceil(0.5*4) = 2 -> 0; ceil(0.99*4) = 4
        # -> 100. An interpolating definition would answer 25 for p50.
        self.assertEqual(0, hist.percentile(50))
        self.assertEqual(100, hist.percentile(99))

    def test_a_histogram_over_repeated_values_is_lossless(self):
        hist = C.Histogram()
        hist.add(7, 1000000)
        hist.add(0, 1)
        self.assertEqual(1000001, hist.n)
        self.assertEqual(7000000, hist.total)
        self.assertEqual(1, hist.zero_buckets())
        self.assertEqual(7, hist.percentile(50))
        self.assertEqual(0, hist.minimum())

    def test_an_empty_series_refuses_rather_than_answering_zero(self):
        hist = C.Histogram()
        for call in (lambda: hist.percentile(50), hist.mean, hist.maximum,
                     hist.minimum):
            with self.assertRaises(C.Refusal):
                call()

    def test_series_block_matches_hand_computed_values(self):
        # Ten buckets: 0, 0, 1, 2, 3, 4, 5, 6, 7, 100.
        # total 128; mean 12.8; max 100; peak-to-mean 100/12.8 = 7.8125;
        # two empty buckets of ten -> 0.2; sorted ranks as above.
        block = C.series_block(series_of([0, 0, 1, 2, 3, 4, 5, 6, 7, 100]))
        self.assertEqual(10, block["buckets"])
        self.assertEqual(128, block["total"])
        self.assertEqual(12.8, block["mean"])
        self.assertEqual(100, block["max"])
        self.assertEqual(0, block["minimum"])
        self.assertEqual(7.8125, block["peak_to_mean"])
        self.assertEqual(0.2, block["zero_bucket_fraction"])
        self.assertEqual(2, block["zero_buckets"])
        self.assertEqual(0, block["p05"])       # rank 1
        self.assertEqual(3, block["p50"])       # rank 5
        self.assertEqual(7, block["p90"])       # rank 9
        self.assertEqual(100, block["p99"])     # rank 10
        self.assertEqual(9, block["distinct_values"])
        self.assertEqual(1, block["bucket_seconds"])
        self.assertEqual(10, block["span_seconds"])

    def test_the_block_states_the_percentile_rule_it_used(self):
        block = C.series_block(series_of([1, 2, 3, 4]))
        self.assertIn("nearest-rank", block["percentile_rule"])
        self.assertIn("interpolated", block["percentile_rule"])


class Reaggregation(unittest.TestCase):
    """Matrix row: a 1 s series and a requested 60 s bucket."""

    def test_reaggregation_sums_and_never_averages(self):
        series = series_of([1, 2, 3, 4, 5, 6], bucket_seconds=1, first_epoch=0)
        coarser = series.reaggregate(3)
        self.assertEqual([6, 15], list(coarser.values))
        self.assertEqual(3, coarser.bucket_seconds)
        # Averaging would give [2, 5]; the point of the row is that it does not.
        self.assertNotEqual([2, 5], list(coarser.values))

    def test_reaggregation_states_the_bucket_it_reports_at(self):
        block = C.series_block(
            series_of([1, 2, 3, 4, 5, 6]).reaggregate(3))
        self.assertEqual(3, block["bucket_seconds"])
        self.assertEqual(2, block["buckets"])

    def test_a_bucket_that_is_not_a_whole_multiple_is_refused(self):
        series = series_of([1] * 10, bucket_seconds=4, first_epoch=0)
        with self.assertRaises(C.Refusal) as caught:
            series.reaggregate(6)
        self.assertIn("not a whole multiple", str(caught.exception))

    def test_a_finer_bucket_than_the_series_holds_is_refused(self):
        """Matrix row: a coarser trace emits no finer-resolution figure."""
        hourly = series_of([1, 2, 3], bucket_seconds=3600, first_epoch=0)
        with self.assertRaises(C.Refusal) as caught:
            hourly.reaggregate(60)
        self.assertIn("interpolated", str(caught.exception))

    def test_the_native_bucket_returns_the_same_series(self):
        series = series_of([1, 2, 3], bucket_seconds=60, first_epoch=0)
        self.assertIs(series, series.reaggregate(60))

    def test_reaggregation_aligns_on_absolute_bucket_boundaries(self):
        """A leading partial bucket is produced, not silently dropped.

        A series starting 2 s into a 3 s bucket contributes its first two
        values to that bucket, so the coarse series lines up with any other cut
        at the same width rather than with this series' own first second.
        """
        series = series_of([1, 1, 1, 1], bucket_seconds=1, first_epoch=4)
        coarser = series.reaggregate(3)
        self.assertEqual(3, coarser.first_epoch)
        self.assertEqual([2, 2], list(coarser.values))


class RelativeChange(unittest.TestCase):
    """Matrix row: consecutive buckets where the previous bucket is zero."""

    def test_a_transition_out_of_an_empty_bucket_is_excluded_and_counted(self):
        # 10 -> 0 -> 5 -> 10. Transitions: 10->0 included (|0-10|/10 = 1.0),
        # 0->5 excluded, 5->10 included (|10-5|/5 = 1.0).
        hist, excluded, floored = series_of([10, 0, 5, 10]).relative_change()
        self.assertEqual(1, excluded)
        self.assertEqual(0, floored,
                         "the default floor is zero and no positive count is "
                         "at or below it, so the empty-bucket exclusion must "
                         "not be double-counted as a floored one")
        self.assertEqual(2, hist.n)
        self.assertEqual([1.0], sorted(hist.counts))
        # The same series under a floor of 5: 5 -> 10 has reference 5, AT the
        # floor, so it is excluded and counted there while 10 -> 0 is not.
        hist, excluded, floored = series_of([10, 0, 5, 10]).relative_change(5)
        self.assertEqual(1, excluded)
        self.assertEqual(1, floored)
        self.assertEqual(1, hist.n)

    def test_the_excluded_count_reaches_the_record(self):
        block = C.series_block(series_of([0, 0, 0, 1]))
        change = block["relative_change"]
        self.assertEqual(3, change["transitions_total"])
        self.assertEqual(3, change["transitions_excluded_zero_previous"])
        self.assertEqual(0, change["transitions_included"])
        # A mostly-idle series cannot hide behind a clean-looking
        # distribution: with nothing included there are no percentiles at all.
        self.assertNotIn("p50", change)

    def test_the_convention_is_named_in_the_record(self):
        block = C.series_block(series_of([1, 2, 0, 3]))
        change = block["relative_change"]
        self.assertIn("excluded and counted", change["zero_previous_convention"])
        self.assertIn("not infinite", change["zero_previous_convention"])
        self.assertEqual(1, change["transitions_excluded_zero_previous"])
        self.assertEqual(2, change["transitions_included"])

    def test_relative_change_percentiles_are_hand_checkable(self):
        # 4 -> 8 -> 4 -> 5: ratios 1.0, 0.5, 0.25.
        hist, excluded, floored = series_of([4, 8, 4, 5]).relative_change()
        self.assertEqual(0, excluded)
        self.assertEqual(0, floored)
        self.assertEqual(3, hist.n)
        self.assertEqual(0.5, hist.percentile(50))   # rank 2 of 1,2,3
        self.assertEqual(1.0, hist.maximum())
        self.assertEqual(0.25, hist.minimum())
        # Under a floor of 4 the two transitions out of a 4-count bucket go,
        # and only 8 -> 4 is left: the floor is read off the REFERENCE bucket,
        # so a floor applied to the later bucket would keep 4 -> 8 and drop
        # 8 -> 4 instead.
        hist, excluded, floored = series_of([4, 8, 4, 5]).relative_change(4)
        self.assertEqual(0, excluded)
        self.assertEqual(2, floored)
        self.assertEqual(1, hist.n)
        self.assertEqual([0.5], sorted(hist.counts))


class Runs(unittest.TestCase):
    def test_runs_above_a_level_are_maximal_and_strict(self):
        # Level 2 over 1,3,3,2,5,1,9: runs are [3,3] and [5] and [9].
        lengths, inside = series_of([1, 3, 3, 2, 5, 1, 9]).runs_above(2)
        self.assertEqual(3, lengths.n)
        self.assertEqual(4, inside)
        self.assertEqual(2, lengths.maximum())

    def test_a_run_reaching_the_end_of_the_series_is_counted(self):
        lengths, inside = series_of([0, 1, 1]).runs_above(0)
        self.assertEqual(1, lengths.n)
        self.assertEqual(2, inside)

    def test_empty_bucket_runs(self):
        lengths, inside = series_of([0, 0, 1, 0, 0, 0]).zero_runs()
        self.assertEqual(2, lengths.n)
        self.assertEqual(5, inside)
        self.assertEqual(3, lengths.maximum())

    def test_run_levels_are_the_series_own_percentiles(self):
        block = C.series_block(series_of([0, 0, 1, 2, 3, 4, 5, 6, 7, 100]))
        self.assertEqual(3, block["runs_above"]["above_p50"]["level"])
        self.assertEqual(7, block["runs_above"]["above_p90"]["level"])
        self.assertEqual(100, block["runs_above"]["above_p99"]["level"])
        self.assertIn("carry no admission meaning", block["run_rule"])


class Periodicity(unittest.TestCase):
    def test_a_perfectly_periodic_series_correlates_at_its_period(self):
        series = series_of([0, 10] * 1800, bucket_seconds=1800,
                           first_epoch=0)
        n = 3600
        # The numerator runs over the n - lag overlapping pairs and the
        # denominator over all n, so a series whose period is exactly the lag
        # reports (n - lag) / n, not 1. Hand-computed: every delta is +-5, so
        # the numerator is (n - lag) * 25 and the denominator n * 25.
        self.assertAlmostEqual((n - 2) / n, series.autocorrelation(2),
                               places=12)
        # One bucket out of phase is the same magnitude, negated.
        self.assertAlmostEqual(-(n - 1) / n, series.autocorrelation(1),
                               places=12)

    def test_a_lag_that_does_not_fit_in_half_the_series_is_not_reported(self):
        series = series_of([1, 2, 3, 4])
        self.assertIsNone(series.autocorrelation(3))
        self.assertIsNone(series.autocorrelation(0))

    def test_a_flat_series_has_no_autocorrelation_to_report(self):
        self.assertIsNone(series_of([5] * 100).autocorrelation(1))

    def test_only_named_calendar_periods_are_reported(self):
        """Every named period gets a row; only some of them get a figure.

        Six buckets of 1800 s: the 3600 s period is a two-bucket lag and fits,
        the daily and weekly periods do not. They are still rows, marked not
        tested with the reason -- a silently dropped period would let two
        widths of one trace each report "the strongest named period" over a
        different candidate set with nothing saying so.
        """
        block = C.series_block(series_of([0, 10] * 3, bucket_seconds=1800))
        period = block["periodicity"]
        self.assertEqual(list(C.CALENDAR_PERIODS),
                         [row["period_seconds"] for row in period["lags"]])
        self.assertEqual([3600], period["periods_tested_seconds"])
        self.assertEqual(3600, period["strongest_named_period_seconds"])
        for row in period["lags"]:
            if row["period_seconds"] == 3600:
                self.assertTrue(row["tested"])
                self.assertIn("autocorrelation", row)
            else:
                self.assertFalse(row["tested"])
                self.assertIn("does not fit in half",
                              row["not_tested_because"])
                self.assertNotIn("autocorrelation", row)
        self.assertIn("No spectral analysis", period["rule"])

    def test_a_period_that_is_not_a_whole_multiple_of_the_bucket_says_so(self):
        """7 s buckets divide none of the named periods, and the rows say why.

        The reason differs from the too-short reason and the record carries
        whichever applies: a reader must be able to tell "this series cannot
        express that period" from "this series is not long enough to test it".
        """
        block = C.series_block(series_of([1, 2] * 5000, bucket_seconds=7))
        period = block["periodicity"]
        self.assertEqual(list(C.CALENDAR_PERIODS),
                         [row["period_seconds"] for row in period["lags"]])
        self.assertEqual([], period["periods_tested_seconds"])
        self.assertIsNone(period["strongest_named_period_seconds"])
        reasons = {row["period_seconds"]: row for row in period["lags"]}
        for seconds in (3600, 86400):
            row = reasons[seconds]
            self.assertFalse(row["tested"])
            self.assertIn("not a whole multiple", row["not_tested_because"])
            self.assertNotIn("lag_buckets", row)
        # 604800 == 7 * 86400, so the weekly period divides a 7 s bucket
        # exactly and fails for the other reason. The two reasons are not
        # interchangeable: one says the series cannot express the period, the
        # other that it is too short to be asked.
        weekly = reasons[604800]
        self.assertFalse(weekly["tested"])
        self.assertEqual(86400, weekly["lag_buckets"])
        self.assertIn("does not fit in half", weekly["not_tested_because"])


class ResolutionComparison(unittest.TestCase):
    def test_each_candidate_interval_is_compared_not_chosen(self):
        res = C.resolution_comparison(1)
        self.assertEqual([1, 5, 10],
                         [row["candidate_interval_seconds"]
                          for row in res["candidates"]])
        self.assertEqual(["equal", "finer", "finer"],
                         [row["native_is"] for row in res["candidates"]])
        self.assertIsNone(res["interpolation_limit"])

    def test_a_coarser_trace_gets_a_stated_interpolation_limit(self):
        res = C.resolution_comparison(3600)
        self.assertEqual(["coarser"] * 3,
                         [row["native_is"] for row in res["candidates"]])
        self.assertEqual([1, 5, 10], res["coarser_than_candidates"])
        self.assertIn("3600", res["interpolation_limit"])
        self.assertIn("nothing is interpolated", res["interpolation_limit"])


class FixedPoint(unittest.TestCase):
    """The aggregate's values are exact integers of millionths, not floats."""

    def test_parsing_is_exact(self):
        self.assertEqual(3973016667,
                         C.parse_fixed6("3973.016667", "p", "m"))
        self.assertEqual(0, C.parse_fixed6("0.000000", "p", "m"))
        self.assertEqual(-1500000, C.parse_fixed6("-1.500000", "p", "m"))

    def test_a_value_outside_the_fixed_point_form_is_refused(self):
        for bad in ("1.5", "1", "1.1234567", "1.abcdef"):
            with self.assertRaises(C.Refusal) as caught:
                C.parse_fixed6(bad, "p", "consumerMQ_MCR")
            self.assertIn("six-decimal", str(caught.exception))

    def test_summation_is_order_independent(self):
        """The reason this exists: float sums are not.

        Two metric families carrying byte-identical rows are summed in
        different orders, so a float comparison reports a difference that is
        not in the data.
        """
        texts = ["%d.%06d" % (i, i) for i in range(1, 500)]
        forward = sum(C.parse_fixed6(t, "p", "m") for t in texts)
        backward = sum(C.parse_fixed6(t, "p", "m") for t in reversed(texts))
        self.assertEqual(forward, backward)


class PilotVerdicts(unittest.TestCase):
    def test_a_claim_is_checked_at_its_own_precision(self):
        self.assertEqual("reproduced", C.verdict_for(1.6, 1.60475))
        self.assertEqual("contradicted", C.verdict_for(1.61, 1.60475))
        self.assertEqual("reproduced", C.verdict_for(0.05, 0.050306))
        self.assertEqual("contradicted", C.verdict_for(0.181, 0.182073))
        self.assertEqual("reproduced", C.verdict_for(2.8, 2.752048))
        self.assertEqual("reproduced", C.verdict_for(45, 45))
        self.assertEqual("contradicted", C.verdict_for(37, 40))

    def test_a_missing_measurement_is_a_contradiction_not_a_pass(self):
        self.assertEqual("contradicted", C.verdict_for(1.6, None))

    def test_all_four_pilot_findings_are_wired_to_a_measurement(self):
        """No pilot finding may be absent, and none may be unresolved."""
        self.assertEqual(4, len(C.PILOT_FINDINGS))
        ids = sorted(f["id"] for f in C.PILOT_FINDINGS)
        self.assertEqual(["clarknet-amplitude", "wikipedia-peak-to-mean",
                          "worldcup-qualifying-days",
                          "worldcup-relative-change"], ids)
        # Every finding must resolve against a record, so an unwired id is a
        # refusal rather than a silently absent row.
        fake = {f["trace"]: {"trace_key": f["trace"], "series": {}}
                for f in C.PILOT_FINDINGS}
        C.resolve_pilot_findings(fake)
        for record in fake.values():
            for finding in record["pilot_findings"]:
                self.assertEqual("contradicted", finding["verdict"])
        C.PILOT_FINDINGS.append({"id": "not-wired", "trace": "worldcup98",
                                 "claim": "x", "claimed": 1, "field": "y"})
        try:
            with self.assertRaises(C.Refusal):
                C.resolve_pilot_findings(
                    {"worldcup98": {"trace_key": "worldcup98", "series": {}}})
        finally:
            C.PILOT_FINDINGS.pop()


# ---------------------------------------------------------------------------
# Reading each shape of input, including every refusal
# ---------------------------------------------------------------------------

class DenseSeriesReading(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.mkdtemp()

    def write(self, name, text):
        path = os.path.join(self.dir, name)
        with open(path, "w", encoding="utf-8") as handle:
            handle.write(text)
        return path

    def test_a_dense_series_is_read_whole(self):
        path = self.write("s.csv", "epoch_utc,requests\n10,1\n11,0\n12,5\n")
        series = C.read_dense_csv(path)
        self.assertEqual([1, 0, 5], list(series.values))
        self.assertEqual(10, series.first_epoch)

    def test_a_wrong_header_is_refused(self):
        path = self.write("s.csv", "epoch,requests\n10,1\n")
        with self.assertRaises(C.Refusal) as caught:
            C.read_dense_csv(path)
        self.assertIn("epoch_utc,requests", str(caught.exception))

    def test_a_gap_in_a_documented_dense_series_is_refused(self):
        """A gap is never read as a zero without saying so."""
        path = self.write("s.csv", "epoch_utc,requests\n10,1\n12,1\n")
        with self.assertRaises(C.Refusal) as caught:
            C.read_dense_csv(path)
        self.assertIn("documented as dense", str(caught.exception))

    def test_a_header_with_no_rows_is_refused(self):
        path = self.write("s.csv", "epoch_utc,requests\n")
        with self.assertRaises(C.Refusal):
            C.read_dense_csv(path)

    def test_the_wikipedia_reader_rejects_a_bad_key(self):
        path = self.write("w.csv", "timestamp_utc,views\n202607010,5\n")
        with self.assertRaises(C.Refusal) as caught:
            C.read_wikipedia(path)
        self.assertIn("YYYYMMDDHH", str(caught.exception))

    def test_the_wikipedia_reader_rejects_a_gap(self):
        path = self.write("w.csv",
                          "timestamp_utc,views\n2026070100,5\n2026070102,5\n")
        with self.assertRaises(C.Refusal) as caught:
            C.read_wikipedia(path)
        self.assertIn("dense", str(caught.exception))

    def test_the_wikipedia_reader_produces_hourly_buckets(self):
        path = self.write("w.csv",
                          "timestamp_utc,views\n2026070100,5\n2026070101,7\n")
        series = C.read_wikipedia(path)
        self.assertEqual(3600, series.bucket_seconds)
        self.assertEqual([5, 7], list(series.values))

    def test_the_cross_check_reports_a_missing_witness_rather_than_passing(self):
        series = series_of([1, 2], bucket_seconds=60, first_epoch=0)
        result = C.reaggregation_cross_check(series,
                                             os.path.join(self.dir, "none.csv"))
        self.assertFalse(result["present"])
        self.assertIsNone(result["identical"])

    def test_the_cross_check_catches_a_disagreeing_witness(self):
        path = self.write("c.csv", "epoch_utc,requests\n0,99\n60,99\n")
        series = series_of([1, 2], bucket_seconds=60, first_epoch=0)
        self.assertFalse(C.reaggregation_cross_check(series, path)["identical"])
        agreeing = self.write("a.csv", "epoch_utc,requests\n0,1\n60,2\n")
        self.assertTrue(
            C.reaggregation_cross_check(series, agreeing)["identical"])


class WorldCupDayStructure(unittest.TestCase):
    """Matrix row: the per-day table, cut on the provider's own boundary."""

    def setUp(self):
        import calendar
        self.day_one = calendar.timegm(
            (1998, 4, 26, 0, 0, 0, 0, 0, 0)) - C.WORLDCUP_UTC_OFFSET
        self.dates = {day: "d%d" % day
                      for day in range(1, C.WORLDCUP_DAYS + 1)}

    def table(self, series):
        return C.worldcup_day_table(series, self.dates)

    def test_a_day_with_no_records_is_a_row_reading_zero(self):
        # One second of traffic inside day 6 and nothing else.
        start = self.day_one + 5 * 86400
        days = self.table(series_of([7], first_epoch=start))
        self.assertEqual(C.WORLDCUP_DAYS, len(days["rows"]))
        first = days["rows"][0]
        self.assertEqual(1, first["day"])
        self.assertEqual(0, first["total"])
        self.assertEqual(0, first["buckets_covered"])
        self.assertEqual(86400, first["buckets"])
        self.assertEqual(1.0, first["zero_bucket_fraction"])
        self.assertEqual(91, days["days_empty_by_provider_statement"])
        self.assertEqual(1, days["days_with_records"])

    def test_the_day_a_record_falls_in_is_the_providers_day_not_utc(self):
        """The last second of a provider day is 21:59:59 UTC, not 23:59:59.

        Cut on UTC the same record would land in the following day, and the
        per-day table would not be the provider's.
        """
        last_second_of_day_six = self.day_one + 6 * 86400 - 1
        days = self.table(series_of([3], first_epoch=last_second_of_day_six))
        by_day = {row["day"]: row for row in days["rows"]}
        self.assertEqual(3, by_day[6]["total"])
        self.assertEqual(0, by_day[7]["total"])

    def test_a_partly_covered_day_is_labelled_and_never_zero_filled(self):
        """README.md: bucket coverage is labelled, never zero-filled.

        A day the trace reaches for 10 seconds is measured over those 10
        seconds, not over 86400 of which 86390 were invented. Zero-filling it
        produced a mean of 0.000116 and a peak-to-mean of 8640 -- arithmetic
        on buckets nobody observed. The day the trace never reaches is the
        opposite case and still reads zero across the full day, because the
        provider states that day is empty: that absence is the measurement.
        """
        start = self.day_one + 86400 - 10
        days = self.table(series_of([1] * 20, first_epoch=start))
        by_day = {row["day"]: row for row in days["rows"]}
        for number in (1, 2):
            row = by_day[number]
            self.assertEqual(10, row["buckets_covered"])
            self.assertEqual(10, row["buckets"],
                             "day %d was zero-filled" % number)
            self.assertTrue(row["partial_coverage"])
            self.assertIn("partial", row["coverage"])
            self.assertEqual(1.0, row["mean"])
            self.assertEqual(1.0, row["peak_to_mean"])
        self.assertEqual(2, days["days_partly_covered"])
        untouched = by_day[50]
        self.assertEqual(0, untouched["buckets_covered"])
        self.assertEqual(86400, untouched["buckets"])
        self.assertFalse(untouched["partial_coverage"])
        self.assertEqual(0, untouched["total"])

    def test_every_day_row_carries_the_full_statistic_set_and_its_date(self):
        """The matrix row asks for peak, mean, p05, peak-to-mean and the date.

        A row missing one of those is a row a later story cannot cut a
        day-level split on, and the provider's date is what makes the day
        number mean anything to a reader.
        """
        start = self.day_one + 5 * 86400
        days = self.table(series_of([10, 20, 30], first_epoch=start))
        for row in days["rows"]:
            for field in ("day", "provider_date", "buckets",
                          "buckets_covered", "coverage", "partial_coverage",
                          "total", "mean", "p05", "p50",
                          "peak", "zero_bucket_fraction"):
                self.assertIn(field, row, "day %d" % row["day"])
            self.assertEqual(self.dates[row["day"]], row["provider_date"])
        by_day = {row["day"]: row for row in days["rows"]}
        busy = by_day[6]
        # Three covered seconds of 10, 20, 30 -- measured over those three,
        # not over 86400 with 86397 invented zeros.
        self.assertEqual(3, busy["buckets_covered"])
        self.assertEqual(3, busy["buckets"])
        self.assertEqual(60, busy["total"])
        self.assertEqual(30, busy["peak"])
        self.assertEqual(10, busy["p05"])
        self.assertEqual(20.0, busy["mean"])
        self.assertEqual(1.5, busy["peak_to_mean"])
        # An empty day reads zero across the full day and has no peak-to-mean
        # at all rather than a zero one.
        self.assertEqual(86400, by_day[1]["buckets"])
        self.assertEqual(0, by_day[1]["buckets_covered"])
        self.assertIsNone(by_day[1]["peak_to_mean"])

    def test_the_offset_and_its_reason_are_recorded(self):
        days = self.table(series_of([1], first_epoch=self.day_one))
        self.assertEqual(7200, days["utc_offset_seconds"])
        self.assertIn("summer time", days["utc_offset_is_constant_because"])
        self.assertIn("Paris", days["day_boundary"])

    def test_provider_dates_are_read_from_the_providers_own_readme(self):
        with tempfile.NamedTemporaryFile("w", suffix=".txt", delete=False,
                                         encoding="utf-8") as handle:
            handle.write("preamble\n"
                         "wc_day1_1.gz April 26, 1998 (empty file)\n"
                         "wc_day5_1.gz April 30, 1998\n"
                         "wc_day92_1.gz July 26, 1998\n")
            path = handle.name
        try:
            dates = C.worldcup_provider_dates(path)
            self.assertEqual("1998-04-26", dates[1])
            self.assertEqual("1998-04-30", dates[5])
            self.assertEqual("1998-07-26", dates[92])
        finally:
            os.unlink(path)

    def test_a_readme_with_no_day_lines_is_refused(self):
        with tempfile.NamedTemporaryFile("w", suffix=".txt", delete=False,
                                         encoding="utf-8") as handle:
            handle.write("no day lines here\n")
            path = handle.name
        try:
            with self.assertRaises(C.Refusal):
                C.worldcup_provider_dates(path)
        finally:
            os.unlink(path)


class AzureArchive(unittest.TestCase):
    """Matrix row: the nested per-function archive, streamed in memory."""

    def setUp(self):
        self.dir = tempfile.mkdtemp()

    def build(self, members):
        path = os.path.join(self.dir, "azure.tar.xz")
        with tarfile.open(path, "w:xz") as archive:
            for name, text in members.items():
                data = text.encode("utf-8")
                info = tarfile.TarInfo(name)
                info.size = len(data)
                archive.addfile(info, io.BytesIO(data))
        return path

    @staticmethod
    def day_text(rows, minutes=C.AZURE_MINUTES):
        header = ",".join(list(C.AZURE_IDENTIFIER_COLUMNS)
                          + [str(i) for i in range(1, minutes + 1)])
        lines = [header]
        for owner, app, function, trigger, counts in rows:
            lines.append(",".join([owner, app, function, trigger]
                                  + [str(c) for c in counts]))
        return "\n".join(lines) + "\n"

    def test_the_http_group_is_the_demand_series_and_the_rest_is_not(self):
        rows = [("o", "a", "f1", "http", [1] * C.AZURE_MINUTES),
                ("o", "a", "f2", "timer", [9] * C.AZURE_MINUTES),
                ("o", "a", "f3", "http", [2] * C.AZURE_MINUTES)]
        path = self.build({"invocations_per_function_md.anon.d01.csv":
                           self.day_text(rows)})
        series, day_minutes, names, triggers, functions = C.read_azure(path)
        self.assertEqual(C.AZURE_MINUTES, len(series))
        self.assertEqual([3] * C.AZURE_MINUTES, list(series.values))
        self.assertEqual(9 * C.AZURE_MINUTES, triggers["timer"])
        self.assertEqual(3 * C.AZURE_MINUTES, triggers["http"])
        self.assertEqual({"f1", "f3"}, set(functions))
        self.assertEqual(["invocations_per_function_md.anon.d01.csv"], names)
        self.assertEqual(1, len(day_minutes))

    def test_a_day_file_with_the_wrong_column_count_is_refused(self):
        rows = [("o", "a", "f", "http", [1] * (C.AZURE_MINUTES - 1))]
        path = self.build({"invocations_per_function_md.anon.d01.csv":
                           self.day_text(rows, minutes=C.AZURE_MINUTES - 1)})
        with self.assertRaises(C.Refusal) as caught:
            C.read_azure(path)
        message = str(caught.exception)
        self.assertIn("1443", message)
        self.assertIn("1444", message)
        self.assertIn("rather than padded", message)

    def test_a_short_row_is_refused_rather_than_padded(self):
        good = self.day_text([("o", "a", "f", "http", [1] * C.AZURE_MINUTES)])
        broken = good.rstrip("\n") + "\no,a,g,http,1,2,3\n"
        path = self.build({"invocations_per_function_md.anon.d01.csv": broken})
        with self.assertRaises(C.Refusal) as caught:
            C.read_azure(path)
        self.assertIn("7 fields", str(caught.exception))

    def test_an_archive_with_no_invocation_day_files_is_refused(self):
        path = self.build({"app_memory_percentiles.anon.d01.csv": "a,b\n1,2\n"})
        with self.assertRaises(C.Refusal) as caught:
            C.read_azure(path)
        self.assertIn("no invocations_per_function_md", str(caught.exception))

    def test_day_files_are_read_in_name_order(self):
        rows_one = [("o", "a", "f", "http", [1] * C.AZURE_MINUTES)]
        rows_two = [("o", "a", "f", "http", [2] * C.AZURE_MINUTES)]
        path = self.build({
            "invocations_per_function_md.anon.d02.csv": self.day_text(rows_two),
            "invocations_per_function_md.anon.d01.csv": self.day_text(rows_one),
        })
        _series, _minutes, names, _triggers, _functions = C.read_azure(path)
        self.assertEqual(["invocations_per_function_md.anon.d01.csv",
                          "invocations_per_function_md.anon.d02.csv"], names)


class AlibabaAggregate(unittest.TestCase):
    """Matrix row: the per-service trace."""

    HEADER = "timestamp,msname,metric,sum_value,instance_count\n"

    def setUp(self):
        self.dir = tempfile.mkdtemp()

    def write(self, rows, header=None):
        path = os.path.join(self.dir, "agg.csv")
        with open(path, "w", encoding="utf-8") as handle:
            handle.write(self.HEADER if header is None else header)
            for row in rows:
                handle.write(",".join(str(c) for c in row) + "\n")
        return path

    def test_a_metric_outside_the_documented_eight_is_refused(self):
        path = self.write([(0, "s1", "providerRPC_QPS", "1.000000", 1)])
        with self.assertRaises(C.Refusal) as caught:
            C.read_alibaba(path)
        message = str(caught.exception)
        self.assertIn("providerRPC_QPS", message)
        self.assertIn("outside the eight", message)
        self.assertIn("providerRPC_MCR", message)

    def test_a_wrong_header_is_refused(self):
        path = self.write([], header="timestamp,msname,metric,value,count\n")
        with self.assertRaises(C.Refusal) as caught:
            C.read_alibaba(path)
        self.assertIn("documented header", str(caught.exception))

    def test_unevenly_spaced_timestamps_are_refused(self):
        rows = [(0, "s", "HTTP_MCR", "1.000000", 1),
                (60000, "s", "HTTP_MCR", "1.000000", 1),
                (200000, "s", "HTTP_MCR", "1.000000", 1)]
        with self.assertRaises(C.Refusal) as caught:
            C.read_alibaba(self.write(rows))
        self.assertIn("not evenly spaced", str(caught.exception))

    def test_only_the_rate_metrics_are_summed_into_demand(self):
        rows = [(0, "s", "HTTP_MCR", "10.000000", 2),
                (0, "s", "HTTP_RT", "99.000000", 2),
                (60000, "s", "HTTP_MCR", "20.000000", 2),
                (60000, "s", "HTTP_RT", "99.000000", 2)]
        read = C.read_alibaba(self.write(rows))
        self.assertEqual([10.0, 20.0], list(read["series"].values))
        self.assertEqual(60, read["bucket_seconds"])
        self.assertEqual(30 * C.MILLIONTHS, read["demand_total_scaled"])

    def test_bucket_coverage_is_labelled_rather_than_zero_filled(self):
        """An absent bucket is no observation, not an observed zero."""
        rows = [(0, "quiet", "HTTP_MCR", "5.000000", 1),
                (0, "busy", "HTTP_MCR", "50.000000", 3),
                (60000, "busy", "HTTP_MCR", "50.000000", 3)]
        read = C.read_alibaba(self.write(rows))
        self.assertEqual({0}, read["service_buckets"]["quiet"])
        self.assertEqual({0, 60000}, read["service_buckets"]["busy"])
        # The aggregate still sums only what was observed.
        self.assertEqual([55.0, 50.0], list(read["series"].values))

    def test_the_observed_instance_count_is_recorded_not_validated(self):
        rows = [(0, "s", "HTTP_MCR", "5.000000", 7),
                (60000, "s", "HTTP_MCR", "5.000000", 9)]
        read = C.read_alibaba(self.write(rows))
        counts = read["per_service"]["s"]["instance_counts"]
        self.assertEqual(7, counts.minimum())
        self.assertEqual(9, counts.maximum())

    def test_the_pair_identity_finding_is_derived_from_the_comparison(self):
        none_identical = {"HTTP": {"buckets_compared": 3,
                                   "buckets_identical": 1}}
        self.assertEqual([], C.alibaba_identical_families(none_identical))
        self.assertIn("differ in at least one bucket",
                      C.alibaba_pair_finding(none_identical))
        all_identical = {"HTTP": {"buckets_compared": 3,
                                  "buckets_identical": 3}}
        self.assertEqual(["HTTP"], C.alibaba_identical_families(all_identical))
        self.assertIn("not an independent measurement",
                      C.alibaba_pair_finding(all_identical))

    def test_the_selection_rule_orders_by_total_demand_then_by_name(self):
        """The per-entity cut is a stated rule, not a hand-pick."""
        rows = [(0, "bbb", "HTTP_MCR", "5.000000", 1),
                (0, "aaa", "HTTP_MCR", "5.000000", 1),
                (0, "ccc", "HTTP_MCR", "9.000000", 1),
                (60000, "ccc", "HTTP_MCR", "1.000000", 1)]
        read = C.read_alibaba(self.write(rows))
        # ccc totals 10, then aaa and bbb tie at 5 and break by name.
        self.assertEqual(["ccc", "aaa", "bbb"], read["top"])

    def test_a_family_with_nothing_to_compare_is_not_called_identical(self):
        self.assertEqual([], C.alibaba_identical_families(
            {"HTTP": {"buckets_compared": 0, "buckets_identical": 0}}))


class UndecodedTraces(unittest.TestCase):
    """Matrix row: a trace present but undecoded."""

    def test_an_undecoded_trace_is_a_row_with_a_reason_not_nulls(self):
        for builder in (C.bitbrains_record, C.borg_record):
            record = builder(None)
            self.assertFalse(record["decoded"])
            self.assertEqual({}, record["series"])
            block = record["not_decoded"]
            for field in ("holds", "reason", "what_decoding_would_take"):
                self.assertTrue(block[field].strip(),
                                "%s has an empty %s" % (record["trace_key"],
                                                        field))
            self.assertIn("not a request-rate series", block["reason"])
            self.assertTrue(record["source"]["on_disk"])
            self.assertEqual("context only", record["role"]["assigned"])
            self.assertTrue(record["role"]["sentence"])


class MissingInput(unittest.TestCase):
    """Matrix row: a clean checkout with no Datasets/."""

    def test_the_tool_names_the_missing_path_and_writes_nothing(self):
        out = os.path.join(tempfile.mkdtemp(), "records")
        missing = os.path.join(tempfile.mkdtemp(), "no-such-Datasets")
        report = os.path.join(tempfile.mkdtemp(), "r.md")
        stderr, sys.stderr = sys.stderr, io.StringIO()
        try:
            status = C.main(["--datasets", missing, "--out", out,
                             "--report", report])
            message = sys.stderr.getvalue()
        finally:
            sys.stderr = stderr
        self.assertEqual(2, status)
        self.assertIn(missing, message)
        self.assertIn("audit path", message)
        self.assertFalse(os.path.exists(out),
                         "a run with no input created a records directory")
        self.assertFalse(os.path.exists(report),
                         "a run with no input wrote a report")

    def test_an_unknown_trace_key_is_refused(self):
        stderr, sys.stderr = sys.stderr, io.StringIO()
        try:
            status = C.main(["--datasets", HERE, "--only", "not-a-trace",
                             "--out", tempfile.mkdtemp()])
            message = sys.stderr.getvalue()
        finally:
            sys.stderr = stderr
        self.assertEqual(2, status)
        self.assertIn("not-a-trace", message)


# ---------------------------------------------------------------------------
# The committed report, against the committed records
# ---------------------------------------------------------------------------

# The forms `str()` and `json` actually produce, and only those. The signed
# exponent is load-bearing: without it a hex identifier prefix such as
# `6190227e8489` reads as a float literal, and the traceability check reports
# a fabricated figure where the report quoted an anonymised identifier.
NUMERIC = re.compile(r"^-?\d+(?:\.\d+)?(?:[eE][-+]\d+)?$")
BACKTICKED = re.compile(r"`([^`]+)`")
TRACE_KEY_LINE = re.compile(r"\*\*Trace key:\*\*\s*`([^`]+)`")


def numeric_leaves(node, out):
    """Every number anywhere in a record, as the string the record writes."""
    if isinstance(node, bool):
        return
    if isinstance(node, (int, float)):
        out.add(str(node))
    elif isinstance(node, dict):
        for value in node.values():
            numeric_leaves(value, out)
    elif isinstance(node, list):
        for value in node:
            numeric_leaves(value, out)


def backticked_figures(text, trace_keys):
    """(line number, line, attributed trace key or None, token) per figure.

    Attribution is structural. A `**Trace key:**` line opens a trace's own
    section and every figure after it belongs to that trace; a table row whose
    first backticked token is a trace key belongs to that trace whatever
    section it sits in, which is what makes the report's cross-trace tables
    checkable row by row.
    """
    section = None
    for number, line in enumerate(text.splitlines(), start=1):
        tokens = BACKTICKED.findall(line)
        opener = TRACE_KEY_LINE.search(line)
        if opener:
            section = opener.group(1)
        row = (tokens[0] if line.startswith("|") and tokens
               and tokens[0] in trace_keys else None)
        for token in tokens:
            if NUMERIC.match(token):
                yield number, line, row or section, token


def check_traceability(report_text, records):
    """Every figure in the report is a field of a committed record."""
    errors = []
    leaves = {key: set() for key in records}
    for key, record in records.items():
        numeric_leaves(record, leaves[key])
    everything = set()
    for values in leaves.values():
        everything |= values

    for number, line, key, token in backticked_figures(report_text,
                                                       set(records)):
        if key is None:
            if token not in everything:
                errors.append(
                    "CHARACTERIZATION.md line %d quotes the figure `%s`, "
                    "which appears in no committed record at all, and the "
                    "line is attributed to no trace: %r"
                    % (number, token, line.strip()))
            continue
        if key not in leaves:
            errors.append(
                "CHARACTERIZATION.md line %d is attributed to trace %r, for "
                "which there is no committed record: %r"
                % (number, key, line.strip()))
        elif token not in leaves[key]:
            errors.append(
                "CHARACTERIZATION.md line %d quotes the figure `%s` for "
                "trace %r, but characterization/%s.json carries no such "
                "number. The report is generated from the records, so a "
                "figure that is not in one was either hand-edited in or the "
                "record was hand-edited out: %r"
                % (number, token, key, key, line.strip()))
    return errors


class CommittedArtifacts(unittest.TestCase):
    """The committed report and records, graded against each other."""

    @classmethod
    def setUpClass(cls):
        cls.order = [key for key, _builder in C.BUILDERS]
        cls.records = {}
        for key in cls.order:
            path = os.path.join(RECORDS_DIR, "%s.json" % key)
            if os.path.exists(path):
                cls.records[key] = json.loads(read(path))
        cls.report = read(REPORT) if os.path.exists(REPORT) else ""
        cls.readme = read(README)

    def test_a_record_is_committed_for_every_trace(self):
        missing = [key for key in self.order if key not in self.records]
        self.assertEqual([], missing,
                         "no committed record for: %s" % ", ".join(missing))
        extra = sorted(name for name in os.listdir(RECORDS_DIR)
                       if name.endswith(".json")
                       and name[:-5] not in set(self.order))
        self.assertEqual([], extra,
                         "characterization/ holds records for traces the tool "
                         "does not build: %s" % ", ".join(extra))

    def test_the_report_is_committed_and_marked_generated(self):
        self.assertTrue(self.report, "CHARACTERIZATION.md is empty or absent")
        self.assertIn("Generated by characterize.py", self.report)
        self.assertIn("Do not edit by hand", self.report)

    def test_every_figure_in_the_report_traces_to_a_record(self):
        errors = check_traceability(self.report, self.records)
        self.assertEqual([], errors, "\n".join(errors))

    def test_every_figure_in_the_report_is_attributed_to_a_trace(self):
        """The weaker union check must never be the one doing the work."""
        unattributed = [
            "CHARACTERIZATION.md line %d quotes `%s` outside any trace "
            "section and in no row carrying a trace key, so it is checked "
            "only against the union of every record: %r"
            % (number, token, line.strip())
            for number, line, key, token
            in backticked_figures(self.report, set(self.records))
            if key is None]
        self.assertEqual([], unattributed, "\n".join(unattributed))

    def test_a_hand_edited_figure_fails_naming_the_figure_and_the_record(self):
        """The teeth. A generated report that nothing holds to the records is
        a hand-authored report with extra steps."""
        line = next(l for l in self.report.splitlines()
                    if l.startswith("| `worldcup98` |"))
        tampered = self.report.replace(
            line, "| `worldcup98` | `123456789987654321` |", 1)
        errors = check_traceability(tampered, self.records)
        self.assertTrue(errors, "a fabricated figure passed the check")
        self.assertIn("123456789987654321", errors[0])
        self.assertIn("characterization/worldcup98.json", errors[0])
        self.assertIn("hand-edited", errors[0])

    def test_a_figure_attributed_to_the_wrong_trace_fails(self):
        """A real number, in the wrong trace's row, is still wrong."""
        wiki = self.records["wikipedia-pageviews"]
        figure = str(wiki["series"]["3600s"]["mean"])
        self.assertNotIn(figure, self._leaves("worldcup98"))
        tampered = self.report + "\n| `worldcup98` | `%s` |\n" % figure
        errors = check_traceability(tampered, self.records)
        self.assertTrue(errors, "a figure borrowed from another trace passed")
        self.assertIn("worldcup98", errors[0])

    def _leaves(self, key):
        out = set()
        numeric_leaves(self.records[key], out)
        return out

    def test_every_record_carries_a_role_in_the_declared_vocabulary(self):
        vocabulary = self._declared_vocabulary()
        for key, record in sorted(self.records.items()):
            role = record["role"]
            self.assertIn(role["assigned"], vocabulary,
                          "%s carries role %r, which README.md does not "
                          "declare" % (key, role["assigned"]))
            self.assertNotEqual(
                "disputed", role["assigned"],
                "%s is still `disputed`; this story assigns a terminal role "
                "to every trace" % key)
            self.assertTrue(role["assigned_by"].strip())
            self.assertTrue(role["basis_fields"])
            self.assertEqual(len(role["basis_fields"]),
                             len(role["basis_values"]))

    def test_the_role_sentence_is_assembled_from_the_records_own_fields(self):
        """The report's role prose is data, not writing."""
        for key, record in sorted(self.records.items()):
            sentence = record["role"]["sentence"]
            self.assertIn(key, sentence)
            self.assertIn(record["role"]["assigned"], sentence)
            for name, value in zip(record["role"]["basis_fields"],
                                   record["role"]["basis_values"]):
                self.assertIn(name, sentence)
                self.assertIn(str(value), sentence)
            self.assertIn(sentence, self.report,
                          "%s's role sentence is not the one the report "
                          "prints, so the report's prose is not the record's"
                          % key)

    def test_the_assigned_roles_match_both_dataset_documents(self):
        """The record, PROVENANCE.md and raw_data_dictionary.md, or nothing."""
        import test_profiles
        documents = {
            "Datasets/PROVENANCE.md":
                test_profiles.document_roles(read(PROVENANCE)),
            "Datasets/raw_data_dictionary.md":
                test_profiles.document_roles(read(DICTIONARY)),
        }
        errors = []
        for key, record in sorted(self.records.items()):
            assigned = record["role"]["assigned"]
            for name, roles in sorted(documents.items()):
                stated = roles.get(key)
                if stated is None:
                    errors.append("%s carries no entry for trace %r" % (name, key))
                    continue
                for value in stated:
                    if value != assigned:
                        errors.append(
                            "characterization/%s.json assigns %r but %s says "
                            "%r. A role change lands in the record and in both "
                            "documents, or in none of them"
                            % (key, assigned, name, value))
        self.assertEqual([], errors, "\n".join(errors))

    def test_all_four_pilot_findings_are_present_and_decided(self):
        found = {}
        for record in self.records.values():
            for finding in record.get("pilot_findings", []):
                found[finding["id"]] = finding
        self.assertEqual(sorted(f["id"] for f in C.PILOT_FINDINGS),
                         sorted(found))
        for identifier, finding in sorted(found.items()):
            self.assertIn(finding["verdict"], ("reproduced", "contradicted"),
                          "%s is neither reproduced nor contradicted"
                          % identifier)
            self.assertTrue(finding["claimed"])
            self.assertEqual(len(finding["claimed"]),
                             len(finding["measured"]))
            self.assertIn(C.escape_cell(finding["claim"]), self.report,
                          "%s is absent from the report" % identifier)

    def test_every_claimed_figure_is_actually_stated_in_a_dataset_document(self):
        """DOCUMENT_CLAIMS must track the documents, not drift from them.

        Each claim is a Python literal transcribed by hand from
        `PROVENANCE.md` or `raw_data_dictionary.md`. Nothing in the tool ties
        the literal to the line it came from, so a document edit -- including
        a correction this component itself writes -- could leave the table
        reporting a claim no document makes any more, as a check that passes.
        This is the tie: every claimed figure has to appear in one of the two
        documents, in one of the spellings a document plausibly uses.
        """
        documents = read(PROVENANCE) + "\n" + read(DICTIONARY)
        missing = []
        for key, claims in sorted(C.DOCUMENT_CLAIMS.items()):
            for label, field, claimed in claims:
                if any(form in documents for form in spellings(claimed)):
                    continue
                missing.append("%s: %r (%s, field %s) is not stated in "
                               "either dataset document in any of %s"
                               % (key, claimed, label, field,
                                  sorted(spellings(claimed))))
        self.assertEqual([], missing, "\n".join(missing))

    def test_the_tie_to_the_documents_has_teeth(self):
        """A figure no document states must be caught, not assumed present."""
        documents = read(PROVENANCE) + "\n" + read(DICTIONARY)
        for absent in (987654321, 1304, 0.333333):
            self.assertFalse(
                any(form in documents for form in spellings(absent)),
                "%r was supposed to be absent from both documents" % absent)

    def test_the_per_entity_cut_reports_what_it_left_out(self):
        """Matrix rows: the per-service and per-function tables.

        The cut is presentational, so the record has to carry the rule, the
        count it reported, the count it excluded and the demand share that
        exclusion represents -- otherwise a reader cannot tell whether the ten
        rows shown are the trace or a corner of it.
        """
        found = 0
        for key, record in sorted(self.records.items()):
            per = record.get("per_entity")
            if per is None:
                continue
            found += 1
            self.assertIn("top", per["selection_rule"])
            self.assertEqual(C.TOP_N, per["entities_reported"], key)
            self.assertEqual(len(per["rows"]), per["entities_reported"], key)
            self.assertEqual(per["entities_total"] - per["entities_reported"],
                             per["entities_excluded"], key)
            self.assertGreater(per["entities_total"], per["entities_reported"],
                               key)
            shares = [row["share_of_demand"] for row in per["rows"]]
            self.assertEqual(sorted(shares, reverse=True), shares,
                             "%s's rows are not ordered by demand" % key)
            self.assertEqual([i + 1 for i in range(len(per["rows"]))],
                             [row["rank"] for row in per["rows"]], key)
            self.assertAlmostEqual(1.0, per["demand_reported_share"]
                                   + per["demand_excluded_share"], places=5,
                                   msg=key)
        self.assertEqual(2, found,
                         "expected a per-entity table for the two per-entity "
                         "traces, found %d" % found)

    def test_the_observed_replica_count_is_labelled_as_observed(self):
        """Never a required or a correct count, and the record says so."""
        rows = self.records["alibaba-microservices-v2021"]["per_entity"]["rows"]
        self.assertTrue(rows)
        for row in rows:
            observed = row["observed_instance_count"]
            self.assertIn("observed", observed["what_it_is"])
            self.assertIn("never a required", observed["what_it_is"])
            for field in ("min", "p50", "max", "mean"):
                self.assertIn(field, observed)
            self.assertLessEqual(row["buckets_reporting"],
                                 row["buckets_in_span"])

    def test_every_decoded_trace_compares_against_each_candidate_interval(self):
        for key, record in sorted(self.records.items()):
            if not record["decoded"]:
                self.assertIsNone(record["resolution"])
                continue
            candidates = [row["candidate_interval_seconds"]
                          for row in record["resolution"]["candidates"]]
            self.assertEqual(list(C.CANDIDATE_OBSERVATION_INTERVALS),
                             candidates, key)
            if record["resolution"]["coarser_than_candidates"]:
                self.assertTrue(record["resolution"]["interpolation_limit"],
                                "%s is coarser than a candidate interval and "
                                "states no interpolation limit" % key)

    def test_an_undecoded_trace_is_reported_and_not_left_blank(self):
        undecoded = [r for r in self.records.values() if not r["decoded"]]
        self.assertTrue(undecoded, "no record is marked undecoded, so the "
                                   "undecoded rows prove nothing")
        for record in undecoded:
            self.assertIn(record["not_decoded"]["reason"], self.report)
            self.assertIn(record["not_decoded"]["what_decoding_would_take"],
                          self.report)

    def test_the_report_states_every_contradiction_it_records(self):
        contradictions = C.resolve_contradictions(self.records)
        self.assertTrue(contradictions)
        self.assertIn(C.AD27_SURVEY_CLAUSE, self.report)
        for item in contradictions:
            self.assertIn(item["ad27_clause"], self.report)
            self.assertIn(item["contradiction"].rstrip("."), self.report)

    def test_the_report_is_what_the_tool_renders_from_the_records(self):
        """Regenerating from the committed records reproduces the file.

        This is the half of byte-identical reproducibility that does not need
        `Datasets/`: given these records, the report is a pure function of
        them, so a report edited by hand -- or a renderer changed without
        regenerating -- fails here rather than at the next person to quote it.
        """
        rendered = C.render_report(self.records, self.order,
                                  C.resolve_contradictions(self.records))
        self.assertEqual(
            self.report.splitlines(), rendered.splitlines(),
            "CHARACTERIZATION.md is not what characterize.py renders from the "
            "committed records; regenerate it rather than editing it")

    def _declared_vocabulary(self):
        import test_profiles
        return test_profiles.declared_vocabulary(self.readme)


if __name__ == "__main__":
    unittest.main(verbosity=2)


# ---------------------------------------------------------------------------
# The signed change statistic (Story 9.15)
# ---------------------------------------------------------------------------
class SignedChange(unittest.TestCase):
    """The sign `relative_change` discards, against hand-computed series.

    These grade the arithmetic, not its self-consistency: every expected
    figure below is worked out by hand in the comment that precedes it, and
    the partition case ties the new statistic to the existing unsigned one
    rather than to another call of itself.
    """

    def test_the_sign_is_the_later_bucket_minus_the_earlier(self):
        # 10 -> 20 -> 5. Transitions: 10->20 up (|20-10|/10 = 1.0),
        # 20->5 down (|5-20|/20 = 0.75). Nothing flat, nothing excluded.
        out = series_of([10, 20, 5]).signed_change()
        self.assertEqual(1, out["up"])
        self.assertEqual(1, out["down"])
        self.assertEqual(0, out["flat"])
        self.assertEqual([1.0], sorted(out["rise"].counts))
        self.assertEqual([0.75], sorted(out["fall"].counts))

    def test_the_magnitude_divides_by_the_reference_not_the_later_bucket(self):
        """The case that discriminates which bucket the ratio divides by.

        10 -> 20 divided by the reference is 10/10 = 1.0; divided by the
        later bucket it would be 10/20 = 0.5. A tool dividing by the wrong
        side passes a symmetric fixture and fails this one.
        """
        out = series_of([10, 20]).signed_change()
        self.assertEqual([1.0], sorted(out["rise"].counts))
        self.assertNotIn(0.5, out["rise"].counts)

    def test_rise_and_fall_partition_the_unsigned_histogram(self):
        """Ties the new statistic to the old one, not to itself.

        Every magnitude the unsigned statistic holds appears in exactly one
        of the two signed halves, with the same multiplicity. A sign bug that
        mislabels a transition still passes the two count assertions above if
        it mislabels one in each direction; it cannot pass this.
        """
        values = [7, 3, 3, 11, 11, 2, 19, 19, 4, 4, 4, 25]
        series = series_of(values)
        unsigned, _z, _f = series.relative_change()
        out = series.signed_change()
        combined = {}
        for half in ("rise", "fall"):
            for value, times in out[half].counts.items():
                combined[value] = combined.get(value, 0) + times
        self.assertEqual(unsigned.counts, combined)
        # And the flat transitions are exactly the ones the unsigned
        # histogram records as a change of zero.
        self.assertEqual(unsigned.counts.get(0.0, 0), out["flat"])

    def test_a_flat_transition_is_neither_up_nor_down(self):
        # 5 -> 5 -> 5: two transitions, both exactly zero.
        out = series_of([5, 5, 5]).signed_change()
        self.assertEqual(0, out["up"])
        self.assertEqual(0, out["down"])
        self.assertEqual(2, out["flat"])
        self.assertEqual(0, out["rise"].n)
        self.assertEqual(0, out["fall"].n)

    def test_a_flat_transition_breaks_a_directional_run(self):
        """The reason flat is not folded into a side.

        1 -> 2 -> 3 -> 3 -> 4 -> 5. Signs: up, up, flat, up, up. With the
        flat transition breaking the run the rising runs are 2 and 2; folding
        flat into `up` would report a single run of 5 and make `movement is
        sustained in one direction` true across a stretch that stops.
        """
        out = series_of([1, 2, 3, 3, 4, 5]).signed_change()
        self.assertEqual(2, out["rising_runs"].maximum())
        self.assertEqual({2: 2}, out["rising_runs"].counts)
        self.assertEqual(1, out["flat"])

    def test_an_excluded_transition_breaks_a_directional_run(self):
        """A run may not be claimed across a transition nothing measured.

        4 -> 5 -> 0 -> 1 -> 2. Signs: up, down(5->0 is measured: |0-5|/5),
        then 0->1 is EXCLUDED (x/0), then 1->2 up. The rising runs are 1 and
        1, never a single run of 2 carried across the exclusion.
        """
        out = series_of([4, 5, 0, 1, 2]).signed_change()
        self.assertEqual(1, out["excluded_zero_previous"])
        self.assertEqual({1: 2}, out["rising_runs"].counts)
        self.assertEqual(1, out["rising_runs"].maximum())

    def test_the_floor_applies_to_the_reference_bucket(self):
        """Which side the floor reads, graded by a pair that disagrees.

        2 -> 100: the reference is 2, the later bucket is 100. Under a floor
        of 2 the reference is at the floor, so the transition is excluded. A
        tool flooring the LATER bucket would include it, because 100 is far
        above 2.
        """
        out = series_of([2, 100]).signed_change(reference_floor=2)
        self.assertEqual(1, out["excluded_at_or_below_the_floor"])
        self.assertEqual(0, out["up"])
        # And the mirrored pair proves the reading is not simply "exclude
        # everything": 100 -> 2 has a reference of 100, well above the floor.
        mirrored = series_of([100, 2]).signed_change(reference_floor=2)
        self.assertEqual(0, mirrored["excluded_at_or_below_the_floor"])
        self.assertEqual(1, mirrored["down"])

    def test_the_two_exclusion_counts_stay_separate(self):
        # 0 -> 5 is zero-previous; 1 -> 9 is at-or-below a floor of 1.
        out = series_of([0, 5, 0, 1, 9]).signed_change(reference_floor=1)
        self.assertEqual(2, out["excluded_zero_previous"])
        self.assertEqual(1, out["excluded_at_or_below_the_floor"])

    def test_a_negative_floor_is_refused(self):
        with self.assertRaises(C.Refusal):
            series_of([1, 2]).signed_change(reference_floor=-1)

    def test_a_falling_run_is_measured_on_its_own_side(self):
        # 9 -> 6 -> 4 -> 5: down, down, up. Falling run of 2, rising of 1.
        out = series_of([9, 6, 4, 5]).signed_change()
        self.assertEqual({2: 1}, out["falling_runs"].counts)
        self.assertEqual({1: 1}, out["rising_runs"].counts)
        self.assertEqual(2, out["down"])
        self.assertEqual(1, out["up"])

    def test_the_longest_directional_run_is_the_longer_side_not_the_sum(self):
        """The case that discriminates a max from a sum across a reversal.

        1 -> 2 -> 3 -> 4 -> 3 -> 2 -> 1. Signs: up, up, up, down, down, down.
        The rising run is 3 and the falling run is 3. The longest directional
        run is 3; a tool summing the two sides reports 6 and would assert
        sustained movement straight through the reversal.
        """
        out = series_of([1, 2, 3, 4, 3, 2, 1]).signed_change()
        self.assertEqual(3, out["rising_runs"].maximum())
        self.assertEqual(3, out["falling_runs"].maximum())
        self.assertEqual(3, out["directional_runs"].maximum())
        self.assertNotEqual(6, out["directional_runs"].maximum())
        # Both runs are present as separate observations, not merged.
        self.assertEqual({3: 2}, out["directional_runs"].counts)
