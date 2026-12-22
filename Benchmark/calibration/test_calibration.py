#!/usr/bin/env python3
"""Golden tests for the calibration analysis tools (Story 8.7).

Why this file exists. `check-run.py` decides which runs are measurements,
`runs/citable.txt` lists the runs that passed it, and `derive-preset.py`
turns those runs into the ramp tables three shipped Helm presets carry. So
these scripts decide what ships -- and until this file they sat outside
`make verify` entirely, with no test of any kind. Two of the story's own
acceptance claims ("rule 5 rejects Finding 10's run automatically", "the
served-load floor was set from the data") were true but pinned by nothing,
and a late review found a crash on 16 of the 48 retained runs plus two
tools disagreeing by 535s about the same run.

Run directly, or through `make check-calibration` from Benchmark/.
Fixtures are the committed artifacts under runs/ -- the whole suite is
about a second, because the measurements are already on disk.
"""
import importlib.util
import os
import re
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))


def _load(name, path):
    spec = importlib.util.spec_from_file_location(name, os.path.join(HERE, path))
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


cr = _load("cr", "check-run.py")
dp = _load("dp", "derive-preset.py")


def run_dir(run_id):
    return os.path.join(HERE, "runs", run_id)


def names(rows, level):
    return {name for lvl, name, _ in rows if lvl == level}


class CitableRunsAreAccepted(unittest.TestCase):
    """Every run the ledger lists must pass every rule, or a shipped
    preset cites a run its own gate rejects."""

    def test_every_citable_run_has_no_failures(self):
        listed = []
        with open(os.path.join(HERE, "runs", "citable.txt")) as f:
            for line in f:
                if line.startswith("#") or not line.strip():
                    continue
                parts = line.split()
                self.assertEqual(len(parts), 2, f"malformed ledger line: {line!r}")
                listed.append(parts)
        self.assertEqual(len(listed), 16, "the ledger's size changed; update this test deliberately")
        for runtime, run_id in listed:
            with self.subTest(run=run_id):
                self.assertTrue(os.path.isdir(run_dir(run_id)), "listed run is missing")
                rows = cr.check(run_dir(run_id))
                self.assertEqual(names(rows, "FAIL"), set(), f"{run_id} ({runtime}) must pass every rule")


class EachRuleIsPinnedByTheRunThatForcedIt(unittest.TestCase):
    """Each rule is pinned by the run that forced it into existence."""

    def test_post_latch_hold_rejects_the_false_latch(self):
        # Finding 10: every earlier rule passed this run; the pod was back
        # at 0.18 of the reference long after latching warm for life.
        rows = cr.check(run_dir("20261028T015124Z-java-scale-r1"))
        self.assertIn("post-latch hold", names(rows, "FAIL"))

    def test_served_load_rejects_the_collapsed_service(self):
        # Finding 24b: three dials at capacity 0.11; the newcomer served 85
        # requests in 25 minutes while `achieved_rate` read 199.96/200,
        # because that figure is the generator's open-loop SEND rate.
        rows = cr.check(run_dir("20261028T205446Z-go-scale-r1"))
        self.assertIn("served load", names(rows, "FAIL"))

    def test_a_never_latched_run_fails_without_crashing(self):
        # This used to raise UnboundLocalError and abort the whole argv
        # list, on the one class of run the ledger excludes for never
        # latching -- 16 of the 48 retained runs hit it.
        rows = cr.check(run_dir("20261028T053626Z-node-scale-r1"))
        self.assertIn("warmed", names(rows, "FAIL"))

    def test_no_retained_run_crashes_the_checker(self):
        root = os.path.join(HERE, "runs")
        checked = 0
        for entry in sorted(os.listdir(root)):
            d = os.path.join(root, entry)
            if not os.path.isdir(d):
                continue
            with self.subTest(run=entry):
                rows = cr.check(d)  # must return rows, never raise
                self.assertTrue(rows)
                checked += 1
        self.assertGreater(checked, 40)


class ToolsAgreeOnTheNewcomer(unittest.TestCase):
    """check-run.py and derive-preset.py must attribute a run to the same
    pod. They once differed by 535s on the run below."""

    def test_gap_matches_between_the_two_tools(self):
        for run_id in ("20261027T191806Z-go-scale-r1", "20261028T224206Z-go-scale-r1"):
            with self.subTest(run=run_id):
                gap, _ = dp.one(run_dir(run_id))
                rows = cr.check(run_dir(run_id))
                stated = [d for lvl, name, d in rows if name == "gap"]
                self.assertTrue(stated, "check-run.py reported no gap")
                self.assertIn(f"{gap:.2f}s", stated[0])

    def test_a_pre_window_pod_is_not_a_newcomer(self):
        # Its "gap" would be its age: 540.39s on this run.
        gap, _ = dp.one(run_dir("20261027T191806Z-go-scale-r1"))
        self.assertLess(gap, 60.0)


class ShippedPresetsMatchTheirDerivation(unittest.TestCase):
    """The preset files are this script's output, copied by hand. Either
    side can drift, and nothing else would notice."""

    PRESETS = os.path.join(HERE, "..", "deploy", "helm", "cloudbench-benchmark", "presets")
    FOR = {"go": "go-like", "node": "node-like", "java": "jvm-like"}

    def test_ramp_tables_are_identical(self):
        try:
            import yaml
        except ImportError:
            self.skipTest("pyyaml not installed")
        ov = _load("ov", "overlay.py")
        for runtime, preset in self.FOR.items():
            with self.subTest(runtime=runtime):
                gaps, pooled = dp.pool(dp.citable(runtime))
                import statistics
                derived = dp.ramp(pooled, statistics.mean(gaps))
                path = os.path.join(self.PRESETS, preset + ".yaml")
                with open(path) as f:
                    raw = f.read()
                doc = yaml.safe_load(raw)
                shipped = [(ov.seconds(p["at"]), float(p["capacity"]))
                           for p in doc["catalog"]["warmup"]["cpu"]["rampByTime"]]
                self.assertEqual([(float(t), float(c)) for t, c in derived], shipped,
                                 f"{preset}.yaml's catalog ramp no longer matches derive-preset.py")
                # Narrowed 2026-10-30: a preset dials catalog alone, because
                # three dials on one request path is the configuration
                # jvm-like was measured killing. The two aliases stay in the
                # file as comments, so re-widening is deliberate -- and this
                # asserts both halves, since a re-widening that passed the
                # ramp check above is exactly the silent change to catch.
                for svc in ("frontend", "checkout"):
                    self.assertNotIn(svc, doc,
                                     f"{preset}.yaml dials {svc}; only catalog is a validated configuration")
                    self.assertIn(f"# {svc}: *curve", raw,
                                  f"{preset}.yaml lost its commented {svc} alias")

    def test_citable_refuses_a_run_absent_from_the_ledger(self):
        self.assertNotIn("20261028T053626Z-node-scale-r1",
                         [os.path.basename(r) for r in dp.citable("node")])


class ToleranceRuleHasThreeTerms(unittest.TestCase):
    """The third term is the amendment the whole Node story turns on."""

    def test_observed_range_term_binds_for_node(self):
        self.assertAlmostEqual(dp.tolerance(215.64, 105.0, [136.25, 256.73]), 60.24, places=6)

    def test_window_floor_binds_for_a_fast_runtime(self):
        self.assertAlmostEqual(dp.tolerance(26.2, 60.0, [20.38, 36.7]), 30.0, places=6)


class DialOnModeVerifiesItsPremise(unittest.TestCase):
    """`--mode dial-on` stamps `circular: false`; it must not accept a
    dial-off run, which it used to do at exit 0."""

    def test_a_dial_off_run_has_no_dial_started_event(self):
        import glob as g
        import json
        ev = g.glob(os.path.join(run_dir("20261028T052333Z-go-scale-r1"), "scaleout-events-*.jsonl"))[0]
        with open(ev) as fh:
            started = [l for l in fh if l.strip() and json.loads(l).get("event") == "dial-started"]
        self.assertEqual(started, [], "fixture assumption: this citable run was recorded dial-off")

    def test_a_dial_on_run_does(self):
        import glob as g
        import json
        ev = g.glob(os.path.join(run_dir("20261028T220226Z-go-scale-r1"), "scaleout-events-*.jsonl"))[0]
        with open(ev) as fh:
            started = [l for l in fh if l.strip() and json.loads(l).get("event") == "dial-started"]
        self.assertTrue(started)


class TheServedLoadFloorIsPinned(unittest.TestCase):
    """Epic-8 retrospective F-20, measured not inferred: this file passed
    all 13 tests with rule 6's floor set to 0.05 and again at 0.9. The two
    tests that touch rule 6 sit at 0.001 (the collapsed run) and
    1.053-1.116 (the citable sweep), so the entire interval between was
    unconstrained -- in the copy that decides which runs are citable and
    therefore which Helm presets ship.

    One assertion on the value, and one behavioural case either side of it.
    """

    @staticmethod
    def _run_at_share(tmp, share, offered=200.0):
        """A minimal run directory whose rule-6 share is exactly `share`.

        Rule 6 reads each pod's whole-run average rate -- first-to-last
        `request_count` delta over first-to-last elapsed time -- so two
        rows a known distance apart set the quantity exactly. Only rule 6
        is asserted on; the other rules are free to fail on a run this
        skeletal, which is why this reads the named row rather than the
        FAIL set.
        """
        import json
        run = os.path.join(tmp, "share-%s" % share)
        os.makedirs(run)
        span = 100.0
        stamp = "catalog-20261030T120000Z"
        # `round_index` is carried here on purpose: these rows are the one
        # place the gate hands check-run.py a STAMPED row, so the tool's
        # tolerance of the field is verified rather than assumed (it reads
        # by key, so an unknown key is ignored).
        rows = [
            {"pod": "catalog-1", "ts": "t0", "seconds_since_start": 0.0,
             "round_index": 1, "request_count": 0.0, "cpu_seconds": 0.0},
            {"pod": "catalog-1", "ts": "t1", "seconds_since_start": span,
             "round_index": 2, "request_count": share * offered * span,
             "cpu_seconds": 10.0},
        ]
        with open(os.path.join(run, "scaleout-samples-%s.jsonl" % stamp), "w") as f:
            for r in rows:
                f.write(json.dumps(r) + "\n")
        with open(os.path.join(run, "scaleout-events-%s.jsonl" % stamp), "w") as f:
            f.write(json.dumps({"event": "ready", "pod": "catalog-1",
                                "seconds_since_start": 0.0}) + "\n")
        with open(os.path.join(run, "run.json"), "w") as f:
            json.dump({"offered_rate": offered, "achieved_rate": offered}, f)
        return run

    def _served_load_level(self, share):
        import tempfile
        with tempfile.TemporaryDirectory() as tmp:
            rows = cr.check(self._run_at_share(tmp, share))
        found = [(lvl, msg) for lvl, name, msg in rows if name == "served load"]
        self.assertEqual(len(found), 1, "rule 6 must report exactly one row")
        return found[0][0]

    def test_the_floor_is_the_calibrated_value(self):
        self.assertEqual(cr.SERVED_LOAD_FLOOR, 0.5,
                         "the floor was calibrated on the sum of per-pod whole-run average "
                         "rates across sixteen citable runs; moving it re-decides which runs "
                         "are citable and therefore which presets ship")

    def test_just_below_the_floor_fails(self):
        self.assertEqual(self._served_load_level(0.49), "FAIL")

    def test_just_above_the_floor_passes(self):
        self.assertEqual(self._served_load_level(0.51), "PASS")


class HistogramBucketsAgreeAcrossEveryRuntime(unittest.TestCase):
    """The four runtimes must declare ONE set of bucket boundaries, and
    conformance.sh's contract check must pin that same set.

    Why this exists: Story 10.1 changed `internal/metricsmw`'s boundaries and
    left the three ported runtimes on the old eleven defaults. Nothing caught
    it. `conformance.sh` DOES assert the contract, but it is a manual script
    run against a live image and is not in `make verify`, and the Go catalog is
    the oracle the ports are checked against -- so the oracle silently stopped
    satisfying the contract it defines. CAP-8 compares the four runtimes at one
    offered rate; a p95 computed from different boundaries is not a comparison.

    This is a STATIC check against the four source files, so it runs in the
    gate with no cluster and no images.
    """

    #: (label, path relative to the repo's Benchmark/, regex capturing the list body)
    SOURCES = (
        ("go/internal/metricsmw",
         "internal/metricsmw/metricsmw.go",
         r"bucketBoundaries\s*=\s*\[\]float64\{(.*?)\}"),
        ("java/catalog-java",
         "calibration/catalog-java/src/main/java/cloudbench/calibration/catalog/Contract.java",
         r"double\[\]\s+BUCKETS\s*=\s*\{(.*?)\}"),
        ("node/catalog-node",
         "calibration/catalog-node/index.js",
         r"BUCKETS\s*=\s*\[(.*?)\]"),
        ("python/catalog-python",
         "calibration/catalog-python/app.py",
         r"BUCKETS\s*=\s*\((.*?)\)"),
    )

    @staticmethod
    def _numbers(body):
        """Every numeric literal in a list body, comments stripped, as floats."""
        # Strip // and # line comments so a commented-out boundary cannot count.
        lines = []
        for line in body.split("\n"):
            line = re.split(r"//|#", line, maxsplit=1)[0]
            lines.append(line)
        text = " ".join(lines)
        return [float(tok) for tok in re.findall(r"[0-9]*\.?[0-9]+(?:[eE][-+]?[0-9]+)?", text)]

    def _declared(self):
        benchmark = os.path.dirname(HERE)
        found = {}
        for label, rel, pattern in self.SOURCES:
            path = os.path.join(benchmark, rel)
            self.assertTrue(
                os.path.exists(path),
                "%s does not exist at %s -- this guard names the file that "
                "declares each runtime's boundaries, so a move has to update "
                "the guard rather than silently drop a runtime from it"
                % (label, path))
            with open(path, encoding="utf-8") as handle:
                source = handle.read()
            match = re.search(pattern, source, re.DOTALL)
            self.assertIsNotNone(
                match,
                "%s: no bucket list matched %r in %s. The declaration moved or "
                "was renamed; fix this guard rather than deleting the case, or "
                "the runtime stops being compared at all."
                % (label, pattern, rel))
            numbers = self._numbers(match.group(1))
            self.assertTrue(numbers, "%s: matched an EMPTY bucket list" % label)
            found[label] = numbers
        return found

    def test_all_four_runtimes_declare_the_same_boundaries(self):
        found = self._declared()
        oracle_label = "go/internal/metricsmw"
        oracle = found[oracle_label]
        for label, numbers in sorted(found.items()):
            if label == oracle_label:
                continue
            self.assertEqual(
                numbers, oracle,
                "%s declares %d boundaries and %s declares %d; they must be "
                "identical because CAP-8 compares the runtimes at one offered "
                "rate and a p95 read from different boundaries is not a "
                "comparison. %s is the oracle the ports are graded against "
                "(calibration/README.md), so a change there has to land in all "
                "four files and in conformance.sh's EXPECTED_BUCKETS together."
                % (label, len(numbers), oracle_label, len(oracle), oracle_label))

    def test_conformance_sh_pins_the_boundaries_the_code_declares(self):
        """The shipped contract check must agree with the code, normalised the
        way conformance.sh itself normalises (awk %g, sort -u, space-joined)."""
        oracle = self._declared()["go/internal/metricsmw"]
        rendered = sorted(set(["+Inf"] + ["%g" % value for value in oracle]))
        expected = " ".join(rendered)

        path = os.path.join(HERE, "conformance.sh")
        with open(path, encoding="utf-8") as handle:
            script = handle.read()
        match = re.search(r'EXPECTED_BUCKETS="([^"]*)"', script)
        self.assertIsNotNone(match, "conformance.sh declares no EXPECTED_BUCKETS")
        self.assertEqual(
            match.group(1), expected,
            "conformance.sh's EXPECTED_BUCKETS does not match what the code "
            "declares. That script is the contract check every ported image is "
            "graded by, and the Go catalog is the oracle -- so a stale value "
            "here means either the oracle fails its own contract or a port "
            "passes while disagreeing with it. Both happened after Story 10.1.")


if __name__ == "__main__":
    unittest.main(verbosity=2)
