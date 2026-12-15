#!/usr/bin/env python3
"""Golden tests for the section 6 probe's analysis tool.

WHY THIS FILE EXISTS. `analyse-probe.py` decides which probe runs are
measurements and what figure F4 may quote, exactly as
`calibration/check-run.py` decides which calibration runs are citable and
therefore which Helm presets ship. Story 8.7 shipped those tools with no
test of any kind, and a late review found a crash on 16 of the 48 retained
runs and two tools disagreeing by 535s about the same run. A figure in a
paper with a 1 Dec deadline cannot carry that risk, so the tool is inside
`make verify` from the first commit.

WHAT IT PINS. One boundary case per refusal in the spec's I/O matrix, the
one case that must NOT be a refusal (an arm where the HPA never scaled is a
datum), the two numeric floors with a behavioural case either side, the
matrix-level comparability rules, and the agreement between the committed
profile and `run-probe.sh`'s own defaults -- which is the one place where
the recorder's window and the load profile can drift apart silently.

The fixtures are synthesised in a tempdir rather than taken from committed
runs: a boundary case has to be exactly at the boundary, and no cluster run
lands there on request. The run shape they synthesise is the real one -- the
two JSONL files `cmd/scaleout-recorder` writes, `cmd/profile-runner`'s
results artifact, and `run-probe.sh`'s run.json.

Run directly, or through `make check-probe` from Benchmark/.
"""
import importlib.util
import json
import os
import re
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))


def _load(name, path):
    spec = importlib.util.spec_from_file_location(name, os.path.join(HERE, path))
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


ap = _load("ap", "analyse-probe.py")

#: The shape of a clean run, as flat numbers so each test can move exactly
#: one of them. Chosen to sit comfortably inside every rule so that a FAIL
#: in any test is attributable to that test's own change.
OFFERED = 400.0
PRE_ROLL = 90
#: The recorder's own derivation window, from `calibration/thresholds/go.yaml`.
#: The sample-derived figures begin one of these AFTER the step, because for
#: that long each of them still has part of the previous rung inside it.
THRESHOLDS_WINDOW = 60
REF_RATE = 210.0          # per reference pod: two of them sum to 1.05 x offered,
                          # the fan-out ratio the citable calibration runs show
WARM_SRPC = 3500.0        # served-rate-per-CPU of a warm pod
WARM_P95 = 4.75           # inside metricsmw's first histogram bucket, as measured
#: The newcomer appears well after the straddle, as it does in a real run:
#: the step fires the HPA, which takes a sync period to react, and the pod it
#: adds then takes seconds to reach Ready.
NEWCOMER_READY = 180.0
NEWCOMER_WARM = 210.0
LAST_ROUND = 260
#: The rounds a figure is computed over: from one window after the step to
#: the end of the recording.
FIGURE_ROUNDS = LAST_ROUND - (PRE_ROLL + THRESHOLDS_WINDOW) + 1


def _sample(pod, rnd, t, served_rate, srpc, p95, cumulative, **over):
    row = {
        "ts": f"2026-11-22T00:{int(t) // 60:02d}:{int(t) % 60:02d}Z",
        "service": "catalog", "pod": pod, "seconds_since_start": float(t),
        "round_index": rnd, "request_count": cumulative, "cpu_seconds": t * 0.06,
        "served_rate": served_rate, "cpu_cores": 0.06,
        "served_rate_per_cpu": srpc, "p95_latency_ms": p95,
        "stage": "warm", "source": "measured",
    }
    row.update(over)
    return row


def build_run(root, run_id="20261122T000000Z-off-r1", **meta_over):
    """A synthetic clean run directory: every rule passes, the HPA scaled
    2 -> 3, and the newcomer's Ready-to-warmed gap is exactly 30s.

    `meta_over` patches run.json, which is how most refusal cases are
    expressed -- the refusals the harness records are facts about the run,
    not shapes of the series.
    """
    run = os.path.join(root, run_id)
    os.makedirs(run)
    samples, events = [], []
    # Both reference pods are Ready before the window, so the recorder
    # seeds them warm and they become the median authority the newcomer is
    # judged against (Finding 7).
    for pod in ("catalog-ref1", "catalog-ref2"):
        events.append({"ts": "2026-11-22T00:00:00Z", "service": "catalog", "pod": pod,
                       "event": "warm-at-start", "stage": "warm",
                       "source": "assumed-pre-window", "seconds_since_start": 0.0,
                       "timestamp_resolution_seconds": 1.0})
    events += [
        {"event": "created", "pod": "catalog-new", "service": "catalog",
         "ts": "2026-11-22T00:01:55Z", "stage": "starting", "source": "measured",
         "seconds_since_start": 115.0, "timestamp_resolution_seconds": 1.0},
        {"event": "ready", "pod": "catalog-new", "service": "catalog",
         "ts": "2026-11-22T00:02:00Z", "stage": "ready-warming", "source": "measured",
         "seconds_since_start": NEWCOMER_READY, "timestamp_resolution_seconds": 1.0},
        {"event": "warmed", "pod": "catalog-new", "service": "catalog",
         "ts": "2026-11-22T00:02:30Z", "stage": "warm", "source": "measured",
         "seconds_since_start": NEWCOMER_WARM, "timestamp_resolution_seconds": 1.0,
         "authority": "median-warm-pod", "ref_p95_latency_ms": WARM_P95,
         "ref_served_rate_per_cpu": WARM_SRPC,
         "detail": "served-rate-per-CPU 3500.0 >= 3330.0, held for 30 round(s)"},
    ]
    for rnd in range(1, LAST_ROUND + 1):
        t = float(rnd)
        # The newcomer takes a share once it is Ready; the reference pods
        # give up exactly that share, so the aggregate is one number for
        # the whole window and only the tests that mean to move it do.
        share = 0.0 if t < NEWCOMER_READY else 60.0
        for pod in ("catalog-ref1", "catalog-ref2"):
            rate = REF_RATE - share / 2.0
            samples.append(_sample(pod, rnd, t, rate, WARM_SRPC, WARM_P95, rate * t))
        if t >= NEWCOMER_READY:
            srpc = WARM_SRPC if t >= NEWCOMER_WARM else WARM_SRPC * 0.3
            samples.append(_sample("catalog-new", rnd, t, share, srpc, WARM_P95,
                                   share * (t - NEWCOMER_READY)))

    stamp = "catalog-20261122T000000Z"
    with open(os.path.join(run, f"scaleout-samples-{stamp}.jsonl"), "w") as f:
        for r in samples:
            f.write(json.dumps(r) + "\n")
    with open(os.path.join(run, f"scaleout-events-{stamp}.jsonl"), "w") as f:
        for r in events:
            f.write(json.dumps(r) + "\n")
    with open(os.path.join(run, f"profile-result-{run_id}.json"), "w") as f:
        json.dump({"profile_files": ["probe/profiles/discriminating-probe.yaml"],
                   "stages": [
                       {"configured_rate": 100.0, "achieved_rate": 99.9,
                        "start_time": "2026-11-21T23:55:00Z", "end_time": "2026-11-21T23:55:45Z"},
                       {"configured_rate": 200.0, "achieved_rate": 199.8,
                        "start_time": "2026-11-21T23:55:45Z", "end_time": "2026-11-21T23:56:30Z"},
                       {"configured_rate": 300.0, "achieved_rate": 299.7,
                        "start_time": "2026-11-21T23:56:30Z", "end_time": "2026-11-21T23:58:00Z"},
                       {"configured_rate": 400.0, "achieved_rate": 399.4,
                        "start_time": "2026-11-21T23:58:00Z", "end_time": "2026-11-22T00:11:00Z"},
                       {"configured_rate": 400.0, "achieved_rate": 399.1,
                        "start_time": "2026-11-22T00:11:00Z", "end_time": "2026-11-22T00:11:30Z"},
                   ]}, f)

    meta = {
        "run_id": run_id, "arm": "off", "repeat": 1, "service": "catalog",
        "preset_file": "presets/off.yaml", "preset_sha256": "a" * 64,
        "values_file": "probe/values/hpa-catalog.yaml", "values_sha256": "b" * 64,
        "apparatus_file": "probe/values/probe-apparatus.yaml",
        "apparatus_sha256": "f" * 64,
        "profile_file": "probe/profiles/discriminating-probe.yaml",
        "profile_sha256": "c" * 64,
        "thresholds_file": "calibration/thresholds/go.yaml",
        "thresholds_sha256": "d" * 64,
        "offered_rate": OFFERED, "measurement_stage_index": 4,
        "pre_measurement_seconds": 180, "measurement_seconds": 780,
        "pre_roll_seconds": PRE_ROLL,
        "thresholds_window_seconds": THRESHOLDS_WINDOW,
        "record_seconds": 870, "settle_seconds": 45,
        "interval": "1s",
        "hpa": {"name": "catalog", "scale_target_ref": "Deployment/catalog",
                "min_replicas": 2, "max_replicas": 3,
                "target_cpu_utilization_percentage": 20, "spec": {}},
        "image": "cloudbench/catalog:dev", "image_digest": "sha256:deadbeef",
        "cpu_request": "250m", "cpu_limit": "250m",
        "liveness_probe": {"initialDelaySeconds": 180, "failureThreshold": 6},
        "readiness_probe": {"initialDelaySeconds": 2, "failureThreshold": 3},
        "container_args": ["--addr", ":8080"],
        "declared_slo": {"latency_p99_ms": 150.0, "error_rate_max": 0.01},
        "replicas_at_record_start": 2, "replicas_at_record_end": 3,
        "restarts_before_record": 0, "restarts_after_record": 0,
        "autoscaler_owned": {"setAt": "2026-11-22T00:00:00Z"},
        "operator_scale_refused": True,
        "operator_scale_detail": "control-plane returned 409 autoscaler_owned: scale ...",
        "replicas_before_operator_scale": 3, "replicas_after_operator_scale": 3,
        "conditions": "probe-s6,arm-off,rate-400", "reset_skipped": False,
        "reset_exit": 0, "started_at": "2026-11-21T23:55:00Z",
        "ended_at": "2026-11-22T00:11:00Z",
        "measurement_started_at": "2026-11-21T23:58:00Z",
        "achieved_rate_at_settle": 399.2, "runner_exit": 0, "recorder_exit": 0,
        "refusal": None,
    }
    meta.update(meta_over)
    with open(os.path.join(run, "run.json"), "w") as f:
        json.dump(meta, f)
    return run


def levels(rows, level):
    return {name for lvl, name, _ in rows if lvl == level}


class ACleanRunIsAMeasurement(unittest.TestCase):
    """The baseline every refusal test moves one field away from. If this
    fails, no other test in this file means what it says."""

    def test_no_rule_fails(self):
        with tempfile.TemporaryDirectory() as tmp:
            report, rows = ap.analyse(build_run(tmp))
        self.assertEqual(levels(rows, "FAIL"), set(), "a clean run must pass every rule")
        self.assertTrue(report["is_measurement"])

    def test_the_three_figures_are_reported(self):
        with tempfile.TemporaryDirectory() as tmp:
            report, _ = ap.analyse(build_run(tmp))
        # The gap is Ready -> warm FOR THE POD, not the warmed row's
        # seconds_since_start: that is measured from the recording's start
        # and carries the whole pre-roll as an offset. Getting this wrong
        # overstated every figure in one calibration run set by the window
        # length, so it is asserted as an exact number.
        self.assertAlmostEqual(report["ready_to_warmed_gap_seconds"],
                               NEWCOMER_WARM - NEWCOMER_READY, places=6)
        self.assertEqual(report["declared_slo_violation_seconds"], 0.0)
        self.assertEqual(report["served_rate_shortfall_seconds"], 0.0)
        self.assertTrue(report["hpa_scaled"])

    def test_the_window_excludes_the_pre_roll(self):
        # The pre-roll is a DIFFERENT offered rate -- it is the reference
        # window at the ladder's top rung -- so a figure quoted at the
        # measurement rate must not contain it.
        with tempfile.TemporaryDirectory() as tmp:
            report, _ = ap.analyse(build_run(tmp))
        self.assertEqual(report["window"]["rounds"], FIGURE_ROUNDS)
        self.assertEqual(report["window"]["starts_at_seconds"], PRE_ROLL + THRESHOLDS_WINDOW)
        self.assertEqual(report["window"]["grouping"], "round_index")


class EachRefusalInTheMatrixHasABoundaryCase(unittest.TestCase):
    """One case per row of the spec's I/O matrix. Each is a run that is
    clean except for the one state the row names."""

    def _fails(self, **over):
        with tempfile.TemporaryDirectory() as tmp:
            _, rows = ap.analyse(build_run(tmp, **over))
        return levels(rows, "FAIL")

    def test_rate_not_achieved_is_refused(self):
        # 0.95 x 400 = 380, so 379.9 is the first value below it.
        self.assertIn("rate", self._fails(achieved_rate_at_settle=379.9))

    def test_rate_just_above_the_bound_is_accepted(self):
        self.assertNotIn("rate", self._fails(achieved_rate_at_settle=380.1))

    def test_the_measurement_stage_s_own_achieved_rate_is_cross_checked(self):
        # run.json's settle reading is one instant; the results artifact
        # covers the whole stage, and a generator that fell behind after
        # the settle would pass the first check and fail this one.
        with tempfile.TemporaryDirectory() as tmp:
            run = build_run(tmp)
            path = [p for p in os.listdir(run) if p.startswith("profile-result-")][0]
            with open(os.path.join(run, path)) as f:
                res = json.load(f)
            res["stages"][3]["achieved_rate"] = 300.0
            with open(os.path.join(run, path), "w") as f:
                json.dump(res, f)
            _, rows = ap.analyse(run)
        self.assertIn("stage", levels(rows, "FAIL"))

    def test_fewer_than_two_warm_pods_is_refused_naming_the_confound(self):
        with tempfile.TemporaryDirectory() as tmp:
            run = build_run(tmp)
            path = [p for p in os.listdir(run) if p.startswith("scaleout-events-")][0]
            with open(os.path.join(run, path)) as f:
                rows_in = [json.loads(l) for l in f if l.strip()]
            kept = [r for r in rows_in
                    if not (r["event"] == "warm-at-start" and r["pod"] == "catalog-ref2")]
            with open(os.path.join(run, path), "w") as f:
                for r in kept:
                    f.write(json.dumps(r) + "\n")
            _, rows = ap.analyse(run)
        self.assertIn("seeding", levels(rows, "FAIL"))
        detail = [d for lvl, n, d in rows if n == "seeding" and lvl == "FAIL"][0]
        self.assertIn("warmBaseline", detail,
                      "the refusal has to name the AuthorityBaseline confound, "
                      "or a reader cannot tell why one warm pod is not enough")

    def test_an_absent_hpa_is_refused(self):
        self.assertIn("hpa", self._fails(hpa={}))

    def test_an_hpa_floor_below_the_median_authority_is_refused(self):
        self.assertIn("hpa", self._fails(hpa={
            "name": "catalog", "scale_target_ref": "Deployment/catalog",
            "min_replicas": 1, "max_replicas": 3,
            "target_cpu_utilization_percentage": 20}))

    def test_a_restart_inside_the_window_is_refused(self):
        self.assertIn("restarts", self._fails(restarts_after_record=1))

    def test_an_absent_restart_count_is_not_a_count_of_zero(self):
        # check-run.py was bought this by three runs that predate the
        # field and recorded it as null; a .get(k, 0) read them as clean.
        self.assertIn("restarts", self._fails(restarts_after_record=None))

    def test_a_skipped_reset_is_refused(self):
        self.assertIn("reset", self._fails(reset_skipped=True))

    def test_a_refusal_recorded_by_the_harness_is_carried_forward(self):
        self.assertIn("refused", self._fails(refusal="the generator achieved only 12.0 of 400 req/s"))

    def test_an_unrefused_operator_scale_is_refused(self):
        # If an operator scale() would have succeeded inside the window,
        # the replica series is not the autoscaler's alone -- which is the
        # whole basis for attributing it to the HPA.
        self.assertIn("autoscaler-owned", self._fails(operator_scale_refused=False))
        self.assertIn("autoscaler-owned", self._fails(operator_scale_refused=None))

    def test_a_latch_under_the_stored_baseline_is_refused(self):
        with tempfile.TemporaryDirectory() as tmp:
            run = build_run(tmp)
            path = [p for p in os.listdir(run) if p.startswith("scaleout-events-")][0]
            with open(os.path.join(run, path)) as f:
                rows_in = [json.loads(l) for l in f if l.strip()]
            for r in rows_in:
                if r["event"] == "warmed":
                    r["authority"] = "supplied-baseline"
            with open(os.path.join(run, path), "w") as f:
                for r in rows_in:
                    f.write(json.dumps(r) + "\n")
            _, rows = ap.analyse(run)
        self.assertIn("authority", levels(rows, "FAIL"))

    def test_a_truncated_recording_is_refused(self):
        self.assertIn("exits", self._fails(recorder_exit=1))

    def test_a_missing_run_json_is_refused_rather_than_crashing(self):
        with tempfile.TemporaryDirectory() as tmp:
            run = build_run(tmp)
            os.remove(os.path.join(run, "run.json"))
            report, rows = ap.analyse(run)
        self.assertIn("artifacts", levels(rows, "FAIL"))
        self.assertFalse(report["is_measurement"])

    def test_two_recordings_in_one_directory_are_refused(self):
        # Taking glob[0] would pick one silently. It happens for real: a
        # re-run into an existing run id leaves two pairs behind.
        with tempfile.TemporaryDirectory() as tmp:
            run = build_run(tmp)
            with open(os.path.join(run, "scaleout-samples-catalog-20261122T999999Z.jsonl"), "w") as f:
                f.write("{}\n")
            _, rows = ap.analyse(run)
        self.assertIn("artifacts", levels(rows, "FAIL"))


class AnArmWhereTheHpaNeverScaledIsADatum(unittest.TestCase):
    """The one matrix row that is NOT a refusal. An HPA that stayed under
    target all run is what that arm produced, and section 6 has to be able
    to report it -- so the run stays a measurement and loses only the one
    figure that needs a newcomer."""

    def _no_scale_run(self, tmp):
        run = build_run(tmp, replicas_at_record_end=2)
        path = [p for p in os.listdir(run) if p.startswith("scaleout-events-")][0]
        with open(os.path.join(run, path)) as f:
            rows_in = [json.loads(l) for l in f if l.strip()]
        kept = [r for r in rows_in if r["pod"] != "catalog-new"]
        with open(os.path.join(run, path), "w") as f:
            for r in kept:
                f.write(json.dumps(r) + "\n")
        spath = [p for p in os.listdir(run) if p.startswith("scaleout-samples-")][0]
        with open(os.path.join(run, spath)) as f:
            srows = [json.loads(l) for l in f if l.strip()]
        kept_s = [r for r in srows if r["pod"] != "catalog-new"]
        # The two pods carry the whole rate when there is no third.
        for r in kept_s:
            r["served_rate"] = OFFERED * 1.05 / 2.0
            r["request_count"] = r["served_rate"] * r["seconds_since_start"]
        with open(os.path.join(run, spath), "w") as f:
            for r in kept_s:
                f.write(json.dumps(r) + "\n")
        return run

    def test_it_is_still_a_measurement(self):
        with tempfile.TemporaryDirectory() as tmp:
            report, rows = ap.analyse(self._no_scale_run(tmp))
        self.assertEqual(levels(rows, "FAIL"), set(),
                         "an HPA that never scaled is a datum, not a failed run")
        self.assertTrue(report["is_measurement"])
        self.assertFalse(report["hpa_scaled"])
        self.assertIsNone(report["ready_to_warmed_gap_seconds"])
        self.assertIn("hpa scaled", levels(rows, "INFO"))

    def test_the_arm_aggregate_names_it_instead_of_dropping_it(self):
        with tempfile.TemporaryDirectory() as tmp:
            report, _ = ap.analyse(self._no_scale_run(tmp))
        m = ap.matrix([report])
        self.assertEqual(m["arms"]["off"]["runs_without_a_scale"], [report["run"]])
        self.assertEqual(m["arms"]["off"]["ready_to_warmed_gap_seconds"]["n"], 0)


class TheTwoFloorsArePinned(unittest.TestCase):
    """Epic-8 retrospective F-20: `check-run.py` passed its whole suite
    with its served-load floor set to 0.05 and again at 0.9, because no
    test sat anywhere near it. Each floor here gets one assertion on its
    value and one behavioural case either side."""

    def _shortfall_at(self, served_fraction):
        """A window whose aggregate served rate is exactly
        `served_fraction` of the offered rate, for its whole length."""
        with tempfile.TemporaryDirectory() as tmp:
            run = build_run(tmp)
            path = [p for p in os.listdir(run) if p.startswith("scaleout-samples-")][0]
            with open(os.path.join(run, path)) as f:
                rows_in = [json.loads(l) for l in f if l.strip()]
            by_round = {}
            for r in rows_in:
                by_round.setdefault(r["round_index"], []).append(r)
            for rows_of_round in by_round.values():
                each = OFFERED * served_fraction / len(rows_of_round)
                for r in rows_of_round:
                    r["served_rate"] = each
                    r["request_count"] = each * r["seconds_since_start"]
            with open(os.path.join(run, path), "w") as f:
                for r in rows_in:
                    f.write(json.dumps(r) + "\n")
            report, rows = ap.analyse(run)
        return report, rows

    def test_the_shortfall_epsilon_is_the_projects_own_figure(self):
        self.assertEqual(ap.SHORTFALL_EPSILON, 0.05,
                         "0.05 is the tolerance run-calibration.sh and the thresholds "
                         "artifacts already use; a second, different one here would be a "
                         "number nobody chose")

    def test_just_inside_the_epsilon_is_not_a_shortfall(self):
        report, _ = self._shortfall_at(0.96)
        self.assertEqual(report["served_rate_shortfall_seconds"], 0.0)

    def test_just_outside_the_epsilon_is_a_shortfall_for_the_whole_window(self):
        report, _ = self._shortfall_at(0.94)
        self.assertAlmostEqual(report["served_rate_shortfall_seconds"],
                               float(FIGURE_ROUNDS), places=6)
        self.assertGreater(report["served_rate_shortfall_requests"], 0.0)

    @staticmethod
    def _run_at_served_share(root, share, offered=OFFERED):
        """A minimal run directory whose served-load share is exactly
        `share`.

        Deliberately skeletal, the way `test_calibration.py` builds its
        own rule-6 fixture: the rule reads each pod's whole-window average
        rate -- first-to-last `request_count` delta over first-to-last
        elapsed time -- so two rows a known distance apart set the quantity
        exactly, while the full fixture cannot, because its pod set changes
        mid-window and a pod present for part of it contributes its own
        span average (which is why rule 6's values sit above 1 on sound
        runs). Every other rule is free to fail on a run this thin, so the
        assertion reads the NAMED row rather than the FAIL set.
        """
        run = os.path.join(root, "served-share-%s" % share)
        os.makedirs(run)
        span = 100.0
        stamp = "catalog-20261122T000000Z"
        rows = [
            {"ts": "t0", "service": "catalog", "pod": "catalog-1",
             "seconds_since_start": 0.0, "round_index": 1, "request_count": 0.0,
             "cpu_seconds": 0.0, "served_rate": share * offered,
             "served_rate_per_cpu": WARM_SRPC, "p95_latency_ms": WARM_P95},
            {"ts": "t1", "service": "catalog", "pod": "catalog-1",
             "seconds_since_start": span, "round_index": 2,
             "request_count": share * offered * span, "cpu_seconds": 6.0,
             "served_rate": share * offered,
             "served_rate_per_cpu": WARM_SRPC, "p95_latency_ms": WARM_P95},
        ]
        with open(os.path.join(run, f"scaleout-samples-{stamp}.jsonl"), "w") as f:
            for r in rows:
                f.write(json.dumps(r) + "\n")
        with open(os.path.join(run, f"scaleout-events-{stamp}.jsonl"), "w") as f:
            f.write(json.dumps({"event": "ready", "pod": "catalog-1",
                                "service": "catalog", "seconds_since_start": 0.0}) + "\n")
        with open(os.path.join(run, "run.json"), "w") as f:
            # pre_roll 0 so both rows fall inside the measurement window.
            json.dump({"offered_rate": offered, "pre_roll_seconds": 0,
                       "achieved_rate_at_settle": offered}, f)
        return run

    def _served_load_level(self, share):
        with tempfile.TemporaryDirectory() as tmp:
            _, rows = ap.analyse(self._run_at_served_share(tmp, share))
        found = [(lvl, msg) for lvl, name, msg in rows if name == "served load"]
        self.assertEqual(len(found), 1, "the served-load rule must report exactly one row")
        return found[0][0]

    def test_the_served_load_floor_is_the_calibrated_value(self):
        self.assertEqual(ap.SERVED_LOAD_FLOOR, 0.5,
                         "the floor was calibrated on the sum of per-pod whole-run average "
                         "rates over sixteen citable calibration runs; moving it re-decides "
                         "which runs are measurements")

    def test_just_below_the_served_load_floor_is_refused(self):
        self.assertEqual(self._served_load_level(0.49), "FAIL")

    def test_just_above_the_served_load_floor_passes_that_rule(self):
        self.assertEqual(self._served_load_level(0.51), "PASS")

    def test_a_dead_request_path_is_refused_on_the_full_fixture_too(self):
        # The skeletal fixture above pins the floor; this one shows the
        # rule still fires on a run of the real shape -- the collapsed
        # service rule 6 was bought by served 0.001 of its offered rate.
        _, rows = self._shortfall_at(0.001)
        self.assertIn("served load", levels(rows, "FAIL"))

    def test_the_post_latch_floor_rejects_a_false_latch(self):
        # Finding 10's own case: the pod latched warm for life and was
        # back at 0.18 of the reference long afterwards. Every other rule
        # passed that run.
        with tempfile.TemporaryDirectory() as tmp:
            run = build_run(tmp)
            path = [p for p in os.listdir(run) if p.startswith("scaleout-samples-")][0]
            with open(os.path.join(run, path)) as f:
                rows_in = [json.loads(l) for l in f if l.strip()]
            for r in rows_in:
                if r["pod"] == "catalog-new" and r["seconds_since_start"] > NEWCOMER_WARM + 5:
                    r["served_rate_per_cpu"] = WARM_SRPC * 0.18
            with open(os.path.join(run, path), "w") as f:
                for r in rows_in:
                    f.write(json.dumps(r) + "\n")
            _, rows = ap.analyse(run)
        self.assertIn("post-latch hold", levels(rows, "FAIL"))


class TheSloFigureIsReadAgainstTheDeclaration(unittest.TestCase):
    """The threshold has to come from the Metadata interface, or section 6
    stops being a claim about the contract and becomes a claim about a
    number this harness chose."""

    def test_a_p95_above_the_declared_threshold_is_counted(self):
        with tempfile.TemporaryDirectory() as tmp:
            run = build_run(tmp)
            path = [p for p in os.listdir(run) if p.startswith("scaleout-samples-")][0]
            with open(os.path.join(run, path)) as f:
                rows_in = [json.loads(l) for l in f if l.strip()]
            hit = 0
            for r in rows_in:
                if r["pod"] == "catalog-new" and NEWCOMER_READY <= r["seconds_since_start"] < NEWCOMER_WARM:
                    r["p95_latency_ms"] = 160.0
                    hit += 1
            with open(os.path.join(run, path), "w") as f:
                for r in rows_in:
                    f.write(json.dumps(r) + "\n")
            report, _ = ap.analyse(run)
        self.assertEqual(hit, int(NEWCOMER_WARM - NEWCOMER_READY))
        self.assertAlmostEqual(report["declared_slo_violation_seconds"], float(hit), places=6)

    def test_no_declared_slo_means_no_figure_rather_than_a_default(self):
        with tempfile.TemporaryDirectory() as tmp:
            report, _ = ap.analyse(build_run(tmp, declared_slo=None))
        self.assertIsNone(report["declared_slo_violation_seconds"])
        self.assertIn("Metadata interface",
                      report["figures"]["slo"]["reason"])

    def test_an_underivable_p95_is_not_counted_as_a_fast_response(self):
        # The recorder writes -1 for "not derivable at this tick". Reading
        # that as 0ms would turn an unreadable pod into a compliant one.
        with tempfile.TemporaryDirectory() as tmp:
            run = build_run(tmp)
            path = [p for p in os.listdir(run) if p.startswith("scaleout-samples-")][0]
            with open(os.path.join(run, path)) as f:
                rows_in = [json.loads(l) for l in f if l.strip()]
            for r in rows_in:
                if r["pod"] == "catalog-new":
                    r["p95_latency_ms"] = -1
            with open(os.path.join(run, path), "w") as f:
                for r in rows_in:
                    f.write(json.dumps(r) + "\n")
            report, _ = ap.analyse(run)
        self.assertGreater(report["figures"]["slo"]["unusable_seconds"], 0.0)


class TheMatrixRefusesIncomparableArms(unittest.TestCase):
    """The whole claim is that the arms differ by the preset alone. A
    matrix that cannot show that is not evidence for it."""

    def _two_arms(self, tmp, repeats=3, **jvm_over):
        reports = []
        for r in range(1, repeats + 1):
            reports.append(ap.analyse(build_run(tmp, run_id=f"off-r{r}", repeat=r))[0])
            over = {"arm": "jvm-like", "preset_file": "presets/jvm-like.yaml",
                    "preset_sha256": "e" * 64, "repeat": r}
            over.update(jvm_over)
            reports.append(ap.analyse(build_run(tmp, run_id=f"jvm-r{r}", **over))[0])
        return reports

    def test_a_clean_matrix_is_comparable(self):
        with tempfile.TemporaryDirectory() as tmp:
            m = ap.matrix(self._two_arms(tmp))
        self.assertTrue(m["comparable"], m["comparability"])
        self.assertEqual(m["comparability"], [])
        self.assertEqual(m["notes"], [])
        self.assertEqual(sorted(m["arms"]), ["jvm-like", "off"])
        for arm in m["arms"].values():
            self.assertEqual(arm["repeats"], 3)
            self.assertEqual(arm["ready_to_warmed_gap_seconds"]["n"], 3)

    def test_a_differing_image_digest_makes_the_arms_incomparable(self):
        with tempfile.TemporaryDirectory() as tmp:
            m = ap.matrix(self._two_arms(tmp, image_digest="sha256:cafe"))
        self.assertFalse(m["comparable"])
        self.assertTrue(any("image_digest" in n for n in m["comparability"]))

    def test_a_differing_hpa_target_makes_the_arms_incomparable(self):
        with tempfile.TemporaryDirectory() as tmp:
            m = ap.matrix(self._two_arms(tmp, hpa={
                "name": "catalog", "scale_target_ref": "Deployment/catalog",
                "min_replicas": 2, "max_replicas": 3,
                "target_cpu_utilization_percentage": 40}))
        self.assertFalse(m["comparable"])
        self.assertTrue(any("target_cpu_utilization_percentage" in n for n in m["comparability"]))

    def test_two_arms_running_the_same_preset_are_refused(self):
        # Otherwise two arms are one arm run twice, and any difference
        # between them is run-to-run noise with a label on it.
        with tempfile.TemporaryDirectory() as tmp:
            m = ap.matrix(self._two_arms(tmp, preset_sha256="a" * 64))
        self.assertFalse(m["comparable"])
        self.assertTrue(any("same preset" in n for n in m["comparability"]))

    def test_an_excluded_repeat_is_named_with_its_reason(self):
        with tempfile.TemporaryDirectory() as tmp:
            reports = self._two_arms(tmp)
            reports.append(ap.analyse(build_run(
                tmp, run_id="off-r4", repeat=4, restarts_after_record=2))[0])
            m = ap.matrix(reports)
        self.assertEqual([e["run"] for e in m["excluded"]], ["off-r4"])
        self.assertTrue(any("restarts_after_record = 2" in r for r in m["excluded"][0]["reasons"]))
        # And the excluded repeat must not be in the arm it was excluded from.
        self.assertEqual(m["arms"]["off"]["repeats"], 3)

    def test_too_few_repeats_is_a_loud_note_not_an_incomparability(self):
        # A pilot and a half-run matrix must still be analysable, or the
        # go/no-go check cannot use this tool.
        with tempfile.TemporaryDirectory() as tmp:
            m = ap.matrix(self._two_arms(tmp, repeats=1))
        self.assertTrue(m["comparable"])
        self.assertEqual(len(m["notes"]), 2)
        self.assertTrue(all("below the >= 3" in n for n in m["notes"]))


class TheFiguresStartOneWindowAfterTheStep(unittest.TestCase):
    """Measured on the first live pilot, and the reason this rule exists:
    the recorder derives `served_rate`, `cpu_cores` and `p95_latency_ms`
    over a TRAILING window, so for the first window after the step to the
    measurement rate each of them still has part of the previous rung
    inside it. The aggregate windowed served rate read exactly 300.0 req/s
    at the step and climbed smoothly from there -- so a shortfall detector
    started at the step flags the whole first window in every run of every
    arm alike, which is a constant offset dressed up as a measurement."""

    WINDOW = THRESHOLDS_WINDOW

    def _straddling_run(self, tmp, **over):
        """A run whose first WINDOW seconds after the step read the
        PREVIOUS rung's rate, exactly as the recorder's trailing window
        makes them."""
        run = build_run(tmp, **over)
        path = [p for p in os.listdir(run) if p.startswith("scaleout-samples-")][0]
        with open(os.path.join(run, path)) as f:
            rows_in = [json.loads(l) for l in f if l.strip()]
        by_round = {}
        for r in rows_in:
            by_round.setdefault(r["round_index"], []).append(r)
        for rows_of_round in by_round.values():
            t = rows_of_round[0]["seconds_since_start"]
            if PRE_ROLL <= t < PRE_ROLL + self.WINDOW:
                each = 300.0 / len(rows_of_round)   # the ladder's top rung
                for r in rows_of_round:
                    r["served_rate"] = each
        with open(os.path.join(run, path), "w") as f:
            for r in rows_in:
                f.write(json.dumps(r) + "\n")
        return run

    def test_the_straddle_is_excluded_when_the_run_records_the_window(self):
        with tempfile.TemporaryDirectory() as tmp:
            report, rows = ap.analyse(self._straddling_run(tmp))
        self.assertEqual(report["window"]["starts_at_seconds"], PRE_ROLL + self.WINDOW)
        self.assertEqual(report["served_rate_shortfall_seconds"], 0.0,
                         "the straddling rounds must not be counted as a shortfall")
        self.assertIsNone(report["window"]["start_note"])

    def test_without_the_window_the_straddle_is_counted_and_said_so(self):
        # The fallback must be loud: it is the figure a run recorded before
        # this field existed produces, and it reads high.
        with tempfile.TemporaryDirectory() as tmp:
            report, rows = ap.analyse(self._straddling_run(
                tmp, thresholds_window_seconds=None))
        self.assertEqual(report["window"]["starts_at_seconds"], PRE_ROLL)
        self.assertAlmostEqual(report["served_rate_shortfall_seconds"],
                               float(self.WINDOW), places=6)
        self.assertIn("thresholds_window_seconds", report["window"]["start_note"])
        self.assertIn("figure start", levels(rows, "INFO"))

    def test_settled_from_reproduces_the_excluded_figure_offline(self):
        # The whole point of retaining the raw JSONL: a run recorded
        # before the field existed must be re-readable without a new
        # cluster run.
        with tempfile.TemporaryDirectory() as tmp:
            run = self._straddling_run(tmp, thresholds_window_seconds=None)
            report, _ = ap.analyse(run, settled_from=self.WINDOW)
        self.assertEqual(report["window"]["starts_at_seconds"], PRE_ROLL + self.WINDOW)
        self.assertEqual(report["served_rate_shortfall_seconds"], 0.0)
        self.assertIn("--settled-from", report["window"]["start_note"])

    def test_the_run_window_must_outlast_the_straddle(self):
        with tempfile.TemporaryDirectory() as tmp:
            _, rows = ap.analyse(build_run(tmp, thresholds_window_seconds=LAST_ROUND))
        self.assertIn("window", levels(rows, "FAIL"))


class TheRoundGroupingHandlesStampedAndUnstampedRows(unittest.TestCase):
    """`round_index` is what the epic-8 round-recovery work added so a tick
    in which no pod was Ready is visible at all. Rows written before it
    decode to 0, and every recording committed before then is such rows."""

    def test_unstamped_rows_fall_back_to_the_write_order_rule(self):
        with tempfile.TemporaryDirectory() as tmp:
            run = build_run(tmp)
            path = [p for p in os.listdir(run) if p.startswith("scaleout-samples-")][0]
            with open(os.path.join(run, path)) as f:
                rows_in = [json.loads(l) for l in f if l.strip()]
            for r in rows_in:
                del r["round_index"]
            with open(os.path.join(run, path), "w") as f:
                for r in rows_in:
                    f.write(json.dumps(r) + "\n")
            report, rows = ap.analyse(run)
        self.assertEqual(report["window"]["grouping"], "write-order")
        self.assertEqual(levels(rows, "FAIL"), set())
        self.assertEqual(report["window"]["rounds"], FIGURE_ROUNDS)


class TheProfileAndTheScriptAgree(unittest.TestCase):
    """The committed profile and `run-probe.sh`'s own defaults are two
    statements of one schedule. If they drift, the recorder's window sits
    somewhere other than the measurement stage and every figure is quoted
    at the wrong offered rate -- silently, because nothing else would
    notice.

    Needs pyyaml, which this gate does not require (the same treatment
    `calibration/test_calibration.py` gives its own preset check)."""

    SCRIPT = os.path.join(HERE, "run-probe.sh")
    PROFILE = os.path.join(HERE, "profiles", "discriminating-probe.yaml")

    def _stages(self):
        try:
            import yaml
        except ImportError:
            self.skipTest("pyyaml not installed")
        with open(self.PROFILE) as f:
            doc = yaml.safe_load(f)
        out = []
        for i, entry in enumerate(doc["stages"], start=1):
            self.assertEqual(list(entry), ["hold"],
                             f"stage {i} is not a `hold`: a ramp's expanded sub-stages "
                             f"would put several rate changes inside a window this "
                             f"measurement reads as one offered rate")
            hold = entry["hold"]
            out.append((float(hold["rate"]), self._seconds(hold["duration"])))
        return out

    @staticmethod
    def _seconds(text):
        total, number = 0.0, ""
        for ch in str(text):
            if ch.isdigit() or ch == ".":
                number += ch
            else:
                total += float(number) * {"s": 1, "m": 60, "h": 3600}[ch]
                number = ""
        return total

    def _default(self, name):
        with open(self.SCRIPT) as f:
            src = f.read()
        hit = re.search(rf"^{name}=(\S+)$", src, re.MULTILINE)
        self.assertTrue(hit, f"run-probe.sh has no default for {name}")
        return hit.group(1)

    def test_the_measurement_stage_index_and_rate_match(self):
        stages = self._stages()
        idx = int(self._default("MEASUREMENT_STAGE"))
        self.assertLessEqual(idx, len(stages))
        self.assertEqual(stages[idx - 1][0], float(self._default("RATE")),
                         "the script's --rate default and the profile's measurement "
                         "stage disagree about the offered rate")

    def test_the_pre_measurement_and_measurement_totals_match(self):
        stages = self._stages()
        idx = int(self._default("MEASUREMENT_STAGE"))
        self.assertAlmostEqual(sum(d for _, d in stages[:idx - 1]),
                               float(self._default("PRE_MEASUREMENT")), places=6)
        self.assertAlmostEqual(stages[idx - 1][1],
                               float(self._default("MEASUREMENT")), places=6)

    def test_the_pre_roll_fits_inside_the_last_pre_measurement_stage(self):
        # Otherwise the reference window straddles a rate change, and the
        # median the newcomer is judged against is a median of two
        # different loads.
        stages = self._stages()
        idx = int(self._default("MEASUREMENT_STAGE"))
        self.assertLessEqual(float(self._default("PRE_ROLL")), stages[idx - 2][1])

    def test_the_pre_roll_is_at_least_the_thresholds_window(self):
        # The window is the longest smoothing applied to the reference, so
        # a pre-roll shorter than one does not deliver a settled reference.
        with open(os.path.join(HERE, "..", "calibration", "thresholds", "go.yaml")) as f:
            hit = re.search(r"^window:\s*(\S+)$", f.read(), re.MULTILINE)
        self.assertTrue(hit, "thresholds/go.yaml no longer states a window")
        self.assertGreaterEqual(float(self._default("PRE_ROLL")), self._seconds(hit.group(1)))

    def test_the_drain_outlasts_nothing_it_should_not(self):
        # The recorder stops at the end of the measurement stage, so there
        # must be at least one further stage at the SAME rate keeping load
        # flowing past the last sample.
        stages = self._stages()
        idx = int(self._default("MEASUREMENT_STAGE"))
        self.assertGreater(len(stages), idx, "the profile has no drain stage after the measurement")
        self.assertEqual(stages[idx][0], stages[idx - 1][0],
                         "the drain stage changes the rate, so the recorder's last "
                         "samples would see a different load")


class TheHarnessHoldsTheArmsIdentical(unittest.TestCase):
    """What `run-probe.sh` and the values overlay promise about the two
    arms, asserted against the files rather than against the prose."""

    def test_the_arm_is_a_closed_set_of_two(self):
        self.assertIn("off | jvm-like) PRESET=", self._code(),
                      "run-probe.sh must accept exactly the two arms section 6 compares")

    @staticmethod
    def _code():
        """run-probe.sh with its comments removed.

        The comments discuss the flags the script deliberately does NOT
        pass, so a plain substring search over the whole file matches the
        prose explaining an absence and reports it as a presence.
        """
        with open(os.path.join(HERE, "run-probe.sh")) as f:
            return "\n".join(l for l in f.read().splitlines()
                             if not l.lstrip().startswith("#"))

    def test_both_arms_get_the_same_values_overlay(self):
        src = self._code()
        self.assertIn('-f "$PRESET" -f "$APPARATUS"', src,
                      "the apparatus overlay must be applied to every arm, or the pods "
                      "differ between them")
        self.assertIn('-f "$PRESET" -f "$APPARATUS" -f "$HPA_VALUES"', src,
                      "phase two must apply the SAME preset and apparatus alongside the "
                      "HPA: a phase-two upgrade that dropped either would re-render the "
                      "Deployment and roll the pods mid-measurement")
        self.assertNotIn("--reuse-values", src,
                         "an arm's configuration must be exactly chart defaults plus the "
                         "two named files, or two repeats can differ by whatever a "
                         "previous command left in the release")
        self.assertIn("--seed-prewindow-warm true", src,
                      "the two pods already Ready must be the reference the newcomer is "
                      "judged against, not the single-pod baseline a load-sharing pod "
                      "cannot clear (Finding 7)")
        self.assertNotIn("--scale-to", src,
                         "the HPA owns `replicas` for this run: a --scale-to would make "
                         "the recorder the thing that scaled")

    def test_the_request_is_the_hpa_denominator_and_the_limit_is_untouched(self):
        """Decision 1a. The first pilot measured two warm pods at 42-47m,
        which against the chart's 250m request is 17-19% -- under a 20%
        target, so the HPA never fired and recorded `desiredReplicas: 2`
        for the whole window. The fix is the request, because an HPA's
        utilisation is a percentage OF THE REQUEST.

        The limit must NOT move with it: every shipped preset was
        calibrated at a 250m CPU limit, and the limit is what sets the CFS
        quota, so changing it would change the saturation behaviour the
        dial's curve describes. This asserts both halves, and that the
        resulting utilisation actually brackets the target -- the arithmetic
        that makes the operating point an operating point.
        """
        try:
            import yaml
        except ImportError:
            self.skipTest("pyyaml not installed")
        with open(os.path.join(HERE, "values", "probe-apparatus.yaml")) as f:
            res = yaml.safe_load(f)["catalog"]["resources"]
        self.assertEqual(res["requests"]["cpu"], "100m",
                         "the HPA's denominator is what Decision 1a moved")
        self.assertEqual(res["limits"]["cpu"], "250m",
                         "the 250m LIMIT is the ceiling every preset was calibrated "
                         "under; moving it would change the throttling behaviour the "
                         "dial's curve describes")
        self.assertNotEqual(res["requests"]["cpu"], res["limits"]["cpu"],
                            "request == limit is exactly the configuration the first "
                            "pilot showed has no operating point")
        # Memory stays request == limit: it is the one resource this probe
        # does not reason about, and leaving it equal keeps it out of the
        # picture.
        self.assertEqual(res["requests"]["memory"], res["limits"]["memory"])

        with open(os.path.join(HERE, "values", "hpa-catalog.yaml")) as f:
            target = yaml.safe_load(f)["autoscaling"]["hpa"]["targetCPUUtilizationPercentage"]
        request_millicores = int(res["requests"]["cpu"].rstrip("m"))
        # The pilot's measured band, which is the only evidence there is for
        # this operating point.
        lo, hi = 42.0, 47.0
        two_pods = (lo / request_millicores * 100.0, hi / request_millicores * 100.0)
        three_pods = tuple(v * 2.0 / 3.0 for v in two_pods)
        self.assertLess(target, two_pods[0],
                        f"two pods draw {lo}-{hi}m = {two_pods[0]:.0f}-{two_pods[1]:.0f}% "
                        f"of a {request_millicores}m request, which must be ABOVE the "
                        f"{target}% target or the HPA never fires -- the first pilot's "
                        f"failure, repeated")
        self.assertGreater(target, three_pods[1],
                           f"three pods draw {three_pods[0]:.0f}-{three_pods[1]:.0f}%, "
                           f"which must be BELOW the {target}% target or the controller "
                           f"has nowhere to settle and sits pinned at maxReplicas")

    def test_the_hpa_overlay_touches_no_pod_template(self):
        """Decision 1b's safety property. The HPA is attached by a second
        `helm upgrade` DURING the measurement window, which is only safe
        because that file renders an HPA object and nothing else: the
        Deployment comes out byte-identical, so Helm's three-way merge has
        nothing to patch on the pod template.

        A `catalog:` key sneaking into this file would roll the Deployment
        mid-window, replacing the two warm reference pods with cold ones --
        and the seeding, authority and restart rules would all still pass,
        because the new pods have their own clean counters. `run-probe.sh`
        also compares the pod identities across the upgrade; this is the
        half that can be checked without a cluster.
        """
        try:
            import yaml
        except ImportError:
            self.skipTest("pyyaml not installed")
        with open(os.path.join(HERE, "values", "hpa-catalog.yaml")) as f:
            doc = yaml.safe_load(f)
        self.assertEqual(sorted(doc), ["autoscaling"],
                         "hpa-catalog.yaml is applied mid-run, so it may contain nothing "
                         "but `autoscaling`")
        with open(os.path.join(HERE, "values", "probe-apparatus.yaml")) as f:
            apparatus = yaml.safe_load(f)
        self.assertNotIn("autoscaling", apparatus,
                         "the apparatus file is applied BEFORE the ladder; an HPA in it "
                         "would be live while a dialled arm's reference pods are burning "
                         "CPU, and would fire before the measurement step (Decision 1b)")

    def test_the_hpa_is_attached_at_the_measurement_step(self):
        src = self._code()
        step = src.index("measurement stage ($MEASUREMENT_STAGE) begins")
        attach = src.index('-f "$PRESET" -f "$APPARATUS" -f "$HPA_VALUES" >/dev/null')
        self.assertGreater(attach, step,
                           "the HPA must be attached AFTER the measurement stage begins, "
                           "not before the ladder: a dialled arm's reference pods burn "
                           "CPU per request and would fire it early (Decision 1b)")
        self.assertIn("$PODS_AT_STEP", src,
                      "the pod identities must be compared across the phase-two upgrade, "
                      "or a mid-window rollout passes every other rule")

    def test_the_pre_measurement_clears_the_dialled_preset_s_climb(self):
        """Decision 1b's core invariant, checked against the preset rather
        than restated: the chart dials the whole Deployment, so an arm
        whose pre-measurement is shorter than its own declared climb has
        REFERENCE pods still ramping at the step.

        Corrected 2026-12-14. This test asserted `pre >= climb` and passed
        at 390 >= 377.1 while the arm was unmeasurable: the recorder opens
        its reference window PRE_ROLL seconds before the step, so the
        figure that has to clear the climb is the LEAD, pre-measurement
        minus pre-roll. At 390/90 the window ran t=300-390s, inside the
        steepest stretch of jvm-like's S-curve, and the median it exists
        to hold still was climbing through it. A weaker invariant that
        passes while the thing it protects is broken is the bug."""
        try:
            import yaml
        except ImportError:
            self.skipTest("pyyaml not installed")
        presets = os.path.join(HERE, "..", "deploy", "helm", "cloudbench-benchmark", "presets")
        with open(os.path.join(presets, "jvm-like.yaml")) as f:
            ramp = yaml.safe_load(f)["catalog"]["warmup"]["cpu"]["rampByTime"]
        climb = max(float(str(p["at"]).rstrip("s")) for p in ramp)
        with open(os.path.join(HERE, "run-probe.sh")) as f:
            src = f.read()
        pre = float(re.search(r"^PRE_MEASUREMENT=(\d+)$", src, re.MULTILINE).group(1))
        pre_roll = float(re.search(r"^PRE_ROLL=(\d+)$", src, re.MULTILINE).group(1))
        lead = pre - pre_roll
        # The 1.2 is the tolerance rule the presets themselves state --
        # max(20% of the measured gap, half the window, half the observed
        # range) -- whose relative term binds for jvm-like at 75.4s. A lead
        # of exactly `climb` refuses the slow half of runs: the five
        # calibration reps ran 322.67-421.15s against a 377.1s mean.
        self.assertGreaterEqual(lead, climb * 1.2,
                                f"jvm-like declares a {climb}s climb but the "
                                f"pre-measurement is {pre}s against a {pre_roll}s pre-roll, "
                                f"leaving a {lead}s lead before the recorder's reference "
                                f"window opens: that window would sample this arm's own "
                                f"REFERENCE pods while they are still ramping, making the "
                                f"reference a climbing pod's capacity (Finding 5's confound "
                                f"in a different costume) -- needs {climb * 1.2}s")
        # And the gate in the script has to be the one on the lead, not the
        # superseded one on the total, or this file and the harness would
        # hold two different rules.
        self.assertIn("LADDER_LEAD=$((PRE_MEASUREMENT - PRE_ROLL))", src,
                      "run-probe.sh no longer derives the lead it gates on")
        self.assertIn("$((CLIMB * 12))", src,
                      "run-probe.sh no longer gates the lead against the climb plus "
                      "the preset's stated 20% tolerance")
        # And the liveness runway has to outlast the same climb, or a
        # dialled pod is killed mid-climb and the run is refused for a
        # restart it was set up to suffer.
        with open(os.path.join(HERE, "values", "probe-apparatus.yaml")) as f:
            live = yaml.safe_load(f)["catalog"]["probes"]["liveness"]
        runway = live["initialDelaySeconds"] + (live["failureThreshold"] - 1) * live["periodSeconds"]
        self.assertGreater(runway, climb,
                           f"the liveness runway is {runway}s against a {climb}s climb: a "
                           f"dialled pod burning CPU per request would be killed before "
                           f"it finished warming")

    def test_the_whole_request_path_is_rolled_and_checked(self):
        """Added 2026-12-14. Two jvm-like pilots were lost, 25 minutes each,
        to a `frontend` pod the harness neither rolled nor judged: it rolled
        `catalog` and checked `catalog`'s restarts, while the pod actually
        failing was one hop upstream. The rollout block's own argument -- a
        pod left running from a previous run is a second difference between
        the arms -- never stopped at the dialled service."""
        with open(os.path.join(HERE, "run-probe.sh")) as f:
            src = f.read()
        self.assertIn('REQUEST_PATH_OTHERS="frontend checkout orders"', src,
                      "run-probe.sh no longer names the rest of the request path")
        self.assertIn('for d in $SERVICE $REQUEST_PATH_OTHERS; do', src,
                      "run-probe.sh no longer rolls the whole request path")
        # Twice: once before any load, once at the recorder's start. The
        # ladder is 510s of real load, and a pod that dies inside it would
        # otherwise cost the 13-minute measurement window too.
        self.assertEqual(src.count("check_request_path \""), 2,
                         "the request-path check must run both before the ladder "
                         "and at the recorder's start")
        # The Terminating skip is the part that is easy to drop and fatal to
        # drop: a deleted pod still matches the selector and still reports
        # `phase: Running`, so without it every run refuses on the pod the
        # rollout just replaced.
        self.assertIn("deletionTimestamp", src,
                      "the check no longer skips Terminating pods, so it would "
                      "judge the pod the rollout just replaced")
        self.assertIn("every pod for $svc is Terminating", src,
                      "the check no longer fails a service whose pods are all "
                      "Terminating, so it could pass on an empty loop")
        # Datastores are checked, never rolled -- they hold the seeded schema.
        self.assertIn('DATASTORES="postgres-catalog postgres-orders redis nats"', src,
                      "run-probe.sh no longer names the datastores it checks")
        for ds in ("postgres-catalog", "postgres-orders", "redis", "nats"):
            self.assertNotIn("rollout restart statefulset/%s" % ds, src,
                             "%s must not be rolled: it holds the seeded schema" % ds)

    def test_the_overlay_keeps_the_median_authority_reachable(self):
        try:
            import yaml
        except ImportError:
            self.skipTest("pyyaml not installed")
        with open(os.path.join(HERE, "values", "hpa-catalog.yaml")) as f:
            doc = yaml.safe_load(f)
        hpa = doc["autoscaling"]["hpa"]
        self.assertTrue(hpa["enabled"])
        self.assertEqual(hpa["services"], ["catalog"],
                         "the dial is only validated on catalog, so the HPA goes there too")
        self.assertGreaterEqual(hpa["minReplicas"], ap.MIN_WARM_PODS_FOR_MEDIAN)
        self.assertGreater(hpa["maxReplicas"], hpa["minReplicas"])
        # behavior set explicitly: unset, Kubernetes' own 300s scale-down
        # stabilisation silently dominates a run of this length.
        self.assertIn("scaleUp", hpa["behavior"])
        self.assertIn("scaleDown", hpa["behavior"])

    def test_the_scale_down_stabilisation_outlasts_a_whole_run(self):
        try:
            import yaml
        except ImportError:
            self.skipTest("pyyaml not installed")
        with open(os.path.join(HERE, "values", "hpa-catalog.yaml")) as f:
            hpa = yaml.safe_load(f)["autoscaling"]["hpa"]
        with open(os.path.join(HERE, "run-probe.sh")) as f:
            src = f.read()
        total = sum(float(re.search(rf"^{n}=(\d+)$", src, re.MULTILINE).group(1))
                    for n in ("PRE_MEASUREMENT", "MEASUREMENT"))
        self.assertGreater(hpa["behavior"]["scaleDown"]["stabilizationWindowSeconds"], total,
                           "a scale-down inside the run would put a flap in the series "
                           "instead of one scale-out")

    def test_the_script_records_the_recorder_window_it_ran_under(self):
        """Without `thresholds_window_seconds` in run.json the analyser
        cannot tell where the straddle ends, and falls back to starting
        the figures at the step -- which flags the whole first window as a
        shortfall in every run of every arm alike. The script reads it off
        the artifact with `sed`, because this gate does not require pyyaml;
        this asserts the field the script greps is still the field the
        artifact has, which is the half a cluster run cannot check."""
        src = self._code()
        self.assertIn('"thresholds_window_seconds": $THRESHOLDS_WINDOW', src,
                      "run-probe.sh no longer records the recorder's window")
        self.assertIn("thresholds_window_seconds", ap.HELD_IDENTICAL,
                      "the arms must share the window, or their figures are computed "
                      "over differently-placed intervals")
        with open(os.path.join(HERE, "..", "calibration", "thresholds", "go.yaml")) as f:
            hit = re.search(r"^window:\s*(\d+)s\s*$", f.read(), re.MULTILINE)
        self.assertTrue(hit, "thresholds/go.yaml's `window:` is no longer a flat "
                             "whole-second scalar, so run-probe.sh's sed would read "
                             "nothing and every run would be refused")
        self.assertEqual(int(hit.group(1)), THRESHOLDS_WINDOW,
                         "this suite's fixtures assume the shipped window; update them "
                         "deliberately")

    def test_the_scale_refusal_is_matched_on_a_string_the_cli_actually_prints(self):
        """The in-run `scale()` refusal is the evidence that the replica
        series is the autoscaler's alone, and the script recognises it by
        matching text. `scale()` has no HTTP route -- it is operator-side
        CLI only -- and `LifecycleError.Error()` returns the Message alone,
        so AD-13's literal code `autoscaler_owned` never reaches a CLI
        caller. The first live pilot refused itself on exactly that: it
        matched the code, and reported a correct refusal as the wrong one.

        So the two literals the script matches are pinned against the Go
        source that produces them. A change to that message now fails this
        gate instead of a 20-minute cluster run.
        """
        with open(os.path.join(HERE, "..", "internal", "controlplane",
                               "k8sclient", "errors.go")) as f:
            errors_go = f.read()
        body = errors_go[errors_go.index("func NewAutoscalerOwnedError"):]
        body = body[:body.index("\n}\n")]
        self.assertIn('Code:       "autoscaler_owned"', body,
                      "the envelope's code changed; the script's comment about it is "
                      "now wrong even though the match is on the message")
        src = self._code()
        # The phrase comes from the envelope's own format string; the marker
        # object's name is interpolated into it from a constant in a
        # different file, so each is pinned where it actually lives.
        for literal, source, where in (
            ("autoscaler-owned flag is set", body,
             "k8sclient.NewAutoscalerOwnedError's message"),
            ('AutoscalerOwnedConfigMapName = "cloudbench-autoscaler-owned"',
             self._marker_source(), "k8sclient's marker ConfigMap name"),
        ):
            self.assertIn(literal, source,
                          f"{where} changed, so run-probe.sh's match would silently "
                          f"never fire and every run would be refused")
        for literal in ("autoscaler-owned flag is set", "cloudbench-autoscaler-owned"):
            self.assertIn(literal, src, f"run-probe.sh no longer matches {literal!r}")

    @staticmethod
    def _marker_source():
        with open(os.path.join(HERE, "..", "internal", "controlplane",
                               "k8sclient", "autoscalerowned.go")) as f:
            return f.read()

    def test_the_two_presets_the_arms_name_exist(self):
        presets = os.path.join(HERE, "..", "deploy", "helm", "cloudbench-benchmark", "presets")
        for arm in ("off", "jvm-like"):
            self.assertTrue(os.path.isfile(os.path.join(presets, f"{arm}.yaml")),
                            f"arm {arm} names a preset that is not in the chart")


if __name__ == "__main__":
    unittest.main(verbosity=2)
