#!/usr/bin/env python3
"""The latency regime diagnostic (Story 10.4b, spec-calibration-records).

Two mid-campaign p95 levels appeared on 2026-12-23 in go (1.94x apart) and
python (1.13x), with the same image digest, CPU limit and harness session,
14 minutes apart. This tool decides, from committed evidence only, whether a
run belongs to a known regime and whether the measurement is trustworthy.

It MEASURES and CLASSIFIES. It registers nothing, fits no threshold, and
reaches no causal conclusion: a field that separates the historical regimes
is a candidate predictor, and only prospective validation on runs it was not
derived from can make it an identifier. That validation is Phase 2b and is
NOT implemented here: this tool cannot promote a candidate.

Corpus membership comes from `records.admissible_runs` and is never
re-derived here -- three earlier analyses each decided for themselves and
three let the same inadmissible run in.
"""

import bisect
import json
import math
import os
import statistics
import sys

import records

# --- pre-declared classification, fixed before Phase 2a ran ---------------
#
# Derived from the 58 admissible go/python clean runs, split at the largest
# consecutive gap in campaign order. `--levels` recomputes them, and the
# suite asserts the recomputation agrees, so the declaration is auditable
# rather than merely asserted.
LEVELS = {
    "go":     {"A": 0.242262, "B": 0.470469,
               "spread_A": 0.000302, "spread_B": 0.001930},
    "python": {"A": 0.868962, "B": 0.979196,
               "spread_A": 0.017525, "spread_B": 0.002573},
}

# A run is in a regime when it lies within this many of that regime's own
# observed spread. Declared, not tuned: no value here was chosen after
# seeing a Phase 2a run.
TOLERANCE = 3.0

REGIME_A, REGIME_B = "A", "B"
AMBIGUOUS = "AMBIGUOUS"   # satisfies both, or neither while lying between
UNSEEN = "UNSEEN"         # outside both and outside the span between them

BOUNDARIES_MS = [b * 1000 for b in (
    0.00005, 0.0001, 0.00025, 0.0005, 0.001, 0.0025, 0.005, 0.01,
    0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10)]


# --- uncertainty on a boundary-crossing fraction (O1) ---------------------
#
# The twelve historical moving-block bootstrap intervals were withdrawn: with
# L=20 on a 15-sample segment the resampler returned the segment unchanged on
# every replicate. The replacement does not resample at all.
#
# The quantity that actually moves a regime is the fraction of requests at or
# below a boundary. That is a COUNT out of the window's own requests, so it
# has an exact interval -- no block length, no replicates, and no assumption
# about dependence BETWEEN windows, because the count lives inside one.
#
# What it does NOT cover: windows overlap tenfold at a 10 s window and 1 s
# sampling, so an interval per window says nothing about the run-to-run term.
# That term is still estimated from between-run spread and is still the weaker
# half of the evidence.


def _log_binom_cdf(p, k, n):
    """log P(X <= k) for X ~ Bin(n, p). Log space: n is ~2000 per window and
    the direct sum overflows."""
    if p <= 0.0:
        return 0.0 if k >= 0 else -math.inf
    if p >= 1.0:
        return 0.0 if k >= n else -math.inf
    lp, lq = math.log(p), math.log1p(-p)
    terms = [math.lgamma(n + 1) - math.lgamma(i + 1) - math.lgamma(n - i + 1)
             + i * lp + (n - i) * lq for i in range(0, k + 1)]
    m = max(terms)
    return m + math.log(sum(math.exp(t - m) for t in terms))


def exact_interval(k, n, alpha=0.05):
    """Clopper-Pearson exact two-sided interval for k successes of n.

    Validated against the project's own zero-event formula
    `1 - alpha**(1/n)`: n=29 gives 0.09814 and n=37 gives 0.07777, the
    figures the validation report publishes.
    """
    if n <= 0:
        raise ValueError("no observations")
    lo, hi = 0.0, 1.0
    if k > 0:
        a, b = 0.0, 1.0
        for _ in range(200):
            mid = (a + b) / 2
            if 1 - math.exp(_log_binom_cdf(mid, k - 1, n)) < alpha / 2:
                a = mid
            else:
                b = mid
        lo = (a + b) / 2
    if k < n:
        a, b = 0.0, 1.0
        for _ in range(200):
            mid = (a + b) / 2
            if math.exp(_log_binom_cdf(mid, k, n)) > alpha / 2:
                a = mid
            else:
                b = mid
        hi = (a + b) / 2
    return lo, hi


def crossing_margin(trace, boundary_key="250", q=0.95):
    """How far a window is from moving the reported p95 across `boundary_key`.

    Returns the measured fraction at or below that boundary, its exact
    interval, and the share of requests that must cross for the figure to
    jump a bucket. This is the quantity the regime step is ABOUT: the
    reported p95 is a deterministic function of the counts, so a step with
    no count movement is impossible, and the size of the required movement
    is what separates a real change from an interpolation artifact.
    """
    total = trace.get("total") or 0
    if total <= 0 or boundary_key not in (trace.get("buckets") or {}):
        return None
    k = int(trace["buckets"][boundary_key])
    n = int(total)
    lo, hi = exact_interval(k, n)
    return {"boundary": boundary_key, "k": k, "n": n, "p": k / n,
            "ci": (lo, hi), "target": q,
            "must_cross": max(0.0, k / n - q)}


def window_mean(run_id):
    """The run's p95 over the REGISTERED selected window. Not the run mean:
    selection is records.py's rule and this tool does not restate it."""
    _, window = records.select_window(records._comparable_series(run_id))
    return statistics.fmean(window)


def classify(value, runtime):
    """Which regime a window mean belongs to, per the declaration above."""
    lv = LEVELS.get(runtime)
    if lv is None:
        return UNSEEN
    in_a = abs(value - lv["A"]) <= TOLERANCE * lv["spread_A"]
    in_b = abs(value - lv["B"]) <= TOLERANCE * lv["spread_B"]
    if in_a and in_b:
        return AMBIGUOUS
    if in_a:
        return REGIME_A
    if in_b:
        return REGIME_B
    lo, hi = sorted((lv["A"], lv["B"]))
    return AMBIGUOUS if lo <= value <= hi else UNSEEN


def locate_in_bucket(value_ms):
    """Which histogram bucket a p95 fell in, and how far across it.

    The reported p95 is a deterministic function of the window's bucket
    counts, so this says which boundary the figure is sensitive to.
    """
    i = bisect.bisect_left(BOUNDARIES_MS, value_ms)
    lo = BOUNDARIES_MS[i - 1] if i > 0 else 0.0
    if i >= len(BOUNDARIES_MS):
        return lo, float("inf"), None
    hi = BOUNDARIES_MS[i]
    return lo, hi, (value_ms - lo) / (hi - lo)


def run_time(run_id):
    """The run's start instant, from its own id."""
    return run_id.split("-", 1)[0]


def transitions(classified):
    """Counted regime transitions.

    `classified` is {runtime: [(run_id, value, regime), ...]} in campaign
    order. A transition is a change of regime between temporally consecutive
    runs OF THE SAME RUNTIME. Two rules keep the count honest:

      - a transition to or from AMBIGUOUS or UNSEEN is RECORDED but not
        counted: the stopping rule exists to collect clean A<->B evidence;
      - a transition is counted ONCE per host event. go and python stepped
        at the same instant on 2026-12-23, so counting both would halve the
        real budget and double-count one piece of evidence.
    """
    found = []
    for runtime, rows in sorted(classified.items()):
        for (id0, _, r0), (id1, _, r1) in zip(rows, rows[1:]):
            if r0 == r1:
                continue
            counted = r0 in (REGIME_A, REGIME_B) and r1 in (REGIME_A, REGIME_B)
            found.append({"runtime": runtime, "from": r0, "to": r1,
                          "after": id0, "before": id1,
                          "bracket": (run_time(id0), run_time(id1)),
                          "counted": counted, "host_event": None})
    # One host event when brackets overlap -- but only ACROSS runtimes. Two
    # transitions of the SAME runtime are successive changes in one series
    # (into a regime, then back out) and share their boundary run, so
    # merging them would collapse a real pair into one.
    event = 0
    for t in sorted(found, key=lambda x: x["bracket"][0]):
        if t["host_event"] is not None:
            continue
        event += 1
        t["host_event"] = event
        for u in found:
            if (u["host_event"] is None
                    and u["runtime"] != t["runtime"]
                    and u["bracket"][0] <= t["bracket"][1]
                    and t["bracket"][0] <= u["bracket"][1]):
                u["host_event"] = event
    counted_events = sorted({t["host_event"] for t in found if t["counted"]})
    return found, counted_events


def environment_series(run_id):
    """The run's 5s environment series, or [] if it predates Phase 1."""
    path = os.path.join(records.RUNS, run_id, "environment-series.jsonl")
    if not os.path.isfile(path):
        return []
    rows = []
    for line in open(path):
        line = line.strip()
        if line:
            try:
                rows.append(json.loads(line))
            except ValueError:
                continue
    return rows


def separates(groups, field):
    """Whether `field` separates regimes with NO OVERLAP of ranges.

    Numeric, not set-disjointness: Phase 0's first pass called loadavg a
    separator because two float sets shared no member, while one regime's
    range sat strictly inside the other's.
    """
    ranges = {}
    for regime, values in groups.items():
        vals = [v for v in values if isinstance(v, (int, float))]
        if not vals:
            return {"field": field, "separates": False, "why": "no values"}
        ranges[regime] = (min(vals), max(vals), len(vals))
    # Only A against B. Taking the first two sorted keys silently compared A
    # against AMBIGUOUS once a third group existed -- 'A' < 'B' < 'U' -- and
    # reported two fully overlapping regimes as separated. That is the very
    # false positive this function exists to prevent.
    if REGIME_A not in ranges or REGIME_B not in ranges:
        return {"field": field, "separates": False, "ranges": ranges,
                "why": "needs both A and B; have %s" % sorted(ranges)}
    extra = sorted(set(ranges) - {REGIME_A, REGIME_B})
    ra, rb = ranges[REGIME_A], ranges[REGIME_B]
    overlap = not (ra[1] < rb[0] or rb[1] < ra[0])
    contained = (ra[0] >= rb[0] and ra[1] <= rb[1]) or \
                (rb[0] >= ra[0] and rb[1] <= ra[1])
    return {"field": field, "separates": not overlap, "ranges": ranges,
            "ignored_groups": extra,
            "why": ("contained" if contained else
                    "overlapping" if overlap else "disjoint")}


# The Phase 1 series fields a candidate predictor could come from. Counters
# are read as a per-run RATE: a monotonic total is meaningless as a level.
ENV_LEVEL_FIELDS = ("loadavg1", "psi_cpu_some_avg10", "cpu_khz", "thermal_mc")
ENV_RATE_FIELDS = ("psi_cpu_some_total", "psi_io_some_total",
                   "pod_throttled_usec", "pod_nr_throttled", "pod_usage_usec")


def env_summary(run_id):
    """One number per field for a run: a mean for a level, a per-second rate
    for a counter. Returns {} for a run recorded before Phase 1."""
    rows = environment_series(run_id)
    if len(rows) < 2:
        return {}
    out = {}
    for f in ENV_LEVEL_FIELDS:
        vals = [r[f] for r in rows if isinstance(r.get(f), (int, float))]
        if vals:
            out[f] = statistics.fmean(vals)
    span = rows[-1].get("t", 0) - rows[0].get("t", 0)
    for f in ENV_RATE_FIELDS:
        a, b = rows[0].get(f), rows[-1].get(f)
        if isinstance(a, (int, float)) and isinstance(b, (int, float)) and span > 0:
            out[f] = (b - a) / span
    return out


def candidate_predictors(classified):
    """Every Phase 1 field tested for numeric separation of A from B.

    A field that separates is a CANDIDATE PREDICTOR and nothing more:
    promotion to a regime identifier needs prospective validation on runs it
    was not derived from, which is Phase 2b.
    """
    groups = {}
    for rows in classified.values():
        for rid, _, reg in rows:
            for f, v in env_summary(rid).items():
                groups.setdefault(f, {}).setdefault(reg, []).append(v)
    return [separates(g, f) for f, g in sorted(groups.items())]


def collect(runtimes=("go", "python"), corpus=records.CORPUS_CLEAN):
    """Every admissible run of `corpus`, classified.

    Phase 2a's own runs are CORPUS_DIAGNOSTIC, not clean: they declare a
    class to be admissible at all, and reading them as clean would be the
    contamination this story closed.
    """
    out = {}
    for rt in runtimes:
        rows = []
        for rid in records.admissible_runs(corpus, rt):
            v = window_mean(rid)
            rows.append((rid, v, classify(v, rt)))
        out[rt] = rows
    return out


def recompute_levels(runtime):
    """Re-derive a runtime's declared levels from the corpus, by the same
    rule: split at the largest consecutive gap in campaign order."""
    ids = records.admissible_runs(records.CORPUS_CLEAN, runtime)
    vals = [window_mean(r) for r in ids]
    if len(vals) < 3:
        return None
    i = max(range(len(vals) - 1), key=lambda k: abs(vals[k + 1] - vals[k]))
    a, b = vals[:i + 1], vals[i + 1:]
    return {"A": statistics.median(a), "B": statistics.median(b),
            "spread_A": max(a) - min(a), "spread_B": max(b) - min(b),
            "n_A": len(a), "n_B": len(b)}


def report(out=sys.stdout, corpus=records.CORPUS_CLEAN):
    classified = collect(corpus=corpus)
    print("REGIME DIAGNOSTIC -- admissible %s runs only" % corpus, file=out)
    dropped = [r for r in records.admissible_runs_report(corpus)
               if not r["kept"]]
    print("  %d run(s) excluded as inadmissible: %s"
          % (len(dropped), ", ".join(d["run_id"] for d in dropped) or "none"),
          file=out)
    for rt, rows in sorted(classified.items()):
        tally = {}
        for _, _, reg in rows:
            tally[reg] = tally.get(reg, 0) + 1
        print("\n%s -- %d run(s): %s" % (
            rt, len(rows),
            ", ".join("%s=%d" % kv for kv in sorted(tally.items()))), file=out)
        seen = {}
        for _, v, reg in rows:
            lo, hi, frac = locate_in_bucket(v)
            seen.setdefault((reg, lo, hi), []).append(frac)
        for (reg, lo, hi), fracs in sorted(seen.items()):
            fr = [f for f in fracs if f is not None]
            print("   %-9s bucket (%g, %g] ms  n=%-3d  across it %.4f..%.4f"
                  % (reg, lo, hi, len(fracs), min(fr), max(fr)) if fr else
                  "   %-9s bucket (%g, +Inf]  n=%d" % (reg, lo, len(fracs)),
                  file=out)
    found, events = transitions(classified)
    print("\nTRANSITIONS -- %d recorded, %d counted host event(s)"
          % (len(found), len(events)), file=out)
    for t in found:
        print("   %-7s %s -> %s  event %s  %s  [%s .. %s]"
              % (t["runtime"], t["from"], t["to"], t["host_event"],
                 "counted" if t["counted"] else "not counted",
                 t["bracket"][0], t["bracket"][1]), file=out)

    # Published, not merely computed. A field found here is a CANDIDATE and
    # the report must not let it read as an identifier.
    cands = candidate_predictors(classified)
    if not cands:
        print("\nCANDIDATE PREDICTORS -- no run carries an environment series",
              file=out)
        print("   (the series starts with Story 10.4b Phase 1)", file=out)
    else:
        sep = [c for c in cands if c["separates"]]
        print("\nCANDIDATE PREDICTORS -- %d field(s), %d separating A from B"
              % (len(cands), len(sep)), file=out)
        for c in cands:
            print("   %-22s %-12s %s"
                  % (c["field"], "SEPARATES" if c["separates"] else "no",
                     c.get("why", "")), file=out)
            for reg, (lo, hi, n) in sorted(c.get("ranges", {}).items()):
                print("        %-9s n=%-3d [%g, %g]" % (reg, n, lo, hi), file=out)
        if sep:
            print("   NOTE: a separating field is a CANDIDATE PREDICTOR.",
                  file=out)
            print("   Promotion needs prospective validation on runs it was",
                  file=out)
            print("   not derived from (Phase 2b, separately gated).", file=out)
    return classified, found, events


def main(argv=None):
    argv = list(sys.argv[1:] if argv is None else argv)
    if "--levels" in argv:
        for rt in ("go", "python"):
            print(rt, recompute_levels(rt))
        return 0
    corpus = (records.CORPUS_DIAGNOSTIC if "--diagnostic" in argv
              else records.CORPUS_CLEAN)
    report(corpus=corpus)
    return 0


if __name__ == "__main__":
    sys.exit(main())
