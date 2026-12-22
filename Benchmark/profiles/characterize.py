#!/usr/bin/env python3
"""characterize.py -- measure what each held trace contains, and report it.

This tool measures and classifies. It touches no cluster, judges no consumer,
admits nothing and ranks nothing: window-admission criteria belong to a later
story, and the family vocabulary now lives in `vocabulary.py` -- which reads
this tool's records, never the other way round. Neither is read or written
here. A role is a *classification* -- which family of demand a trace is
evidence for -- and never a verdict against one standard.

It reads `Datasets/`, which is an audit path and not part of this repository:
the archives and the large derived series are not committed. What is committed
is this tool's output -- one JSON record per trace under `characterization/`
and the generated report `CHARACTERIZATION.md` -- so every figure quoted
anywhere in this component traces to a committed artifact.

The report is **generated from the records**, role sentences included. Nothing
in it is hand-authored, and `test_characterize.py` grades that two ways.
The traceability check is the coarse one: every backticked numeric token has
to appear *somewhere* in the record for the trace that token is attributed to,
which catches a fabricated or a borrowed figure but not one rendered into the
wrong row of the right trace. The full re-render -- the report compared
line by line against what the tool produces from the committed records -- is
what pins every figure to its own field.

Stdlib only. Percentiles over the dense integer series are exact, taken from an
integer-keyed count histogram by the nearest-rank rule; nothing is sampled and
nothing is interpolated.

Usage:
    python3 -I characterize.py [--datasets DIR] [--out DIR] [--report FILE]
                               [--only TRACE_KEY ...]
"""

import argparse
import calendar
import json
import os
import re
import sys
import tarfile
from array import array

HERE = os.path.dirname(os.path.abspath(__file__))
REPO_ROOT = os.path.dirname(os.path.dirname(HERE))

# How this tool reports a number, in the record and in the report alike. Both
# go through `q`, so the report's string form is the record's string form and
# the traceability check can compare them literally.
DECIMALS = 6

# The percentile rule, stated once and recorded in every series block. Exact
# over the multiset of bucket values: no interpolation, no sampling, no
# estimate.
PERCENTILE_RULE = (
    "nearest-rank, exact: the value at rank ceil(q/100 * n) of the n bucket "
    "values sorted ascending, taken from a count histogram keyed by the exact "
    "bucket value. Nothing is interpolated and nothing is sampled")

# AD-8 allows an observation interval no finer than the 10 s metric window or
# the 5 s scrape interval, and the derived series are 1 s, so the interval is
# unsettled (SPEC.md Open Questions). Every trace is therefore compared against
# each candidate rather than against one chosen value.
CANDIDATE_OBSERVATION_INTERVALS = (1, 5, 10)

# Calendar periods the periodicity block reports an autocorrelation at. These
# are named periods, not a search: no spectral analysis is performed and none
# is claimed. A period is reported only when it is a whole multiple of the
# bucket size and the lag fits in half the series.
CALENDAR_PERIODS = (3600, 86400, 604800)

PERIODICITY_RULE = (
    "Pearson autocorrelation at named calendar lags only. The numerator runs "
    "over the pairs the lag leaves overlapping and the denominator over the "
    "whole series, both about the whole series' mean, which is the usual "
    "estimator: a perfectly periodic series therefore reports just under one "
    "rather than exactly one. No spectral analysis is performed, so the "
    "strongest named period is the strongest of those tested and not the "
    "strongest that exists")

# Self-referential run levels. Run lengths are reported above each of the
# series' own percentiles, so no threshold is introduced from outside the
# series. All three are reported together: privileging one would be a
# criterion, which this story does not set.
RUN_LEVEL_PERCENTILES = (50, 90, 99)

RUN_RULE = (
    "a run is a maximal stretch of consecutive buckets strictly above the "
    "stated level, and the level is one of the series' own percentiles. These "
    "are descriptive run lengths at self-referential levels; they are not an "
    "excursion criterion and carry no admission meaning")

# Alibaba's documented metric vocabulary (PROVENANCE.md). A row outside it is
# refused rather than silently summed into something.
ALIBABA_METRICS = (
    "consumerRPC_MCR", "consumerRPC_RT",
    "providerRPC_MCR", "providerRPC_RT",
    "consumerMQ_MCR", "consumerMQ_RT",
    "HTTP_MCR", "HTTP_RT",
)
ALIBABA_MCR = tuple(m for m in ALIBABA_METRICS if m.endswith("_MCR"))

# Azure's invocation files are one row per function with 1440 per-minute
# columns behind four identifier fields (raw_data_dictionary.md). A day file
# whose header does not carry exactly those 1444 columns is refused, never
# padded.
AZURE_IDENTIFIER_COLUMNS = ("HashOwner", "HashApp", "HashFunction", "Trigger")
AZURE_MINUTES = 1440
AZURE_COLUMNS = AZURE_IDENTIFIER_COLUMNS + tuple(
    str(i) for i in range(1, AZURE_MINUTES + 1))

# Only the `http` trigger group is offered *request* load in this benchmark's
# sense, so a total-invocations series would measure something else. The other
# groups are reported separately and the split is named in the record.
AZURE_DEMAND_TRIGGER = "http"

# How many entries the per-service and per-function tables report. This is a
# presentation cut, not a criterion: the aggregate excludes nothing, and the
# record carries what the cut left out and its share of the total.
TOP_N = 10

SELECTION_RULE = (
    "the all-entity aggregate, plus the top %d entities by total demand over "
    "the span. The cut is presentational: it excludes nothing from the "
    "aggregate, and the count and demand share it leaves out are recorded "
    "beside it" % TOP_N)

# WorldCup98's per-day boundary is the provider's, not UTC: worldcup-readme.txt
# defines each day as 00:00:00 to 23:59:59 local time in Paris. The derived
# series is UTC epoch, so a UTC cut would yield different days. The whole
# 1998-04-26 .. 1998-07-26 span lies inside that year's European summer time
# (which ran 1998-03-29 .. 1998-10-25), so the offset is a constant +2 h and no
# transition falls inside the trace.
WORLDCUP_UTC_OFFSET = 7200
WORLDCUP_DAY_ONE = "1998-04-26"
WORLDCUP_DAYS = 92

MONTHS = {m: i + 1 for i, m in enumerate(
    "January February March April May June July August September October "
    "November December".split())}


class Refusal(Exception):
    """An exit with a message. This tool refuses; it does not warn and carry on."""


def q(value):
    """The canonical reported form of a number.

    Integers stay integers; floats are rounded to a fixed number of decimals.
    The record stores this value and the report renders `str()` of it, so the
    two strings are identical by construction and the traceability check can
    compare them literally.
    """
    if isinstance(value, bool):
        raise Refusal("a boolean is not a measurement")
    if isinstance(value, int):
        return value
    return round(float(value), DECIMALS)


def fmt(value):
    """How a number is written into the report. Must agree with `q`/JSON."""
    return str(value)


# ---------------------------------------------------------------------------
# Exact statistics over a bucketed series
# ---------------------------------------------------------------------------

class Histogram:
    """An exact count histogram: bucket value -> how many buckets hold it.

    A dense 1 s series of 7.5 M buckets holds a few thousand distinct counts,
    so this summarises it losslessly and percentiles off its cumulative sum are
    exact. That is why nothing here samples: a full streaming pass over the
    largest held series takes a few seconds, so an interpolated percentile
    would buy nothing and cost the one property this component sells.
    """

    def __init__(self):
        self.counts = {}
        self.n = 0
        self.total = 0

    def add(self, value, times=1):
        self.counts[value] = self.counts.get(value, 0) + times
        self.n += times
        self.total += value * times

    def percentile(self, pct):
        if self.n == 0:
            raise Refusal("a percentile of an empty series is undefined")
        if not 0 < pct <= 100:
            raise Refusal("percentile %r is outside (0, 100]" % pct)
        # ceil(pct/100 * n) without floating point, so the rank is exact.
        rank = -((-pct * self.n) // 100)
        seen = 0
        for value in sorted(self.counts):
            seen += self.counts[value]
            if seen >= rank:
                return value
        raise Refusal("the cumulative histogram did not reach rank %d" % rank)

    def mean(self):
        if self.n == 0:
            raise Refusal("the mean of an empty series is undefined")
        return self.total / self.n

    def maximum(self):
        if self.n == 0:
            raise Refusal("the maximum of an empty series is undefined")
        return max(self.counts)

    def minimum(self):
        if self.n == 0:
            raise Refusal("the minimum of an empty series is undefined")
        return min(self.counts)

    def zero_buckets(self):
        return self.counts.get(0, 0)


class Series:
    """One bucketed demand series, held whole so the passes over it are exact.

    `values` is the dense sequence of bucket values; `bucket_seconds` is the
    width of one bucket. `first_epoch` is the UTC epoch of the first bucket
    where the trace carries one, and None where the source is anonymised and
    publishes no wall clock.
    """

    def __init__(self, values, bucket_seconds, first_epoch=None,
                 integer=True, unit="requests per bucket"):
        if bucket_seconds <= 0:
            raise Refusal("a bucket width must be positive, got %r"
                          % bucket_seconds)
        self.values = values
        self.bucket_seconds = bucket_seconds
        self.first_epoch = first_epoch
        self.integer = integer
        self.unit = unit

    def __len__(self):
        return len(self.values)

    def histogram(self):
        hist = Histogram()
        for value in self.values:
            hist.add(value)
        return hist

    def reaggregate(self, bucket_seconds):
        """Re-bucket by **summing**, never averaging.

        Refuses a bucket that is not a whole multiple of the native one: a
        1 s series cannot answer a 90 s question without inventing how to
        split a bucket, and a series cannot be asked for a bucket finer than
        it holds at all.
        """
        if bucket_seconds < self.bucket_seconds:
            raise Refusal(
                "refusing to report at %d s from a series whose native bucket "
                "is %d s: that figure would have to be interpolated, and "
                "nothing here is interpolated"
                % (bucket_seconds, self.bucket_seconds))
        if bucket_seconds % self.bucket_seconds:
            raise Refusal(
                "refusing to re-aggregate a %d s series to %d s: %d is not a "
                "whole multiple of %d, so the requested buckets do not line up "
                "with the ones held"
                % (self.bucket_seconds, bucket_seconds, bucket_seconds,
                   self.bucket_seconds))
        if bucket_seconds == self.bucket_seconds:
            return self

        factor = bucket_seconds // self.bucket_seconds
        # Align on absolute epoch multiples of the target bucket where the
        # series carries a wall clock, so the result lines up with any other
        # series cut at the same width. The leading bucket is then partly
        # covered, which is recorded rather than hidden.
        offset = 0
        first = self.first_epoch
        if first is not None:
            lead = first % bucket_seconds
            if lead % self.bucket_seconds:
                raise Refusal(
                    "the series starts at epoch %d, which is not aligned to "
                    "its own %d s bucket" % (first, self.bucket_seconds))
            offset = lead // self.bucket_seconds
            first = first - lead

        out = array("q" if self.integer else "d")
        acc = 0
        filled = offset
        for value in self.values:
            acc += value
            filled += 1
            if filled == factor:
                out.append(acc)
                acc = 0
                filled = 0
        if filled:
            out.append(acc)
        return Series(out, bucket_seconds, first_epoch=first,
                      integer=self.integer, unit=self.unit)

    def relative_change(self, reference_floor=0):
        """|relative change| between consecutive buckets, under a stated floor.

        A transition out of an empty bucket has no relative change: x/0 is
        undefined, not infinite. Excluding it silently would understate the
        volatility of a mostly-idle series and calling it infinite would make
        the upper percentiles meaningless, so the transition is excluded **and
        counted**, and both numbers are reported. A measurement of this
        statistic is only comparable to another that states the same
        convention.

        `reference_floor` generalises that convention rather than replacing
        it: a transition whose REFERENCE bucket -- the earlier of the pair,
        the one the ratio divides by -- holds at or below the floor is
        excluded too, and counted separately. The floor is a first-class
        argument precisely because it is part of the convention: two
        measurements of this statistic are comparable only when they state the
        same floor, so a caller cannot obtain a floored figure without naming
        the floor it used. `reference_floor=0` is the zero-previous
        convention and nothing else, because no positive count is at or below
        zero.

        Returns `(histogram, excluded_zero_previous, excluded_at_or_below_the
        _floor)`. The two exclusion counts are separate because they are
        different facts: the first is arithmetic (x/0 is undefined) and the
        second is a stated reading of a small-bucket convention.
        """
        if reference_floor < 0:
            raise Refusal("a reference-bucket floor of %r is not a floor"
                          % (reference_floor,))
        hist = Histogram()
        excluded_zero = 0
        excluded_floor = 0
        previous = None
        for value in self.values:
            if previous is not None:
                if previous == 0:
                    excluded_zero += 1
                elif previous <= reference_floor:
                    excluded_floor += 1
                else:
                    hist.add(abs(value - previous) / previous)
            previous = value
        return hist, excluded_zero, excluded_floor

    def signed_change(self, reference_floor=0):
        """The DIRECTION of each transition, under `relative_change`'s rules.

        `relative_change` divides by the earlier bucket and takes `abs`, so
        the sign is discarded before any record is written and no reader
        downstream can recover it. Three declared family behaviours reduce to
        a direction and to nothing else -- `step-up`'s transition is upward,
        `step-down`'s is downward, `ramp`'s movement is sustained in one
        direction -- so until this statistic existed `step-up` and
        `step-down` declared the SAME clause set and `classify` returned a
        multi-match refusal for any window satisfying either.

        Conventions, every one of them shared with `relative_change` so the
        two are comparable, and the figures stated rather than implied:

        * The sign is the sign of `value - previous`: the LATER bucket minus
          the earlier one. A transition is upward when the series rises.
        * The magnitude is `abs(value - previous) / previous` -- divided by
          the REFERENCE bucket, the earlier one -- exactly as the unsigned
          statistic computes it. The two halves are therefore a partition of
          it: `rise` and `fall` together hold every value the unsigned
          histogram holds, which is the invariant the suite grades rather
          than a property it assumes.
        * The floor applies to the REFERENCE bucket, the one the ratio
          divides by, which is the side `relative_change` floors. Stating
          which side is not pedantry: flooring the later bucket would admit
          a transition out of a bucket too small to divide by, which is the
          whole reason the floor exists.
        * A transition out of an empty bucket is excluded AND counted, and a
          transition out of a bucket at or below the floor is excluded and
          counted separately -- the same two facts, kept separate for the
          same reason: the first is arithmetic and the second is a reading.
        * A transition of exactly zero is neither upward nor downward. It is
          counted FLAT rather than folded into either side, because folding
          it would make "sustained in one direction" true across a stretch
          that does not move at all.

        A DIRECTIONAL RUN is a maximal run of consecutive transitions sharing
        one sign. A flat transition BREAKS a run, and so does an excluded
        one: a run claimed across a transition this statistic did not measure
        would be a claim about buckets it cannot see. That is the strict
        reading, and it is the one a `ramp` clause needs -- the alternative,
        carrying a run through an unmeasured transition, would let a ramp be
        asserted over a gap.

        Returns a dict. `rise` and `fall` are magnitude histograms; `up`,
        `down` and `flat` are transition counts; the run figures are the
        longest and median directional runs on each side.
        """
        if reference_floor < 0:
            raise Refusal("a reference-bucket floor of %r is not a floor"
                          % (reference_floor,))
        rise = Histogram()
        fall = Histogram()
        rising_runs = Histogram()
        falling_runs = Histogram()
        up = down = flat = 0
        excluded_zero = 0
        excluded_floor = 0
        run_sign = 0
        run_length = 0

        def close_run():
            if run_length:
                (rising_runs if run_sign > 0 else falling_runs).add(
                    run_length)

        previous = None
        for value in self.values:
            if previous is not None:
                if previous == 0:
                    excluded_zero += 1
                    close_run()
                    run_sign, run_length = 0, 0
                elif previous <= reference_floor:
                    excluded_floor += 1
                    close_run()
                    run_sign, run_length = 0, 0
                else:
                    magnitude = abs(value - previous) / previous
                    sign = (value > previous) - (value < previous)
                    if sign > 0:
                        up += 1
                        rise.add(magnitude)
                    elif sign < 0:
                        down += 1
                        fall.add(magnitude)
                    else:
                        flat += 1
                    if sign == 0 or sign != run_sign:
                        close_run()
                        run_sign = sign
                        run_length = 1 if sign else 0
                    else:
                        run_length += 1
            previous = value
        close_run()

        # `ramp` is declared as sustained movement in ONE direction and does
        # not say which, so it needs a direction-agnostic run figure. The
        # longest directional run is the longer of the two sides, never their
        # sum: a rise of three followed by a fall of three is two runs of
        # three, not one of six, and summing them would report sustained
        # movement across a reversal.
        directional = Histogram()
        for half in (rising_runs, falling_runs):
            for length, times in half.counts.items():
                directional.add(length, times)

        return {
            "rise": rise,
            "fall": fall,
            "up": up,
            "down": down,
            "flat": flat,
            "rising_runs": rising_runs,
            "falling_runs": falling_runs,
            "directional_runs": directional,
            "excluded_zero_previous": excluded_zero,
            "excluded_at_or_below_the_floor": excluded_floor,
        }

    def runs_above(self, level):
        """Lengths of the maximal runs of buckets strictly above `level`."""
        lengths = Histogram()
        inside = 0
        run = 0
        for value in self.values:
            if value > level:
                run += 1
            elif run:
                lengths.add(run)
                inside += run
                run = 0
        if run:
            lengths.add(run)
            inside += run
        return lengths, inside

    def zero_runs(self):
        """Lengths of the maximal runs of empty buckets."""
        lengths = Histogram()
        inside = 0
        run = 0
        for value in self.values:
            if value == 0:
                run += 1
            elif run:
                lengths.add(run)
                inside += run
                run = 0
        if run:
            lengths.add(run)
            inside += run
        return lengths, inside

    def autocorrelation(self, lag):
        """Pearson autocorrelation at `lag` buckets, or None if it will not fit."""
        n = len(self.values)
        if lag <= 0 or lag > n // 2:
            return None
        mean = sum(self.values) / n
        denominator = 0.0
        for value in self.values:
            delta = value - mean
            denominator += delta * delta
        if denominator == 0.0:
            return None
        numerator = 0.0
        values = self.values
        for i in range(n - lag):
            numerator += (values[i] - mean) * (values[i + lag] - mean)
        return numerator / denominator


# ---------------------------------------------------------------------------
# The stated small-bucket floor on |relative change|
#
# A measurement of this statistic is only comparable to another that states the
# same convention, so the floor is reported as part of every figure computed
# under it. The floor is IDENTIFIED, not fitted: the quantity it is about is a
# request RATE, and the candidate rate is the smallest non-zero whole one. What
# the data then supplies is whether that rate is the only whole one the series'
# own stable window admits -- which is a check on the reading, not a search for
# a threshold.
# ---------------------------------------------------------------------------

#: The counts-per-bucket floor is `CANDIDATE_FLOOR_REQUESTS_PER_SECOND` times
#: the series' own bucket width. One request per second is the smallest
#: non-zero whole rate a request series can carry, and "near-idle" for a
#: request series means at or below it.
CANDIDATE_FLOOR_REQUESTS_PER_SECOND = 1

#: The band of integer counts-per-bucket floors the identification is scanned
#: over. Deliberately wider than the window it finds on any held series: the
#: identification refuses a window that touches either edge, because a window
#: cut off by the scan is not the series' own window.
FLOOR_SCAN_COUNTS = (30, 100)

#: Where the identification window is read at: the number of decimals the
#: figures are compared at. The floor moves the figures continuously, so a
#: window only exists relative to a stated reporting precision.
FLOOR_WINDOW_DECIMALS = 3

REFERENCE_FLOOR_RULE = (
    "a transition whose REFERENCE bucket -- the earlier of the pair, the one "
    "the ratio divides by -- holds at or below a stated floor is excluded and "
    "counted, exactly as a transition out of an empty bucket is. The floor is "
    "stated as a request RATE and converted to counts per bucket by the "
    "series' own width, because a count floor means different things at "
    "different widths. Two figures for this statistic are comparable only "
    "when they state the same floor, so every figure computed under one "
    "carries it"
)

FLOOR_IDENTIFICATION_RULE = (
    "the candidate floor is the smallest non-zero whole request rate, which "
    "is one request per second, converted to this series' own bucket width. "
    "What the series supplies is the IDENTIFICATION WINDOW: the maximal run "
    "of consecutive integer floors containing the candidate over which p50, "
    "p90, p99 and the maximum are all constant at the reported precision. "
    "The identification holds when the candidate is the only whole rate "
    "inside that window -- a window admitting two whole rates would not pin "
    "the rate, and one admitting none would not contain the candidate at all. "
    "No threshold is searched for and no figure is fitted here: the rate is a "
    "reading of the convention and the window is the evidence that the "
    "reading is the only whole one the series admits"
)


def floor_identification(series, scan=FLOOR_SCAN_COUNTS,
                         decimals=FLOOR_WINDOW_DECIMALS,
                         requests_per_second=CANDIDATE_FLOOR_REQUESTS_PER_SECOND):
    """The identification window around the candidate floor, or a refusal.

    Scanned once rather than per floor: the ratios are grouped by their
    reference bucket, the floors are walked downwards and each group is folded
    in as the floor passes it, so the series is read once however wide the
    scan. The percentiles are then exact selections over the accumulated
    histogram, computed by `Histogram.percentile`, which is the component's one
    percentile rule.
    """
    low, high = scan
    if not 0 <= low < high:
        raise Refusal("the floor scan band %r is not an ascending band of "
                      "non-negative counts" % (scan,))
    candidate = requests_per_second * series.bucket_seconds
    if not low < candidate < high:
        raise Refusal(
            "the candidate floor of %d request(s) per second is %d counts per "
            "%d s bucket, which is not strictly inside the scan band %d..%d. "
            "A candidate on the edge of the band has no window to be read in"
            % (requests_per_second, candidate, series.bucket_seconds, low,
               high))

    # One pass. `above` holds every transition whose reference bucket is above
    # the top of the band; `by_reference` holds the rest, keyed by reference
    # count, so walking the floor down folds each group in exactly once.
    above = []
    by_reference = {}
    zero_previous = 0
    previous = None
    for value in series.values:
        if previous is not None:
            if previous == 0:
                zero_previous += 1
            else:
                ratio = abs(value - previous) / previous
                if previous > high:
                    above.append(ratio)
                else:
                    by_reference.setdefault(previous, []).append(ratio)
        previous = value

    hist = Histogram()
    for ratio in above:
        hist.add(ratio)
    rows = {}
    for floor in range(high, low - 1, -1):
        # At `floor`, the included transitions are those with reference > floor.
        # Walking down from `high`, the group at `floor + 1` joins here.
        for ratio in by_reference.get(floor + 1, ()):
            hist.add(ratio)
        if hist.n == 0:
            rows[floor] = None
            continue
        rows[floor] = {
            "excluded_at_or_below_the_floor": sum(
                len(v) for k, v in by_reference.items() if k <= floor),
            "transitions_included": hist.n,
            "p50": q(hist.percentile(50)),
            "p90": q(hist.percentile(90)),
            "p99": q(hist.percentile(99)),
            "max": q(hist.maximum()),
            "mean": q(hist.mean()),
        }

    def shape(floor):
        row = rows.get(floor)
        if row is None:
            return None
        return tuple(round(row[name], decimals)
                     for name in ("p50", "p90", "p99", "max"))

    target = shape(candidate)
    if target is None:
        raise Refusal(
            "no transition of this series survives a floor of %d counts per "
            "bucket, so the candidate floor has no distribution to identify"
            % candidate)
    first = candidate
    while first - 1 >= low and shape(first - 1) == target:
        first -= 1
    last = candidate
    while last + 1 <= high and shape(last + 1) == target:
        last += 1
    if first == low or last == high:
        raise Refusal(
            "the identification window %d..%d touches the scan band %d..%d, "
            "so it is the band's edge rather than the series' own window. "
            "Widen the band and re-measure rather than reporting a window cut "
            "off by it" % (first, last, low, high))

    whole_rates = [r * series.bucket_seconds
                   for r in range(1, high // series.bucket_seconds + 1)
                   if first <= r * series.bucket_seconds <= last]
    if whole_rates != [candidate]:
        raise Refusal(
            "the identification window %d..%d admits the whole rate(s) %s "
            "counts per bucket and the candidate is %d. A window admitting "
            "more than one whole rate does not pin the rate, and the "
            "convention is about a rate"
            % (first, last, ", ".join(str(r) for r in whole_rates) or "none",
               candidate))

    row = rows[candidate]
    return {
        "rule": FLOOR_IDENTIFICATION_RULE,
        "convention": REFERENCE_FLOOR_RULE,
        "bucket_seconds": series.bucket_seconds,
        "requests_per_second": requests_per_second,
        "floor_counts_per_bucket": candidate,
        "scan_band_counts": [low, high],
        "reported_decimals": decimals,
        "window_first_count": first,
        "window_last_count": last,
        "window_width_counts": last - first + 1,
        "whole_rates_inside_the_window": [candidate],
        "transitions_total": max(len(series) - 1, 0),
        "transitions_included": row["transitions_included"],
        "transitions_excluded_zero_previous": zero_previous,
        "transitions_excluded_at_or_below_the_floor":
            row["excluded_at_or_below_the_floor"],
        "p50": row["p50"],
        "p90": row["p90"],
        "p99": row["p99"],
        "max": row["max"],
        "mean": row["mean"],
    }


def peak_shape(hist, total, maximum):
    """How much of the excursion one bucket carries.

    `peak_to_mean` alone cannot distinguish a sustained busy period from one
    spike: a single bucket 12x the 99th percentile produces the same figure as
    a week of elevated demand. Both are reported here so the headline ratio is
    never read as the shape of the series.
    """
    p99 = hist.percentile(99)
    return {
        "what_it_is": "the shape behind peak_to_mean: a high ratio carried by "
                      "one bucket is a spike, the same ratio spread over many "
                      "is a sustained excursion. Neither is better; they are "
                      "different series",
        "buckets_at_the_peak": hist.counts.get(maximum, 0),
        "peak_share_of_total": q(maximum / total) if total else None,
        "peak_over_p99": q(maximum / p99) if p99 else None,
        "buckets_above_p99": sum(count for value, count in hist.counts.items()
                                 if value > p99),
    }


def series_block(series, levels=RUN_LEVEL_PERCENTILES, exact_total=None):
    """The measured block one series contributes to a record.

    `exact_total` is for a series whose values were scaled down from exact
    integers on the way in: summing the scaled floats is order-dependent in
    its last bits, so the caller passes the total it computed once from the
    integers and the mean is derived from that. Percentiles, minimum and
    maximum are selections of stored values and need no such care.
    """
    hist = series.histogram()
    n = len(series)
    total = hist.total if exact_total is None else exact_total
    mean = (total / n) if n else 0.0
    maximum = hist.maximum()

    block = {
        "bucket_seconds": series.bucket_seconds,
        "unit": series.unit,
        "buckets": n,
        "span_seconds": n * series.bucket_seconds,
        "percentile_rule": PERCENTILE_RULE,
        "total": q(total),
        "mean": q(mean),
        "minimum": q(hist.minimum()),
        "p05": q(hist.percentile(5)),
        "p50": q(hist.percentile(50)),
        "p90": q(hist.percentile(90)),
        "p99": q(hist.percentile(99)),
        "max": q(maximum),
        "peak_to_mean": q(maximum / mean) if mean else None,
        "peak_shape": peak_shape(hist, total, maximum),
        "distinct_values": len(hist.counts),
        "zero_buckets": hist.zero_buckets(),
        "zero_bucket_fraction": q(hist.zero_buckets() / n),
    }
    if series.first_epoch is not None:
        block["first_bucket_epoch_utc"] = series.first_epoch
        block["last_bucket_epoch_utc"] = (
            series.first_epoch + (n - 1) * series.bucket_seconds)

    change, excluded, _floored = series.relative_change()
    block["relative_change"] = {
        "definition": "abs(value - previous) / previous between consecutive "
                      "buckets",
        "zero_previous_convention": "excluded and counted; x/0 is undefined, "
                                    "not infinite",
        "transitions_total": max(n - 1, 0),
        "transitions_included": change.n,
        "transitions_excluded_zero_previous": excluded,
    }
    if change.n:
        block["relative_change"].update({
            "p50": q(change.percentile(50)),
            "p90": q(change.percentile(90)),
            "p99": q(change.percentile(99)),
            "max": q(change.maximum()),
            "mean": q(change.mean()),
        })

    signed = series.signed_change()
    block["signed_change"] = {
        "definition": "the sign of (value - previous) between consecutive "
                      "buckets; magnitude is abs(value - previous) / "
                      "previous, divided by the REFERENCE bucket, exactly as "
                      "relative_change computes it",
        "sign_is_attributed_to": "the later bucket minus the earlier one, so "
                                 "a transition is upward when the series "
                                 "rises",
        "floor_applies_to": "the reference bucket, the earlier one, which is "
                            "the side the ratio divides by and the side "
                            "relative_change floors",
        "zero_previous_convention": "excluded and counted, as in "
                                    "relative_change",
        "flat_convention": "a transition of exactly zero is neither upward "
                           "nor downward and is counted flat, never folded "
                           "into a side: folding it would make `sustained in "
                           "one direction` true across a stretch that does "
                           "not move",
        "directional_run_rule": "a maximal run of consecutive transitions "
                                "sharing one sign. A flat transition breaks "
                                "a run and so does an excluded one, because "
                                "a run claimed across a transition this "
                                "statistic did not measure would be a claim "
                                "about buckets it cannot see",
        "partitions_relative_change": "rise and fall together hold every "
                                      "value the unsigned histogram holds",
        "transitions_total": max(n - 1, 0),
        "transitions_upward": signed["up"],
        "transitions_downward": signed["down"],
        "transitions_flat": signed["flat"],
        "transitions_excluded_zero_previous":
            signed["excluded_zero_previous"],
        "directional_run_side_rule": "the longest directional run is the "
                                     "longer of the two sides, never their "
                                     "sum: a rise of three followed by a "
                                     "fall of three is two runs of three, "
                                     "and summing them would report "
                                     "sustained movement across a reversal",
    }
    if signed["directional_runs"].n:
        block["signed_change"].update({
            "longest_directional_run_transitions":
                signed["directional_runs"].maximum(),
            "p50_directional_run_transitions":
                signed["directional_runs"].percentile(50),
        })
    if signed["up"]:
        block["signed_change"].update({
            "rise_p50": q(signed["rise"].percentile(50)),
            "rise_p90": q(signed["rise"].percentile(90)),
            "rise_p99": q(signed["rise"].percentile(99)),
            "rise_max": q(signed["rise"].maximum()),
            "longest_rising_run_transitions":
                signed["rising_runs"].maximum(),
            "p50_rising_run_transitions":
                signed["rising_runs"].percentile(50),
        })
    if signed["down"]:
        block["signed_change"].update({
            "fall_p50": q(signed["fall"].percentile(50)),
            "fall_p90": q(signed["fall"].percentile(90)),
            "fall_p99": q(signed["fall"].percentile(99)),
            "fall_max": q(signed["fall"].maximum()),
            "longest_falling_run_transitions":
                signed["falling_runs"].maximum(),
            "p50_falling_run_transitions":
                signed["falling_runs"].percentile(50),
        })

    block["run_rule"] = RUN_RULE
    runs = {}
    for pct in levels:
        level = hist.percentile(pct)
        lengths, inside = series.runs_above(level)
        entry = {
            "level": q(level),
            "runs": lengths.n,
            "buckets_inside_runs": inside,
            "buckets_inside_runs_fraction": q(inside / n),
        }
        if lengths.n:
            entry.update({
                "longest_run_buckets": lengths.maximum(),
                "p50_run_buckets": lengths.percentile(50),
                "p90_run_buckets": lengths.percentile(90),
                "mean_run_buckets": q(lengths.mean()),
            })
        runs["above_p%02d" % pct] = entry
    block["runs_above"] = runs

    idle_lengths, idle_inside = series.zero_runs()
    idle = {
        "runs": idle_lengths.n,
        "buckets_inside_runs": idle_inside,
        "buckets_inside_runs_fraction": q(idle_inside / n),
    }
    if idle_lengths.n:
        idle.update({
            "longest_run_buckets": idle_lengths.maximum(),
            "p50_run_buckets": idle_lengths.percentile(50),
            "p90_run_buckets": idle_lengths.percentile(90),
            "mean_run_buckets": q(idle_lengths.mean()),
        })
    block["idle_runs"] = idle

    # A named period this series cannot carry is reported as not tested, with
    # the reason. Dropping the row silently would let two widths of the same
    # trace report "the strongest named period" over different candidate sets
    # with nothing saying so.
    lags = []
    strongest = None
    tested = []
    for period in CALENDAR_PERIODS:
        row = {"period_seconds": period}
        if period % series.bucket_seconds:
            row.update({
                "tested": False,
                "not_tested_because": "a %d s period is not a whole multiple "
                                      "of this series' %d s bucket"
                                      % (period, series.bucket_seconds),
            })
            lags.append(row)
            continue
        lag = period // series.bucket_seconds
        row["lag_buckets"] = lag
        value = series.autocorrelation(lag)
        if value is None:
            row.update({
                "tested": False,
                "not_tested_because": "a lag of %d buckets does not fit in "
                                      "half of this series' %d buckets"
                                      % (lag, len(series)),
            })
            lags.append(row)
            continue
        row.update({"tested": True, "autocorrelation": q(value)})
        lags.append(row)
        tested.append(period)
        if strongest is None or value > strongest[1]:
            strongest = (period, value)
    block["periodicity"] = {
        "rule": PERIODICITY_RULE,
        "lags": lags,
        "periods_tested_seconds": tested,
        "strongest_named_period_seconds": strongest[0] if strongest else None,
    }
    return block


def resolution_comparison(native_seconds):
    """Native resolution against each candidate observation interval."""
    rows = []
    for interval in CANDIDATE_OBSERVATION_INTERVALS:
        if native_seconds < interval:
            verdict = "finer"
        elif native_seconds == interval:
            verdict = "equal"
        else:
            verdict = "coarser"
        rows.append({"candidate_interval_seconds": interval,
                     "native_is": verdict})
    coarser = [r for r in rows if r["native_is"] == "coarser"]
    limit = None
    if coarser:
        limit = (
            "no figure finer than %d s is emitted for this trace, and nothing "
            "is interpolated: a window cut from it carries a declared "
            "interpolation limit of %d s" % (native_seconds, native_seconds))
    return {
        "native_bucket_seconds": native_seconds,
        "candidates": rows,
        "coarser_than_candidates": [r["candidate_interval_seconds"]
                                    for r in coarser],
        "interpolation_limit": limit,
    }


# ---------------------------------------------------------------------------
# Reading each trace
# ---------------------------------------------------------------------------

def fields(line, count, path, where):
    """Split a row into exactly `count` fields, or refuse saying why.

    A bare `split(",")` followed by a fixed unpack turns a short, long or
    truncated row into a ValueError traceback, which is not what this tool
    promises: it refuses, and the refusal names the file and the row.
    """
    parts = line.rstrip("\n").split(",")
    if len(parts) != count:
        raise Refusal("%s: %s has %d fields, not the documented %d: %r"
                      % (path, where, len(parts), count, line.rstrip("\n")))
    return parts


def whole_number(text, path, where):
    """An integer field, or a refusal naming the field that is not one."""
    try:
        return int(text)
    except ValueError:
        raise Refusal("%s: %s is not a whole number but %r"
                      % (path, where, text))


def read_dense_csv(path):
    """A committed dense `epoch_utc,requests` series, read in one pass."""
    values = array("q")
    first = None
    expected = None
    with open(path, encoding="utf-8") as handle:
        header = handle.readline().strip()
        if header != "epoch_utc,requests":
            raise Refusal("%s does not carry the documented header "
                          "'epoch_utc,requests' but %r" % (path, header))
        for number, line in enumerate(handle, start=2):
            where = "row %d" % number
            epoch_text, count_text = fields(line, 2, path, where)
            epoch = whole_number(epoch_text, path, where + "'s epoch")
            if first is None:
                first = epoch
                expected = epoch
            elif epoch != expected:
                raise Refusal(
                    "%s is documented as dense but jumps from %d to %d; a "
                    "gap cannot be read as a zero without saying so"
                    % (path, expected - 1, epoch))
            expected = epoch + 1
            values.append(whole_number(count_text, path, where + "'s count"))
    if first is None:
        raise Refusal("%s carries a header and no rows" % path)
    return Series(values, 1, first_epoch=first)


def reaggregation_cross_check(series, committed_path):
    """Check the re-aggregated series against the committed one of that width.

    `extract_series.py` wrote both widths independently from the same decoded
    records, so the coarser committed file is an independent witness: if
    summing the finer series reproduces it bucket for bucket, the
    re-aggregation sums rather than averages and aligns on the same absolute
    boundaries. Recorded as a result, not asserted.
    """
    if not os.path.exists(committed_path):
        return {"checked_against": committed_path, "present": False,
                "identical": None,
                "note": "the committed coarser series is not on disk, so the "
                        "re-aggregation has no independent witness in this run"}
    reference = []
    with open(committed_path, encoding="utf-8") as handle:
        handle.readline()
        for number, line in enumerate(handle, start=2):
            where = "row %d" % number
            epoch_text, count_text = fields(line, 2, committed_path, where)
            reference.append((
                whole_number(epoch_text, committed_path, where + "'s epoch"),
                whole_number(count_text, committed_path, where + "'s count")))
    identical = (
        len(reference) == len(series)
        and series.first_epoch == reference[0][0]
        and all(series.values[i] == reference[i][1]
                for i in range(len(reference))))
    return {
        "checked_against": committed_path.split("Datasets/")[-1],
        "present": True,
        "bucket_seconds": series.bucket_seconds,
        "buckets_reaggregated": len(series),
        "buckets_committed": len(reference),
        "identical": identical,
        "note": "the coarser series was written independently from the same "
                "decoded records, so agreeing with it bucket for bucket is an "
                "independent witness that re-aggregation sums and aligns",
    }


def worldcup_provider_dates(readme_path):
    """day number -> the provider's own date for it, from worldcup-readme.txt."""
    dates = {}
    pattern = re.compile(r"^wc_day(\d+)_\d+\.gz\s+(\w+)\s+(\d+),\s*(\d{4})")
    with open(readme_path, encoding="utf-8", errors="replace") as handle:
        for line in handle:
            match = pattern.match(line.strip())
            if not match:
                continue
            day = int(match.group(1))
            month = MONTHS.get(match.group(2))
            if month is None:
                raise Refusal("worldcup-readme.txt names month %r, which is "
                              "not a month" % match.group(2))
            dates[day] = "%s-%02d-%02d" % (match.group(4), month,
                                           int(match.group(3)))
    if not dates:
        raise Refusal("%s carries no `wc_dayX_Y.gz <date>` lines, so the "
                      "per-day table has no provider dates" % readme_path)
    return dates


def worldcup_day_table(series, dates):
    """One row per provider day, cut on the provider's own boundary.

    A day the trace holds no record for is a row reading zero, not a missing
    row: the provider states days 1 to 4 are empty, and a blank would make
    that indistinguishable from a decoding failure.
    """
    midnight_utc = calendar.timegm(
        tuple(int(p) for p in WORLDCUP_DAY_ONE.split("-")) + (0, 0, 0, 0, 0, 0)
    ) - WORLDCUP_UTC_OFFSET
    first = series.first_epoch
    last = first + len(series) - 1
    rows = []
    for day in range(1, WORLDCUP_DAYS + 1):
        start = midnight_utc + (day - 1) * 86400
        end = start + 86400
        lo = max(start, first)
        hi = min(end - 1, last)
        hist = Histogram()
        with_data = 0
        if lo <= hi:
            with_data = hi - lo + 1
            for i in range(lo - first, hi - first + 1):
                hist.add(series.values[i])
        # A day the trace does not reach at all is a row reading zero: the
        # provider states those days carry no records, so the absence is the
        # measurement. A day the trace reaches only part of is NOT zero-filled
        # -- README.md's conventions say coverage is labelled, never
        # zero-filled, and a mean over 86400 buckets of which 1783 were
        # observed is an artifact, not a figure. Those days are measured over
        # the buckets actually covered and carry the coverage beside it.
        covered = with_data
        partial = 0 < covered < 86400
        if covered == 0:
            hist.add(0, 86400)
        mean = hist.mean()
        rows.append({
            "day": day,
            "provider_date": dates.get(day),
            "buckets": hist.n,
            "buckets_covered": covered,
            "coverage": ("the whole day" if covered == 86400 else
                         "no records: the provider states this day is empty"
                         if covered == 0 else
                         "partial -- every figure in this row is measured "
                         "over the %d buckets covered, not over the day"
                         % covered),
            "partial_coverage": partial,
            "total": hist.total,
            "mean": q(mean),
            "p05": q(hist.percentile(5)),
            "p50": q(hist.percentile(50)),
            "peak": q(hist.maximum()),
            "peak_to_mean": q(hist.maximum() / mean) if mean else None,
            "zero_bucket_fraction": q(hist.zero_buckets() / hist.n),
        })
    return {
        "day_boundary": "the provider's own: 00:00:00 to 23:59:59 local time "
                        "in Paris (worldcup-readme.txt), not UTC",
        "row_label": "Provider date",
        "utc_offset_seconds": WORLDCUP_UTC_OFFSET,
        "utc_offset_is_constant_because":
            "the 1998-04-26 .. 1998-07-26 span lies entirely inside that "
            "year's European summer time, so no transition falls inside the "
            "trace",
        "day_one_provider_date": WORLDCUP_DAY_ONE,
        "day_numbers": WORLDCUP_DAYS,
        "covered_column_means": "The **Covered** column is the number of "
                                "buckets of that day the trace reaches, not "
                                "the number that are non-empty: an interior "
                                "day reads 86400 and still holds empty "
                                "seconds, which the zero fraction reports.",
        "days_empty_by_provider_statement": sum(
            1 for r in rows if r["buckets_covered"] == 0),
        "days_with_records": sum(
            1 for r in rows if r["buckets_covered"] > 0),
        "days_partly_covered": sum(
            1 for r in rows if r.get("partial_coverage")),
        "rows": rows,
    }


def read_wikipedia(path):
    values = array("q")
    first = None
    previous = None
    with open(path, encoding="utf-8") as handle:
        header = handle.readline().strip()
        if header != "timestamp_utc,views":
            raise Refusal("%s does not carry the documented header "
                          "'timestamp_utc,views' but %r" % (path, header))
        for number, line in enumerate(handle, start=2):
            where = "row %d" % number
            stamp, views = fields(line.strip(), 2, path, where)
            if len(stamp) != 10 or not stamp.isdigit():
                raise Refusal("%s carries timestamp %r, which is not a "
                              "YYYYMMDDHH key" % (path, stamp))
            epoch = calendar.timegm((int(stamp[0:4]), int(stamp[4:6]),
                                     int(stamp[6:8]), int(stamp[8:10]),
                                     0, 0, 0, 0, 0))
            if first is None:
                first = epoch
            elif epoch != previous + 3600:
                raise Refusal(
                    "%s jumps from %r to %r; the series is read as dense "
                    "hourly buckets and a gap cannot be read as a zero "
                    "without saying so" % (path, previous, stamp))
            previous = epoch
            values.append(whole_number(views, path, where + "'s views"))
    if first is None:
        raise Refusal("%s carries a header and no rows" % path)
    return Series(values, 3600, first_epoch=first, unit="page views per bucket")


def read_azure(path):
    """Stream the invocation day files out of the .tar.xz without extracting.

    The archive is never written to disk: `tarfile` opens the xz stream and
    each day file is read member by member, the same way the Alibaba shards
    are streamed. No derived series lands under `Datasets/` to be ignored or
    committed by accident.
    """
    day_minutes = []
    trigger_totals = {}
    function_totals = {}
    day_names = []
    with tarfile.open(path, "r:xz") as archive:
        members = sorted(
            name for name in archive.getnames()
            if re.fullmatch(r"invocations_per_function_md\.anon\.d\d{2}\.csv",
                            name))
        if not members:
            raise Refusal("%s holds no invocations_per_function_md day files"
                          % path)
        for name in members:
            handle = archive.extractfile(name)
            if handle is None:
                raise Refusal("%s: %s is not a regular file" % (path, name))
            header = handle.readline().decode("utf-8").strip().split(",")
            if tuple(header) != AZURE_COLUMNS:
                raise Refusal(
                    "%s: %s carries %d header columns, not the documented "
                    "%d -- four identifier fields then the %d minute buckets. "
                    "A day file is refused rather than padded, because a "
                    "short row padded to %d minutes is a fabricated bucket"
                    % (path, name, len(header), len(AZURE_COLUMNS),
                       AZURE_MINUTES, AZURE_MINUTES))
            minutes = [0] * AZURE_MINUTES
            for line in handle:
                parts = line.rstrip(b"\r\n").split(b",")
                if len(parts) != len(AZURE_COLUMNS):
                    raise Refusal(
                        "%s: %s has a row of %d fields, not %d"
                        % (path, name, len(parts), len(AZURE_COLUMNS)))
                counts = list(map(int, parts[4:]))
                trigger = parts[3].decode("utf-8")
                total = sum(counts)
                trigger_totals[trigger] = trigger_totals.get(trigger, 0) + total
                if trigger != AZURE_DEMAND_TRIGGER:
                    continue
                key = parts[2].decode("utf-8")
                function_totals[key] = function_totals.get(key, 0) + total
                for index, value in enumerate(counts):
                    minutes[index] += value
            day_minutes.append(minutes)
            day_names.append(name)
    values = array("q")
    for minutes in day_minutes:
        values.extend(minutes)
    # The identifiers are anonymised and the files carry no wall clock, so the
    # series has no epoch: it is the 14 day files in name order, concatenated.
    series = Series(values, 60, first_epoch=None,
                    unit="http invocations per bucket")
    return series, day_minutes, day_names, trigger_totals, function_totals


def parse_fixed6(text, path, metric):
    """Exactly, as an integer of millionths.

    The aggregation script writes every value with `printf "%.6f"`, so each is
    a decimal with exactly six places and converts to an integer without loss.
    This is not tidiness: summing these as floats makes a bucket's total depend
    on the order the rows arrived in, which is the archive's hash order, so two
    metric families carrying byte-identical rows produce bucket sums that
    differ in their last bits -- and an equality test over them reports a
    difference that is not in the data. Integers of millionths are exact and
    order-independent, which is also what makes the committed records
    reproducible.
    """
    whole, _, fraction = text.partition(".")
    if len(fraction) != 6 or not fraction.isdigit():
        raise Refusal(
            "%s: metric %s carries value %r, which is not the six-decimal "
            "fixed-point form the aggregation script writes. Refusing rather "
            "than falling back to float arithmetic, which would make the "
            "bucket totals depend on row order" % (path, metric, text))
    sign = -1 if whole.startswith("-") else 1
    return sign * (abs(int(whole)) * 1000000 + int(fraction))


MILLIONTHS = 1000000


def read_alibaba(path):
    """Two passes over the single authoritative aggregate.

    Pass one builds the per-timestamp aggregate, the per-metric split and each
    service's total; pass two reads only the entities the stated selection
    rule picks, so nothing per-bucket is held for 1300 services at once. Every
    value is carried as an integer of millionths, so the sums are exact.
    """
    stamps = set()
    by_stamp_metric = {}
    service_mcr_total = {}
    service_buckets = {}
    instance_rows = 0
    with open(path, encoding="utf-8") as handle:
        header = handle.readline().strip()
        expected = "timestamp,msname,metric,sum_value,instance_count"
        if header != expected:
            raise Refusal("%s does not carry the documented header %r but %r"
                          % (path, expected, header))
        for number, line in enumerate(handle, start=2):
            where = "row %d" % number
            stamp_text, service, metric, value_text, _count_text = \
                fields(line, 5, path, where)
            if metric not in ALIBABA_METRICS:
                raise Refusal(
                    "%s carries metric %r, which is outside the eight the "
                    "provenance documents: %s. A row outside the vocabulary "
                    "is refused, not summed into something"
                    % (path, metric, ", ".join(ALIBABA_METRICS)))
            stamp = whole_number(stamp_text, path, where + "'s timestamp")
            value = parse_fixed6(value_text, path, metric)
            stamps.add(stamp)
            bucket = by_stamp_metric.setdefault(metric, {})
            bucket[stamp] = bucket.get(stamp, 0) + value
            instance_rows += 1
            if metric in ALIBABA_MCR:
                service_mcr_total[service] = (
                    service_mcr_total.get(service, 0) + value)
                service_buckets.setdefault(service, set()).add(stamp)

    # Each metric family's _MCR and _RT series compared bucket by bucket, in
    # exact arithmetic. The held aggregate turns out to carry identical values
    # for two of the four families, which means one of each of those pairs is
    # not an independent measurement; a reader taking `consumerMQ_RT` for a
    # response time would be reading a call rate.
    pair_check = {}
    for family in ("consumerRPC", "providerRPC", "consumerMQ", "HTTP"):
        mcr = by_stamp_metric.get(family + "_MCR", {})
        rt = by_stamp_metric.get(family + "_RT", {})
        shared = sorted(set(mcr) & set(rt))
        pair_check[family] = {
            "buckets_compared": len(shared),
            "buckets_identical": sum(1 for s in shared if mcr[s] == rt[s]),
        }

    ordered = sorted(stamps)
    if len(ordered) < 2:
        raise Refusal("%s carries fewer than two buckets" % path)
    step = ordered[1] - ordered[0]
    for earlier, later in zip(ordered, ordered[1:]):
        if later - earlier != step:
            raise Refusal(
                "%s's timestamps are not evenly spaced: %d then %d against a "
                "step of %d" % (path, earlier, later, step))
    if step % 1000:
        raise Refusal("%s's %d ms step is not a whole number of seconds"
                      % (path, step))
    bucket_seconds = step // 1000

    demand_scaled = []
    for stamp in ordered:
        demand_scaled.append(
            sum(by_stamp_metric.get(metric, {}).get(stamp, 0)
                for metric in ALIBABA_MCR))
    demand = array("d", (value / MILLIONTHS for value in demand_scaled))
    series = Series(demand, bucket_seconds, first_epoch=None, integer=False,
                    unit="calls per bucket, summed over every reporting service")

    top = sorted(service_mcr_total, key=lambda s: (-service_mcr_total[s], s))
    chosen = set(top[:TOP_N])
    per_service = {}
    with open(path, encoding="utf-8") as handle:
        handle.readline()
        for number, line in enumerate(handle, start=2):
            where = "row %d" % number
            _stamp, service, metric, value_text, count_text = \
                fields(line, 5, path, where)
            if service not in chosen or metric not in ALIBABA_MCR:
                continue
            entry = per_service.setdefault(
                service, {"calls": 0, "instance_counts": Histogram(),
                          "metrics": {}})
            value = parse_fixed6(value_text, path, metric)
            entry["calls"] += value
            entry["metrics"][metric] = entry["metrics"].get(metric, 0) + value
            entry["instance_counts"].add(
                whole_number(count_text, path, where + "'s instance_count"))

    return {
        "series": series,
        "timestamps": ordered,
        "bucket_seconds": bucket_seconds,
        "by_stamp_metric": by_stamp_metric,
        "service_mcr_total": service_mcr_total,
        "service_buckets": service_buckets,
        "top": top,
        "per_service": per_service,
        "rows": instance_rows,
        "pair_check": pair_check,
        "demand_total_scaled": sum(demand_scaled),
    }


# ---------------------------------------------------------------------------
# The pilot findings SPEC.md's Assumptions already state
# ---------------------------------------------------------------------------

# Each is reproduced or contradicted by name, with the measured value beside
# the claimed one. A finding is `reproduced` only when the measured figure
# equals the claimed one at the claimed figure's own precision: a claim stated
# to three decimals is not checked to six, and a claim stated to six is not
# waved through on three.
PILOT_FINDINGS = [
    {"id": "wikipedia-peak-to-mean",
     "trace": "wikipedia-pageviews",
     "claim": "peak-to-mean ratio 1.6 at 3600 s buckets",
     "claimed": 1.6,
     "field": "series.3600s.peak_to_mean"},
    {"id": "worldcup-qualifying-days",
     "trace": "worldcup98",
     "claim": "37 of 88 days clear both peak >= 200 req/s and p05 >= 20 req/s",
     "claimed": 37,
     "field": "day_structure.pilot_rule.days_clearing_both"},
    {"id": "worldcup-relative-change",
     "trace": "worldcup98",
     "claim": "|relative change| per 60 s bucket, p50 0.050 / p90 0.181 / "
              "p99 0.443 / max 12.467, under the claim's own stated "
              "small-bucket floor of 1 req/s on the reference bucket",
     "claimed": [0.05, 0.181, 0.443, 12.467],
     "field": "series.60s.relative_change.stated_floor.{p50,p90,p99,max}"},
    {"id": "clarknet-amplitude",
     "trace": "clarknet-http",
     "claim": "1 s mean 2.8 and max 45 req/s",
     "claimed": [2.8, 45],
     "field": "series.1s.{mean,max}"},
]

# The pilot's own day rule, reported because the finding is stated in its
# terms. These two figures are the pilot's, quoted so its claim can be
# checked; this story sets no criterion and neither figure is one.
PILOT_DAY_PEAK = 200
PILOT_DAY_P05 = 20

# The claimed maximum of the same distribution. It used to carry no verdict
# while the three percentiles did, because a hypothesis about the other side's
# convention is not a finding. Story 9.7 tested the hypothesis and the floor it
# names reproduces all four figures, so the maximum is now judged with them --
# under the floor, which is reported beside every figure computed under it.
PILOT_RELATIVE_CHANGE_MAX = 12.467


def verdict_for(claimed, measured):
    """`reproduced` when the measured figure agrees at the claim's precision."""
    if measured is None:
        return "contradicted"
    if isinstance(claimed, int) and not isinstance(claimed, bool):
        return "reproduced" if int(measured) == claimed else "contradicted"
    text = repr(float(claimed))
    decimals = len(text.split(".")[1]) if "." in text else 0
    return ("reproduced" if round(float(measured), decimals) == float(claimed)
            else "contradicted")


# ---------------------------------------------------------------------------
# Quantitative claims the committed documents already make
# ---------------------------------------------------------------------------

# Figures `Datasets/raw_data_dictionary.md` and `Datasets/PROVENANCE.md` state
# about the inputs this tool reads. They are checked rather than trusted: a
# number in a committed document that nothing grades is the same failure mode
# as a grader that passes everything, and these are the documents the gate
# already reads on every run.
DOCUMENT_CLAIMS = {
    "worldcup98": [
        ("buckets in the 1 s series", "series.1s.buckets", 7518579),
        ("buckets in the 60 s series", "series.60s.buckets", 125310),
        ("requests in total", "series.1s.total", 1352804107),
        ("first bucket epoch", "series.1s.first_bucket_epoch_utc", 893971817),
        ("last bucket epoch", "series.1s.last_bucket_epoch_utc", 901490395),
        ("day numbers in the trace", "day_structure.day_numbers", 92),
        ("days empty by the provider's statement",
         "day_structure.days_empty_by_provider_statement", 4),
    ],
    "clarknet-http": [
        ("buckets in the 1 s series", "series.1s.buckets", 1209511),
        ("buckets in the 60 s series", "series.60s.buckets", 20160),
        ("requests in total", "series.1s.total", 3328632),
        ("first bucket epoch", "series.1s.first_bucket_epoch_utc", 809582434),
        ("last bucket epoch", "series.1s.last_bucket_epoch_utc", 810791944),
    ],
    "wikipedia-pageviews": [
        ("hourly buckets", "series.3600s.buckets", 2208),
        # Written into both documents by this story's resolution caveat.
        ("peak-to-mean at 3600 s", "series.3600s.peak_to_mean", 1.60475),
    ],
    "alibaba-microservices-v2021": [
        # PROVENANCE.md's provider-facts line still states the provider's own
        # 1,302, with this story's correction stated above it. Both figures
        # are therefore in the documents, and both are checked: the provider's
        # claim is contradicted, this story's correction reproduced.
        ("microservices, as the provider states",
         "per_entity.entities_total", 1302),
        ("microservices, as this story's correction states",
         "per_entity.entities_total", 1303),
        ("buckets of 60 s", "span.buckets", 721),
        ("first timestamp, ms", "span.first_timestamp_ms", 0),
        ("last timestamp, ms", "span.last_timestamp_ms", 43200000),
        # The pair-identity correction both documents now carry.
        ("buckets compared per metric family",
         "metric_vocabulary.pair_identity.families.HTTP.buckets_compared",
         721),
        ("of them identical for HTTP",
         "metric_vocabulary.pair_identity.families.HTTP.buckets_identical",
         721),
        ("of them identical for consumerMQ",
         "metric_vocabulary.pair_identity.families.consumerMQ."
         "buckets_identical", 721),
    ],
    "azure-functions-2019": [
        ("invocation day files", "day_structure.day_numbers", 14),
        ("minute buckets per day file",
         "day_structure.minutes_per_day_file", AZURE_MINUTES),
        # Written into both documents by this story's trigger-split paragraph.
        ("http invocations", "trigger_split.demand_total", 2812026070),
        ("invocations across every trigger",
         "trigger_split.all_triggers_total", 12495810846),
        ("http share of all invocations", "trigger_split.demand_share",
         0.225038),
        ("buckets in the 60 s http series", "series.60s.buckets", 20160),
        ("trigger values the archive carries",
         "trigger_split.groups_found_count", 7),
    ],
}

DOCUMENT_CLAIM_SOURCE = ("Datasets/raw_data_dictionary.md and "
                         "Datasets/PROVENANCE.md")


def resolve_document_claims(records):
    for key, claims in DOCUMENT_CLAIMS.items():
        record = records.get(key)
        if record is None:
            continue
        rows = []
        for label, field, claimed in claims:
            measured = dig(record, field)
            rows.append({
                "claim": label,
                "stated_in": DOCUMENT_CLAIM_SOURCE,
                "field": field,
                "claimed": claimed,
                "measured": measured,
                "verdict": ("reproduced" if measured == claimed
                            else "contradicted"),
            })
        record["document_claims"] = rows


# ---------------------------------------------------------------------------
# AD-27 contradictions
# ---------------------------------------------------------------------------

AD27_SURVEY_CLAUSE = (
    "the available sources are surveyed when the load profiles are created")

AD27_CANDIDATE_CLAUSE = "WorldCup98 and Wikipedia are the candidates"

AD27_SOURCE = ("the architecture decision on scenario sets, AD-27; its "
               "text is quoted in this story's spec record, which is where "
               "the decisions behind this component are cited")


# ---------------------------------------------------------------------------
# Building each record
# ---------------------------------------------------------------------------

def role_sentence(record):
    """The trace's role sentence, assembled from the record's own fields.

    The report's role prose is this string, so the prose is data too: a reader
    cannot find a role claim in the report that is not a field here.
    """
    role = record["role"]
    parts = ["`%s` carries the role `%s`" % (record["trace_key"],
                                             role["assigned"])]
    parts.append(role["assigned_by"])
    for name, value in zip(role["basis_fields"], role["basis_values"]):
        parts.append("`%s` = `%s`" % (name, fmt(value)))
    return "; ".join(parts) + "."


def finish_role(record, assigned, assigned_by, basis, note=None):
    record["role"] = {
        "assigned": assigned,
        "assigned_by": assigned_by,
        "basis_fields": [name for name, _value in basis],
        "basis_values": [q(value) if isinstance(value, (int, float))
                         else value for _name, value in basis],
        "note": note,
    }
    record["role"]["sentence"] = role_sentence(record)


def worldcup_record(datasets):
    series_path = os.path.join(datasets, "WorldCup", "derived",
                               "worldcup98_requests_1s.csv")
    readme_path = os.path.join(datasets, "WorldCup", "worldcup-readme.txt")
    one_second = read_dense_csv(series_path)
    minute = one_second.reaggregate(60)
    dates = worldcup_provider_dates(readme_path)
    days = worldcup_day_table(one_second, dates)

    with_records = [r for r in days["rows"] if r["buckets_covered"] > 0]
    clearing = [r for r in with_records
                if r["peak"] >= PILOT_DAY_PEAK and r["p05"] >= PILOT_DAY_P05]
    clearing_peak = {r["day"] for r in with_records
                     if r["peak"] >= PILOT_DAY_PEAK}
    clearing_p05 = {r["day"] for r in with_records
                    if r["p05"] >= PILOT_DAY_P05}
    days["pilot_rule"] = {
        "rule": "a day clears when its peak is at or above the pilot's "
                "req/s figure and its 5th percentile is at or above the "
                "pilot's floor, both at the series' native 1 s resolution. "
                "Quoted to check the pilot's own claim; neither figure is a "
                "criterion set here",
        "resolution_seconds": 1,
        "peak_at_least": PILOT_DAY_PEAK,
        "p05_at_least": PILOT_DAY_P05,
        "counts_are": "each count is the number of days clearing that test, "
                      "whether or not it clears the other; the two `_not_` "
                      "counts are the exclusive ones",
        "days_considered": len(with_records),
        "days_clearing_both": len(clearing),
        "days_clearing_peak": len(clearing_peak),
        "days_clearing_p05": len(clearing_p05),
        "days_clearing_peak_not_p05": len(clearing_peak - clearing_p05),
        "days_clearing_p05_not_peak": len(clearing_p05 - clearing_peak),
        "days_clearing_neither": len(
            {r["day"] for r in with_records} | set()) - len(
                clearing_peak | clearing_p05),
        "clearing_days": [r["day"] for r in clearing],
    }

    record = {
        "trace_key": "worldcup98",
        "title": "WorldCup98",
        "decoded": True,
        "series_kind": "requests per bucket, from the derived dense series",
        "source": {
            "read": [
                "Datasets/WorldCup/derived/worldcup98_requests_1s.csv",
                "Datasets/WorldCup/worldcup-readme.txt",
            ],
            "regenerated_by": "Datasets/scripts/extract_series.py",
            "committed": False,
            "note": "the derived series is not committed; this record is",
        },
        "resolution": resolution_comparison(1),
        "series": {
            "1s": series_block(one_second),
            "60s": series_block(minute),
        },
        "reaggregation_cross_check": reaggregation_cross_check(
            minute, os.path.join(datasets, "WorldCup", "derived",
                                 "worldcup98_requests_60s.csv")),
        "day_structure": days,
    }
    # The stated-floor reading of the same distribution. Measured, not
    # asserted: the floor is identified by the rule above and the figures
    # under it are what the same arithmetic produces once the floor is named.
    record["series"]["60s"]["relative_change"]["stated_floor"] = \
        floor_identification(minute)
    floored = record["series"]["60s"]["relative_change"]["stated_floor"]
    record["series"]["60s"]["relative_change"]["tail_dispute"] = {
        "figure": "the maximum of the |relative change| distribution",
        "claimed": PILOT_RELATIVE_CHANGE_MAX,
        "measured_under_the_stated_floor": floored["max"],
        "measured_with_no_floor": record["series"]["60s"][
            "relative_change"]["max"],
        "verdict": "reproduced under the claim's own stated floor",
        "resolved_on": "2026-12-22, by Story 9.7",
        "resolution": "one distribution under two stated conventions, not two "
                      "figures one of which is wrong. Excluding a transition "
                      "whose reference bucket holds at or below 1 req/s "
                      "reproduces all four of the claim's figures at the "
                      "precision it states them; this component's own "
                      "convention excludes only transitions out of empty "
                      "buckets and reports the unfloored figures beside them. "
                      "Each figure is comparable only to one stating the same "
                      "floor",
        "what_was_disputed_before": "the body of the distribution matched the "
                                    "claim closely and p50 reproduced "
                                    "outright while the maximum disagreed by "
                                    "two orders of magnitude, so the maximum "
                                    "carried no verdict and neither figure "
                                    "was called authoritative. The "
                                    "hypothesis recorded then -- that the "
                                    "claim excluded or clipped transitions "
                                    "out of very small buckets -- is the one "
                                    "now tested and confirmed",
        "how_it_was_cleared": "by the first of the two routes the earlier "
                              "record named: the other convention was "
                              "identified and the claim reproduced under it. "
                              "The claim is therefore neither superseded nor "
                              "wrong",
        "the_unfloored_maximum_is_not_an_artefact": "the unfloored maximum is "
                                                    "a genuine interior "
                                                    "transition of the "
                                                    "series, from a bucket "
                                                    "holding 1 request to one "
                                                    "holding 1714 at 60 s "
                                                    "bucket index 25376, "
                                                    "inside a narrow band of "
                                                    "near-idle buckets. It is "
                                                    "not an edge effect and "
                                                    "it is not excluded "
                                                    "because it is "
                                                    "inconvenient; it is "
                                                    "excluded by a floor on "
                                                    "the reference bucket, "
                                                    "which is what the claim's "
                                                    "convention does",
        "blocks": "nothing. The blocking dependency this block carried is "
                  "discharged: a volatility or step-size range may be fitted "
                  "to this distribution provided every range names the floor "
                  "it was fitted under",
        "what_a_consumer_must_still_do": "state the floor alongside the "
                                         "figure. A percentile of this "
                                         "statistic quoted without its "
                                         "convention is not comparable to any "
                                         "other, which is the whole content "
                                         "of the finding",
    }
    finish_role(
        record,
        "selected — real-trace window candidate",
        "carried forward from both dataset documents; the measurement is "
        "consistent with it and does not re-derive it",
        [("series.1s.peak_to_mean", record["series"]["1s"]["peak_to_mean"]),
         ("day_structure.days_with_records", days["days_with_records"]),
         ("series.1s.max", record["series"]["1s"]["max"])],
        note="AD-27 already names this trace a candidate, so nothing is "
             "promoted here. What the measurement adds is the day structure a "
             "day-level split would be cut on.")
    return record


def clarknet_record(datasets):
    series_path = os.path.join(datasets, "ClarkNet", "derived",
                               "clarknet_requests_1s.csv")
    one_second = read_dense_csv(series_path)
    minute = one_second.reaggregate(60)
    record = {
        "trace_key": "clarknet-http",
        "title": "ClarkNet-HTTP",
        "decoded": True,
        "series_kind": "requests per bucket, from the derived dense series",
        "source": {
            "read": ["Datasets/ClarkNet/derived/clarknet_requests_1s.csv"],
            "regenerated_by": "Datasets/scripts/extract_series.py",
            "committed": False,
            "note": "the derived series is not committed; this record is",
        },
        "resolution": resolution_comparison(1),
        "series": {
            "1s": series_block(one_second),
            "60s": series_block(minute),
        },
        "reaggregation_cross_check": reaggregation_cross_check(
            minute, os.path.join(datasets, "ClarkNet", "derived",
                                 "clarknet_requests_60s.csv")),
    }
    finish_role(
        record,
        "context only",
        "carried forward from both dataset documents, which already agree on "
        "it; this story does not re-derive it",
        [("series.1s.mean", record["series"]["1s"]["mean"]),
         ("series.1s.max", record["series"]["1s"]["max"])],
        note="The measurement does not contradict the role, but neither does "
             "it assign it: this trace is a request-rate series like the "
             "candidates, and the only measured difference is its amplitude, "
             "which is the smallest held. Whether amplitude bears on a role "
             "at all is an admission question, so it is left open and "
             "recorded in deferred-work.md rather than settled here.")
    return record


def wikipedia_record(datasets):
    path = os.path.join(
        datasets, "Wikipedia",
        "pageviews_en.wikipedia_hourly_2026-07_2026-09.csv")
    hourly = read_wikipedia(path)
    record = {
        "trace_key": "wikipedia-pageviews",
        "title": "Wikipedia page views",
        "decoded": True,
        "series_kind": "page views per bucket, one project, hourly",
        "source": {
            "read": ["Datasets/Wikipedia/"
                     "pageviews_en.wikipedia_hourly_2026-07_2026-09.csv"],
            "regenerated_by": "the Wikimedia REST aggregate endpoint named in "
                              "Datasets/PROVENANCE.md",
            "committed": False,
            "note": "the only trace held with no finer source on disk",
        },
        "resolution": resolution_comparison(3600),
        "series": {"3600s": series_block(hourly)},
    }
    finish_role(
        record,
        "selected — real-trace window candidate",
        "kept by human decision at this story's first checkpoint, with the "
        "resolution recorded as a stated interpolation limit rather than the "
        "role demoted",
        [("series.3600s.peak_to_mean",
          record["series"]["3600s"]["peak_to_mean"]),
         ("resolution.native_bucket_seconds", 3600)],
        note="The measurement satisfies no AD-27 criterion at this "
             "resolution, and that is recorded as a contradiction rather "
             "than resolved by changing the role: per-family admission is a "
             "later story's, which is where a window is accepted or refused.")
    return record


def azure_record(datasets):
    path = os.path.join(
        datasets, "AzureFunctions2019",
        "azurefunctions_dataset2019_azurefunctions-dataset2019.tar.xz")
    series, day_minutes, day_names, triggers, functions = read_azure(path)

    demand_total = triggers.get(AZURE_DEMAND_TRIGGER, 0)
    all_total = sum(triggers.values())
    per_day = []
    for index, (name, minutes) in enumerate(zip(day_names, day_minutes),
                                            start=1):
        day = Series(array("q", minutes), 60, first_epoch=None,
                     unit="http invocations per bucket")
        hist = day.histogram()
        per_day.append({
            "day": index,
            "file": name,
            "buckets": len(day),
            "buckets_covered": len(day),
            "coverage": "the whole day: every day file carries all 1440 "
                        "minutes for every function",
            "total": hist.total,
            "mean": q(hist.mean()),
            "p05": q(hist.percentile(5)),
            "p50": q(hist.percentile(50)),
            "peak": q(hist.maximum()),
            "peak_to_mean": q(hist.maximum() / hist.mean()) if hist.mean() else None,
            "zero_bucket_fraction": q(hist.zero_buckets() / len(day)),
        })

    ordered = sorted(functions, key=lambda f: (-functions[f], f))
    top = ordered[:TOP_N]
    reported = sum(functions[f] for f in top)
    record = {
        "trace_key": "azure-functions-2019",
        "title": "Azure Functions 2019",
        "decoded": True,
        "series_kind": "http-trigger invocations per bucket, streamed from "
                       "the archive in memory",
        "source": {
            "read": ["Datasets/AzureFunctions2019/"
                     "azurefunctions_dataset2019_azurefunctions-dataset2019"
                     ".tar.xz"],
            "regenerated_by": "the archive named in Datasets/PROVENANCE.md",
            "committed": False,
            "note": "the archive is streamed with tarfile's xz reader and "
                    "never extracted to disk, so no derived series lands "
                    "under Datasets/ to be ignored or committed by accident",
        },
        "correction": {
            "claim": "an earlier story record treated this archive as "
                     "undecodable",
            "finding": "it is decodable with the standard library alone: "
                       "tarfile reads the xz stream and the day files are "
                       "plain CSV",
        },
        "trigger_split": {
            "rule": "demand is per trigger, not per invocation. Only the "
                    "http group is offered *request* load in this "
                    "benchmark's sense, so the demand series is the http "
                    "group alone and every other group is reported beside "
                    "it, never summed into it",
            "demand_trigger": AZURE_DEMAND_TRIGGER,
            "groups_found": sorted(triggers),
            "groups_found_count": len(triggers),
            "groups_documented":
                ["event", "http", "orchestration", "queue", "timer"],
            "groups_undocumented":
                sorted(set(triggers) - {"event", "http", "orchestration",
                                        "queue", "timer"}),
            "invocations_by_group": {name: triggers[name]
                                     for name in sorted(triggers)},
            "demand_invocations": demand_total,
            "all_invocations": all_total,
            "demand_share_of_all": q(demand_total / all_total) if all_total else None,
        },
        "resolution": resolution_comparison(60),
        "series": {"60s": series_block(series)},
        "day_structure": {
            "day_boundary": "the provider's own day files, in name order; the "
                            "identifiers are anonymised and the files carry "
                            "no wall clock, so the series has no epoch",
            "row_label": "Day file",
            "covered_column_means": "The **Covered** column equals "
                                    "**Buckets** for every row here: each day "
                                    "file carries all 1440 minutes, so no day "
                                    "is partly covered.",
            "day_numbers": len(day_names),
            "minutes_per_day_file": AZURE_MINUTES,
            "days_with_records": sum(1 for d in per_day if d["total"] > 0),
            "rows": per_day,
        },
        "per_entity": {
            "entity": "http-trigger function",
            "entity_kind": "function",
            "population_note": "the total counts the functions whose trigger "
                               "is http, which is the demand series. The "
                               "other six trigger groups' functions are not "
                               "counted here and not in the aggregate above",
            "selection_rule": SELECTION_RULE,
            "entities_total": len(functions),
            "entities_reported": len(top),
            "demand_total": demand_total,
            "demand_reported": reported,
            "demand_reported_share": q(reported / demand_total) if demand_total else None,
            "entities_excluded": len(functions) - len(top),
            "demand_excluded_share":
                q((demand_total - reported) / demand_total) if demand_total else None,
            "rows": [{"rank": i + 1,
                      "hash_function": name,
                      "hash_function_prefix": name[:12],
                      "invocations": functions[name],
                      "share_of_demand": q(functions[name] / demand_total)
                      if demand_total else None}
                     for i, name in enumerate(top)],
        },
    }
    finish_role(
        record,
        "selected — real-trace window candidate",
        "assigned by this story, from the measurement",
        [("trigger_split.demand_invocations", demand_total),
         ("series.60s.bucket_seconds", 60),
         ("day_structure.day_numbers", len(day_names)),
         ("series.60s.peak_to_mean", record["series"]["60s"]["peak_to_mean"])],
        note="The http group is a request-count series over time at a "
             "declared bucket width, which is the same kind of evidence the "
             "named candidates are. It is a second source at this bucket "
             "width and a third independent source in the corpus, which the "
             "source-disjointness requirement otherwise rests on one trace "
             "for. Which windows of it are admitted is a later story's.")
    return record


def alibaba_identical_families(pair_check):
    return sorted(name for name, entry in pair_check.items()
                  if entry["buckets_compared"]
                  and entry["buckets_compared"] == entry["buckets_identical"])


def alibaba_pair_finding(pair_check):
    """Stated from the comparison, never asserted ahead of it."""
    identical = alibaba_identical_families(pair_check)
    if not identical:
        return ("every family's rate and response-time series differ in at "
                "least one bucket, so neither member of any pair is a copy "
                "of the other")
    return ("%d of the %d families -- %s -- carry identical values in every "
            "shared bucket, so for those one of the pair is not an "
            "independent measurement. Which of the two the value is cannot be "
            "told from the held data; the demand series uses the _MCR members "
            "either way, so it is unaffected, but a reader taking those _RT "
            "columns for response times would be reading a call rate"
            % (len(identical), len(pair_check), ", ".join(identical)))


def alibaba_record(datasets):
    path = os.path.join(datasets, "Alibaba-microservices-v2021", "aggregated",
                        "msrtqps_by_service.csv")
    read = read_alibaba(path)
    series = read["series"]
    buckets = len(read["timestamps"])

    # Every total is carried out of the reader as an exact integer of
    # millionths and divided once, here, so no total depends on row order.
    metric_totals = {
        m: q(sum(read["by_stamp_metric"].get(m, {}).values()) / MILLIONTHS)
        for m in ALIBABA_METRICS}
    demand_scaled = read["demand_total_scaled"]
    demand_total = demand_scaled / MILLIONTHS

    rows = []
    for rank, service in enumerate(read["top"][:TOP_N], start=1):
        entry = read["per_service"][service]
        counts = entry["instance_counts"]
        covered = len(read["service_buckets"].get(service, ()))
        rows.append({
            "rank": rank,
            "msname": service,
            "msname_prefix": service[:12],
            "calls": q(entry["calls"] / MILLIONTHS),
            "share_of_demand": q(entry["calls"] / demand_scaled)
            if demand_scaled else None,
            "buckets_reporting": covered,
            "buckets_in_span": buckets,
            "bucket_coverage": q(covered / buckets),
            "observed_instance_count": {
                "what_it_is": "the number of rows the service reported in a "
                              "bucket, i.e. the replica count the production "
                              "platform was observed to hold. Context and a "
                              "plausibility check only: it reflects that "
                              "platform's own policy and is never a required "
                              "or a correct count",
                "min": counts.minimum(),
                "p50": counts.percentile(50),
                "max": counts.maximum(),
                "mean": q(counts.mean()),
            },
            "calls_by_metric": {m: q(v / MILLIONTHS) for m, v in
                                sorted(entry["metrics"].items())},
        })
    reported_scaled = sum(read["per_service"][s]["calls"]
                          for s in read["top"][:TOP_N])

    record = {
        "trace_key": "alibaba-microservices-v2021",
        "title": "Alibaba cluster trace, microservices-v2021",
        "decoded": True,
        "series_kind": "calls per bucket, per service, from the single "
                       "authoritative aggregate",
        "source": {
            "read": ["Datasets/Alibaba-microservices-v2021/aggregated/"
                     "msrtqps_by_service.csv"],
            "regenerated_by": "Datasets/Alibaba-microservices-v2021/scripts/"
                              "run_all.sh, which concatenates the 25 agg_*.csv "
                              "shards under one header",
            "committed": False,
            "note": "the aggregate is not committed; this record is",
        },
        "metric_vocabulary": {
            "rule": "a row whose metric is outside the eight the provenance "
                    "documents is refused, not summed into something. The "
                    "_MCR metrics carry the call rate and are demand; the "
                    "_RT metrics are response times and are not",
            "documented": list(ALIBABA_METRICS),
            "demand_metrics": list(ALIBABA_MCR),
            "rows_read": read["rows"],
            "totals_by_metric": metric_totals,
            "pair_identity": {
                "what_was_compared": "each family's _MCR and _RT series, "
                                     "bucket by bucket, over the buckets both "
                                     "report in",
                "finding": alibaba_pair_finding(read["pair_check"]),
                "families": {name: read["pair_check"][name]
                             for name in sorted(read["pair_check"])},
                "identical_families": alibaba_identical_families(
                    read["pair_check"]),
            },
        },
        "resolution": resolution_comparison(read["bucket_seconds"]),
        # The exact total, not the float sum of the scaled values: the two
        # differ in their last bits and the per-entity block already reports
        # the exact one. One figure, one value.
        "series": {"%ds" % read["bucket_seconds"]: series_block(
            series, exact_total=read["demand_total_scaled"] / MILLIONTHS)},
        "span": {
            "first_timestamp_ms": read["timestamps"][0],
            "last_timestamp_ms": read["timestamps"][-1],
            "buckets": buckets,
            "note": "the timestamp is a relative offset in milliseconds from "
                    "the start of the trace window, not a wall-clock epoch",
        },
        "per_entity": {
            "entity": "service",
            "entity_kind": "service",
            "selection_rule": SELECTION_RULE,
            "entities_total": len(read["service_mcr_total"]),
            "entities_reported": len(rows),
            "demand_total": q(demand_total),
            "demand_reported": q(reported_scaled / MILLIONTHS),
            "demand_reported_share": q(reported_scaled / demand_scaled)
            if demand_scaled else None,
            "entities_excluded": len(read["service_mcr_total"]) - len(rows),
            "demand_excluded_share":
                q((demand_scaled - reported_scaled) / demand_scaled)
                if demand_scaled else None,
            "coverage_note": "bucket coverage is labelled, never zero-filled: "
                             "a bucket a service does not report in is a "
                             "bucket with no observation, which is not the "
                             "same as an observed zero",
            "rows": rows,
        },
    }
    finish_role(
        record,
        "selected — real-trace window candidate",
        "assigned by this story, from the measurement; this is the role the "
        "two dataset documents recorded as disputed and deferred here",
        [("per_entity.entities_total", len(read["service_mcr_total"])),
         ("span.buckets", buckets),
         ("series.%ds.bucket_seconds" % read["bucket_seconds"],
          read["bucket_seconds"]),
         ("series.%ds.peak_to_mean" % read["bucket_seconds"],
          record["series"]["%ds" % read["bucket_seconds"]]["peak_to_mean"])],
        note="The aggregate is a per-service call-rate series over time with "
             "a companion observed replica count, which is the evidence both "
             "documents already cited against `context only` and which the "
             "measurement confirms. The observed count is recorded as "
             "context, never as a required or correct count.")
    return record


def undecoded_record(trace_key, title, holds, reason, what_it_would_take,
                     paths, role, basis):
    """A trace held but not decoded: a row, never a blank and never a null."""
    record = {
        "trace_key": trace_key,
        "title": title,
        "decoded": False,
        "series_kind": holds,
        "source": {"read": [], "on_disk": paths, "committed": False,
                   "note": "held under Datasets/ and not decoded here"},
        "not_decoded": {
            "holds": holds,
            "reason": reason,
            "what_decoding_would_take": what_it_would_take,
        },
        "resolution": None,
        "series": {},
    }
    finish_role(record, role,
                "carried forward from both dataset documents, which already "
                "agree on it; the measurement that would change it was not "
                "taken, because this trace is not a request-rate series",
                basis)
    return record


def bitbrains_record(_datasets):
    return undecoded_record(
        "bitbrains-gwa-t-12", "Bitbrains GWA-T-12",
        "resource utilisation per virtual machine at five-minute samples: "
        "CPU, memory, disk and network",
        "it is not a request-rate series. Every column is a resource "
        "measurement, so there is no count of requests per bucket to "
        "characterize and no demand series to cut a window from",
        "unzipping two archives of per-VM CSVs delimited by a semicolon "
        "followed by a tab, and then a stated mapping from CPU utilisation to "
        "an offered request rate. That mapping does not exist: it would need "
        "this benchmark's own measured per-pod capacity, which is an open "
        "item, and it would be an assumption rather than a measurement even "
        "then",
        ["Datasets/Bitbrains/gwa_t_12_fastStorage.zip",
         "Datasets/Bitbrains/gwa_t_12_rnd.zip"],
        "context only",
        [("not_decoded.reason", "not a request-rate series")])


def borg_record(_datasets):
    return undecoded_record(
        "google-borg", "Google Borg — ClusterData2011_2 and ClusterData2019",
        "job and collection lifecycle events, plus machine events: one record "
        "per transition, not a rate",
        "it is not a request-rate series. Filtering submit events yields a "
        "job-arrival series, which is a different quantity from the request "
        "demand this component declares, and the retrieved subset carries no "
        "per-request record at all",
        "reading 500 gzipped CSV parts for the 2011 release against the "
        "retrieved schema.csv, and for 2019 reading 25 Parquet objects, which "
        "needs a third-party reader this component's committed path does not "
        "allow. Even then the result is job arrivals, so a story wanting it "
        "would first have to declare that job arrivals are in scope",
        ["Datasets/GoogleBorg/clusterdata-2011-2/job_events/",
         "Datasets/GoogleBorg/clusterdata_2019_a/collection_events/"],
        "context only",
        [("not_decoded.reason", "not a request-rate series")])


BUILDERS = [
    ("worldcup98", worldcup_record),
    ("wikipedia-pageviews", wikipedia_record),
    ("clarknet-http", clarknet_record),
    ("azure-functions-2019", azure_record),
    ("alibaba-microservices-v2021", alibaba_record),
    ("bitbrains-gwa-t-12", bitbrains_record),
    ("google-borg", borg_record),
]


# ---------------------------------------------------------------------------
# Pilot findings and AD-27 contradictions, resolved against the records
# ---------------------------------------------------------------------------

def dig(record, path):
    """Read a dotted field path out of a record, or None."""
    node = record
    for part in path.split("."):
        if not isinstance(node, dict) or part not in node:
            return None
        node = node[part]
    return node


def resolve_pilot_findings(records):
    """Attach each pilot finding to the record of the trace it is about."""
    for finding in PILOT_FINDINGS:
        record = records.get(finding["trace"])
        if record is None:
            continue
        if finding["id"] == "wikipedia-peak-to-mean":
            measured = [dig(record, "series.3600s.peak_to_mean")]
        elif finding["id"] == "worldcup-qualifying-days":
            measured = [dig(record, "day_structure.pilot_rule.days_clearing_both")]
        elif finding["id"] == "worldcup-relative-change":
            # Read under the claim's own stated floor, which Story 9.7
            # identified and this record carries. The unfloored figures are in
            # the same block and are the same distribution under this
            # component's own convention; neither set supersedes the other and
            # a figure is only comparable to one stating the same floor.
            measured = [
                dig(record, "series.60s.relative_change.stated_floor.p50"),
                dig(record, "series.60s.relative_change.stated_floor.p90"),
                dig(record, "series.60s.relative_change.stated_floor.p99"),
                dig(record, "series.60s.relative_change.stated_floor.max")]
        elif finding["id"] == "clarknet-amplitude":
            measured = [dig(record, "series.1s.mean"),
                        dig(record, "series.1s.max")]
        else:
            raise Refusal("pilot finding %r has no measurement wired to it"
                          % finding["id"])
        claimed = finding["claimed"]
        if not isinstance(claimed, list):
            claimed = [claimed]
        verdicts = [verdict_for(c, m) for c, m in zip(claimed, measured)]
        record.setdefault("pilot_findings", []).append({
            "id": finding["id"],
            "claim": finding["claim"],
            "claimed_in": "_bmad-output/specs/spec-load-profiles/SPEC.md, "
                          "Assumptions",
            "field": finding["field"],
            "claimed": [q(c) for c in claimed],
            "measured": [q(m) if isinstance(m, (int, float)) else m
                         for m in measured],
            "verdict": ("reproduced" if all(v == "reproduced" for v in verdicts)
                        else "contradicted"),
            "per_value_verdict": verdicts,
        })


def resolve_contradictions(records):
    """Where the measurement contradicts AD-27, say so as a contradiction."""
    out = []
    for key in ("azure-functions-2019", "alibaba-microservices-v2021"):
        record = records.get(key)
        if record is None or not record.get("decoded"):
            continue
        # Numerically, as render_report does: lexicographically "3600s" sorts
        # before "60s" and "10s" before "1s", which would pick the wrong width
        # for any trace measured at more than two.
        bucket = min(record["series"], key=lambda name: int(name[:-1]))
        out.append({
            "trace_key": key,
            "kind": "contradiction",
            "ad27_clause": AD27_CANDIDATE_CLAUSE,
            "measurement": "the trace is a request-count series over time at "
                           "a declared bucket width, measured in this report",
            "contradiction": "AD-27's candidate list does not name this "
                             "trace, and this report assigns it the "
                             "candidate role from measurement",
            "field": "series.%s.bucket_seconds" % bucket,
            "value": record["series"][bucket]["bucket_seconds"],
            "authority": "AD-27's own survey clause: \"%s\". This report is "
                         "that survey, so the list is extended by the clause "
                         "rather than overridden" % AD27_SURVEY_CLAUSE,
            "source": AD27_SOURCE,
        })
    wiki = records.get("wikipedia-pageviews")
    if wiki is not None:
        out.append({
            "trace_key": "wikipedia-pageviews",
            "kind": "contradiction",
            "ad27_clause": "Wikipedia page-view data, which is hourly counts, "
                           "needs a finer source or a stated interpolation "
                           "limit",
            "measurement": "no finer source is held, and at its only "
                           "available resolution the series carries almost "
                           "no excursion",
            "contradiction": "AD-27 names this trace a candidate and also "
                             "requires a contained excursion that saturates "
                             "the maximum replicas. The measured "
                             "peak-to-mean satisfies no such criterion at "
                             "this resolution, so the candidate role and the "
                             "criteria cannot both hold of this trace as it "
                             "is held",
            "field": "series.3600s.peak_to_mean",
            "value": dig(wiki, "series.3600s.peak_to_mean"),
            "authority": "AD-27's own survey clause: \"%s\". The role is "
                         "kept and the resolution recorded as a stated "
                         "interpolation limit; the contradiction is carried "
                         "here rather than resolved by demoting the trace, "
                         "because per-family admission is a later story's"
                         % AD27_SURVEY_CLAUSE,
            "source": AD27_SOURCE,
        })
    clark = records.get("clarknet-http")
    if clark is not None:
        out.append({
            "trace_key": "clarknet-http",
            "kind": "open item",
            "ad27_clause": AD27_CANDIDATE_CLAUSE,
            "measurement": "the trace is a request-count series over time at "
                           "the finest resolution held of any trace, and its "
                           "amplitude is the smallest held",
            "contradiction": "AD-27's list does not name it and this report "
                             "does not promote it, so the survey leaves one "
                             "request-rate series classified `context only` "
                             "on a basis the measurement neither supplies "
                             "nor refutes",
            "field": "series.1s.max",
            "value": dig(clark, "series.1s.max"),
            "authority": "recorded rather than settled: the only measured "
                         "difference from the candidates is amplitude, and "
                         "an amplitude rule would be an admission criterion, "
                         "which this story does not set",
            "source": AD27_SOURCE,
        })
    return out


# ---------------------------------------------------------------------------
# The generated report
# ---------------------------------------------------------------------------

# What used to be an unsettled disagreement, stated where the figures it
# concerns are read. Story 9.7 tested the hypothesis this paragraph used to
# record and it held, so the paragraph now states the resolution instead.
SETTLED_VOLATILITY = (
    "**The one disagreement this table used to leave unsettled is settled, by "
    "measurement, and the dependency it blocked is discharged.** "
    "`worldcup98`'s 60 s |relative change| figures are reproduced above under "
    "the claim's own convention: a transition whose reference bucket holds at "
    "or below one request per second is excluded and counted, as a transition "
    "out of an empty bucket already was. Under that stated floor all four "
    "claimed figures reproduce at the precision the claim states them. This "
    "component's own convention floors nothing but the empty bucket, and its "
    "figures for the same distribution are in the trace's own section below. "
    "**The two are one distribution under two stated conventions; neither "
    "figure supersedes the other and neither is wrong.** What follows from "
    "that is a rule rather than a verdict: a percentile of this statistic is "
    "comparable only to another computed under the same floor, so every "
    "figure fitted to this distribution states the floor it was fitted under. "
    "The row below records both readings and the floor that separates them.")

GENERATED_BANNER = (
    "<!-- Generated by characterize.py from the records under "
    "characterization/. Do not edit by hand: check-profiles re-renders this "
    "file from those records and fails on any difference, and re-running the "
    "tool overwrites it. -->")


def escape_cell(text):
    """A cell's own pipes must not be read as column separators.

    `|relative change|` is a claim this report quotes verbatim, and an
    unescaped pipe in it silently splits one row into three columns.
    """
    return str(text).replace("|", "\\|")


def table(headers, rows):
    out = ["| " + " | ".join(escape_cell(h) for h in headers) + " |",
           "|" + "|".join("---" for _ in headers) + "|"]
    for row in rows:
        out.append("| " + " | ".join(escape_cell(c) for c in row) + " |")
    return out


def sentence(text):
    """A recorded rule inlined at the start of a report sentence.

    The rules are stored as clauses so they read correctly mid-sentence in a
    record; capitalising here keeps the report readable without storing the
    same string twice.
    """
    text = str(text).rstrip(".")
    return text[:1].upper() + text[1:] if text else text


def cell(value):
    if value is None:
        return "not measured"
    if isinstance(value, (int, float)) and not isinstance(value, bool):
        return "`%s`" % fmt(value)
    return str(value)


def render_report(records, order, contradictions):
    lines = ["# Trace characterization", "", GENERATED_BANNER, ""]
    lines += [
        "What each held trace actually contains, measured rather than "
        "assumed. This report classifies; it admits nothing and ranks "
        "nothing. A role here says which family of demand a trace is "
        "evidence for, never how a trace scores against one standard: a trace "
        "that suits no tracking scenario may be the best evidence held for "
        "another question.",
        "",
        "Every backticked figure below comes from the committed record for "
        "the trace it is attributed to, under `characterization/`; this file "
        "is re-rendered from those records on every run of `check-profiles` "
        "and any difference fails the gate. The "
        "conventions behind the figures -- the percentile rule, what a run "
        "is, which periods the periodicity block tests, and why a transition "
        "out of an empty bucket is excluded -- are stated in `README.md` and "
        "repeated in every record that uses them.",
        "",
    ]

    lines += ["## Overview", ""]
    rows = []
    for key in order:
        record = records[key]
        bucket = sorted(record["series"],
                        key=lambda name: int(name[:-1])) if record["series"] else []
        primary = record["series"][bucket[0]] if bucket else None
        rows.append([
            "`%s`" % key,
            record["title"],
            "yes" if record["decoded"] else "no",
            cell(primary["bucket_seconds"]) if primary else "not decoded",
            cell(primary["buckets"]) if primary else "not decoded",
            cell(primary["mean"]) if primary else "not decoded",
            cell(primary["max"]) if primary else "not decoded",
            cell(primary["peak_to_mean"]) if primary else "not decoded",
            cell(primary["zero_bucket_fraction"]) if primary else "not decoded",
            "`%s`" % record["role"]["assigned"],
        ])
    lines += table(["Trace key", "Trace", "Decoded", "Bucket s", "Buckets",
                    "Mean", "Max", "Peak/mean", "Zero fraction",
                    "Assigned role"], rows)
    lines += ["",
              "The bucket column is each trace's native resolution; a trace "
              "measured at more than one width carries the finest here and "
              "every width in its own section below. **Mean, max and "
              "peak/mean are per bucket of that row's own width**, so they "
              "are not comparable down the column: a 1 s maximum and a 3600 s "
              "maximum measure different things. Comparing two traces means "
              "comparing them at the same width, which the per-trace sections "
              "below report.", ""]

    lines += ["## The four pilot findings", "",
              "Each finding stated in the spec's own Assumptions, reproduced "
              "or contradicted by name, with the measured value beside the "
              "claimed one.", ""]
    rows = []
    for key in order:
        for finding in records[key].get("pilot_findings", []):
            rows.append([
                "`%s`" % key,
                finding["claim"],
                ", ".join(cell(v) for v in finding["claimed"]),
                ", ".join(cell(v) for v in finding["measured"]),
                "**%s**" % finding["verdict"],
                "`%s`" % finding["field"],
            ])
    lines += table(["Trace key", "Claim", "Claimed", "Measured", "Verdict",
                    "Record field"], rows)
    lines += ["", SETTLED_VOLATILITY, ""]
    for key in order:
        dispute = dig(records[key],
                      "series.60s.relative_change.tail_dispute")
        if not dispute:
            continue
        floored = dig(records[key],
                      "series.60s.relative_change.stated_floor") or {}
        lines += table(["Trace key", "Figure", "Claimed",
                        "Measured under the stated floor",
                        "Measured with no floor", "Verdict", "Blocks"],
                       [["`%s`" % key, dispute["figure"],
                         cell(dispute["claimed"]),
                         cell(dispute["measured_under_the_stated_floor"]),
                         cell(dispute["measured_with_no_floor"]),
                         dispute["verdict"], dispute["blocks"]]])
        lines += ["",
                  "Resolved %s. %s %s"
                  % (dispute["resolved_on"], sentence(dispute["resolution"]),
                     sentence(dispute["how_it_was_cleared"])), ""]
        lines += [
            "The floor is identified rather than fitted, and the window the "
            "series itself admits is the evidence for the reading: %s"
            % sentence(floored["rule"]), ""]
        lines += table(["Trace key", "Floor req/s", "Floor counts per bucket",
                        "Identification window", "Whole rates inside it",
                        "Included", "Excluded, reference empty",
                        "Excluded, reference at or below the floor"],
                       [["`%s`" % key,
                         cell(floored["requests_per_second"]),
                         cell(floored["floor_counts_per_bucket"]),
                         "%s..%s" % (cell(floored["window_first_count"]),
                                     cell(floored["window_last_count"])),
                         ", ".join(cell(r) for r in
                                   floored["whole_rates_inside_the_window"]),
                         cell(floored["transitions_included"]),
                         cell(floored["transitions_excluded_zero_previous"]),
                         cell(floored[
                             "transitions_excluded_at_or_below_the_floor"])]])
        lines += ["",
                  "%s %s"
                  % (sentence(dispute[
                      "the_unfloored_maximum_is_not_an_artefact"]),
                     sentence(dispute["what_a_consumer_must_still_do"])), ""]

    lines += ["## Resolution against each candidate observation interval", "",
              "The observation interval is unsettled: the metric window and "
              "the scrape interval put a floor under it while the derived "
              "series are finer than both, so each trace is compared against "
              "every candidate rather than against one chosen value. A trace "
              "coarser than a candidate carries a stated interpolation limit "
              "and nothing is interpolated.", ""]
    rows = []
    for key in order:
        record = records[key]
        res = record["resolution"]
        if res is None:
            rows.append(["`%s`" % key, "not decoded", "—", "—", "—",
                         "not applicable"])
            continue
        verdicts = {c["candidate_interval_seconds"]: c["native_is"]
                    for c in res["candidates"]}
        rows.append([
            "`%s`" % key,
            cell(res["native_bucket_seconds"]),
            verdicts[1], verdicts[5], verdicts[10],
            "yes" if res["interpolation_limit"] else "none needed",
        ])
    lines += table(["Trace key", "Native bucket s", "vs 1 s", "vs 5 s",
                    "vs 10 s", "Interpolation limit"], rows)
    lines += [""]

    lines += ["## Where this report stands against the architecture "
              "decision on scenario sets", "",
              "Recorded as a contradiction or an open item rather than "
              "quietly resolved. The "
              "decision's own survey clause -- \"%s\" -- is the authority "
              "this report acts under, so an extended candidate list is that "
              "clause being executed, not that decision being overridden."
              % AD27_SURVEY_CLAUSE, ""]
    rows = []
    for item in contradictions:
        rows.append([
            "`%s`" % item["trace_key"],
            item["kind"],
            item["ad27_clause"],
            item["measurement"],
            cell(item["value"]),
            "`%s`" % item["field"],
        ])
    lines += table(["Trace key", "Kind", "What the decision says",
                    "What the measurement finds", "Value", "Record field"],
                   rows)
    lines += [""]
    for item in contradictions:
        lines += ["- `%s` (%s): %s. %s."
                  % (item["trace_key"], item["kind"],
                     item["contradiction"].rstrip("."),
                     sentence(item["authority"].rstrip(".")))]
    lines += ["", "Source: %s." % AD27_SOURCE, ""]

    lines += ["## Quantitative claims the committed documents already make",
              "",
              "The dataset documents are in git and the gate reads them on "
              "every run, so the figures they state about these inputs are "
              "checked here rather than trusted. A number in a committed "
              "document that nothing grades is the same failure mode as a "
              "grader that passes everything.", ""]
    rows = []
    for key in order:
        for claim in records[key].get("document_claims", []):
            rows.append([
                "`%s`" % key, claim["claim"], cell(claim["claimed"]),
                cell(claim["measured"]), "**%s**" % claim["verdict"],
                "`%s`" % claim["field"],
            ])
    lines += table(["Trace key", "Claim", "Claimed", "Measured", "Verdict",
                    "Record field"], rows)
    lines += ["", "Stated in %s." % DOCUMENT_CLAIM_SOURCE, ""]

    undecoded = [records[k] for k in order if not records[k]["decoded"]]
    lines += ["## Traces held but not decoded", "",
              "Neither silence nor a blank is an option: each row names what "
              "the trace holds, why it was not decoded, and what decoding "
              "would take.", ""]
    lines += table(["Trace key", "What it holds", "Why not decoded",
                    "What decoding would take"],
                   [["`%s`" % r["trace_key"], r["not_decoded"]["holds"],
                     r["not_decoded"]["reason"],
                     r["not_decoded"]["what_decoding_would_take"]]
                    for r in undecoded])
    lines += [""]

    for key in order:
        lines += render_trace_section(records[key])

    return "\n".join(lines).rstrip("\n") + "\n"


def render_trace_section(record):
    key = record["trace_key"]
    lines = ["## %s" % record["title"], "",
             "**Trace key:** `%s`. **Assigned role:** `%s`."
             % (key, record["role"]["assigned"]), "",
             record["role"]["sentence"], ""]
    if record["role"].get("note"):
        lines += [record["role"]["note"], ""]

    if not record["decoded"]:
        lines += ["Not decoded. %s." % sentence(record["not_decoded"]["reason"]), "",
                  "What it holds: %s" % record["not_decoded"]["holds"], "",
                  "What decoding would take: %s"
                  % record["not_decoded"]["what_decoding_would_take"], ""]
        return lines

    if record.get("correction"):
        lines += ["**Correction.** %s, but %s."
                  % (sentence(record["correction"]["claim"]),
                     record["correction"]["finding"]), ""]

    if record.get("trigger_split"):
        split = record["trigger_split"]
        lines += ["### Trigger split", "", sentence(split["rule"]) + ".", ""]
        lines += table(["Trigger group", "Invocations", "Documented"],
                       [[name, cell(split["invocations_by_group"][name]),
                         "yes" if name in split["groups_documented"] else
                         "**no -- found by measurement**"]
                        for name in sorted(split["invocations_by_group"])])
        lines += ["",
                  "The demand series is the `%s` group alone: %s of %s "
                  "invocations, a share of %s."
                  % (split["demand_trigger"], cell(split["demand_invocations"]),
                     cell(split["all_invocations"]),
                     cell(split["demand_share_of_all"])), ""]

    if record.get("metric_vocabulary"):
        vocab = record["metric_vocabulary"]
        lines += ["### Metric vocabulary", "", sentence(vocab["rule"]) + ".", "",
                  "Rows read: %s." % cell(vocab["rows_read"]), ""]
        lines += table(["Metric", "Total over the span", "Is demand"],
                       [[metric, cell(vocab["totals_by_metric"][metric]),
                         "yes" if metric in vocab["demand_metrics"] else "no"]
                        for metric in vocab["documented"]])
        pair = vocab["pair_identity"]
        lines += ["", "#### Are the rate and the response time independent?",
                  "", "Compared: %s. %s."
                  % (pair["what_was_compared"].rstrip("."),
                     sentence(pair["finding"])), ""]
        lines += table(["Metric family", "Buckets compared",
                        "Buckets identical", "Independent"],
                       [[name, cell(entry["buckets_compared"]),
                         cell(entry["buckets_identical"]),
                         "**no**" if name in pair["identical_families"]
                         else "yes"]
                        for name, entry in sorted(pair["families"].items())])
        lines += [""]

    for name in sorted(record["series"], key=lambda n: int(n[:-1])):
        lines += render_series_block(name, record["series"][name])

    if record.get("span"):
        span = record["span"]
        lines += ["### Span", "",
                  "First timestamp %s, last %s, across %s buckets. %s."
                  % (cell(span["first_timestamp_ms"]),
                     cell(span["last_timestamp_ms"]),
                     cell(span["buckets"]), sentence(span["note"])), ""]

    if record.get("day_structure"):
        lines += render_day_structure(record["day_structure"])

    if record.get("per_entity"):
        lines += render_per_entity(record["per_entity"])

    check = record.get("reaggregation_cross_check")
    if check:
        lines += ["### Re-aggregation cross-check", ""]
        if not check["present"]:
            lines += [sentence(check["note"]) + ".", ""]
        else:
            lines += ["Re-aggregating the native series to %s s gives %s "
                      "buckets against the committed `%s`'s %s, and the two "
                      "agree bucket for bucket: **%s**. %s."
                      % (cell(check["bucket_seconds"]),
                         cell(check["buckets_reaggregated"]),
                         check["checked_against"],
                         cell(check["buckets_committed"]),
                         "yes" if check["identical"] else "NO",
                         sentence(check["note"])), ""]

    res = record["resolution"]
    if res and res["interpolation_limit"]:
        lines += ["### Stated interpolation limit", "",
                  sentence(res["interpolation_limit"]) + ".", ""]
    return lines


def render_series_block(name, block):
    lines = ["### Series at %s" % name, "",
             "Unit: %s. Buckets: %s over a span of %s seconds."
             % (block["unit"], cell(block["buckets"]),
                cell(block["span_seconds"])), ""]
    lines += table(["Statistic", "Value"],
                   [["total", cell(block["total"])],
                    ["mean", cell(block["mean"])],
                    ["minimum", cell(block["minimum"])],
                    ["p05", cell(block["p05"])],
                    ["p50", cell(block["p50"])],
                    ["p90", cell(block["p90"])],
                    ["p99", cell(block["p99"])],
                    ["max", cell(block["max"])],
                    ["peak-to-mean", cell(block["peak_to_mean"])],
                    ["distinct bucket values", cell(block["distinct_values"])],
                    ["empty buckets", cell(block["zero_buckets"])],
                    ["empty-bucket fraction",
                     cell(block["zero_bucket_fraction"])]])
    change = block["relative_change"]
    lines += ["", "#### Relative change between consecutive buckets", "",
              "%s. A transition out of an empty bucket is %s."
              % (sentence(change["definition"]),
                 change["zero_previous_convention"]), ""]
    rows = [["transitions", cell(change["transitions_total"])],
            ["included", cell(change["transitions_included"])],
            ["excluded, previous bucket empty",
             cell(change["transitions_excluded_zero_previous"])]]
    for field in ("p50", "p90", "p99", "max", "mean"):
        if field in change:
            rows.append([field, cell(change[field])])
    lines += table(["Statistic", "Value"], rows)

    floored = change.get("stated_floor")
    if floored:
        lines += ["",
                  "##### The same distribution under a stated small-bucket "
                  "floor", "",
                  "%s %s" % (sentence(floored["convention"]),
                             sentence(floored["rule"])), ""]
        rows = [["floor, requests per second",
                 cell(floored["requests_per_second"])],
                ["floor, counts per bucket",
                 cell(floored["floor_counts_per_bucket"])],
                ["identification window, first count",
                 cell(floored["window_first_count"])],
                ["identification window, last count",
                 cell(floored["window_last_count"])],
                ["identification window, width",
                 cell(floored["window_width_counts"])],
                ["transitions", cell(floored["transitions_total"])],
                ["included", cell(floored["transitions_included"])],
                ["excluded, reference bucket empty",
                 cell(floored["transitions_excluded_zero_previous"])],
                ["excluded, reference bucket at or below the floor",
                 cell(floored[
                     "transitions_excluded_at_or_below_the_floor"])]]
        for field in ("p50", "p90", "p99", "max", "mean"):
            rows.append([field, cell(floored[field])])
        lines += table(["Statistic", "Value"], rows)
        lines += ["",
                  "Every figure in this sub-table is computed under the floor "
                  "above and is comparable only to another stating the same "
                  "floor. The unfloored figures for the same distribution are "
                  "in the table before it; neither set supersedes the other.",
                  ""]

    lines += ["", "#### Runs above the series' own percentiles", "",
              sentence(block["run_rule"]) + ".", ""]
    rows = []
    for name_, entry in sorted(block["runs_above"].items()):
        rows.append([name_, cell(entry["level"]), cell(entry["runs"]),
                     cell(entry.get("longest_run_buckets")),
                     cell(entry.get("p50_run_buckets")),
                     cell(entry.get("mean_run_buckets")),
                     cell(entry["buckets_inside_runs_fraction"])])
    lines += table(["Level", "Value", "Runs", "Longest", "p50 length",
                    "Mean length", "Buckets inside runs"], rows)

    idle = block["idle_runs"]
    lines += ["", "#### Empty-bucket runs", ""]
    rows = [["runs", cell(idle["runs"])],
            ["buckets inside runs", cell(idle["buckets_inside_runs"])],
            ["fraction inside runs",
             cell(idle["buckets_inside_runs_fraction"])]]
    for field in ("longest_run_buckets", "p50_run_buckets",
                  "mean_run_buckets"):
        if field in idle:
            rows.append([field.replace("_", " "), cell(idle[field])])
    lines += table(["Statistic", "Value"], rows)

    period = block["periodicity"]
    lines += ["", "#### Periodicity", "", sentence(period["rule"]) + ".", ""]
    if period["lags"]:
        # Every named period gets a row, tested or not: a period silently
        # dropped would let two widths of one trace report "the strongest
        # named period" over different candidate sets with nothing saying so.
        lines += table(["Period s", "Lag buckets", "Autocorrelation", "Tested"],
                       [[cell(l["period_seconds"]),
                         cell(l.get("lag_buckets")),
                         cell(l["autocorrelation"]) if l.get("tested")
                         else "not tested",
                         "yes" if l.get("tested")
                         else escape_cell("no -- " + l["not_tested_because"])]
                        for l in period["lags"]])
        if period["periods_tested_seconds"]:
            lines += ["",
                      "Strongest of the %d named period(s) actually tested "
                      "here (%s s): %s seconds. A period marked not tested is "
                      "not a period this series lacks; it is one this series "
                      "cannot be asked about."
                      % (len(period["periods_tested_seconds"]),
                         ", ".join(str(x) for x in
                                   period["periods_tested_seconds"]),
                         cell(period["strongest_named_period_seconds"]))]
        else:
            lines += ["", "None of the named periods could be tested on this "
                      "series; the reasons are in the table above."]
    else:
        lines += ["No named calendar period is a whole multiple of this "
                  "bucket width with a lag that fits in half the series, so "
                  "none is reported."]
    lines += [""]
    return lines


def render_day_structure(days):
    lines = ["### Day structure", "",
             "Day boundary: %s." % days["day_boundary"], ""]
    if "utc_offset_seconds" in days:
        lines += ["The cut uses a constant UTC offset of %s seconds, because "
                  "%s. The trace carries %s day numbers, of which %s hold "
                  "records and %s are empty by the provider's own statement."
                  % (cell(days["utc_offset_seconds"]),
                     days["utc_offset_is_constant_because"],
                     cell(days["day_numbers"]),
                     cell(days["days_with_records"]),
                     cell(days["days_empty_by_provider_statement"])), ""]
    else:
        lines += ["The trace carries %s day numbers, of which %s hold records."
                  % (cell(days["day_numbers"]),
                     cell(days["days_with_records"])), ""]

    if days.get("pilot_rule"):
        rule = days["pilot_rule"]
        lines += ["%s. Of %s days with records, %s clear both tests. Taken "
                  "separately, %s clear the peak test and %s clear the floor "
                  "test; %s clear the peak test only and %s the floor test "
                  "only."
                  % (sentence(rule["rule"]), cell(rule["days_considered"]),
                     cell(rule["days_clearing_both"]),
                     cell(rule["days_clearing_peak"]),
                     cell(rule["days_clearing_p05"]),
                     cell(rule["days_clearing_peak_not_p05"]),
                     cell(rule["days_clearing_p05_not_peak"])), ""]

    rows = []
    for row in days["rows"]:
        rows.append([cell(row["day"]),
                     row.get("provider_date") or row.get("file") or "—",
                     cell(row["buckets"]) if "buckets" in row else "—",
                     cell(row.get("buckets_covered")),
                     cell(row["total"]), cell(row["mean"]),
                     cell(row["p05"]), cell(row["peak"]),
                     cell(row["peak_to_mean"]),
                     cell(row["zero_bucket_fraction"])])
    lines += [days["covered_column_means"], ""]
    lines += table(["Day", days.get("row_label", "Label"), "Buckets",
                    "Covered", "Total", "Mean", "p05", "Peak", "Peak/mean",
                    "Zero fraction"], rows)
    partial = [row["day"] for row in days["rows"]
               if row.get("partial_coverage")]
    if partial:
        lines += ["", "Partly covered, and measured over the buckets covered "
                  "rather than over the whole day: %s. A mean over a day the "
                  "trace reaches for part of would be an artifact of the "
                  "zero-filling, not a figure."
                  % ", ".join("day %d" % d for d in partial)]
    lines += [""]
    return lines


def render_per_entity(per):
    lines = ["### Per-%s table" % per["entity"], "",
             "Selection rule: %s." % per["selection_rule"], "",
             "%ss in the trace: %s; reported here: %s; excluded by the cut: "
             "%s, carrying a demand share of %s. The aggregate above excludes "
             "none of them."
             % (sentence(per["entity"]), cell(per["entities_total"]),
                cell(per["entities_reported"]), cell(per["entities_excluded"]),
                cell(per["demand_excluded_share"])), ""]
    if per.get("population_note"):
        lines += [sentence(per["population_note"]) + ".", ""]
    if per.get("coverage_note"):
        lines += [sentence(per["coverage_note"]) + ".", ""]
    if per["entity_kind"] == "service":
        rows = []
        for row in per["rows"]:
            observed = row["observed_instance_count"]
            rows.append([cell(row["rank"]), "`%s`" % row["msname_prefix"],
                         cell(row["calls"]), cell(row["share_of_demand"]),
                         cell(row["buckets_reporting"]),
                         cell(row["bucket_coverage"]),
                         cell(observed["min"]), cell(observed["p50"]),
                         cell(observed["max"])])
        lines += table(["Rank", "Service", "Calls", "Share", "Buckets "
                        "reporting", "Coverage", "Observed min",
                        "Observed p50", "Observed max"], rows)
        if per["rows"]:
            lines += ["",
                      "The observed columns are %s."
                      % per["rows"][0]["observed_instance_count"][
                          "what_it_is"].rstrip("."), ""]
    else:
        rows = [[cell(row["rank"]), "`%s`" % row["hash_function_prefix"],
                 cell(row["invocations"]), cell(row["share_of_demand"])]
                for row in per["rows"]]
        lines += table(["Rank", "Function", "Invocations", "Share"], rows)
        lines += [""]
    return lines


# ---------------------------------------------------------------------------
# Entry point
# ---------------------------------------------------------------------------

def write_record(out_dir, record):
    path = os.path.join(out_dir, "%s.json" % record["trace_key"])
    with open(path, "w", encoding="utf-8") as handle:
        json.dump(record, handle, indent=1, ensure_ascii=False)
        handle.write("\n")
    return path


def main(argv=None):
    parser = argparse.ArgumentParser(
        description="Measure the held workload traces and generate the report.")
    parser.add_argument("--datasets",
                        default=os.path.join(REPO_ROOT, "Datasets"),
                        help="the audit path to read; not part of this "
                             "repository")
    parser.add_argument("--out", default=os.path.join(HERE, "characterization"),
                        help="where the per-trace records are written")
    parser.add_argument("--report", default=os.path.join(HERE,
                                                         "CHARACTERIZATION.md"),
                        help="where the generated report is written")
    parser.add_argument("--only", action="append", default=None,
                        help="measure one trace key; records only, no report")
    args = parser.parse_args(argv)

    if not os.path.isdir(args.datasets):
        print("characterize.py: %s is not on disk. The source archives are an "
              "audit path and are not part of this repository; retrieve them "
              "as PROVENANCE.md describes, or pass --datasets. No record is "
              "written." % args.datasets, file=sys.stderr)
        return 2

    order = [key for key, _builder in BUILDERS]
    wanted = set(args.only) if args.only else set(order)
    unknown = sorted(wanted - set(order))
    if unknown:
        print("characterize.py: no such trace key: %s. Known: %s"
              % (", ".join(unknown), ", ".join(order)), file=sys.stderr)
        return 2

    os.makedirs(args.out, exist_ok=True)
    records = {}
    try:
        for key, builder in BUILDERS:
            if key not in wanted:
                continue
            print("== %s" % key, file=sys.stderr)
            records[key] = builder(args.datasets)
        resolve_pilot_findings(records)
        resolve_document_claims(records)
        contradictions = resolve_contradictions(records)
        for key in order:
            if key in records:
                print("   wrote %s" % write_record(args.out, records[key]),
                      file=sys.stderr)
        if args.only:
            print("characterize.py: --only given, so the report is not "
                  "written: it is generated from every record at once and a "
                  "partial one would misreport the corpus.", file=sys.stderr)
            return 0
        report = render_report(records, order, contradictions)
        with open(args.report, "w", encoding="utf-8") as handle:
            handle.write(report)
        print("   wrote %s" % args.report, file=sys.stderr)
    except Refusal as refusal:
        print("characterize.py REFUSED: %s" % refusal, file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
