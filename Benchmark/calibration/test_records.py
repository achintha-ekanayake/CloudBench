"""Suites for records.py -- the registered reference load and selection rule.

What these grade, beyond "it runs": that the committed artifact and document
are the ones the tool renders, that the four binding conditions are readable
OUT OF the committed artifact and the rendered document rather than computed
here, that the gate cannot move the window, and that the baseline verification
reads the records instead of echoing the claim.
"""

import copy
import json
import os
import sys
import shutil
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)

import records  # noqa: E402


def committed():
    with open(records.ARTIFACT) as fh:
        return json.load(fh)


class TheRegistration(unittest.TestCase):
    def test_the_committed_hash_recomputes(self):
        d = committed()
        body = {k: v for k, v in d.items() if k != "registration"}
        import hashlib
        want = hashlib.sha256(
            json.dumps(body, sort_keys=True, separators=(",", ":"),
                       ensure_ascii=False).encode("utf-8")).hexdigest()
        self.assertEqual(d["registration"]["content_sha256"], want,
                         "the artifact does not hash to what it states")

    def test_a_falsified_body_is_refused(self):
        d = committed()
        d["reference_load"]["value_per_pod_requests_per_second"] = 201
        with self.assertRaises(records.Refusal) as cm:
            records.verify_registration(d)
        self.assertEqual(cm.exception.key,
                         "the_artifact_was_edited_after_registration")

    def test_the_document_is_what_the_tool_renders(self):
        d = committed()
        with open(records.DOCUMENT) as fh:
            self.assertEqual(fh.read(), records.render(d),
                             "RECORDS.md is not the render of records.json -- "
                             "regenerate it rather than editing it")

    def test_one_hash_covers_both_declarations(self):
        """A change to either block must move the hash the other is read
        under. Asserted by perturbing each in turn."""
        base = records.content_hash(records.register(records.build()))
        for block, key in (("reference_load",
                            "value_per_pod_requests_per_second"),
                           ("steady_state_selection", "rule")):
            d = records.register(records.build())
            if key == "rule":
                d[block][key]["fraction"] = 0.5
            else:
                d[block][key] = 999
            self.assertNotEqual(records.content_hash(d), base,
                                "a change to %s did not move the hash" % block)


class TheCheckModeRefusals(unittest.TestCase):
    """The default (no-argument) mode's two refusals. Asserting only that the
    committed files are current would leave the refusal paths themselves
    untested -- a checker that never refused would pass that assertion."""

    def _run_in(self, artifact_text, document_text):
        import io
        import contextlib
        d = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, d, True)
        a = os.path.join(d, "records.json")
        doc = os.path.join(d, "RECORDS.md")
        with open(a, "w") as fh:
            fh.write(artifact_text)
        with open(doc, "w") as fh:
            fh.write(document_text)
        old_a, old_d = records.ARTIFACT, records.DOCUMENT
        records.ARTIFACT, records.DOCUMENT = a, doc
        try:
            err, out = io.StringIO(), io.StringIO()
            # stdout too: without it this helper printed "records.json and
            # RECORDS.md are current" from a TEMP COPY straight into the
            # gate's output, where it read as a duplicated real check.
            with contextlib.redirect_stderr(err), \
                    contextlib.redirect_stdout(out):
                code = records.main([])
            return code, err.getvalue()
        finally:
            records.ARTIFACT, records.DOCUMENT = old_a, old_d

    def test_a_current_pair_is_reported_current(self):
        reg = records.register(records.build())
        text = json.dumps(reg, indent=2, sort_keys=True,
                          ensure_ascii=False) + "\n"
        code, _ = self._run_in(text, records.render(reg))
        self.assertEqual(code, 0)

    def test_an_edited_artifact_is_refused(self):
        reg = records.register(records.build())
        text = json.dumps(reg, indent=2, sort_keys=True,
                          ensure_ascii=False) + "\n"
        doc = records.render(reg)
        tampered = json.loads(text)
        tampered["reference_load"][
            "value_per_pod_requests_per_second"] = 201
        code, err = self._run_in(
            json.dumps(tampered, indent=2, sort_keys=True,
                       ensure_ascii=False) + "\n", doc)
        self.assertEqual(code, 1)
        self.assertIn("the_artifact_was_edited_after_registration", err)

    def test_an_edited_document_is_refused(self):
        reg = records.register(records.build())
        text = json.dumps(reg, indent=2, sort_keys=True,
                          ensure_ascii=False) + "\n"
        code, err = self._run_in(
            text, records.render(reg) + "\nhand-written addition\n")
        self.assertEqual(code, 1)
        self.assertIn("the_document_is_not_what_the_tool_renders", err)


class TheFourBindingConditions(unittest.TestCase):
    """Read out of the committed artifact and the rendered document. Computing
    them here would prove only that this test can compute them."""

    IDS = ("aggregate_throughput_verified", "per_pod_distribution_verified",
           "harness_saturation_ruled_out", "estimated_knee_stays_provisional")

    def test_all_four_are_in_the_committed_artifact(self):
        got = [c["id"] for c in
               committed()["reference_load"]["binding_conditions"]]
        self.assertEqual(sorted(got), sorted(self.IDS))

    def test_each_carries_a_requirement_and_a_why(self):
        for c in committed()["reference_load"]["binding_conditions"]:
            self.assertTrue(c.get("requirement", "").strip(), c["id"])
            self.assertTrue(c.get("why", "").strip(), c["id"])

    def test_all_four_reach_the_rendered_document(self):
        with open(records.DOCUMENT) as fh:
            doc = fh.read()
        for cid in self.IDS:
            self.assertIn(cid, doc,
                          "%s is in the artifact but not in RECORDS.md, so a "
                          "reader of the document would not find it" % cid)

    def test_the_ratified_value_and_ratifier_are_in_the_document(self):
        with open(records.DOCUMENT) as fh:
            doc = fh.read()
        rl = committed()["reference_load"]
        self.assertIn(str(rl["value_per_pod_requests_per_second"]), doc)
        self.assertIn(rl["ratified_by"], doc)
        self.assertIn(rl["ratified_on"], doc)

    def test_the_knee_is_never_presented_as_measured(self):
        with open(records.DOCUMENT) as fh:
            doc = fh.read().lower()
        self.assertNotIn("measured knee", doc)
        self.assertIn("estimate", doc)


class TheSelectionRuleAndItsGate(unittest.TestCase):
    def test_the_rule_selects_the_last_fraction(self):
        samples = list(range(10))
        start, window = records.select_window(samples)
        self.assertEqual(start, 6)
        self.assertEqual(window, [6, 7, 8, 9])

    def test_the_rule_keeps_at_least_one_sample(self):
        start, window = records.select_window([5])
        self.assertEqual(window, [5])

    def test_the_rounding_convention_is_pinned(self):
        """Which alternative wins at a boundary. `round` not `ceil` not
        `floor`: 7 samples select 3 (round(2.8)), not 2 and not 4. Declared in
        records.json so a reader does not have to infer it from Python's
        banker's rounding, which breaks ties to even -- 5 samples select 2,
        not 3."""
        for n, want in ((10, 4), (7, 3), (5, 2), (3, 1), (2, 1), (1, 1)):
            start, window = records.select_window([1.0] * n)
            self.assertEqual(len(window), want,
                             "%d samples selected %d, expected %d"
                             % (n, len(window), want))
            self.assertEqual(start, n - want)

    def test_a_window_admitting_no_transition_cannot_pass(self):
        """A one-sample window measures nothing, and a gate that passes on
        nothing measured is the bare assertion this story removes."""
        v = records.steadiness([1.0, 2.0], band=0.1)
        self.assertEqual(v["selected_window_samples"], 1)
        self.assertEqual(v["state"], "UNDECIDABLE")
        self.assertFalse(v["passes"])
        self.assertIn("admits no transition", v["why"])

    def test_a_zero_reference_is_excluded_and_counted(self):
        """profiles/README.md's convention. A zero p95 is a comparable sample
        by the registered rule, so treating it as a band violation would make
        a run unpassable for a reason the reader cannot see."""
        samples = [1.0, 1.0, 1.0, 1.0, 1.0, 0.0, 5.0, 5.0, 5.0, 5.0]
        v = records.steadiness(samples, band=0.1)
        self.assertEqual(v["zero_reference_transitions"], 1)
        self.assertEqual(v["state"], "PASS",
                         "the zero reference must be excluded, not counted "
                         "as a violation")

    def test_the_transition_into_the_window_counts(self):
        """Which alternative wins: a run still settling at the window's edge
        FAILS, even though every transition strictly inside the window is in
        band. That is what the gate is for."""
        samples = [1.0] * 6 + [100.0] * 4
        start, window = records.select_window(samples)
        self.assertEqual(window, [100.0] * 4, "the window must open on the "
                                              "jump for this case to bite")
        self.assertEqual(records.steadiness(samples, band=0.1)["state"],
                         "FAIL")

    def test_duplicate_boundaries_are_refused(self):
        """Go panics on a non-ascending boundary; Python compared against
        sorted(), which ACCEPTS duplicates. The two canonicalisers therefore
        disagreed on a configuration neither should take, and the shared-hash
        fixed point could not see it because it only compares them on the
        current list."""
        with self.assertRaises(records.Refusal) as cm:
            records.canonical_boundaries([0.00005, 0.00005, 0.0001])
        self.assertEqual(cm.exception.key, "the_boundaries_are_not_ascending")
        with self.assertRaises(records.Refusal):
            records.canonical_boundaries([0.0001, 0.00005])

    def test_an_empty_series_is_refused(self):
        with self.assertRaises(records.Refusal) as cm:
            records.select_window([])
        self.assertEqual(cm.exception.key,
                         "the_run_carries_no_comparable_samples")

    def test_the_gate_cannot_move_the_window(self):
        """The discriminating case: a series whose steady suffix is SHORTER
        than the selected window. The window must not move, and the gate must
        fail. A gate that re-selected would report a pass here."""
        # The spike must land INSIDE the selected window (indices 6..9 of
        # ten), or the gate rightly passes and the case proves nothing --
        # which is exactly what the first draft of this test did.
        samples = [1.0] * 7 + [100.0] + [1.0] * 2
        start, window = records.select_window(samples)
        verdict = records.steadiness(samples, band=0.1)
        self.assertEqual(records.select_window(samples)[0], start,
                         "the window moved")
        self.assertEqual(window, samples[start:])
        self.assertEqual(verdict["state"], "FAIL")
        self.assertGreater(verdict["steady_suffix_start_index"],
                           verdict["selected_window_start_index"],
                           "this case does not discriminate: the steady "
                           "suffix must start later than the window")

    def test_a_steady_series_passes(self):
        samples = [1.0, 1.01, 1.0, 1.01, 1.0, 1.01, 1.0, 1.01, 1.0, 1.01]
        self.assertEqual(records.steadiness(samples, band=0.1)["state"], "PASS")

    def test_a_provisional_band_is_undecidable_and_never_passes(self):
        v = records.steadiness([1.0] * 10, band=None)
        self.assertEqual(v["state"], "UNDECIDABLE")
        self.assertFalse(v["passes"])

    def test_the_committed_band_is_provisional(self):
        band = committed()["steady_state_selection"]["gate"]["band"]
        self.assertFalse(band["resolved"])
        self.assertIsNone(band["value"],
                          "a provisional band must carry no value: a number "
                          "here would be a threshold nobody measured")

    def test_the_document_publishes_the_undecidable_consequence(self):
        with open(records.DOCUMENT) as fh:
            doc = fh.read()
        self.assertIn("UNDECIDABLE", doc)
        self.assertIn("episode reset", doc,
                      "the consequence -- no valid baseline, so the reset "
                      "stays refused -- must be published, not inferred")

    def test_the_tuning_run_bar_is_declared_before_any_run_exists(self):
        bar = committed()["steady_state_selection"]["tuning_run_bar"]
        self.assertTrue(bar["declared_before_any_measurement"])
        self.assertEqual(bar["barred_run_ids"], [])


class TheRegisteredConditionIsOnePodCarryingTheWholeRate(unittest.TestCase):
    """The 2026-12-22 experimental discrepancy, as a regression.

    Sixteen tuning runs were taken at two replicas sharing the offered rate,
    so per-pod load was ~100 req/s against a registered 200 and every field a
    reader checks still said 200. The offered rate equals the per-pod rate
    only at ONE replica, and nothing asserted that."""

    def setUp(self):
        self.dir = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.dir, True)
        self._real = records.RUNS
        records.RUNS = self.dir
        self.addCleanup(setattr, records, "RUNS", self._real)

    def _run(self, run_id, replicas, pods=("p-a",)):
        d = os.path.join(self.dir, run_id)
        os.makedirs(d)
        rec = {"offered_rate": 200, "cpu_limit": "250m", "mode": "bootstrap",
               "image_digest": "sha256:abc", "conditions": "runtime-go,rate-200"}
        if replicas is not None:
            rec["replicas_from"] = rec["replicas_to"] = replicas
        with open(os.path.join(d, "run.json"), "w") as fh:
            json.dump(rec, fh)
        with open(os.path.join(d, "scaleout-samples-x.jsonl"), "w") as fh:
            for i in range(10):
                for pod in pods:
                    fh.write(json.dumps({"served_rate_per_cpu": 10,
                                         "p95_latency_ms": 1.0,
                                         "pod": pod}) + "\n")

    def test_a_two_replica_run_cannot_support_a_baseline(self):
        self._run("two", 2)
        with self.assertRaises(records.Refusal) as cm:
            records._run_record_check("two", 200)
        self.assertEqual(cm.exception.key,
                         "a_named_run_was_taken_on_more_than_one_pod")
        self.assertIn("100", cm.exception.detail)

    def test_an_absent_replica_count_refuses_rather_than_assuming_one(self):
        """The field is required with no default: a record that omits it must
        not read as a single-pod run."""
        self._run("silent", None)
        with self.assertRaises(records.Refusal) as cm:
            records._run_record_check("silent", 200)
        self.assertEqual(cm.exception.key,
                         "a_named_run_records_no_replica_count")

    def test_a_single_replica_run_passes_the_replica_check(self):
        self._run("one", 1)
        records._run_record_check("one", 200)

    def test_an_interleaved_series_is_refused_by_the_reader(self):
        """The second half of the discrepancy: the recorder writes one row per
        pod per round, so a multi-pod run's series is A,B,A,B and every
        adjacent pair is two pods at one instant."""
        self._run("multi", 2, pods=("p-a", "p-b"))
        with self.assertRaises(records.Refusal) as cm:
            records._comparable_series("multi")
        self.assertEqual(cm.exception.key,
                         "a_run_interleaves_more_than_one_pod")
        self.assertIn("between-pod dispersion", cm.exception.detail)

    def test_a_single_pod_series_still_reads(self):
        self._run("solo", 1, pods=("p-a",))
        self.assertEqual(len(records._comparable_series("solo")), 10)

    def test_the_discrepancy_is_recorded_with_all_three_defects(self):
        """Documented in the artifact, not only in a commit message."""
        ds = committed()["experimental_discrepancies"]
        self.assertTrue(ds)
        d = [x for x in ds if x["run_count"] == 16][0]
        self.assertIn("RETAINED", d["status"])
        self.assertIn("PERMANENTLY EXCLUDED", d["status"])
        joined = " ".join(d["defects"])
        self.assertIn("TWO replicas", joined)
        self.assertIn("3,063 of 3,063", joined)
        self.assertIn("REUSED", joined)
        self.assertIn("a5a5e96", d["root_cause"])
        self.assertIn("RE-EVALUATED", d["what_was_withdrawn_with_them"])
        # Pairwise agreement is recorded as explored and NOT adopted, with
        # both reasons the researcher gave.
        self.assertIn("NOT adopted", d["pairwise_mean_agreement"])
        self.assertIn("DEPENDENT", d["pairwise_mean_agreement"])
        # The exclusion holds by classification, so a future valid tuning run
        # is still found. A list of ids would eventually be wrong.
        self.assertIn("CLASSIFICATION", d["how_the_exclusion_is_enforced"])
        self.assertIn("FUTURE", d["how_the_exclusion_is_enforced"])

    def test_the_aborted_directory_is_recorded_as_excluded(self):
        ds = committed()["experimental_discrepancies"]
        d = [x for x in ds if "non-citable" in x["runs"]][0]
        self.assertIn("RETAINED for auditability", d["status"])
        self.assertIn("EXCLUDED", d["status"])
        self.assertIn("NO run record", " ".join(d["defects"]))

    def test_the_three_run_kinds_are_distinguished(self):
        """Attempted, recorded and valid measurement are three things. A
        pinned count of "recordings" was really a count of directories."""
        records.RUNS = os.path.join(
            os.path.dirname(os.path.abspath(records.__file__)), "runs")
        census = records.run_census()
        # The sixteen exploratory runs recorded perfectly and are still not
        # valid measurements of the registered single-pod condition.
        self.assertEqual(len(census["recorded"]), 16)
        for run_id in census["recorded"]:
            self.assertIn("-tuning-r", run_id)
            self.assertIn("2 replicas", census["reasons"][run_id])
        # The 2026-10-27 bootstrap runs predate the replica-default change
        # and are valid.
        # Asserted on the RECORD's own mode, not on the run id's spelling:
        # the corrected pilot is a bootstrap-mode run named "-pilot-".
        self.assertTrue(census["measurement"])
        for run_id in census["measurement"]:
            with open(os.path.join(records.RUNS, run_id, "run.json")) as fh:
                self.assertEqual(json.load(fh)["mode"], "bootstrap", run_id)

    def test_a_scale_run_is_not_reported_as_defective(self):
        """Two pods are what a scale run is FOR. Reporting it beside a real
        defect would put a true finding next to a false one."""
        records.RUNS = os.path.join(
            os.path.dirname(os.path.abspath(records.__file__)), "runs")
        census = records.run_census()
        self.assertTrue(census["scale"])
        for run_id in census["scale"]:
            self.assertNotIn(run_id, census["reasons"])

    def test_discovery_excludes_the_sixteen_but_not_by_name(self):
        """The exclusion must not block a future valid tuning run. Proved by
        planting one that is valid and one that is not, and checking which is
        found -- neither is in any list the tool holds."""
        d = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, d, True)
        real = records.RUNS
        records.RUNS = d
        self.addCleanup(setattr, records, "RUNS", real)

        def plant(run_id, replicas, pods):
            os.makedirs(os.path.join(d, run_id))
            with open(os.path.join(d, run_id, "run.json"), "w") as fh:
                json.dump({"offered_rate": 200, "mode": "bootstrap",
                           "replicas_from": replicas, "replicas_to": replicas,
                           "conditions": "runtime-go,tuning-run"}, fh)
            with open(os.path.join(d, run_id,
                                   "scaleout-samples-x.jsonl"), "w") as fh:
                for pod in pods:
                    fh.write(json.dumps({"served_rate_per_cpu": 10,
                                         "p95_latency_ms": 1.0,
                                         "pod": pod}) + "\n")

        plant("future-good", 1, ["solo"])
        plant("legacy-bad", 2, ["a", "b"])
        found, skipped = records.discover_tuning_runs()
        self.assertEqual(found.get("go"), ["future-good"],
                         "a future valid tuning run must still be discovered")
        self.assertEqual([r for r, _ in skipped], ["legacy-bad"])
        # The exclusions must NOT share a namespace with the runtimes: that is
        # how register_band came to iterate them as a phantom runtime.
        self.assertNotIn("_excluded", found)

    def test_the_two_populations_of_tuning_run_are_told_apart(self):
        """Two sets of declared tuning runs are committed: the sixteen
        exploratory ones taken on two replicas, which must be unreachable to
        the fitting path, and the eight corrected single-pod ones, which must
        read cleanly. Enforced by the tool rather than by a note -- and
        asserted in BOTH directions, because a reader that refused everything
        would pass a one-sided check while barring the valid corpus too."""
        records.RUNS = os.path.join(
            os.path.dirname(os.path.abspath(records.__file__)), "runs")
        found = sorted(
            d for d in os.listdir(records.RUNS) if "-tuning-r" in d)
        exploratory, corrected = [], []
        for run_id in found:
            kind, _ = records.classify_run(run_id)
            (corrected if kind == "measurement" else exploratory).append(run_id)
        self.assertEqual(len(exploratory), 16,
                         "the exploratory runs must be kept on disk")
        self.assertEqual(len(corrected), 8,
                         "the corrected campaign's eight runs must be present "
                         "and classified as measurements")
        for run_id in exploratory:
            with self.assertRaises(records.Refusal, msg=run_id) as cm:
                records._comparable_series(run_id)
            self.assertEqual(cm.exception.key,
                             "a_run_interleaves_more_than_one_pod", run_id)
        for run_id in corrected:
            series = records._comparable_series(run_id)
            self.assertEqual(len(series), 240, run_id)

class DerivingABaseline(unittest.TestCase):
    """The derivation refuses before it computes, and a run that fails the
    gate stops it rather than being worked around."""

    def setUp(self):
        self.dir = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.dir, True)
        self.reg = committed()
        self._real = records.RUNS
        records.RUNS = self.dir
        self.addCleanup(setattr, records, "RUNS", self._real)

    def _run(self, run_id, runtime, series, kind="baseline-run"):
        d = os.path.join(self.dir, run_id)
        os.makedirs(d)
        with open(os.path.join(d, "run.json"), "w") as fh:
            json.dump({"offered_rate": 200, "cpu_limit": "250m",
                       "mode": "bootstrap", "image_digest": "sha256:abc",
                       "replicas_from": 1, "replicas_to": 1,
                       "conditions": "runtime-%s,rate-200,%s"
                                     % (runtime, kind)}, fh)
        with open(os.path.join(d, "scaleout-samples-x.jsonl"), "w") as fh:
            for v in series:
                fh.write(json.dumps({"served_rate_per_cpu": 10,
                                     "p95_latency_ms": v,
                                     "pod": "p-" + run_id}) + "\n")

    def _resolved(self, step=0.5):
        reg = copy.deepcopy(self.reg)
        gate = reg["steady_state_selection"]["gate"]
        gate["band"].update({"resolved": True, "value": step,
                             "fitted_values_per_runtime": {"go": step},
                             "fitted_from": ["t1", "t2"]})
        gate["band_fitting_procedure"]["margin"].update(
            {"resolved": True, "value": 1.5})
        return reg

    def test_no_baseline_while_the_band_is_provisional(self):
        with self.assertRaises(records.Refusal) as cm:
            records.derive_baseline(self.reg, "go")
        self.assertEqual(
            cm.exception.key,
            "no_baseline_can_be_derived_while_the_band_is_provisional")

    def test_a_runtime_without_exactly_two_baseline_runs_is_refused(self):
        self._run("b1", "go", [1.0] * 10)
        with self.assertRaises(records.Refusal) as cm:
            records.derive_baseline(self._resolved(), "go")
        self.assertEqual(cm.exception.key,
                         "a_runtime_does_not_have_its_two_baseline_runs")

    def test_an_unsteady_baseline_run_stops_the_derivation(self):
        self._run("b1", "go", [1.0] * 10)
        self._run("b2", "go", [1.0] * 6 + [1.0, 3.0, 1.0, 3.0])
        with self.assertRaises(records.Refusal) as cm:
            records.derive_baseline(self._resolved(step=0.05), "go")
        self.assertEqual(
            cm.exception.key,
            "a_baseline_run_is_not_steady_over_its_selected_window")

    def test_a_steady_pair_derives_both_figures(self):
        self._run("b1", "go", [1.0] * 10)
        self._run("b2", "go", [1.0] * 10)
        d = records.derive_baseline(self._resolved(), "go")
        self.assertEqual(sorted(d["runs"]), ["b1", "b2"])
        self.assertEqual(d["sample_count"], 8)
        self.assertAlmostEqual(d["p95_latency_ms"], 1.0)

    def test_tuning_runs_are_never_used_as_baseline_runs(self):
        self._run("t1", "go", [1.0] * 10, kind="tuning-run")
        self._run("t2", "go", [1.0] * 10, kind="tuning-run")
        with self.assertRaises(records.Refusal) as cm:
            records.derive_baseline(self._resolved(), "go")
        self.assertEqual(cm.exception.key,
                         "a_runtime_does_not_have_its_two_baseline_runs")

    def test_a_half_written_thresholds_file_is_refused(self):
        self._run("b1", "go", [1.0] * 10)
        self._run("b2", "go", [1.0] * 10)
        d = records.derive_baseline(self._resolved(), "go")
        path = os.path.join(self.dir, "partial.yaml")
        with open(path, "w") as fh:
            fh.write("warmBaseline:\n  p95LatencyMs: 1.0\n")
        with self.assertRaises(records.Refusal) as cm:
            records.apply_baseline(path, d, self._resolved())
        self.assertEqual(cm.exception.key,
                         "the_thresholds_file_was_not_fully_updated")

class TheBoundaryBinding(unittest.TestCase):
    def test_the_canonical_form_is_whole_microseconds(self):
        self.assertEqual(records.canonical_boundaries([0.00005, 0.001, 10]),
                         "50,1000,10000000")

    def test_a_sub_microsecond_boundary_is_refused_not_rounded(self):
        with self.assertRaises(records.Refusal) as cm:
            records.canonical_boundaries([0.0000005])
        self.assertEqual(cm.exception.key,
                         "a_boundary_is_not_a_whole_number_of_microseconds")

    def test_descending_boundaries_are_refused(self):
        with self.assertRaises(records.Refusal) as cm:
            records.canonical_boundaries([0.001, 0.0001])
        self.assertEqual(cm.exception.key, "the_boundaries_are_not_ascending")

    def test_the_committed_hash_matches_the_exported_boundaries(self):
        """This is also the fixed point where the Go and Python canonical
        forms are compared: metricsmw's own test asserts its hash against this
        same committed value, so the two implementations cannot drift."""
        mc = committed()["monitoring_configuration"]
        self.assertEqual(
            mc["histogram_boundaries_sha256"],
            records.boundaries_sha256(records.exported_boundaries()),
            "records.json records a boundary hash that is not the one the Go "
            "middleware now declares. Regenerate records.json")


class VerifyingABaselineReadsTheRecords(unittest.TestCase):
    """Presence earns nothing: each case perturbs one fact and expects the
    specific refusal, and the positive case proves the refusals do not fire on
    everything."""

    def setUp(self):
        self.reg = committed()
        self.h = self.reg["registration"]["content_sha256"]
        self.bsha = self.reg["monitoring_configuration"][
            "histogram_boundaries_sha256"]
        self.dir = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.dir, True)
        self.runs = []
        for rid in ("r2", "r3"):
            d = os.path.join(self.dir, rid)
            os.makedirs(d)
            with open(os.path.join(d, "run.json"), "w") as fh:
                json.dump({"offered_rate": 200, "cpu_limit": "250m",
                       "replicas_from": 1, "replicas_to": 1,
                           "mode": "bootstrap",
                           "conditions": "runtime-go,rate-200,cpu-limit-250m",
                           "image_digest": "sha256:abc"}, fh)
            with open(os.path.join(d, "scaleout-samples-x.jsonl"), "w") as fh:
                # Ten comparable samples, so the rule selects four. Three
                # would select one, and a one-sample window admits no
                # transition -- the gate would then "pass" having measured
                # nothing, which is the vacuous pass it must refuse.
                for _ in range(10):
                    fh.write(json.dumps({"served_rate_per_cpu": 10,
                                         "p95_latency_ms": 1}) + "\n")
            self.runs.append(rid)
        self._real_runs = records.RUNS
        records.RUNS = self.dir
        self.addCleanup(setattr, records, "RUNS", self._real_runs)

    def resolved_band_record(self, band=0.1):
        """The registered record with its steadiness band RESOLVED.

        The committed record's band is provisional, and under it no baseline
        can be valid -- so the only way to exercise the accepting path, and
        the only way the `the_steadiness_gate_did_not_pass` key is reachable
        at all, is a record whose band carries a value. Story 10.4 produces
        one from a barred tuning run; this fixture stands in for it."""
        reg = copy.deepcopy(self.reg)
        gate = reg["steady_state_selection"]["gate"]
        gate["band"]["resolved"] = True
        gate["band"]["value"] = band
        # Per runtime, which is how a real resolved band is carried. The
        # fixture runs declare `runtime-go`, so a band registered for another
        # runtime must NOT judge them.
        gate["band"]["fitted_values_per_runtime"] = {"go": band}
        gate["band"]["fitted_from"] = ["tuning-go"]
        gate["band_fitting_procedure"]["margin"]["resolved"] = True
        gate["band_fitting_procedure"]["margin"]["value"] = 2.0
        return reg

    def baseline(self):
        return {"warmBaseline": {
            "p95LatencyMs": 0.46, "p95LatencyMsValid": True,
            "servedRatePerCPU": 3505.2, "recordedFrom": "r2 + r3",
            "recordedAtPerPodRate": 200,
            "validity": {
                # 4 per run, not 10: the rule selects the last 40% of each
                # run's comparable samples, and this figure is checked
                # against the SELECTED window rather than the run total.
                "evidence": {"runs": ["r2", "r3"], "sampleCount": 8,
                             "selectionRuleSha256": self.h,
                             "steadinessState": "PASS"},
                "measuredUnder": {"histogramBucketsSha256": self.bsha,
                                  "cpuLimit": "250m", "memoryLimit": "256Mi",
                                  "perPodRate": 200,
                                  "imageDigest": "sha256:abc",
                                  "referenceLoadSha256": self.h}}}}

    def test_no_baseline_is_accepted_while_the_band_is_provisional(self):
        """Even a baseline whose every record resolves and which claims PASS.
        This is the story's own acceptance criterion, and the first
        implementation failed it: the gate compared the claim to the literal
        "PASS" and read the registered band nowhere, so typing PASS was
        enough."""
        with self.assertRaises(records.Refusal) as cm:
            records.verify_baseline(self.baseline(), self.reg)
        self.assertEqual(cm.exception.key,
                         "the_steadiness_band_is_provisional")
        self.assertIn("UNDECIDABLE", cm.exception.detail)

    def test_a_truthful_baseline_is_accepted_once_the_band_resolves(self):
        """The accepting path, which has to exist or every refusal below
        could be passing because the verifier refuses everything."""
        checks = records.verify_baseline(self.baseline(),
                                         self.resolved_band_record())
        self.assertTrue(any(lvl == "ok" for lvl, _ in checks))
        self.assertTrue(any("steadiness gate passed" in d
                            for _, d in checks))

    def test_an_unsteady_run_is_refused_once_the_band_resolves(self):
        """A spike inside the selected window refuses the baseline -- and the
        window is NOT re-selected to avoid it."""
        p = os.path.join(self.dir, "r2", "scaleout-samples-x.jsonl")
        with open(p, "w") as fh:
            for v in [1.0] * 7 + [100.0] + [1.0] * 2:
                fh.write(json.dumps({"served_rate_per_cpu": 10,
                                     "p95_latency_ms": v}) + "\n")
        with self.assertRaises(records.Refusal) as cm:
            records.verify_baseline(self.baseline(),
                                    self.resolved_band_record())
        self.assertEqual(
            cm.exception.key,
            "a_named_run_is_not_steady_over_the_selected_window")
        self.assertIn("needs re-running", cm.exception.detail)

    def test_the_count_checked_is_the_selected_window_not_the_run_total(self):
        """The discriminating case. Each fixture run carries 10 comparable
        samples and the rule selects 4, so a verifier recomputing the RUN
        TOTAL would accept 20 and refuse 8 -- the exact inversion the first
        implementation shipped, which would have refused a truthful Story
        10.4 baseline (the real Go runs carry 240 comparable samples each and
        the committed baselines were pooled from 192, the last 40% of each)."""
        b = copy.deepcopy(self.baseline())
        b["warmBaseline"]["validity"]["evidence"]["sampleCount"] = 20
        with self.assertRaises(records.Refusal) as cm:
            records.verify_baseline(b, self.resolved_band_record())
        self.assertEqual(cm.exception.key,
                         "the_stated_sample_count_does_not_recompute")
        self.assertIn("SELECTED window", cm.exception.detail)

    def test_a_run_id_that_escapes_the_runs_root_is_refused(self):
        b = copy.deepcopy(self.baseline())
        for bad in ("..", "../outside", "a/b", ""):
            b["warmBaseline"]["validity"]["evidence"]["runs"] = ["r2", bad]
            with self.assertRaises(records.Refusal) as cm:
                records.verify_baseline(b, self.resolved_band_record())
            self.assertEqual(cm.exception.key, "a_run_id_is_not_a_path",
                             "run id %r was not refused as a path" % bad)

    def test_an_invalid_baseline_is_not_checked(self):
        b = self.baseline()
        b["warmBaseline"]["p95LatencyMsValid"] = False
        b["warmBaseline"]["validity"]["evidence"]["runs"] = ["does-not-exist"]
        checks = records.verify_baseline(b, self.resolved_band_record())
        self.assertEqual(checks[0][0], "skipped")

    def test_an_undeclared_validity_is_refused(self):
        b = self.baseline()
        del b["warmBaseline"]["p95LatencyMsValid"]
        with self.assertRaises(records.Refusal) as cm:
            records.verify_baseline(b, self.resolved_band_record())
        self.assertEqual(
            cm.exception.key,
            "the_baseline_does_not_declare_p95_latency_ms_valid")

    def test_each_disagreement_is_refused(self):
        cases = [
            ("a_valid_baseline_carries_no_validity_block",
             lambda b: b["warmBaseline"].pop("validity")),
            ("a_valid_baseline_carries_no_evidence",
             lambda b: b["warmBaseline"]["validity"].pop("evidence")),
            ("a_valid_baseline_carries_no_measured_under",
             lambda b: b["warmBaseline"]["validity"].pop("measuredUnder")),
            ("the_evidence_is_incomplete",
             lambda b: b["warmBaseline"]["validity"]["evidence"]
             .pop("sampleCount")),
            ("the_measured_under_configuration_is_incomplete",
             lambda b: b["warmBaseline"]["validity"]["measuredUnder"]
             .pop("cpuLimit")),
            ("the_steadiness_gate_did_not_pass",
             lambda b: b["warmBaseline"]["validity"]["evidence"]
             .__setitem__("steadinessState", "UNDECIDABLE")),
            ("the_selection_rule_hash_does_not_match_the_registered_record",
             lambda b: b["warmBaseline"]["validity"]["evidence"]
             .__setitem__("selectionRuleSha256", "stale")),
            ("the_reference_load_hash_does_not_match_the_registered_record",
             lambda b: b["warmBaseline"]["validity"]["measuredUnder"]
             .__setitem__("referenceLoadSha256", "stale")),
            ("the_recorded_histogram_boundaries_are_not_the_exported_ones",
             lambda b: b["warmBaseline"]["validity"]["measuredUnder"]
             .__setitem__("histogramBucketsSha256", "drifted")),
            ("the_baseline_rate_is_not_the_ratified_reference_load",
             lambda b: b["warmBaseline"]
             .__setitem__("recordedAtPerPodRate", 350)),
            ("a_named_run_does_not_resolve",
             lambda b: b["warmBaseline"]["validity"]["evidence"]
             .__setitem__("runs", ["r2", "nope"])),
            ("the_stated_sample_count_does_not_recompute",
             lambda b: b["warmBaseline"]["validity"]["evidence"]
             .__setitem__("sampleCount", 999)),
        ]
        for key, perturb in cases:
            with self.subTest(key=key):
                b = copy.deepcopy(self.baseline())
                perturb(b)
                with self.assertRaises(records.Refusal) as cm:
                    records.verify_baseline(b, self.resolved_band_record())
                self.assertEqual(cm.exception.key, key)

    def test_a_run_taken_at_another_rate_is_refused(self):
        with open(os.path.join(self.dir, "r3", "run.json"), "w") as fh:
            json.dump({"offered_rate": 350, "cpu_limit": "250m",
                       "replicas_from": 1, "replicas_to": 1,
                       "mode": "bootstrap", "image_digest": "sha256:abc"}, fh)
        with self.assertRaises(records.Refusal) as cm:
            records.verify_baseline(self.baseline(),
                                    self.resolved_band_record())
        self.assertEqual(
            cm.exception.key,
            "a_named_run_was_not_taken_at_the_ratified_reference_load")

    def test_a_barred_tuning_run_is_refused(self):
        reg = copy.deepcopy(self.reg)
        reg["steady_state_selection"]["tuning_run_bar"]["barred_run_ids"] = \
            ["r3"]
        with self.assertRaises(records.Refusal) as cm:
            records.verify_baseline(self.baseline(), reg)
        self.assertEqual(cm.exception.key,
                         "the_evidence_names_a_barred_tuning_run")

    def test_the_sample_count_is_recomputed_not_read(self):
        """Grow one run's series and the stated count must stop matching --
        which proves the count is recomputed from the series.

        Three rows, not one: the selected count is a FRACTION of the series,
        so round(11 * 0.4) is still 4 and a single extra sample does not move
        it. A one-row version of this test passed against a verifier that
        recomputed nothing, which is the hazard the repository's own note
        about self-consistent tests describes."""
        p = os.path.join(self.dir, "r2", "scaleout-samples-x.jsonl")
        with open(p, "a") as fh:
            for _ in range(3):
                fh.write(json.dumps({"served_rate_per_cpu": 10,
                                     "p95_latency_ms": 1}) + "\n")
        with self.assertRaises(records.Refusal) as cm:
            records.verify_baseline(self.baseline(),
                                    self.resolved_band_record())
        self.assertEqual(cm.exception.key,
                         "the_stated_sample_count_does_not_recompute")


class TheShippedThresholdFilesStillDeclareThemselvesInvalid(unittest.TestCase):
    def test_no_shipped_file_claims_validity(self):
        try:
            import yaml
        except ImportError:
            self.skipTest("pyyaml not installed")
        d = os.path.join(HERE, "thresholds")
        for name in sorted(os.listdir(d)):
            if not name.endswith(".yaml"):
                continue
            with open(os.path.join(d, name)) as fh:
                doc = yaml.safe_load(fh)
            self.assertIs(
                doc["warmBaseline"]["p95LatencyMsValid"], False,
                "%s claims validity. No baseline has been re-measured under "
                "the new boundaries, and the steadiness band is still "
                "provisional, so no file may claim it yet" % name)


class EveryRecordLevelDisagreementIsRefused(unittest.TestCase):
    """One case per condition the verifier checks against a RUN RECORD.

    Added because the refusal-key teardown below proved fifteen declared keys
    were raised by no case at all -- among them mode, cpu limit and image,
    the three where the Python verifier (the one `make verify` runs) and its
    Go twin are most likely to drift apart. Each case here rewrites the
    record so it contradicts the claim, rather than asserting a refusal the
    tool raises for a structural reason."""

    def setUp(self):
        self.dir = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.dir, True)
        self.reg = committed()
        for rid in ("r2", "r3"):
            d = os.path.join(self.dir, rid)
            os.makedirs(d)
            with open(os.path.join(d, "run.json"), "w") as fh:
                json.dump({"offered_rate": 200, "cpu_limit": "250m",
                       "replicas_from": 1, "replicas_to": 1,
                           "mode": "bootstrap",
                           "conditions": "runtime-go,rate-200,cpu-limit-250m",
                           "image_digest": "sha256:abc"}, fh)
            with open(os.path.join(d, "scaleout-samples-x.jsonl"), "w") as fh:
                for _ in range(10):
                    fh.write(json.dumps({"served_rate_per_cpu": 10,
                                         "p95_latency_ms": 1}) + "\n")
        self._real = records.RUNS
        records.RUNS = self.dir
        self.addCleanup(setattr, records, "RUNS", self._real)

    def resolved(self, band=0.1):
        reg = copy.deepcopy(self.reg)
        gate = reg["steady_state_selection"]["gate"]
        gate["band"].update({"resolved": True, "value": band,
                             "fitted_values_per_runtime": {"go": band},
                             "fitted_from": ["tuning-go"]})
        gate["band_fitting_procedure"]["margin"].update(
            {"resolved": True, "value": 2.0})
        return reg

    def baseline(self):
        h = self.reg["registration"]["content_sha256"]
        return {"warmBaseline": {
            "p95LatencyMsValid": True, "recordedAtPerPodRate": 200,
            "validity": {
                "evidence": {"runs": ["r2", "r3"], "sampleCount": 8,
                             "selectionRuleSha256": h,
                             "steadinessState": "PASS"},
                "measuredUnder": {
                    "histogramBucketsSha256":
                        self.reg["monitoring_configuration"]
                        ["histogram_boundaries_sha256"],
                    "cpuLimit": "250m", "memoryLimit": "256Mi",
                    "perPodRate": 200, "imageDigest": "sha256:abc",
                    "referenceLoadSha256": h}}}}

    def _refusal(self, mutate_record=None, mutate_baseline=None, reg=None):
        b = copy.deepcopy(self.baseline())
        if mutate_baseline:
            mutate_baseline(b)
        if mutate_record:
            p = os.path.join(self.dir, "r2", "run.json")
            with open(p) as fh:
                rec = json.load(fh)
            mutate_record(rec)
            with open(p, "w") as fh:
                json.dump(rec, fh)
        with self.assertRaises(records.Refusal) as cm:
            records.verify_baseline(b, reg or self.resolved())
        return cm.exception

    def test_a_run_that_is_not_a_bootstrap_run_is_refused(self):
        e = self._refusal(lambda r: r.__setitem__("mode", "scaleout"))
        self.assertEqual(e.key, "a_named_run_is_not_a_bootstrap_run")

    def test_a_run_taken_under_another_cpu_limit_is_refused(self):
        e = self._refusal(lambda r: r.__setitem__("cpu_limit", "500m"))
        self.assertEqual(e.key,
                         "a_named_run_was_taken_under_a_different_cpu_limit")

    def test_a_run_taken_on_another_image_is_refused(self):
        e = self._refusal(lambda r: r.__setitem__("image_digest", "sha256:z"))
        self.assertEqual(e.key, "a_named_run_was_taken_on_a_different_image")

    def test_a_run_recording_no_image_digest_is_refused(self):
        """Refused, NOT skipped. The first implementation skipped the
        comparison when either side was empty and then reported that the
        digest agreed -- a positive verdict for a check that never ran."""
        e = self._refusal(lambda r: r.__setitem__("image_digest", ""))
        self.assertEqual(e.key, "a_named_run_records_no_image_digest")
        self.assertIn("no comparison happened", e.detail)

    def test_a_run_with_no_record_is_refused(self):
        os.remove(os.path.join(self.dir, "r2", "run.json"))
        with self.assertRaises(records.Refusal) as cm:
            records.verify_baseline(self.baseline(), self.resolved())
        self.assertEqual(cm.exception.key, "a_named_run_carries_no_record")

    def test_a_run_with_no_sample_series_is_refused(self):
        os.remove(os.path.join(self.dir, "r2", "scaleout-samples-x.jsonl"))
        with self.assertRaises(records.Refusal) as cm:
            records.verify_baseline(self.baseline(), self.resolved())
        self.assertEqual(cm.exception.key,
                         "a_named_run_carries_no_sample_series")

    def test_an_evidence_block_naming_no_runs_is_refused(self):
        e = self._refusal(mutate_baseline=lambda b: b["warmBaseline"]
                          ["validity"]["evidence"].__setitem__("runs", []))
        self.assertEqual(e.key, "the_evidence_names_no_runs")

    def test_a_non_positive_sample_count_is_refused(self):
        e = self._refusal(mutate_baseline=lambda b: b["warmBaseline"]
                          ["validity"]["evidence"].__setitem__(
                              "sampleCount", 0))
        self.assertEqual(e.key,
                         "the_stated_sample_count_is_not_a_positive_count")

    def test_a_file_with_no_warm_baseline_is_refused(self):
        with self.assertRaises(records.Refusal) as cm:
            records.verify_baseline({}, self.resolved())
        self.assertEqual(cm.exception.key, "the_file_carries_no_warm_baseline")

    def test_a_measured_under_rate_that_is_not_ratified_is_refused(self):
        e = self._refusal(mutate_baseline=lambda b: b["warmBaseline"]
                          ["validity"]["measuredUnder"].__setitem__(
                              "perPodRate", 100))
        self.assertEqual(
            e.key, "the_measured_under_rate_is_not_the_ratified_reference_load")

    def test_conditions_that_are_not_the_ratified_ones_are_refused(self):
        """The registered condition set, compared rather than rendered. It
        was read only by the document generator before, so a baseline and its
        runs could agree at 500m while both contradicted the reference load
        they claimed."""
        for key, bad in (("cpuLimit", "500m"), ("memoryLimit", "512Mi")):
            e = self._refusal(
                mutate_baseline=lambda b, k=key, v=bad: b["warmBaseline"]
                ["validity"]["measuredUnder"].__setitem__(k, v))
            self.assertEqual(
                e.key,
                "the_measured_under_configuration_is_not_the_ratified_one",
                "measuredUnder.%s was not compared to the condition set" % key)


class TheArtifactsOwnStructuralRefusals(unittest.TestCase):
    def test_an_artifact_with_no_registration_block_is_refused(self):
        with self.assertRaises(records.Refusal) as cm:
            records.verify_registration({"reference_load": {}})
        self.assertEqual(cm.exception.key,
                         "the_artifact_carries_no_registration_block")

    def test_a_registration_block_with_no_hash_is_refused(self):
        with self.assertRaises(records.Refusal) as cm:
            records.verify_registration({"registration": {}})
        self.assertEqual(cm.exception.key,
                         "the_registration_block_carries_no_content_sha256")

    def test_a_missing_binding_condition_is_refused(self):
        """The knee caveat is selected by id. By POSITION it was silently
        wrong the moment a condition is added or reordered."""
        with self.assertRaises(records.Refusal) as cm:
            records._condition({"binding_conditions": []}, "whatever")
        self.assertEqual(cm.exception.key,
                         "a_declared_binding_condition_is_missing")

    def test_unreadable_exported_boundaries_are_refused(self):
        real = records.GO_BUCKETS
        records.GO_BUCKETS = os.path.join(tempfile.mkdtemp(), "absent.go")
        self.addCleanup(setattr, records, "GO_BUCKETS", real)
        with self.assertRaises(records.Refusal) as cm:
            records.exported_boundaries()
        self.assertEqual(cm.exception.key,
                         "the_exported_boundaries_cannot_be_read")

class TheBandFittingProcedure(unittest.TestCase):
    """The procedure is declared BEFORE any tuning run exists, which is what
    makes the band identified rather than chosen."""

    def test_the_declared_statistic_is_the_one_the_gate_enforces(self):
        """A percentile fit under a maximum gate would admit a band the very
        run it was fitted from violates. The record must declare the max."""
        proc = (committed()["steady_state_selection"]["gate"]
                ["band_fitting_procedure"])
        self.assertEqual(proc["statistic"], "max_absolute_relative_change")

    def test_the_margin_is_ratified_before_any_tuning_run(self):
        """Ratified 2026-12-22, before any tuning run existed. A margin
        ratified after the maxima were known could have been picked to clear
        them, which is the retrofit the ordering prevents."""
        proc = (committed()["steady_state_selection"]["gate"]
                ["band_fitting_procedure"])
        self.assertTrue(proc["margin"]["resolved"])
        self.assertEqual(proc["margin"]["value"], 1.5)
        self.assertIn("BEFORE any", proc["margin"]["ratified"])
        self.assertEqual(proc["tuning_runs_per_runtime"], 2)

    def test_two_runs_are_combined_by_maximum_not_mean(self):
        """Which alternative wins. Combining by mean would admit a band that
        one of the two runs it was fitted from violates."""
        f = records.fit_band_across(
            {"a": [1.0] * 6 + [1.0, 1.1, 1.1, 1.1],
             "b": [1.0] * 6 + [1.0, 1.2, 1.2, 1.2]}, 1.5)
        self.assertAlmostEqual(f["combined_max"], 0.2)
        self.assertAlmostEqual(f["band"], 0.3)
        self.assertNotAlmostEqual(f["combined_max"], 0.15,
                                  msg="the two maxima were averaged")

    def test_a_runtime_without_both_tuning_runs_is_refused(self):
        for n in (1, 3):
            series = {"r%d" % i: [1.0] * 6 + [1.0, 1.1, 1.1, 1.1]
                      for i in range(n)}
            with self.assertRaises(records.Refusal) as cm:
                records.fit_band_across(series, 1.5)
            self.assertEqual(cm.exception.key,
                             "a_runtime_does_not_have_its_two_tuning_runs")

    def test_the_spread_between_the_two_runs_is_reported(self):
        """The measured justification for a margin of 1.5 rather than ~2. A
        wide spread is evidence AGAINST this margin and must be visible."""
        f = records.fit_band_across(
            {"a": [1.0] * 6 + [1.0, 1.1, 1.1, 1.1],
             "b": [1.0] * 6 + [1.0, 1.2, 1.2, 1.2]}, 1.5)
        self.assertAlmostEqual(f["spread_absolute"], 0.1)
        self.assertIsNotNone(f["spread_relative"])

    def test_no_band_can_be_fitted_from_a_provisional_margin(self):
        """The margin is ratified now, but the refusal stays reachable and
        stays tested: it is what stopped a band being fitted before the
        ratification, and what would stop one if the value were ever cleared."""
        with self.assertRaises(records.Refusal) as cm:
            records.fit_band([1.0] * 10, margin=None)
        self.assertEqual(cm.exception.key, "the_band_margin_is_provisional")

    def test_a_margin_below_one_is_refused(self):
        """It would fit a band tighter than the tuning run's own maximum, so
        the run the band came from would violate it."""
        with self.assertRaises(records.Refusal) as cm:
            records.fit_band([1.0] * 6 + [1.5] + [1.0] * 3, margin=0.5)
        self.assertEqual(cm.exception.key, "the_band_margin_is_below_one")

    def test_the_band_is_fitted_from_the_selected_window_not_the_series(self):
        """The discriminating case: a spike OUTSIDE the selected window must
        not set the band. A fit measured over the whole series would return
        the spike's change instead of the window's."""
        samples = [1.0, 9.0] + [1.0] * 8          # spike at index 1, window = last 3
        fit = records.fit_band(samples, margin=2.0)
        self.assertEqual(fit["selected_window_samples"], 4)
        self.assertEqual(fit["observed_max_relative_change"], 0.0,
                         "the band was fitted from outside the selected "
                         "window")

    def test_the_fit_is_the_maximum_times_the_margin(self):
        samples = [1.0] * 6 + [1.0, 1.2, 1.2, 1.2]
        fit = records.fit_band(samples, margin=2.0)
        self.assertAlmostEqual(fit["observed_max_relative_change"], 0.2)
        self.assertAlmostEqual(fit["band"], 0.4)

    def test_a_zero_reference_is_excluded_and_counted_when_fitting(self):
        """Same convention as the gate. The two must agree, or a band could
        be fitted under one rule and enforced under another."""
        changes, zeros = records.relative_changes([1.0, 0.0, 5.0, 5.0])
        self.assertEqual(zeros, 1)
        self.assertEqual(len(changes), 2)

    def test_a_window_with_no_defined_transition_is_refused(self):
        """Every transition the fit measures -- the window's AND the one into
        it -- must be out of a zero reference for this to fire. `[1.0]*6 +
        [0.0]*4` no longer qualifies: since the fit counts the entry
        transition, 1.0 -> 0.0 is a defined 100% change."""
        with self.assertRaises(records.Refusal) as cm:
            records.fit_band([1.0, 1.0] + [0.0] * 7 + [5.0], margin=2.0)
        self.assertEqual(cm.exception.key,
                         "the_tuning_window_has_no_defined_transition")

    def test_the_entry_transition_alone_can_define_the_fit(self):
        """The counterpart: a window of pure zeros entered from a nonzero
        sample HAS one defined transition, and is fitted rather than
        refused."""
        fit = records.fit_band([1.0] * 6 + [0.0] * 4, margin=2.0)
        self.assertEqual(fit["transitions_measured"], 1)
        self.assertEqual(fit["zero_reference_transitions"], 3)
        self.assertAlmostEqual(fit["observed_max_relative_change"], 1.0)

    def test_a_tuning_window_admitting_no_transition_is_refused(self):
        """Two samples select one, and one sample admits no transition -- so
        there is nothing to fit a band from. Refused rather than returning a
        band of zero, which would be the tightest possible band and would
        fail every baseline run forever."""
        with self.assertRaises(records.Refusal) as cm:
            records.fit_band([1.0, 2.0], margin=2.0)
        self.assertEqual(cm.exception.key,
                         "the_tuning_window_admits_no_transition")

    def test_the_default_is_per_runtime_and_sharing_needs_justification(self):
        proc = (committed()["steady_state_selection"]["gate"]
                ["band_fitting_procedure"]["per_runtime_not_shared"])
        self.assertIn("per runtime", proc["default"])
        self.assertIn("measurement", proc["a_shared_band_requires_justification"])


class TheAntiRetrofitGuard(unittest.TestCase):
    """A band is RECOMPUTED from the tuning runs it names. Widening it to make
    a failing baseline run pass is refused, not merely discouraged."""

    def setUp(self):
        self.dir = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.dir, True)
        self.reg = committed()
        self._real = records.RUNS
        records.RUNS = self.dir
        self.addCleanup(setattr, records, "RUNS", self._real)

    def _tuning_pair(self, runtime, spikes=(1.1, 1.2)):
        """A runtime's two tuning runs, as the ratified procedure requires."""
        runs, series = [], {}
        for i, spike in enumerate(spikes, start=1):
            rid = "tuning-%s-r%d" % (runtime, i)
            self._tuning_run(rid, runtime, spike)
            runs.append(rid)
            series[rid] = [1.0] * 6 + [1.0, spike, spike, spike]
        return runs, records.fit_band_across(series, 1.5)["band"]

    def _tuning_run(self, run_id, runtime, spike=1.2):
        d = os.path.join(self.dir, run_id)
        os.makedirs(d)
        with open(os.path.join(d, "run.json"), "w") as fh:
            json.dump({"offered_rate": 200, "cpu_limit": "250m",
                       "replicas_from": 1, "replicas_to": 1,
                       "mode": "bootstrap", "image_digest": "sha256:abc",
                       "conditions": "runtime-%s,rate-200" % runtime}, fh)
        series = [1.0] * 6 + [1.0, spike, spike, spike]
        with open(os.path.join(d, "scaleout-samples-x.jsonl"), "w") as fh:
            for v in series:
                fh.write(json.dumps({"served_rate_per_cpu": 10,
                                     "p95_latency_ms": v}) + "\n")
        return records.fit_band(series, margin=2.0)["band"]

    def _resolved(self, per_runtime, fitted_from, margin=1.5):
        reg = copy.deepcopy(self.reg)
        gate = reg["steady_state_selection"]["gate"]
        gate["band"].update({"resolved": True,
                             "value": min(per_runtime.values()),
                             "fitted_values_per_runtime": per_runtime,
                             "fitted_from": fitted_from})
        gate["band_fitting_procedure"]["margin"].update(
            {"resolved": True, "value": margin})
        return reg

    def test_a_band_that_recomputes_is_accepted(self):
        runs, b = self._tuning_pair("go")
        checks = records.verify_band_provenance(
            self._resolved({"go": b}, runs))
        self.assertTrue(any(lvl == "ok" for lvl, _ in checks))

    def test_a_widened_band_is_refused(self):
        """THE case. The band is widened by hand -- as it would be to make a
        failing baseline run pass -- and the tuning run it names no longer
        recomputes to it."""
        runs, b = self._tuning_pair("go")
        with self.assertRaises(records.Refusal) as cm:
            records.verify_band_provenance(
                self._resolved({"go": b * 3}, runs))
        self.assertEqual(cm.exception.key,
                         "a_registered_band_does_not_recompute")
        self.assertIn("made", cm.exception.detail)

    def test_a_narrowed_band_is_refused_too(self):
        """Both directions. A band edited in either direction no longer
        describes the run it claims to come from."""
        runs, b = self._tuning_pair("go")
        with self.assertRaises(records.Refusal) as cm:
            records.verify_band_provenance(
                self._resolved({"go": b / 2}, runs))
        self.assertEqual(cm.exception.key,
                         "a_registered_band_does_not_recompute")

    def test_widening_the_margin_is_refused_unless_the_band_follows(self):
        """A margin bump is the other way to widen a band. It only passes if
        every band recomputes under the NEW margin -- which is a visible,
        wholesale change to the procedure, not a quiet edit to one number."""
        runs, b = self._tuning_pair("go")
        with self.assertRaises(records.Refusal) as cm:
            records.verify_band_provenance(
                self._resolved({"go": b}, runs, margin=4.0))
        self.assertEqual(cm.exception.key,
                         "a_registered_band_does_not_recompute")

    def test_a_resolved_band_on_a_provisional_margin_is_refused(self):
        runs, b = self._tuning_pair("go")
        reg = self._resolved({"go": b}, runs)
        reg["steady_state_selection"]["gate"]["band_fitting_procedure"][
            "margin"].update({"resolved": False, "value": None})
        with self.assertRaises(records.Refusal) as cm:
            records.verify_band_provenance(reg)
        self.assertEqual(cm.exception.key,
                         "a_resolved_band_rests_on_a_provisional_margin")

    def test_a_resolved_band_naming_no_tuning_run_is_refused(self):
        with self.assertRaises(records.Refusal) as cm:
            records.verify_band_provenance(self._resolved({"go": 0.4}, []))
        self.assertEqual(cm.exception.key,
                         "a_resolved_band_names_no_tuning_runs")

    def test_a_band_for_a_runtime_with_no_tuning_run_is_refused(self):
        """A figure that recomputes from nothing is exactly what this guard
        exists to catch -- including one copied from another runtime."""
        runs, b = self._tuning_pair("go")
        with self.assertRaises(records.Refusal) as cm:
            records.verify_band_provenance(
                self._resolved({"go": b, "java": b}, runs))
        self.assertEqual(cm.exception.key, "a_carried_band_names_no_tuning_run",
                         "java's band recomputes from nothing and was not "
                         "refused -- a figure copied from another runtime is "
                         "exactly what this guard exists to catch")

    def test_a_tuning_run_whose_runtime_has_no_band_is_refused(self):
        go_runs, b = self._tuning_pair("go")
        java_runs, _ = self._tuning_pair("java")
        with self.assertRaises(records.Refusal) as cm:
            records.verify_band_provenance(
                self._resolved({"go": b}, go_runs + java_runs))
        self.assertEqual(cm.exception.key, "a_fitted_runtime_carries_no_band",
                         "java has two tuning runs and no band, and the "
                         "record was accepted anyway")

    def test_a_runtime_with_only_one_tuning_run_is_refused(self):
        """Two is the ratified count. One would need a larger margin and a
        weaker justification, so a band fitted from one is refused rather
        than quietly accepted at the smaller margin."""
        self._tuning_run("tuning-go-r1", "go", 1.1)
        with self.assertRaises(records.Refusal) as cm:
            records.verify_band_provenance(
                self._resolved({"go": 0.4}, ["tuning-go-r1"]))
        self.assertEqual(cm.exception.key,
                         "a_runtime_does_not_have_its_two_tuning_runs")

    def test_an_unresolved_band_may_carry_nothing(self):
        for field, value in (("value", 0.4), ("fitted_from", ["x"]),
                            ("fitted_values_per_runtime", {"go": 0.4})):
            reg = copy.deepcopy(self.reg)
            reg["steady_state_selection"]["gate"]["band"][field] = value
            with self.assertRaises(records.Refusal) as cm:
                records.verify_band_provenance(reg)
            self.assertIn("unresolved_band", cm.exception.key,
                          "%s was carried on an unresolved band" % field)

    def test_the_committed_band_is_provisional_and_empty(self):
        checks = records.verify_band_provenance(self.reg)
        self.assertTrue(any("provisional" in d for _, d in checks))

    def test_a_run_declaring_no_runtime_is_refused(self):
        d = os.path.join(self.dir, "nameless")
        os.makedirs(d)
        with open(os.path.join(d, "run.json"), "w") as fh:
            json.dump({"offered_rate": 200, "replicas_from": 1,
                       "replicas_to": 1, "conditions": "rate-200"}, fh)
        with self.assertRaises(records.Refusal) as cm:
            records.run_runtime("nameless")
        self.assertEqual(cm.exception.key, "a_named_run_declares_no_runtime")


class TheBandIsPerRuntime(unittest.TestCase):
    """No figure crosses runtimes. Story 10.4 verifies each independently."""

    def setUp(self):
        self.dir = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.dir, True)
        self.reg = committed()
        self._real = records.RUNS
        records.RUNS = self.dir
        self.addCleanup(setattr, records, "RUNS", self._real)
        for rid, runtime in (("r2", "go"), ("r3", "go")):
            d = os.path.join(self.dir, rid)
            os.makedirs(d)
            with open(os.path.join(d, "run.json"), "w") as fh:
                json.dump({"offered_rate": 200, "cpu_limit": "250m",
                       "replicas_from": 1, "replicas_to": 1,
                           "mode": "bootstrap", "image_digest": "sha256:abc",
                           "conditions": "runtime-%s,rate-200" % runtime}, fh)
            with open(os.path.join(d, "scaleout-samples-x.jsonl"), "w") as fh:
                for _ in range(10):
                    fh.write(json.dumps({"served_rate_per_cpu": 10,
                                         "p95_latency_ms": 1}) + "\n")

    def baseline(self):
        h = self.reg["registration"]["content_sha256"]
        return {"warmBaseline": {
            "p95LatencyMsValid": True, "recordedAtPerPodRate": 200,
            "validity": {
                "evidence": {"runs": ["r2", "r3"], "sampleCount": 8,
                             "selectionRuleSha256": h,
                             "steadinessState": "PASS"},
                "measuredUnder": {
                    "histogramBucketsSha256":
                        self.reg["monitoring_configuration"]
                        ["histogram_boundaries_sha256"],
                    "cpuLimit": "250m", "memoryLimit": "256Mi",
                    "perPodRate": 200, "imageDigest": "sha256:abc",
                    "referenceLoadSha256": h}}}}

    def _reg(self, per_runtime):
        reg = copy.deepcopy(self.reg)
        gate = reg["steady_state_selection"]["gate"]
        gate["band"].update({"resolved": True, "value": 0.1,
                             "fitted_values_per_runtime": per_runtime,
                             "fitted_from": ["tuning-x"]})
        gate["band_fitting_procedure"]["margin"].update(
            {"resolved": True, "value": 2.0})
        return reg

    def test_another_runtimes_band_does_not_judge_this_one(self):
        """The case that makes 'no figure is inferred from another runtime'
        checkable: a java band registered, go runs named, and the baseline is
        refused rather than judged by java's number."""
        with self.assertRaises(records.Refusal) as cm:
            records.verify_baseline(self.baseline(), self._reg({"java": 0.1}))
        self.assertEqual(cm.exception.key,
                         "no_band_is_registered_for_this_runtime")
        self.assertIn("NOT a substitute", cm.exception.detail)

    def test_the_runtimes_own_band_judges_it(self):
        checks = records.verify_baseline(self.baseline(),
                                         self._reg({"go": 0.1}))
        self.assertTrue(any("runtime 'go'" in d for _, d in checks))

    def test_a_baseline_pooling_two_runtimes_is_refused(self):
        with open(os.path.join(self.dir, "r3", "run.json")) as fh:
            rec = json.load(fh)
        rec["conditions"] = "runtime-java,rate-200"
        with open(os.path.join(self.dir, "r3", "run.json"), "w") as fh:
            json.dump(rec, fh)
        with self.assertRaises(records.Refusal) as cm:
            records.verify_baseline(self.baseline(),
                                    self._reg({"go": 0.1, "java": 0.1}))
        self.assertEqual(cm.exception.key,
                         "the_named_runs_are_not_all_one_runtime")

class TheDerivationReproducesTheCommittedConvention(unittest.TestCase):
    """The strongest check available on the aggregation rule: run the
    derivation's own pooling over the REAL 2026-10-27 runs and require it to
    reproduce the figure `thresholds/go.yaml` publishes.

    This is not a self-consistency test. The expected value was published by
    a different process, months earlier, and is read here out of the
    committed threshold file rather than restated -- so a derivation that
    pooled the wrong window, averaged the wrong field, or used a median
    where the convention is a mean would fail it."""

    RUNS = ["20261027T181147Z-go-bootstrap-r2",
            "20261027T184045Z-go-bootstrap-r3"]

    def test_the_pooled_window_is_192_samples(self):
        """The figure calibration/runs/README.md states for these two runs."""
        pooled = records._pooled_window(self.RUNS, "p95_latency_ms")
        self.assertEqual(len(pooled), 192)

    def test_the_pooled_mean_reproduces_the_published_served_rate(self):
        pooled = records._pooled_window(self.RUNS, "served_rate_per_cpu")
        got = round(sum(pooled) / len(pooled), 1)
        path = os.path.join(HERE, "thresholds", "go.yaml")
        published = None
        with open(path) as fh:
            lines = fh.readlines()
        for line in lines:
            if "servedRatePerCPU:" in line:
                published = float(line.split(":", 1)[1].strip())
                break
        self.assertIsNotNone(published,
                             "go.yaml publishes no servedRatePerCPU to grade "
                             "the derivation against")
        self.assertEqual(got, published,
                         "the derivation pools to %r and go.yaml publishes "
                         "%r" % (got, published))

    def test_both_fields_read_the_same_window(self):
        """Comparability is defined by both signals, so one baseline's two
        figures cannot come from two different windows."""
        a = records._comparable_series(self.RUNS[0], "p95_latency_ms")
        b = records._comparable_series(self.RUNS[0], "served_rate_per_cpu")
        self.assertEqual(len(a), len(b))

class RegisteringTheBand(unittest.TestCase):
    """The band reaches the record by computation, never by hand."""

    def setUp(self):
        self.dir = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.dir, True)
        self.reg = committed()
        self._real = records.RUNS
        records.RUNS = self.dir
        self.addCleanup(setattr, records, "RUNS", self._real)

    def _run(self, run_id, runtime, spike, tuning=True):
        d = os.path.join(self.dir, run_id)
        os.makedirs(d)
        conds = "runtime-%s,rate-200" % runtime
        if tuning:
            conds += ",tuning-run,band-fitting-only"
        with open(os.path.join(d, "run.json"), "w") as fh:
            json.dump({"offered_rate": 200, "cpu_limit": "250m",
                       "replicas_from": 1, "replicas_to": 1,
                       "mode": "bootstrap", "image_digest": "sha256:abc",
                       "conditions": conds}, fh)
        with open(os.path.join(d, "scaleout-samples-x.jsonl"), "w") as fh:
            for v in [1.0] * 6 + [1.0, spike, spike, spike]:
                fh.write(json.dumps({"served_rate_per_cpu": 10,
                                     "p95_latency_ms": v}) + "\n")

    def test_only_runs_declaring_themselves_tuning_runs_are_used(self):
        """Read from the runs' own records, so a run cannot be quietly
        included or excluded by whoever types the command."""
        self._run("t-go-1", "go", 1.1)
        self._run("t-go-2", "go", 1.2)
        self._run("baseline-go", "go", 1.9, tuning=False)
        found, skipped = records.discover_tuning_runs()
        self.assertEqual(found, {"go": ["t-go-1", "t-go-2"]})
        self.assertEqual(skipped, [])

    def test_the_fit_is_computed_and_the_runs_are_barred_in_one_write(self):
        self._run("t-go-1", "go", 1.1)
        self._run("t-go-2", "go", 1.2)
        fit = records.register_band(self.reg)
        self.assertTrue(fit["resolved"])
        self.assertAlmostEqual(fit["fitted_values_per_runtime"]["go"], 0.3)
        self.assertEqual(fit["fitted_from"], ["t-go-1", "t-go-2"])
        # Barred in the SAME write that registers the band, not a later step
        # somebody could forget.
        self.assertEqual(fit["barred_run_ids"], ["t-go-1", "t-go-2"])

    def test_the_spread_is_recorded_per_runtime(self):
        self._run("t-go-1", "go", 1.1)
        self._run("t-go-2", "go", 1.2)
        d = records.register_band(self.reg)["fit_detail"]["go"]
        self.assertAlmostEqual(d["spread_absolute"], 0.1)
        self.assertEqual(sorted(d["observed_maxima"]), ["t-go-1", "t-go-2"])

    def test_refitting_an_already_registered_band_is_refused(self):
        """THE retrofit vector. Re-running the fit after a baseline run fails
        the gate would widen the band if a tuning run were added; refusing
        here makes any genuine change visible as a deletion in a commit."""
        self._run("t-go-1", "go", 1.1)
        self._run("t-go-2", "go", 1.2)
        reg = copy.deepcopy(self.reg)
        reg["steady_state_selection"]["gate"]["band"]["resolved"] = True
        with self.assertRaises(records.Refusal) as cm:
            records.register_band(reg)
        self.assertEqual(cm.exception.key, "the_band_is_already_registered")
        self.assertIn("widened", cm.exception.detail)

    def test_no_tuning_run_is_refused(self):
        self._run("baseline-go", "go", 1.2, tuning=False)
        with self.assertRaises(records.Refusal) as cm:
            records.register_band(self.reg)
        self.assertEqual(cm.exception.key, "no_tuning_run_declares_itself")

    def test_the_single_value_is_the_tightest_and_does_not_govern(self):
        """A reader of one number must not be misled: the gate reads the
        per-runtime map and nothing else, and `value` is the tightest of the
        four so it can never be mistaken for a permissive fallback."""
        self._run("t-go-1", "go", 1.1)
        self._run("t-go-2", "go", 1.1)
        self._run("t-java-1", "java", 1.5)
        self._run("t-java-2", "java", 1.5)
        fit = records.register_band(self.reg)
        self.assertEqual(fit["value"],
                         min(fit["fitted_values_per_runtime"].values()))
        self.assertLess(fit["value"], fit["fitted_values_per_runtime"]["java"])

# ---------------------------------------------------------------------------
# Every declared refusal key must be raised by some case in this file.
#
# profiles/test_compile.py and profiles/test_split.py both enforce this and
# this suite did not, which left about a dozen keys unexercised -- including
# the mode, cpu-limit and image comparisons, the three where the Python and
# Go implementations are most likely to drift apart. A key that no case
# raises is a refusal nobody has seen fire.
# ---------------------------------------------------------------------------

_RAISED = set()
_REAL_REFUSAL_INIT = records.Refusal.__init__


def _recording_init(self, key, detail=""):
    _RAISED.add(key)
    _REAL_REFUSAL_INIT(self, key, detail)


def setUpModule():
    records.Refusal.__init__ = _recording_init


def tearDownModule():
    records.Refusal.__init__ = _REAL_REFUSAL_INIT
    declared = set(records.REFUSAL_KEYS)
    missing = sorted(declared - _RAISED)
    if missing:
        raise AssertionError(
            "these declared refusal keys are raised by no case in this "
            "suite, so nobody has seen them fire: " + ", ".join(missing))
    # THE OTHER DIRECTION. Only `declared - raised` was checked, so a key
    # the module raises and never declares was invisible to the very gate
    # that exists to catch it -- which is how
    # `every_declared_tuning_run_is_an_invalid_measurement` shipped
    # undeclared while a test asserted it by name.
    undeclared = sorted(_RAISED - declared)
    if undeclared:
        raise AssertionError(
            "these refusal keys are RAISED but appear in no REFUSAL_KEYS "
            "entry, so no consumer can enumerate them: "
            + ", ".join(undeclared))


class TheThreeRunClassesAreMutuallyExclusive(unittest.TestCase):
    """A run that both fits the band and carries a baseline makes the band
    circular -- the one failure the tuning-run bar exists to prevent. Refused
    by the tool, because naming discipline is not a control."""

    def setUp(self):
        self.dir = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.dir, True)
        self._real = records.RUNS
        records.RUNS = self.dir
        self.addCleanup(setattr, records, "RUNS", self._real)

    def _plant(self, run_id, conds):
        d = os.path.join(self.dir, run_id)
        os.makedirs(d)
        with open(os.path.join(d, "run.json"), "w") as fh:
            json.dump({"offered_rate": 200, "cpu_limit": "250m",
                       "replicas_from": 1, "replicas_to": 1,
                       "mode": "bootstrap", "image_digest": "sha256:abc",
                       "conditions": "runtime-go,rate-200," + conds}, fh)
        with open(os.path.join(d, "scaleout-samples-x.jsonl"), "w") as fh:
            for _ in range(10):
                fh.write(json.dumps({"served_rate_per_cpu": 10,
                                     "p95_latency_ms": 1.0,
                                     "pod": "solo"}) + "\n")

    def test_one_class_is_read_and_two_are_refused(self):
        self.assertEqual(
            records.run_classes({"conditions": "runtime-go,tuning-run"}),
            ["tuning-run"])
        self.assertEqual(
            records.run_classes(
                {"conditions": "tuning-run,baseline-run"}),
            ["tuning-run", "baseline-run"])

    def test_a_run_serving_two_purposes_cannot_support_a_baseline(self):
        self._plant("t-go-two", "tuning-run,baseline-run")
        with self.assertRaises(records.Refusal) as caught:
            records._run_record_check("t-go-two", 200)
        self.assertEqual(caught.exception.key,
                         "a_run_declares_more_than_one_class")
        self.assertIn("circular", str(caught.exception))

    def test_a_run_declaring_one_class_passes_the_check(self):
        self._plant("t-go-one", "baseline-run")
        records._run_record_check("t-go-one", 200)

    def test_no_class_at_all_is_not_refused_by_this_rule(self):
        """The rule is about serving two purposes, not about declaring one.
        A run with no class marker is refused elsewhere if it is cited, and
        refusing it here would conflate two different faults."""
        self._plant("t-go-none", "image-cached")
        records._run_record_check("t-go-none", 200)


class TheFitMeasuresTheStatisticTheGateEnforces(unittest.TestCase):
    """Regression. fit_band measured the selected window ALONE -- 95
    transitions where the gate reads 96 -- so the band was fitted on a
    strictly smaller statistic than the one it is checked against. A run whose
    largest step is its ENTRY step was therefore handed a band it then
    violated. Not hypothetical: java tuning r2's maximum is its entry
    transition, and the window-only fit put its band 1.43x too tight
    (0.282869 against 0.404643).
    """

    def test_the_entry_transition_is_counted_in_the_fit(self):
        # The window is the last 4 of 10. Every in-window transition is zero;
        # the whole signal is the 100% step INTO the window.
        samples = [1.0] * 6 + [2.0, 2.0, 2.0, 2.0]
        fit = records.fit_band(samples, 1.5)
        self.assertEqual(fit["selected_window_samples"], 4)
        self.assertEqual(fit["transitions_measured"], 4,
                         "a 4-sample window has 4 transitions once the one "
                         "into it is counted, not 3")
        self.assertTrue(fit["entry_transition_counted"])
        self.assertAlmostEqual(fit["observed_max_relative_change"], 1.0,
                               msg="the entry step IS the maximum here; "
                                   "measuring the window alone reports 0.0")
        self.assertAlmostEqual(fit["band"], 1.5)

    def test_the_fitted_band_is_never_one_its_own_tuning_run_violates(self):
        """The non-vacuity check: under the window-only fit this series got
        band 0.0 and the gate FAILED it, so the band was refused by the very
        run it was fitted from."""
        samples = [1.0] * 6 + [2.0, 2.0, 2.0, 2.0]
        fit = records.fit_band(samples, 1.5)
        verdict = records.steadiness(samples, band=fit["band"])
        self.assertEqual(verdict["state"], "PASS",
                         "a band fitted from a run must admit that run")

    def test_the_fit_equals_the_gates_own_reading_at_margin_one(self):
        """At a margin of exactly 1 the band IS the observed maximum, so the
        gate must sit exactly on its boundary and pass. If the fit measured
        fewer transitions than the gate, some series would fail here."""
        for samples in ([1.0] * 6 + [2.0, 2.0, 2.0, 2.0],
                        [1.0] * 6 + [1.0, 1.1, 1.0, 1.2],
                        [5.0, 5.0, 5.0, 4.0, 4.4, 4.0, 4.0, 4.0, 4.0, 4.0],
                        [0.24, 0.24, 0.25, 0.24, 0.24, 0.26, 0.24, 0.24,
                         0.24, 0.25]):
            fit = records.fit_band(samples, 1.0)
            verdict = records.steadiness(samples, band=fit["band"])
            self.assertEqual(
                verdict["state"], "PASS",
                "series %r fits band %r and the gate reads it as %s"
                % (samples, fit["band"], verdict["state"]))

    def test_every_selected_window_has_a_transition_into_it(self):
        """Why fit_band's `start >= 1` guard is defensive rather than dead:
        under the DECLARED fraction the window never starts at index 0, so the
        entry transition always exists. The guard exists for a future
        fraction, and this pins the present one."""
        for n in range(records.MIN_WINDOW_SAMPLES, 500):
            start, window = records.select_window([1.0] * n)
            self.assertGreaterEqual(
                start, 1,
                "a %d-sample run selected a window starting at index %d, so "
                "there is no transition into it" % (n, start))


class TheExclusionsAreNotFittedAsARuntime(unittest.TestCase):
    """Regression. discover_tuning_runs put its exclusions under a
    `_excluded` key in the SAME dict as the runtimes, and register_band
    iterated it as though it were a runtime whose run ids were (run_id, why)
    tuples. Live result was `TypeError: join() argument must be str, bytes or
    os.PathLike object, not 'tuple'` -- and with exactly two exclusions it
    would instead have fitted a band for a phantom runtime, let it win the
    published single `value` through min(), and written tuples into
    barred_run_ids.
    """

    def setUp(self):
        self.dir = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.dir, True)
        self.reg = committed()
        self._real = records.RUNS
        records.RUNS = self.dir
        self.addCleanup(setattr, records, "RUNS", self._real)

    def _run(self, run_id, runtime, spike, replicas=1):
        d = os.path.join(self.dir, run_id)
        os.makedirs(d)
        with open(os.path.join(d, "run.json"), "w") as fh:
            json.dump({"offered_rate": 200, "cpu_limit": "250m",
                       "replicas_from": replicas, "replicas_to": replicas,
                       "mode": "bootstrap", "image_digest": "sha256:abc",
                       "conditions": "runtime-%s,rate-200,tuning-run,"
                                     "band-fitting-only" % runtime}, fh)
        with open(os.path.join(d, "scaleout-samples-x.jsonl"), "w") as fh:
            for v in [1.0] * 6 + [1.0, spike, spike, spike]:
                fh.write(json.dumps({"served_rate_per_cpu": 10,
                                     "p95_latency_ms": v}) + "\n")

    def test_two_exclusions_do_not_become_a_phantom_runtime(self):
        """TWO is the dangerous count: it satisfies the per-runtime run-count
        check, so the phantom runtime would have reached a real fit."""
        self._run("t-go-1", "go", 1.1)
        self._run("t-go-2", "go", 1.2)
        self._run("t-bad-1", "java", 9.0, replicas=2)
        self._run("t-bad-2", "java", 9.0, replicas=2)
        fit = records.register_band(self.reg)
        self.assertEqual(sorted(fit["fitted_values_per_runtime"]), ["go"])
        self.assertNotIn("_excluded", fit["fitted_values_per_runtime"])
        self.assertEqual(fit["fitted_from"], ["t-go-1", "t-go-2"])
        self.assertEqual(fit["barred_run_ids"], ["t-go-1", "t-go-2"])
        for run_id in fit["barred_run_ids"]:
            self.assertIsInstance(run_id, str,
                                  "a (run_id, why) tuple reached the barred "
                                  "list")
        # The published single value must come from a real runtime.
        self.assertAlmostEqual(fit["value"],
                               fit["fitted_values_per_runtime"]["go"])

    def test_the_exclusions_are_published_with_their_reason(self):
        self._run("t-go-1", "go", 1.1)
        self._run("t-go-2", "go", 1.2)
        self._run("t-bad-1", "java", 9.0, replicas=2)
        fit = records.register_band(self.reg)
        got = fit["excluded_from_fitting"]
        self.assertEqual([e["run_id"] for e in got], ["t-bad-1"])
        self.assertIn("2 replicas", got[0]["why"])

    def test_a_corpus_of_only_invalid_tuning_runs_refuses_rather_than_crashes(
            self):
        """All invalid is NOT the same as none declared, and the researcher
        must be told which it is. This raised TypeError before."""
        self._run("t-bad-1", "java", 9.0, replicas=2)
        self._run("t-bad-2", "java", 9.0, replicas=2)
        with self.assertRaises(records.Refusal) as caught:
            records.register_band(self.reg)
        self.assertEqual(caught.exception.key,
                         "every_declared_tuning_run_is_an_invalid_measurement")
        self.assertIn("t-bad-1", str(caught.exception))

    def test_no_tuning_run_at_all_still_refuses_distinguishably(self):
        with self.assertRaises(records.Refusal) as caught:
            records.register_band(self.reg)
        self.assertEqual(caught.exception.key, "no_tuning_run_declares_itself")


class TheSuiteItselfIsWiredCorrectly(unittest.TestCase):
    """The Makefile runs this file as a SCRIPT, so a class defined after the
    main guard never exists during a gate run."""

    def test_the_main_guard_is_the_last_statement_in_this_file(self):
        with open(os.path.abspath(__file__)) as fh:
            src = fh.read()
        # rindex, not index: the first occurrence of this text in the file is
        # the LITERAL on this very line, so `index` made the check start here
        # and treat every class written below this case as "after the guard".
        # It passed only while this was the last class in the file, and the
        # next story to append one -- 10.4d did -- got a failure naming the
        # wrong defect.
        guard = src.rindex('if __name__ == "__main__":')
        after = src[guard:]
        for offender in ("\nclass ", "\ndef "):
            self.assertNotIn(
                offender, after,
                "a class or function is defined AFTER the main guard, so "
                "`python3 test_records.py` -- how the Makefile runs this "
                "suite -- will not define it and its cases will not run")

    def test_every_test_class_is_reachable_as_a_script(self):
        """Counts the classes in the source and compares to the classes the
        module actually defines, which differ exactly when something sits
        below the guard."""
        with open(os.path.abspath(__file__)) as fh:
            src = fh.read()
        declared = src.count("\nclass ")
        defined = sum(1 for v in list(globals().values())
                      if isinstance(v, type) and issubclass(v, unittest.TestCase))
        self.assertEqual(declared, defined,
                         "%d test classes are written in this file and %d are "
                         "defined at run time" % (declared, defined))


class TheFourthRunClassReachesNoStatistic(unittest.TestCase):
    """Story 10.4d. `calibration-run` is a declared class with no member on
    disk, so every case here plants one.

    Asserted PER CONSUMER rather than once centrally: the two sites that
    `KeyError`d on a fourth class were reachable only through two different
    consumers, and a single `run_corpus` assertion would have passed while
    both of them crashed.
    """

    def setUp(self):
        self.dir = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.dir, True)
        self._real = records.RUNS
        records.RUNS = self.dir
        self.addCleanup(setattr, records, "RUNS", self._real)
        # The corpus cache is NOT cleared: its key carries the realpath of
        # RUNS, so a temp dir gets its own entry and the real corpus's entry
        # survives. Clearing it made every later case in this process
        # re-judge every run on disk, which added 80 s to the gate.

    def _plant(self, run_id, conds, rate=200):
        d = os.path.join(self.dir, run_id)
        os.makedirs(d)
        with open(os.path.join(d, "run.json"), "w") as fh:
            json.dump({"offered_rate": rate, "cpu_limit": "250m",
                       "replicas_from": 1, "replicas_to": 1,
                       "mode": "bootstrap", "image_digest": "sha256:abc",
                       "conditions": "runtime-go,rate-200," + conds}, fh)
        with open(os.path.join(d, "scaleout-samples-x.jsonl"), "w") as fh:
            for _ in range(10):
                fh.write(json.dumps({"served_rate_per_cpu": 10,
                                     "p95_latency_ms": 1.0,
                                     "pod": "solo"}) + "\n")
        return run_id

    # --- consumer 1: the router itself ----------------------------------
    def test_the_class_routes_to_its_own_corpus(self):
        self.assertIn("calibration-run", records.RUN_CLASSES)
        self.assertEqual(
            records.run_corpus({"conditions": "runtime-go,calibration-run"}),
            records.CORPUS_CALIBRATION)

    def test_the_corpus_is_none_of_the_counted_ones(self):
        for other in (records.CORPUS_CLEAN, records.CORPUS_INSTABILITY,
                      records.CORPUS_TUNING, records.CORPUS_BASELINE,
                      records.CORPUS_DIAGNOSTIC):
            self.assertNotEqual(records.CORPUS_CALIBRATION, other)

    def test_a_marker_still_beats_the_fourth_class(self):
        """The marker is tested BEFORE the class, and a run carrying both is
        a mistake whose conservative answer is the ladder."""
        self.assertEqual(
            records.run_corpus(
                {"conditions": "calibration-run,regime-diagnostic"}),
            records.CORPUS_DIAGNOSTIC)
        self.assertEqual(
            records.run_corpus(
                {"conditions": "calibration-run,instability-case"}),
            records.CORPUS_INSTABILITY)

    def test_two_classes_are_still_refused_with_the_fourth(self):
        self._plant("t-go-two", "calibration-run,validation-run")
        with self.assertRaises(records.Refusal) as caught:
            records._run_record_check("t-go-two", 200)
        self.assertEqual(caught.exception.key,
                         "a_run_declares_more_than_one_class")

    # --- consumer 2: the corpus index -----------------------------------
    def test_the_corpus_index_places_it_and_does_not_crash(self):
        """`_corpus_index` carried an explicit 7-corpus tuple and raised
        KeyError on the eighth, which killed every consumer of the index on
        the first calibration run."""
        rid = self._plant("t-go-cal", "calibration-run")
        kept = [r["run_id"] for r in records.admissible_runs_report(
            records.CORPUS_CALIBRATION)]
        self.assertIn(rid, kept)
        for other in (records.CORPUS_CLEAN, records.CORPUS_TUNING,
                      records.CORPUS_BASELINE, records.CORPUS_INSTABILITY,
                      records.CORPUS_DIAGNOSTIC):
            self.assertNotIn(
                rid, [r["run_id"]
                      for r in records.admissible_runs_report(other)],
                "a calibration run reached the %s corpus" % other)

    def test_it_reaches_neither_clean_arm_nor_any_other_selector(self):
        self._plant("t-go-cal", "calibration-run")
        for corpus in (records.CORPUS_CLEAN, records.CORPUS_TUNING,
                       records.CORPUS_BASELINE, records.CORPUS_INSTABILITY,
                       records.CORPUS_DIAGNOSTIC):
            self.assertEqual(records.admissible_runs(corpus), {},
                             "a calibration run was selected as %s" % corpus)

    # --- consumer 3: the band fit ---------------------------------------
    def test_it_is_not_discovered_as_a_tuning_run(self):
        """`discover_tuning_runs` reads raw conditions rather than
        run_corpus. It requires the `tuning-run` token POSITIVELY, so the
        fourth class is excluded structurally -- audited rather than
        assumed."""
        self._plant("t-go-cal", "calibration-run")
        found, excluded = records.discover_tuning_runs()
        self.assertEqual(found, {})
        self.assertEqual(excluded, [])

    # --- consumer 4: the baseline pair ----------------------------------
    def test_it_is_not_a_baseline_candidate(self):
        """`derive_baseline` also reads raw conditions. A calibration run
        declares no `baseline-run`, so it cannot be MIS-ROUTED into a
        baseline pair: the pair is simply short, which is an explicit
        refusal rather than a silent inclusion."""
        reg = copy.deepcopy(committed())
        band = reg["steady_state_selection"]["gate"]["band"]
        band["resolved"] = True
        band["fitted_values_per_runtime"] = {"go": 5.0}
        reg["steady_state_selection"]["tuning_run_bar"]["barred_run_ids"] = []
        self._plant("t-go-cal", "calibration-run")
        with self.assertRaises(records.Refusal) as caught:
            records.derive_baseline(reg, "go")
        self.assertEqual(caught.exception.key,
                         "a_runtime_does_not_have_its_two_baseline_runs")
        self.assertIn("0 run(s)", str(caught.exception))


class EachArtifactSuppliesItsOwnProvenanceSentences(unittest.TestCase):
    """`register` hardcoded `why_one_hash` ("the reference load and the
    selection rule register together") and `fixed_before`, and every artifact
    in this directory inherited them -- so `rungs.json` published provenance
    prose about an artifact it does not describe, and a `fixed_before`
    claiming everything predates a measurement that its own `regenerate_when`
    contradicts. The block is outside `content_sha256`, so the correction
    moved no hash."""

    def test_the_defaults_are_this_module_s_own_and_still_apply_here(self):
        with open(records.ARTIFACT) as fh:
            block = json.load(fh)["registration"]
        self.assertEqual(block["why_one_hash"], records.WHY_ONE_HASH)
        self.assertEqual(block["fixed_before"], records.FIXED_BEFORE)
        self.assertIn("the reference load and the selection rule",
                      block["why_one_hash"])

    def test_a_caller_s_sentences_win_over_the_defaults(self):
        """Which alternative wins, not that both are accepted."""
        reg = records.register({"x": 1}, "mine", "also mine")
        self.assertEqual(reg["registration"]["why_one_hash"], "mine")
        self.assertEqual(reg["registration"]["fixed_before"], "also mine")

    def test_the_provenance_block_is_not_hashed(self):
        """Why the correction was free: `content_hash` strips the whole
        registration block, so two artifacts with different sentences and
        identical content hash the same."""
        body = {"x": 1}
        a = records.register(dict(body), "one", "two")
        b = records.register(dict(body), "three", "four")
        self.assertEqual(a["registration"]["content_sha256"],
                         b["registration"]["content_sha256"])
        self.assertIn("`registration` block removed",
                      a["registration"]["hashed_over"])


class TheGoAndPythonRunClassListsAgree(unittest.TestCase):
    """The Go mirror of `RUN_CLASSES` is a second copy and nothing held it to
    the first -- unlike the histogram boundaries, which
    `test_calibration.py`'s HistogramBucketsAgreeAcrossEveryRuntime has
    pinned since Story 10.1. A run declaring a class Go cannot see reads as
    "no class declared" and is refused as unclassed rather than routed.

    A STATIC check against the Go source, so it runs in the gate with no
    cluster and no build.
    """

    GO_SOURCE = os.path.join(os.path.dirname(HERE), "internal", "warmjudge",
                             "evidence.go")

    def _go_classes(self):
        import re
        with open(self.GO_SOURCE) as fh:
            src = fh.read()
        m = re.search(
            r"for _, class := range \[\]string\{(.*?)\}", src, re.S)
        self.assertIsNotNone(
            m, "%s no longer declares the run-class list this case reads; "
               "find it and update BOTH sites" % self.GO_SOURCE)
        return tuple(re.findall(r'"([^"]+)"', m.group(1)))

    def test_the_two_lists_are_equal(self):
        go = self._go_classes()
        self.assertEqual(
            go, tuple(records.RUN_CLASSES),
            "the run classes disagree across languages. Python declares %s "
            "in calibration/records.py (RUN_CLASSES) and Go declares %s in "
            "%s (runClassesFromConditions); change BOTH in one commit"
            % (list(records.RUN_CLASSES), list(go), self.GO_SOURCE))

    def test_the_fourth_class_is_in_both(self):
        self.assertIn("calibration-run", records.RUN_CLASSES)
        self.assertIn("calibration-run", self._go_classes())

    @staticmethod
    def _comment_block_above(src, declaration):
        """The contiguous `//` comment immediately above `declaration`.

        Exact, not "everything before": this case scanned
        `src[:src.index("func runClassesFromConditions")]`, which is most of
        the file. The names it matched are in the `RunClasses` FIELD comment
        and not in the function's doc comment at all, so the function's own
        comment could have named nothing and the case would still have
        passed.
        """
        lines = src[:src.index(declaration)].splitlines()
        block = []
        for line in reversed(lines):
            if line.strip().startswith("//"):
                block.append(line)
                continue
            break
        return "\n".join(reversed(block))

    def test_the_field_comment_names_every_class(self):
        """A stale doc comment teaches the next agent the wrong list.

        The FIELD comment is where the four names are documented -- it is
        what a reader of `RunClasses` sees -- so it is what this grades, and
        it grades that comment alone.
        """
        with open(self.GO_SOURCE) as fh:
            src = fh.read()
        block = self._comment_block_above(src, "\tRunClasses []string")
        self.assertTrue(block, "no comment block above the RunClasses field")
        self.assertNotIn("func runClassesFromConditions", block)
        for cls in records.RUN_CLASSES:
            self.assertIn("`%s`" % cls, block,
                          "the RunClasses field comment does not name %r"
                          % cls)

    def test_the_function_doc_comment_points_at_the_python_list(self):
        """The comment directly above the literal, graded on its own.

        It deliberately does NOT restate the four names -- the literal is on
        the next lines -- so what it must carry is the pointer that tells a
        reader where the other copy lives.
        """
        with open(self.GO_SOURCE) as fh:
            src = fh.read()
        block = self._comment_block_above(
            src, "func runClassesFromConditions")
        self.assertTrue(block, "runClassesFromConditions has no doc comment")
        self.assertNotIn("RunClasses []string", block)
        self.assertIn("records.py", block)
        self.assertIn("RUN_CLASSES", block)


# The main guard goes LAST, after every class and after tearDownModule.
# It sat mid-file for one commit, and `python3 test_records.py` -- which is
# how the Makefile runs this suite -- then defined only the classes above it:
# 42 of 94 cases ran under the gate while `unittest discover` ran all 94, so
# the gate was green on half the suite. A test that does not run proves
# nothing, and the two invocations must agree.
if __name__ == "__main__":
    unittest.main(verbosity=2)
