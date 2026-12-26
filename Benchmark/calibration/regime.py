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
               "spread_A": 0.000302, "spread_B": 0.001930,
               "n_A": 22, "n_B": 7},
    "python": {"A": 0.868962, "B": 0.979196,
               "spread_A": 0.017525, "spread_B": 0.002573,
               "n_A": 22, "n_B": 7},
}

# A run is in a regime when it lies within TOLERANCE standard deviations of
# that regime's level. Declared, not tuned: no value here was chosen after
# seeing a Phase 2a run.
#
# AMENDED 2026-12-26, post-observation, against PRE-EXISTING evidence -- see
# AMENDMENT below. The first form multiplied the observed RANGE, which is
# n-dependent: 3 x range is 11.5 sigma at n=22 and 8.1 sigma at n=7, so the
# tolerance was both enormous and asymmetric for no stated reason. For python
# it reached +/-0.052575, i.e. 47.7% of the whole A-to-B separation, and
# absorbed two admissible sham controls at 0.900 -- a level found in NO clean
# run -- into regime A.
TOLERANCE = 3.0

# Hartley's d2: E[range] = sigma * d2(n). Indexed by n. Converting a range to
# a sigma is what makes a tolerance mean the same thing at n=7 and n=22.
_D2 = {2: 1.128, 3: 1.693, 4: 2.059, 5: 2.326, 6: 2.534, 7: 2.704,
       8: 2.847, 9: 2.970, 10: 3.078, 11: 3.173, 12: 3.258, 13: 3.336,
       14: 3.407, 15: 3.472, 16: 3.532, 17: 3.588, 18: 3.640, 19: 3.689,
       20: 3.735, 21: 3.778, 22: 3.819, 23: 3.858, 24: 3.895, 25: 3.931}


def sigma_from_range(rng, n):
    """A standard deviation estimated from an observed range."""
    if n < 2:
        return None
    d2 = _D2.get(n) or _D2[25] + 0.03 * (n - 25)
    return rng / d2


REGIME_A, REGIME_B = "A", "B"
AMBIGUOUS = "AMBIGUOUS"       # satisfies BOTH -- genuinely undecidable
INTERMEDIATE = "INTERMEDIATE" # a distinct level BETWEEN A and B
UNSEEN = "UNSEEN"             # outside the span entirely

# INTERMEDIATE and UNSEEN both falsify the two-level model and are reported
# as such. Folding them together hid the distinction between "a third level
# between the two" and "a level nobody has seen".
NOT_A_KNOWN_REGIME = (AMBIGUOUS, INTERMEDIATE, UNSEEN)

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
    """Clopper-Pearson exact TWO-SIDED interval for k successes of n.

    Arithmetic cross-check, with its alpha stated: the project's zero-event
    figures (n=29 -> 0.09814, n=37 -> 0.07777) are ONE-SIDED 95% bounds,
    `1 - 0.05**(1/n)`. A two-sided interval splits alpha, so they are
    reproduced here at `alpha=0.10`, NOT at this function's default 0.05 --
    at the default the upper bounds are 0.11944 and 0.09489. An earlier
    docstring claimed the agreement without naming the alpha, which would
    have let the figures be quoted at the wrong confidence.

    `crossing_margin` calls this at the DEFAULT, so its interval is the
    two-sided 95% one and is wider than those published bounds by
    construction.

    This is arithmetic, not coverage: see `coverage.py` for what the
    interval's nominal 95% is actually worth under dependence (O1).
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


def tolerances(runtime):
    """Half-width of each regime's acceptance interval, in the same units as
    the levels. TOLERANCE sigmas, with sigma estimated from the range."""
    lv = LEVELS.get(runtime)
    if lv is None:
        return None
    return {
        "A": TOLERANCE * sigma_from_range(lv["spread_A"], lv["n_A"]),
        "B": TOLERANCE * sigma_from_range(lv["spread_B"], lv["n_B"]),
    }


def classify_detail(value, runtime):
    """The verdict PLUS how far out it is.

    A bare INTERMEDIATE is ambiguous to a reader: a run 6 sigma above level
    A and a run at the midpoint of the span both carry it, and they are very
    different findings. The distance in sigmas is what distinguishes a
    marginal excursion from a genuine third level, so it is reported with
    every verdict rather than left to be re-derived.
    """
    verdict = classify(value, runtime)
    lv = LEVELS.get(runtime)
    if lv is None:
        return {"verdict": verdict, "nearest": None, "sigmas": None}
    best, bestd = None, None
    for side in ("A", "B"):
        sig = sigma_from_range(lv["spread_" + side], lv["n_" + side])
        d = abs(value - lv[side]) / sig if sig else None
        if d is not None and (bestd is None or d < bestd):
            best, bestd = side, d
    return {"verdict": verdict, "nearest": best, "sigmas": bestd}


def classify(value, runtime):
    """Which regime a window mean belongs to, per the declaration above."""
    lv = LEVELS.get(runtime)
    if lv is None:
        return UNSEEN
    tol = tolerances(runtime)
    in_a = abs(value - lv["A"]) <= tol["A"]
    in_b = abs(value - lv["B"]) <= tol["B"]
    if in_a and in_b:
        return AMBIGUOUS
    if in_a:
        return REGIME_A
    if in_b:
        return REGIME_B
    lo, hi = sorted((lv["A"], lv["B"]))
    # Between the two but belonging to neither: a THIRD LEVEL, not a noisy
    # member of the nearer one.
    return INTERMEDIATE if lo <= value <= hi else UNSEEN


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
            counted = (r0 in (REGIME_A, REGIME_B)
                       and r1 in (REGIME_A, REGIME_B))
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
    with open(path) as fh:
        lines = fh.readlines()
    for line in lines:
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

# Properties of the MEASURED POD, not of the host. go draws 0.0568 cores and
# python 0.1410 at the same 200 req/s -- a 2.5x difference -- so pooling the
# runtimes makes these "separate A from B" whenever the two regime groups
# have different runtime mixes. They are only ever tested within a runtime.
POD_FIELDS = ("pod_throttled_usec", "pod_nr_throttled", "pod_usage_usec")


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


# Counters that are monotonic since boot, so a difference across the GAP
# between two runs is exact. The per-run sampler covers only 13% of a
# 30-minute cadence, but these recover the other 87% retrospectively --
# including for the attempts recorded before monitor-host.sh started.
GAP_COUNTERS = ("psi_cpu_some_total", "psi_io_some_total")


def gap_rates(run_a, run_b):
    """Gap-average rate of each monotonic counter between two runs.

    Differences the LAST row of run_a's series against the FIRST row of
    run_b's. Instantaneous levels (cpu_khz, thermal_mc) are NOT recoverable
    this way and are deliberately absent: a mean of two endpoints is not a
    gap average for a quantity that is not a counter.
    """
    ra, rb = environment_series(run_a), environment_series(run_b)
    if not ra or not rb:
        return None
    ta, tb = run_time(run_a), run_time(run_b)
    if ta is None or tb is None:
        return None
    # Wall-clock seconds between the two sampled instants. The per-run `t`
    # is run-relative, so it cannot be differenced across runs; the run id
    # supplies the absolute start and `t` the offset into it.
    try:
        import datetime as _dt
        fmt = "%Y%m%dT%H%M%SZ"
        a0 = _dt.datetime.strptime(ta, fmt) + _dt.timedelta(
            seconds=float(ra[-1].get("t") or 0))
        b0 = _dt.datetime.strptime(tb, fmt) + _dt.timedelta(
            seconds=float(rb[0].get("t") or 0))
    except Exception:
        return None
    span = (b0 - a0).total_seconds()
    if span <= 0:
        return None
    out = {"span_seconds": span, "from": run_a, "to": run_b}
    for f in GAP_COUNTERS:
        x, y = ra[-1].get(f), rb[0].get(f)
        if isinstance(x, (int, float)) and isinstance(y, (int, float)) and y >= x:
            out[f] = (y - x) / span
    return out if len(out) > 3 else None


# The co-tenant's own exit, from `docker inspect`. NOT pre-declared: the
# container stopped on its own mid-campaign and the boundary is therefore a
# POST-HOC split, labelled as one wherever it is reported. It is recorded
# here as a timestamp rather than an attempt number so the partition follows
# from the run ids rather than from a hand-maintained list.
CO_TENANT_EXIT = "20261225T194002Z"
CORPUS_DIAGNOSTIC_DEFAULT = records.CORPUS_DIAGNOSTIC


def condition_split(classified):
    """Partition attempts by whether the co-tenant was running.

    A natural experiment on exactly the condition that violated the ratified
    isolation requirement -- and a confound across the same boundary, since
    host conditions changed mid-campaign. Both readings are reported.

    This split is POST-HOC. It was not pre-declared, could not have been, and
    carries every weakness that implies: the boundary was chosen by an event
    rather than by design, and the two halves differ in elapsed time as well
    as in condition.
    """
    out = {}
    for runtime, rows in sorted(classified.items()):
        before, after = [], []
        for rid, v, reg in rows:
            ts = rid.split("-")[0]
            (before if ts < CO_TENANT_EXIT else after).append((rid, v, reg))
        out[runtime] = {"co_tenant_present": before, "co_tenant_absent": after}
    return out


def condition_summary(classified):
    """One row per runtime per half: n, median, range, and the verdict tally.

    No test statistic. With a handful of runs either side and a post-hoc
    boundary, a p-value here would be the calibrated-test claim 7.1 already
    withdrew once.
    """
    rows = []
    for runtime, halves in sorted(condition_split(classified).items()):
        a = [v for _, v, _ in halves["co_tenant_present"]]
        b = [v for _, v, _ in halves["co_tenant_absent"]]
        sep = None
        if len(a) >= 2 and len(b) >= 2:
            disjoint = min(b) > max(a) or min(a) > max(b)
            # Exact probability of COMPLETE range separation of two
            # exchangeable groups: 2 * m! n! / (m+n)!. No asymptotics, and
            # no test statistic -- this is the chance of the pattern, not a
            # p-value for a hypothesis the boundary was chosen to fit.
            pr = (2.0 * math.factorial(len(a)) * math.factorial(len(b))
                  / math.factorial(len(a) + len(b)))
            sep = {"disjoint": disjoint, "chance_of_separation": min(1.0, pr),
                   "higher": ("absent" if disjoint and min(b) > max(a)
                              else "present" if disjoint else None)}
        if sep:
            rows.append({"runtime": runtime, "half": "__separation__",
                         "separation": sep})
        for half, items in sorted(halves.items()):
            if not items:
                continue
            vs = [v for _, v, _ in items]
            tally = {}
            for _, _, reg in items:
                tally[reg] = tally.get(reg, 0) + 1
            rows.append({"runtime": runtime, "half": half, "n": len(vs),
                         "median": statistics.median(vs),
                         "min": min(vs), "max": max(vs), "verdicts": tally})
    return rows


def candidate_predictors(classified):
    """Every Phase 1 field tested for numeric separation of A from B,
    WITHIN each runtime.

    Pooling the runtimes was a defect: POD_FIELDS are properties of the
    measured pod and differ 2.5x between go and python, so a pooled test
    reports them as separating A from B when all they separate is go from
    python.

    A field that separates is a CANDIDATE PREDICTOR and nothing more:
    promotion to a regime identifier needs prospective validation on runs it
    was not derived from, which is Phase 2b. With small per-regime groups a
    chance separation is likely -- see FAMILY_WISE below.
    """
    out = []
    for runtime, rows in sorted(classified.items()):
        groups = {}
        for rid, _, reg in rows:
            for f, v in env_summary(rid).items():
                groups.setdefault(f, {}).setdefault(reg, []).append(v)
        for f, g in sorted(groups.items()):
            r = separates(g, f)
            r["runtime"] = runtime
            r["pod_level"] = f in POD_FIELDS
            out.append(r)
    return out


def family_wise_separation_rate(m, n, fields):
    """P(at least one of `fields` shows complete range separation by chance)
    for two independent groups of sizes m and n.

    P(one field separates) = 2 * m! n! / (m+n)!, so with 3 v 3 and nine
    fields it is 61%. The stopping rule makes small groups the LIKELY
    outcome, which is exactly where a chance separator appears -- the
    number belongs beside any separation this tool reports.
    """
    if m < 1 or n < 1:
        return None
    p1 = 2.0 * math.factorial(m) * math.factorial(n) / math.factorial(m + n)
    p1 = min(1.0, p1)
    return 1.0 - (1.0 - p1) ** fields


def corpus_runs(corpus, runtime):
    """The runs an analysis of `corpus` is entitled to read.

    THE DIAGNOSTIC CORPUS IS NOT THE DIAGNOSTIC CAMPAIGN. A smoke test
    declares `regime-diagnostic` and so belongs to the corpus, but it is not
    a scheduled attempt and must not reach a campaign figure. Routing happens
    HERE, once, because three call sites previously each called
    `admissible_runs` directly and all three inherited the smoke test.
    """
    if corpus == records.CORPUS_DIAGNOSTIC:
        return records.campaign_runs(runtime=runtime)
    return records.admissible_runs(corpus, runtime)


def collect(runtimes=("go", "python"), corpus=records.CORPUS_CLEAN):
    """Every admissible run of `corpus`, classified.

    Phase 2a's own runs are CORPUS_DIAGNOSTIC, not clean: they declare a
    class to be admissible at all, and reading them as clean would be the
    contamination this story closed. Selection goes through `corpus_runs`,
    which narrows the diagnostic corpus to the SCHEDULED attempts.
    """
    out = {}
    for rt in runtimes:
        rows = []
        for rid in corpus_runs(corpus, rt):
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


# The declared outcomes of protocol section 4. IDENTIFIER_VALIDATED is
# unreachable from Phase 2a alone -- it requires 2b's prospective
# confirmation, which is separately gated -- so this function can never
# return it. The most 2a yields is CANDIDATE_ONLY.
OUTCOME_CANDIDATE = "CANDIDATE ONLY"
OUTCOME_UNTRUSTWORTHY = "MEASUREMENT UNTRUSTWORTHY"
OUTCOME_MAGNITUDE = "MAGNITUDE UNINTERPRETABLE"
OUTCOME_NOT_ESTABLISHED = "NOT ESTABLISHED"
STOPPING_TRANSITIONS = 3
MAX_ATTEMPTS = 24


def declared_outcome(classified, attempts=None):
    """Which row of section 4 the evidence falls in, derived not asserted.

    Returns the outcome plus the facts it rests on, so a reader can check the
    derivation rather than trust it.
    """
    found, events = transitions(classified)
    counted = len(events)
    n = attempts if attempts is not None else sum(
        len(r) for r in classified.values())
    cands = [c for c in candidate_predictors(classified) if c["separates"]]
    off = sum(1 for rows in classified.values()
              for _, _, reg in rows if reg in NOT_A_KNOWN_REGIME)

    if counted < STOPPING_TRANSITIONS:
        outcome = OUTCOME_NOT_ESTABLISHED
        why = ("%d counted host event(s) in %d attempt(s), fewer than the %d "
               "the stopping rule requires" % (counted, n, STOPPING_TRANSITIONS))
    elif cands:
        outcome = OUTCOME_CANDIDATE
        why = ("%d counted host event(s) and %d field(s) separating them; "
               "prospective confirmation is Phase 2b and is gated"
               % (counted, len(cands)))
    else:
        outcome = OUTCOME_CANDIDATE
        why = ("%d counted host event(s) but no field separates them, so no "
               "candidate is even available" % counted)

    return {"outcome": outcome, "why": why, "counted_events": counted,
            "attempts": n, "separating_fields": [c["field"] for c in cands],
            "off_regime_runs": off,
            # NOT "the two-level model is inadequate". An off-regime verdict
            # compares a Phase 2a run to a level measured under DIFFERENT
            # declared conditions -- see dispersion_check.
            "off_regime_is_confounded": True,
            "identifier_validated_reachable": False}


def dispersion_check(runtime, corpus=CORPUS_DIAGNOSTIC_DEFAULT):
    """Compare Phase 2a's run-to-run spread against the historical corpus.

    Why this exists: an off-regime verdict is only evidence about the host if
    a Phase 2a run and a historical run are comparable. They are NOT
    condition-identical -- every Phase 2a run declares `env-sampler-5s` and
    no historical run does -- so an elevated spread has at least two
    explanations and this reports the figures rather than picking one.
    """
    hist = [window_mean(r) for r in
            records.admissible_runs(records.CORPUS_CLEAN, runtime)]
    if len(hist) < 23:
        return None
    a = hist[:22]
    diag = [window_mean(r) for r in corpus_runs(corpus, runtime)]
    if len(diag) < 2:
        return None
    lvl = LEVELS[runtime]["A"]
    sh = sigma_from_range(max(a) - min(a), 22)

    # LIKE FOR LIKE, and this is the whole point. `a` is a SELECTED group:
    # regime A's 22 runs, chosen by splitting the corpus at its largest gap,
    # which minimises within-group spread by construction. Comparing it to
    # Phase 2a's UNSELECTED mixture -- which includes the off-regime runs --
    # inflates the ratio automatically, because the mixture's width IS the
    # signal rather than noise. The first version of this function did
    # exactly that and reported a 2.56x elevation for go that is not there.
    # A range over two observations carries almost no information about a
    # spread: the relative SD of the estimate is ~0.76 at n=2 against ~0.19
    # at n=22, so a "3x elevation" on two runs is noise with a number on it.
    # Four is the smallest n at which the estimate is worth printing.
    MIN_N = 4
    same = [v for v in diag if classify(v, runtime) == REGIME_A]
    sd = (sigma_from_range(max(same) - min(same), len(same))
          if len(same) >= MIN_N else None)
    mixture = sigma_from_range(max(diag) - min(diag), len(diag))

    return {"runtime": runtime, "n_historical": 22,
            "n_phase2a_all": len(diag), "n_phase2a_regime_a": len(same),
            "sigma_historical": sh,
            "sigma_phase2a_regime_a": sd,
            "sigma_phase2a_mixture": mixture,
            # Only the like-for-like ratio is a ratio of comparable things.
            "dispersion_ratio": (sd / sh) if (sd and sh) else None,
            "mixture_ratio_NOT_COMPARABLE": (mixture / sh) if sh else None,
            "level_offset_sigmas": (
                (statistics.median(same) - lvl) / sh
                if (same and sh) else None),
            "historical_runs_the_tolerance_rejects": sum(
                1 for v in a if abs(v - lvl) > tolerances(runtime)["A"])}


def report(out=sys.stdout, corpus=records.CORPUS_CLEAN):
    classified = collect(corpus=corpus)
    print("REGIME DIAGNOSTIC -- admissible %s runs only" % corpus, file=out)
    dropped = [r for r in records.admissible_runs_report(corpus)
               if not r["kept"]]
    print("  %d run(s) excluded as inadmissible: %s"
          % (len(dropped), ", ".join(d["run_id"] for d in dropped) or "none"),
          file=out)
    # Off-schedule runs are a SECOND exclusion, on a different ground, and
    # must be visible: a smoke test is perfectly admissible and still is not
    # campaign data. Reporting only inadmissibility hid it for a whole report.
    if corpus == records.CORPUS_DIAGNOSTIC:
        off = records.campaign_excluded()
        n = sum(len(v) for v in off.values())
        print("  %d admissible run(s) excluded as NOT a scheduled attempt:"
              % n, file=out)
        if not n:
            print("     none", file=out)
        for rt, rows in sorted(off.items()):
            for rid, why in rows:
                print("     %-8s %s\n              %s" % (rt, rid, why),
                      file=out)
    for rt, rows in sorted(classified.items()):
        tally = {}
        for _, _, reg in rows:
            tally[reg] = tally.get(reg, 0) + 1
        print("\n%s -- %d run(s): %s" % (
            rt, len(rows),
            ", ".join("%s=%d" % kv for kv in sorted(tally.items()))), file=out)
        for rid, v, reg in rows:
            if reg in NOT_A_KNOWN_REGIME:
                d = classify_detail(v, rt)
                print("   %-12s %s  %.6f -- nearest level %s at %.1f sigma"
                      % (reg, rid, v, d["nearest"], d["sigmas"]), file=out)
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

    # The inter-run gaps. The per-run sampler covers 13% of the cadence and
    # the uncovered part is where a bracketed transition must fall, so the
    # monotonic counters are differenced across it.
    print("\nINTER-RUN GAPS -- monotonic counters differenced across the "
          "interval the\n  per-run sampler does not observe", file=out)
    any_gap = False
    for runtime, rows in sorted(classified.items()):
        ids = [r[0] for r in rows]
        regs = {r[0]: r[2] for r in rows}
        for a, b in zip(ids, ids[1:]):
            g = gap_rates(a, b)
            if not g:
                continue
            any_gap = True
            print("   %-7s %s -> %s  %s->%s  span %.0fs  %s"
                  % (runtime, a[:15], b[:15], regs[a], regs[b],
                     g["span_seconds"],
                     "  ".join("%s %.1f/s" % (f.replace("psi_", "").replace(
                         "_some_total", ""), g[f])
                         for f in GAP_COUNTERS if f in g)), file=out)
    if not any_gap:
        print("   (no run pair carries a differenceable series)", file=out)

    # The co-tenant boundary. Published because the condition changed
    # mid-campaign and a reader must see which half a figure came from.
    cs = condition_summary(classified)
    if cs:
        print("\nCO-TENANT CONDITION SPLIT -- POST-HOC, not pre-declared",
              file=out)
        print("   the co-tenant exited %s, between attempts 7 and 8; no"
              % CO_TENANT_EXIT, file=out)
        print("   attempt straddles it. Attempts before it VIOLATE the "
              "ratified", file=out)
        print("   isolation condition; attempts after it meet it.", file=out)
        for r in cs:
            if r["half"] == "__separation__":
                sp = r["separation"]
                if sp["disjoint"]:
                    print("   %-7s the two halves are COMPLETELY SEPARATED "
                          "(%s higher);\n           chance of that pattern "
                          "for exchangeable groups: %.2f"
                          % (r["runtime"], sp["higher"],
                             sp["chance_of_separation"]), file=out)
                else:
                    print("   %-7s the two halves OVERLAP" % r["runtime"],
                          file=out)
                continue
            print("   %-7s %-19s n=%-3d median %.6f  [%.6f, %.6f]  %s"
                  % (r["runtime"], r["half"], r["n"], r["median"],
                     r["min"], r["max"],
                     ", ".join("%s=%d" % kv for kv in sorted(
                         r["verdicts"].items()))), file=out)
        print("   No test statistic is quoted: the boundary is post-hoc and "
              "the", file=out)
        print("   halves differ in elapsed time as well as in condition.",
              file=out)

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
            print("   %-7s %-22s %-10s %s%s"
                  % (c["runtime"], c["field"],
                     "SEPARATES" if c["separates"] else "no",
                     "[pod-level] " if c["pod_level"] else "",
                     c.get("why", "")), file=out)
            for reg, (lo, hi, n) in sorted(c.get("ranges", {}).items()):
                print("        %-9s n=%-3d [%g, %g]" % (reg, n, lo, hi), file=out)
        if sep:
            print("   NOTE: a separating field is a CANDIDATE PREDICTOR.",
                  file=out)
            print("   Promotion needs prospective validation on runs it was",
                  file=out)
            print("   not derived from (Phase 2b, separately gated).", file=out)
            # The chance rate belongs beside the finding, not in a footnote.
            for c in sep:
                ns = {r: v[2] for r, v in c.get("ranges", {}).items()}
                a, b = ns.get(REGIME_A), ns.get(REGIME_B)
                if a and b:
                    fw = family_wise_separation_rate(a, b, len(ENV_LEVEL_FIELDS)
                                                     + len(ENV_RATE_FIELDS))
                    nf = len(ENV_LEVEL_FIELDS) + len(ENV_RATE_FIELDS)
                    print("   %s/%s: with n=%d v %d over %d fields, the "
                          "chance of SOME field separating is %.0f%%"
                          % (c["runtime"], c["field"], a, b, nf, 100 * fw),
                          file=out)
    # Derived from the data, not asserted in prose.
    verdict = declared_outcome(classified)
    print("\nDECLARED OUTCOME (protocol section 4) -- %s" % verdict["outcome"],
          file=out)
    print("   %s" % verdict["why"], file=out)
    if verdict["separating_fields"]:
        print("   separating field(s): %s"
              % ", ".join(verdict["separating_fields"]), file=out)
    if verdict["off_regime_runs"]:
        print("   %d run(s) are not regime A or B. This is REPORTED, not "
              "interpreted:\n   see COMPARABILITY below before reading it as "
              "a host change or as\n   the two-level model failing."
              % verdict["off_regime_runs"], file=out)
    print("   IDENTIFIER VALIDATED is unreachable from Phase 2a alone: it "
          "needs\n   2b's prospective confirmation, which is separately "
          "gated.", file=out)

    print("\nCOMPARABILITY -- is a Phase 2a run comparable to a historical "
          "level?", file=out)
    for rt in sorted(classified):
        d = dispersion_check(rt, corpus)
        if not d:
            continue
        print("   %-7s historical regime A sigma %.6f (n=22; the tolerance "
              "rejects %d)" % (rt, d["sigma_historical"],
                               d["historical_runs_the_tolerance_rejects"]),
              file=out)
        if d["dispersion_ratio"] is not None:
            print("           phase 2a regime A  sigma %.6f (n=%d) -- "
                  "%.2fx, offset %+.2f sigma  [LIKE FOR LIKE]"
                  % (d["sigma_phase2a_regime_a"], d["n_phase2a_regime_a"],
                     d["dispersion_ratio"], d["level_offset_sigmas"]),
                  file=out)
        else:
            print("           phase 2a regime A  n=%d -- too few to compare; "
                  "a range over\n             fewer than 4 runs is not an "
                  "estimate of a spread"
                  % d["n_phase2a_regime_a"], file=out)
        print("           phase 2a mixture   sigma %.6f (n=%d) -- NOT "
              "comparable:\n             the historical group is SELECTED "
              "within one regime, so a\n             mixture's extra width "
              "is the signal, not added noise"
              % (d["sigma_phase2a_mixture"], d["n_phase2a_all"]), file=out)
    print("   Every Phase 2a run declares `env-sampler-5s`; no historical run"
          "\n   does, so the two groups are not condition-identical and that"
          "\n   confound cannot be separated from this campaign. An "
          "off-regime\n   verdict is therefore reported, not interpreted -- "
          "but note the\n   like-for-like spread above does NOT show the "
          "instrumentation\n   inflating anything.", file=out)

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
