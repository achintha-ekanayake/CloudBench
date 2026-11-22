#!/usr/bin/env python3
"""analyse-run.py -- report CAP-9's three figures for one replay run, Story 10.

Inputs, all from one run directory:
  manifest.json                     gen-trace.py's per-stage record, incl. floors
  trace.yaml                        the profile cmd/profile-runner replayed
  profile-result-*.json             cmd/profile-runner's results artifact
  scaleout-samples-*.jsonl          cmd/scaleout-recorder's raw per-pod series
  run.json                          the conditions the run was taken under

Outputs CAP-9's three figures, each with the conditions and the resolution
it was measured at:

  1. STAGE TIMING ERROR -- from the artifact's own start_time/end_time
     against the configured schedule. Three separate series, because they
     answer different questions: the per-stage HELD error (end-start minus
     configured), the INTER-STAGE GAP (the next stage's start minus this
     stage's end, which is what the set_rate and status round trips cost),
     and the cumulative DRIFT against the configured schedule. Drift is
     reported per stage at checkpoints through the run, so a constant
     per-stage cost (flat drift-per-stage) is distinguishable from a
     compounding one (rising).

  2. THE ACHIEVED-RATE SERIES -- the artifact's own `achieved_rate`,
     reported as THE GENERATOR'S SELF-REPORT and never as a measurement of
     the request path. `workloadgen.AchievedRate()` is firedCount / (now -
     windowStart) with windowStart reset on every SetRate, so for a stage
     of duration d the window is ~d and the figure is quantised by one
     whole request, i.e. +/- 1/d req/s. It is also the generator's
     open-loop SEND rate, not successful responses (Story 8.7, Finding
     24b): in a collapsed run it read 199.96/200 while the service served
     0.2 req/s. The served-load rule below is this run's guard against
     exactly that.

  3. RATE-CHANGE LATENCY -- from consecutive per-pod `request_count`
     differences in the sample JSONL, never from `achieved_rate`. The
     reason is in the field itself: `achieved_rate` is a cumulative average
     since the change, so it is noisy at first and converges with stage
     length, which cannot separate an instant switch from a 90ms one. This
     epic has already withdrawn one claim to that error. The figure is
     measured at the trace's marker steps, where a large rate change is
     bracketed by two levels each held for several scrape intervals, and
     its resolution is the scrape interval -- stated with the figure, and
     the reason the short stages' own rate changes are NOT timed here.

Plus a SERVED-LOAD rule, the trace-replay equivalent of
`calibration/check-run.py`'s rule 6 (Story 8.7, Finding 24b; Story 8.9 has
its own in `internal/episode`). It sums each pod's OWN served rate from the
raw counters against what the schedule asked for, with the same 0.5 floor
and the same two limits: it separates a dead request path from a live one
and has no calibrated behaviour in between, and it is measured only over
the ticks a pod actually answered.

Nothing here invents a pass threshold. Every figure is reported with its
conditions; pass or fail is the operator's call afterwards. The one
exception is the served-load floor, which is not a judgement about CAP-9
but a statement that the run is a measurement of the request path at all
-- and it is carried over from the data that set it, not chosen here.

Usage: analyse-run.py <run-dir> [...] [--json]
"""
import argparse
import calendar
import glob
import json
import os
import statistics
import sys

# Quoted with every figure that comes from a sub-floor stage. Spelled once
# so each floor is described identically wherever it appears.
FLOOR_A = ("below one request interval (1/rate): every set_rate restarts the pacer's epoch, "
           "so the stage's first request is not due until a full 1/rate has elapsed -- it fires nothing")
FLOOR_B = ("below the generator's 100ms wake period: the pacing loop may not notice the stage's rate "
           "before the stage ends, so the PREVIOUS stage's rate runs while the artifact records this one's")
# The third floor, measured by this story's own run: a stage can clear BOTH
# of the documented floors and still fire nothing, because the pacer's epoch
# restarts on the pacing loop's next wake-up rather than when SetRate lands.
# Until then the ticker is still running at the previous rate's wake period,
# so the first request is not due until 1/rate + wakePeriod(previous rate).
FLOOR_C = ("above one request interval but below the COMPOSITION of the two documented floors, "
           "1/rate + wakePeriod(previous rate): the pacer's epoch restarts only on its next wake-up, so the "
           "stage's first request may not be due before the stage ends. Measured by this story, which is why "
           "cmd/profile-runner now warns about it. A 'may', not a 'will': whether anything fires depends on "
           "where the wake-up lands, so the counts for this run are reported beside this text rather than in it")

# The served-load floor, carried over from calibration/check-run.py rule 6
# rather than re-derived: sixteen citable runs sat at 1.053-1.116 and the
# one collapsed run at 0.001, which is what set it. It separates a dead
# path from a live one and nothing finer.
# THE STATISTIC THIS SITE COMPUTES, stated because the same floor is
# applied by two other implementations to two other quantities (epic-8
# retrospective F-14): served request COUNTS divided by expected counts
# over the replay window -- a count ratio, not a rate, and biased low over
# a short window because a pod's first in-window row is differenced away.
# `calibration/check-run.py` is the authority and calibrated 0.5 on the sum
# of per-pod WHOLE-RUN AVERAGE rates; `internal/episode/reset.go` applies
# it to one round's windowed instantaneous rates. Three readings, one
# calibrated figure; nothing asserts they agree, because on these
# definitions they need not.
SERVED_LOAD_FLOOR = 0.5

# The pacer's own wake-period clamp, read off `workloadgen`'s
# minWakePeriod/maxWakePeriod. Duplicated by value for the same reason
# gen-trace.py duplicates the 100ms floor: this is an external analysis
# tool that never imports the generator.
WAKE_MIN_SECONDS = 0.001
WAKE_MAX_SECONDS = 0.1


def wake_period(rate):
    """`workloadgen.wakePeriod`: the per-request interval clamped into
    [1ms, 100ms]. The pacer's ticker runs at this period, so a rate change
    is noticed at most this long after it lands."""
    return min(WAKE_MAX_SECONDS, max(WAKE_MIN_SECONDS, 1.0 / rate))


# How much of each marker half to discard before measuring its plateau.
# The level has to be the rate the generator settled at, not the transition
# into it -- and the transition is the thing being timed, so including it
# in the level would fold the answer into the reference.
PLATEAU_SETTLE_SECONDS = 1.0


# --------------------------------------------------------------------------
# parsing


def parse_ts(text):
    """RFC3339 to epoch seconds.

    Hand-rolled rather than datetime.fromisoformat because the two inputs
    disagree about precision: Go's time.Time marshals to RFC3339Nano with
    trailing zeros trimmed, so the results artifact carries anywhere from
    one to nine fractional digits, and fromisoformat accepts only three or
    six on older builds. calendar.timegm keeps it in UTC with no local
    timezone anywhere in the path."""
    t = text.strip()
    offset = 0.0
    if t.endswith("Z") or t.endswith("z"):
        t = t[:-1]
    else:
        for sign, mult in (("+", 1.0), ("-", -1.0)):
            idx = t.rfind(sign)
            if idx > 10:  # past the date's own hyphens
                hh, _, mm = t[idx + 1:].partition(":")
                offset = mult * (int(hh) * 3600 + int(mm or 0) * 60)
                t = t[:idx]
                break
    date, _, clock = t.partition("T")
    frac = 0.0
    if "." in clock:
        clock, _, digits = clock.partition(".")
        frac = float("0." + digits)
    y, mo, d = (int(v) for v in date.split("-"))
    h, mi, s = (int(v) for v in clock.split(":"))
    return calendar.timegm((y, mo, d, h, mi, s, 0, 0, 0)) + frac - offset


def _one(run, pattern, what):
    hits = sorted(glob.glob(os.path.join(run, pattern)))
    if not hits:
        return None, f"no {what} matching {pattern}"
    if len(hits) > 1:
        # check-run.py was bought this rule: more than one recording in one
        # directory is ambiguous, and taking glob[0] picks one silently.
        return None, f"{len(hits)} files match {pattern}: which recording this run is cannot be decided"
    return hits[0], None


#: The per-stage fields the three figures read out of the results artifact.
#: `configured_rate` is cross-checked against the manifest rather than
#: trusted, but its absence still means the artifact is not the shape
#: `cmd/profile-runner` writes.
RESULTS_STAGE_FIELDS = ("configured_rate", "achieved_rate", "start_time", "end_time")


def results_fields_missing(parsed):
    """The first (stage position, field name) the results artifact is
    missing, or None when every stage carries all of them. A `null` value
    counts as missing: it is as unusable to a figure as an absent key, and
    formatting it is how figure 3 used to raise TypeError."""
    for pos, row in enumerate(parsed.get("stages", []), start=1):
        if not isinstance(row, dict):
            return pos, "a stage object"
        for field in RESULTS_STAGE_FIELDS:
            if row.get(field) is None:
                return pos, field
    return None


def load(run):
    """Everything one run directory holds, or a reason it cannot be read."""
    problems = []
    out = {"run": os.path.basename(run.rstrip("/")), "dir": run}

    manifest_path = os.path.join(run, "manifest.json")
    results_path, err = _one(run, "profile-result-*.json", "results artifact")
    if err:
        problems.append(("results", err))
    samples_path, err = _one(run, "scaleout-samples-*.jsonl", "sample series")
    if err:
        problems.append(("samples", err))

    try:
        with open(manifest_path) as f:
            out["manifest"] = json.load(f)
    except (OSError, ValueError) as exc:
        problems.append(("manifest", f"manifest.json cannot be read: {exc}"))

    if results_path:
        name = os.path.basename(results_path)
        try:
            with open(results_path) as f:
                parsed = json.load(f)
        except ValueError as exc:
            problems.append(("results", f"{name} is not valid JSON: {exc}"))
        else:
            # Every field the three figures read, checked here rather than
            # defaulted at the point of use. A missing `achieved_rate` used
            # to default to 0.0, which this tool reports as "fired nothing"
            # -- a measured claim about the generator, invented from an
            # absent field. An artifact that does not carry what the figures
            # need is an unreadable run, named as one, the way a second
            # recording in one directory already is.
            missing = results_fields_missing(parsed)
            if missing:
                stage, field = missing
                problems.append(("results", f"{name} stage {stage} carries no {field!r}: the figures read "
                                            f"configured_rate, achieved_rate, start_time and end_time per stage, "
                                            f"and an absent field must not be read as a measured value"))
            else:
                out["results"] = parsed
                out["results_file"] = name

    if samples_path:
        rows = []
        bad = 0
        with open(samples_path) as f:
            for line in f:
                if not line.strip():
                    continue
                try:
                    rows.append(json.loads(line))
                except ValueError:
                    # A run interrupted mid-write leaves a partial last
                    # line. That is one truncated row, not an unreadable
                    # run -- count it and keep the rest.
                    bad += 1
        out["samples"] = rows
        out["samples_file"] = os.path.basename(samples_path)
        out["samples_truncated_lines"] = bad

    # cmd/profile-runner's own stderr, when the run script captured it. It
    # is not one of the figures' inputs; it is an INDEPENDENT reading of
    # the floors. warnShortStages computes them from the profile it
    # parsed, gen-trace.py computes them from the same stages in Python,
    # and if the two disagree one of them is wrong about which stages are
    # controls -- which would quietly invalidate every "unreliable" label
    # in the report. check-run.py was bought the same discipline by two
    # tools disagreeing by 535s about one run.
    # It reads all THREE floors, but a log written before the composed-floor
    # warning existed carries none of its lines -- and zero such lines is
    # indistinguishable from "the runner saw none". floor_agreement reports
    # that case as not verifiable instead of letting it pass silently.
    log = os.path.join(run, "profile-runner.log")
    if os.path.exists(log):
        below_interval = below_wake = below_composed = 0
        with open(log, errors="replace") as f:
            for line in f:
                if "shorter than one request interval" in line:
                    below_interval += 1
                elif "shorter than the generator" in line:
                    below_wake += 1
                elif "but not that plus" in line:
                    below_composed += 1
        out["runner_warnings"] = {"below_request_interval": below_interval,
                                  "below_wake_period": below_wake,
                                  "below_composed_floor": below_composed}

    run_json = os.path.join(run, "run.json")
    if os.path.exists(run_json):
        try:
            with open(run_json) as f:
                out["conditions"] = json.load(f)
        except ValueError as exc:
            problems.append(("conditions", f"run.json is not valid JSON: {exc}"))

    out["problems"] = problems
    return out


# --------------------------------------------------------------------------
# the two clocks


def align_run_start(samples):
    """Pin the recorder's own t=0 onto the wall clock the results artifact
    uses, as an INTERVAL rather than a point.

    Why this is needed at all: the figures have to be joined across two
    processes. `cmd/profile-runner` writes full-precision RFC3339Nano
    timestamps, but `internal/scaleout`'s `rfc3339` formats with
    `time.RFC3339`, which truncates to whole seconds -- so a sample row's
    `ts` is only known to within a second, while its `seconds_since_start`
    is exact. Both describe the same instant (`scrape.At`), so every row
    bounds the recorder's start:

        ts_i = floor(start + sss_i)  =>  start in [ts_i - sss_i, ts_i - sss_i + 1)

    Intersecting those intervals over every row narrows the start to the
    width the fractional parts leave uncovered, which for a run of any
    length is small. The remaining half-width is reported as the
    alignment uncertainty and is added to the rate-change latency figure's
    resolution, because a figure joined across two clocks cannot be quoted
    more precisely than the join.

    Returns None when no row carries both fields."""
    lows = []
    for r in samples:
        if "ts" not in r or "seconds_since_start" not in r:
            continue
        try:
            lows.append(parse_ts(r["ts"]) - float(r["seconds_since_start"]))
        except (ValueError, TypeError):
            continue
    if not lows:
        return None
    lower = max(lows)
    upper = min(lows) + 1.0
    if upper < lower:
        # The intervals do not intersect: the wall clock moved relative to
        # the recorder's own elapsed time (an NTP step, a suspend). Fall
        # back to the median bound and widen the uncertainty to the full
        # second the truncation allows, rather than reporting a precision
        # the data does not support.
        mid = statistics.median(lows)
        # `uncertainty_seconds` is the HALF-width in both branches, so the
        # interval here is a full second wide and the uncertainty is +/-0.5s.
        # `width_seconds` is carried too because the prose kept conflating
        # the two.
        return {"estimate": mid + 0.5, "lower": mid, "upper": mid + 1.0,
                "uncertainty_seconds": 0.5, "width_seconds": 1.0,
                "rows": len(lows), "consistent": False}
    return {"estimate": (lower + upper) / 2.0, "lower": lower, "upper": upper,
            "uncertainty_seconds": (upper - lower) / 2.0, "width_seconds": upper - lower,
            "rows": len(lows), "consistent": True}


# --------------------------------------------------------------------------
# figure 3's raw material: ticks and the rate series


def ticks(samples):
    """Group the sample rows into ticks.

    One tick is one pass of the recorder's own loop, which writes exactly
    one row per Ready pod. So a tick ends when a pod name repeats -- read
    off the file's own order rather than by rounding
    `seconds_since_start` to a guessed interval, which would break on the
    first missed scrape."""
    out = []
    current = []
    seen = set()
    for r in samples:
        pod = r.get("pod")
        if pod in seen:
            out.append(current)
            current, seen = [], set()
        seen.add(pod)
        current.append(r)
    if current:
        out.append(current)

    ticks_out = []
    for group in out:
        times = [float(r["seconds_since_start"]) for r in group if "seconds_since_start" in r]
        if not times:
            continue
        errored = [r.get("pod") for r in group if r.get("error")]
        total = 0.0
        counted = []
        for r in group:
            if r.get("error") or "request_count" not in r:
                continue
            total += float(r["request_count"])
            counted.append(r.get("pod"))
        ticks_out.append({
            "t": sum(times) / len(times),
            "total_request_count": total,
            "pods": tuple(sorted(counted)),
            "errored_pods": tuple(sorted(p for p in errored if p)),
        })
    return ticks_out


def rate_series(tick_list):
    """The served-rate series at the scrape interval's resolution, from
    RAW `request_count` differences and nothing else.

    An interval is left underivable (rate None) rather than guessed when
    the comparison would not be like for like: a different pod set between
    the two ticks (a scale event, a pod that could not be scraped), a
    non-advancing clock, or a counter that went backwards -- which is a
    container restart, and a restart resets every counter the sampler
    reads."""
    series = []
    for a, b in zip(tick_list, tick_list[1:]):
        dt = b["t"] - a["t"]
        entry = {"t_from": a["t"], "t_to": b["t"], "dt": dt,
                 "t_mid": (a["t"] + b["t"]) / 2.0, "rate": None, "reason": None}
        if dt <= 0:
            entry["reason"] = "clock did not advance between ticks"
        elif a["pods"] != b["pods"]:
            entry["reason"] = f"pod set changed ({len(a['pods'])} -> {len(b['pods'])} readable pods)"
        elif not a["pods"]:
            entry["reason"] = "no pod was readable at this tick"
        else:
            delta = b["total_request_count"] - a["total_request_count"]
            if delta < 0:
                entry["reason"] = "counter went backwards: a container restarted, so the series is not continuous here"
            else:
                entry["rate"] = delta / dt
        series.append(entry)
    return series


def _plateau(series, lo, hi):
    """The settled rate over [lo, hi], as the median of every interval
    fully inside it. Median, not mean: one underivable neighbour or one
    catch-up batch should not move the level the crossing is measured
    against."""
    rates = [e["rate"] for e in series
             if e["rate"] is not None and e["t_from"] >= lo and e["t_to"] <= hi]
    if not rates:
        return None
    return {"level": statistics.median(rates), "samples": len(rates),
            "spread": (max(rates) - min(rates)) if len(rates) > 1 else 0.0}


# --------------------------------------------------------------------------
# the three figures


def _executed(manifest, results):
    """Join the artifact's executed stages onto the manifest.

    Joined on `source_entry`, which `cmd/profile-runner` stamps from the
    profile entry a stage came from, rather than on position: the trace has
    no ramps so one entry is one stage, and an explicit key means a partial
    run (the matrix's "the replay cannot complete" row) still lines up
    instead of silently shifting by one. Position is the fallback when the
    artifact carries no entry numbers at all."""
    by_index = {s["index"]: s for s in manifest["stages"]}
    out = []
    for pos, r in enumerate(results.get("stages", []), start=1):
        index = r.get("source_entry") or pos
        spec = by_index.get(index)
        if spec is None:
            continue
        out.append((spec, r))
    return out


def _slope(xs, ys):
    """Least-squares slope, or None when it is not defined."""
    n = len(xs)
    if n < 2:
        return None
    mx, my = sum(xs) / n, sum(ys) / n
    den = sum((x - mx) ** 2 for x in xs)
    if den == 0:
        return None
    return sum((x - mx) * (y - my) for x, y in zip(xs, ys)) / den


def _req_s(value):
    """A rate for the text report, or "unrecorded" when the artifact carried
    none. load() refuses a results artifact missing `achieved_rate`, so this
    only fires for a figure-3 self-report read out of some other shape --
    and printing the word beats raising TypeError on a None format."""
    if value is None:
        return "unrecorded"
    return f"{float(value):.2f} req/s"


def _summary(values):
    if not values:
        return None
    s = sorted(values)
    return {
        "n": len(s),
        "min": s[0],
        "median": statistics.median(s),
        "mean": statistics.fmean(s),
        "p95": s[min(len(s) - 1, int(0.95 * (len(s) - 1) + 0.5))],
        "max": s[-1],
    }


def figure_stage_timing(manifest, results):
    """Figure 1. Needs no cluster signal at all: the artifact already
    carries start_time and end_time per stage, so this figure's resolution
    is `cmd/profile-runner`'s own wall-clock read and nothing is joined
    across processes.

    Every stage is included, sub-floor ones too, and deliberately: a
    floor governs whether the generator FIRES during a stage, not whether
    the runner held it for the right length of time. The floor counts are
    reported anyway, so the reader can see the figure does not depend on
    them."""
    pairs = _executed(manifest, results)
    if not pairs:
        return {"available": False, "reason": "the artifact records no executed stage"}

    held_error, gaps, drift = [], [], []
    rows = []
    first_start = parse_ts(pairs[0][1]["start_time"])
    first_scheduled = pairs[0][0]["scheduled_start_seconds"]
    prev_end = None
    for spec, r in pairs:
        start = parse_ts(r["start_time"])
        end = parse_ts(r["end_time"])
        held = end - start
        err = held - spec["configured_duration_seconds"]
        d = (start - first_start) - (spec["scheduled_start_seconds"] - first_scheduled)
        gap = None if prev_end is None else start - prev_end
        prev_end = end
        held_error.append(err)
        drift.append(d)
        if gap is not None:
            gaps.append(gap)
        rows.append({"index": spec["index"], "band": spec["band"],
                     "configured_seconds": spec["configured_duration_seconds"],
                     "scheduled_offset_seconds": spec["scheduled_start_seconds"] - first_scheduled,
                     "elapsed_seconds": start - first_start,
                     "held_seconds": held, "held_error_seconds": err,
                     "gap_before_seconds": gap, "drift_seconds": d})

    # Drift per stage at checkpoints through the run. This is the series
    # the matrix asks for: a CONSTANT per-stage cost leaves drift/stage
    # flat across the checkpoints, while a COMPOUNDING one makes it rise.
    checkpoints = []
    n = len(rows)
    for frac in (0.1, 0.2, 0.3, 0.4, 0.5, 0.6, 0.7, 0.8, 0.9, 1.0):
        i = max(1, int(round(frac * n)))
        row = rows[i - 1]
        checkpoints.append({"stages": i,
                            "elapsed_seconds": row["elapsed_seconds"],
                            "drift_seconds": row["drift_seconds"],
                            "drift_per_stage_seconds": row["drift_seconds"] / i})

    return {
        "available": True,
        "resolution": ("cmd/profile-runner's own time.Now() reads, written to the artifact as RFC3339Nano; "
                       "no cluster signal and no second clock is involved in this figure"),
        "stages_measured": n,
        "stages_configured": manifest["stage_count"],
        "sub_floor_stages_included": sum(1 for s, _ in pairs
                                         if s["below_request_interval"] or s["below_wake_period"]),
        "held_error_seconds": _summary(held_error),
        "inter_stage_gap_seconds": _summary(gaps),
        "final_drift_seconds": rows[-1]["drift_seconds"],
        "drift_checkpoints": checkpoints,
        "held_error_slope_per_stage": _slope([r["index"] for r in rows], held_error),
        "gap_slope_per_stage": _slope([r["index"] for r in rows if r["gap_before_seconds"] is not None],
                                      gaps),
        "rows": rows,
    }


def figure_achieved_rate(manifest, results):
    """Figure 2, the generator's SELF-REPORT, reported per band so no
    sub-floor stage lands in a headline number.

    The sub-wake band gets one extra column that is the whole point of
    having it: for each such stage, whether the reported achieved rate
    sits closer to the stage's OWN configured rate or to the PREVIOUS
    stage's. Floor B says the previous stage's rate may still be running,
    and that column is the evidence for it rather than prose.

    The COMPOSED floor cuts across the bands rather than being one, because
    it is a property of a stage and its predecessor together. A stage that
    trips it is carved out of the sound set even though its band is
    `above-both`: this story's own run had 2 such stages report
    `achieved_rate` 0, which is what put a 0.000 minimum in a headline that
    claimed to cover only stages above both floors."""
    pairs = _executed(manifest, results)
    if not pairs:
        return {"available": False, "reason": "the artifact records no executed stage"}

    bands = {}
    prev_rate = None
    composed, composed_fired_nothing = [], []
    fired_nothing, fired_and_missed, previous_rate_fits_better = [], [], []
    own_rate_fits_better = 0
    # Buckets by stage length, because the figure's own resolution is a
    # function of it: one whole request over a 150ms window at 10 req/s is
    # two thirds of the expected count, so a short stage reads far from 1.0
    # for a reason that is quantisation and not a shortfall. Without this
    # split the headline min looks like a miss.
    by_duration = {"under-200ms": [], "200ms-500ms": [], "500ms-and-over": []}
    within_one_request = 0
    sound_count = 0
    # The same shortfall expressed in whole REQUESTS rather than as a
    # ratio, which is the only form of it that can be read without knowing
    # the stage's length. The pacer issues request k at k/rate after the
    # window opened and the sample is taken at the stage's end, so a
    # shortfall of well under one request is the floor in
    # `elapsed/interval` and nothing else. A ratio hides that; a count of
    # requests does not.
    shortfall_requests = []
    shortfall_by_index = []
    # THE EPOCH/WINDOW OFFSET, a mechanism read off the generator's own
    # code and then measured here, recorded as a hypothesis with a
    # predicted magnitude rather than asserted as a cause (the same
    # treatment Story 8.7 gave its `extraCost` mechanism).
    #
    # `SetRate` resets `windowStart` and `firedCount` immediately, under
    # the mutex. But `run()`'s pacing loop only notices the new interval on
    # its NEXT wake-up, and until then its ticker is still running at the
    # PREVIOUS rate's wake period -- so the pacer's epoch (and with it
    # "what is due") starts up to `wakePeriod(previous interval)` AFTER the
    # achieved-rate window opened. The window is therefore longer than the
    # pacing epoch by that much, and `achieved_rate` under-reports by about
    #     rate * wakePeriod(previous rate)   requests,
    # which is up to `rate * 100ms` when the previous stage was slow. The
    # requests are not lost: they were never due. It is a reporting offset
    # on short stages that decays to nothing as a stage lengthens.
    offset_predicted, offset_observed_over_predicted, corrected_ratios = [], [], []
    for spec, r in pairs:
        # Not `.get(..., 0.0)`: load() refuses an artifact missing this
        # field, so a 0.0 here is a measured zero and nothing else.
        achieved = float(r["achieved_rate"])
        configured = spec["configured_rate"]
        duration = spec["configured_duration_seconds"]
        ratio = achieved / configured if configured else None
        band = bands.setdefault(spec["band"], {"ratios": [], "n": 0})
        band["n"] += 1
        if ratio is not None:
            band["ratios"].append(ratio)

        # The manifest's own flag when it carries one; derived otherwise, so
        # a run recorded before the composed floor was known still reads
        # correctly rather than silently keeping those stages in the sound
        # set. Derived exactly the way gen-trace.py's `floors` and
        # `warnShortStages` compute it.
        below_composed = spec.get("below_composed_floor")
        if below_composed is None:
            # Back-derived for a manifest written before the composed floor
            # was known, using the same predicate gen-trace.py's `floors`
            # and `warnShortStages` use -- NEITHER documented floor, then
            # below the composition. A different predicate here would put a
            # different set of stages in the carve-out than the cross-check
            # verifies.
            interval = 1.0 / configured if configured else 0.0
            prev_wake = WAKE_MAX_SECONDS if prev_rate is None else wake_period(prev_rate)
            below_composed = (not spec["below_request_interval"]
                              and not spec["below_wake_period"]
                              and duration < interval + prev_wake)
        in_sound_band = spec["band"] in ("above-both", "marker-step")
        if below_composed:
            row = {"index": spec["index"], "band": spec["band"],
                   "configured_rate": configured, "configured_seconds": duration,
                   "previous_rate": prev_rate, "achieved_rate": achieved,
                   "in_sound_band": in_sound_band}
            composed.append(row)
            if achieved == 0.0:
                composed_fired_nothing.append(row)

        if in_sound_band and ratio is not None and not below_composed:
            sound_count += 1
            bucket = ("under-200ms" if duration < 0.2 else
                      "200ms-500ms" if duration < 0.5 else "500ms-and-over")
            by_duration[bucket].append(ratio)
            # One whole request as a fraction of what the stage expected.
            # A ratio inside it is indistinguishable from exact at this
            # window length.
            quantisation = 1.0 / (configured * duration) if configured * duration > 0 else None
            if quantisation is not None and abs(1.0 - ratio) <= quantisation:
                within_one_request += 1
            missing = (configured - achieved) * duration
            shortfall_requests.append(missing)
            shortfall_by_index.append((spec["index"], missing))
            if prev_rate:
                predicted = configured * wake_period(prev_rate)
                offset_predicted.append(predicted)
                corrected_ratios.append((achieved * duration + predicted) / (configured * duration))
                # Only where the prediction is big enough to be
                # distinguishable from the one-request quantisation above
                # it; below that the ratio is dominated by the floor in
                # elapsed/interval and says nothing about this mechanism.
                if predicted > 1.0:
                    offset_observed_over_predicted.append(missing / predicted)

        if spec["below_request_interval"]:
            # Never counted as a rate the generator failed to reach: the
            # pacer had nothing due. The two cases are kept apart because
            # they mean different things -- zero is the floor behaving as
            # documented, non-zero is a stage that fired anyway.
            (fired_nothing if achieved == 0.0 else fired_and_missed).append(
                {"index": spec["index"], "configured_rate": configured,
                 "configured_seconds": duration, "achieved_rate": achieved})
        if spec["below_wake_period"] and prev_rate is not None and achieved > 0:
            own = abs(achieved - configured)
            prev = abs(achieved - prev_rate)
            if prev < own:
                previous_rate_fits_better.append(
                    {"index": spec["index"], "configured_rate": configured,
                     "previous_rate": prev_rate, "achieved_rate": achieved})
            else:
                own_rate_fits_better += 1
        prev_rate = configured

    sound = [s for s in ("above-both", "marker-step") if s in bands]
    # Accumulated in the loop above, not re-derived from `bands`: the
    # composed-floor stages have to be out of this list, and a band's own
    # ratio list still holds them (deliberately -- per_band below is the
    # per-band record, sound_* is the quotable set).
    sound_ratios = [r for bucket in by_duration.values() for r in bucket]

    per_band = {}
    for name, b in sorted(bands.items()):
        per_band[name] = {
            "n": b["n"],
            "ratio": _summary(b["ratios"]),
            # A band is quotable only in the sense that its FLOOR status
            # permits quoting; the composed floor is carved out per stage
            # above, so a band's own ratio summary is a record and the
            # sound_* figures are the quotable ones.
            "quotable": name in ("above-both", "marker-step"),
            "caveat": None if name in ("above-both", "marker-step") else
                      (FLOOR_A if name == "sub-interval" else
                       FLOOR_B if name == "sub-wake" else FLOOR_A + "; and " + FLOOR_B),
        }

    return {
        "available": True,
        "resolution": ("workloadgen.AchievedRate() is firedCount/(now - windowStart) with windowStart reset "
                       "on every SetRate, so a stage of duration d is measured over a ~d window and is "
                       "quantised by one whole request: +/- 1/d req/s. It is the generator's open-loop SEND "
                       "rate, not successful responses (Story 8.7, Finding 24b) -- see the served-load rule"),
        "sound_stage_ratio": _summary(sound_ratios),
        "sound_bands": sound,
        "sound_stage_ratio_by_duration": {k: _summary(v) for k, v in by_duration.items()},
        "sound_within_one_request": within_one_request,
        "sound_stages": sound_count,
        "sound_shortfall_requests": _summary(shortfall_requests),
        "sound_shortfall_slope_per_stage": _slope([i for i, _ in shortfall_by_index],
                                                  [v for _, v in shortfall_by_index]),
        "epoch_offset": {
            "mechanism": ("SetRate resets windowStart immediately, but run()'s pacing loop only notices the new "
                          "interval on its next wake-up -- still ticking at the PREVIOUS rate's wake period -- so "
                          "the achieved-rate window opens up to wakePeriod(previous rate) before the pacing epoch "
                          "does. Predicted under-report: rate * wakePeriod(previous rate) requests, up to "
                          "rate * 100ms after a slow stage. The requests were never due, so none are lost; this is "
                          "a reporting offset on short stages. HYPOTHESIS with a predicted magnitude, not a "
                          "measured cause"),
            "predicted_requests": _summary(offset_predicted),
            "observed_over_predicted": _summary(offset_observed_over_predicted),
            "ratio_corrected": _summary(corrected_ratios),
        },
        "per_band": per_band,
        "composed_floor": {
            "caveat": FLOOR_C,
            # The flag is only set when NEITHER documented floor applies
            # (gen-trace.py's `floors`, matching warnShortStages), so every
            # composed-floor stage is in an otherwise-sound band and the
            # total and the carve-out are the same number by construction.
            # Both keys stay: report.json is parsed by other readers, and
            # an earlier revision of this tool made them differ.
            "stages": len(composed),
            "carved_out_of_sound_set": sum(1 for r in composed if r["in_sound_band"]),
            "fired_nothing": len(composed_fired_nothing),
            "carved_out_fired_nothing": sum(1 for r in composed_fired_nothing if r["in_sound_band"]),
            "examples": [r for r in composed if r["in_sound_band"]][:10] or composed[:10],
        },
        "sub_wake_own_rate_fits_better": own_rate_fits_better,
        "sub_interval_fired_nothing": len(fired_nothing),
        "sub_interval_fired_and_missed": len(fired_and_missed),
        "sub_interval_fired_and_missed_examples": fired_and_missed[:10],
        "sub_wake_previous_rate_fits_better": len(previous_rate_fits_better),
        "sub_wake_examples": previous_rate_fits_better[:10],
    }


def figure_rate_change_latency(manifest, results, samples, alignment):
    """Figure 3: how quickly each rate change takes effect, from per-pod
    `request_count` differences at the scrape interval's resolution.

    Measured only at the trace's marker steps. That is not a reduction of
    the question but the resolution answering it: a stage shorter than one
    scrape interval has no interval of its own in this series, so timing
    its rate change would mean reading a number the instrument cannot
    produce. The short stages are covered by figures 1 and 2; this figure
    states its resolution so a reader can see which stages it can speak
    for."""
    if not samples:
        return {"available": False, "reason": "no sample series: cmd/scaleout-recorder was not run alongside the replay"}
    if alignment is None:
        return {"available": False, "reason": "sample rows carry no ts/seconds_since_start pair, so the two clocks cannot be aligned"}

    tick_list = ticks(samples)
    series = rate_series(tick_list)
    derivable = [e for e in series if e["rate"] is not None]
    if not derivable:
        return {"available": False, "reason": "no interval in the sample series is derivable (see rate_series)",
                "intervals": len(series)}
    scrape_interval = statistics.median([e["dt"] for e in derivable])

    by_index = {s["index"]: s for s in manifest["stages"]}
    artifact = {}
    for pos, r in enumerate(results.get("stages", []), start=1):
        artifact[r.get("source_entry") or pos] = r

    start0 = alignment["estimate"]
    steps = []
    for step in manifest.get("marker_steps", []):
        pre_i, post_i = step["pre_index"], step["post_index"]
        pre_r, post_r = artifact.get(pre_i), artifact.get(post_i)
        if pre_r is None or post_r is None:
            steps.append({"marker": step["marker"], "resolved": False,
                          "reason": "the replay stopped before this step ran"})
            continue
        # Recorder-relative seconds for the three instants that matter.
        pre_start = parse_ts(pre_r["start_time"]) - start0
        change_at = parse_ts(post_r["start_time"]) - start0
        post_end = parse_ts(post_r["end_time"]) - start0

        pre = _plateau(series, pre_start + PLATEAU_SETTLE_SECONDS, change_at)
        post = _plateau(series, change_at + PLATEAU_SETTLE_SECONDS, post_end)
        row = {
            "marker": step["marker"], "pre_index": pre_i, "post_index": post_i,
            "configured_from": step["from_rate"], "configured_to": step["to_rate"],
            "change_at_seconds": change_at,
            "measured_pre_level": pre["level"] if pre else None,
            "measured_post_level": post["level"] if post else None,
            "pre_plateau_samples": pre["samples"] if pre else 0,
            "post_plateau_samples": post["samples"] if post else 0,
            # Reported BESIDE the measurement, as the generator's own
            # self-report -- never as the measurement (the spec's third
            # acceptance criterion).
            "artifact_achieved_rate_pre": pre_r.get("achieved_rate"),
            "artifact_achieved_rate_post": post_r.get("achieved_rate"),
            "resolved": False,
        }
        if pre is None or post is None:
            row["reason"] = "one half of the step has no derivable interval fully inside it"
            steps.append(row)
            continue
        swing = post["level"] - pre["level"]
        noise = max(pre["spread"], post["spread"])
        if abs(swing) <= noise:
            # The step did not clear the series' own noise, so any crossing
            # time would be a reading of the noise. Reported rather than
            # quoted -- which is the same refusal the rest of this tool
            # makes about sub-floor stages.
            row["reason"] = (f"the measured swing ({swing:+.1f} req/s) does not exceed the plateaus' own "
                             f"spread ({noise:.1f} req/s): a crossing time here would be a reading of the noise")
            row["measured_swing"] = swing
            steps.append(row)
            continue
        threshold = pre["level"] + swing / 2.0
        crossing = None
        # The last interval that had NOT crossed yet, so the bracket's lower
        # bound is a fact rather than an artefact of where the tick
        # boundaries happened to fall. Taking the crossing interval's own
        # t_from as the lower bound instead would overstate an instant
        # switch by up to one whole interval, purely because the interval
        # straddling the change is skipped as mixed.
        not_yet = None
        for e in series:
            if e["rate"] is None or e["t_from"] < change_at:
                continue
            if (swing > 0 and e["rate"] >= threshold) or (swing < 0 and e["rate"] <= threshold):
                crossing = e
                break
            not_yet = e
        if crossing is None:
            row["reason"] = "the series never crossed the midpoint between the two measured levels after the change"
            steps.append(row)
            continue
        # An interval is an AVERAGE over its own window, so what the series
        # establishes is a bracket, never an instant: by `upper` the rate
        # had certainly reached half way, and at `lower` it certainly had
        # not. `lower` is 0 when the very first interval after the change
        # already crossed -- the series says nothing earlier, and claiming
        # otherwise would be inventing precision.
        lower = max(0.0, (not_yet["t_to"] - change_at) if not_yet else 0.0)
        upper = crossing["t_to"] - change_at
        row.update({
            "resolved": True,
            "threshold_rate": threshold,
            "measured_swing": swing,
            "latency_lower_seconds": lower,
            "latency_point_seconds": (lower + upper) / 2.0,
            "latency_upper_seconds": upper,
            "crossing_interval_seconds": crossing["dt"],
            "bracket_is_open_below": not_yet is None,
        })
        steps.append(row)

    resolved = [s for s in steps if s.get("resolved")]
    return {
        "available": True,
        "method": ("consecutive per-pod request_count differences from cmd/scaleout-recorder's sample JSONL, "
                   "summed across pods per tick; never achieved_rate"),
        "resolution_seconds": scrape_interval,
        "clock_alignment_uncertainty_seconds": alignment["uncertainty_seconds"],
        "resolution": (f"one scrape interval ({scrape_interval:.3f}s, the median derivable tick gap) plus "
                       f"{alignment['uncertainty_seconds']:.3f}s of alignment uncertainty between the runner's "
                       f"clock and the recorder's; a rate change inside a stage shorter than the scrape "
                       f"interval is below this instrument's resolution and is not timed here"),
        "clock_alignment_consistent": alignment["consistent"],
        "intervals_total": len(series),
        "intervals_derivable": len(derivable),
        "steps_resolved": len(resolved),
        "steps_total": len(steps),
        "latency_point_seconds": _summary([s["latency_point_seconds"] for s in resolved]),
        "latency_upper_seconds": _summary([s["latency_upper_seconds"] for s in resolved]),
        # When every resolved step's bracket is open below, the series ruled
        # out nothing earlier than the change itself, so the figure is an
        # UPPER BOUND and the point estimates are just half of it. Saying
        # "median 0.317s" without saying this would be quoting a precision
        # the instrument never had -- the exact error this epic withdrew a
        # claim to once already.
        "all_brackets_open_below": bool(resolved) and all(s.get("bracket_is_open_below") for s in resolved),
        "steps": steps,
    }


def served_load(manifest, results, samples, alignment):
    """The trace-replay equivalent of calibration/check-run.py's rule 6.

    `achieved_rate` is the generator's open-loop SEND rate and passes while
    the request path is dead (Story 8.7, Finding 24b: 199.96/200 reported
    against 0.2 req/s actually served). So every figure above that reads
    the artifact needs this rule beside it, saying whether the path carried
    the load at all. Two limits travel with it verbatim from the rule it
    comes from: it separates a dead path from a live one and has no
    calibrated behaviour between the floor and 1.0, and the sum skips
    unscrapable ticks, so a partially unreadable service is measured only
    over the ticks it answered.

    What the run was ASKED for comes from the manifest's own
    `expected_requests`, which is zero for a sub-interval stage -- the
    pacer had nothing due there, so counting rate*duration would compare
    the run against demand that never existed."""
    pairs = _executed(manifest, results)
    if not pairs or not samples or alignment is None:
        return {"available": False, "reason": "needs the artifact, the sample series and a clock alignment"}

    replay_start = parse_ts(pairs[0][1]["start_time"]) - alignment["estimate"]
    replay_end = parse_ts(pairs[-1][1]["end_time"]) - alignment["estimate"]
    expected = sum(spec["expected_requests"] for spec, _ in pairs)
    # How much of that demand is UNCERTAIN rather than due. `manifest_for`
    # zeroes `expected_requests` for a sub-interval stage because the pacer
    # certainly had nothing due there -- a deterministic "will". The
    # composed floor is a "may": whether anything fires depends on where
    # the wake-up lands, and on the retained run 2 of its 3 such stages
    # fired nothing while the third did. Zeroing them would assert a
    # certainty the mechanism does not have; charging them in full
    # overstates the demand by up to one wake period's worth each. So the
    # denominator keeps what the schedule asked for and the uncertain part
    # is reported beside it, letting a reader see its size for THIS run
    # instead of this tool picking a side silently. The per-run figures are
    # in the report, not here -- on the retained run they move the share by
    # less than a thousandth, but a trace aimed at the composed floor could
    # make them matter.
    composed_specs = [spec for spec, _ in pairs if spec.get("below_composed_floor")]
    uncertain = sum(spec["expected_requests"] for spec in composed_specs)

    per_pod = {}
    for r in samples:
        if r.get("error") or "request_count" not in r or "seconds_since_start" not in r:
            continue
        t = float(r["seconds_since_start"])
        if t < replay_start or t > replay_end:
            continue
        per_pod.setdefault(r["pod"], []).append((t, float(r["request_count"])))
    served = 0.0
    # Both ways a pod can drop OUT of the sum, counted and named rather
    # than only landing in report.json: either lowers the share with no
    # explanation in the text report, and a restarted pod lowering it looks
    # exactly like a path that did not carry the load.
    reset_pods, thin_pods = [], []
    for pod, rows in sorted(per_pod.items()):
        rows.sort()
        if len(rows) < 2:
            # One in-window row cannot be differenced: nothing this pod
            # served inside the window is knowable from it.
            thin_pods.append(pod)
            continue
        delta = rows[-1][1] - rows[0][1]
        if delta < 0:
            # A container restart resets every counter the sampler reads,
            # so first-to-last is not this pod's traffic.
            reset_pods.append(pod)
            continue
        served += delta

    share = (served / expected) if expected else None
    return {
        "available": True,
        "window_seconds": replay_end - replay_start,
        "pods": sorted(per_pod),
        "pods_counted": len(per_pod) - len(reset_pods) - len(thin_pods),
        "counter_resets": len(reset_pods),
        "counter_reset_pods": reset_pods,
        "pods_too_few_rows": thin_pods,
        "served_requests": served,
        "expected_requests": expected,
        "composed_floor_stages_charged": len(composed_specs),
        "composed_floor_requests_charged": uncertain,
        "share": share,
        "share_excluding_composed_floor": ((served / (expected - uncertain))
                                           if expected - uncertain > 0 else None),
        "floor": SERVED_LOAD_FLOOR,
        "passes": None if share is None else share >= SERVED_LOAD_FLOOR,
        "limits": ("separates a dead request path from a live one only -- no calibrated behaviour between "
                   f"{SERVED_LOAD_FLOOR} and 1.0; unscrapable ticks are skipped, so a partially unreadable "
                   "service is measured over the ticks it answered"),
    }


# --------------------------------------------------------------------------
# the report


def floor_agreement(manifest, runner_warnings):
    """Does `cmd/profile-runner` agree with the manifest about which stages
    are controls?

    `warnShortStages` warns once per stage per floor it crosses, from the
    profile it parsed. `gen-trace.py` labels the same stages in Python. The
    counts must match exactly, because every "unreliable" label in this
    report rests on the manifest's flags and nothing else would notice if
    they were wrong.

    All three floors are compared, but the composed floor needs one extra
    rule. Its warning was added BY this story, so a log captured before it
    existed carries zero such lines -- which is indistinguishable from "the
    runner looked and found none". When the manifest labels composed-floor
    stages and the log shows none at all, the composed half is reported as
    NOT VERIFIABLE rather than agreeing: for such a run the composed-floor
    section rests on `manifest.json` alone, with no independent reading
    behind it, and saying so is the whole point of this check."""
    expected = {
        "below_request_interval": sum(1 for s in manifest["stages"] if s["below_request_interval"]),
        "below_wake_period": sum(1 for s in manifest["stages"] if s["below_wake_period"]),
        # A manifest predating the composed floor carries no such key.
        "below_composed_floor": sum(1 for s in manifest["stages"] if s.get("below_composed_floor")),
    }
    if not runner_warnings:
        return {"available": False,
                "expected": expected,
                "reason": "no profile-runner.log beside the artifacts, so the runner's own reading of the "
                          "three floors cannot be compared with the manifest's"}

    warned = {k: runner_warnings.get(k, 0) for k in expected}
    documented_agree = (expected["below_request_interval"] == warned["below_request_interval"]
                        and expected["below_wake_period"] == warned["below_wake_period"])
    # The log predates the warning: the manifest says there are such stages
    # and the runner emitted not one line about any of them.
    composed_unverifiable = expected["below_composed_floor"] > 0 and warned["below_composed_floor"] == 0
    composed_agree = (not composed_unverifiable
                      and expected["below_composed_floor"] == warned["below_composed_floor"])
    return {
        "available": True,
        "expected": expected,
        "warned": warned,
        # Kept at their original spellings as well: report.json is an
        # artifact other readers already parse, and dropping the flat keys
        # would break them for no gain.
        "expected_below_request_interval": expected["below_request_interval"],
        "expected_below_wake_period": expected["below_wake_period"],
        "warned_below_request_interval": warned["below_request_interval"],
        "warned_below_wake_period": warned["below_wake_period"],
        "documented_floors_agree": documented_agree,
        "composed_floor_agrees": composed_agree,
        "composed_floor_unverifiable": composed_unverifiable,
        # `agrees` now means "every floor this log can speak for matches".
        # It is deliberately NOT true when the composed half is
        # unverifiable, so the text report has to say so.
        "agrees": documented_agree and (composed_agree or not expected["below_composed_floor"]),
    }


def analyse(run):
    data = load(run)
    report = {"run": data["run"], "problems": list(data["problems"])}
    report["inputs"] = {k: data.get(k) for k in ("results_file", "samples_file")}
    report["samples_truncated_lines"] = data.get("samples_truncated_lines", 0)
    report["conditions"] = data.get("conditions")
    report["runner_warnings"] = data.get("runner_warnings")

    manifest = data.get("manifest")
    results = data.get("results")
    samples = data.get("samples") or []
    if manifest is None:
        return report
    report["trace"] = {k: manifest.get(k) for k in
                       ("seed", "stage_count", "configured_total_seconds",
                        "configured_total_requests", "band_counts", "parameters")}
    report["trace"]["marker_step_count"] = len(manifest.get("marker_steps", []))
    report["floor_agreement"] = floor_agreement(manifest, data.get("runner_warnings"))

    alignment = align_run_start(samples) if samples else None
    report["clock_alignment"] = alignment

    if results is None:
        return report

    executed = _executed(manifest, results)
    report["completion"] = {
        "stages_configured": manifest["stage_count"],
        "stages_executed": len(executed),
        "complete": len(executed) == manifest["stage_count"],
        # The matrix's "the replay cannot complete" row: partial results are
        # valid up to their last stage, and the stopping point is named.
        "stopped_at_stage": executed[-1][0]["index"] if executed else None,
        "profile_files": results.get("profile_files"),
    }

    report["figures"] = {
        "stage_timing": figure_stage_timing(manifest, results),
        "achieved_rate": figure_achieved_rate(manifest, results),
        "rate_change_latency": figure_rate_change_latency(manifest, results, samples, alignment),
    }
    report["served_load"] = served_load(manifest, results, samples, alignment)
    return report


def rows(report):
    """The report as check-run.py-style (level, name, detail) rows."""
    out = []
    for name, detail in report.get("problems", []):
        out.append(("FAIL", name, detail))
    if "trace" not in report:
        return out or [("FAIL", "manifest", "nothing could be analysed")]

    t = report["trace"]
    out.append(("INFO", "trace", f"seed {t['seed']}, {t['stage_count']} stages, "
                                 f"{t['configured_total_seconds']:.1f}s configured, "
                                 f"{t['marker_step_count']} marker steps; bands "
                                 + ", ".join(f"{k}={v}" for k, v in sorted((t["band_counts"] or {}).items()))))
    if report.get("conditions") is None:
        out.append(("WARN", "conditions", "no run.json: the conditions this run was taken under are unrecorded, "
                                          "so no figure below can be quoted with them"))
    else:
        c = report["conditions"]
        out.append(("INFO", "conditions", "; ".join(f"{k}={c[k]}" for k in sorted(c) if not isinstance(c[k], (dict, list)))))

    fa = report.get("floor_agreement", {})
    if not fa.get("available"):
        out.append(("WARN", "floor agreement", fa.get("reason", "not available")))
    else:
        exp, warned = fa["expected"], fa["warned"]
        if fa["documented_floors_agree"]:
            out.append(("PASS", "floor agreement", f"cmd/profile-runner warned about exactly the stages the manifest "
                                                   f"labels for the two documented floors: "
                                                   f"{warned['below_request_interval']} below one request interval and "
                                                   f"{warned['below_wake_period']} below the wake period. Every "
                                                   "'unreliable' label below rests on these flags, so the two readings "
                                                   "of the floors have to match"))
        else:
            out.append(("FAIL", "floor agreement", f"the manifest labels {exp['below_request_interval']} stages below "
                                                   f"one request interval and {exp['below_wake_period']} below the wake "
                                                   f"period, but cmd/profile-runner warned about "
                                                   f"{warned['below_request_interval']} and "
                                                   f"{warned['below_wake_period']}: the two tools disagree about which "
                                                   "stages are controls, so no 'unreliable' label below can be trusted"))
        if fa["composed_floor_unverifiable"]:
            out.append(("WARN", "floor agreement (composed)",
                        f"the manifest labels {exp['below_composed_floor']} stage(s) below the composed floor and this "
                        "run's profile-runner.log carries no composed-floor warning at all -- the log predates that "
                        "warning, so the composed-floor section below rests on manifest.json alone with no independent "
                        "reading behind it. Not a disagreement; an unverified half"))
        elif not exp["below_composed_floor"]:
            out.append(("INFO", "floor agreement (composed)",
                        "the manifest labels no stage below the composed floor, so there is nothing to cross-check"))
        elif fa["composed_floor_agrees"]:
            out.append(("PASS", "floor agreement (composed)",
                        f"cmd/profile-runner warned about exactly the {warned['below_composed_floor']} composed-floor "
                        "stage(s) the manifest labels"))
        else:
            out.append(("FAIL", "floor agreement (composed)",
                        f"the manifest labels {exp['below_composed_floor']} stage(s) below the composed floor but "
                        f"cmd/profile-runner warned about {warned['below_composed_floor']}: the two tools disagree, so "
                        "the composed-floor carve-out below cannot be trusted"))

    if "completion" not in report:
        return out
    comp = report["completion"]
    if comp["complete"]:
        out.append(("PASS", "completion", f"all {comp['stages_executed']} stages replayed end to end"))
    else:
        out.append(("WARN", "completion", f"{comp['stages_executed']} of {comp['stages_configured']} stages ran; "
                                          f"the run stopped at trace stage {comp['stopped_at_stage']} -- "
                                          "every figure below describes only the stages that executed"))
    if report.get("samples_truncated_lines"):
        out.append(("WARN", "samples", f"{report['samples_truncated_lines']} sample line(s) were truncated "
                                       "(an interrupted write); the rest were read"))

    # ---- served load, first: it says whether anything below is a
    # measurement of the request path at all.
    sl = report.get("served_load", {})
    if not sl.get("available"):
        out.append(("WARN", "served load", sl.get("reason", "not available")))
    elif sl["share"] is None:
        out.append(("FAIL", "served load", "the schedule asks for no requests at all, so the load carried "
                                           "cannot be compared with the load asked for"))
    elif sl["passes"]:
        out.append(("PASS", "served load", f"the pods served {sl['served_requests']:.0f} requests against "
                                           f"{sl['expected_requests']:.0f} the schedule asked for "
                                           f"({sl['share']:.3f}); floor {sl['floor']}. {sl['limits']}"))
    else:
        out.append(("FAIL", "served load", f"the pods served {sl['served_requests']:.0f} requests against "
                                           f"{sl['expected_requests']:.0f} asked for ({sl['share']:.3f}), below the "
                                           f"{sl['floor']} floor: the request path did not carry this trace, so "
                                           "nothing here measures a replay of it -- note achieved_rate is the "
                                           "generator's send rate and passes anyway"))
    if sl.get("available") and sl.get("composed_floor_stages_charged"):
        out.append(("INFO", "served load (uncertain demand)",
                    f"{sl['composed_floor_requests_charged']:.1f} of the "
                    f"{sl['expected_requests']:.0f} requests in the denominator come from "
                    f"{sl['composed_floor_stages_charged']} composed-floor stage(s), where whether anything was due "
                    "at all depends on where the pacer's wake-up landed. They are charged in full rather than zeroed, "
                    "because the composed floor is a 'may' and the sub-interval zero is a 'will'; excluding them "
                    f"would read {sl['share_excluding_composed_floor']:.3f} instead of {sl['share']:.3f}"))
    if sl.get("available"):
        # Printed unconditionally, pass or fail: a pod dropped from the sum
        # lowers the share, and without this line the text report gives no
        # reason for it.
        if sl["counter_reset_pods"] or sl["pods_too_few_rows"]:
            parts = []
            if sl["counter_reset_pods"]:
                parts.append(f"{len(sl['counter_reset_pods'])} pod(s) whose counter went backwards "
                             f"({', '.join(p[-12:] for p in sl['counter_reset_pods'])}) -- a container restarted, so "
                             "first-to-last is not that pod's traffic")
            if sl["pods_too_few_rows"]:
                parts.append(f"{len(sl['pods_too_few_rows'])} pod(s) with fewer than two in-window rows "
                             f"({', '.join(p[-12:] for p in sl['pods_too_few_rows'])}) -- nothing to difference")
            out.append(("WARN", "served load (pods dropped)",
                        f"{sl['pods_counted']} of {len(sl['pods'])} pod(s) are in the sum above; dropped: "
                        + "; ".join(parts) + ". Each one lowers the share without the path having failed"))
        else:
            out.append(("INFO", "served load (pods dropped)",
                        f"all {sl['pods_counted']} pod(s) in the window are in the sum: no counter reset and no pod "
                        "with too few rows to difference"))

    # ---- figure 1
    f1 = report["figures"]["stage_timing"]
    if not f1["available"]:
        out.append(("FAIL", "figure 1 stage timing", f1["reason"]))
    else:
        he, gap = f1["held_error_seconds"], f1["inter_stage_gap_seconds"]
        out.append(("INFO", "figure 1 stage timing", f"resolution: {f1['resolution']}"))
        out.append(("INFO", "figure 1 held error", f"{he['n']} stages; median {he['median'] * 1e3:+.2f}ms, "
                                                   f"mean {he['mean'] * 1e3:+.2f}ms, p95 {he['p95'] * 1e3:+.2f}ms, "
                                                   f"max {he['max'] * 1e3:+.2f}ms, min {he['min'] * 1e3:+.2f}ms"))
        if gap:
            out.append(("INFO", "figure 1 inter-stage gap", f"median {gap['median'] * 1e3:.2f}ms, "
                                                            f"mean {gap['mean'] * 1e3:.2f}ms, p95 {gap['p95'] * 1e3:.2f}ms, "
                                                            f"max {gap['max'] * 1e3:.2f}ms -- the set_rate and status "
                                                            "round trips between stages"))
        out.append(("INFO", "figure 1 drift", f"final drift {f1['final_drift_seconds']:+.3f}s over "
                                              f"{f1['stages_measured']} stages; drift per stage at checkpoints: "
                                              + ", ".join(f"{c['stages']}:{c['drift_per_stage_seconds'] * 1e3:.2f}ms"
                                                          for c in f1["drift_checkpoints"])
                                              + " -- flat means a constant per-stage cost, rising means a compounding one"))
        out.append(("INFO", "figure 1 floors", f"{f1['sub_floor_stages_included']} of {f1['stages_measured']} stages "
                                               "measured here sit below a floor; a floor governs whether the generator "
                                               "FIRES during a stage, not how long the runner held it, so this figure "
                                               "does not rest on them"))

    # ---- figure 2
    f2 = report["figures"]["achieved_rate"]
    if not f2["available"]:
        out.append(("FAIL", "figure 2 achieved rate", f2["reason"]))
    else:
        out.append(("INFO", "figure 2 achieved rate", f"GENERATOR SELF-REPORT, not a measurement. "
                                                      f"resolution: {f2['resolution']}"))
        s = f2["sound_stage_ratio"]
        if s:
            out.append(("INFO", "figure 2 sound stages", f"{s['n']} stages above both floors ({', '.join(f2['sound_bands'])}): "
                                                         f"achieved/configured median {s['median']:.3f}, mean {s['mean']:.3f}, "
                                                         f"min {s['min']:.3f}, p95 {s['p95']:.3f}, max {s['max']:.3f}"))
            out.append(("INFO", "figure 2 quantisation", f"{f2['sound_within_one_request']} of {f2['sound_stages']} sound "
                                                         "stages read within ONE WHOLE REQUEST of their configured rate, "
                                                         "which is this figure's resolution at that stage's window length -- "
                                                         "so a low ratio on a short stage is quantisation, not a shortfall"))
            parts = []
            for bucket, summary in f2["sound_stage_ratio_by_duration"].items():
                if summary:
                    parts.append(f"{bucket} n={summary['n']} median {summary['median']:.3f} min {summary['min']:.3f}")
            if parts:
                out.append(("INFO", "figure 2 by stage length", "; ".join(parts)
                            + " -- the shortest stages carry the coarsest window, so they spread most"))
            sf = f2["sound_shortfall_requests"]
            if sf:
                slope = f2["sound_shortfall_slope_per_stage"]
                out.append(("INFO", "figure 2 shortfall in requests",
                            f"the same gap counted in whole requests per stage: median {sf['median']:+.2f}, "
                            f"mean {sf['mean']:+.2f}, p95 {sf['p95']:+.2f}, max {sf['max']:+.2f}, min {sf['min']:+.2f}"
                            + (f"; trend {slope:+.2e} requests per stage across the run" if slope is not None else "")
                            + ". Under one request is the floor in elapsed/interval -- the pacer issues request k at "
                              "k/rate and the sample is taken at the stage's end -- not a rate the generator missed"))
            eo = f2["epoch_offset"]
            obs = eo["observed_over_predicted"]
            if obs:
                out.append(("INFO", "figure 2 epoch/window offset",
                            f"observed shortfall over predicted, on the {obs['n']} sound stages where the prediction "
                            f"exceeds one request: median {obs['median']:.3f}, mean {obs['mean']:.3f} "
                            f"(1.0 would be the mechanism accounting for the whole shortfall). Predicted magnitude "
                            f"median {eo['predicted_requests']['median']:.2f} requests, max "
                            f"{eo['predicted_requests']['max']:.2f}. {eo['mechanism']}"))
            corrected = eo["ratio_corrected"]
            if corrected:
                out.append(("INFO", "figure 2 offset-corrected ratio",
                            f"adding the predicted offset back: achieved/configured median {corrected['median']:.3f}, "
                            f"mean {corrected['mean']:.3f}, min {corrected['min']:.3f}, max {corrected['max']:.3f}. "
                            "The RAW series above is the figure of record; this one is the model's residual and is "
                            "reported so the raw spread is not read as the generator missing its rate"))
        for band, b in f2["per_band"].items():
            if b["quotable"] or not b["ratio"]:
                continue
            out.append(("INFO", f"figure 2 {band}", f"{b['n']} stages, UNRELIABLE and excluded from the figure above "
                                                    f"-- {b['caveat']}. For the record only, achieved/configured median "
                                                    f"{b['ratio']['median']:.3f}"))
        cf = f2["composed_floor"]
        if cf["stages"]:
            fired = cf["fired_nothing"]
            out.append(("INFO", "figure 2 composed floor",
                        f"{cf['stages']} stage(s) trip it and are CARVED OUT of the figure above; "
                        + (f"{fired} of them reported achieved_rate 0 -- stages that cleared both documented floors "
                           "and fired nothing anyway, which is the finding this check exists to surface"
                           if fired else
                           "none of them reported achieved_rate 0 on this run, so here the floor is a risk the trace "
                           "did not realise -- it is a 'may', and these stages are excluded for that reason rather "
                           "than because they failed")
                        + f". {cf['caveat']}"))
        else:
            out.append(("INFO", "figure 2 composed floor", "no stage in this run trips the composed floor "
                                                           f"(1/rate + wakePeriod(previous rate)), so the sound set "
                                                           f"above needed no carve-out. {cf['caveat']}"))
        out.append(("INFO", "figure 2 floor A control", f"{f2['sub_interval_fired_nothing']} stage(s) below one request "
                                                        "interval (bands sub-interval and sub-both) reported achieved_rate "
                                                        f"0 -- fired nothing, as documented -- and "
                                                        f"{f2['sub_interval_fired_and_missed']} reported a non-zero rate "
                                                        "(fired and missed). Neither is counted as a rate the generator "
                                                        "failed to reach"))
        out.append(("INFO", "figure 2 floor B control", f"{f2['sub_wake_previous_rate_fits_better']} sub-wake stage(s) "
                                                        "reported an achieved rate closer to the PREVIOUS stage's "
                                                        "configured rate than to their own, against "
                                                        f"{f2['sub_wake_own_rate_fits_better']} closer to their own -- the "
                                                        "wake-period floor, visible in the data. The split is why every "
                                                        "sub-wake stage is marked unreliable rather than reinterpreted: "
                                                        "which rate actually ran is not recoverable per stage"))

    # ---- figure 3
    f3 = report["figures"]["rate_change_latency"]
    if not f3["available"]:
        out.append(("WARN", "figure 3 rate-change latency", f3["reason"]))
    else:
        out.append(("INFO", "figure 3 rate-change latency", f"method: {f3['method']}. resolution: {f3['resolution']}"))
        if not f3["clock_alignment_consistent"]:
            out.append(("WARN", "figure 3 clock alignment", "the sample rows' truncated ts and their "
                                                            "seconds_since_start do not intersect: the wall clock moved "
                                                            "relative to the recorder's elapsed time, so the alignment "
                                                            "interval is widened to the full second the truncation "
                                                            "allows -- an uncertainty of +/-0.5s, which is what the "
                                                            "figure's resolution above carries"))
        lat, upper = f3["latency_point_seconds"], f3["latency_upper_seconds"]
        if lat and f3["all_brackets_open_below"]:
            # Every bracket is open below: the series ruled out nothing
            # earlier than the change, so this is a BOUND and the point
            # estimates are just half of each upper bound. Quoting the
            # median point estimate as the latency would be inventing a
            # precision the scrape interval never had.
            out.append(("INFO", "figure 3 latency", f"{f3['steps_resolved']} of {f3['steps_total']} marker steps "
                                                    f"resolved, and EVERY bracket is open below -- so this figure is an "
                                                    f"UPPER BOUND, not a point estimate: each rate change had taken "
                                                    f"effect within {upper['median']:.3f}s (median), "
                                                    f"{upper['min']:.3f}s (best) to {upper['max']:.3f}s (worst), at a "
                                                    f"{f3['resolution_seconds']:.3f}s resolution. The series excludes "
                                                    f"nothing earlier, so the true latency may be anywhere from 0 up to "
                                                    f"those bounds; the generator's own documented propagation delay is "
                                                    f"at most one 100ms wake period, which is below this resolution"))
        elif lat:
            out.append(("INFO", "figure 3 latency", f"{f3['steps_resolved']} of {f3['steps_total']} marker steps "
                                                    f"resolved: point estimate median {lat['median']:.3f}s, "
                                                    f"min {lat['min']:.3f}s, max {lat['max']:.3f}s; upper bounds "
                                                    f"median {upper['median']:.3f}s, max {upper['max']:.3f}s "
                                                    f"(+/- one scrape interval, {f3['resolution_seconds']:.3f}s)"))
        else:
            out.append(("WARN", "figure 3 latency", f"no marker step resolved out of {f3['steps_total']}"))
        for s in f3["steps"]:
            if s.get("resolved"):
                out.append(("INFO", f"figure 3 step {s['marker']}",
                            f"{s['configured_from']:g} -> {s['configured_to']:g} req/s configured; measured levels "
                            f"{s['measured_pre_level']:.1f} -> {s['measured_post_level']:.1f} req/s; latency in "
                            f"[{s['latency_lower_seconds']:.3f}, {s['latency_upper_seconds']:.3f}]s"
                            + (" (open below: the first interval after the change had already crossed, so nothing "
                               "earlier is excluded)" if s.get("bracket_is_open_below") else "")
                            + f", point {s['latency_point_seconds']:.3f}s. Generator self-report beside it: achieved_rate "
                            f"{_req_s(s['artifact_achieved_rate_pre'])} -> {_req_s(s['artifact_achieved_rate_post'])} "
                            "(not the measurement)"))
            else:
                out.append(("WARN", f"figure 3 step {s['marker']}", f"unresolved: {s.get('reason', 'unknown')}"))
        out.append(("INFO", "figure 3 intervals", f"{f3['intervals_derivable']} of {f3['intervals_total']} sample "
                                                  "intervals were derivable (the rest span a changed pod set, an "
                                                  "unscrapable tick or a counter reset)"))
    return out


def main(argv):
    p = argparse.ArgumentParser(description="report CAP-9's three figures for a replay run")
    p.add_argument("run", nargs="+", help="run directory/directories")
    p.add_argument("--json", action="store_true", help="also write report.json into each run directory")
    args = p.parse_args(argv)

    worst = 0
    for run in args.run:
        report = analyse(run)
        print(f"== {report['run']}")
        for level, name, detail in rows(report):
            print(f"   [{level:<4}] {name}: {detail}")
            if level == "FAIL":
                worst = 1
        print()
        if args.json:
            path = os.path.join(run, "report.json")
            with open(path, "w") as f:
                json.dump(report, f, indent=2, sort_keys=True)
                f.write("\n")
            print(f"   wrote {path}\n")
    print("NOTE: this tool reports; it declares no pass threshold for CAP-9. A FAIL above is either an "
          "unreadable run or the served-load rule saying the request path did not carry the trace.")
    return worst


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
