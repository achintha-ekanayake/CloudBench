#!/usr/bin/env python3
"""The frozen validation plan, and the checker that reads it.

What these cases are for: the plan's whole value is that nothing in it can be
chosen after a result is seen. So the suite checks that the thresholds are
frozen in a place that does NOT unblock the baselines, that the checker reads
them from the plan rather than carrying its own copy, and that admissibility
is decided before either gate -- an inadmissible run must not be reported as a
threshold rejection.
"""

import json
import os
import shutil
import sys
import tempfile
import unittest

import accept_run
import records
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


if __name__ == "__main__":
    unittest.main(verbosity=2)
