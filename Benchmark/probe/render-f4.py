#!/usr/bin/env python3
"""Render paper 1's figure F4 from the section 6 probe matrix.

WHY THIS FILE EXISTS. The matrix JSON `analyse-probe.py` writes is the only
thing allowed to say what F4 may claim, and until now F4 existed only as
numbers in that file and in prose in `paper/OUTLINE.md`. A figure drawn by
hand from those numbers would be a second, unchecked copy of them. This
tool draws the figure from the artifact itself, so the figure cannot drift
from the measurement, and re-renders in one command when the measurement is
repeated.

WHAT IT DRAWS. Three panels, because the measurement produced one result
and two null results and the outline's own status line requires that "the
other two figures must be reported as not separating the arms":

  A. Ready-to-warmed gap -- the result. Per-run points, both arms, with the
     declared warm-up dial marked where the preset declares one. This is
     the figure.
  B. Declared-SLO violation time -- does not separate. One run of six
     carries the whole `jvm-like` mean.
  C. Served-rate shortfall -- does not separate. Zero in all six runs.

Each arm has n=3, so every run is drawn as its own point and the arm is
summarised by a mean bar and a min-max range line. No error bar is drawn:
three points do not support a standard error, and drawing one would claim a
distribution the run count cannot carry.

WHAT IT REFUSES. The renderer inherits the analyser's refusals rather than
re-deciding them. It will not draw a figure from runs the analyser would
not let anyone pool: a matrix that is not `comparable`, a matrix with any
excluded run, any cell that is not a measurement, or an arm with fewer than
the outline's >=3 repetitions. A figure is the most quotable form the
evidence takes, so it is the last place to be lenient.

Output is a standalone SVG: no font file, no script, no external
reference, in the spirit of cmd/scaleout-report's self-contained HTML. For
a pdflatex submission convert it once at the end
(`rsvg-convert -f pdf -o F4.pdf F4.svg`, or inkscape); neither converter is
installed in the development environment this was written in, so the PDF
path is unverified here.

Run directly, or through `make check-probe` from Benchmark/ for its tests.
"""
import json
import os
import sys

# The two arms section 6 compares, in the order they are drawn. Pinned
# rather than taken from the file's key order: the point of the figure is
# `off` as the reference and `jvm-like` as the declared-slow arm, and a
# dict iteration order that put them the other way round would silently
# reverse the reading without changing a number.
ARMS = ("off", "jvm-like")

#: paper/OUTLINE.md section 6: ">=3 repetitions". Below this the figure is
#: not drawn at all rather than drawn with a thinner arm.
MIN_REPEATS = 3

ARM_STYLE = {
    # Distinct in hue AND in luminance, so the two arms stay apart in a
    # greyscale print, and distinct in marker shape so they stay apart for
    # a colour-blind reader. Either channel alone would be a single point
    # of failure for a figure that exists to show a separation.
    "off":      {"fill": "#1f4e79", "marker": "circle", "label": "warm-up off"},
    "jvm-like": {"fill": "#c2601c", "marker": "square", "label": "warm-up jvm-like"},
}

W = 920
PLOT_TOP, PLOT_BOTTOM = 100, 338


class Refusal(Exception):
    """A reason the figure must not be drawn. Carries its own message."""


def load_matrix(path):
    with open(path) as f:
        doc = json.load(f)
    if not isinstance(doc, dict) or "matrix" not in doc or "runs" not in doc:
        raise Refusal(
            f"{path} is not an analyse-probe matrix artifact: it has no "
            "'matrix' and 'runs' pair. Pass the file analyse-probe.py "
            "--out wrote, not a single run's report.json"
        )
    return doc


def check(doc):
    """Apply the analyser's own admissions. Raises Refusal, or returns the
    per-arm run lists.

    Deliberately collects nothing: the first reason to refuse is reported
    and the figure is not drawn. A figure half-refused does not exist, so
    there is no value in enumerating every fault before stopping.
    """
    m = doc["matrix"]
    if m.get("comparable") is not True:
        notes = "; ".join(m.get("comparability") or []) or "no reason recorded"
        raise Refusal(
            "the analyser did not find the arms comparable, so no difference "
            f"between them is attributable to the preset: {notes}"
        )
    if m.get("excluded"):
        raise Refusal(
            "the matrix excludes "
            f"{len(m['excluded'])} run(s) ({', '.join(str(e) for e in m['excluded'])}): "
            "re-run the analyser over the runs you mean to draw, so the "
            "figure and the matrix describe the same set"
        )

    by_arm = {arm: [] for arm in ARMS}
    for run in doc["runs"]:
        if run.get("is_measurement") is not True:
            raise Refusal(
                f"run {run.get('run')!r} is not a measurement, so it cannot "
                "appear in a figure"
            )
        arm = run.get("arm")
        if arm not in by_arm:
            raise Refusal(
                f"run {run.get('run')!r} is in arm {arm!r}, which is not one "
                f"of the two section 6 compares ({', '.join(ARMS)})"
            )
        by_arm[arm].append(run)

    for arm in ARMS:
        n = len(by_arm[arm])
        if n < MIN_REPEATS:
            raise Refusal(
                f"arm {arm!r} has {n} repetition(s); section 6 states >= "
                f"{MIN_REPEATS}. The figure is not drawn rather than drawn thin"
            )
        # Drawn in the order they were run, so a reader comparing the
        # figure to the run directory listing sees the same sequence.
        by_arm[arm].sort(key=lambda r: r.get("repeat", 0))
    return by_arm


# --- the drawing primitives -------------------------------------------
# Hand-rolled rather than templated: the whole figure is ~15 shapes and a
# template engine would be a dependency this module does not otherwise
# need.

def esc(text):
    return (str(text).replace("&", "&amp;").replace("<", "&lt;")
            .replace(">", "&gt;").replace('"', "&quot;"))


def text(x, y, s, size=12, anchor="start", fill="#1a1a1a", weight="normal",
         style="normal"):
    return (f'<text x="{x:.1f}" y="{y:.1f}" font-size="{size}" '
            f'text-anchor="{anchor}" fill="{fill}" font-weight="{weight}" '
            f'font-style="{style}">{esc(s)}</text>')


#: Average glyph advance as a fraction of the font size, for
#: Helvetica/Arial at the sizes used here. Approximate by necessity -- no
#: font metrics are available without a font library, and the alternative
#: to approximating is a figure whose footer runs off the page, which is
#: what the first render of this file did. Erring low would be the wrong
#: direction, so this is set at the generous end and the wrap tested
#: against the frame.
GLYPH_ADVANCE = 0.52


def text_width(s, size):
    return len(s) * size * GLYPH_ADVANCE


def wrap(s, size, max_px):
    """Greedy word wrap to a pixel budget. Returns a list of lines.

    A single token too long for any line is broken across lines rather
    than allowed to overrun: these strings come from the artifact, so one
    of them can be a 300-character threshold_source, and the frame is the
    constraint that must hold.
    """
    words, lines, cur = [], [], ""
    for w in s.split():
        while text_width(w, size) > max_px:
            fits = max(1, int(max_px / (size * GLYPH_ADVANCE)))
            words.append(w[:fits])
            w = w[fits:]
        words.append(w)
    for w in words:
        trial = f"{cur} {w}".strip()
        if cur and text_width(trial, size) > max_px:
            lines.append(cur)
            cur = w
        else:
            cur = trial
    if cur:
        lines.append(cur)
    return lines or [""]


def text_block(x, y, s, size, max_px, fill="#1a1a1a", leading=1.25,
               weight="normal"):
    """A wrapped paragraph. Returns (elements, y after the last line)."""
    out, cy = [], y
    for ln in wrap(s, size, max_px):
        out.append(text(x, cy, ln, size, "start", fill, weight))
        cy += size * leading
    return out, cy


def line(x1, y1, x2, y2, stroke="#1a1a1a", width=1, dash=None):
    d = f' stroke-dasharray="{dash}"' if dash else ""
    return (f'<line x1="{x1:.1f}" y1="{y1:.1f}" x2="{x2:.1f}" y2="{y2:.1f}" '
            f'stroke="{stroke}" stroke-width="{width}"{d}/>')


def marker(x, y, shape, fill, size=5, filled=True):
    """One run's point. Open markers mean a declared figure, filled a
    measured one -- the figure's one piece of visual grammar, and the thing
    panel A turns on."""
    attrs = (f'fill="{fill}"' if filled
             else f'fill="#ffffff" stroke="{fill}" stroke-width="1.6"')
    if shape == "circle":
        return f'<circle cx="{x:.1f}" cy="{y:.1f}" r="{size}" {attrs}/>'
    if shape == "square":
        s = size * 0.92
        return (f'<rect x="{x - s:.1f}" y="{y - s:.1f}" width="{2 * s:.1f}" '
                f'height="{2 * s:.1f}" {attrs}/>')
    if shape == "diamond":
        pts = f"{x:.1f},{y - size:.1f} {x + size:.1f},{y:.1f} {x:.1f},{y + size:.1f} {x - size:.1f},{y:.1f}"
        return f'<polygon points="{pts}" {attrs}/>'
    raise ValueError(f"unknown marker shape {shape!r}")


def nice_ceiling(value):
    """Round a maximum up to a readable axis top.

    A tight axis top that happens to equal the largest datum puts that
    point on the frame, where a reader cannot tell a value from a clipped
    value.
    """
    if value <= 0:
        return 1.0
    for step in (0.5, 1, 2, 5, 10, 20, 25, 50, 100, 200, 250, 500, 1000):
        if value <= step * 4:
            return step * (int(value / step) + 1)
    return float(value) * 1.1


class Panel:
    """One axis pair. Holds the geometry so the value->pixel mapping lives
    in exactly one place; two copies of it is how a figure comes to
    disagree with its own axis."""

    def __init__(self, x0, width, top_value, title, unit="s", y_top=PLOT_TOP):
        self.x0 = x0
        self.width = width
        self.top = float(top_value)
        self.title = title
        self.unit = unit
        # The top of the plot area is passed in, not taken from the
        # constant: the heading above it wraps to a number of lines that
        # depends on the artifact, and a fixed top is how the first render
        # printed the panel titles over the subtitle's third line.
        self.y_top = y_top

    def y(self, value):
        frac = value / self.top if self.top else 0.0
        return PLOT_BOTTOM - frac * (PLOT_BOTTOM - self.y_top)

    def x(self, index, n_arms=2):
        # Arms sit at 1/3 and 2/3 of the panel, not at its edges, so the
        # outermost points keep clear of the neighbouring panel.
        return self.x0 + self.width * (index + 1) / (n_arms + 1)

    def frame(self, ticks):
        out = [line(self.x0, self.y_top, self.x0, PLOT_BOTTOM, "#444", 1.2),
               line(self.x0, PLOT_BOTTOM, self.x0 + self.width, PLOT_BOTTOM, "#444", 1.2)]
        for t in ticks:
            y = self.y(t)
            out.append(line(self.x0 - 4, y, self.x0, y, "#444", 1))
            if t:
                out.append(line(self.x0, y, self.x0 + self.width, y, "#e8e8e8", 1))
            label = f"{t:g}"
            out.append(text(self.x0 - 8, y + 4, label, 11, "end", "#444"))
        out.append(text(self.x0 - 8, self.y_top - 14, self.title, 12, "start",
                        "#1a1a1a", "bold"))
        return out


def axis_ticks(top, n=4):
    step = top / n
    return [round(step * i, 6) for i in range(n + 1)]


def draw_series(panel, by_arm, key, spread=9):
    """Every run as a point, plus a mean bar and a min-max line per arm."""
    out = []
    for i, arm in enumerate(ARMS):
        style = ARM_STYLE[arm]
        values = [float(r[key]) for r in by_arm[arm]]
        cx = panel.x(i)
        lo, hi = min(values), max(values)
        if hi > lo:
            out.append(line(cx, panel.y(lo), cx, panel.y(hi), style["fill"], 1))
        mean = sum(values) / len(values)
        out.append(line(cx - 16, panel.y(mean), cx + 16, panel.y(mean),
                        style["fill"], 2.4))
        # Fanned horizontally only. A vertical jitter would move a point
        # off its own value, which in a figure about a measured quantity is
        # not a presentation choice but a false datum.
        offsets = [(j - (len(values) - 1) / 2) * spread for j in range(len(values))]
        for v, dx in zip(values, offsets):
            out.append(marker(cx + dx, panel.y(v), style["marker"], style["fill"]))
    return out


def arm_labels(panel):
    out = []
    for i, arm in enumerate(ARMS):
        out.append(text(panel.x(i), PLOT_BOTTOM + 18, arm, 11.5, "middle", "#1a1a1a"))
    return out


def fmt(v, places=2):
    return f"{v:.{places}f}"


def separation(gap):
    """How the two arms' gaps differ, as a factor where one exists.

    A ratio needs a non-zero reference arm, and an `off` arm measuring a
    0.00 s gap in every repeat is a legitimate result, not a broken one --
    it is what a service with no warm-up at all would produce. Reporting it
    as "0x" would be a false statement about a true measurement, and
    dividing by it would crash on one. Either way the disjointness of the
    ranges is the claim that does not depend on a ratio, so that is what is
    always said.
    """
    disjoint = (gap["off"]["max"] < gap["jvm-like"]["min"]
                or gap["jvm-like"]["max"] < gap["off"]["min"])
    overlap = "ranges do not overlap" if disjoint else "ranges overlap"
    if not gap["off"]["mean"]:
        return None, f"off measured 0.00 s in every repeat; {overlap}"
    ratio = gap["jvm-like"]["mean"] / gap["off"]["mean"]
    return ratio, f"{ratio:.0f}x, {overlap}"


def render(doc, by_arm):
    m = doc["matrix"]
    gap = {a: m["arms"][a]["ready_to_warmed_gap_seconds"] for a in ARMS}
    slo = {a: m["arms"][a]["declared_slo_violation_seconds"] for a in ARMS}
    short = {a: m["arms"][a]["served_rate_shortfall_seconds"] for a in ARMS}

    # Every condition quoted in the figure is read from the artifact, never
    # restated here: a caption that hardcodes "400 req/s" keeps saying 400
    # after someone re-runs the matrix at another rate.
    prov = doc["runs"][0]["provenance"]
    slo_fig = doc["runs"][0]["figures"]["slo"]
    hpa = doc["runs"][0]["hpa"]
    window = doc["runs"][0]["window"]
    n = {a: gap[a]["n"] for a in ARMS}
    _, separation_text = separation(gap)

    svg = []
    svg.append(text(28, 34,
                    "A consumer's behaviour changes measurably with the declared startup dynamics",
                    15.5, "start", "#1a1a1a", "bold"))
    block, subtitle_end = text_block(
        28, 56,
        f"Kubernetes HPA on CPU as an instrument. Identical offered-load profile "
        f"({prov['offered_rate']:g} req/s) and identical HPA "
        f"({hpa['min_replicas']}-{hpa['max_replicas']} replicas, "
        f"{hpa['target_cpu_utilization_percentage']}% CPU target); only the "
        f"declared warm-up preset differs.",
        11.5, W - 56, "#555")
    svg += block
    # 18px of clear air between the wrapped subtitle and the panel titles.
    plot_top = max(PLOT_TOP, int(subtitle_end + 18))

    # --- panel A, the result ---
    a_top = nice_ceiling(gap["jvm-like"]["max"])
    pa = Panel(76, 300, a_top, "A  Ready-to-warmed gap (s)", y_top=plot_top)
    svg += pa.frame(axis_ticks(a_top))
    svg += draw_series(pa, by_arm, "ready_to_warmed_gap_seconds")
    svg += arm_labels(pa)

    # The declared dial, where the preset declares one. `off` declares no
    # warm-up, so nothing is drawn for it -- an open marker at zero would
    # read as a measured zero.
    declared = [r["figures"]["gap"]["declared_gap_seconds"] for r in by_arm["jvm-like"]
                if r["figures"]["gap"]["declared_gap_seconds"] is not None]
    dial_drawn = bool(declared)
    if declared:
        cx = pa.x(1)
        dmean = sum(declared) / len(declared)
        svg.append(line(cx - 28, pa.y(dmean), cx + 28, pa.y(dmean), "#777", 1.2, "4 3"))
        svg.append(marker(cx - 34, pa.y(dmean), "diamond", "#777", 4.5, filled=False))
        excess = [float(r["ready_to_warmed_gap_seconds"]) - d
                  for r, d in zip(by_arm["jvm-like"], declared)]
        svg.append(text(cx + 34, pa.y(dmean) + 4,
                        f"declared dial {fmt(dmean)} s", 10, "start", "#777"))
        svg.append(text(cx + 34, pa.y(dmean) + 17,
                        f"measured runs +{fmt(min(excess), 1)} to +{fmt(max(excess), 1)} s above it",
                        10, "start", "#777"))

    # Beside each cluster, not above it. Above is where these labels were
    # first put, and at a 61x separation on a linear axis both clusters are
    # only a few pixels tall, so "above the mean" is on top of the points.
    # `off` is annotated to the right, where the panel is empty at that
    # height, and `jvm-like` to the left, clear of the declared-dial
    # annotation on its right.
    svg.append(text(pa.x(0) + 26, pa.y(gap["off"]["mean"]) - 12,
                    f"mean {fmt(gap['off']['mean'])} s "
                    f"(range {fmt(gap['off']['range'])} s)",
                    10.5, "start", ARM_STYLE["off"]["fill"], "bold"))
    svg.append(text(pa.x(1) - 52, pa.y(gap["jvm-like"]["mean"]) - 2,
                    f"mean {fmt(gap['jvm-like']['mean'])} s "
                    f"(range {fmt(gap['jvm-like']['range'])} s)",
                    10.5, "end", ARM_STYLE["jvm-like"]["fill"], "bold"))
    svg.append(text(pa.x0 + pa.width / 2, PLOT_BOTTOM + 36,
                    separation_text, 11.5, "middle", "#1a1a1a", "bold"))

    # --- panels B and C, the two null results ---
    b_top = nice_ceiling(max(slo[a]["max"] for a in ARMS)) or 1.0
    pb = Panel(470, 150, b_top, "B  Declared-SLO violation (s)", y_top=plot_top)
    svg += pb.frame(axis_ticks(b_top))
    svg += draw_series(pb, by_arm, "declared_slo_violation_seconds", spread=7)
    svg += arm_labels(pb)
    carriers = [r for r in by_arm["jvm-like"] if float(r["declared_slo_violation_seconds"]) > 0]
    svg.append(text(pb.x0 + pb.width / 2, PLOT_BOTTOM + 36,
                    "does not separate the arms", 11, "middle", "#8a2b2b", "bold"))
    svg.append(text(pb.x0 + pb.width / 2, PLOT_BOTTOM + 50,
                    f"{len(carriers)} of {n['jvm-like']} runs non-zero", 10, "middle", "#666"))

    pc = Panel(700, 150, 1.0, "C  Served-rate shortfall (s)", y_top=plot_top)
    svg += pc.frame(axis_ticks(1.0, 2))
    svg += draw_series(pc, by_arm, "served_rate_shortfall_seconds", spread=7)
    svg += arm_labels(pc)
    svg.append(text(pc.x0 + pc.width / 2, PLOT_BOTTOM + 36,
                    "does not separate the arms", 11, "middle", "#8a2b2b", "bold"))
    svg.append(text(pc.x0 + pc.width / 2, PLOT_BOTTOM + 50,
                    f"0.00 s in all {n['off'] + n['jvm-like']} runs", 10, "middle", "#666"))

    # --- legend and the conditions the figure is only true under ---
    # Flowed from each entry's measured width rather than stepped by a
    # constant: a fixed stride put the third key's marker inside the second
    # key's text, because the text length depends on the run count.
    ly = PLOT_BOTTOM + 76
    lx = 28
    keys = [(ARM_STYLE[a]["marker"], ARM_STYLE[a]["fill"], True,
             f"{ARM_STYLE[a]['label']} (n={n[a]}, one point per run)") for a in ARMS]
    # Only keyed when the plot carries one. A legend that names a mark the
    # figure does not contain tells the reader a dial was measured and they
    # failed to find it.
    if dial_drawn:
        keys.append(("diamond", "#777", False, "declared warm-up dial"))
    keys.append((None, None, None, "bar = arm mean, line = min-max"))
    for shape, fill, filled, label in keys:
        width = text_width(label, 10.5) + (16 if shape else 0)
        if lx + width > W - 28:
            lx = 28
            ly += 16
        if shape:
            svg.append(marker(lx + 5, ly - 4, shape, fill, 4.5 if shape == "diamond" else 5,
                              filled=filled))
            lx += 16
        svg.append(text(lx, ly, label, 10.5, "start", "#333"))
        lx += text_width(label, 10.5) + 22

    notes_y = ly + 22
    block, notes_y = text_block(
        28, notes_y,
        f"Bars are arm means over n={n['off']} and n={n['jvm-like']} runs; no error bar is "
        f"drawn, because three runs do not support one. Panel B's statistic is "
        f"{slo_fig['statistic'].split(':')[0]}, i.e. a LOWER bound, against "
        f"{prov['service']}'s declared {slo_fig['threshold_ms']:g} ms "
        f"({slo_fig['threshold_source']}).",
        9.5, W - 56, "#666")
    svg += block
    block, notes_y = text_block(
        28, notes_y + 4,
        f"{window['seconds']:.0f} s measurement window from "
        f"+{window['starts_at_seconds']:.0f} s. Image {prov['image_digest'][:19]}..., "
        f"preset {by_arm['off'][0]['provenance']['preset_sha256'][:12]}/"
        f"{by_arm['jvm-like'][0]['provenance']['preset_sha256'][:12]}, "
        f"profile {prov['profile_sha256'][:12]}. "
        "The HPA is an instrument here; nothing in this figure ranks autoscalers.",
        9.5, W - 56, "#666")
    svg += block

    # The frame is sized to the content, not the content fitted to a fixed
    # frame: the provenance line's length depends on the artifact, and a
    # constant height is how the first render pushed it off the page.
    height = int(notes_y + 14)
    header = [
        f'<svg xmlns="http://www.w3.org/2000/svg" width="{W}" height="{height}" '
        f'viewBox="0 0 {W} {height}" font-family="Helvetica,Arial,sans-serif">',
        f'<rect width="{W}" height="{height}" fill="#ffffff"/>',
    ]
    return "\n".join(header + svg + ["</svg>"]) + "\n"


def caption(doc, by_arm):
    """The caption, written from the same artifact as the figure.

    Separate from the SVG because a LaTeX caption belongs in the .tex, and
    because the one in the figure has to be short enough to read at column
    width while this one has to be complete.
    """
    m = doc["matrix"]
    gap = {a: m["arms"][a]["ready_to_warmed_gap_seconds"] for a in ARMS}
    slo = m["arms"]["jvm-like"]["declared_slo_violation_seconds"]
    prov = doc["runs"][0]["provenance"]
    ratio, separation_text = separation(gap)
    carriers = [r for r in by_arm["jvm-like"] if float(r["declared_slo_violation_seconds"]) > 0]
    lines = [
        "**Figure F4 — a consumer's behaviour changes measurably with the declared "
        "startup dynamics.**",
        "",
        f"The same benchmark application under the same offered-load profile "
        f"({prov['offered_rate']:g} req/s, replayed identically) and the same Kubernetes "
        f"HPA on CPU, with only the declared warm-up preset differing. "
        f"**(A)** The Ready-to-warmed gap — the interval between a pod reporting Ready "
        f"and carrying its share of load — is "
        f"{gap['off']['mean']:.2f} s (range {gap['off']['range']:.2f} s, n={gap['off']['n']}) "
        f"with warm-up off and {gap['jvm-like']['mean']:.2f} s "
        f"(range {gap['jvm-like']['range']:.2f} s, n={gap['jvm-like']['n']}) at jvm-like: "
        + (f"a factor of {ratio:.0f}, with no overlap between the arms' ranges. "
           if ratio else f"{separation_text}. ")
        + "The autoscaler is blind to this interval in both arms. "
        f"**(B)** Declared-SLO violation time does not separate the arms: "
        f"{len(carriers)} of {gap['jvm-like']['n']} jvm-like runs is non-zero "
        f"(max {slo['max']:.2f} s), so the {slo['mean']:.2f} s arm mean rests on a single run. "
        f"**(C)** Served-rate shortfall is 0.00 s in all "
        f"{gap['off']['n'] + gap['jvm-like']['n']} runs. "
        f"B and C are reported as null results; only the gap discriminates.",
        "",
        "The HPA is an instrument in this experiment, not a subject: the figure makes no "
        "claim about any autoscaler, and no autoscaler is compared with another.",
        "",
        "---",
        "",
        f"Rendered by `Benchmark/probe/render-f4.py` from "
        f"`{os.path.basename(doc.get('_source', 'the matrix artifact'))}`. "
        "Re-render after any new matrix run; do not edit the SVG by hand.",
        "",
        "Per-run values (s):",
        "",
        "| arm | repeat | run | Ready-to-warmed gap | declared dial | declared-SLO violation | served-rate shortfall |",
        "|---|---|---|---|---|---|---|",
    ]
    for arm in ARMS:
        for r in by_arm[arm]:
            d = r["figures"]["gap"]["declared_gap_seconds"]
            lines.append(
                f"| {arm} | {r.get('repeat')} | `{r['run']}` | "
                f"{float(r['ready_to_warmed_gap_seconds']):.2f} | "
                f"{'—' if d is None else f'{d:.2f}'} | "
                f"{float(r['declared_slo_violation_seconds']):.2f} | "
                f"{float(r['served_rate_shortfall_seconds']):.2f} |"
            )
    return "\n".join(lines) + "\n"


def main(argv):
    matrix_path = out_path = caption_path = None
    i = 0
    while i < len(argv):
        if argv[i] == "--matrix":
            i += 1
            if i >= len(argv):
                print("render-f4: --matrix needs a path", file=sys.stderr)
                return 2
            matrix_path = argv[i]
        elif argv[i] == "--out":
            i += 1
            if i >= len(argv):
                print("render-f4: --out needs a path", file=sys.stderr)
                return 2
            out_path = argv[i]
        elif argv[i] == "--caption":
            i += 1
            if i >= len(argv):
                print("render-f4: --caption needs a path", file=sys.stderr)
                return 2
            caption_path = argv[i]
        else:
            print(f"render-f4: unknown option {argv[i]}", file=sys.stderr)
            return 2
        i += 1

    if not matrix_path or not out_path:
        print("usage: render-f4.py --matrix <matrix.json> --out <F4.svg> "
              "[--caption <F4-caption.md>]", file=sys.stderr)
        return 2
    # The one irreversible mistake available here, exactly as
    # cmd/scaleout-report guards it: the figure is re-derivable and the
    # matrix is not.
    for produced in (out_path, caption_path):
        if produced and os.path.abspath(produced) == os.path.abspath(matrix_path):
            print(f"render-f4: {produced!r} is the matrix this figure is drawn from; "
                  "writing the figure there would destroy the measurement", file=sys.stderr)
            return 2

    try:
        doc = load_matrix(matrix_path)
        doc["_source"] = matrix_path
        by_arm = check(doc)
    except Refusal as err:
        print(f"render-f4: REFUSED -- {err}", file=sys.stderr)
        return 1
    except (OSError, json.JSONDecodeError) as err:
        print(f"render-f4: could not read {matrix_path}: {err}", file=sys.stderr)
        return 1

    with open(out_path, "w") as f:
        f.write(render(doc, by_arm))
    print(f"render-f4: wrote {out_path}")
    if caption_path:
        with open(caption_path, "w") as f:
            f.write(caption(doc, by_arm))
        print(f"render-f4: wrote {caption_path}")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
