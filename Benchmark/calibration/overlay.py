#!/usr/bin/env python3
"""Overlay a preset's CONFIGURED warm-up curve on the MEASURED one, point
by point, and emit the machine-readable artifact Story 8.12 renders.

AD-24 is the reason this file exists: the dial's `warm` is a DECLARED
marker and measurement is the sole authority, so the dial's claim has to
be reported beside the measured verdict rather than instead of it. This
is that report.

Two modes, and the difference between them is the whole point:

  --mode derived    (default) compares a preset against the very runs it
                    was derived from. Deviations are near zero BY
                    CONSTRUCTION, so this is a consistency check -- it
                    catches a preset that drifted from its provenance,
                    and it is not evidence that the dial works.

  --mode dial-on    compares a preset against fresh runs recorded with
                    that preset APPLIED. Nothing is circular here: the
                    configured curve is an input to the run, so agreement
                    is a real result and disagreement is a real failure.

Usage:
  overlay.py <runtime> [--mode derived|dial-on] [--runs DIR ...]
             [--label TEXT] [-o PATH]
"""
import argparse
import json
import os
import statistics
import sys

import yaml

import importlib.util

HERE = os.path.dirname(os.path.abspath(__file__))
_spec = importlib.util.spec_from_file_location("dp", os.path.join(HERE, "derive-preset.py"))
dp = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(dp)

PRESETS = os.path.join(HERE, "..", "deploy", "helm", "cloudbench-benchmark", "presets")

# Which preset speaks for which runtime. go and python share one: at this
# instrument's resolution they are one class, and `go-like` is its file
# (human decision 2026-10-28).
PRESET_FOR = {"go": "go-like", "python": "go-like", "node": "node-like", "java": "jvm-like"}


def seconds(at):
    """`at` is a Go duration string in the schema; only seconds occur here."""
    return float(str(at).rstrip("s"))


def configured(runtime, preset=None):
    """The ramp a run was recorded under.

    `preset` overrides the runtime's own default, which is what a
    CROSS-RUNTIME dial-on run needs: applying `jvm-like` to the Go service
    is the configuration the dial exists for -- a fast runtime made to
    behave like a slow one -- and it is the only way to put a curve large
    enough to measure against a host whose own warm-up is a bound
    (Finding 25). Comparing such a run against `go-like` would overlay the
    wrong curve entirely.
    """
    path = os.path.join(PRESETS, (preset or PRESET_FOR[runtime]) + ".yaml")
    with open(path) as f:
        doc = yaml.safe_load(f)
    ramp = doc["catalog"]["warmup"]["cpu"]["rampByTime"]
    return os.path.relpath(path, os.path.join(HERE, "..", "..")), [
        (seconds(p["at"]), float(p["capacity"])) for p in ramp
    ]


def main(argv):
    ap = argparse.ArgumentParser()
    ap.add_argument("runtime", choices=sorted(PRESET_FOR))
    ap.add_argument("--mode", choices=("derived", "dial-on"), default="derived")
    ap.add_argument("--runs", nargs="*", default=None,
                    help="run directories; defaults to the runtime's citable runs")
    ap.add_argument("--label", default=None)
    ap.add_argument("--preset", default=None,
                    help="preset name to compare against, for a cross-runtime dial-on run "
                         "(e.g. --preset jvm-like with runtime go); defaults to the runtime's own")
    ap.add_argument("-o", "--out", default=None)
    args = ap.parse_args(argv)

    runs = args.runs if args.runs else dp.citable(args.runtime)
    if args.mode == "dial-on" and not args.runs:
        raise SystemExit("--mode dial-on needs --runs: the citable runs were recorded with the dial OFF")

    preset_path, ramp = configured(args.runtime, args.preset)
    gaps, pooled = dp.pool(runs)
    mean_gap = statistics.mean(gaps)
    win = dp.window(args.runtime)
    tol = dp.tolerance(mean_gap, win, gaps)

    # The two curves do not share a clock origin. A ramp's `at` counts from
    # the dial's start, which is inside the pod's own startup; the measured
    # curve counts from Ready, the first instant the pod is in the load
    # balancer and has a rate at all. Aligning them is not cosmetic: in the
    # first dial-on run the offset was 5.35s against a 26s ramp, so a fifth
    # of the declared curve had already elapsed before the measurement could
    # begin (Finding 22). Dial-off runs have no dial-started row and get 0.
    offset = max((dp.dial_offset(r) for r in runs), default=0.0) if args.mode == "dial-on" else 0.0

    points = []
    for at, cap in ramp:
        since_ready = at - offset
        meas = dp.at(pooled, since_ready) if pooled else None
        points.append({
            "at_seconds": at,
            "at_seconds_since_ready": round(since_ready, 2),
            "configured_capacity": cap,
            "measured_capacity": round(meas, 3) if meas is not None else None,
            "deviation": round(meas - cap, 3) if meas is not None else None,
        })

    declared_warm = ramp[-1][0] - offset
    delta = mean_gap - declared_warm
    is_bound = mean_gap < win

    # How the declared figure is compared depends on what it IS, and
    # getting this wrong produces a confident false failure.
    #
    # Where the measured gap exceeds its own window the figure is a
    # quantity, and the test is equality within tolerance: the dial
    # should reproduce the delay, not merely stay under it.
    #
    # Where the measured gap is BELOW the window it is an upper bound --
    # the instrument cannot separate the pod warming from its own
    # estimator settling -- and so is the preset's figure derived from
    # one. Two bounds cannot be differenced. The honest test is
    # containment: the measurement must not EXCEED what the preset
    # declares, by more than tolerance. Python against `go-like` is the
    # live case: measured 7.5s against a declared 26s fails an equality
    # test at Python's +/-15s and is perfectly consistent as a bound,
    # since 7.5s <= 26s. Reporting that as a failure would assert a
    # difference this instrument cannot resolve.
    comparison = "containment" if is_bound else "equality"
    if comparison == "equality":
        verdict = "within-tolerance" if abs(delta) <= tol else "outside-tolerance"
    elif delta <= tol:
        verdict = "within-bound"
    else:
        verdict = "exceeds-bound"
    worst = max((abs(p["deviation"]) for p in points if p["deviation"] is not None), default=None)

    artifact = {
        "artifact": "warmup-overlay",
        "version": 1,
        "runtime": args.runtime,
        "preset": preset_path.replace(os.sep, "/"),
        "cross_runtime": bool(args.preset) and args.preset != PRESET_FOR[args.runtime],
        "mode": args.mode,
        "label": args.label,
        "circular": args.mode == "derived",
        "note": (
            "Derived mode compares a preset against the runs it came from, so near-zero "
            "deviation is a consistency check and NOT evidence the dial works."
            if args.mode == "derived" else
            "Dial-on mode compares the configured curve against fresh runs recorded with it "
            "applied, so agreement here is a real result."
        ),
        "runs": [os.path.basename(r.rstrip("/")) for r in runs],
        "repeats": len(gaps),
        "conditions": {
            "offered_rate_rps": 200,
            "cpu_limit": "250m",
            "scale": "2 -> 3",
            "authority": "median-warm-pod",
            "window_seconds": win,
            "sustained_seconds": 30,
        },
        "measured": {
            "gaps_seconds": [round(g, 2) for g in gaps],
            "mean_gap_seconds": round(mean_gap, 2),
            "range_seconds": round(max(gaps) - min(gaps), 2),
            "range_pct_of_mean": round(100 * (max(gaps) - min(gaps)) / mean_gap, 1),
            "is_bound_not_figure": mean_gap < win,
        },
        "tolerance": {
            "rule": "max(20% of mean gap, half the window, half the observed range)",
            "seconds": round(tol, 1),
            "terms_seconds": {
                "relative": round(0.2 * mean_gap, 1),
                "window_floor": round(win / 2, 1),
                "observed_range_floor": round((max(gaps) - min(gaps)) / 2, 1),
            },
        },
        "declared_warm_seconds": round(declared_warm, 2),
        "declared_warm_seconds_on_ramp_clock": ramp[-1][0],
        "dial_clock_offset_seconds": round(offset, 2),
        "deviation_seconds": round(delta, 2),
        "comparison": comparison,
        "verdict": verdict,
        "worst_point_deviation": round(worst, 3) if worst is not None else None,
        "points": points,
        "caveats": [
            "The table is the monotonic envelope of the measurement: the measured curve is not "
            "monotonic and the schema requires non-decreasing capacity.",
            "Only the cpu knob is encoded. p95 latency at this rate is inside metricsmw's first "
            "histogram bucket, so no request-time curve was measured (AD-4).",
            "Measured on catalog and applied to the three dialled services on the stated "
            "assumption that warm-up at a fixed CPU limit is a property of the runtime, not the route.",
            "A preset calibrated at 250m describes only 250m.",
        ],
    }
    if comparison == "containment" and delta < -tol:
        artifact["caveats"].insert(0, (
            "This runtime measures %.1fs FASTER than the preset declares (%.0fs). Consistent as a "
            "bound, but a researcher dialling this runtime with this preset gets a warm-up slower "
            "than the real one -- the cost of one preset serving the whole fast class."
            % (-delta, declared_warm)
        ))
    if mean_gap < win:
        artifact["caveats"].insert(0, (
            "The mean gap is below this runtime's own measurement window, so it is a BOUND rather "
            "than a figure: below roughly half a window the instrument measures its own estimator "
            "settling rather than the pod warming."
        ))
    if len(gaps) < 10:
        artifact["caveats"].append(
            "%d repeats bound the spread but do not characterise it. Barrett et al., 'Virtual "
            "Machine Warmup Blows Hot and Cold' (OOPSLA 2017), used 30 fresh process executions "
            "per configuration and found no VM warms up consistently." % len(gaps)
        )

    out = args.out or os.path.join(HERE, "overlays", f"{args.runtime}-{args.mode}.json")
    os.makedirs(os.path.dirname(out), exist_ok=True)
    with open(out, "w") as f:
        json.dump(artifact, f, indent=2)
        f.write("\n")

    print(f"{args.runtime:7} {args.mode:8} preset {os.path.basename(preset_path)}")
    print(f"  declared warm {declared_warm:.0f}s vs measured {mean_gap:.2f}s "
          f"-> {delta:+.2f}s against +/-{tol:.0f}s ({comparison}): {verdict.upper()}")
    print(f"  worst point deviation {worst:+.3f}" if worst is not None else "  no measured points")
    print(f"  -> {os.path.relpath(out, HERE)}")
    return 0 if verdict in ("within-tolerance", "within-bound") else 1


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
