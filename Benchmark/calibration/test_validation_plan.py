#!/usr/bin/env python3
"""The frozen validation plan, and the checker that reads it.

What these cases are for: the plan's whole value is that nothing in it can be
chosen after a result is seen. So the suite checks that the thresholds are
frozen in a place that does NOT unblock the baselines, that the checker reads
them from the plan rather than carrying its own copy, and that admissibility
is decided before either gate -- an inadmissible run must not be reported as a
threshold rejection.
"""

import contextlib
import io
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import unittest

import accept_run
import classify_instability
import records
import report_validation
import validation_plan


class TheFrozenThresholdsAreNotRegistered(unittest.TestCase):
    """The distinction the whole artifact exists for: FROZEN for validation is
    not REGISTERED. If these values reached records.json the gate would
    resolve, baselines would become stampable and CAP-4's reset would return --
    which is what the researcher blocked pending validation."""

    def setUp(self):
        with open(records.ARTIFACT) as fh:
            self.recs = json.load(fh)
        self.plan = validation_plan.committed()

    def test_records_json_still_carries_no_value_for_either_gate(self):
        gate = self.recs["steady_state_selection"]["gate"]
        self.assertFalse(gate["band"].get("resolved"))
        self.assertIsNone(gate["band"].get("value"))
        amp = self.recs["steady_state_selection"]["amplitude_gate"]["tolerance"]
        self.assertFalse(amp["resolved"])
        self.assertIsNone(amp["value"])

    def test_the_plan_does_carry_both_candidates(self):
        ct = self.plan["candidate_thresholds"]
        self.assertEqual(
            sorted(ct["maximum_relative_change"]["per_runtime"]),
            sorted(validation_plan.RUNTIMES))
        for rt in validation_plan.RUNTIMES:
            self.assertGreater(
                ct["maximum_relative_change"]["per_runtime"][rt]
                ["candidate_band"], 0)
        self.assertEqual(ct["window_range_ratio"]["candidate_tolerance"],
                         validation_plan.CANDIDATE_AMPLITUDE_TOLERANCE)

    def test_the_gate_is_still_undecidable_and_cap_4_still_blocked(self):
        """Read out of the rendered document, not just the artifact: a
        consequence nobody can read is not published."""
        with open(records.DOCUMENT) as fh:
            doc = fh.read()
        self.assertIn("UNDECIDABLE", doc)
        self.assertIn("CAP-4", doc)

    def test_the_candidate_band_recomputes_from_the_runs_it_names(self):
        """Computed, never typed. A reader must be able to recompute it."""
        margin = (self.recs["steady_state_selection"]["gate"]
                  ["band_fitting_procedure"]["margin"]["value"])
        per = (self.plan["candidate_thresholds"]["maximum_relative_change"]
               ["per_runtime"])
        for runtime, block in sorted(per.items()):
            series = {r: records._comparable_series(r)
                      for r in block["fitted_from"]}
            fit = records.fit_band_across(series, margin)
            self.assertAlmostEqual(fit["band"], block["candidate_band"],
                                   msg=runtime)

    def test_the_hash_recomputes_and_the_document_matches(self):
        self.assertEqual(records.content_hash(self.plan),
                         self.plan["registration"]["content_sha256"])
        with open(validation_plan.DOCUMENT) as fh:
            self.assertEqual(fh.read(), validation_plan.render(self.plan))


class TheAmplitudeToleranceIsVerifiedNotFitted(unittest.TestCase):
    """The researcher excluded fitting this statistic from tuning data. It is
    a fixed selection, so a gate run VERIFIES it against the frozen plan and
    there is nothing to recompute from runs."""

    def test_the_checker_reads_the_plan_rather_than_a_literal(self):
        """Proved by making the plan disagree: a checker carrying its own copy
        of 0.10 would keep passing a run the changed plan rejects."""
        real = validation_plan.committed
        try:
            doctored = json.loads(json.dumps(real()))
            (doctored["candidate_thresholds"]["window_range_ratio"]
             ["candidate_tolerance"]) = 0.001
            validation_plan.committed = lambda: doctored
            self.assertEqual(
                validation_plan.frozen_amplitude_tolerance(), 0.001)
            v = accept_run.judge("20261222T203207Z-go-tuning-r1")
            self.assertEqual(
                v["gates"]["window_range_ratio"]["frozen_tolerance"], 0.001)
            self.assertEqual(
                v["gates"]["window_range_ratio"]["state"], "FAIL",
                "the checker must judge against the plan it reads, not a "
                "tolerance compiled into it")
        finally:
            validation_plan.committed = real

    def test_a_plan_with_no_tolerance_refuses(self):
        real = validation_plan.committed
        try:
            doctored = json.loads(json.dumps(real()))
            (doctored["candidate_thresholds"]["window_range_ratio"]
             ["candidate_tolerance"]) = None
            validation_plan.committed = lambda: doctored
            with self.assertRaises(records.Refusal) as caught:
                validation_plan.frozen_amplitude_tolerance()
            self.assertEqual(
                caught.exception.key,
                "the_frozen_plan_carries_no_amplitude_tolerance")
        finally:
            validation_plan.committed = real

    def test_an_unknown_runtime_has_no_frozen_band(self):
        with self.assertRaises(records.Refusal) as caught:
            validation_plan.frozen_band("rust")
        self.assertEqual(caught.exception.key,
                         "the_frozen_plan_carries_no_band_for_a_runtime")


class TheTwoGatesAreIndependent(unittest.TestCase):
    """Both mandatory, neither moving the window. The discriminating case is a
    window that passes one and fails the other -- which is why the second gate
    was added at all."""

    def test_a_window_passes_the_band_and_fails_the_amplitude(self):
        # Sawtooth: every step is small, but the window spans a wide range.
        samples = [1.0] * 6 + [1.0, 1.05, 1.10, 1.15, 1.20, 1.25,
                               1.20, 1.15, 1.10, 1.05]
        band = records.steadiness(samples, band=0.10)
        amp = records.amplitude(samples, 0.10)
        self.assertEqual(band["state"], "PASS")
        self.assertEqual(amp["state"], "FAIL")

    def test_neither_gate_moves_the_window(self):
        samples = [9.0, 9.0, 1.0, 1.0, 1.0, 1.0, 1.0, 1.0, 1.0, 1.0]
        start, _ = records.select_window(samples)
        self.assertEqual(records.steadiness(samples, band=0.01)
                         ["selected_window_start_index"], start)
        self.assertEqual(records.amplitude(samples, 0.01)
                         ["selected_window_start_index"], start)

    def test_a_zero_mean_window_is_undecidable_in_both_directions(self):
        amp = records.amplitude([0.0] * 10, 0.10)
        self.assertEqual(amp["state"], "UNDECIDABLE")
        self.assertFalse(amp["passes"])
        self.assertIsNone(amp["measured"])
        self.assertIsNone(records.window_range_ratio([0.0, 0.0]))

    def test_an_unresolved_tolerance_is_undecidable_never_a_pass(self):
        amp = records.amplitude([1.0] * 10, None)
        self.assertEqual(amp["state"], "UNDECIDABLE")
        self.assertFalse(amp["passes"])


class AdmissibilityIsDecidedBeforeEitherGate(unittest.TestCase):
    """A run that fails admissibility is INVALID -- re-run in position. It is
    NOT a rejection of the thresholds, and reporting it as one would let a
    harness fault read as evidence against a threshold."""

    def setUp(self):
        self.dir = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.dir, True)
        self._real = records.RUNS
        records.RUNS = self.dir
        self.addCleanup(setattr, records, "RUNS", self._real)

    def _plant(self, run_id, replicas=1, pods=("solo",), conds="validation-run"):
        d = os.path.join(self.dir, run_id)
        os.makedirs(d)
        with open(os.path.join(d, "run.json"), "w") as fh:
            json.dump({"offered_rate": 200, "cpu_limit": "250m",
                       "replicas_from": replicas, "replicas_to": replicas,
                       "mode": "bootstrap",
                       "image_digest": "sha256:" + "a" * 64,
                       "duration": "4m",
                       "restarts_before_record": 0,
                       "restarts_after_record": 0,
                       "workload_status_after": {"achieved_rate": 200.0},
                       "conditions": "runtime-go,cpu-limit-250m," + conds},
                      fh)
        with open(os.path.join(d, "scaleout-samples-x.jsonl"), "w") as fh:
            for i in range(10):
                fh.write(json.dumps({
                    "served_rate_per_cpu": 10, "served_rate": 200.0,
                    "p95_latency_ms": 1.0, "pod": pods[i % len(pods)],
                    "request_count": 200 * i,
                    "seconds_since_start": float(i)}) + "\n")

    def test_a_two_replica_run_is_invalid_not_a_rejection(self):
        self._plant("t-go-bad", replicas=2, pods=("a", "b"))
        v = accept_run.judge("t-go-bad")
        self.assertFalse(v["admissible"])
        self.assertNotIn("joint_gate_pass", v,
                         "an inadmissible run must carry no gate verdict at "
                         "all: a threshold cannot be rejected by a run that "
                         "was never a valid observation")

    def test_a_run_declaring_two_classes_is_inadmissible(self):
        self._plant("t-go-two", conds="validation-run,baseline-run")
        v = accept_run.judge("t-go-two")
        failed = [c["check"] for c in v["checks"] if not c["ok"]]
        self.assertIn("exactly one run class declared", failed)

    def test_an_admissible_run_reaches_both_gates(self):
        self._plant("t-go-good")
        v = accept_run.judge("t-go-good")
        self.assertTrue(v["admissible"], [c for c in v["checks"]
                                          if not c["ok"]])
        self.assertIn("joint_gate_pass", v)
        self.assertIn("maximum_relative_change", v["gates"])
        self.assertIn("window_range_ratio", v["gates"])


class AResultIsKeptAndAFailedAttemptIsRetried(unittest.TestCase):
    """Resume must not re-run a legitimate negative result. A gate staying
    quiet on a verified disturbance is what a detection floor is MADE of, and
    a gate firing on an undisturbed control is a finding about specificity:
    re-running either until it came out the other way would be fishing."""

    def setUp(self):
        here = os.path.dirname(os.path.abspath(records.__file__))
        with open(os.path.join(here, "classify_instability.py")) as fh:
            self.src = fh.read()
        with open(os.path.join(here, "run-instability-ladder.sh")) as fh:
            self.ladder = fh.read()

    def _emitted(self):
        found = set(re.findall(r'verdict, disposition = "([A-Z ]+)"',
                               self.src))
        self.assertTrue(found)
        return found

    def test_every_verdict_is_classified_exactly_once(self):
        """A verdict in neither set would silently decide resume by falling
        through, and one in both would make the sets meaningless."""
        usable = set(classify_instability.USABLE_VERDICTS)
        retry = set(classify_instability.RETRY_VERDICTS)
        self.assertEqual(usable & retry, set(), "the sets must be disjoint")
        self.assertEqual(self._emitted(), usable | retry,
                         "every verdict the classifier can emit must be in "
                         "exactly one set")

    def test_the_two_negative_results_are_kept_not_retried(self):
        for verdict in ("MISSED DETECTION", "FALSE POSITIVE"):
            self.assertIn(verdict, classify_instability.USABLE_VERDICTS,
                          "%s is a scientific result, not a failed attempt"
                          % verdict)

    def test_the_four_failed_attempts_are_retried(self):
        for verdict in ("INADMISSIBLE", "CONFOUNDED",
                        "INEFFECTIVE INTERVENTION", "UNREADABLE"):
            self.assertIn(verdict, classify_instability.RETRY_VERDICTS)

    def test_resume_asks_the_classifier_not_merely_admissibility(self):
        """An admissible run can still be CONFOUNDED or INEFFECTIVE, and
        neither measured the thing."""
        self.assertIn("--usable", self.ladder)
        self.assertNotIn('accept_run.judge(sys.argv[1])["admissible"]',
                         self.ladder)

    def test_fail_fast_counts_every_failed_attempt_not_only_inadmissible(self):
        """The B32 diagnostic came back CONFOUNDED from a witness fault. A run
        of those is as much a broken pipeline as a run of inadmissible ones."""
        m = re.search(r'grep -qE "=> \(([^)]*)\)"', self.ladder)
        self.assertIsNotNone(m, "no fail-fast condition found")
        counted = set(m.group(1).split("|"))
        self.assertEqual(counted, set(classify_instability.RETRY_VERDICTS))
        for verdict in classify_instability.USABLE_VERDICTS:
            self.assertNotIn(verdict, counted,
                             "%s is a result and must not stop the campaign"
                             % verdict)


class TheAOnlyArmHoldsBWithoutDroppingIt(unittest.TestCase):
    """B is deferred, not abandoned: its slots stay in the full schedule and
    its deferral is recorded with the measurement behind it."""

    def setUp(self):
        here = os.path.dirname(os.path.abspath(records.__file__))
        self.here = here
        with open(os.path.join(here, "run-instability-ladder.sh")) as fh:
            self.ladder = fh.read()

    def _schedule(self, arm):
        out = subprocess.run(
            ["bash", os.path.join(self.here, "run-instability-ladder.sh"),
             "--arm", arm, "--plan-only"],
            capture_output=True, text=True, cwd=self.here)
        return [l.split("would run:")[1].strip()
                for l in out.stdout.splitlines() if "would run:" in l]

    def test_the_a_only_arm_is_controls_plus_a_and_no_b(self):
        slots = self._schedule("a-only")
        self.assertEqual(len(slots), 32, slots)
        self.assertEqual(sum(1 for s in slots if ":control:" in s), 8)
        self.assertEqual(sum(1 for s in slots if ":A:" in s), 24)
        self.assertEqual(sum(1 for s in slots if ":B:" in s), 0)

    def test_the_full_arm_still_carries_b(self):
        """Holding B must not quietly delete it."""
        slots = self._schedule("full")
        self.assertEqual(len(slots), 56, slots)
        self.assertEqual(sum(1 for s in slots if ":B:" in s), 24)

    def test_an_unknown_arm_is_refused(self):
        out = subprocess.run(
            ["bash", os.path.join(self.here, "run-instability-ladder.sh"),
             "--arm", "nonsense", "--plan-only"],
            capture_output=True, text=True, cwd=self.here)
        self.assertNotEqual(out.returncode, 0)

    def test_the_deferral_records_the_measurement_behind_it(self):
        """A deferral with no figures is an opinion."""
        with open(os.path.join(self.here, "diagnostics", "shakedown",
                               "README.md")) as fh:
            doc = fh.read()
        for figure in ("7.90", "6.88", "6.87", "non-monotone"):
            self.assertIn(figure, doc,
                          "the measured saturation must be on the record "
                          "before A evidence is collected")


class TheCompetitorWitnessWaitsUntilItCanSeeTheCompetitor(unittest.TestCase):
    """A competitor is not visible to `kubectl top` until roughly 25 s after
    creation -- measured: nothing at t+5/10/15/20 s, first reading at t+25 s.
    A fixed mid-window capture landed at 12.5 s and reported "none" every
    time, so the B32 diagnostic came back CONFOUNDED with both gates firing
    hard and the witness claiming the competitor never ran."""

    def setUp(self):
        here = os.path.dirname(os.path.abspath(records.__file__))
        with open(os.path.join(here, "run-instability-ladder.sh")) as fh:
            self.src = fh.read()

    def test_the_witness_polls_rather_than_sleeping_a_fixed_offset(self):
        self.assertIn("WITNESS_POLL_TRIES", self.src)
        self.assertRegex(self.src, r'for _ in \$\(seq 1 "\$WITNESS_POLL_TRIES"\)')

    def test_a_reading_is_rejected_until_the_pod_count_matches(self):
        """metrics-server lists a deleted deployment's pods for a while, and
        a sum over them double-counts: 64 pods and 15769m were reported for a
        32-replica deployment, settling to 32 pods and 7115m only later."""
        self.assertIn('[ "${wn:-0}" = "$mag" ]', self.src)

    def test_the_poll_budget_covers_the_measured_visibility_delay(self):
        """20 tries at 2 s is 40 s, against a measured ~25 s delay."""
        tries = int(re.search(r"WITNESS_POLL_TRIES=(\d+)", self.src).group(1))
        self.assertGreaterEqual(tries * 2, 25)

    def test_the_witness_records_what_it_actually_saw(self):
        """A reader must be able to tell a real reading from a default."""
        for field in ("competitor_cpu=", "competitor_pods=",
                      "witness_at_seconds="):
            self.assertIn(field, self.src)


class FailFastStopsOnABrokenPipelineNotOnAResult(unittest.TestCase):
    """A run of inadmissible runs means the harness or the cluster is broken
    and is worth stopping for. A gate staying quiet on a verified disturbance
    is a MISSED DETECTION: a legitimate negative result, and precisely what
    the arm exists to establish, so it must never stop anything."""

    def setUp(self):
        here = os.path.dirname(os.path.abspath(records.__file__))
        with open(os.path.join(here, "run-instability-ladder.sh")) as fh:
            self.src = fh.read()

    def _verdicts(self):
        """Every verdict the classifier can emit, read from its own source."""
        here = os.path.dirname(os.path.abspath(records.__file__))
        with open(os.path.join(here, "classify_instability.py")) as fh:
            text = fh.read()
        found = set(re.findall(r'verdict, disposition = "([A-Z ]+)"', text))
        self.assertTrue(found, "no verdicts found in the classifier")
        return found

    def test_only_failed_attempts_trip_the_fail_fast_counter(self):
        """Widened from INADMISSIBLE alone once the B32 diagnostic came back
        CONFOUNDED from a witness fault: a run of those is as much a broken
        pipeline. The boundary that matters is unchanged -- a RESULT must
        never stop the campaign."""
        m = re.search(r'grep -qE "=> \(([^)]*)\)"', self.src)
        self.assertIsNotNone(m, "no fail-fast condition in the ladder")
        counted = set(m.group(1).split("|"))
        for verdict in self._verdicts():
            if verdict in classify_instability.USABLE_VERDICTS:
                self.assertNotIn(
                    verdict, counted,
                    "%s is a result, not a broken pipeline: it must not "
                    "stop the campaign" % verdict)
            else:
                self.assertIn(verdict, counted)

    def test_a_missed_detection_is_reachable_and_is_not_a_failure(self):
        """The verdict the arm exists to produce must exist, and must not be
        the one fail-fast keys on."""
        self.assertIn("MISSED DETECTION", self._verdicts())

    def test_the_fail_fast_threshold_is_more_than_one(self):
        """One inadmissible run is noise -- a pod that would not schedule, a
        transient scrape gap. Stopping on the first would make the campaign
        unrunnable."""
        m = re.search(r"FAIL_FAST_AFTER=(\d+)", self.src)
        self.assertIsNotNone(m)
        self.assertGreater(int(m.group(1)), 1)

    def test_resume_is_derived_from_the_runs_and_not_a_side_file(self):
        """A side file can desync from the evidence; the runs cannot."""
        self.assertIn("slot_done", self.src)
        # Judged by re-running the classifier over the run on disk. It was
        # accept_run.judge here until a slot could be satisfied by an
        # admissible but CONFOUNDED run; either way the evidence is the runs.
        self.assertIn("classify_instability.py", self.src)
        self.assertNotIn("resume-state", self.src)

    def test_a_failed_attempt_does_not_satisfy_its_slot(self):
        """Eleven retained runs are inadmissible; their slots must be retried
        rather than counted as done. Now judged on the CLASSIFICATION, which
        also catches an admissible run that measured nothing."""
        self.assertIn("--usable", self.src)

    def test_a_diagnostic_label_cannot_satisfy_a_ladder_slot(self):
        """Diagnostics stay out of published evidence by construction: the
        slot pattern is r<n>, which a diag label cannot match."""
        self.assertIn('-r$4', self.src)


class TheInjectionWindowDoesNotWeakenCleanArmAdmissibility(unittest.TestCase):
    """The served checks prove the pod RECEIVED the declared load. An
    instability run's declared condition includes an injection, inside which
    served rate is the measurement; outside it the run must serve the offered
    rate exactly as a clean run does. Judged against a flat offered rate the
    whole arm was incoherent: A40 and A80 were structurally inadmissible and
    intervention B was inadmissible whenever it worked."""

    def setUp(self):
        self.dir = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.dir, True)
        self._real = records.RUNS
        records.RUNS = self.dir
        self.addCleanup(setattr, records, "RUNS", self._real)

    def _plant(self, run_id, conds, inside, outside_rate=200.0, n=40,
               lo=10, hi=20):
        d = os.path.join(self.dir, run_id)
        os.makedirs(d)
        with open(os.path.join(d, "run.json"), "w") as fh:
            json.dump({"offered_rate": 200, "cpu_limit": "250m",
                       "replicas_from": 1, "replicas_to": 1,
                       "mode": "bootstrap",
                       "image_digest": "sha256:" + "a" * 64,
                       "duration": "4m", "restarts_before_record": 0,
                       "restarts_after_record": 0,
                       "workload_status_after": {"achieved_rate": 200.0},
                       "conditions": "runtime-go,cpu-limit-250m,"
                                     "validation-run," + conds}, fh)
        total = 0.0
        with open(os.path.join(d, "scaleout-samples-x.jsonl"), "w") as fh:
            for i in range(n):
                rate = inside if lo <= i <= hi else outside_rate
                total += rate
                fh.write(json.dumps({
                    "served_rate_per_cpu": 10, "served_rate": rate,
                    "p95_latency_ms": 1.0, "pod": "solo", "cpu_cores": 0.05,
                    "request_count": int(total),
                    "seconds_since_start": float(i)}) + "\n")
        return d

    def _rate_checks(self, run_id):
        v = accept_run.judge(run_id)
        return {c["check"]: c for c in v["checks"]
                if "served" in c["check"]}

    def test_a_working_b_disturbance_stays_admissible(self):
        """Suppression inside the window is the phenomenon, not invalidity."""
        self._plant("t-go-b", "instability-case,intervention-B,magnitude-8,"
                              "injected-10to20", inside=50.0)
        for name, c in self._rate_checks("t-go-b").items():
            self.assertTrue(c["ok"], "%s failed: %s" % (name, c["detail"]))
            self.assertIn("injection window", c["detail"])

    def test_an_a_step_stays_admissible_at_the_top_rung(self):
        """A80's extra load was being counted as a shortfall."""
        self._plant("t-go-a", "instability-case,intervention-A,magnitude-80,"
                              "injected-10to20", inside=280.0)
        for name, c in self._rate_checks("t-go-a").items():
            self.assertTrue(c["ok"], "%s failed: %s" % (name, c["detail"]))

    def test_a_clean_run_is_judged_over_its_whole_series(self):
        """The property that matters: no declared window, no exclusion, and
        no mention of one in the report."""
        self._plant("t-go-clean", "", inside=200.0)
        checks = self._rate_checks("t-go-clean")
        for name, c in checks.items():
            self.assertTrue(c["ok"], "%s failed: %s" % (name, c["detail"]))
            self.assertNotIn("injection window", c["detail"],
                             "a clean run must carry no window note")

    def test_a_clean_run_that_dips_is_still_refused(self):
        """The anti-weakening direction. Same dip as the B case above, but
        with no declared intervention: it must still fail."""
        self._plant("t-go-dip", "", inside=50.0)
        checks = self._rate_checks("t-go-dip")
        self.assertFalse(all(c["ok"] for c in checks.values()),
                         "a dip with no declared intervention must refuse")

    def test_a_control_is_judged_over_its_whole_series(self):
        """A control declares a window but injects nothing, so it must be
        held to the clean standard across the whole run."""
        self._plant("t-go-c", "instability-case,intervention-control,"
                              "injected-10to20", inside=50.0)
        checks = self._rate_checks("t-go-c")
        self.assertFalse(all(c["ok"] for c in checks.values()),
                         "a control gets no exemption: nothing was injected")

    def test_the_cumulative_count_never_spans_the_excluded_gap(self):
        """A first-to-last delta would put the injection's own requests back
        into the count they were removed from."""
        self._plant("t-go-a2", "instability-case,intervention-A,magnitude-80,"
                               "injected-10to20", inside=280.0)
        c = self._rate_checks("t-go-a2")["cumulative served share over "
                                        "elapsed time"]
        # 40 samples with 11 excluded leaves segments of 10 and 19 samples,
        # spanning 9.0s and 18.0s. Summed that is 27.0s, and crucially NOT the
        # 39.0s a first-to-last delta would have used.
        self.assertIn("over 27.0s", c["detail"], c["detail"])
        self.assertNotIn("over 39.0s", c["detail"])
        # And the count excludes the injection's own requests: 27 spans at
        # 200 req/s, not 27 spans plus the 280 req/s span.
        self.assertIn("5400 requests", c["detail"], c["detail"])


class TheInstabilityClassificationTellsTheFourCasesApart(unittest.TestCase):
    """The distinction the arm exists for: an intervention that did not take
    says NOTHING about the gates, and must never be reported as a missed
    detection. The verification must also not read p95, or a gate firing
    would be its own evidence that the disturbance happened."""

    def setUp(self):
        self.dir = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.dir, True)
        self._real = records.RUNS
        records.RUNS = self.dir
        self.addCleanup(setattr, records, "RUNS", self._real)

    def _plant(self, run_id, conds, served=200.0, step=None, witness=None,
               run_class="validation-run,"):
        d = os.path.join(self.dir, run_id)
        os.makedirs(d)
        with open(os.path.join(d, "run.json"), "w") as fh:
            json.dump({"offered_rate": 200, "cpu_limit": "250m",
                       "replicas_from": 1, "replicas_to": 1,
                       "mode": "bootstrap",
                       "image_digest": "sha256:" + "a" * 64,
                       "duration": "4m", "restarts_before_record": 0,
                       "restarts_after_record": 0,
                       "workload_status_after": {"achieved_rate": 200.0},
                       "conditions": "runtime-go,cpu-limit-250m,"
                                     + run_class + conds},
                      fh)
        with open(os.path.join(d, "scaleout-samples-x.jsonl"), "w") as fh:
            for i in range(10):
                inside = step is not None and 5 <= i <= 7
                fh.write(json.dumps({
                    "served_rate_per_cpu": 10,
                    "served_rate": served + (step if inside else 0),
                    "p95_latency_ms": 1.0, "pod": "solo",
                    "cpu_cores": 0.05,
                    "request_count": 200 * i,
                    "seconds_since_start": float(i)}) + "\n")
        if witness is not None:
            with open(os.path.join(d, "intervention-witness.txt"), "w") as fh:
                fh.write("intervention=B magnitude=8\ncompetitor_cpu=%s\n"
                         % witness)

    def test_a_control_needs_no_witness(self):
        self._plant("t-go-c", "instability-case,intervention-control")
        v = classify_instability.verify("t-go-c")
        self.assertTrue(v["verified"])

    def test_intervention_a_is_verified_from_served_rate_not_p95(self):
        self._plant("t-go-a", "instability-case,intervention-A,magnitude-40,"
                              "injected-5to7", step=40.0)
        v = classify_instability.verify("t-go-a")
        self.assertTrue(v["verified"], v["detail"])
        self.assertEqual(v["witness"], "served_rate")

    def test_intervention_a_requires_an_increase_not_just_a_change(self):
        """A adds offered load, so only an INCREASE is the declared
        disturbance. An absolute difference verified a COLLAPSE of the same
        size as a successful step -- the opposite disturbance, and usually a
        sign the run is broken."""
        self._plant("t-go-drop", "instability-case,intervention-A,"
                                 "magnitude-40,injected-5to7", step=-40.0)
        v = classify_instability.verify("t-go-drop")
        self.assertFalse(v["verified"],
                         "a 40 req/s DROP must not verify a +40 injection")
        self.assertIn("INCREASE", v["detail"])
        # And the matching rise still does verify, so the test is not vacuous.
        self._plant("t-go-rise", "instability-case,intervention-A,"
                                 "magnitude-40,injected-5to7", step=40.0)
        self.assertTrue(classify_instability.verify("t-go-rise")["verified"])

    def test_an_intervention_that_did_not_take_is_not_verified(self):
        # Declared magnitude 40, but the served rate never moved.
        self._plant("t-go-a0", "instability-case,intervention-A,magnitude-40,"
                               "injected-5to7", step=0.0)
        v = classify_instability.verify("t-go-a0")
        self.assertFalse(v["verified"], v["detail"])

    def test_an_ineffective_intervention_is_not_a_missed_detection(self):
        """The whole point. A steady run with a failed injection must be
        INEFFECTIVE INTERVENTION, never MISSED DETECTION -- the latter would
        publish a detection floor the gates were never actually tested at."""
        self._plant("t-go-a0", "instability-case,intervention-A,magnitude-40,"
                               "injected-5to7", step=0.0)
        c = classify_instability.classify("t-go-a0")
        self.assertEqual(c["verdict"], "INEFFECTIVE INTERVENTION")
        self.assertNotEqual(c["verdict"], "MISSED DETECTION")

    def test_intervention_b_without_a_witness_file_is_not_verified(self):
        self._plant("t-go-b", "instability-case,intervention-B,magnitude-8,"
                              "injected-5to7")
        v = classify_instability.verify("t-go-b")
        self.assertFalse(v["verified"])
        self.assertIn("no witness file", v["detail"])

    def test_intervention_b_reports_a_silent_competitor_as_ineffective(self):
        self._plant("t-go-b", "instability-case,intervention-B,magnitude-8,"
                              "injected-5to7", witness="none")
        v = classify_instability.verify("t-go-b")
        self.assertFalse(v["verified"])
        self.assertIn("did not run", v["detail"])

    def test_intervention_b_is_verified_from_the_competitors_own_cpu(self):
        self._plant("t-go-b", "instability-case,intervention-B,magnitude-8,"
                              "injected-5to7", witness="4000m")
        v = classify_instability.verify("t-go-b")
        self.assertTrue(v["verified"], v["detail"])
        self.assertIn("competitor", v["witness"])

    def test_an_inadmissible_run_is_never_given_a_2x2_verdict(self):
        """The plan declares admissibility is decided before either gate, and
        this tool did not honour it. A run whose pod served 7 req/s against an
        offered 200 was reported CONFOUNDED, and seven runs inadmissible for
        want of a declared run class were reported CORRECT NEGATIVE."""
        # No run class declared: inadmissible, exactly as the real ladder runs
        # were before the harness was fixed.
        self._plant("t-go-c", "instability-case,intervention-control",
                    run_class="")
        c = classify_instability.classify("t-go-c")
        self.assertEqual(c["verdict"], "INADMISSIBLE")
        for forbidden in ("CORRECT NEGATIVE", "FALSE POSITIVE", "TRUE POSITIVE",
                          "MISSED DETECTION", "CONFOUNDED",
                          "INEFFECTIVE INTERVENTION"):
            self.assertNotEqual(c["verdict"], forbidden)
        self.assertIn("admissibility check", c["disposition"])

    def test_the_ladder_declares_a_run_class(self):
        """Without one, every run the ladder produces is inadmissible and the
        whole arm measures nothing. Eleven real runs were lost to this."""
        with open(os.path.join(os.path.dirname(os.path.abspath(
                classify_instability.__file__)),
                "run-instability-ladder.sh")) as fh:
            src = fh.read()
        self.assertIn("validation-run,instability-case", src,
                      "the ladder must declare exactly one run class")

    def test_a_quiet_control_is_a_correct_negative_not_a_missed_detection(self):
        """Nothing was injected, so there is nothing to detect. The first
        draft called this MISSED DETECTION, which reads as a gate failing to
        catch a disturbance that never existed."""
        self._plant("t-go-c", "instability-case,intervention-control")
        c = classify_instability.classify("t-go-c")
        self.assertEqual(c["verdict"], "CORRECT NEGATIVE")
        self.assertNotEqual(c["verdict"], "MISSED DETECTION")
        self.assertIn("NOT itself one", c["disposition"],
                      "a correct negative must not read as a detection claim")

    def test_a_firing_control_is_a_false_positive_not_a_true_positive(self):
        """The inverse, and the more dangerous direction: a gate that fires
        with nothing injected would have been published as evidence OF
        detection. Four real control runs did exactly that."""
        self._plant("t-go-cf", "instability-case,intervention-control",
                    served=200.0)
        # Force the gate to fire by making the window wildly unsteady.
        d = os.path.join(self.dir, "t-go-cf")
        with open(os.path.join(d, "scaleout-samples-x.jsonl"), "w") as fh:
            for i in range(10):
                fh.write(json.dumps({
                    "served_rate_per_cpu": 10, "served_rate": 200.0,
                    "p95_latency_ms": 1.0 if i % 2 else 40.0,
                    "pod": "solo", "cpu_cores": 0.05,
                    "request_count": 200 * i,
                    "seconds_since_start": float(i)}) + "\n")
        c = classify_instability.classify("t-go-cf")
        if c["a_gate_fired"]:
            self.assertEqual(c["verdict"], "FALSE POSITIVE")
            self.assertNotEqual(c["verdict"], "TRUE POSITIVE")
            self.assertIn("not evidence of", c["disposition"])

    def test_only_a_control_takes_the_control_axis(self):
        """A real intervention must still go through the 2x2, or a verified
        disturbance the gates caught would be reported as a correct negative."""
        self._plant("t-go-a", "instability-case,intervention-A,magnitude-40,"
                              "injected-5to7", step=40.0)
        c = classify_instability.classify("t-go-a")
        self.assertNotIn(c["verdict"], ("CORRECT NEGATIVE", "FALSE POSITIVE"))

    def test_a_run_declaring_no_intervention_refuses(self):
        self._plant("t-go-none", "instability-case")
        with self.assertRaises(records.Refusal) as caught:
            classify_instability.verify("t-go-none")
        self.assertEqual(caught.exception.key,
                         "a_run_declares_no_intervention")


class TheArithmeticIsExactNotApproximated(unittest.TestCase):

    def test_the_clopper_pearson_bound_at_zero_events(self):
        # 1 - 0.05 ** (1/29): the exact one-sided 95% upper bound, tighter
        # than the rule of three's 3/29 = 10.34%.
        self.assertAlmostEqual(validation_plan.exact_upper_bound(29),
                               0.0981446, places=6)
        self.assertLess(validation_plan.exact_upper_bound(29), 3.0 / 29)

    def test_a_bound_over_zero_trials_refuses(self):
        with self.assertRaises(records.Refusal) as caught:
            validation_plan.exact_upper_bound(0)
        self.assertEqual(caught.exception.key,
                         "a_bound_was_asked_for_zero_trials")

    def test_the_published_size_is_derived_not_typed(self):
        plan = validation_plan.committed()
        cs = plan["campaign_size"]
        self.assertEqual(
            cs["clean_runs"],
            plan["acceptance"]["clean_runs_per_runtime"]
            * len(validation_plan.RUNTIMES))
        self.assertEqual(cs["total_runs"],
                         cs["clean_runs"] + cs["instability_runs"])


class TheReporterSeesRunsInFlight(unittest.TestCase):
    """A 13-hour campaign is reported WHILE it runs, so a run with no record
    yet must count as in flight rather than vanish. Resolving its runtime the
    usual way raises a_named_run_carries_no_record, which silently skipped it
    until the reporter read the runtime off the id instead."""

    def setUp(self):
        self.dir = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.dir, True)
        self._real = records.RUNS
        records.RUNS = self.dir
        self.addCleanup(setattr, records, "RUNS", self._real)

    def test_an_in_flight_run_is_counted_not_dropped(self):
        d = os.path.join(self.dir, "20261223T000000Z-go-validation-r1")
        os.makedirs(d)
        open(os.path.join(d, ".in-progress"), "w").close()
        _, clean, _ = report_validation.collect()
        self.assertEqual(clean["go"]["in_flight"], 1)
        self.assertEqual(clean["go"]["passing"], 0)
        self.assertEqual(clean["go"]["invalid"], 0,
                         "a run in flight is not an invalid run")

    def test_a_directory_with_neither_record_nor_marker_is_ignored(self):
        """An abandoned directory is the scaleoutreport gate's business, not
        a campaign statistic."""
        os.makedirs(os.path.join(self.dir, "20261223T000000Z-go-validation-r9"))
        _, clean, _ = report_validation.collect()
        self.assertEqual(clean["go"]["in_flight"], 0)
        self.assertEqual(clean["go"]["invalid"], 0)


class ThePostObservationRegisterIsHonest(unittest.TestCase):
    """The register exists so the pre-registration cannot be read as if the
    whole design predated the evidence. Part of it does not."""

    def test_every_amendment_names_what_was_observed(self):
        for a in validation_plan.committed()["post_observation_amendments"]:
            self.assertTrue(a["observed"].strip(), a["id"])
            self.assertTrue(a["amendment"].strip(), a["id"])

    def test_the_withdrawn_monotone_claim_is_recorded_as_withdrawn(self):
        text = json.dumps(validation_plan.committed())
        self.assertIn("WITHDRAWN", text)
        self.assertIn("-12.78", text,
                      "the counterexample that refutes the withdrawn claim "
                      "must be recorded with it")

    def test_the_defect_that_moved_a_candidate_band_is_in_the_register(self):
        ids = {a["id"]: a for a in
               validation_plan.committed()["post_observation_amendments"]}
        self.assertIn("A8", ids)
        self.assertIn("1.43x", ids["A8"]["amendment"])

    # --- Story 10.4d: A10-A16, recorded at their IMPLEMENTED scope -------

    def _ids(self):
        return {a["id"]: a for a in
                validation_plan.committed()["post_observation_amendments"]}

    def test_the_2026_12_24_amendments_are_all_recorded(self):
        ids = self._ids()
        for n in range(10, 17):
            self.assertIn("A%d" % n, ids,
                          "the sprint change proposal's register names A%d "
                          "and this one does not" % n)

    def test_each_one_declares_its_implementation_state(self):
        ids = self._ids()
        for n in range(10, 17):
            a = ids["A%d" % n]
            self.assertTrue(a.get("state", "").strip(),
                            "A%d records no implementation state, so a "
                            "reader cannot tell a shipped amendment from a "
                            "proposed one" % n)

    def test_a13_is_pending_because_the_shipped_segment_sizes_contradict_it(self):
        """The case the acceptance criterion names: recording A13 as
        implemented must fail. `witness.DURING_SAMPLES` is 15 and A13 requires
        a measured `n_eff >= 20`, which python does not reach until ~120 s --
        so the claim is not merely unimplemented, it is contradicted."""
        import witness
        a13 = self._ids()["A13"]
        self.assertIn("PENDING", a13["state"])
        self.assertNotIn("IMPLEMENTED", a13["state"])
        self.assertIn("n_eff", a13["amendment"])
        self.assertEqual(witness.DURING_SAMPLES, 15)
        self.assertIn(str(witness.DURING_SAMPLES), a13["amendment"],
                      "the contradiction must name the shipped size, or the "
                      "pending state reads as mere absence")

    def test_the_pending_amendments_say_what_each_awaits(self):
        ids = self._ids()
        for n in (12, 13, 14, 15):
            a = ids["A%d" % n]
            self.assertIn("PENDING", a["state"], a["id"])
            self.assertIn("AWAITS", a["amendment"],
                          "A%d is pending and does not say what it awaits"
                          % n)

    def test_the_implemented_amendments_are_the_three_that_shipped(self):
        """A11 and A16 shipped whole; A10 shipped in part. Nothing else
        claims to be implemented, because nothing else is."""
        ids = self._ids()
        implemented = sorted(k for k in ids
                             if "IMPLEMENTED" in ids[k].get("state", ""))
        self.assertEqual(implemented, ["A10", "A11", "A16"])
        self.assertEqual(ids["A10"]["state"], "IMPLEMENTED IN PART")
        self.assertIn("PENDING", ids["A10"]["amendment"],
                      "A10's unshipped half must be named, not implied by "
                      "`IN PART`")

    def test_a11_does_not_claim_the_sweep(self):
        """The axis and the class shipped; the sweep that would put a
        measured effect on the axis did not."""
        a11 = self._ids()["A11"]
        self.assertIn("calibration-run", a11["amendment"])
        self.assertIn("NOT RUN", a11["amendment"].upper())
        self.assertIn("no calibration run exists", a11["amendment"])

    def test_the_register_is_rendered_with_its_states(self):
        with open(validation_plan.DOCUMENT) as fh:
            flat = " ".join(fh.read().split())
        self.assertIn("| # | state | observed | amendment |", flat)
        for n in range(10, 17):
            self.assertIn("| A%d |" % n, flat)
        self.assertIn("A13 is *contradicted*", flat)


class TheSupersededHashesStayResolvable(unittest.TestCase):
    """Story 10.4d moved this artifact's content hash, and 141 runs on disk
    carry `plan-b080e05fda96` in their own conditions. A document citing a
    hash that resolves to nothing is a silently orphaned citation."""

    HERE = os.path.dirname(os.path.abspath(__file__))

    def _register(self):
        return validation_plan.committed()["superseded_registrations"]

    def test_the_superseded_entry_states_its_own_population(self):
        """`60 clean-arm runs` here and `all 58 clean runs` in the amendment
        register and rungs.json count two different populations of one
        corpus, and sat in the same artifact pair saying so nowhere."""
        entry = [e for e in self._register()
                 if e["content_sha256_prefix"] == "b080e05fda96"][0]
        pop = entry["which_population_the_counts_are_over"]
        self.assertIn("DECLARE each corpus", pop)
        self.assertIn("29 go + 29 python + 1 node + 1 java", pop)
        self.assertIn("58", pop)
        with open(validation_plan.DOCUMENT) as fh:
            flat = " ".join(fh.read().split())
        self.assertIn("Which population `b080e05fda96`'s counts are over",
                      flat)
        amendment = [a for a in
                     validation_plan.committed()["post_observation_amendments"]
                     if a["id"] == "A13"][0]
        self.assertIn("58 counts the two COMPLETED clean arms",
                      amendment["amendment"])

    def test_the_provenance_sentences_are_this_artifact_s_own(self):
        """`records.register`'s defaults describe the reference load and the
        selection rule, neither of which is registered here, so this
        artifact published provenance prose about another one. The block is
        outside `content_sha256`, so correcting it moved no hash."""
        block = validation_plan.committed()["registration"]
        self.assertNotEqual(block["why_one_hash"], records.WHY_ONE_HASH)
        self.assertNotEqual(block["fixed_before"], records.FIXED_BEFORE)
        self.assertNotIn("selection rule", block["why_one_hash"])
        self.assertIn("PRE-registration", block["fixed_before"])
        self.assertIn("post_observation_amendments", block["fixed_before"])

    def test_both_superseded_hashes_are_preserved(self):
        prefixes = [s["content_sha256_prefix"] for s in self._register()]
        self.assertIn("34b54a82af81", prefixes)
        self.assertIn("b080e05fda96", prefixes)

    def test_the_live_hash_is_not_listed_as_superseded(self):
        live = validation_plan.committed()["registration"]["content_sha256"]
        for s in self._register():
            self.assertNotEqual(s["content_sha256_prefix"], live[:12],
                                "the live registration is not superseded")

    def test_each_one_records_what_it_applied_to(self):
        for s in self._register():
            self.assertTrue(s["what_it_applied_to"].strip())
            self.assertTrue(s["what_changed"].strip())
            self.assertIn("NONE", s["thresholds_changed"],
                          "a hash move that touched a threshold would need a "
                          "different statement than this register makes")

    def test_the_thresholds_really_did_not_move(self):
        """Asserted against the committed numbers, not against the claim: the
        register says the four candidate bands and the tolerance are
        byte-identical across the change, and a band is recomputed from the
        tuning runs on every regeneration, so this holds the claim to the
        arithmetic."""
        ct = validation_plan.candidate_thresholds()
        committed_ct = validation_plan.committed()["candidate_thresholds"]
        self.assertEqual(
            json.dumps(ct, sort_keys=True),
            json.dumps(committed_ct, sort_keys=True))
        self.assertEqual(
            committed_ct["window_range_ratio"]["candidate_tolerance"],
            validation_plan.CANDIDATE_AMPLITUDE_TOLERANCE)

    def test_the_run_census_under_the_superseded_hash_recomputes(self):
        """A PINNED HISTORICAL COUNT: every future run carries the current
        hash, so the census under a superseded one is fixed forever. Read out
        of the committed runs rather than trusted."""
        counts = {}
        for rid in records.all_run_ids():
            rec = records.read_run(rid)
            if rec is None:
                continue
            if "plan-b080e05fda96" not in records.run_conditions(rec):
                continue
            counts[records.run_corpus(rec)] = \
                counts.get(records.run_corpus(rec), 0) + 1
        total = sum(counts.values())
        entry = [s for s in self._register()
                 if s["content_sha256_prefix"] == "b080e05fda96"][0]
        applied = entry["what_it_applied_to"]
        self.assertIn("%d runs" % total, applied)
        self.assertIn("%d clean-arm" % counts[records.CORPUS_CLEAN], applied)
        self.assertIn("%d retained instability-ladder"
                      % counts[records.CORPUS_INSTABILITY], applied)
        self.assertIn("%d diagnostic-corpus"
                      % counts[records.CORPUS_DIAGNOSTIC], applied)
        scheduled = sum(len(v) for v in records.campaign_runs().values())
        self.assertIn("%d scheduled attempts" % scheduled, applied)

    def test_the_register_is_rendered(self):
        with open(validation_plan.DOCUMENT) as fh:
            flat = " ".join(fh.read().split())
        self.assertIn("## Superseded registrations", flat)
        self.assertIn("`b080e05fda96`", flat)
        self.assertIn("`34b54a82af81`", flat)


class TheRegimeDiagnosticBarIsRegistered(unittest.TestCase):
    """The bar existed only as a code constant: `records.run_corpus` honoured
    it while records.json, RECORDS.md and this plan carried zero occurrences
    of `regime-diagnostic`, so a reader of the registered plan concluded that
    only instability cases were barred."""

    def _sep(self):
        return validation_plan.committed()["run_class_separation"]

    def test_every_declared_marker_carries_a_bar(self):
        markers = self._sep()["markers"]
        self.assertEqual(sorted(markers), sorted(records.RUN_MARKERS))
        for m, text in markers.items():
            self.assertIn("barred from", text.lower(), m)

    def test_the_diagnostic_bar_names_what_it_bars(self):
        bar = self._sep()["markers"]["regime-diagnostic"]
        for expected in ("band fitting", "validation statistics",
                         "published baseline"):
            self.assertIn(expected, bar)

    def test_the_count_it_bars_recomputes(self):
        n = sum(len(v) for v in
                records.admissible_runs(records.CORPUS_DIAGNOSTIC).values())
        self.assertIn("%d runs declare this marker" % n,
                      self._sep()["markers"]["regime-diagnostic"])

    def test_both_bar_counts_are_derived_rather_than_typed(self):
        """`instability-case` typed "56 attempts are retained ... 32 of them
        carry a usable verdict" by hand, duplicating this suite's own pinned
        LADDER_RETAINED and LADDER_COUNTED. The retained figure is now read
        out of the corpus by `declared_corpus_census`; the usable-verdict
        tally is NOT restated at all, because deriving it needs a verdict per
        run and this function runs on every regeneration."""
        census = validation_plan.declared_corpus_census()
        bar = self._sep()["markers"]["instability-case"]
        self.assertEqual(census[records.CORPUS_INSTABILITY],
                         AnInjectedRunIsNotACleanRun.LADDER_RETAINED,
                         "the census and the suite's pinned historical count "
                         "must agree, or one of them is wrong")
        self.assertIn("%d runs declare this marker"
                      % census[records.CORPUS_INSTABILITY], bar)
        self.assertNotIn(
            str(AnInjectedRunIsNotACleanRun.LADDER_COUNTED), bar,
            "a second hand-typed copy of the usable-verdict tally is what "
            "this bar carried before; it names report_validation.py instead")
        self.assertIn("report_validation.py", bar)

    def test_the_census_counts_declared_markers_not_admissible_runs(self):
        """Which population, asserted by the two differing. A bar excludes a
        run whether or not it was a valid measurement, so the census counts
        what a record DECLARES; the clean corpus is where the two diverge
        (61 declared, 60 admissible), which is why the superseded-hash entry
        states its own population."""
        census = validation_plan.declared_corpus_census()
        admissible = sum(len(v) for v in
                         records.admissible_runs(records.CORPUS_CLEAN).values())
        self.assertGreater(census[records.CORPUS_CLEAN], admissible,
                           "if these ever agree the case below proves "
                           "nothing; re-derive rather than loosening it")

    def test_the_scheduled_attempt_count_is_read_from_the_records(self):
        scheduled = sum(
            1 for rid in records.all_run_ids()
            if records.read_run(rid) is not None
            and records.campaign_attempt(records.read_run(rid)) is not None)
        self.assertEqual(
            validation_plan.declared_corpus_census()["_scheduled_phase_2a"],
            scheduled)
        self.assertIn("of which %d are the campaign's scheduled attempts"
                      % scheduled,
                      self._sep()["markers"]["regime-diagnostic"])

    def test_a_marker_added_without_a_bar_stops_the_regeneration(self):
        """The direction a hand-written list cannot see. The markers block is
        indexed over `records.RUN_MARKERS`, so a marker with no bar raises
        rather than being silently omitted from the registered plan."""
        real = records.RUN_MARKERS
        records.RUN_MARKERS = real + ("some-new-marker",)
        try:
            with self.assertRaises(KeyError):
                validation_plan.separation_of_run_classes()
        finally:
            records.RUN_MARKERS = real

    def test_the_classes_are_imported_rather_than_restated(self):
        """The list in this plan had already gone stale once: `records`
        carried the fourth class and the plan still declared three."""
        self.assertEqual(self._sep()["classes"], list(records.RUN_CLASSES))
        with open(validation_plan.__file__) as fh:
            src = fh.read()
        self.assertNotIn('"tuning-run", "validation-run"', src,
                         "the class tuple is restated in validation_plan.py; "
                         "it has exactly one definition, in records.py")

    def test_the_bar_is_rendered_as_a_table_over_every_marker(self):
        with open(validation_plan.DOCUMENT) as fh:
            flat = " ".join(fh.read().split())
        self.assertIn("| marker | barred from |", flat)
        for m in records.RUN_MARKERS:
            self.assertIn("| `%s` |" % m, flat)


class TheCalibrationSweepIsDeclaredNotRun(unittest.TestCase):

    def _sweep(self):
        return (validation_plan.committed()["campaign_size"]
                ["calibration_sweep"])

    def test_it_is_declared_as_not_run(self):
        sw = self._sweep()
        self.assertEqual(sw["status"], "NOT RUN")
        self.assertIn("ledger entry 142", sw["why_not"])

    def test_ac_4_is_reported_unmet(self):
        self.assertIn("UNMET", self._sweep()["ac_4_is_unmet"])

    def test_its_runs_are_not_counted_into_the_campaign_total(self):
        """Counting an unrun arm into a total is how a sized plan reads as a
        completed one."""
        cs = validation_plan.committed()["campaign_size"]
        self.assertEqual(cs["total_runs"],
                         cs["clean_runs"] + cs["instability_runs"])
        self.assertGreater(self._sweep()["runs"], 0)
        self.assertNotEqual(cs["total_runs"],
                            cs["clean_runs"] + cs["instability_runs"]
                            + self._sweep()["runs"])

    def test_no_calibration_run_exists_on_disk(self):
        """The claim the plan makes, read off the corpus rather than
        asserted. A later story that records one must correct the plan."""
        self.assertEqual(
            records.admissible_runs(records.CORPUS_CALIBRATION), {})

    def test_the_sweep_is_rendered_with_its_status(self):
        with open(validation_plan.DOCUMENT) as fh:
            flat = " ".join(fh.read().split())
        self.assertIn("### The calibration sweep: **NOT RUN**", flat)
        self.assertIn("**AC-4 is UNMET.**", flat)


class AMissingToolStopsBeforeTheClusterIsTouched(unittest.TestCase):
    """The first supervised launch of the A arm drove 13 attempts over 1.5
    hours and recorded nothing. `systemd-run --user` gives the unit a minimal
    PATH with no /usr/local/go/bin; the recorder is invoked as `go run` at the
    very END of the script, so each attempt warmed up for 2m45s, exited 127,
    and retained a run directory whose run.json held no series at all.

    Two independent defects had to combine for that, and both are fixed here:
    the harness discovered the missing tool far too late, and the ladder's
    fail-fast could not see a harness error however often it repeated."""

    def setUp(self):
        self.here = os.path.dirname(os.path.abspath(records.__file__))

    def _src(self, name):
        with open(os.path.join(self.here, name)) as fh:
            return fh.read()

    def test_the_harness_refuses_a_missing_toolchain_without_a_cluster(self):
        """Behavioural, not structural: run the real script with a PATH that
        holds nothing, and require it to die naming the tool. It must not
        reach the cluster, so this is safe to run in the gate."""
        # Drop exactly one variable: the directories that carry a `go`.
        # Everything else keeps working, so a failure here is about the
        # toolchain check and not about a crippled environment.
        kept = [d for d in os.environ.get("PATH", "").split(os.pathsep)
                if d and not os.path.exists(os.path.join(d, "go"))]
        self.assertTrue(kept, "no usable PATH left to test with")
        env = dict(os.environ)
        env["PATH"] = os.pathsep.join(kept)
        self.assertIsNone(shutil.which("go", path=env["PATH"]),
                          "go is still reachable; the test proves nothing")
        proc = subprocess.run(
            [shutil.which("bash") or "/bin/bash",
             os.path.join(self.here, "run-calibration.sh"),
             "go", "bootstrap"],
            capture_output=True, text=True, timeout=60, env=env,
            cwd=self.here)
        self.assertNotEqual(proc.returncode, 0)
        out = proc.stdout + proc.stderr
        self.assertIn("is not on PATH", out,
                      "a missing tool must be named, not discovered as a "
                      "bare 127 after the warm-up ladder has been driven")
        self.assertNotIn("ladder:", out,
                         "load was driven before the tool check; the whole "
                         "point is to refuse BEFORE touching the cluster")

    def test_the_tool_check_covers_the_recorder_s_own_toolchain(self):
        """`go` is the one that actually broke. Checking kubectl and curl
        while leaving it out would have caught nothing."""
        src = self._src("run-calibration.sh")
        m = re.search(r"for tool in ([a-z0-9 ]+); do", src)
        self.assertIsNotNone(m, "no tool preflight in the harness")
        tools = set(m.group(1).split())
        self.assertIn("go", tools)
        # And it must run before the recorder is actually invoked -- the
        # INVOCATION, not the comment above the check that quotes it.
        invocation = src.index('&& go run ./cmd/scaleout-recorder')
        self.assertLess(src.index("for tool in"), invocation)

    def test_a_harness_error_can_trip_fail_fast(self):
        """The branch used to `continue` straight past the counter, so no
        number of consecutive harness errors could ever stop the campaign.
        The counter must be incremented inside that branch, before it
        continues, and the fail-fast test must be reachable from it."""
        src = self._src("run-instability-ladder.sh")
        start = src.index("harness error, retained")
        end = src.index("verdict_out=", start)
        branch = src[start:end]
        self.assertIn("CONSECUTIVE_INADMISSIBLE=$(( CONSECUTIVE_INADMISSIBLE + 1 ))",
                      branch,
                      "a harness error produced NO measurement at all: it is "
                      "the strongest evidence of a broken pipeline and must "
                      "count toward fail-fast")
        self.assertIn("FAIL_FAST_AFTER", branch)
        self.assertIn("exit 3", branch)
        self.assertLess(branch.index("CONSECUTIVE_INADMISSIBLE=$(("),
                        branch.index("continue"),
                        "the counter must be incremented before the branch "
                        "gives up on the attempt")

    def test_the_supervisor_refuses_rather_than_retrying_a_missing_tool(self):
        """Retrying cannot put a toolchain on PATH. Forty attempts against a
        missing `go` is the failure this whole class exists for, so the
        supervisor must check once and refuse."""
        src = self._src("supervise-ladder.sh")
        self.assertIn("REFUSING TO START", src)
        self.assertIn("/usr/local/go/bin", src,
                      "the supervisor must repair the minimal PATH that "
                      "systemd-run hands it")
        # The check has to precede the attempt loop, or it is just a slower
        # way of failing once per attempt.
        self.assertLess(src.index("REFUSING TO START"),
                        src.index("while [ \"$attempt\""))


class AnInjectedRunIsNotACleanRun(unittest.TestCase):
    """Story 10.4a. `instability-case` is a MARKER; `validation-run` is the
    CLASS an instability run declares so that A7's exclusivity check has
    something to accept. Every consumer that counts a corpus must test the
    marker FIRST.

    report_validation.py tested the class first, so all 45 instability runs
    recorded after the ladder began declaring a class were counted as clean
    validation runs. The damage was not cosmetic: go's clean arm read 37
    passing instead of 29, which reported its exact one-sided bound as 7.78%
    rather than the true 9.81%; python's COMPLETED 29/29 arm was reported
    REJECTED on the strength of an injected run; and java's and node's real
    clean-arm rejections were attributed to instability runs recorded hours
    later, because the rejection was assigned unconditionally so the LAST one
    in sort order won.
    """

    HERE = os.path.dirname(os.path.abspath(__file__))

    # collect() re-judges every run on disk and classifies all 56 instability
    # attempts, which takes most of a minute. Four cases need it, so it runs
    # ONCE here rather than per case -- `make verify` is the whole gate and a
    # two-minute suite gets run less often than a ten-second one.
    @classmethod
    def setUpClass(cls):
        cls.collected = report_validation.collect()

    # The corrected historical counts. Pinned deliberately: reproducing them
    # is the acceptance criterion for 10.4a, so they are read out of the
    # committed corpus rather than recomputed by the same code under test.
    # Adding runs to calibration/runs is expected to require updating these.
    CLEAN_PASSING = {"go": 29, "java": 0, "node": 0, "python": 29}
    CLEAN_INVALID = {"go": 0, "java": 0, "node": 0, "python": 1}
    FIRST_REJECTION = {
        "java": "20261223T041410Z-java-validation-r1",
        "node": "20261223T040717Z-node-validation-r1",
        "go": None,
        "python": None,
    }
    LADDER_RETAINED = 56
    LADDER_COUNTED = 32

    def test_a_marker_and_a_class_are_disjoint_vocabularies(self):
        self.assertNotIn("instability-case", records.RUN_CLASSES,
                         "promoting the marker to a class would make every "
                         "instability run declare two classes and be refused "
                         "by A7 -- the asymmetry is the design, not a bug")
        self.assertFalse(set(records.RUN_CLASSES) & set(records.RUN_MARKERS),
                         "a condition cannot be both a class and a marker")

    def test_a_run_carrying_both_is_routed_to_the_ladder(self):
        rec = {"conditions": "runtime-go,validation-run,instability-case,"
                             "barred-from-baselines"}
        self.assertEqual(records.run_corpus(rec), records.CORPUS_INSTABILITY)
        # And the class is still declared, so A7 still has one to accept.
        self.assertEqual(records.run_classes(rec), ["validation-run"])

    def test_a_clean_run_is_still_a_clean_run(self):
        rec = {"conditions": "runtime-go,validation-run,barred-from-baselines"}
        self.assertEqual(records.run_corpus(rec), records.CORPUS_CLEAN)

    def test_the_reporter_counts_a_calibration_run_as_neither_arm(self):
        """Story 10.4d, the fifth consumer. report_validation's branch chain
        has no `else`, which is correct once run_corpus stops raising: a
        calibration run reaches neither the clean-arm counters nor the
        ladder. Driven through `collect()` over a planted corpus, so the
        branch itself is exercised rather than the classifier alone."""
        d = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, d, True)
        real = records.RUNS
        records.RUNS = d
        self.addCleanup(setattr, records, "RUNS", real)
        # No cache clear: the index is keyed on the realpath of RUNS, so
        # the temp dir gets its own entry and the real corpus keeps its own.
        run_id = "20261226T000000Z-go-calibration-rung1"
        os.makedirs(os.path.join(d, run_id))
        with open(os.path.join(d, run_id, "run.json"), "w") as fh:
            json.dump({"offered_rate": 200, "cpu_limit": "250m",
                       "replicas_from": 1, "replicas_to": 1,
                       "mode": "bootstrap", "image_digest": "sha256:abc",
                       "conditions": "runtime-go,rate-200,calibration-run"},
                      fh)
        with open(os.path.join(d, run_id, "scaleout-samples-x.jsonl"),
                  "w") as fh:
            for _ in range(10):
                fh.write(json.dumps({"served_rate_per_cpu": 10,
                                     "p95_latency_ms": 1.0,
                                     "pod": "solo"}) + "\n")
        _, clean, ladder = report_validation.collect()
        for rt in validation_plan.RUNTIMES:
            self.assertEqual(clean[rt]["passing"], 0, rt)
            self.assertEqual(clean[rt]["invalid"], 0, rt)
            self.assertIsNone(clean[rt]["rejected_by"], rt)
            self.assertEqual(ladder[rt], [], rt)

    def test_the_corrected_reporter_reproduces_the_historical_counts(self):
        _, clean, _ = self.collected
        for rt in validation_plan.RUNTIMES:
            self.assertEqual(clean[rt]["passing"], self.CLEAN_PASSING[rt],
                             "%s clean passing" % rt)
            self.assertEqual(clean[rt]["invalid"], self.CLEAN_INVALID[rt],
                             "%s clean invalid" % rt)
        # The bound follows from the count, and the count was what moved.
        self.assertAlmostEqual(
            validation_plan.exact_upper_bound(clean["go"]["passing"]),
            0.0981, places=4,
            msg="go's bound is 9.81% at 29 runs; it read 7.78% at the "
                "inflated 37")

    def test_the_reporter_and_the_shared_selector_agree(self):
        """report_validation judges separately on purpose -- it needs the
        GATE verdict, not admissibility alone -- so the two are not
        redundant. But nothing held them to AGREEING, and they already
        differed on how a judge exception is treated. Passing must be a
        subset of admissible."""
        import records
        _, clean, _ = self.collected
        admissible = records.admissible_runs(records.CORPUS_CLEAN)
        for rt in ("go", "java", "node", "python"):
            n_pass = clean[rt]["passing"]
            if isinstance(n_pass, list):
                n_pass = len(n_pass)
            n_adm = len(admissible.get(rt, []))
            self.assertLessEqual(
                n_pass, n_adm,
                "%s: %d reported passing but only %d admissible -- passing "
                "is a strict subset of admissible" % (rt, n_pass, n_adm))

    def test_the_first_rejection_is_the_one_reported(self):
        _, clean, _ = self.collected
        for rt, expected in self.FIRST_REJECTION.items():
            self.assertEqual(clean[rt]["rejected_by"], expected,
                             "%s rejected_by" % rt)
            if expected is not None:
                self.assertIn("-validation-", expected)
                self.assertNotIn("-instability-", expected)

    def test_first_rejection_wins_over_a_later_one(self):
        """The ordering itself, on synthetic input, so the real corpus is not
        the only thing holding it."""
        state = {"rejected_by": None}
        for run_id in ("aaa-validation-r1", "zzz-validation-r9"):
            if state["rejected_by"] is None:
                state["rejected_by"] = run_id
        self.assertEqual(state["rejected_by"], "aaa-validation-r1")
        # and the shape the defect had
        bad = {"rejected_by": None}
        for run_id in ("aaa-validation-r1", "zzz-validation-r9"):
            bad["rejected_by"] = run_id
        self.assertEqual(bad["rejected_by"], "zzz-validation-r9",
                         "this is what unconditional assignment did")

    def test_retained_attempts_are_distinguished_from_counted_runs(self):
        _, _, ladder = self.collected
        retained = sum(len(v) for v in ladder.values())
        counted = sum(1 for v in ladder.values() for c in v
                      if c["verdict"] in classify_instability.USABLE_VERDICTS)
        self.assertEqual(retained, self.LADDER_RETAINED)
        self.assertEqual(counted, self.LADDER_COUNTED)
        self.assertGreater(retained, counted,
                           "every attempt is retained and only some count; a "
                           "report showing one number hides the difference")

    def test_the_campaign_resume_counter_uses_the_same_classifier(self):
        """Extract and run the resume block, and require it to agree with the
        reporter run for run. Two consumers that count the same corpus must
        not each carry their own condition test -- they both carried one, and
        both had it the same wrong way round."""
        path = os.path.join(self.HERE, "run-validation-campaign.sh")
        with open(path) as fh:
            src = fh.read()
        marker = "STATE=$(python3 - <<'PY'"
        start = src.index(marker) + len(marker)
        code = src[start:src.index("\nPY\n", start)]
        self.assertIn("records.run_corpus", code,
                      "the resume counter must use the shared classifier, "
                      "not its own `validation-run` test")
        ns = {}
        out = io.StringIO()
        with contextlib.redirect_stdout(out):
            exec(compile(code, "<resume>", "exec"), ns)
        state = json.loads(out.getvalue())
        _, clean, _ = self.collected
        for rt in validation_plan.RUNTIMES:
            self.assertEqual(state[rt]["passed"], clean[rt]["passing"],
                             "%s: resume and report disagree" % rt)
            self.assertEqual(state[rt]["rejected_by"], clean[rt]["rejected_by"],
                             "%s: resume and report disagree on the "
                             "rejection" % rt)

    def test_no_consumer_classifies_a_corpus_on_its_own(self):
        """The structural check, so a consumer added later fails the suite
        rather than quietly repeating this bug. Only records.py may name the
        class markers in a corpus test; everyone else goes through
        run_corpus."""
        offenders = self._conds_tests_naming("validation-run")
        self.assertEqual(offenders, [],
                         "these classify a corpus without the shared "
                         "classifier: %s" % offenders)

    def _conds_tests_naming(self, class_name):
        offenders = []
        for name in sorted(os.listdir(self.HERE)):
            if not (name.endswith(".py") or name.endswith(".sh")):
                continue
            if name in ("records.py",) or name.startswith("test_"):
                continue
            with open(os.path.join(self.HERE, name)) as fh:
                body = fh.read()
            for line in body.splitlines():
                stripped = line.strip()
                if stripped.startswith("#"):
                    continue
                if ('"%s"' % class_name in line
                        or "'%s'" % class_name in line) \
                        and " in conds" in line:
                    offenders.append("%s: %s" % (name, stripped))
        return offenders

    def test_no_consumer_classifies_the_fourth_class_on_its_own(self):
        """Story 10.4d, the analogous rule. A consumer testing
        `"calibration-run" in conds` has its own classifier again, and would
        have to be found by hand the next time the vocabulary grows."""
        offenders = self._conds_tests_naming("calibration-run")
        self.assertEqual(offenders, [],
                         "these classify the calibration corpus without the "
                         "shared classifier: %s" % offenders)

    def test_no_consumer_classifies_the_tuning_corpus_on_its_own(self):
        """`tuning-run`'s own case. `records.discover_tuning_runs` requires
        the class POSITIVELY, which is the audited bypass, and it lives in
        `records.py` -- the one file the scan excludes. Any other consumer
        reading the raw conditions has a second classifier."""
        offenders = self._conds_tests_naming("tuning-run")
        self.assertEqual(offenders, [],
                         "these classify the tuning corpus without the "
                         "shared classifier: %s" % offenders)

    def test_no_consumer_classifies_the_baseline_corpus_on_its_own(self):
        """`baseline-run`'s own case, for the same reason: the positive
        requirement in `records.derive_baseline` is the audited bypass and is
        excluded with `records.py`."""
        offenders = self._conds_tests_naming("baseline-run")
        self.assertEqual(offenders, [],
                         "these classify the baseline corpus without the "
                         "shared classifier: %s" % offenders)

    def test_every_declared_class_is_scanned_and_comes_back_clean(self):
        """The RESULT of the scan, for every class, not just that it ran.

        This looped over RUN_CLASSES, discarded `_conds_tests_naming`'s
        return value -- the helper raises nothing -- and then pinned
        `len(records.RUN_CLASSES) == 4`, so the only real assertion was a
        hardcoded count, the pattern AGENTS.md records as removed from
        `test_compile.py` and `test_split.py`. All four classes are expected
        to come back EMPTY: the two audited raw-conditions bypasses are in
        `records.py`, which the scan excludes.
        """
        for cls in records.RUN_CLASSES:
            offenders = self._conds_tests_naming(cls)
            self.assertEqual(offenders, [],
                             "%s is classified outside the shared "
                             "classifier: %s" % (cls, offenders))

    def test_the_count_of_classes_with_a_rule_is_derived_not_pinned(self):
        """A fifth class added to RUN_CLASSES with no dedicated case of its
        own would simply be scanned by the loop above and agree with itself.
        The guard is therefore the set of classes this suite names in a
        case of their own, read out of this file, against RUN_CLASSES
        itself -- so the count follows from the vocabulary instead of being
        typed beside it."""
        with open(os.path.join(self.HERE, "test_validation_plan.py")) as fh:
            src = fh.read()
        named = set(re.findall(r"_conds_tests_naming\(\s*[\"']([a-z-]+)[\"']",
                               src))
        self.assertEqual(
            named, set(records.RUN_CLASSES),
            "every declared class needs a case of its own here, as 10.4d "
            "added for the fourth; missing: %s, unknown: %s"
            % (sorted(set(records.RUN_CLASSES) - named),
               sorted(named - set(records.RUN_CLASSES))))


class TheEnvironmentIsSampledThroughoutTheRecording(unittest.TestCase):
    """Story 10.4b Phase 1. One snapshot per run cannot place a transient
    host event against a 10s window, and loadavg could not separate the
    regimes at all (regime B lies inside regime A for both runtimes)."""

    HERE = os.path.dirname(os.path.abspath(__file__))

    def harness(self):
        with open(os.path.join(self.HERE, "run-calibration.sh")) as fh:
            return fh.read()

    def test_the_sampler_runs_for_the_whole_recording(self):
        src = self.harness()
        self.assertIn("env_sampler >/dev/null 2>&1 &", src)
        start = src.index("env_sampler >/dev/null 2>&1 &")
        rec = src.index("&& go run ./cmd/scaleout-recorder")
        self.assertLess(start, rec, "the sampler must start before the "
                                    "recording, not after it")
        self.assertLess(rec, src.index('kill "$ENV_SAMPLER_PID"', rec),
                        "and must be stopped after it")

    def test_the_interval_resolves_a_ten_second_window(self):
        src = self.harness()
        body = src[src.index("env_sampler() {"):src.index("env_sampler >/dev/null")]
        m = re.search(r"sleep (\d+)", body)
        self.assertIsNotNone(m, "the sampler must sleep between ticks")
        self.assertLessEqual(int(m.group(1)), 10,
                             "a sampling interval above 10s cannot resolve "
                             "PSI's own 10s window")

    def test_it_records_counters_not_only_averages(self):
        body = self.harness()
        for field in ("psi_cpu_some_total", "pod_throttled_usec",
                      "pod_nr_throttled", "pod_usage_usec"):
            self.assertIn(field, body, "%s is a monotonic counter, so a "
                                       "per-tick delta is exact" % field)

    def test_an_absent_source_is_null_not_zero(self):
        body = self.harness()
        self.assertIn(":-null}", body,
                      "an unreadable figure must not be indistinguishable "
                      "from a measured zero")

    def test_the_sampler_emits_parseable_json(self):
        """Run the real sampler function and parse what it writes. The first
        version emitted `"psi_cpu_some_avg10":avg10=0.14`, which is not
        JSON, and only running it showed that."""
        src = self.harness()
        body = src[src.index('ENV_SERIES="$OUT/environment-series.jsonl"'):
                   src.index("env_sampler >/dev/null")]
        tmp = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, tmp, True)
        script = (
            "set -u\nNS=cloudbench\nSERVICE=catalog\nOUT=%s\n" % tmp
            + body
            + '\nenv_sampler >/dev/null 2>&1 &\nP=$!\nsleep 6\nkill $P 2>/dev/null\nwait $P 2>/dev/null\n')
        proc = subprocess.run([shutil.which("bash") or "/bin/bash", "-c", script],
                              capture_output=True, text=True, timeout=60)
        path = os.path.join(tmp, "environment-series.jsonl")
        if not os.path.isfile(path):
            self.skipTest("sampler wrote nothing (no /proc or no cluster): %s"
                          % (proc.stderr[:200],))
        with open(path) as fh:
            rows = [json.loads(l) for l in fh if l.strip()]
        self.assertTrue(rows, "no rows written")
        for row in rows:
            for field in ("t", "ts", "psi_cpu_some_total", "loadavg1"):
                self.assertIn(field, row)
            self.assertIsNotNone(row["psi_cpu_some_total"],
                                 "PSI is present on this host, so a null "
                                 "here means the parsing is wrong")

    def test_the_sampler_does_not_displace_the_workload_cleanup(self):
        """The defect: a second `trap ... EXIT` REPLACES the first in bash, so
        installing one for the sampler silently removed the one that stops the
        load generator -- leaving 200 req/s running into the next run."""
        src = self.harness()
        traps = re.findall(r"^\s*trap\s+(.*?)\s+EXIT\s*$", src, re.M)
        self.assertEqual(len(traps), 1,
                         "exactly one EXIT trap may be installed; a second "
                         "replaces the first. Found: %r" % (traps,))
        body = src[src.index("cleanup() {"):src.index("trap cleanup EXIT")]
        self.assertIn("stop_load", body,
                      "the surviving trap must still stop the load")
        self.assertIn("ENV_SAMPLER_PID", body,
                      "and must also stop the sampler, since it cannot have "
                      "a trap of its own")

    def test_a_sampled_run_declares_that_it_was_sampled(self):
        """The sampler runs on the measured host for the whole recording, so
        a sampled run is NOT under the same conditions as the 32 recorded
        before it -- and records.py compares condition sets. Without a tag
        the two populations compare as identical when they are not."""
        src = self.harness()
        line = [l for l in src.split("\n") if l.startswith("CONDITIONS=")]
        self.assertEqual(len(line), 1, "one CONDITIONS assignment expected")
        self.assertIn("env-sampler-5s", line[0],
                      "a run carrying the sampler must declare it")
        # And it must PARTITION the corpus: every run recorded before Story
        # 10.4b (2026-12-25) predates the sampler and must not carry it, or
        # the tag distinguishes nothing. Runs from 10.4b onward may.
        import records
        SAMPLER_FROM = "20261225"
        early = []
        for rid in records.all_run_ids():
            try:
                rec = records._run_record(rid)
            except Exception:
                continue
            if "env-sampler-5s" not in str(rec.get("conditions", "")):
                continue
            if rid[:8] < SAMPLER_FROM:
                early.append(rid)
        self.assertEqual(
            early, [],
            "these predate the sampler yet declare it, so the condition "
            "set no longer says which runs were sampled: %s" % early)

    def test_the_sampler_reads_each_source_once_per_tick(self):
        """Its own footprint is part of the measured condition, and this
        campaign's subject is whether a host transient moves a
        sub-millisecond p95."""
        src = self.harness()
        body = src[src.index("env_sampler() {"):src.index("env_sampler >/dev/null")]
        # The PER-TICK loop only: resolving the pod uid happens once, before
        # it, and costs nothing per sample.
        loop = body[body.index("while :; do"):]
        code = "\n".join(l for l in loop.split("\n")
                         if not l.lstrip().startswith("#"))
        self.assertLessEqual(
            code.count("awk"), 3,
            "one awk per source per tick; %d found in the loop"
            % code.count("awk"))
        self.assertNotIn("head -1", code,
                         "`awk ... | head -1` is two processes where "
                         "`awk ...{...;exit}` is one")

    def test_an_unreadable_psi_source_still_emits_json(self):
        """The defect: `${x:+...}` expands to the EMPTY STRING when x is
        unset, so a host without /proc/pressure emitted
        `"psi_cpu_some_avg10":,` -- and every line of the series was lost.
        Every other field used `${x:-null}`; these two did not."""
        src = self.harness()
        body = src[src.index('ENV_SERIES="$OUT/environment-series.jsonl"'):
                   src.index("env_sampler >/dev/null")]
        code = "\n".join(l for l in body.split("\n")
                         if not l.lstrip().startswith("#"))
        self.assertNotIn(":+", code,
                         "`${x:+...}` yields an empty token, not null; use "
                         "`${x:-null}` so an absent source stays JSON")
        # Run the emission with PSI forced unreadable.
        tmp = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, tmp, True)
        patched = body.replace("/proc/pressure/cpu", "/nonexistent/pressure/cpu")
        patched = patched.replace("/proc/pressure/io", "/nonexistent/pressure/io")
        script = ("set -u\nNS=cloudbench\nSERVICE=catalog\nOUT=%s\n" % tmp
                  + patched
                  + '\nenv_sampler >/dev/null 2>&1 &\nP=$!\nsleep 6\n'
                    'kill $P 2>/dev/null\nwait $P 2>/dev/null\n')
        subprocess.run([shutil.which("bash") or "/bin/bash", "-c", script],
                       capture_output=True, text=True, timeout=60)
        path = os.path.join(tmp, "environment-series.jsonl")
        if not os.path.isfile(path):
            self.skipTest("sampler wrote nothing on this host")
        with open(path) as fh:
            rows = [l for l in fh if l.strip()]
        self.assertTrue(rows, "no rows written")
        for line in rows:
            row = json.loads(line)   # the assertion: it must still parse
            self.assertIsNone(row["psi_cpu_some_avg10"],
                              "an unreadable source must be null, not 0")
            self.assertIsNone(row["psi_cpu_some_total"])
            self.assertIsNone(row["psi_io_some_total"])
            self.assertIsNotNone(row["ts"],
                                 "the rest of the row must survive")


if __name__ == "__main__":
    unittest.main(verbosity=2)
