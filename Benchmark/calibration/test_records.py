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
        a = os.path.join(d, "records.json")
        doc = os.path.join(d, "RECORDS.md")
        with open(a, "w") as fh:
            fh.write(artifact_text)
        with open(doc, "w") as fh:
            fh.write(document_text)
        old_a, old_d = records.ARTIFACT, records.DOCUMENT
        records.ARTIFACT, records.DOCUMENT = a, doc
        try:
            err = io.StringIO()
            with contextlib.redirect_stderr(err):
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
        self.addCleanup(lambda: None)
        self.runs = []
        for rid in ("r2", "r3"):
            d = os.path.join(self.dir, rid)
            os.makedirs(d)
            with open(os.path.join(d, "run.json"), "w") as fh:
                json.dump({"offered_rate": 200, "cpu_limit": "250m",
                           "mode": "bootstrap",
                           "image_digest": "sha256:abc"}, fh)
            with open(os.path.join(d, "scaleout-samples-x.jsonl"), "w") as fh:
                for _ in range(3):
                    fh.write(json.dumps({"served_rate_per_cpu": 10,
                                         "p95_latency_ms": 1}) + "\n")
            self.runs.append(rid)
        self._real_runs = records.RUNS
        records.RUNS = self.dir
        self.addCleanup(setattr, records, "RUNS", self._real_runs)

    def baseline(self):
        return {"warmBaseline": {
            "p95LatencyMs": 0.46, "p95LatencyMsValid": True,
            "servedRatePerCPU": 3505.2, "recordedFrom": "r2 + r3",
            "recordedAtPerPodRate": 200,
            "validity": {
                "evidence": {"runs": ["r2", "r3"], "sampleCount": 6,
                             "selectionRuleSha256": self.h,
                             "steadinessState": "PASS"},
                "measuredUnder": {"histogramBucketsSha256": self.bsha,
                                  "cpuLimit": "250m", "memoryLimit": "256Mi",
                                  "perPodRate": 200,
                                  "imageDigest": "sha256:abc",
                                  "referenceLoadSha256": self.h}}}}

    def test_a_truthful_baseline_is_accepted(self):
        checks = records.verify_baseline(self.baseline(), self.reg)
        self.assertTrue(any(lvl == "ok" for lvl, _ in checks))

    def test_an_invalid_baseline_is_not_checked(self):
        b = self.baseline()
        b["warmBaseline"]["p95LatencyMsValid"] = False
        b["warmBaseline"]["validity"]["evidence"]["runs"] = ["does-not-exist"]
        checks = records.verify_baseline(b, self.reg)
        self.assertEqual(checks[0][0], "skipped")

    def test_an_undeclared_validity_is_refused(self):
        b = self.baseline()
        del b["warmBaseline"]["p95LatencyMsValid"]
        with self.assertRaises(records.Refusal) as cm:
            records.verify_baseline(b, self.reg)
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
                    records.verify_baseline(b, self.reg)
                self.assertEqual(cm.exception.key, key)

    def test_a_run_taken_at_another_rate_is_refused(self):
        with open(os.path.join(self.dir, "r3", "run.json"), "w") as fh:
            json.dump({"offered_rate": 350, "cpu_limit": "250m",
                       "mode": "bootstrap", "image_digest": "sha256:abc"}, fh)
        with self.assertRaises(records.Refusal) as cm:
            records.verify_baseline(self.baseline(), self.reg)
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
        """Add a row to one run's series and the stated count must stop
        matching -- which proves the count is recomputed from the series."""
        p = os.path.join(self.dir, "r2", "scaleout-samples-x.jsonl")
        with open(p, "a") as fh:
            fh.write(json.dumps({"served_rate_per_cpu": 10,
                                 "p95_latency_ms": 1}) + "\n")
        with self.assertRaises(records.Refusal) as cm:
            records.verify_baseline(self.baseline(), self.reg)
        self.assertEqual(cm.exception.key,
                         "the_stated_sample_count_does_not_recompute")


class TheShippedThresholdFilesStillDeclareThemselvesInvalid(unittest.TestCase):
    def test_no_shipped_file_claims_validity(self):
        import yaml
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


if __name__ == "__main__":
    unittest.main(verbosity=2)
