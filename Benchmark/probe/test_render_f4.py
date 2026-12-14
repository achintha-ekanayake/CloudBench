#!/usr/bin/env python3
"""Tests for the figure F4 renderer.

WHY THIS FILE EXISTS. A figure is the most quotable form a measurement
takes: a reader who checks nothing else looks at it. `render-f4.py`
therefore has to inherit every refusal `analyse-probe.py` makes -- a
matrix the analyser would not let anyone pool must not become a picture
that looks exactly as authoritative as one it would -- and it has to put
every mark inside its own frame.

WHAT IT PINS. One case per refusal; the two layout faults that actually
happened while the renderer was being written (a footer running off a
fixed-height page, and labels drawn on top of the points they label); the
property that no run is silently dropped from the drawing; and that the
committed SVG is what the committed matrix renders to, which is what makes
a hand-edited or stale figure a test failure rather than a discovery
months later.

The layout checks approximate text metrics -- no font library is available
-- so they are deliberately generous. They would not catch a label one
pixel over the frame, and are not meant to: they catch a label 150 pixels
over it, which is the failure that occurred.

Run directly, or through `make check-probe` from Benchmark/.
"""
import importlib.util
import itertools
import json
import os
import subprocess
import sys
import tempfile
import unittest
import xml.etree.ElementTree as ET

HERE = os.path.dirname(os.path.abspath(__file__))


def _load(name, path):
    spec = importlib.util.spec_from_file_location(name, os.path.join(HERE, path))
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


rf = _load("rf", "render-f4.py")

#: The matrix the section 6 probe actually produced, and the figure
#: committed beside the paper outline.
REAL_MATRIX = os.path.join(HERE, "runs", "matrix-20261214T142353Z.json")
COMMITTED_SVG = os.path.join(HERE, "..", "..", "paper", "figures",
                             "F4-discrimination.svg")
COMMITTED_CAPTION = os.path.join(HERE, "..", "..", "paper", "figures",
                                 "F4-discrimination.md")


def a_run(arm, repeat, gap, declared, slo=0.0, shortfall=0.0):
    """One admitted run, with only the fields the renderer reads.

    A fixture narrower than the real artifact on purpose: a test that fed
    the renderer a whole real run could not tell a field it reads from a
    field it happens to ignore.
    """
    return {
        "run": f"2026-{arm}-r{repeat}",
        "arm": arm,
        "repeat": repeat,
        "is_measurement": True,
        "ready_to_warmed_gap_seconds": gap,
        "declared_slo_violation_seconds": slo,
        "served_rate_shortfall_seconds": shortfall,
        "figures": {
            "gap": {"declared_gap_seconds": declared},
            "slo": {
                "statistic": "per-pod windowed p95 against a declared p99: a LOWER bound",
                "threshold_ms": 150.0,
                "threshold_source": "catalog's declared latency_p99_ms",
            },
        },
        "provenance": {
            "offered_rate": 400.0,
            "service": "catalog",
            "image_digest": "sha256:" + "ab" * 16,
            "preset_sha256": "cd" * 16,
            "profile_sha256": "ef" * 16,
        },
        "hpa": {"min_replicas": 2, "max_replicas": 3,
                "target_cpu_utilization_percentage": 35},
        "window": {"seconds": 721.0, "starts_at_seconds": 150.0},
    }


def a_matrix(off=(6.61, 5.68, 6.60), jvm=(386.69, 376.62, 389.76),
             jvm_declared=(371.58, 372.00, 377.10), slo=(0.0, 0.0, 6.0)):
    runs = [a_run("off", i + 1, g, None) for i, g in enumerate(off)]
    runs += [a_run("jvm-like", i + 1, g, d, s)
             for i, (g, d, s) in enumerate(zip(jvm, jvm_declared, slo))]

    def stats(vals):
        return {"n": len(vals), "mean": sum(vals) / len(vals), "min": min(vals),
                "max": max(vals), "median": sorted(vals)[len(vals) // 2],
                "range": max(vals) - min(vals), "values": list(vals)}

    return {
        "runs": runs,
        "matrix": {
            "comparable": True,
            "comparability": [],
            "excluded": [],
            "arms": {
                "off": {
                    "ready_to_warmed_gap_seconds": stats(list(off)),
                    "declared_slo_violation_seconds": stats([0.0] * len(off)),
                    "served_rate_shortfall_seconds": stats([0.0] * len(off)),
                },
                "jvm-like": {
                    "ready_to_warmed_gap_seconds": stats(list(jvm)),
                    "declared_slo_violation_seconds": stats(list(slo)),
                    "served_rate_shortfall_seconds": stats([0.0] * len(jvm)),
                },
            },
        },
    }


def draw(doc):
    by_arm = rf.check(doc)
    return rf.render(doc, by_arm)


def marks_and_text(svg):
    """(markers, text boxes) in page coordinates, with text boxes estimated
    from the same glyph advance the renderer wraps with."""
    root = ET.fromstring(svg)
    marks, boxes = [], []
    for el in root.iter():
        tag = el.tag.split("}")[-1]
        if tag == "circle":
            marks.append((float(el.get("cx")), float(el.get("cy")), "circle"))
        elif tag == "rect" and el.get("x") is not None:
            marks.append((float(el.get("x")) + float(el.get("width")) / 2,
                          float(el.get("y")) + float(el.get("height")) / 2, "square"))
        elif tag == "polygon":
            pts = [p.split(",") for p in el.get("points").split()]
            marks.append((sum(float(p[0]) for p in pts) / len(pts),
                          sum(float(p[1]) for p in pts) / len(pts), "diamond"))
        elif tag == "text":
            s = el.text or ""
            size = float(el.get("font-size"))
            width = rf.text_width(s, size)
            anchor = el.get("text-anchor")
            x = float(el.get("x"))
            left = x - (width / 2 if anchor == "middle" else width if anchor == "end" else 0)
            y = float(el.get("y"))
            boxes.append((left, y - size * 0.78, left + width, y + size * 0.22, s))
    return marks, boxes


class ACleanMatrixRenders(unittest.TestCase):
    def setUp(self):
        self.svg = draw(a_matrix())

    def test_it_is_well_formed_xml(self):
        root = ET.fromstring(self.svg)
        self.assertTrue(root.tag.endswith("svg"))

    def test_it_references_nothing_outside_itself(self):
        # The same contract cmd/scaleout-report holds for its HTML: a
        # figure that needs a network to render is not evidence that
        # survives the submission.
        for forbidden in ("<script", "<image", "xlink:href", "http://", "https://"):
            if forbidden == "http://":
                # the SVG namespace is a URL and is not a fetch
                self.assertNotIn("http://", self.svg.replace(
                    "http://www.w3.org/2000/svg", ""))
                continue
            self.assertNotIn(forbidden, self.svg)

    def test_every_run_is_drawn_and_none_is_invented(self):
        marks, _ = marks_and_text(self.svg)
        circles = [m for m in marks if m[2] == "circle"]
        squares = [m for m in marks if m[2] == "square"]
        # 3 runs x 3 panels, plus one legend key each.
        self.assertEqual(len(circles), 10)
        self.assertEqual(len(squares), 10)

    def test_the_arms_are_drawn_in_the_pinned_order(self):
        # `off` is the reference and must read left of the declared-slow
        # arm. A dict order that swapped them would reverse the figure's
        # sense without changing a number in it.
        _, boxes = marks_and_text(self.svg)
        xs = {b[4]: b[0] for b in boxes if b[4] in ("off", "jvm-like")}
        self.assertLess(xs["off"], xs["jvm-like"])

    def test_the_two_null_panels_say_they_are_null(self):
        self.assertIn("does not separate the arms", self.svg)

    def test_the_slo_panel_says_it_is_a_lower_bound(self):
        self.assertIn("LOWER bound", self.svg)

    def test_it_says_the_hpa_is_an_instrument(self):
        # paper/OUTLINE.md section 6's framing guard. The figure travels
        # without the prose around it, so it carries the guard itself.
        self.assertIn("instrument", self.svg)
        self.assertIn("ranks autoscalers", self.svg)


class EveryMarkIsInsideTheFrame(unittest.TestCase):
    """The first render wrote a footer 1490px wide onto a 920px page, and a
    fixed page height that the wrapped text then overran."""

    def frame(self, svg):
        root = ET.fromstring(svg)
        return float(root.get("width")), float(root.get("height"))

    def test_the_committed_figure_fits(self):
        with open(REAL_MATRIX) as f:
            doc = json.load(f)
        self.assert_fits(draw(doc))

    def test_a_long_provenance_string_still_fits(self):
        doc = a_matrix()
        for run in doc["runs"]:
            run["provenance"]["service"] = "a-service-with-a-very-long-name" * 3
            run["figures"]["slo"]["threshold_source"] = "x" * 300
        self.assert_fits(draw(doc))

    def assert_fits(self, svg):
        w, h = self.frame(svg)
        marks, boxes = marks_and_text(svg)
        for x, y, kind in marks:
            self.assertTrue(0 <= x <= w, f"{kind} marker at x={x} is outside a {w}-wide page")
            self.assertTrue(0 <= y <= h, f"{kind} marker at y={y} is outside a {h}-tall page")
        for left, top, right, bottom, s in boxes:
            self.assertGreaterEqual(left, 0, f"text {s!r} starts left of the page")
            self.assertLessEqual(right, w, f"text {s!r} runs {right - w:.0f}px past the page edge")
            self.assertLessEqual(bottom, h, f"text {s!r} sits below the page")


class NothingIsDrawnOnTopOfAnythingElse(unittest.TestCase):
    """The mean and range labels were first placed above each arm's mean.
    At a 61x separation on a linear axis a cluster is a few pixels tall, so
    "above the mean" was on top of the points."""

    def test_no_label_covers_a_data_point(self):
        marks, boxes = marks_and_text(draw(a_matrix()))
        for x, y, kind in marks:
            for left, top, right, bottom, s in boxes:
                covered = left - 4 < x < right + 4 and top - 4 < y < bottom + 4
                self.assertFalse(covered, f"the {kind} marker at ({x:.0f},{y:.0f}) "
                                          f"is underneath the label {s!r}")

    def test_no_two_labels_overlap(self):
        _, boxes = marks_and_text(draw(a_matrix()))
        for a, b in itertools.combinations(boxes, 2):
            overlap_x = min(a[2], b[2]) - max(a[0], b[0])
            overlap_y = min(a[3], b[3]) - max(a[1], b[1])
            self.assertFalse(overlap_x > 3 and overlap_y > 3,
                             f"{a[4]!r} overlaps {b[4]!r}")


class TheRendererInheritsTheAnalysersRefusals(unittest.TestCase):
    def test_an_incomparable_matrix_is_refused(self):
        doc = a_matrix()
        doc["matrix"]["comparable"] = False
        doc["matrix"]["comparability"] = ["the offered rate differs between the arms"]
        with self.assertRaises(rf.Refusal) as cm:
            rf.check(doc)
        self.assertIn("offered rate differs", str(cm.exception))

    def test_an_excluded_run_is_refused(self):
        doc = a_matrix()
        doc["matrix"]["excluded"] = ["2026-off-r9"]
        with self.assertRaises(rf.Refusal):
            rf.check(doc)

    def test_a_cell_that_is_not_a_measurement_is_refused(self):
        doc = a_matrix()
        doc["runs"][1]["is_measurement"] = False
        with self.assertRaises(rf.Refusal) as cm:
            rf.check(doc)
        self.assertIn("not a measurement", str(cm.exception))

    def test_an_arm_below_three_repeats_is_refused(self):
        doc = a_matrix(off=(6.61, 5.68))
        with self.assertRaises(rf.Refusal) as cm:
            rf.check(doc)
        self.assertIn("2 repetition", str(cm.exception))

    def test_exactly_three_repeats_is_accepted(self):
        # The boundary on the admitted side: section 6 states ">= 3".
        rf.check(a_matrix())

    def test_a_third_arm_is_refused(self):
        doc = a_matrix()
        doc["runs"].append(a_run("node-like", 1, 215.6, 200.0))
        with self.assertRaises(rf.Refusal) as cm:
            rf.check(doc)
        self.assertIn("node-like", str(cm.exception))

    def test_a_single_run_report_is_refused(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = os.path.join(tmp, "report.json")
            with open(path, "w") as f:
                json.dump({"is_measurement": True, "arm": "off"}, f)
            with self.assertRaises(rf.Refusal) as cm:
                rf.load_matrix(path)
            self.assertIn("not an analyse-probe matrix artifact", str(cm.exception))


class TheMeasurementIsNotOverwritten(unittest.TestCase):
    def test_writing_the_figure_over_its_own_matrix_is_refused(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = os.path.join(tmp, "matrix.json")
            with open(path, "w") as f:
                json.dump(a_matrix(), f)
            rc = rf.main(["--matrix", path, "--out", path])
            self.assertEqual(rc, 2)
            with open(path) as f:
                self.assertIn("matrix", json.load(f))

    def test_writing_the_caption_over_its_own_matrix_is_refused(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = os.path.join(tmp, "matrix.json")
            out = os.path.join(tmp, "F4.svg")
            with open(path, "w") as f:
                json.dump(a_matrix(), f)
            self.assertEqual(rf.main(["--matrix", path, "--out", out,
                                      "--caption", path]), 2)
            self.assertFalse(os.path.exists(out))


class ADeclaredDialIsOnlyDrawnWhereOneIsDeclared(unittest.TestCase):
    def test_the_off_arm_gets_no_dial(self):
        # `off` declares no warm-up at all. An open marker at zero would
        # read as a measured zero, which is a different claim.
        marks, _ = marks_and_text(draw(a_matrix()))
        diamonds = [m for m in marks if m[2] == "diamond"]
        # one on the jvm-like cluster, one in the legend
        self.assertEqual(len(diamonds), 2)

    def test_a_matrix_with_no_declared_figures_at_all_still_renders(self):
        doc = a_matrix(jvm_declared=(None, None, None))
        svg = draw(doc)
        self.assertNotIn("declared dial", svg)
        marks, _ = marks_and_text(svg)
        self.assertEqual([m for m in marks if m[2] == "diamond"], [])


class TheCaptionCarriesEveryRun(unittest.TestCase):
    def test_one_table_row_per_run(self):
        doc = a_matrix()
        text = rf.caption(doc, rf.check(doc))
        for run in doc["runs"]:
            self.assertIn(run["run"], text)

    def test_it_names_the_single_run_carrying_the_slo_mean(self):
        doc = a_matrix()
        text = rf.caption(doc, rf.check(doc))
        self.assertIn("rests on a single run", text)

    def test_it_repeats_the_framing_guard(self):
        doc = a_matrix()
        text = rf.caption(doc, rf.check(doc))
        self.assertIn("instrument", text)


class TheCommittedFigureIsWhatTheCommittedMatrixRendersTo(unittest.TestCase):
    """The figure is a derived artifact. If it stops being a pure function
    of the matrix -- someone edits the SVG, or re-runs the probe and
    forgets to re-render -- that is a defect, and this is where it
    surfaces."""

    def test_the_svg_is_up_to_date(self):
        if not os.path.exists(COMMITTED_SVG):
            self.skipTest("no committed figure yet")
        with open(REAL_MATRIX) as f:
            doc = json.load(f)
        doc["_source"] = REAL_MATRIX
        with open(COMMITTED_SVG) as f:
            committed = f.read()
        self.assertEqual(committed, rf.render(doc, rf.check(doc)),
                         "paper/figures/F4-discrimination.svg is not what "
                         "render-f4.py produces from the committed matrix: "
                         "re-render it rather than editing it")

    def test_the_caption_is_up_to_date(self):
        if not os.path.exists(COMMITTED_CAPTION):
            self.skipTest("no committed caption yet")
        with open(REAL_MATRIX) as f:
            doc = json.load(f)
        doc["_source"] = REAL_MATRIX
        with open(COMMITTED_CAPTION) as f:
            committed = f.read()
        self.assertEqual(committed, rf.caption(doc, rf.check(doc)))


class TheToolRunsAsACommand(unittest.TestCase):
    def test_a_real_render_exits_zero_and_writes_both_files(self):
        with tempfile.TemporaryDirectory() as tmp:
            svg = os.path.join(tmp, "F4.svg")
            md = os.path.join(tmp, "F4.md")
            proc = subprocess.run(
                [sys.executable, os.path.join(HERE, "render-f4.py"),
                 "--matrix", REAL_MATRIX, "--out", svg, "--caption", md],
                capture_output=True, text=True)
            self.assertEqual(proc.returncode, 0, proc.stderr)
            self.assertTrue(os.path.getsize(svg) > 2000)
            self.assertTrue(os.path.getsize(md) > 500)

    def test_a_missing_required_flag_is_a_usage_error(self):
        proc = subprocess.run(
            [sys.executable, os.path.join(HERE, "render-f4.py"),
             "--matrix", REAL_MATRIX],
            capture_output=True, text=True)
        self.assertEqual(proc.returncode, 2)
        self.assertIn("usage:", proc.stderr)

    def test_an_unknown_flag_is_refused_rather_than_ignored(self):
        proc = subprocess.run(
            [sys.executable, os.path.join(HERE, "render-f4.py"),
             "--matrix", REAL_MATRIX, "--out", "/dev/null", "--dpi", "300"],
            capture_output=True, text=True)
        self.assertEqual(proc.returncode, 2)
        self.assertIn("unknown option", proc.stderr)


class AZeroReferenceArmIsAResultNotACrash(unittest.TestCase):
    """An `off` arm measuring 0.00 s in every repeat is what a service with
    no warm-up at all would produce. The first draft divided by it."""

    def setUp(self):
        self.doc = a_matrix(off=(0.0, 0.0, 0.0))

    def test_the_figure_still_renders(self):
        svg = draw(self.doc)
        self.assertIn("off measured 0.00 s in every repeat", svg)

    def test_no_ratio_is_claimed(self):
        svg = draw(self.doc)
        self.assertNotIn("0x,", svg)

    def test_the_caption_states_the_separation_without_a_factor(self):
        text = rf.caption(self.doc, rf.check(self.doc))
        self.assertNotIn("a factor of 0", text)
        self.assertIn("every repeat", text)

    def test_overlapping_ranges_are_not_described_as_disjoint(self):
        # The honesty case the figure must not get wrong: if a re-run ever
        # produced arms that touch, the figure has to say so.
        doc = a_matrix(off=(6.0, 7.0, 380.0), jvm=(300.0, 370.0, 389.0))
        self.assertIn("ranges overlap", draw(doc))


class TheAxisDoesNotPutAPointOnTheFrame(unittest.TestCase):
    def test_the_top_of_the_axis_is_above_the_largest_datum(self):
        for value in (0.1, 1.0, 6.0, 389.76, 1000.0):
            self.assertGreater(rf.nice_ceiling(value), value,
                               f"a datum of {value} would sit on the frame, where "
                               "a reader cannot tell it from a clipped value")

    def test_an_all_zero_figure_still_gets_an_axis(self):
        # Panel C's real case: every run is 0.00 s, and a zero-height axis
        # would divide by zero.
        self.assertGreater(rf.nice_ceiling(0.0), 0)


if __name__ == "__main__":
    unittest.main(verbosity=2)
