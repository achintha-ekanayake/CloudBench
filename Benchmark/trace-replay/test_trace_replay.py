#!/usr/bin/env python3
"""Golden tests for the trace-replay tools (Story 10, CAP-9).

Why this file exists. CAP-9's whole deliverable is a measurement, and
these two scripts are what decides what that measurement SAYS: `gen-trace.py`
decides which stages are controls and which floor each sits below, and
`analyse-run.py` decides which figures may be quoted, which are marked
unreliable, and whether the request path carried the trace at all. Story
8.7 shipped its analysis tools with no test of any kind and a late review
found a crash on 16 of 48 retained runs plus two tools disagreeing by
535s about the same run; `make check-calibration` exists because of that.
This is the same gate for this story's tools, and `make check-trace-replay`
runs it.

The fixture is SYNTHETIC and built here in code, not committed as a run
directory. That is deliberate: a hand-written run directory sitting beside
`runs/` would be indistinguishable from a measurement, and these fixtures
are not measurements -- they are a model of the two documented floors and
of one known rate-change lag, built so each reporting rule is exercised by
data with a known answer. The real retained run under `runs/` is tested
too, but only for what a real run can pin: that it parses, that the three
figures are present, and that no rule crashes on it.

Run directly, or through `make check-trace-replay` from Benchmark/.
"""
import contextlib
import datetime
import importlib.util
import io
import json
import os
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))


def _load(name, path):
    spec = importlib.util.spec_from_file_location(name, os.path.join(HERE, path))
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


gt = _load("gt", "gen-trace.py")
ar = _load("ar", "analyse-run.py")


def gen(argv):
    """gen-trace.py's CLI, with its progress lines swallowed: the test
    output is the assertions, not the trace summaries."""
    with contextlib.redirect_stdout(io.StringIO()):
        return gt.main(argv)

# The fixture's own constants. EPOCH is a whole second and FRACTION is the
# sub-second offset the recorder's first tick lands on, so the clock
# alignment has something real to recover: `internal/scaleout`'s `rfc3339`
# truncates a sample row's `ts` to whole seconds, and align_run_start has
# to put the fraction back from the exact `seconds_since_start` beside it.
EPOCH = ar.parse_ts("2026-10-30T12:00:00Z")
FRACTION = 0.37
TICK = 0.25          # the recorder's --interval in the fixture
PRE_ROLL = 2.0       # recorder seconds before the replay's first stage
POST_ROLL = 2.0      # and after its last
LAG = 0.6            # the rate-change lag the fixture encodes, in seconds
PER_STAGE_GAP = 0.004  # the set_rate + status round trips between stages


def fixture_stages():
    """The fixture trace: two marker steps and a short-stage stretch that
    includes one of every control band.

    Each control is here because one reporting rule turns on it:
      sub-interval  1 req/s for 300ms -- floor A, fires nothing
      sub-interval  1 req/s for 400ms -- floor A, but reported a non-zero
                    achieved rate, so "fired and missed" must stay a
                    separate count from "fired nothing"
      sub-wake      140 req/s for 50ms -- floor B, and its achieved rate is
                    the PREVIOUS stage's, which is the floor made visible
      sub-both      2 req/s for 40ms -- both floors at once
    """
    return [
        # band, rate, duration_s, achieved_rate reported by the artifact
        ("above-both", 40.0, 0.5, 40.0),
        ("above-both", 60.0, 0.4, 60.0),
        ("sub-interval", 1.0, 0.3, 0.0),
        ("above-both", 80.0, 0.3, 80.0),
        ("sub-wake", 140.0, 0.05, 80.0),      # 80 is stage 4's rate, not its own
        ("above-both", 50.0, 0.4, 50.0),
        ("sub-interval", 1.0, 0.4, 7.5),      # fired and missed
        ("sub-both", 2.0, 0.04, 0.0),
        ("above-both", 45.0, 0.6, 45.0),
        # marker step 1: 20 -> 120, each half held 4s
        ("marker-step", 20.0, 4.0, 20.0),
        ("marker-step", 120.0, 4.0, 120.0),
        ("above-both", 70.0, 0.5, 70.0),
        # marker step 2, the other direction
        ("marker-step", 120.0, 4.0, 120.0),
        ("marker-step", 20.0, 4.0, 20.0),
        ("above-both", 55.0, 0.45, 55.0),
    ]


def build_manifest(stages, composed_floor_flag=True):
    """A manifest in gen-trace.py's own shape, with the floor flags
    computed by gen-trace.py's own `floors` -- so the fixture cannot drift
    from the rule the generator applies, and the band labels below are
    checked against it rather than trusted.

    The PREDECESSOR's rate is threaded through, exactly as gen-trace.py
    threads it: the composed floor is `1/rate + wakePeriod(previous rate)`,
    so passing no predecessor would worst-case every fixture stage at 100ms
    and the carve-out could never be exercised with a known answer.

    `composed_floor_flag=False` drops the key from every row, which is what
    a manifest written before the composed floor was known looks like --
    the branch where `analyse-run.py` has to back-derive it."""
    rows = []
    elapsed = 0.0
    bands = {}
    markers = {}
    total_requests = 0.0
    previous_rate = None
    for i, (band, rate, dur, _ach) in enumerate(stages, start=1):
        f = gt.floors(rate, dur, previous_rate)
        previous_rate = rate
        if not composed_floor_flag:
            f.pop("below_composed_floor")
        row = {"index": i, "band": band, "configured_rate": rate,
               "configured_duration_seconds": dur,
               "scheduled_start_seconds": elapsed,
               "scheduled_end_seconds": elapsed + dur}
        row.update(f)
        row["expected_requests"] = 0.0 if f["below_request_interval"] else rate * dur
        total_requests += row["expected_requests"]
        if band == "marker-step":
            marker = (len([r for r in rows if r["band"] == "marker-step"]) // 2) + 1
            role = "pre" if len([r for r in rows if r.get("marker") == marker]) == 0 else "post"
            row["marker"] = marker
            row["marker_role"] = role
            markers.setdefault(marker, {})[role] = i
        rows.append(row)
        bands[band] = bands.get(band, 0) + 1
        elapsed += dur
    steps = [{"marker": m, "pre_index": p["pre"], "post_index": p["post"],
              "from_rate": rows[p["pre"] - 1]["configured_rate"],
              "to_rate": rows[p["post"] - 1]["configured_rate"],
              "hold_seconds": rows[p["post"] - 1]["configured_duration_seconds"]}
             for m, p in sorted(markers.items()) if "pre" in p and "post" in p]
    return {"tool": "fixture", "seed": 0, "profile_file": "trace.yaml",
            "wake_period_floor_seconds": gt.WAKE_PERIOD_SECONDS,
            "stage_count": len(rows), "configured_total_seconds": elapsed,
            "configured_total_requests": total_requests, "band_counts": bands,
            "marker_steps": steps, "parameters": {}, "stages": rows}


def build_results(stages, manifest, executed=None):
    """The results artifact `cmd/profile-runner` would write: start_time
    after the stage's set_rate returned, end_time after its wait, and a
    PER_STAGE_GAP between one stage's end and the next one's start, which
    is what the set_rate and status round trips cost.

    `executed` truncates the artifact, which is the matrix's "the replay
    cannot complete" row."""
    out = []
    t = EPOCH + FRACTION + PRE_ROLL
    for i, (_band, rate, dur, ach) in enumerate(stages, start=1):
        if executed is not None and i > executed:
            break
        out.append({
            "configured_rate": rate,
            "achieved_rate": ach,
            "start_time": iso(t),
            "end_time": iso(t + dur),
            "source_file": "trace.yaml",
            "source_entry": i,
        })
        t += dur + PER_STAGE_GAP
    return {"profile_files": ["trace.yaml"], "stages": out}


def iso(epoch_seconds):
    """RFC3339Nano, the way Go's time.Time marshals it: full sub-second
    precision, trailing zeros trimmed."""
    dt = datetime.datetime.fromtimestamp(epoch_seconds, datetime.timezone.utc)
    text = dt.strftime("%Y-%m-%dT%H:%M:%S.%f").rstrip("0").rstrip(".")
    return text + "Z"


def effective_rate(stages, manifest, t_rel, lag=LAG):
    """The rate the fixture's request path is actually carrying at replay
    time `t_rel`, as a faithful model of the two floors plus one lag:

      - a stage below the per-request interval fires NOTHING (floor A),
      - a stage below the wake period runs the PREVIOUS stage's rate
        (floor B),
      - every rate change takes `lag` seconds to appear.

    The lag is the number the rate-change latency figure has to recover,
    and it is deliberately not reflected in the artifact's own
    achieved_rate (every stage reports its configured rate exactly). A
    latency computed from achieved_rate would therefore come out at zero,
    which is what pins the "never from achieved_rate" rule."""
    t = t_rel - lag
    if t < 0:
        return 0.0
    elapsed = 0.0
    prev_rate = 0.0
    for row in manifest["stages"]:
        dur = row["configured_duration_seconds"]
        if elapsed <= t < elapsed + dur:
            if row["below_request_interval"]:
                return 0.0
            if row["below_wake_period"]:
                return prev_rate
            return row["configured_rate"]
        prev_rate = 0.0 if row["below_request_interval"] else row["configured_rate"]
        elapsed += dur
    return 0.0


def build_samples(stages, manifest, pods=("frontend-aaa",), stop_after=None, lag=LAG):
    """The sample JSONL `cmd/scaleout-recorder` would write: one row per
    pod per tick, `ts` TRUNCATED to whole seconds the way
    `internal/scaleout`'s `rfc3339` truncates it, `seconds_since_start`
    exact, and `request_count` the raw cumulative counter.

    The derived columns carry the -1 "not derivable" sentinel the real
    rows use at their left edge, and `served_rate` is deliberately filled
    with a WRONG value everywhere else: nothing in analyse-run.py may read
    it, and a tool that did would produce a different answer."""
    total = manifest["configured_total_seconds"]
    horizon = PRE_ROLL + total + POST_ROLL if stop_after is None else stop_after
    # Integrate the effective rate on a 1ms grid; the counter is cumulative
    # and whole, exactly as a Prometheus counter reads.
    step = 0.001
    acc = 0.0
    t = 0.0
    grid = {}
    while t <= horizon + step:
        grid[round(t, 3)] = acc
        acc += effective_rate(stages, manifest, t - PRE_ROLL, lag=lag) * step
        t = round(t + step, 3)

    rows = []
    tick = 0.0
    while tick <= horizon:
        for pod in pods:
            cumulative = grid.get(round(tick, 3), acc)
            rows.append({
                "ts": trunc_iso(EPOCH + FRACTION + tick),
                "service": "frontend",
                "pod": pod,
                "seconds_since_start": tick,
                "request_count": float(int(cumulative)),
                "cpu_seconds": 1.0 + tick * 0.05,
                "served_rate": -999.0,
                "cpu_cores": -1,
                "served_rate_per_cpu": -1,
                "p95_latency_ms": -1,
                "stage": "ready-warming",
                "source": "measured",
            })
        tick = round(tick + TICK, 6)
    return rows


def trunc_iso(epoch_seconds):
    """RFC3339 with whole seconds, which is what `time.RFC3339` produces
    and therefore what a sample row's `ts` actually carries."""
    dt = datetime.datetime.fromtimestamp(int(epoch_seconds), datetime.timezone.utc)
    return dt.strftime("%Y-%m-%dT%H:%M:%SZ")


def write_run(dirpath, stages=None, executed=None, samples=True, pods=("frontend-aaa",),
              conditions=True, composed_floor_flag=True, lag=None):
    stages = stages or fixture_stages()
    manifest = build_manifest(stages, composed_floor_flag=composed_floor_flag)
    results = build_results(stages, manifest, executed=executed)
    os.makedirs(dirpath, exist_ok=True)
    with open(os.path.join(dirpath, "manifest.json"), "w") as f:
        json.dump(manifest, f, indent=2, sort_keys=True)
    with open(os.path.join(dirpath, "profile-result-20261030T120000Z.json"), "w") as f:
        json.dump(results, f, indent=2)
    if samples:
        with open(os.path.join(dirpath, "scaleout-samples-frontend-20261030T120000Z.jsonl"), "w") as f:
            for row in build_samples(stages, manifest, pods=pods,
                                     lag=LAG if lag is None else lag):
                f.write(json.dumps(row) + "\n")
    if conditions:
        with open(os.path.join(dirpath, "run.json"), "w") as f:
            json.dump({"run_id": "fixture", "service_recorded": "frontend",
                       "scrape_interval": f"{int(TICK * 1000)}ms", "synthetic": True}, f)
    return manifest, results


def names(rows, level):
    return {name for lvl, name, _ in rows if lvl == level}


def detail(rows, name):
    return [d for _lvl, n, d in rows if n == name]


class TraceGeneratorIsDeterministic(unittest.TestCase):
    """The trace is the measurement's independent variable. If it is not
    reproducible from its seed, the retained run cannot be repeated."""

    def test_same_seed_emits_identical_files(self):
        with tempfile.TemporaryDirectory() as a, tempfile.TemporaryDirectory() as b:
            gen(["--out-dir", a, "--seed", "4242", "--stages", "200", "--markers", "3"])
            gen(["--out-dir", b, "--seed", "4242", "--stages", "200", "--markers", "3"])
            for name in ("trace.yaml", "manifest.json"):
                with open(os.path.join(a, name), "rb") as f1, open(os.path.join(b, name), "rb") as f2:
                    self.assertEqual(f1.read(), f2.read(), f"{name} is not reproducible from its seed")

    def test_a_different_seed_emits_a_different_trace(self):
        with tempfile.TemporaryDirectory() as a, tempfile.TemporaryDirectory() as b:
            gen(["--out-dir", a, "--seed", "1", "--stages", "200", "--markers", "3"])
            gen(["--out-dir", b, "--seed", "2", "--stages", "200", "--markers", "3"])
            with open(os.path.join(a, "trace.yaml")) as f1, open(os.path.join(b, "trace.yaml")) as f2:
                self.assertNotEqual(f1.read(), f2.read())

    def test_stage_count_is_exact(self):
        with tempfile.TemporaryDirectory() as d:
            gen(["--out-dir", d, "--stages", "137", "--markers", "5"])
            with open(os.path.join(d, "manifest.json")) as f:
                m = json.load(f)
            self.assertEqual(m["stage_count"], 137)
            self.assertEqual(len(m["stages"]), 137)
            self.assertEqual(len(m["marker_steps"]), 5)

    def test_the_profile_and_the_manifest_describe_the_same_trace(self):
        with tempfile.TemporaryDirectory() as d:
            gen(["--out-dir", d, "--stages", "300", "--markers", "4"])
            with open(os.path.join(d, "manifest.json")) as f:
                m = json.load(f)
            with open(os.path.join(d, "trace.yaml")) as f:
                lines = [l for l in f if l.lstrip().startswith("- {")]
            self.assertEqual(len(lines), m["stage_count"])
            for row, line in zip(m["stages"], lines):
                ms = int(round(row["configured_duration_seconds"] * 1000))
                self.assertIn(f'duration: "{ms}ms"', line)
                self.assertIn(f"rate: {row['configured_rate']:g}", line)


class EveryControlBandIsActuallyASubFloorControl(unittest.TestCase):
    """The controls are the only thing proving the reporting rules fire. A
    band that drifted above its own floor would leave the rule asserted in
    prose and tested by nothing -- and the sub-interval band's ceiling is
    derived from its drawn rate, so it is a real risk, not a theoretical
    one."""

    EXPECTED = {
        # band: (below_request_interval, below_wake_period)
        "above-both": (False, False),
        "marker-step": (False, False),
        "sub-wake": (False, True),
        "sub-interval": (True, False),
        "sub-both": (True, True),
    }

    def test_every_generated_stage_matches_its_band(self):
        with tempfile.TemporaryDirectory() as d:
            gen(["--out-dir", d, "--seed", "7", "--stages", "3000", "--markers", "12"])
            with open(os.path.join(d, "manifest.json")) as f:
                m = json.load(f)
        seen = set()
        for row in m["stages"]:
            want = self.EXPECTED[row["band"]]
            got = (row["below_request_interval"], row["below_wake_period"])
            self.assertEqual(got, want, f"stage {row['index']} ({row['band']}) is not in its own band")
            seen.add(row["band"])
        self.assertEqual(seen, set(self.EXPECTED), "a band produced no stages at all")

    def test_floors_are_computed_the_way_the_runner_computes_them(self):
        # warnShortStages: interval = 1/rate, and the wake period is 100ms.
        # Pinned by value so a change to either rule has to be deliberate.
        self.assertEqual(gt.WAKE_PERIOD_SECONDS, 0.1)
        self.assertTrue(gt.floors(1.0, 0.5)["below_request_interval"])
        self.assertFalse(gt.floors(1.0, 1.5)["below_request_interval"])
        self.assertTrue(gt.floors(200.0, 0.099)["below_wake_period"])
        self.assertFalse(gt.floors(200.0, 0.1)["below_wake_period"])

    def test_a_sub_interval_stage_is_due_no_requests(self):
        # The served-load rule compares against this. Counting rate*duration
        # for a stage the pacer had nothing due in would measure the run
        # against demand that never existed.
        with tempfile.TemporaryDirectory() as d:
            gen(["--out-dir", d, "--seed", "11", "--stages", "500", "--markers", "4"])
            with open(os.path.join(d, "manifest.json")) as f:
                m = json.load(f)
        for row in m["stages"]:
            if row["below_request_interval"]:
                self.assertEqual(row["expected_requests"], 0.0, f"stage {row['index']}")


class ClockAlignmentRecoversTheTruncatedSecond(unittest.TestCase):
    """`internal/scaleout`'s rfc3339 truncates a sample row's `ts` to whole
    seconds while `seconds_since_start` stays exact, and the three figures
    have to be joined across that. The join is an interval, and its width
    is reported with figure 3 rather than hidden."""

    def test_the_interval_brackets_the_real_start(self):
        manifest = build_manifest(fixture_stages())
        rows = build_samples(fixture_stages(), manifest)
        a = ar.align_run_start(rows)
        self.assertTrue(a["consistent"])
        self.assertLessEqual(a["lower"], EPOCH + FRACTION)
        self.assertGreater(a["upper"], EPOCH + FRACTION)
        # Perfectly periodic ticks leave half a tick of width; real jitter
        # narrows it. What matters is that it is reported, not assumed away.
        self.assertLessEqual(a["uncertainty_seconds"], TICK)
        self.assertLess(abs(a["estimate"] - (EPOCH + FRACTION)), TICK)

    def test_no_usable_rows_is_reported_rather_than_guessed(self):
        self.assertIsNone(ar.align_run_start([{"pod": "p"}]))

    def test_a_moved_wall_clock_widens_rather_than_lies(self):
        # The intervals do not intersect: the wall clock moved relative to
        # the recorder's own elapsed time (an NTP step, a suspend). The tool
        # must widen to the full second the truncation allows instead of
        # reporting a precision the data cannot support -- and say which
        # number is the half-width, because the prose used to call 0.5s
        # "a full second".
        rows = [{"ts": "2026-10-30T12:00:00Z", "seconds_since_start": 0.0},
                {"ts": "2026-10-30T12:00:00Z", "seconds_since_start": 900.0}]
        a = ar.align_run_start(rows)
        self.assertFalse(a["consistent"])
        self.assertEqual(a["uncertainty_seconds"], 0.5)
        self.assertEqual(a["width_seconds"], 1.0)
        self.assertEqual(a["upper"] - a["lower"], 1.0)

    def test_the_consistent_branch_reports_a_half_width_too(self):
        manifest = build_manifest(fixture_stages())
        a = ar.align_run_start(build_samples(fixture_stages(), manifest))
        self.assertTrue(a["consistent"])
        self.assertAlmostEqual(a["width_seconds"], 2 * a["uncertainty_seconds"], places=9)

    def test_the_widened_branch_is_warned_about_in_the_report(self):
        with tempfile.TemporaryDirectory() as tmp:
            run = os.path.join(tmp, "clock-moved")
            write_run(run)
            path = os.path.join(run, "scaleout-samples-frontend-20261030T120000Z.jsonl")
            with open(path) as f:
                rows = [json.loads(l) for l in f if l.strip()]
            # Freeze every ts: the truncated wall clock no longer advances
            # with seconds_since_start, so no interval intersects.
            for row in rows:
                row["ts"] = "2026-10-30T12:00:00Z"
            with open(path, "w") as f:
                for row in rows:
                    f.write(json.dumps(row) + "\n")
            report = ar.analyse(run)
            self.assertFalse(report["clock_alignment"]["consistent"])
            text = " ".join(detail(ar.rows(report), "figure 3 clock alignment"))
            self.assertIn("+/-0.5s", text)
            self.assertNotIn("a full second of alignment uncertainty", text)


class TheThreeFiguresAreReported(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.dir = os.path.join(self.tmp.name, "fixture-run")
        self.manifest, self.results = write_run(self.dir)
        self.report = ar.analyse(self.dir)
        self.rows = ar.rows(self.report)

    def tearDown(self):
        self.tmp.cleanup()

    def test_the_run_is_read_without_a_failure(self):
        self.assertEqual(names(self.rows, "FAIL"), set(), f"unexpected failures: {self.rows}")

    def test_every_figure_states_its_resolution(self):
        for key in ("stage_timing", "achieved_rate", "rate_change_latency"):
            fig = self.report["figures"][key]
            self.assertTrue(fig["available"], f"{key}: {fig.get('reason')}")
            self.assertIn("resolution", fig, f"{key} states no resolution")
            self.assertTrue(fig["resolution"].strip(), f"{key}'s resolution is empty")

    def test_figure_1_reports_the_per_stage_cost_and_the_drift_series(self):
        f1 = self.report["figures"]["stage_timing"]
        self.assertEqual(f1["stages_measured"], self.manifest["stage_count"])
        # The fixture's gap IS the per-stage cost, so the measured median
        # gap must be it. This is what distinguishes a constant per-stage
        # cost from a compounding one.
        self.assertAlmostEqual(f1["inter_stage_gap_seconds"]["median"], PER_STAGE_GAP, places=6)
        n = f1["stages_measured"]
        self.assertAlmostEqual(f1["final_drift_seconds"], (n - 1) * PER_STAGE_GAP, places=5)
        # A constant per-stage cost leaves drift-per-stage flat.
        per_stage = [c["drift_per_stage_seconds"] for c in f1["drift_checkpoints"]]
        self.assertLess(max(per_stage) - min(per_stage), PER_STAGE_GAP,
                        "a constant per-stage cost must not read as a compounding one")

    def test_figure_2_quotes_only_stages_above_both_floors(self):
        f2 = self.report["figures"]["achieved_rate"]
        sound = {b for b in f2["sound_bands"]}
        self.assertEqual(sound, {"above-both", "marker-step"})
        for band, b in f2["per_band"].items():
            if band in sound:
                self.assertIsNone(b["caveat"])
                self.assertTrue(b["quotable"])
            else:
                self.assertFalse(b["quotable"], f"{band} must not be quotable")
                self.assertTrue(b["caveat"], f"{band} carries no floor caveat")
        expected_sound = sum(1 for s in self.manifest["stages"] if s["band"] in sound)
        self.assertEqual(f2["sound_stage_ratio"]["n"], expected_sound)

    def test_a_sub_interval_stage_that_fired_nothing_is_not_a_missed_rate(self):
        f2 = self.report["figures"]["achieved_rate"]
        # Two sub-interval stages in the fixture: one reported 0 and one
        # reported 7.5. They mean different things and must not share a row.
        self.assertEqual(f2["sub_interval_fired_nothing"], 2)   # incl. the sub-both stage
        self.assertEqual(f2["sub_interval_fired_and_missed"], 1)
        self.assertEqual(f2["sub_interval_fired_and_missed_examples"][0]["achieved_rate"], 7.5)
        text = " ".join(detail(self.rows, "figure 2 floor A control"))
        self.assertIn("fired nothing", text)
        self.assertIn("failed to reach", text)

    def test_the_wake_period_floor_is_visible_in_the_data(self):
        f2 = self.report["figures"]["achieved_rate"]
        # The fixture's sub-wake stage reports the PREVIOUS stage's rate,
        # which is precisely what floor B predicts. The rule has to name it.
        self.assertEqual(f2["sub_wake_previous_rate_fits_better"], 1)
        example = f2["sub_wake_examples"][0]
        self.assertEqual(example["configured_rate"], 140.0)
        self.assertEqual(example["previous_rate"], 80.0)
        self.assertTrue(detail(self.rows, "figure 2 floor B control"))

    def test_figure_3_recovers_the_lag_and_not_zero(self):
        f3 = self.report["figures"]["rate_change_latency"]
        self.assertEqual(f3["steps_resolved"], 2, f3["steps"])
        for step in f3["steps"]:
            self.assertTrue(step["resolved"])
            # The fixture encodes LAG, and the artifact's achieved_rate for
            # the same stage is its configured rate EXACTLY -- so a latency
            # read off achieved_rate would be 0. This is the assertion that
            # pins "derived from request_count differences, never from
            # achieved_rate".
            self.assertAlmostEqual(step["artifact_achieved_rate_post"], step["configured_to"], places=6)
            self.assertGreater(step["latency_upper_seconds"], 0.0)
            self.assertLessEqual(step["latency_lower_seconds"], LAG)
            self.assertGreaterEqual(step["latency_upper_seconds"] + TICK, LAG)
            self.assertLess(abs(step["latency_point_seconds"] - LAG), 2 * TICK,
                            "the measured latency must be the lag the series carries")

    def test_figure_3_reports_the_achieved_rate_beside_the_measurement(self):
        text = " ".join(detail(self.rows, "figure 3 step 1"))
        self.assertIn("Generator self-report beside it", text)
        self.assertIn("not the measurement", text)

    def test_figure_3_resolution_names_the_scrape_interval(self):
        f3 = self.report["figures"]["rate_change_latency"]
        self.assertAlmostEqual(f3["resolution_seconds"], TICK, places=6)
        self.assertIn("scrape interval", f3["resolution"])
        self.assertIn("alignment uncertainty", f3["resolution"])

    def test_nothing_reads_the_derived_served_rate_column(self):
        # The fixture fills served_rate with -999 everywhere. If any figure
        # read it, the numbers above could not come out right -- and the
        # spec forbids a second definition of achieved rate.
        with open(os.path.join(self.dir, "scaleout-samples-frontend-20261030T120000Z.jsonl")) as f:
            self.assertIn('"served_rate": -999.0', f.readline())
        self.assertEqual(names(self.rows, "FAIL"), set())

    def test_the_served_load_rule_passes_a_live_path(self):
        sl = self.report["served_load"]
        self.assertTrue(sl["passes"])
        self.assertGreater(sl["share"], 0.8)
        self.assertEqual(sl["floor"], 0.5)


class TheServedLoadRuleCatchesWhatAchievedRateCannot(unittest.TestCase):
    """Story 8.7, Finding 24b: `achieved_rate` read 199.96/200 while the
    service served 0.2 req/s, because it is the generator's open-loop SEND
    rate. The epic context says Story 8.10 needs its own equivalent of
    `check-run.py`'s rule 6; this is the test that it has one."""

    def test_a_dead_request_path_fails_while_achieved_rate_looks_perfect(self):
        with tempfile.TemporaryDirectory() as tmp:
            run = os.path.join(tmp, "collapsed")
            stages = fixture_stages()
            manifest, _ = write_run(run, stages=stages)
            # Flatten the counter: the pods served almost nothing. The
            # artifact is untouched, so every achieved_rate still reads its
            # configured rate exactly.
            path = os.path.join(run, "scaleout-samples-frontend-20261030T120000Z.jsonl")
            with open(path) as f:
                rows = [json.loads(l) for l in f if l.strip()]
            for i, row in enumerate(rows):
                row["request_count"] = float(i // 50)  # ~0.08 req/s
            with open(path, "w") as f:
                for row in rows:
                    f.write(json.dumps(row) + "\n")
            report = ar.analyse(run)
            self.assertFalse(report["served_load"]["passes"])
            self.assertIn("served load", names(ar.rows(report), "FAIL"))
            text = " ".join(detail(ar.rows(report), "served load"))
            self.assertIn("send rate and passes anyway", text)


class APartialRunIsStillReported(unittest.TestCase):
    """The matrix's last row: partial results are valid up to their last
    stage, and the stopping point is named."""

    def test_an_interrupted_replay_reports_the_stages_that_ran(self):
        with tempfile.TemporaryDirectory() as tmp:
            run = os.path.join(tmp, "partial")
            manifest, _ = write_run(run, executed=6)
            report = ar.analyse(run)
            rows_out = ar.rows(report)
            self.assertFalse(report["completion"]["complete"])
            self.assertEqual(report["completion"]["stages_executed"], 6)
            self.assertEqual(report["completion"]["stopped_at_stage"], 6)
            self.assertIn("completion", names(rows_out, "WARN"))
            # Figures 1 and 2 still describe the six stages that ran.
            self.assertEqual(report["figures"]["stage_timing"]["stages_measured"], 6)
            # The marker steps never ran, so figure 3 resolves none of them
            # and says why, rather than reporting a number.
            f3 = report["figures"]["rate_change_latency"]
            self.assertEqual(f3["steps_resolved"], 0)
            for step in f3["steps"]:
                self.assertIn("stopped before", step["reason"])


class UnreadableRunsAreRefusedRatherThanCrashing(unittest.TestCase):
    """check-run.py was bought these two rules by real runs: a directory
    holding two recordings is ambiguous, and an empty/unparseable artifact
    must name itself rather than raise."""

    def test_two_recordings_in_one_directory_is_refused(self):
        with tempfile.TemporaryDirectory() as tmp:
            run = os.path.join(tmp, "ambiguous")
            write_run(run)
            with open(os.path.join(run, "profile-result-20261030T130000Z.json"), "w") as f:
                f.write("{}")
            rows_out = ar.rows(ar.analyse(run))
            self.assertIn("results", names(rows_out, "FAIL"))

    def test_a_malformed_artifact_names_itself(self):
        with tempfile.TemporaryDirectory() as tmp:
            run = os.path.join(tmp, "malformed")
            write_run(run)
            with open(os.path.join(run, "profile-result-20261030T120000Z.json"), "w") as f:
                f.write("{not json")
            rows_out = ar.rows(ar.analyse(run))
            self.assertIn("results", names(rows_out, "FAIL"))

    def test_an_artifact_missing_achieved_rate_is_refused(self):
        # It used to default to 0.0, which this tool reports as "fired
        # nothing" -- a measured claim about the generator, invented from an
        # absent field. And figure 3 then raised TypeError formatting None.
        for field in ar.RESULTS_STAGE_FIELDS:
            with self.subTest(field=field):
                with tempfile.TemporaryDirectory() as tmp:
                    run = os.path.join(tmp, "no-" + field)
                    write_run(run)
                    path = os.path.join(run, "profile-result-20261030T120000Z.json")
                    with open(path) as f:
                        results = json.load(f)
                    del results["stages"][4][field]
                    with open(path, "w") as f:
                        json.dump(results, f)
                    report = ar.analyse(run)
                    rows_out = ar.rows(report)   # must not raise
                    self.assertIn("results", names(rows_out, "FAIL"))
                    text = " ".join(detail(rows_out, "results"))
                    self.assertIn("profile-result-20261030T120000Z.json", text)
                    self.assertIn(field, text)
                    self.assertIn("stage 5", text)

    def test_a_null_field_is_refused_the_same_way(self):
        with tempfile.TemporaryDirectory() as tmp:
            run = os.path.join(tmp, "null-achieved")
            write_run(run)
            path = os.path.join(run, "profile-result-20261030T120000Z.json")
            with open(path) as f:
                results = json.load(f)
            results["stages"][0]["achieved_rate"] = None
            with open(path, "w") as f:
                json.dump(results, f)
            rows_out = ar.rows(ar.analyse(run))
            self.assertIn("results", names(rows_out, "FAIL"))

    def test_a_figure_3_self_report_that_is_absent_prints_a_word(self):
        # load() refuses such an artifact, so this only fires for a
        # self-report read out of some other shape. Printing beats raising
        # TypeError on a None format.
        self.assertEqual(ar._req_s(None), "unrecorded")
        self.assertEqual(ar._req_s(19.727), "19.73 req/s")

    def test_a_missing_run_directory_does_not_raise(self):
        rows_out = ar.rows(ar.analyse(os.path.join(HERE, "runs", "does-not-exist")))
        self.assertTrue(rows_out)

    def test_a_replay_with_no_recorder_beside_it_reports_two_figures(self):
        with tempfile.TemporaryDirectory() as tmp:
            run = os.path.join(tmp, "no-samples")
            write_run(run, samples=False)
            report = ar.analyse(run)
            rows_out = ar.rows(report)
            self.assertTrue(report["figures"]["stage_timing"]["available"])
            self.assertTrue(report["figures"]["achieved_rate"]["available"])
            self.assertFalse(report["figures"]["rate_change_latency"]["available"])
            self.assertIn("figure 3 rate-change latency", names(rows_out, "WARN"))

    def test_a_run_without_conditions_is_warned_about(self):
        with tempfile.TemporaryDirectory() as tmp:
            run = os.path.join(tmp, "no-run-json")
            write_run(run, conditions=False)
            self.assertIn("conditions", names(ar.rows(ar.analyse(run)), "WARN"))


class IntervalsAcrossAPodSetChangeOrResetAreUnderivable(unittest.TestCase):
    """A changed pod set between two ticks is not a like-for-like
    comparison, and a counter that went backwards is a container restart.
    Both leave the interval underivable rather than producing a number."""

    def test_a_changed_pod_set_leaves_the_interval_underivable(self):
        series = ar.rate_series([
            {"t": 0.0, "total_request_count": 0.0, "pods": ("a",), "errored_pods": ()},
            {"t": 1.0, "total_request_count": 10.0, "pods": ("a", "b"), "errored_pods": ()},
            {"t": 2.0, "total_request_count": 30.0, "pods": ("a", "b"), "errored_pods": ()},
        ])
        self.assertIsNone(series[0]["rate"])
        self.assertIn("pod set changed", series[0]["reason"])
        self.assertAlmostEqual(series[1]["rate"], 20.0)

    def test_a_counter_reset_leaves_the_interval_underivable(self):
        series = ar.rate_series([
            {"t": 0.0, "total_request_count": 100.0, "pods": ("a",), "errored_pods": ()},
            {"t": 1.0, "total_request_count": 5.0, "pods": ("a",), "errored_pods": ()},
        ])
        self.assertIsNone(series[0]["rate"])
        self.assertIn("counter went backwards", series[0]["reason"])

    def test_ticks_are_grouped_by_a_repeated_pod_not_by_a_guessed_interval(self):
        rows = [
            {"pod": "a", "seconds_since_start": 0.0, "request_count": 1.0},
            {"pod": "b", "seconds_since_start": 0.01, "request_count": 2.0},
            {"pod": "a", "seconds_since_start": 1.0, "request_count": 11.0},
            {"pod": "b", "seconds_since_start": 1.01, "request_count": 12.0},
        ]
        grouped = ar.ticks(rows)
        self.assertEqual(len(grouped), 2)
        self.assertEqual(grouped[0]["total_request_count"], 3.0)
        self.assertEqual(grouped[1]["pods"], ("a", "b"))

    def test_an_unscrapable_pod_is_skipped_not_counted_as_zero(self):
        rows = [
            {"pod": "a", "seconds_since_start": 0.0, "request_count": 1.0},
            {"pod": "b", "seconds_since_start": 0.01, "request_count": 2.0},
            {"pod": "a", "seconds_since_start": 1.0, "request_count": 11.0},
            {"pod": "b", "seconds_since_start": 1.01, "request_count": 0.0, "error": "dial tcp: refused"},
        ]
        grouped = ar.ticks(rows)
        self.assertEqual(grouped[1]["pods"], ("a",))
        self.assertEqual(grouped[1]["errored_pods"], ("b",))
        self.assertIsNone(ar.rate_series(grouped)[0]["rate"])


class AMarkerStepThatCannotBeTimedSaysSo(unittest.TestCase):
    """A step whose measured swing does not clear the series' own noise has
    no crossing time, only a reading of the noise. The refusal is the same
    one the tool makes about sub-floor stages."""

    def test_a_step_inside_the_noise_is_unresolved(self):
        with tempfile.TemporaryDirectory() as tmp:
            run = os.path.join(tmp, "noisy")
            stages = fixture_stages()
            manifest, _ = write_run(run, stages=stages)
            path = os.path.join(run, "scaleout-samples-frontend-20261030T120000Z.jsonl")
            with open(path) as f:
                rows = [json.loads(l) for l in f if l.strip()]
            # One flat counter slope for the whole run: there is no step in
            # the series at all, so neither marker may be reported.
            for i, row in enumerate(rows):
                row["request_count"] = float(i * 15)
            with open(path, "w") as f:
                for row in rows:
                    f.write(json.dumps(row) + "\n")
            f3 = ar.analyse(run)["figures"]["rate_change_latency"]
            self.assertEqual(f3["steps_resolved"], 0)
            for step in f3["steps"]:
                self.assertIn("spread", step["reason"])


class TheLatencyBracketIsABracketAndNotAnInstant(unittest.TestCase):
    """An interval in the sample series is an AVERAGE over its own window,
    so what the series establishes is a bracket. The lower bound has to be
    the last interval that had NOT crossed -- using the crossing interval's
    own start instead would overstate an instant switch by up to one whole
    interval, purely because the interval straddling the change is skipped
    as mixed."""

    def test_an_instant_switch_reports_a_bracket_open_below(self):
        # lag=0 is passed to the fixture, not patched onto a module global:
        # a global makes the suite order-sensitive, and a failure mid-test
        # would leave every later fixture carrying the wrong lag.
        with tempfile.TemporaryDirectory() as tmp:
            run = os.path.join(tmp, "instant")
            write_run(run, lag=0.0)
            f3 = ar.analyse(run)["figures"]["rate_change_latency"]
            self.assertEqual(f3["steps_resolved"], 2, f3["steps"])
            for step in f3["steps"]:
                self.assertEqual(step["latency_lower_seconds"], 0.0,
                                 "an instant switch must not be charged a tick it did not take")
                self.assertTrue(step["bracket_is_open_below"])
                self.assertLessEqual(step["latency_upper_seconds"], 2 * TICK)

    def test_a_lagged_switch_excludes_the_intervals_before_it(self):
        with tempfile.TemporaryDirectory() as tmp:
            run = os.path.join(tmp, "lagged")
            write_run(run)
            f3 = ar.analyse(run)["figures"]["rate_change_latency"]
            for step in f3["steps"]:
                # The fixture's lag is well over one interval, so the series
                # does rule out an earlier crossing and the bracket closes.
                self.assertFalse(step["bracket_is_open_below"])
                self.assertGreater(step["latency_lower_seconds"], 0.0)
                self.assertLessEqual(step["latency_lower_seconds"], LAG)

    def test_the_open_below_case_says_so_in_the_report(self):
        with tempfile.TemporaryDirectory() as tmp:
            run = os.path.join(tmp, "instant-rows")
            write_run(run, lag=0.0)
            text = " ".join(detail(ar.rows(ar.analyse(run)), "figure 3 step 1"))
            self.assertIn("open below", text)


class TheComposedFloorIsCarvedOutOfTheSoundSet(unittest.TestCase):
    """The finding this run produced: a stage can clear BOTH documented
    floors and still fire nothing, because the pacer's epoch restarts on
    the pacing loop's next wake-up and until then the ticker is still at
    the PREVIOUS rate's wake period. Such a stage must not sit in figure
    2's headline, which claims to cover only stages above both floors --
    on the retained run two of them put a 0.000 minimum in it."""

    # 12 req/s for 149ms directly after a 1.1 req/s stage: 1/12 = 83ms
    # clears floor 1, 149ms clears floor 2, but the predecessor's wake
    # period is clamped to 100ms so the first request is not due until
    # ~183ms -- past the stage's end. The shape measured on the live run.
    STAGES = [
        ("above-both", 40.0, 0.5, 40.0),
        ("above-both", 1.1, 2.0, 1.1),      # slow, so its wake period is 100ms
        ("above-both", 12.0, 0.149, 0.0),   # trips the composition, fires nothing
        ("above-both", 60.0, 0.4, 60.0),
        ("marker-step", 20.0, 4.0, 20.0),
        ("marker-step", 120.0, 4.0, 120.0),
        ("above-both", 55.0, 0.45, 55.0),
    ]

    def test_the_fixture_actually_trips_the_composition(self):
        # The fixture's premise, asserted rather than assumed: if the
        # predecessor were not threaded through, this stage would be
        # flagged for a different reason (or not at all) and the carve-out
        # below would prove nothing.
        manifest = build_manifest(self.STAGES)
        row = manifest["stages"][2]
        self.assertFalse(row["below_request_interval"], "must clear floor 1")
        self.assertFalse(row["below_wake_period"], "must clear floor 2")
        self.assertTrue(row["below_composed_floor"], "must trip the composition")
        self.assertAlmostEqual(row["previous_wake_period_seconds"], 0.1)
        self.assertTrue(row["previous_rate_known"])
        # And its neighbours must not be swept in with it.
        self.assertFalse(manifest["stages"][3]["below_composed_floor"])
        self.assertFalse(manifest["stages"][0]["below_composed_floor"])

    def test_it_is_carved_out_and_counted(self):
        with tempfile.TemporaryDirectory() as tmp:
            run = os.path.join(tmp, "composed")
            manifest, _ = write_run(run, stages=self.STAGES)
            f2 = ar.analyse(run)["figures"]["achieved_rate"]
            cf = f2["composed_floor"]
            self.assertEqual(cf["stages"], 1)
            self.assertEqual(cf["carved_out_of_sound_set"], 1)
            self.assertEqual(cf["fired_nothing"], 1)
            self.assertEqual(cf["carved_out_fired_nothing"], 1)
            # The headline covers every sound-band stage EXCEPT that one,
            # so its 0.0 cannot be the minimum.
            in_sound_band = sum(1 for r in manifest["stages"]
                                if r["band"] in ("above-both", "marker-step"))
            self.assertEqual(f2["sound_stage_ratio"]["n"], in_sound_band - 1)
            self.assertGreater(f2["sound_stage_ratio"]["min"], 0.0)

    def test_the_report_names_it(self):
        with tempfile.TemporaryDirectory() as tmp:
            run = os.path.join(tmp, "composed-rows")
            write_run(run, stages=self.STAGES)
            text = " ".join(detail(ar.rows(ar.analyse(run)), "figure 2 composed floor"))
            self.assertIn("CARVED OUT", text)
            self.assertIn("wakePeriod(previous rate)", text)

    def test_the_report_does_not_claim_a_zero_that_did_not_happen(self):
        # The composed floor is a "may". A live 150-stage run had two
        # composed-floor stages and NEITHER fired nothing, while the row
        # still read "...and still fire nothing" -- asserting the outcome
        # rather than the risk.
        stages = [(b, r, d, a) for (b, r, d, a) in self.STAGES]
        stages[2] = ("above-both", 12.0, 0.149, 11.0)   # tripped it, but fired
        with tempfile.TemporaryDirectory() as tmp:
            run = os.path.join(tmp, "composed-but-fired")
            write_run(run, stages=stages)
            report = ar.analyse(run)
            cf = report["figures"]["achieved_rate"]["composed_floor"]
            self.assertEqual(cf["stages"], 1)
            self.assertEqual(cf["fired_nothing"], 0)
            text = " ".join(detail(ar.rows(report), "figure 2 composed floor"))
            self.assertIn("none of them reported achieved_rate 0", text)
            self.assertNotIn("fired nothing anyway", text)
            # Still carved out: the exclusion is about the risk, not the
            # outcome, so a stage that happened to fire is excluded too.
            self.assertEqual(cf["carved_out_of_sound_set"], 1)

    def test_a_manifest_without_the_flag_is_back_derived(self):
        # A run recorded before the composed floor was known carries no
        # such key. The tool must derive it rather than silently leave
        # those stages in the sound set -- and must reach the same answer
        # as the manifest that does carry it.
        with tempfile.TemporaryDirectory() as tmp:
            with_flag = os.path.join(tmp, "with")
            without = os.path.join(tmp, "without")
            write_run(with_flag, stages=self.STAGES)
            manifest, _ = write_run(without, stages=self.STAGES, composed_floor_flag=False)
            self.assertNotIn("below_composed_floor", manifest["stages"][2],
                             "fixture assumption: the flag is absent")
            a = ar.analyse(with_flag)["figures"]["achieved_rate"]
            b = ar.analyse(without)["figures"]["achieved_rate"]
            self.assertEqual(b["composed_floor"]["stages"], 1)
            self.assertEqual(b["composed_floor"]["carved_out_fired_nothing"], 1)
            self.assertEqual(a["sound_stage_ratio"]["n"], b["sound_stage_ratio"]["n"])

    def test_the_fixture_without_a_composed_stage_carves_nothing_out(self):
        # The default fixture has none, so the carve-out must be empty
        # there: a rule that fired on every run would not be a rule.
        with tempfile.TemporaryDirectory() as tmp:
            run = os.path.join(tmp, "none")
            write_run(run)
            cf = ar.analyse(run)["figures"]["achieved_rate"]["composed_floor"]
            self.assertEqual(cf["stages"], 0)
            self.assertEqual(cf["carved_out_of_sound_set"], 0)


class TheTwoReadingsOfTheFloorsMustAgree(unittest.TestCase):
    """`warnShortStages` computes the three floors in Go from the profile it
    parsed; `gen-trace.py` labels the same stages in Python. Every
    "unreliable" label in the report rests on the manifest's flags, so a
    disagreement would silently invalidate all of them -- the same class of
    defect as check-run.py and derive-preset.py differing by 535s on one
    run."""

    @staticmethod
    def log_for(manifest, composed=True):
        """A profile-runner.log carrying exactly the warnings the real
        runner emits for this manifest, in its real wording.

        `composed=False` omits the third warning entirely, which is what a
        log captured before that warning existed looks like -- the retained
        run's own log included."""
        lines = []
        for s in manifest["stages"]:
            if s["below_request_interval"]:
                lines.append(f"profile-runner: warning: stage {s['index']} (trace.yaml entry {s['index']}) holds "
                             "x req/s for y, shorter than one request interval (z) -- it will fire no requests at all")
            if s["below_wake_period"]:
                lines.append(f"profile-runner: warning: stage {s['index']} (trace.yaml entry {s['index']}) lasts y, "
                             "shorter than the generator's 100ms wake period -- its rate may never take effect, "
                             "and the preceding stage's rate may run instead")
            if composed and s.get("below_composed_floor"):
                lines.append(f"profile-runner: warning: stage {s['index']} (trace.yaml entry {s['index']}) holds "
                             "x req/s for y, which clears one request interval (z) but not that plus the preceding "
                             "stage's 100ms wake period -- the pacer's epoch restarts only on its next wake-up, so "
                             "this stage may fire no requests at all (measured, Story 10/CAP-9)")
        return "\n".join(lines) + "\n"

    def test_matching_counts_pass(self):
        with tempfile.TemporaryDirectory() as tmp:
            run = os.path.join(tmp, "agree")
            manifest, _ = write_run(run)
            with open(os.path.join(run, "profile-runner.log"), "w") as f:
                f.write(self.log_for(manifest))
            report = ar.analyse(run)
            self.assertTrue(report["floor_agreement"]["agrees"])
            self.assertIn("floor agreement", names(ar.rows(report), "PASS"))

    def test_a_disagreement_is_a_failure_not_a_note(self):
        with tempfile.TemporaryDirectory() as tmp:
            run = os.path.join(tmp, "disagree")
            manifest, _ = write_run(run)
            text = self.log_for(manifest).splitlines()
            # Drop one wake-period warning: the runner saw one fewer
            # sub-wake stage than the manifest labels.
            text = [l for i, l in enumerate(text)
                    if not (l.find("wake period") > 0 and i == next(
                        j for j, x in enumerate(text) if "wake period" in x))]
            with open(os.path.join(run, "profile-runner.log"), "w") as f:
                f.write("\n".join(text) + "\n")
            report = ar.analyse(run)
            self.assertFalse(report["floor_agreement"]["agrees"])
            self.assertIn("floor agreement", names(ar.rows(report), "FAIL"))

    def test_the_composed_floor_is_cross_checked_when_the_log_has_it(self):
        stages = TheComposedFloorIsCarvedOutOfTheSoundSet.STAGES
        with tempfile.TemporaryDirectory() as tmp:
            run = os.path.join(tmp, "composed-agree")
            manifest, _ = write_run(run, stages=stages)
            with open(os.path.join(run, "profile-runner.log"), "w") as f:
                f.write(self.log_for(manifest))
            report = ar.analyse(run)
            fa = report["floor_agreement"]
            self.assertEqual(fa["expected"]["below_composed_floor"], 1)
            self.assertEqual(fa["warned"]["below_composed_floor"], 1)
            self.assertTrue(fa["composed_floor_agrees"])
            self.assertFalse(fa["composed_floor_unverifiable"])
            self.assertIn("floor agreement (composed)", names(ar.rows(report), "PASS"))

    def test_a_log_predating_the_warning_is_unverifiable_not_agreeing(self):
        # The retained run's own case: 336 floor-1 lines, zero floor-3
        # lines, because the log was captured before that warning existed.
        # Reporting `agrees` there would claim an independent reading the
        # log cannot supply.
        stages = TheComposedFloorIsCarvedOutOfTheSoundSet.STAGES
        with tempfile.TemporaryDirectory() as tmp:
            run = os.path.join(tmp, "composed-old-log")
            manifest, _ = write_run(run, stages=stages)
            with open(os.path.join(run, "profile-runner.log"), "w") as f:
                f.write(self.log_for(manifest, composed=False))
            report = ar.analyse(run)
            fa = report["floor_agreement"]
            self.assertTrue(fa["documented_floors_agree"])
            self.assertTrue(fa["composed_floor_unverifiable"])
            self.assertFalse(fa["composed_floor_agrees"])
            self.assertFalse(fa["agrees"], "an unverified half must not read as agreement")
            rows_out = ar.rows(report)
            self.assertIn("floor agreement (composed)", names(rows_out, "WARN"))
            self.assertIn("rests on manifest.json alone",
                          " ".join(detail(rows_out, "floor agreement (composed)")))

    def test_a_composed_floor_disagreement_fails(self):
        stages = TheComposedFloorIsCarvedOutOfTheSoundSet.STAGES
        with tempfile.TemporaryDirectory() as tmp:
            run = os.path.join(tmp, "composed-disagree")
            manifest, _ = write_run(run, stages=stages)
            # Two composed-floor lines where the manifest labels one: not
            # "predates the warning", a genuine disagreement.
            extra = [l for l in self.log_for(manifest).splitlines() if "but not that plus" in l]
            with open(os.path.join(run, "profile-runner.log"), "w") as f:
                f.write(self.log_for(manifest) + extra[0] + "\n")
            report = ar.analyse(run)
            self.assertFalse(report["floor_agreement"]["composed_floor_agrees"])
            self.assertFalse(report["floor_agreement"]["composed_floor_unverifiable"])
            self.assertIn("floor agreement (composed)", names(ar.rows(report), "FAIL"))

    def test_a_trace_with_no_composed_stage_has_nothing_to_cross_check(self):
        with tempfile.TemporaryDirectory() as tmp:
            run = os.path.join(tmp, "composed-none")
            manifest, _ = write_run(run)
            with open(os.path.join(run, "profile-runner.log"), "w") as f:
                f.write(self.log_for(manifest))
            report = ar.analyse(run)
            self.assertEqual(report["floor_agreement"]["expected"]["below_composed_floor"], 0)
            self.assertTrue(report["floor_agreement"]["agrees"])
            self.assertIn("floor agreement (composed)", names(ar.rows(report), "INFO"))

    def test_a_missing_log_is_a_warning_not_a_silent_pass(self):
        with tempfile.TemporaryDirectory() as tmp:
            run = os.path.join(tmp, "no-log")
            write_run(run)
            report = ar.analyse(run)
            self.assertFalse(report["floor_agreement"]["available"])
            self.assertIn("floor agreement", names(ar.rows(report), "WARN"))


class TheEpochWindowOffsetIsModelledNotAsserted(unittest.TestCase):
    """The live run showed `achieved_rate` under-reporting a short stage by
    up to `rate * 100ms` requests whenever the PREVIOUS stage was slow,
    because `SetRate` resets the achieved-rate window immediately while
    `run()`'s pacer only restarts its epoch on its next wake-up -- still
    ticking at the previous rate's wake period. The tool reports that as a
    hypothesis with a predicted magnitude, so the raw spread is not read as
    the generator missing its rate. These tests pin the prediction."""

    def test_wake_period_matches_the_generators_clamp(self):
        # workloadgen's minWakePeriod/maxWakePeriod: [1ms, 100ms].
        self.assertAlmostEqual(ar.wake_period(1.0), 0.1)        # clamped high
        self.assertAlmostEqual(ar.wake_period(0.5), 0.1)        # clamped high
        self.assertAlmostEqual(ar.wake_period(20.0), 0.05)      # inside
        self.assertAlmostEqual(ar.wake_period(5000.0), 0.001)   # clamped low

    def test_the_prediction_is_the_rate_times_the_previous_wake_period(self):
        # A 140 req/s stage after a 1.1 req/s one: the pacer's ticker is
        # still on a 100ms period, so up to 14 requests are not yet due
        # while the window has already been open for the whole stage. This
        # is the worst case the live run actually produced.
        self.assertAlmostEqual(140.0 * ar.wake_period(1.1), 14.0, places=6)

    def test_the_offset_is_reported_as_a_hypothesis_with_a_magnitude(self):
        with tempfile.TemporaryDirectory() as tmp:
            run = os.path.join(tmp, "offset")
            write_run(run)
            f2 = ar.analyse(run)["figures"]["achieved_rate"]
            eo = f2["epoch_offset"]
            self.assertIn("HYPOTHESIS", eo["mechanism"])
            self.assertIsNotNone(eo["predicted_requests"])
            self.assertIsNotNone(eo["ratio_corrected"])
            # The fixture's artifact reports each stage's configured rate
            # exactly, so there is no shortfall for the model to explain --
            # which is the right answer, not a missing figure.
            if eo["observed_over_predicted"]:
                self.assertLess(abs(eo["observed_over_predicted"]["median"]), 0.05)

    def test_the_raw_series_stays_the_figure_of_record(self):
        with tempfile.TemporaryDirectory() as tmp:
            run = os.path.join(tmp, "offset-rows")
            write_run(run)
            rows_out = ar.rows(ar.analyse(run))
            text = " ".join(detail(rows_out, "figure 2 offset-corrected ratio"))
            self.assertIn("RAW series above is the figure of record", text)


class TheRetainedRunIsReadable(unittest.TestCase):
    """The story's deliverable is the recorded run. It has to stay
    analysable by the committed tools -- that is what makes it citable."""

    @staticmethod
    def retained():
        root = os.path.join(HERE, "runs")
        if not os.path.isdir(root):
            return []
        return [os.path.join(root, d) for d in sorted(os.listdir(root))
                if os.path.isdir(os.path.join(root, d))
                and os.path.exists(os.path.join(root, d, "manifest.json"))]

    def test_at_least_one_run_is_retained(self):
        self.assertTrue(self.retained(), "no run is retained under runs/: CAP-9's deliverable is the run")

    def test_every_retained_run_analyses_without_a_failure(self):
        for run in self.retained():
            with self.subTest(run=os.path.basename(run)):
                report = ar.analyse(run)
                rows_out = ar.rows(report)   # must return rows, never raise
                self.assertTrue(rows_out)
                self.assertEqual(names(rows_out, "FAIL"), set(),
                                 f"{os.path.basename(run)} no longer reads as a measurement")
                for key in ("stage_timing", "achieved_rate", "rate_change_latency"):
                    self.assertTrue(report["figures"][key]["available"],
                                    f"{key} is not available on the retained run")


class TheServedLoadFloorIsStraddled(unittest.TestCase):
    """Epic-8 retrospective F-20: this is the only one of the three
    served-load copies whose floor was pinned by value
    (`test_the_served_load_rule_passes_a_live_path` asserts it), but no
    test sat near the boundary -- the live path reads above 0.8 and the
    dead one near zero. These two cells close the interval.

    The share here is a COUNT RATIO: served request counts over the
    manifest's expected counts across the replay window. Scaling every
    `request_count` by a constant scales the first-to-last delta, and
    therefore the share, by exactly that constant -- so the target share is
    reached by measuring the fixture's own share first and rescaling to it,
    rather than by hard-coding a counter value that a fixture change would
    silently invalidate.
    """

    SAMPLES = "scaleout-samples-frontend-20261030T120000Z.jsonl"

    def _share_scaled_to(self, target):
        with tempfile.TemporaryDirectory() as tmp:
            run = os.path.join(tmp, "straddle")
            write_run(run, stages=fixture_stages())
            base = ar.analyse(run)["served_load"]
            self.assertTrue(base["available"], "the fixture must produce a readable share")
            factor = target / base["share"]

            path = os.path.join(run, self.SAMPLES)
            with open(path) as f:
                rows = [json.loads(l) for l in f if l.strip()]
            for row in rows:
                row["request_count"] = float(row["request_count"]) * factor
            with open(path, "w") as f:
                for row in rows:
                    f.write(json.dumps(row) + "\n")

            sl = ar.analyse(run)["served_load"]
            self.assertAlmostEqual(sl["share"], target, places=6,
                                   msg="rescaling must land the share on the target exactly")
            return sl

    def test_just_below_the_floor_fails(self):
        self.assertFalse(self._share_scaled_to(0.49)["passes"])

    def test_just_above_the_floor_passes(self):
        self.assertTrue(self._share_scaled_to(0.51)["passes"])


class StampedSampleRowsAreTolerated(unittest.TestCase):
    """`SampleRow.RoundIndex` was added for the Go report's round recovery
    (epic-8 retrospective F-11 / F-9). These tools read sample rows by key,
    so an unknown key is ignored -- but no fixture here had ever carried
    one, so that was reasoning rather than verification. This hands
    `analyse-run.py` a fully stamped recording and requires the figures to
    be identical to the unstamped reading.

    `analyse-run.py` does NOT group on the index (it has its own tick
    rule); that gap is recorded as deferred follow-up work. This test only
    pins that the new field breaks nothing.
    """

    def test_stamping_every_row_changes_no_figure(self):
        with tempfile.TemporaryDirectory() as tmp:
            plain = os.path.join(tmp, "plain")
            stamped = os.path.join(tmp, "stamped")
            stages = fixture_stages()
            write_run(plain, stages=stages)
            write_run(stamped, stages=stages)

            path = os.path.join(stamped, "scaleout-samples-frontend-20261030T120000Z.jsonl")
            with open(path) as f:
                rows = [json.loads(l) for l in f if l.strip()]
            # One pod per tick in this fixture, so one row is one tick.
            for i, row in enumerate(rows):
                row["round_index"] = i + 1
            with open(path, "w") as f:
                for row in rows:
                    f.write(json.dumps(row) + "\n")

            before = ar.analyse(plain)
            after = ar.analyse(stamped)
            self.assertEqual(names(ar.rows(after), "FAIL"), names(ar.rows(before), "FAIL"))
            self.assertEqual(after["served_load"]["share"], before["served_load"]["share"])
            self.assertEqual(after["served_load"]["passes"], before["served_load"]["passes"])


if __name__ == "__main__":
    unittest.main(verbosity=2)
