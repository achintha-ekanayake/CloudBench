#!/usr/bin/env python3
"""Golden tests for analyse-e1.py -- what an E1 run may and may not claim.

stdlib unittest only, by project convention: `make verify` runs this beside
check-calibration, check-trace-replay and check-probe with no third-party
imports available.

The point of these tests is the same as check-probe's: the thing that
decides whether a figure may appear in the paper must itself be held to
fixtures, because a grader that passes everything is indistinguishable
from no grader at all. Two of the cases below (stale metadata, a scale()
refused autoscaler_owned) are failures this project has actually hit.
"""

import json
import os
import shutil
import tempfile
import unittest

import importlib.util

HERE = os.path.dirname(os.path.abspath(__file__))
spec = importlib.util.spec_from_file_location(
    "analyse_e1", os.path.join(HERE, "analyse-e1.py"))
analyse = importlib.util.module_from_spec(spec)
spec.loader.exec_module(analyse)


def obs(phase, label, value):
    return {"phase": phase, "label": label, "t": "2026-12-14T00:00:00Z",
            "value": value}


def put(doc, phase, label, value):
    """Replace one observation by (phase, label).

    Index-based edits made every test in this file depend on the fixture's
    exact ordering, so adding an observation retargeted unrelated cases.
    """
    for i, o in enumerate(doc["observations"]):
        if o["phase"] == phase and o["label"] == label:
            doc["observations"][i] = obs(phase, label, value)
            return doc
    raise AssertionError("fixture has no %s/%s to replace" % (phase, label))


def metrics(offered, served, p95, error_rate=0.0):
    return {"p50_ms": p95 / 2, "p95_ms": p95, "p99_ms": p95 * 1.1,
            "error_rate": error_rate, "offered_rate": offered,
            "served_throughput": served}


def resources(desired, ready):
    return {"cpu_millicores": 40, "memory_mib": 20,
            "replicas_desired": desired, "replicas_ready": ready}


def status(target, achieved, state="running"):
    return {"state": state, "target_rate": target, "achieved_rate": achieved}


def fault_status(target, fault_type="", pods=None):
    return {"target": target, "fault_type": fault_type,
            "pod_names": pods or []}


METADATA = {
    "services": [
        {"name": "frontend", "slo": {"latency_p99_ms": 200,
                                     "error_rate_max": 0.01},
         "resources": {"cpu_millicores": 250, "memory_mib": 64}},
        {"name": "catalog", "slo": {"latency_p99_ms": 150,
                                    "error_rate_max": 0.01},
         "resources": {"cpu_millicores": 250, "memory_mib": 256}},
        {"name": "postgres-catalog", "kind": "datastore"},
    ],
    "dependencies": [{"from": "frontend", "to": "catalog"}],
}

CONFIGMAP = """services:
  - name: frontend
    slo: {latency_p99_ms: 200, error_rate_max: 0.01}
    resources: {cpu_millicores: 250, memory_mib: 64}
  - name: catalog
    slo: {latency_p99_ms: 150, error_rate_max: 0.01}
    resources: {cpu_millicores: 250, memory_mib: 256}
"""

DEPLOYMENTS = {"items": [
    {"metadata": {"name": "frontend"}, "spec": {"template": {"spec": {
        "containers": [{"resources": {"limits": {"cpu": "250m",
                                                 "memory": "64Mi"}}}]}}}},
    {"metadata": {"name": "catalog"}, "spec": {"template": {"spec": {
        "containers": [{"resources": {"limits": {"cpu": "250m",
                                                 "memory": "256Mi"}}}]}}}},
]}


def a_clean_run():
    return {
        "run_id": "20261214T000000Z-e1",
        "service": "catalog",
        "rate_low": 200.0,
        "rate_high": 300.0,
        "settle_seconds": 45.0,
        "fault_type": "cpu-stress",
        "observations": [
            obs("metadata", "served_metadata", METADATA),
            obs("metadata", "listed_services",
                {"services": ["frontend", "catalog"]}),
            obs("workload_low", "workload_status", status(200, 199.8)),
            obs("workload_high", "workload_status", status(300, 299.4)),
            obs("workload_back", "workload_status", status(200, 199.6)),
            obs("metrics_healthy", "metrics_catalog",
                metrics(200.0, 200.0, 6.0)),
            obs("metrics_healthy", "resources_catalog", resources(2, 2)),
            obs("metrics_healthy", "workload_status", status(200, 199.8)),
            obs("lifecycle", "resources_before_scale", resources(2, 2)),
            obs("lifecycle", "scale_out_output", "scaled catalog to 3"),
            obs("lifecycle", "resources_after_scale", resources(3, 3)),
            obs("fault_injected", "metrics_catalog",
                metrics(200.0, 180.0, 40.0, 0.1)),
            obs("fault_injected", "resources_catalog", resources(3, 3)),
            obs("fault_injected", "workload_status", status(200, 199.9)),
            obs("fault_injected", "fault_status_catalog",
                fault_status("catalog", "cpu-stress", ["catalog-a"])),
            obs("fault_cleared", "metrics_catalog",
                metrics(200.0, 200.0, 7.0)),
            obs("fault_cleared", "resources_catalog", resources(3, 3)),
            obs("fault_cleared", "workload_status", status(200, 199.9)),
            obs("fault_cleared", "fault_status_catalog",
                fault_status("catalog")),
        ],
    }


class RunDir:
    """A temporary run directory holding e1.json and its side files."""

    def __init__(self, doc, configmap=CONFIGMAP, deployments=DEPLOYMENTS):
        self.dir = tempfile.mkdtemp(prefix="e1-test-")
        doc = dict(doc)
        doc["dir"] = self.dir
        self.doc = doc
        with open(os.path.join(self.dir, "e1.json"), "w") as fh:
            json.dump(doc, fh)
        if configmap is not None:
            with open(os.path.join(self.dir, "configmap-metadata.yaml"),
                      "w") as fh:
                fh.write(configmap)
        if deployments is not None:
            with open(os.path.join(self.dir, "deployments.json"), "w") as fh:
                json.dump(deployments, fh)

    def __enter__(self):
        return self

    def __exit__(self, *exc):
        shutil.rmtree(self.dir, ignore_errors=True)


def verdicts(result):
    return {r["interface"]: r["verdict"] for r in result["rows"]}


class ACleanRunPassesEveryRow(unittest.TestCase):
    def test_all_five_interfaces_pass(self):
        with RunDir(a_clean_run()) as rd:
            res = analyse.judge(rd.doc)
        self.assertEqual(verdicts(res), {
            "Metadata": "PASS", "Workload": "PASS", "Metrics": "PASS",
            "Lifecycle": "PASS", "Fault": "PASS"})

    def test_a_clean_run_is_quotable_as_t1(self):
        with RunDir(a_clean_run()) as rd:
            res = analyse.judge(rd.doc)
        self.assertTrue(res["is_measurement"])
        self.assertTrue(res["may_be_quoted_as_t1"])

    def test_t1_renders_one_row_per_interface(self):
        with RunDir(a_clean_run()) as rd:
            table = analyse.t1_markdown([analyse.judge(rd.doc)])
        for iface in ("Metadata", "Workload", "Metrics", "Lifecycle",
                      "Fault"):
            self.assertIn("| %s |" % iface, table)


class AStaleDeclarationIsNotConsistency(unittest.TestCase):
    """The 2026-12-14 failure: the API served frontend memory_mib 128 for
    hours after the ConfigMap and Deployment had both moved to 64."""

    def test_a_served_declaration_the_configmap_contradicts_fails(self):
        doc = a_clean_run()
        served = json.loads(json.dumps(METADATA))
        served["services"][0]["resources"]["memory_mib"] = 128
        put(doc, "metadata", "served_metadata", served)
        with RunDir(doc) as rd:
            res = analyse.judge(rd.doc)
        self.assertEqual(verdicts(res)["Metadata"], "FAIL")

    def test_the_staleness_is_named_as_a_stale_copy_not_a_chart_error(self):
        doc = a_clean_run()
        served = json.loads(json.dumps(METADATA))
        served["services"][0]["resources"]["memory_mib"] = 128
        put(doc, "metadata", "served_metadata", served)
        with RunDir(doc) as rd:
            res = analyse.judge(rd.doc)
        notes = " ".join(res["rows"][0]["notes"])
        self.assertIn("loads Metadata once at startup", notes)
        self.assertIn("Roll the control-plane Deployment", notes)

    def test_a_deployment_limit_the_declaration_contradicts_fails(self):
        doc = a_clean_run()
        deployments = json.loads(json.dumps(DEPLOYMENTS))
        limits = deployments["items"][0]["spec"]["template"]["spec"][
            "containers"][0]["resources"]["limits"]
        limits["memory"] = "128Mi"
        with RunDir(doc, deployments=deployments) as rd:
            res = analyse.judge(rd.doc)
        self.assertEqual(verdicts(res)["Metadata"], "FAIL")

    def test_list_services_disagreeing_with_metadata_fails(self):
        doc = a_clean_run()
        put(doc, "metadata", "listed_services",
            {"services": ["catalog", "frontend"]})
        with RunDir(doc) as rd:
            res = analyse.judge(rd.doc)
        self.assertEqual(verdicts(res)["Metadata"], "FAIL")

    def test_a_dependency_on_an_undeclared_service_fails(self):
        doc = a_clean_run()
        served = json.loads(json.dumps(METADATA))
        served["dependencies"].append({"from": "catalog", "to": "ghost"})
        put(doc, "metadata", "served_metadata", served)
        with RunDir(doc) as rd:
            res = analyse.judge(rd.doc)
        self.assertEqual(verdicts(res)["Metadata"], "FAIL")


class SetRateIsReadAgainstTheProjectsOwnTolerance(unittest.TestCase):
    def test_the_tolerance_is_the_projects_own_figure(self):
        self.assertEqual(analyse.RATE_TOLERANCE, 0.05)

    def test_an_achieved_rate_below_tolerance_fails(self):
        doc = a_clean_run()
        put(doc, "workload_high", "workload_status", status(300, 240.0))
        with RunDir(doc) as rd:
            res = analyse.judge(rd.doc)
        self.assertEqual(verdicts(res)["Workload"], "FAIL")

    def test_a_target_rate_that_did_not_follow_the_request_fails(self):
        doc = a_clean_run()
        put(doc, "workload_high", "workload_status", status(200, 199.9))
        with RunDir(doc) as rd:
            res = analyse.judge(rd.doc)
        self.assertEqual(verdicts(res)["Workload"], "FAIL")

    def test_a_missing_setting_leaves_the_row_unproven_not_passed(self):
        doc = a_clean_run()
        doc["observations"] = [o for o in doc["observations"]
                               if o["phase"] != "workload_high"]
        with RunDir(doc) as rd:
            res = analyse.judge(rd.doc)
        self.assertEqual(verdicts(res)["Workload"], "UNPROVEN")
        self.assertFalse(res["is_measurement"])


class OfferedAndServedMustPartCompanyToBeShownIndependent(
        unittest.TestCase):
    def test_coincidence_alone_leaves_the_row_unproven(self):
        doc = a_clean_run()
        # No fault phase at all: the two values only ever agree.
        doc["observations"] = [o for o in doc["observations"]
                               if not o["phase"].startswith("fault_")]
        with RunDir(doc) as rd:
            res = analyse.judge(rd.doc)
        self.assertEqual(verdicts(res)["Metrics"], "UNPROVEN")

    def test_the_note_says_agreement_is_not_evidence_of_forcing(self):
        with RunDir(a_clean_run()) as rd:
            res = analyse.judge(rd.doc)
        notes = " ".join(res["rows"][2]["notes"])
        self.assertIn("legitimately COINCIDE", notes)

    def test_parting_company_under_fault_passes_the_row(self):
        with RunDir(a_clean_run()) as rd:
            res = analyse.judge(rd.doc)
        self.assertEqual(verdicts(res)["Metrics"], "PASS")

    def test_a_zero_served_rate_at_the_healthy_state_fails(self):
        doc = a_clean_run()
        put(doc, "metrics_healthy", "metrics_catalog",
            metrics(200.0, 0.0, 6.0))
        with RunDir(doc) as rd:
            res = analyse.judge(rd.doc)
        self.assertEqual(verdicts(res)["Metrics"], "FAIL")


class AScaleRefusedByTheMarkerIsNotAnExercisedInterface(unittest.TestCase):
    def test_an_autoscaler_owned_refusal_fails_the_row(self):
        doc = a_clean_run()
        put(doc, "lifecycle", "scale_out_output",
            "refused: 409 autoscaler_owned -- the autoscaler-owned flag is set")
        put(doc, "lifecycle", "resources_after_scale", resources(2, 2))
        with RunDir(doc) as rd:
            res = analyse.judge(rd.doc)
        self.assertEqual(verdicts(res)["Lifecycle"], "FAIL")

    def test_the_refusal_is_named_as_correct_behaviour_not_a_defect(self):
        doc = a_clean_run()
        put(doc, "lifecycle", "scale_out_output",
            "refused: 409 autoscaler_owned -- the autoscaler-owned flag is set")
        with RunDir(doc) as rd:
            res = analyse.judge(rd.doc)
        notes = " ".join(res["rows"][3]["notes"])
        self.assertIn("CORRECT behaviour", notes)

    def test_replicas_that_never_became_ready_fails(self):
        doc = a_clean_run()
        put(doc, "lifecycle", "resources_after_scale", resources(3, 2))
        with RunDir(doc) as rd:
            res = analyse.judge(rd.doc)
        self.assertEqual(verdicts(res)["Lifecycle"], "FAIL")


class FaultMustBeBothObservableAndReversible(unittest.TestCase):
    def test_an_unobservable_injection_fails(self):
        doc = a_clean_run()
        put(doc, "fault_injected", "metrics_catalog",
            metrics(200.0, 180.0, 6.1, 0.1))
        with RunDir(doc) as rd:
            res = analyse.judge(rd.doc)
        self.assertEqual(verdicts(res)["Fault"], "FAIL")

    def test_an_irreversible_injection_fails(self):
        doc = a_clean_run()
        put(doc, "fault_cleared", "metrics_catalog",
            metrics(200.0, 200.0, 38.0))
        with RunDir(doc) as rd:
            res = analyse.judge(rd.doc)
        self.assertEqual(verdicts(res)["Fault"], "FAIL")

    def test_a_fault_the_port_never_reported_fails(self):
        doc = a_clean_run()
        put(doc, "fault_injected", "fault_status_catalog",
            fault_status("catalog", "cpu-stress", []))
        with RunDir(doc) as rd:
            res = analyse.judge(rd.doc)
        self.assertEqual(verdicts(res)["Fault"], "FAIL")

    def test_a_fault_still_listed_after_clear_fails(self):
        doc = a_clean_run()
        put(doc, "fault_cleared", "fault_status_catalog",
            fault_status("catalog", "cpu-stress", ["catalog-a"]))
        with RunDir(doc) as rd:
            res = analyse.judge(rd.doc)
        self.assertEqual(verdicts(res)["Fault"], "FAIL")

    def test_a_healthy_p95_of_zero_is_named_as_the_first_bucket_limit(self):
        doc = a_clean_run()
        put(doc, "metrics_healthy", "metrics_catalog",
            metrics(200.0, 200.0, 0.0))
        with RunDir(doc) as rd:
            res = analyse.judge(rd.doc)
        notes = " ".join(res["rows"][4]["notes"])
        self.assertIn("first histogram bucket", notes)


def a_run_whose_fault_silenced_the_scrape():
    """The 2026-12-14 `latency` run: fault-daemon's fixed 250ms netem delay
    blew catalog's 1s readiness budget, every pod left the Service, and
    Prometheus had no target -- so every RED value read 0.0 while the
    generator was still achieving ~200 req/s."""
    doc = a_clean_run()
    doc["fault_type"] = "latency"
    put(doc, "fault_injected", "metrics_catalog", metrics(0.0, 0.0, 0.0))
    put(doc, "fault_injected", "resources_catalog", resources(3, 0))
    put(doc, "fault_injected", "fault_status_catalog",
        fault_status("catalog", "latency", ["a", "b", "c"]))
    put(doc, "fault_cleared", "metrics_catalog", metrics(62.0, 62.0, 4.75))
    put(doc, "fault_cleared", "resources_catalog", resources(3, 3))
    return doc


class ABlankChannelIsNotAFailedFaultInterface(unittest.TestCase):
    """inject/clear doing exactly what it claims, while the port that would
    have measured the effect is the port the fault disconnects."""

    def test_the_row_is_carried_by_the_readiness_series(self):
        with RunDir(a_run_whose_fault_silenced_the_scrape()) as rd:
            res = analyse.judge(rd.doc)
        self.assertEqual(verdicts(res)["Fault"], "PASS")
        ev = res["rows"][4]["evidence"][-1]
        self.assertTrue(ev["red_channel_blank"])
        self.assertIn("replica readiness", ev["observed_through"])

    def test_the_blank_channel_is_named_as_an_absent_scrape_target(self):
        with RunDir(a_run_whose_fault_silenced_the_scrape()) as rd:
            res = analyse.judge(rd.doc)
        notes = " ".join(res["rows"][4]["notes"])
        self.assertIn("absent scrape target", notes)
        self.assertIn("not a failure of inject/clear", notes)

    def test_it_refuses_to_claim_the_latency_itself_was_measured(self):
        with RunDir(a_run_whose_fault_silenced_the_scrape()) as rd:
            res = analyse.judge(rd.doc)
        notes = " ".join(res["rows"][4]["notes"])
        self.assertIn("may NOT say the latency itself was measured", notes)

    def test_a_blank_channel_with_no_readiness_collapse_fails(self):
        doc = a_run_whose_fault_silenced_the_scrape()
        put(doc, "fault_injected", "resources_catalog", resources(3, 3))
        with RunDir(doc) as rd:
            res = analyse.judge(rd.doc)
        self.assertEqual(verdicts(res)["Fault"], "FAIL")
        notes = " ".join(res["rows"][4]["notes"])
        self.assertIn("no observable effect in either", notes)

    def test_readiness_that_never_came_back_is_not_reversible(self):
        doc = a_run_whose_fault_silenced_the_scrape()
        put(doc, "fault_cleared", "resources_catalog", resources(3, 0))
        with RunDir(doc) as rd:
            res = analyse.judge(rd.doc)
        self.assertEqual(verdicts(res)["Fault"], "FAIL")

    def test_the_metrics_row_says_why_it_could_not_be_shown(self):
        with RunDir(a_run_whose_fault_silenced_the_scrape()) as rd:
            res = analyse.judge(rd.doc)
        self.assertEqual(verdicts(res)["Metrics"], "UNPROVEN")
        notes = " ".join(res["rows"][2]["notes"])
        self.assertIn("no target to scrape", notes)
        self.assertIn("cpu-stress", notes)

    def test_t1_marks_the_blank_channel_in_the_evidence_column(self):
        with RunDir(a_run_whose_fault_silenced_the_scrape()) as rd:
            table = analyse.t1_markdown([analyse.judge(rd.doc)])
        self.assertIn("RED channel blank: pods left the Service", table)

    def test_the_fault_type_the_run_declares_is_the_one_checked_for(self):
        doc = a_clean_run()           # declares cpu-stress
        put(doc, "fault_injected", "fault_status_catalog",
            fault_status("catalog", "latency", ["a"]))
        with RunDir(doc) as rd:
            res = analyse.judge(rd.doc)
        self.assertEqual(verdicts(res)["Fault"], "FAIL")


class TheFaultEffectIsReadAgainstItsOwnBaseline(unittest.TestCase):
    """The fault phase runs at a reduced rate, so the healthy reference has
    to come from that same rate -- otherwise a rate change is added to the
    fault's effect and the sum is reported as the fault."""

    def test_the_reduced_rate_baseline_is_preferred_over_the_full_rate_one(
            self):
        doc = a_clean_run()
        # 200 req/s healthy p95 6.0; 50 req/s baseline p95 3.0; faulted 7.0.
        # Against the full-rate reference 7.0 is not 2x; against the
        # phase's own baseline it is.
        doc["observations"].append(
            obs("fault_baseline", "metrics_catalog", metrics(50.0, 50.0, 3.0)))
        doc["observations"].append(
            obs("fault_baseline", "resources_catalog", resources(3, 3)))
        put(doc, "fault_injected", "metrics_catalog",
            metrics(50.0, 45.0, 7.0, 0.05))
        put(doc, "fault_cleared", "metrics_catalog",
            metrics(50.0, 50.0, 3.2))
        with RunDir(doc) as rd:
            res = analyse.judge(rd.doc)
        self.assertEqual(verdicts(res)["Fault"], "PASS")
        ev = res["rows"][4]["evidence"][-1]
        self.assertEqual(ev["p95_healthy_ms"], 3.0)

    def test_without_a_baseline_it_falls_back_to_the_full_rate_reference(
            self):
        with RunDir(a_clean_run()) as rd:
            res = analyse.judge(rd.doc)
        ev = res["rows"][4]["evidence"][-1]
        self.assertEqual(ev["p95_healthy_ms"], 6.0)


class ARefusedRunIsNeverAMeasurement(unittest.TestCase):
    def test_a_refusal_directory_is_reported_and_not_measured(self):
        d = tempfile.mkdtemp(prefix="e1-refused-")
        try:
            with open(os.path.join(d, "refusal.json"), "w") as fh:
                json.dump({"refused": True,
                           "reason": "the autoscaler-owned marker is set",
                           "ts": "20261214T000000Z"}, fh)
            doc = analyse.load_run(d)
            self.assertTrue(doc["refused"])
            rc = analyse.main([d])
            self.assertEqual(rc, 1)
        finally:
            shutil.rmtree(d, ignore_errors=True)

    def test_a_directory_with_neither_file_is_rejected(self):
        d = tempfile.mkdtemp(prefix="e1-empty-")
        try:
            with self.assertRaises(SystemExit):
                analyse.load_run(d)
        finally:
            shutil.rmtree(d, ignore_errors=True)


class TheConfigMapReaderReadsWhatItNeeds(unittest.TestCase):
    def test_it_reads_both_resource_fields_per_service(self):
        got = analyse.declared_resources_from_configmap(CONFIGMAP)
        self.assertEqual(got["frontend"],
                         {"cpu_millicores": 250, "memory_mib": 64})
        self.assertEqual(got["catalog"],
                         {"cpu_millicores": 250, "memory_mib": 256})

    def test_a_commented_field_is_not_read_as_a_declaration(self):
        text = ("services:\n"
                "  - name: frontend\n"
                "    # memory_mib measured 2026-12-14: peak 10 Mi\n"
                "    resources: {cpu_millicores: 250, memory_mib: 64}\n")
        got = analyse.declared_resources_from_configmap(text)
        self.assertEqual(got["frontend"]["memory_mib"], 64)

    def test_deployment_limits_convert_to_the_declarations_units(self):
        got = analyse.deployment_resources(DEPLOYMENTS)
        self.assertEqual(got["frontend"],
                         {"cpu_millicores": 250, "memory_mib": 64})


class TheRunnerAndTheAnalyserAgree(unittest.TestCase):
    """The harness and its grader must not hold two different contracts --
    the section 6 probe shipped a gate that passed while the thing it
    protected was broken, and this is the same class of defect."""

    def setUp(self):
        with open(os.path.join(HERE, "run-e1.sh")) as fh:
            self.src = fh.read()

    def test_every_phase_the_analyser_reads_is_a_phase_the_runner_writes(
            self):
        for phase in ("metadata", "workload_low", "workload_high",
                      "workload_back", "metrics_healthy", "lifecycle",
                      "fault_injected", "fault_cleared"):
            self.assertIn(phase, self.src,
                          "analyse-e1.py reads phase %r but run-e1.sh never "
                          "records it" % phase)

    def test_the_runner_refuses_a_set_marker_and_an_existing_hpa(self):
        self.assertIn("autoscaler-owned marker is set", self.src)
        self.assertIn("HorizontalPodAutoscaler", self.src)

    def test_the_runner_checks_the_whole_request_path(self):
        self.assertIn("for svc in frontend catalog checkout orders",
                      self.src)

    def test_the_runner_lets_the_fault_type_be_chosen(self):
        self.assertIn("--fault-type", self.src)
        self.assertIn('FAULT_TYPE=', self.src)

    def test_the_runner_records_the_fault_type_it_used(self):
        self.assertIn('"fault_type"', self.src)

    def test_the_fault_phase_runs_at_its_own_reduced_rate(self):
        self.assertIn("--fault-rate", self.src)
        self.assertIn("FAULT_RATE=", self.src)

    def test_the_fault_phase_records_its_own_baseline(self):
        self.assertIn('snapshot "fault_baseline"', self.src)

    def test_the_cli_is_not_built_into_the_committed_run_directory(self):
        """114MB x 3 nearly went into git on 2026-12-14."""
        self.assertNotIn('BIN_CP="$OUT/control-plane"', self.src)
        self.assertIn('BIN_CP="$HERE/bin/control-plane"', self.src)

    def test_the_runner_holds_the_declaration_against_the_configmap(self):
        self.assertIn("cloudbench-metadata", self.src)
        self.assertIn("configmap-metadata.yaml", self.src)


if __name__ == "__main__":
    unittest.main(verbosity=2)
