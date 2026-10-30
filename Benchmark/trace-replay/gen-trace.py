#!/usr/bin/env python3
"""gen-trace.py -- emit one synthetic replay trace, Story 10 (CAP-9).

CAP-9 asks whether `cmd/profile-runner` and `set_rate` can replay a trace
of thousands of short stages in real time. This script writes that trace:
a load-profile YAML `cmd/profile-runner` accepts unchanged, plus a
manifest recording, per stage, its index, configured rate, configured
duration and which of the three floors it sits below.

WHY THE TRACE IS MIXED, AND WHY SOME STAGES ARE DELIBERATELY BELOW A
FLOOR. `cmd/profile-runner`'s `warnShortStages` documents three floors the
generator imposes on how briefly a rate can be held:

  Floor A, the per-request interval. Every `set_rate` restarts the pacer's
  epoch and issued count, so the first request of a stage is not due until
  a full `1/rate` has elapsed. A stage shorter than that fires ZERO
  requests. It is a function of the stage's own rate, so it has no single
  duration.

  Floor B, the wake period. The pacing loop polls for a rate change at
  most every 100ms (`workloadgen`'s `maxWakePeriod`), so a stage shorter
  than that may end before the generator ever notices its rate -- the
  stage runs at the PREVIOUS stage's rate and the results artifact still
  records it as if it ran at its own.

  Floor C, the two composed -- measured by this story's own run. The
  pacer's epoch restarts on the pacing loop's NEXT wake-up, not when
  `set_rate` lands, and until then its ticker is still running at the
  previous rate's wake period. So the first request is not due until
  `1/rate + wakePeriod(previous rate)`, and a stage that clears BOTH
  floors above can still fire zero requests. It is a "may", not a "will",
  and it is not a band: it depends on the predecessor, so it cuts across
  the bands. `floors` flags it only where neither documented floor already
  applies, matching `warnShortStages`' own suppression.

A uniform grid of stages at or above both documented floors would test
throughput only and leave the floors invisible in the data. So the trace
spans the plausible range and puts a minority of stages below each floor
on purpose,
as controls: they are what proves `analyse-run.py`'s reporting rules
actually fire, rather than being asserted in prose. Every stage carries
its floor status in the manifest, so no figure from an unreliable stage is
ever quoted as sound.

WHY THERE ARE MARKER STEPS. Rate-change latency is measured from
`cmd/scaleout-recorder`'s per-pod `request_count` differences (never from
`achieved_rate` -- see README.md), so its resolution is the recorder's
scrape interval. A stage shorter than that interval cannot have its own
rate change timed by any signal this check is allowed to use. The trace
therefore carries a small number of MARKER STEPS: pairs of stages that
hold a low rate and then a high one, each for several scrape intervals,
bracketing a large rate change. Those are where rate-change latency is
measurable; the short stages are where stage timing and the achieved-rate
series are measured. Both halves are in one trace because the figures have
to describe the same run.

DETERMINISM. The sequence comes from a small LCG implemented here, not
from `random`, so the same `--seed` emits byte-identical files on any
Python build. `test_trace_replay.py` pins that.

Usage:
  gen-trace.py [--out-dir DIR] [--seed N] [--stages N] [--markers N]
               [--marker-hold-ms N] [--marker-low N] [--marker-high N]

Writes <out-dir>/trace.yaml and <out-dir>/manifest.json.
"""
import argparse
import json
import os
import sys

# WAKE_PERIOD_SECONDS mirrors `cmd/profile-runner`'s own
# `generatorWakePeriod` (and through it `workloadgen`'s `maxWakePeriod`),
# duplicated by value for the same reason that constant is: this is an
# external analysis tool and never imports the generator. If the
# generator's own constant changes, this goes stale in the safe direction
# -- it labels stages, it never gates a run.
WAKE_PERIOD_SECONDS = 0.1
# The other end of the same clamp (`workloadgen`'s minWakePeriod), needed to
# reproduce `wakePeriod` for the composed floor below.
WAKE_MIN_SECONDS = 0.001


def wake_period(rate):
    """`workloadgen.wakePeriod`: the per-request interval clamped into
    [1ms, 100ms]. The pacer's ticker runs at this period."""
    return min(WAKE_PERIOD_SECONDS, max(WAKE_MIN_SECONDS, 1.0 / rate))

# The four bands. `above-both` is the bulk of the trace and the only band
# any headline figure may be quoted from; the other three are controls,
# each isolating one floor (or both) so the reporting rules are exercised
# by data rather than by assertion.
BAND_ABOVE_BOTH = "above-both"
BAND_SUB_WAKE = "sub-wake"
BAND_SUB_INTERVAL = "sub-interval"
BAND_SUB_BOTH = "sub-both"
BAND_MARKER = "marker-step"

# Band weights for the short-stage stretches, as integer parts out of
# their own sum -- integers, so the draw is exact and the mix does not
# move with floating-point rounding on a different build.
BAND_WEIGHTS = (
    (BAND_ABOVE_BOTH, 70),
    (BAND_SUB_WAKE, 12),
    (BAND_SUB_INTERVAL, 12),
    (BAND_SUB_BOTH, 6),
)


class LCG:
    """The numerical-recipes 32-bit LCG. Small, exactly reproducible, and
    not `random`: `random`'s stream is stable in practice but is not a
    documented wire format, and these files are compared byte for byte."""

    def __init__(self, seed):
        self.state = seed & 0xFFFFFFFF

    def next_u32(self):
        self.state = (1664525 * self.state + 1013904223) & 0xFFFFFFFF
        return self.state

    def unit(self):
        return self.next_u32() / 4294967296.0

    def between(self, lo, hi):
        """Inclusive integer draw."""
        if hi < lo:
            raise ValueError(f"empty range [{lo}, {hi}]")
        return lo + int(self.unit() * (hi - lo + 1))

    def weighted(self, pairs):
        total = sum(w for _, w in pairs)
        pick = self.between(1, total)
        acc = 0
        for name, weight in pairs:
            acc += weight
            if pick <= acc:
                return name
        return pairs[-1][0]


def floors(rate, duration_seconds, previous_rate=None):
    """The three floor tests, computed exactly the way `warnShortStages`
    computes them: the per-request interval is `1/rate`, the wake period is
    a constant, and the composed floor is the interval plus the PREVIOUS
    rate's wake period. Returned together so the manifest and the analysis
    cannot disagree about which stages are controls.

    The composed floor was measured by this story's own run and is the
    reason `warnShortStages` grew a third warning: the pacer's epoch
    restarts on the pacing loop's next wake-up, not when `SetRate` lands,
    and until then the ticker is still running at the previous rate's wake
    period. So the first request of a stage is not due until
    `1/rate + wakePeriod(previous rate)`, and a stage that clears `1/rate`
    by less than that can still fire zero requests. Unlike the other two it
    is a "may", not a "will": whether anything fires depends on where the
    wake-up lands, which is why such a stage is reported as unreliable
    rather than as firing nothing. The per-run counts live in the run's own
    report, not in this docstring where they would go stale.

    `below_composed_floor` is set ONLY when neither documented floor
    applies, which is exactly when `warnShortStages` emits its third
    warning. The two definitions have to be the same predicate or
    `analyse-run.py`'s floor cross-check compares two different questions
    and can never agree: the runner suppresses the third warning for a
    stage already covered by floor 1 or floor 2, so the flag does too. It
    follows that a composed-floor stage is always in the `above-both` or
    `marker-step` band -- the other three bands are below a documented
    floor by construction.

    `previous_rate` is None for the first stage of a trace, where the rate
    in effect beforehand is not knowable (`Generator.Start()` does not reset
    the interval), so the worst case is assumed -- the same thing
    `warnShortStages` does, worded the same way."""
    interval = 1.0 / rate
    prev_wake = WAKE_PERIOD_SECONDS if previous_rate is None else wake_period(previous_rate)
    below_interval = duration_seconds < interval
    below_wake = duration_seconds < WAKE_PERIOD_SECONDS
    return {
        "request_interval_seconds": interval,
        "below_request_interval": below_interval,
        "below_wake_period": below_wake,
        "previous_wake_period_seconds": prev_wake,
        "previous_rate_known": previous_rate is not None,
        # Only where it adds something, matching warnShortStages' own
        # suppression: floor 1 already says the stage fires nothing and
        # floor 2 already says its rate may never take effect, so the
        # composition is reported for the stages NEITHER covers -- the ones
        # it exists to catch.
        "below_composed_floor": (not below_interval
                                 and not below_wake
                                 and duration_seconds < interval + prev_wake),
    }


def draw_stage(rng, band):
    """One short stage of the given band, as (rate, duration_ms).

    Durations are whole milliseconds so the YAML is exact and
    `time.ParseDuration` round-trips it without a float in the middle.
    Rates are whole numbers above 1 req/s and one decimal below it, for
    the same reason."""
    if band == BAND_ABOVE_BOTH:
        # 120ms is above the wake period with margin; at rate >= 10 the
        # per-request interval is at most 100ms, so this band is above
        # BOTH floors by construction, whatever the draw.
        duration_ms = rng.between(120, 700)
        rate = float(rng.between(10, 150))
    elif band == BAND_SUB_WAKE:
        # Below the wake period, above the per-request interval: at rate
        # >= 120 the interval is <= 8.3ms, under the 10ms floor of this
        # duration range. Isolates floor B.
        duration_ms = rng.between(10, 90)
        rate = float(rng.between(120, 150))
    elif band == BAND_SUB_INTERVAL:
        # Below the per-request interval, above the wake period. The
        # duration ceiling is derived from the drawn rate rather than
        # fixed, so the band is sub-interval for every draw instead of
        # most of them. Isolates floor A.
        rate = rng.between(5, 20) / 10.0  # 0.5 .. 2.0 req/s
        interval_ms = int(1000.0 / rate)
        duration_ms = rng.between(110, max(111, interval_ms - 10))
    elif band == BAND_SUB_BOTH:
        duration_ms = rng.between(20, 90)
        rate = float(rng.between(1, 5))
    else:
        raise ValueError(f"unknown band {band!r}")
    return rate, duration_ms


def build(seed, stage_count, markers, marker_hold_ms, marker_low, marker_high):
    """The whole trace as a list of stage dicts, in execution order.

    Marker steps are spread evenly through the trace rather than bunched
    at one end, so a rate-change latency measured early and one measured
    late are both available -- a figure that degrades as the run goes on
    is exactly the kind of shortfall CAP-9 asks to be made visible."""
    # 3 * markers: each marker pair costs two stages and wants at least one
    # short stage of its own chunk ahead of it. This also makes
    # `stage_count - 2 * markers` non-negative, so no second guard is
    # needed below -- the earlier one was unreachable behind this.
    if markers > 0 and stage_count < 3 * markers:
        raise ValueError("--stages is too small for this many --markers")
    rng = LCG(seed)
    short_total = stage_count - 2 * markers
    # Per-chunk counts that sum to short_total exactly, remainder first,
    # so --stages is honoured to the stage rather than approximately.
    chunks = max(markers, 1)
    base, extra = divmod(short_total, chunks)

    stages = []
    for chunk in range(chunks):
        n = base + (1 if chunk < extra else 0)
        for _ in range(n):
            band = rng.weighted(BAND_WEIGHTS)
            rate, duration_ms = draw_stage(rng, band)
            stages.append({"band": band, "rate": rate, "duration_ms": duration_ms})
        if chunk < markers:
            # Alternate the step's direction so the figure is not only
            # ever measured on a rate increase.
            low, high = marker_low, marker_high
            first, second = (low, high) if chunk % 2 == 0 else (high, low)
            stages.append({"band": BAND_MARKER, "rate": float(first),
                           "duration_ms": marker_hold_ms, "marker": chunk + 1,
                           "marker_role": "pre"})
            stages.append({"band": BAND_MARKER, "rate": float(second),
                           "duration_ms": marker_hold_ms, "marker": chunk + 1,
                           "marker_role": "post"})
    return stages


def manifest_for(stages, seed, args):
    """The manifest: one row per stage with its floor status and its
    position in the CONFIGURED schedule, plus the run-level provenance a
    later story has to be able to cite."""
    rows = []
    elapsed = 0.0
    band_counts = {}
    marker_steps = {}
    configured_requests = 0.0
    previous_rate = None
    composed = 0
    for i, s in enumerate(stages, start=1):
        duration = s["duration_ms"] / 1000.0
        f = floors(s["rate"], duration, previous_rate)
        previous_rate = s["rate"]
        if f["below_composed_floor"]:
            composed += 1
        row = {
            "index": i,
            "band": s["band"],
            "configured_rate": s["rate"],
            "configured_duration_seconds": duration,
            "scheduled_start_seconds": elapsed,
            "scheduled_end_seconds": elapsed + duration,
        }
        row.update(f)
        # What the schedule asks for, counted only where the generator can
        # deliver it: a sub-interval stage is DUE zero requests, so adding
        # rate*duration for it would make the served-load rule compare the
        # run against a demand the pacer never had.
        row["expected_requests"] = 0.0 if f["below_request_interval"] else s["rate"] * duration
        configured_requests += row["expected_requests"]
        if "marker" in s:
            row["marker"] = s["marker"]
            row["marker_role"] = s["marker_role"]
            marker_steps.setdefault(s["marker"], {})[s["marker_role"]] = i
        rows.append(row)
        band_counts[s["band"]] = band_counts.get(s["band"], 0) + 1
        elapsed += duration

    steps = []
    for marker in sorted(marker_steps):
        pair = marker_steps[marker]
        if "pre" in pair and "post" in pair:
            steps.append({
                "marker": marker,
                "pre_index": pair["pre"],
                "post_index": pair["post"],
                "from_rate": rows[pair["pre"] - 1]["configured_rate"],
                "to_rate": rows[pair["post"] - 1]["configured_rate"],
                "hold_seconds": rows[pair["post"] - 1]["configured_duration_seconds"],
            })

    return {
        "tool": "gen-trace.py",
        "story": "spec-autoscaler-readiness Story 10 / sprint 8.10 (CAP-9)",
        "seed": seed,
        "profile_file": "trace.yaml",
        "wake_period_floor_seconds": WAKE_PERIOD_SECONDS,
        "min_wake_period_seconds": WAKE_MIN_SECONDS,
        # Not a band: the composed floor is a property of a stage AND its
        # predecessor, so it cuts across the bands rather than being one.
        # The trace does not aim at it -- these fall out of the draw, which
        # is why the count is reported rather than set. They are always in
        # an otherwise-sound band (see `floors`), so this is exactly the
        # number of stages `analyse-run.py` carves out of its headline.
        "below_composed_floor_count": composed,
        "stage_count": len(rows),
        "configured_total_seconds": elapsed,
        "configured_total_requests": configured_requests,
        "band_counts": band_counts,
        "marker_steps": steps,
        "parameters": {
            "stages": args.stages,
            "markers": args.markers,
            "marker_hold_ms": args.marker_hold_ms,
            "marker_low": args.marker_low,
            "marker_high": args.marker_high,
        },
        "stages": rows,
    }


def render_profile(manifest):
    """The profile YAML, written by hand rather than through pyyaml: the
    file is one flat list of two-key mappings, this keeps the tool
    dependency-free (so `make verify` never skips it for a missing
    package), and it lets the header carry the warning an operator needs
    before replaying it."""
    m = manifest
    below_interval = sum(1 for r in m["stages"] if r["below_request_interval"])
    below_wake = sum(1 for r in m["stages"] if r["below_wake_period"])
    out = [
        "# trace.yaml -- generated by gen-trace.py, DO NOT EDIT BY HAND.",
        "#",
        f"# seed {m['seed']}, {m['stage_count']} stages, "
        f"{m['configured_total_seconds']:.3f}s configured.",
        "# Band counts: " + ", ".join(f"{k}={v}" for k, v in sorted(m["band_counts"].items())) + ".",
        "#",
        f"# Stages below a floor: {below_interval} sub-interval, {below_wake} sub-wake, "
        f"{m.get('below_composed_floor_count', 0)} composed.",
        "#",
        "# Some stages sit below one or more of the generator's three floors ON",
        "# PURPOSE, as controls -- cmd/profile-runner will warn about each of",
        "# them, one line per stage per floor it reports, and those warnings are",
        "# expected output rather than a problem with the trace. The composed",
        "# floor (1/rate + the PREVIOUS stage's wake period) is warned about only",
        "# where neither documented floor already covers the stage, so the three",
        "# counts above do not overlap. manifest.json records which stages they",
        "# are; nothing may quote a figure from one without saying so. See",
        "# README.md.",
        "stages:",
    ]
    for row in m["stages"]:
        rate = row["configured_rate"]
        rate_text = f"{rate:g}"
        ms = int(round(row["configured_duration_seconds"] * 1000))
        flags = []
        if row["below_request_interval"]:
            flags.append("sub-interval")
        if row["below_wake_period"]:
            flags.append("sub-wake")
        # The third floor the runner now warns about. Labelled here too, so
        # a generated trace describes its own expected warnings rather than
        # only two thirds of them.
        if row.get("below_composed_floor"):
            flags.append("composed")
        note = f"  # {row['index']}: {row['band']}" + (" [" + ",".join(flags) + "]" if flags else "")
        out.append(f'  - {{rate: {rate_text}, duration: "{ms}ms"}}{note}')
    return "\n".join(out) + "\n"


def main(argv):
    p = argparse.ArgumentParser(description="emit a synthetic replay trace (CAP-9)")
    p.add_argument("--out-dir", default=".", help="directory to write trace.yaml and manifest.json into")
    p.add_argument("--seed", type=int, default=20261030, help="LCG seed; the same seed emits byte-identical files")
    p.add_argument("--stages", type=int, default=2000, help="total stage count, markers included")
    p.add_argument("--markers", type=int, default=12, help="how many marker step PAIRS to interleave")
    p.add_argument("--marker-hold-ms", type=int, default=4000,
                   help="how long each half of a marker step is held, in ms; must be several scrape intervals for the latency figure to resolve")
    p.add_argument("--marker-low", type=float, default=20.0, help="the marker step's low rate, req/s")
    p.add_argument("--marker-high", type=float, default=120.0, help="the marker step's high rate, req/s")
    args = p.parse_args(argv)

    if args.stages <= 0:
        p.error("--stages must be positive")
    if args.markers < 0:
        p.error("--markers cannot be negative")
    if args.marker_low <= 0 or args.marker_high <= 0:
        p.error("marker rates must be positive")
    if args.marker_low == args.marker_high:
        p.error("--marker-low and --marker-high must differ: a step with no step times nothing")

    stages = build(args.seed, args.stages, args.markers, args.marker_hold_ms,
                   args.marker_low, args.marker_high)
    manifest = manifest_for(stages, args.seed, args)

    os.makedirs(args.out_dir, exist_ok=True)
    profile_path = os.path.join(args.out_dir, "trace.yaml")
    manifest_path = os.path.join(args.out_dir, "manifest.json")
    with open(profile_path, "w") as f:
        f.write(render_profile(manifest))
    with open(manifest_path, "w") as f:
        json.dump(manifest, f, indent=2, sort_keys=True)
        f.write("\n")

    print(f"gen-trace: {manifest['stage_count']} stages, "
          f"{manifest['configured_total_seconds']:.1f}s configured "
          f"({manifest['configured_total_seconds'] / 60.0:.1f} min)")
    for band, count in sorted(manifest["band_counts"].items()):
        print(f"   {band:<13} {count}")
    print(f"   marker steps  {len(manifest['marker_steps'])} "
          f"({args.marker_low:g} <-> {args.marker_high:g} req/s, {args.marker_hold_ms}ms held)")
    print(f"   wrote {profile_path}")
    print(f"   wrote {manifest_path}")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
