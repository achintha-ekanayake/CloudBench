#!/usr/bin/env python3
"""Read the measured capacity curve a warm-up preset encodes off the
retained runs, and derive nothing that was not measured.

A preset's `cpu` ramp is a table of points on a time axis (internal/warmup,
presets/README.md). What a scale run measures is exactly what that knob
moves: the newcomer's served-rate-per-CPU as a fraction of the median of
the already-warm reference pods beside it, sampled every second from the
newcomer's own Ready instant. So the ramp is read off the run rather than
fitted -- capacity(t) IS that ratio.

Only the `cpu` ramp is derived. `requestTime` is deliberately absent: p95
latency at the calibration rate sits inside metricsmw's first histogram
bucket (Finding 1, AD-4), so no measured request-time curve exists and
inventing one is the thing CAP-8 forbids.

Which runs may be pooled is `runs/citable.txt`'s decision, not this
script's and not a glob's -- three retained runs are structurally
indistinguishable from the citable ones and are invalid for derivation for
reasons only the ledger knows.

Usage:
  derive-preset.py <runtime>              pool that runtime's citable runs
  derive-preset.py --curve <runtime>      also print the full pooled curve

Prints. Writes nothing.
"""
import glob
import json
import os
import statistics
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
LEDGER = os.path.join(HERE, "runs", "citable.txt")


def citable(runtime):
    runs = []
    with open(LEDGER) as fh:
        for raw in fh:
            line = raw.split("#", 1)[0].strip()
            if not line:
                continue
            rt, run_id = line.split()
            if rt == runtime:
                runs.append(os.path.join(HERE, "runs", run_id))
    if not runs:
        raise SystemExit(
            f"no citable runs for {runtime!r} in runs/citable.txt -- "
            "a preset may not be derived until the ledger lists one"
        )
    return runs


def one(run_dir):
    """One run -> (gap, [(seconds since the newcomer's Ready, capacity)])."""
    events = glob.glob(os.path.join(run_dir, "scaleout-events-*.jsonl"))
    samples = glob.glob(os.path.join(run_dir, "scaleout-samples-*.jsonl"))
    if not events or not samples:
        raise SystemExit(f"{run_dir}: missing events or samples")

    ready, seeded = {}, set()
    newcomer = gap = None
    found = []
    with open(events[0]) as fh:
        lines_ev = fh.readlines()
    for line in lines_ev:
        r = json.loads(line)
        if r["event"] == "ready":
            ready[r["pod"]] = r["seconds_since_start"]
        elif r["event"] == "warm-at-start":
            seeded.add(r["pod"])
        elif r["event"] == "warmed" and r.get("source") == "measured":
            # `source` is the discriminator, and it is not optional. With
            # the dial on, every dialled pod ALSO emits a `warmed` row with
            # source `declared` when its last ramp reaches capacity 1 --
            # the marker AD-24 requires be reported beside the measured
            # verdict, never instead of it. Taking the last `warmed` row
            # regardless of source read a REFERENCE pod's declared marker
            # (-147.94s, i.e. 20.98s after its own Ready) and reported it
            # as the newcomer's measured gap, so the first dial-on overlay
            # compared the configured curve against the dial's own
            # declaration and called it WITHIN-BOUND. That is the
            # circularity --mode dial-on exists to rule out (Finding 21).
            #
            # Collected rather than assigned: filtering on `source` was
            # necessary but not sufficient. This loop kept the LAST
            # measured row while check-run.py took the FIRST, and five
            # retained runs carry two of them -- on 20261027T191806Z the
            # two tools reported 5.40s and 540.39s for the same run. The
            # selection below is the rule check-run.py now applies too, so
            # the tools cannot disagree about which pod a run is about.
            found.append(r)
    # A seeded pod is a reference, not a newcomer, and a pod Ready before
    # t=0 has no observed warming transition, so its "gap" would be its age.
    candidates = [r for r in found
                  if r["pod"] not in seeded and ready.get(r["pod"], -1.0) >= 0.0]
    if len(candidates) > 1:
        raise SystemExit(f"{os.path.basename(run_dir)}: {len(candidates)} pods were measured warm inside the run -- no single gap can be attributed, so nothing may be derived from it")
    if not candidates:
        raise SystemExit(f"{os.path.basename(run_dir)}: no measured-warm pod that was Ready inside the run (a `declared` row is the dial's own claim, and a seeded or pre-window pod has no warming transition)")
    newcomer = candidates[0]["pod"]
    gap = candidates[0]["seconds_since_start"] - ready[newcomer]
    if gap <= 0:
        raise SystemExit(f"{os.path.basename(run_dir)}: Ready-to-warmed gap is {gap:.2f}s -- a non-positive gap is not a warm-up")

    # Grouped by tick, so the reference median is read at the same instant
    # as the newcomer's own reading rather than across ticks.
    ticks, clock = {}, {}
    with open(samples[0]) as fh:
        lines_sa = fh.readlines()
    for line in lines_sa:
        r = json.loads(line)
        if r["pod"] == newcomer:
            clock[r["ts"]] = r["seconds_since_start"] - ready[newcomer]
        if r["served_rate_per_cpu"] <= 0:
            continue
        ticks.setdefault(r["ts"], {})[r["pod"]] = r["served_rate_per_cpu"]

    curve = []
    for ts in sorted(ticks):
        at_tick = ticks[ts]
        refs = [v for p, v in at_tick.items() if p in seeded]
        if newcomer not in at_tick or len(refs) < 2 or ts not in clock:
            continue
        t = clock[ts]
        if t < 0:
            continue
        curve.append((t, min(at_tick[newcomer] / statistics.median(refs), 1.0)))
    return gap, curve


def dial_offset(run_dir):
    """Seconds the dial's ramp clock runs AHEAD of the pod's Ready instant.

    The two clocks in a dial-on run have different origins, and comparing
    the curves without saying so misaligns them. A ramp's `at` is time
    since the dial STARTED, which is inside the process's own startup --
    warmup.elapsed() is `now - d.start - startupDelay`, and readiness is
    never gated on warm-up (AD-24), so the pod is Ready some seconds
    AFTER its dial began. The measured curve's origin is Ready, because
    that is the first instant the pod is in the load balancer and has a
    rate to measure at all.

    In 20261028T124100Z-go-scale-r1 the newcomer's dial started 5.35s
    before it was Ready, so a ramp point at `26s` is 20.65s after Ready
    and the dial's own declared marker landed at Ready+21.11s, not
    Ready+26s. Returns 0 for a dial-off run, which has no such row
    (Finding 22).
    """
    events = glob.glob(os.path.join(run_dir, "scaleout-events-*.jsonl"))
    if not events:
        raise SystemExit(f"{run_dir}: missing events")
    ready, started, newcomer = {}, {}, None
    with open(events[0]) as fh:
        lines_ev = fh.readlines()
    for line in lines_ev:
        r = json.loads(line)
        if r["event"] == "ready":
            ready[r["pod"]] = r["seconds_since_start"]
        elif r["event"] == "dial-started":
            started[r["pod"]] = r["seconds_since_start"]
        elif r["event"] == "warmed" and r.get("source") == "measured":
            newcomer = r["pod"]
    if newcomer is None or newcomer not in started or newcomer not in ready:
        return 0.0
    return ready[newcomer] - started[newcomer]


def pool(runs):
    """Median capacity across runs, binned on whole seconds since Ready."""
    bins, gaps = {}, []
    for run_dir in runs:
        gap, curve = one(run_dir)
        gaps.append(gap)
        for t, cap in curve:
            bins.setdefault(round(t), []).append(cap)
    pooled = sorted((t, statistics.median(v), len(v)) for t, v in bins.items())
    # Raised rather than returned empty: an empty curve made ramp() raise
    # IndexError, and made overlay.py emit a verdict whose every measured
    # point was null -- which reads as agreement.
    if not pooled:
        raise SystemExit("no derivable curve: no tick carried both the newcomer and two seeded reference pods")
    return gaps, pooled


def at(pooled, mark):
    """Pooled capacity nearest `mark`, within a second where one exists."""
    near = [cap for t, cap, _ in pooled if abs(t - mark) <= 1]
    if near:
        return statistics.median(near)
    return min(pooled, key=lambda r: abs(r[0] - mark))[1]


def ramp(pooled, gap, points=None):
    """Reduce the pooled curve to a table the chart will accept.

    The render refuses a non-monotonic table, a last point other than
    exactly 1, and a table whose every point is 1 (presets/README.md), so
    the curve is sampled at `points` instants up to the mean gap, forced
    non-decreasing, and terminated at capacity 1.0 at the gap.

    Two consequences worth naming rather than hiding. The point count is
    chosen from the curve's own shape: a runtime already near warm
    capacity at its first measurable instant has no shape to sample and
    gets three points, while a real ramp gets nine, because Java's is an
    S-curve (flat to ~0.37 for 230s, then steep) that four segments
    misrepresent badly. And the measured curve is NOT monotonic -- Java
    dips from 0.27 at t=90s to 0.24 at t=110s, GC and JIT against a
    rising trend -- while the schema requires non-decreasing capacity, so
    what a table encodes is the monotonic envelope of the measurement, not
    the measurement tick for tick. The raw series is retained either way.
    """
    if not pooled:
        return []
    if points is None:
        points = 3 if pooled[0][1] >= 0.9 else 9
    table = []
    for i in range(points - 1):
        mark = round(gap * i / (points - 1))
        cap = min(round(at(pooled, mark), 2), 0.99)
        if table and mark <= table[-1][0]:
            continue
        if table and cap < table[-1][1]:
            cap = table[-1][1]
        table.append((mark, cap))
    return [p for p in table if p[0] < round(gap)] + [(round(gap), 1.0)]


def tolerance(gap, window, gaps=()):
    """max(20% of the measured gap, half the window, half the observed range).

    Human decision 2026-10-28, amended the same day. The first two terms
    were the original rule: a relative term, and a floor that keeps it
    from claiming precision this instrument does not have below about
    half a window.

    The third term was added because the rule was set against a
    three-repeat spread and node's spread turned out to be 5.7x wider at
    five repeats (9.8% -> 55.9% of the mean, Finding 18), leaving the
    tolerance TIGHTER than the measurement's own reproducibility -- a
    tolerance a measurement cannot itself hit is not a tolerance. Half
    the observed range is the weakest honest form of that: it is the
    spread the runs actually showed, not a distribution fitted to five
    points.

    It is a floor on all four runtimes and binds only on node. The
    literature says to expect this and to report the spread rather than a
    mean: Barrett et al., "Virtual Machine Warmup Blows Hot and Cold"
    (OOPSLA 2017), measuring V8 among other VMs, found none of them warms
    up consistently and only 43.3-56.5% of (VM, benchmark) pairs warm up
    the way the two-phase model assumes. Their method used 30 fresh
    process executions per configuration; five bounds a spread, it does
    not characterise one.
    """
    terms = [0.2 * gap, window / 2]
    if len(gaps) > 1:
        terms.append((max(gaps) - min(gaps)) / 2)
    return max(terms)


def window(runtime):
    path = os.path.join(HERE, "thresholds", f"{runtime}.yaml")
    with open(path) as fh:
        for raw in fh:
            line = raw.split("#", 1)[0].strip()
            if line.startswith("window:"):
                value = line.split(":", 1)[1].strip().strip("'\"")
                return float(value.rstrip("s"))
    raise SystemExit(f"{path}: no window")


def main(argv):
    show_curve = "--curve" in argv
    argv = [a for a in argv if a != "--curve"]
    if len(argv) != 1:
        raise SystemExit(__doc__)
    runtime = argv[0]

    runs = citable(runtime)
    gaps, pooled = pool(runs)
    mean_gap = statistics.mean(gaps)
    win = window(runtime)
    tol = tolerance(mean_gap, win, gaps)

    print(f"runtime:   {runtime}")
    print(f"runs:      {len(gaps)}  ({', '.join(os.path.basename(r).split('-')[0] for r in runs)})")
    print(f"gaps:      {', '.join(f'{g:.2f}s' for g in gaps)}")
    print(f"mean gap:  {mean_gap:.2f}s   range {max(gaps) - min(gaps):.2f}s "
          f"({100 * (max(gaps) - min(gaps)) / mean_gap:.1f}% of mean)")
    print(f"window:    {win:.0f}s   mean gap / window = {mean_gap / win:.2f}")
    half_range = (max(gaps) - min(gaps)) / 2
    which = "20% of the gap"
    if win / 2 >= max(0.2 * mean_gap, half_range):
        which = "half the window"
    elif half_range >= max(0.2 * mean_gap, win / 2):
        which = "half the observed range"
    notes = []
    if mean_gap < win:
        notes.append("gap is below its own window -- read it as a bound, not a figure")
    print(f"tolerance: +/-{tol:.0f}s   = max(20% of gap {0.2 * mean_gap:.0f}s, "
          f"half the window {win / 2:.0f}s, half the observed range {half_range:.0f}s) "
          f"-> {which}{'  [' + '; '.join(notes) + ']' if notes else ''}")
    print()
    first = pooled[0]
    print(f"first derivable reading: t={first[0]}s  capacity {first[1]:.2f}")
    if first[1] >= 0.95:
        print("  ^ the newcomer is already at warm capacity when it first becomes")
        print("    measurable: there is no measured ramp here to encode.")
    if show_curve:
        print()
        for t, cap, n in pooled:
            if t % 5 == 0 or t <= 5:
                print(f"  t={t:6}s  capacity {cap:5.2f}  (n={n})")
    print()
    table = ramp(pooled, mean_gap)
    print(f"ramp table (cpu.rampByTime, {len(table)} points):")
    for a, cap in table:
        print(f"  - {{at: {a}s, capacity: {cap}}}")


if __name__ == "__main__":
    main(sys.argv[1:])
