#!/usr/bin/env python3
"""Grades the load-path sweep analyser.

Story 10.6's acceptance requires the driver and the analyser to be separate,
so the thing graded here must reach no cluster. That is asserted directly,
not assumed: a judge that could re-measure could steer a verdict.
"""

import importlib.util
import json
import os
import shutil
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))


def _load(name, filename):
    spec = importlib.util.spec_from_file_location(
        name, os.path.join(HERE, filename))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


analyse_loadpath = _load("analyse_loadpath", "analyse-loadpath.py")
import loadpath  # noqa: E402


def rate_record(offered, served=None, **over):
    """One admissible per-rate record, with every field the rules require."""
    row = {
        "offered_requests_per_second": offered,
        "served_requests_per_second": offered if served is None else served,
        "restarts_on_the_request_path": 0,
        "autoscaler_owned_marker_set": False,
        "hpas_found": [],
        "backlog_at_window_start": 0,
        "backlog_at_window_end": 0,
        "isolation": {field: value for field, value in (
            ("verified_at", "2026-12-27T09:00:00Z"),
            ("host", "bench-01"),
            ("co_tenants", []),
            ("cluster_context", "kind-cloudbench"),
        )},
    }
    row.update(over)
    return row


class TheAnalyserTouchesNoCluster(unittest.TestCase):
    """The half of the 10.4b split this file is responsible for."""

    def test_it_imports_no_cluster_client(self):
        with open(os.path.join(HERE, "analyse-loadpath.py")) as handle:
            source = handle.read()
        for forbidden in ("subprocess", "kubernetes", "requests",
                          "urllib", "socket", "http.client"):
            self.assertNotIn(
                "import %s" % forbidden, source,
                "the analyser imports %s, so it can reach a cluster and the "
                "10.4b split is broken" % forbidden)

    def test_it_restates_no_rule(self):
        """Every rule comes from `loadpath.py`. A second copy is a second
        thing to get wrong, and the declaration is what the gate holds."""
        with open(os.path.join(HERE, "analyse-loadpath.py")) as handle:
            source = handle.read()
        self.assertNotIn("1.0000", source)
        self.assertIn("loadpath.SERVED_SHARE_FOR_A_SUSTAINED_RATE", source)
        self.assertIn("loadpath.check_rate_admissible", source)
        self.assertIn("loadpath.sustained_ceiling", source)


class ASweepWithNoEvidenceIsUnproven(unittest.TestCase):

    def setUp(self):
        self.dir = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.dir)

    def test_a_missing_directory_refuses(self):
        with self.assertRaises(loadpath.Refusal) as caught:
            analyse_loadpath.load_sweep(os.path.join(self.dir, "nope"))
        self.assertEqual(caught.exception.key,
                         "a_rate_carries_no_positive_evidence")

    def test_an_empty_directory_refuses(self):
        """An empty sweep is UNPROVEN, not a path that sustained everything.
        The most likely way to reach it is a driver that died before its
        first rate, which must not read as success."""
        with self.assertRaises(loadpath.Refusal) as caught:
            analyse_loadpath.load_sweep(self.dir)
        self.assertEqual(caught.exception.key,
                         "a_rate_carries_no_positive_evidence")

    def test_every_rate_refused_yields_no_ceiling(self):
        for i, offered in enumerate((100, 200)):
            row = rate_record(offered, restarts_on_the_request_path=1)
            with open(os.path.join(self.dir, "%02d.json" % i), "w") as fh:
                json.dump(row, fh)
        result = analyse_loadpath.analyse(self.dir)
        self.assertEqual(result["state"], "UNPROVEN")
        self.assertIsNone(result["ceiling"])
        self.assertEqual(result["rates_admissible"], 0)


class TheCeilingFollowsTheDeclaredRule(unittest.TestCase):

    def setUp(self):
        self.dir = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.dir)

    def write(self, rows):
        for i, row in enumerate(rows):
            with open(os.path.join(self.dir, "%02d.json" % i), "w") as fh:
                json.dump(row, fh)
        return analyse_loadpath.analyse(self.dir)

    def test_the_ceiling_is_below_the_lowest_failing_rate(self):
        """Not the highest sustained rate: the highest one BELOW the lowest
        failure. A recovery above a failure must not raise it."""
        result = self.write([
            rate_record(100), rate_record(200),
            rate_record(300, served=250),
            rate_record(400),
        ])
        self.assertEqual(result["ceiling"], 200)
        self.assertIn(400, result.get("recoveries_above_the_ceiling") or [])

    def test_an_all_sustaining_ladder_is_a_lower_bound(self):
        result = self.write([rate_record(100), rate_record(200)])
        self.assertTrue(result["ceiling_is_a_lower_bound"])
        self.assertIn("LOWER BOUND", analyse_loadpath.render(result))

    def test_a_refused_rate_is_not_a_failing_rate(self):
        """A rate with incomplete evidence must not set the ceiling: a
        failing rate is a measurement, an unevidenced one is not."""
        result = self.write([
            rate_record(100), rate_record(200, hpas_found=["php-apache"]),
            rate_record(300),
        ])
        self.assertEqual(result["rates_refused"], 1)
        self.assertEqual(result["ceiling"], 300,
                         "a refused rate was treated as a failure and "
                         "capped the ceiling")

    def test_a_growing_backlog_refuses_a_fully_served_rate(self):
        """The asynchronous half: served share 1.0000 and `orders` falling
        behind is not a sustained rate."""
        result = self.write([
            rate_record(100),
            rate_record(200, backlog_at_window_end=5),
        ])
        refused = [j for j in result["per_rate"] if not j["admissible"]]
        self.assertEqual(len(refused), 1)
        self.assertEqual(refused[0]["refused"],
                         "the_asynchronous_consumer_fell_behind")

    def test_the_rendered_verdict_names_each_refusal(self):
        result = self.write([
            rate_record(100), rate_record(200, restarts_on_the_request_path=2)])
        doc = analyse_loadpath.render(result)
        self.assertIn("a_restart_occurred_on_the_request_path", doc)

    def test_the_exit_code_follows_the_state(self):
        self.write([rate_record(100), rate_record(200)])
        self.assertEqual(
            analyse_loadpath.main(["--sweep", self.dir, "--json"]), 0)
        shutil.rmtree(self.dir)
        os.makedirs(self.dir)
        self.assertEqual(
            analyse_loadpath.main(["--sweep", self.dir, "--json"]), 1)


if __name__ == "__main__":
    unittest.main(verbosity=1)
