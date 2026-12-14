#!/usr/bin/env python3
"""analyse-probe.py -- read the section 6 discriminating probe's runs.

Per run it reports the three figures F4 quotes, and the admission rules
that decide whether the run is a measurement at all. Over several runs it
partitions them by arm, aggregates the runs it admits, NAMES every run it
excluded and why, and checks that the arms are comparable -- that
everything except the preset was in fact held identical, which is the only
thing that makes a difference between the arms attributable to the declared
startup dynamics.

THE THREE FIGURES, and what each one is honestly worth:

  1. `declared_slo_violation_seconds` -- the HEADLINE. Seconds of the
     measurement window in which at least one pod reported a windowed p95
     above the latency the APPLICATION DECLARES through the Metadata
     interface (`files/metadata.yaml` gives `catalog` `latency_p99_ms:
     150`). The threshold is the application's own declaration, so section
     6 stays a claim about the contract rather than about a figure this
     harness picked.

     Two limits travel with it. The recorder keeps a per-pod p95, not a
     service-wide p99, so this is a LOWER BOUND on declared-SLO violation
     time twice over: p95 <= p99 over the same window, so a p95 above the
     threshold implies a p99 above it; and the step from one pod to the
     service holds while the pods carry roughly equal shares, which at
     <= 5 replicas makes one pod's 5% at least 1% of the whole. And at this
     rate a warm pod's p95 is ~4.75ms, inside `internal/metricsmw`'s FIRST
     histogram bucket (its first boundary is 5ms), so latency carries
     signal only while something is actually throttling the request path.
     A reported zero means "no pod's p95 left the first bucket", not "the
     application met its SLO comfortably".

  2. `served_rate_shortfall_seconds` -- the figure that is immune to the
     bucket limitation. Seconds in which the pods' aggregate served rate
     was below the offered rate by more than SHORTFALL_EPSILON, plus the
     integral of the shortfall in requests. Built from raw per-pod
     `served_rate`, which is the recorder's own windowed first-difference
     of `cloudbench_requests_served_total` -- never `achieved_rate`, which
     is the generator's open-loop SEND rate and read 199.96/200 while a
     service served 0.2 req/s (Story 8.7, Finding 24b).

     It is CONSERVATIVE by a known amount: the generator drives frontend,
     which fans out to `catalog`, so catalog serves slightly MORE than one
     request per offered request -- the sixteen citable calibration runs
     land at 1.053-1.116 on the same ratio. Each run's own measured ratio
     is reported as `fanout_ratio` so a reader can see the bias rather
     than infer it. The consequence: this detector flags only rounds where
     the service failed to carry even the offered rate, and under-reports
     a small shortfall.

  3. `ready_to_warmed_gap_seconds` -- the Standard's own measurable, and
     the quantity the scaler was blind to. The newcomer's Ready instant to
     its measured `warmed` instant, computed the way
     `calibration/check-run.py` computes it and attributed to the pod by
     the same rule, so the two tools cannot disagree about a run.

WHAT THIS TOOL DOES NOT DO. It does not rank autoscalers, compare
autoscalers, or score one. There is one autoscaler in the whole experiment
and it is an instrument. It also decides nothing about what `warm` means:
every warm verdict it reads was made by `internal/warmjudge`, the one
implementation AD-24 allows, and this tool only reads the rows.

Usage:
  analyse-probe.py <run-dir> [...]   per-run report; a matrix section too
                                     once more than one run is given
  analyse-probe.py --json <run-dir>  the same report on stdout as JSON
  analyse-probe.py --out F <dirs>    write the whole report to F
  analyse-probe.py --settled-from N <dir>
                                     start the sample-derived figures N seconds
                                     after the step instead of reading the
                                     recorder's window out of run.json -- for a
                                     run recorded before run.json carried it

Exit status is non-zero when any run given is not a measurement, or when
the runs given are not comparable.
"""
import glob
import json
import os
import statistics
import sys

#: SHORTFALL_EPSILON is how far below the offered rate the aggregate served
#: rate has to fall before a second counts as a shortfall second.
#:
#: 0.05 is not a new tolerance invented here. It is the figure this project
#: already uses in both places it compares a delivered rate against an asked
#: one: `calibration/run-calibration.sh` and `trace-replay`'s own gate
#: refuse a run whose generator achieved under 0.95 of the offered rate,
#: and `thresholds/*.yaml`'s `ratePerCPUEpsilon` is 0.05 for the warm
#: judgement. Reusing it keeps one number in the project rather than a
#: second one that drifts.
#:
#: It is a named constant and pinned by a boundary case either side of it in
#: test_probe.py, because the epic-8 retrospective found exactly this kind
#: of floor passing a whole green suite at two different values (F-20).
SHORTFALL_EPSILON = 0.05

#: SERVED_LOAD_FLOOR is `calibration/check-run.py`'s rule 6, applied to the
#: SAME statistic it was calibrated on -- the sum over pods of each pod's
#: whole-run average rate (first-to-last `request_count` delta over
#: first-to-last elapsed time) over the offered rate -- but computed over
#: the MEASUREMENT WINDOW rather than the whole recording, because this
#: harness's recording deliberately opens before the measurement rate
#: starts.
#:
#: That restriction makes it a stricter reading of the same quantity, not a
#: different one: the window is one rate throughout. Its two documented
#: limits still travel with it: it separates a DEAD request path from a
#: live one, has no calibrated behaviour between 0.5 and 1.0, and a round
#: that could not be scraped contributes nothing to the sum.
SERVED_LOAD_FLOOR = 0.5

#: POST_LATCH_FLOOR is check-run.py's rule 5. `warm` latches for a pod's
#: lifetime (AD-24), so a pod that falls well below warm capacity after
#: latching was never warm -- the criterion was cleared by an excursion.
#: One retained calibration run passed every other rule and was still a
#: false latch, at 0.18 of the reference long afterwards.
POST_LATCH_FLOOR = 0.75

#: The provenance fields that MUST be identical across every run of the
#: matrix. If any of them differs, a difference between the arms is not
#: attributable to the preset, which is the entire claim -- so a mismatch
#: is a matrix-level FAIL rather than a note. `preset_sha256` is
#: deliberately absent: it is the one field that must DIFFER between arms
#: and agree within one.
HELD_IDENTICAL = (
    "profile_sha256",
    "values_sha256",
    # The apparatus file carries the CPU request the HPA divides by and the
    # liveness runway, so two arms that disagree on it are not running the
    # same instrument even if their HPA objects match.
    "apparatus_sha256",
    "thresholds_sha256",
    "offered_rate",
    "measurement_seconds",
    "pre_roll_seconds",
    "thresholds_window_seconds",
    "interval",
    "image",
    "image_digest",
    "cpu_request",
    "cpu_limit",
    "service",
)

#: The HPA settings a run is read against, compared across arms through
#: run.json's `hpa` object rather than through the rendered YAML: what
#: matters is the instrument that was LIVE, not the file that asked for it.
HELD_IDENTICAL_HPA = (
    "scale_target_ref",
    "min_replicas",
    "max_replicas",
    "target_cpu_utilization_percentage",
)

#: `warmjudge.MinWarmPodsForMedian`, restated here for the one rule this
#: tool enforces with it -- below two seeded reference pods the newcomer is
#: judged against the single-pod baseline, which Finding 5 measured as up
#: to 15.8% too high for a pod that shares the offered rate.
MIN_WARM_PODS_FOR_MEDIAN = 2


def _one(run, pattern, what):
    """The single file matching pattern, or a reason there is not one.

    More than one recording in one run directory is ambiguous and taking
    glob[0] picks one silently -- the rule check-run.py was bought by a
    re-run into an existing run id.
    """
    hits = sorted(glob.glob(os.path.join(run, pattern)))
    if not hits:
        return None, f"no {what} matching {pattern}"
    if len(hits) > 1:
        return None, f"{len(hits)} files match {pattern}: which recording this run is cannot be decided"
    return hits[0], None


def load(run):
    """Everything one run directory holds, or the reasons it cannot be read."""
    out = {"run": os.path.basename(run.rstrip("/")), "dir": run, "problems": []}

    events_path, err = _one(run, "scaleout-events-*.jsonl", "events file")
    if err:
        out["problems"].append(("artifacts", err))
    samples_path, err = _one(run, "scaleout-samples-*.jsonl", "samples file")
    if err:
        out["problems"].append(("artifacts", err))
    results_path, err = _one(run, "profile-result-*.json", "profile-runner results artifact")
    if err:
        # Not fatal on its own: the recorder's own series carries the three
        # figures. It costs the measurement stage's configured-vs-achieved
        # cross-check, which is reported as a missing check rather than
        # silently skipped.
        out["problems"].append(("results", err))

    meta_path = os.path.join(run, "run.json")
    if not os.path.exists(meta_path):
        out["problems"].append(("artifacts", "run.json is missing: the run has no provenance, so nothing may be quoted from it"))

    for key, path in (("events", events_path), ("samples", samples_path)):
        out[key] = []
        if not path:
            continue
        try:
            with open(path) as f:
                out[key] = [json.loads(l) for l in f if l.strip()]
        except ValueError as err:
            out["problems"].append(("artifacts", f"{os.path.basename(path)} is not valid JSONL ({err})"))
    for key, path in (("meta", meta_path if os.path.exists(meta_path) else None),
                      ("results", results_path)):
        out[key] = {}
        if not path:
            continue
        try:
            with open(path) as f:
                out[key] = json.load(f)
        except ValueError as err:
            # run.json is assembled by a shell heredoc interpolating kubectl
            # and curl reads, so an empty read makes it unparseable -- and
            # that is only discovered here, after the cluster run is spent.
            out["problems"].append(("artifacts", f"{os.path.basename(path)} is not valid JSON ({err}): the run cannot be read"))
    return out


def rounds(samples):
    """The sample rows grouped into recorder rounds, in order.

    Grouped on `round_index` when every row carries one (>= 1), which is
    what the recorder stamps since the epic-8 round-recovery work: a tick
    in which no pod was Ready writes no rows at all, and the gap in that
    sequence is the only trace it leaves -- a reader that cannot see it
    replays a different run. Falls back to the write-order rule (a round
    ends when a pod name repeats) for rows written before the field
    existed, and says which rule it used.
    """
    stamped = samples and all(int(r.get("round_index", 0) or 0) >= 1 for r in samples)
    groups = []
    if stamped:
        by_index = {}
        for r in samples:
            by_index.setdefault(int(r["round_index"]), []).append(r)
        groups = [by_index[i] for i in sorted(by_index)]
    else:
        current, seen = [], set()
        for r in samples:
            pod = r.get("pod")
            if pod in seen:
                groups.append(current)
                current, seen = [], set()
            seen.add(pod)
            current.append(r)
        if current:
            groups.append(current)

    out = []
    for group in groups:
        times = [float(r["seconds_since_start"]) for r in group if "seconds_since_start" in r]
        if not times:
            continue
        out.append({
            "index": int(group[0].get("round_index", 0) or 0),
            "t": sum(times) / len(times),
            "rows": group,
            "pods": tuple(sorted(r.get("pod", "") for r in group)),
            "errored": tuple(sorted(r.get("pod", "") for r in group if r.get("error"))),
        })
    out.sort(key=lambda r: r["t"])
    return out, ("round_index" if stamped else "write-order")


def round_seconds(round_list):
    """How many seconds each round stands for.

    A round is attributed the interval to the NEXT round, so a tick the
    recorder missed is carried by its predecessor rather than silently
    dropped from the total. The last round is given the median spacing,
    which is the only figure available for it.
    """
    if len(round_list) < 2:
        return [0.0] * len(round_list)
    deltas = [round_list[i + 1]["t"] - round_list[i]["t"] for i in range(len(round_list) - 1)]
    usable = [d for d in deltas if d > 0]
    typical = statistics.median(usable) if usable else 0.0
    return [d if d > 0 else typical for d in deltas] + [typical]


def in_window(round_list, from_seconds):
    """The rounds at or after `from_seconds`.

    The recording deliberately opens one pre-roll BEFORE the measurement
    rate, so the reference pods have a full window of history at a stable
    rate when the autoscaler fires. Those pre-roll rounds are a different
    offered rate and must not enter a figure quoted at the measurement
    rate -- and neither may the rounds whose own derivation window still
    straddles the step. See figure_start.
    """
    return [r for r in round_list if r["t"] >= from_seconds]


def figure_start(meta, override=None):
    """When the sample-derived figures may begin, and why.

    NOT simply the measurement stage's start. The recorder's `served_rate`,
    `cpu_cores` and `p95_latency_ms` are each derived over a TRAILING
    window -- the artifact's own `window`, 60s with the shipped thresholds
    -- so for the first window after the step to the measurement rate,
    every one of those figures still has part of the previous rung inside
    it. Measured on the first pilot: the aggregate windowed served rate
    read 300.0 req/s at the step and climbed smoothly from there, so a
    shortfall detector started at the step flags the whole first window in
    EVERY run of EVERY arm -- a constant offset dressed up as a
    measurement.

    So a sample-derived figure begins one window after the step, when the
    whole derivation window lies inside the measurement stage. The gap
    figure is unaffected: it comes from event rows, which are instants.

    `override` is `--settled-from`, for re-reading a run recorded before
    run.json carried `thresholds_window_seconds`. Returns (seconds, note);
    note is None when the figure start is fully determined by the run's own
    provenance.
    """
    pre_roll = float(meta.get("pre_roll_seconds") or 0.0)
    if override is not None:
        return pre_roll + float(override), (
            f"the figures start {override:g}s after the step because --settled-from said "
            f"so, not because the run recorded it")
    window = meta.get("thresholds_window_seconds")
    if window is None:
        return pre_roll, (
            "run.json records no thresholds_window_seconds, so the figures start AT the "
            "step to the measurement rate. The recorder derives served rate, CPU and p95 "
            "over a trailing window, so the first window's worth of those figures still "
            "has the previous rung inside it and reads low -- in every run of every arm "
            "alike. Re-read this run with --settled-from <window seconds> for a figure "
            "that does not include the straddle")
    return pre_roll + float(window), None


def served_figures(round_list, seconds, offered):
    """Figure 2: the aggregate served rate against the offered one.

    Per round, the sum of each pod's own windowed `served_rate`. The
    recorder writes -1 for "not derivable at this tick" and 0 for a
    measured zero (its own stated sentinel convention), so a round in
    which any Ready pod is unreadable or underivable is marked UNUSABLE
    rather than summed -- summing it would under-read the aggregate by one
    pod and manufacture a shortfall.
    """
    shortfall_seconds = 0.0
    shortfall_requests = 0.0
    unusable_seconds = 0.0
    usable = []
    series = []
    for rnd, secs in zip(round_list, seconds):
        rates = [float(r.get("served_rate", -1)) for r in rnd["rows"]]
        if rnd["errored"] or any(v < 0 for v in rates) or not rates:
            unusable_seconds += secs
            series.append({"t": rnd["t"], "served": None, "seconds": secs})
            continue
        total = sum(rates)
        usable.append(total)
        series.append({"t": rnd["t"], "served": total, "seconds": secs})
        if total < (1.0 - SHORTFALL_EPSILON) * offered:
            shortfall_seconds += secs
            shortfall_requests += (offered - total) * secs
    return {
        "shortfall_seconds": shortfall_seconds,
        "shortfall_requests": shortfall_requests,
        "unusable_seconds": unusable_seconds,
        "usable_rounds": len(usable),
        "epsilon": SHORTFALL_EPSILON,
        "offered_rate": offered,
        # The fan-out bias, measured rather than assumed. Taken over the
        # settled last third of the window so the scale-out transient does
        # not move it, falling back to the whole window when a run is too
        # short for a last third to exist.
        "fanout_ratio": (statistics.median(usable[2 * len(usable) // 3:] or usable) / offered
                         if usable and offered else None),
        "median_served_rate": statistics.median(usable) if usable else None,
        "min_served_rate": min(usable) if usable else None,
        "series": series,
    }


def slo_figures(round_list, seconds, threshold_ms):
    """Figure 1: time above the latency the application itself declares.

    A round counts when ANY pod's windowed p95 exceeds the threshold. The
    recorder writes -1 for a p95 it could not derive, which is not a fast
    response and must not be counted as one -- those rounds are unusable.
    """
    if threshold_ms is None:
        return {"threshold_ms": None, "violation_seconds": None,
                "reason": "the run records no declared SLO, so there is no threshold from the Metadata interface to read this against"}
    violation = 0.0
    unusable = 0.0
    worst = None
    violating_rounds = 0
    for rnd, secs in zip(round_list, seconds):
        p95s = [float(r.get("p95_latency_ms", -1)) for r in rnd["rows"]]
        readable = [v for v in p95s if v >= 0]
        if not readable or len(readable) != len(p95s):
            unusable += secs
            if not readable:
                continue
        top = max(readable)
        worst = top if worst is None else max(worst, top)
        if top > threshold_ms:
            violation += secs
            violating_rounds += 1
    return {
        "threshold_ms": threshold_ms,
        "threshold_source": "catalog's declared latency_p99_ms, read from the Metadata interface",
        "violation_seconds": violation,
        "violating_rounds": violating_rounds,
        "unusable_seconds": unusable,
        "worst_pod_p95_ms": worst,
        "statistic": "per-pod windowed p95 against a declared p99: a LOWER bound on declared-SLO violation time",
    }


def newcomer(events):
    """The one pod this run is about, by check-run.py's own rule.

    A newcomer is a MEASURED-warm pod that was not seeded as a reference
    and whose Ready instant falls inside the run. Filtering on `source` is
    necessary: a dialled pod also writes a `warmed` row with source
    `declared` when its configured ramp reaches capacity 1 -- the marker
    AD-24 requires BESIDE the measured verdict, never instead of it. A pod
    that predates the window has no observed warming transition, so its
    "gap" would be its age.
    """
    measured = [r for r in events if r.get("event") == "warmed" and r.get("source") == "measured"]
    declared = [r for r in events if r.get("event") == "warmed" and r.get("source") == "declared"]
    seeded = {r["pod"] for r in events if r.get("event") == "warm-at-start"}
    never = {r["pod"] for r in events if r.get("event") == "never-warmed"}
    ready = {r["pod"]: float(r["seconds_since_start"])
             for r in events if r.get("event") == "ready"}
    created = {r["pod"]: float(r["seconds_since_start"])
               for r in events if r.get("event") == "created"}
    cands = [r for r in measured
             if r["pod"] not in seeded and ready.get(r["pod"], -1.0) >= 0.0]
    return {"measured": measured, "declared": declared, "seeded": seeded,
            "never": never, "ready": ready, "created": created, "candidates": cands}


def gap_figures(events, samples):
    """Figure 3: the Ready-to-warmed gap, and whether the latch held.

    The gap is Ready -> warm FOR THAT POD, not the warmed row's
    `seconds_since_start`: that is measured from the run's start and
    carries the whole pre-roll as an offset. Getting this wrong overstated
    every figure in one calibration run set by the window length.
    """
    e = newcomer(events)
    out = {"seeded_pods": len(e["seeded"]),
           "declared_rows": len(e["declared"]),
           "newcomers": len(e["candidates"]),
           "gap_seconds": None, "authority": None, "pod": None,
           "ready_seconds": None, "created_to_ready_seconds": None,
           "declared_gap_seconds": None, "post_latch_min": None,
           "never_warmed_pods": sorted(e["never"])}
    if len(e["candidates"]) != 1:
        return out, e
    w = e["candidates"][0]
    pod = w["pod"]
    out["pod"] = pod
    out["authority"] = w.get("authority")
    out["ready_seconds"] = e["ready"][pod]
    out["gap_seconds"] = float(w["seconds_since_start"]) - e["ready"][pod]
    out["detail"] = w.get("detail", "")
    if pod in e["created"]:
        out["created_to_ready_seconds"] = e["ready"][pod] - e["created"][pod]
    # AD-24's report: the dial's own DECLARED marker beside the measured
    # verdict. Only the dialled arm has these, and the size and sign of the
    # difference is the dial's own claim against the measurement -- which
    # is the sole authority.
    mine = [r for r in e["declared"] if r["pod"] == pod]
    if mine:
        out["declared_gap_seconds"] = float(mine[0]["seconds_since_start"]) - e["ready"][pod]

    # Did the latch HOLD? Computed from the same per-tick ratio
    # check-run.py's rule 5 uses, uncapped, because only the minimum is a
    # quality signal: capping the ratios at 1.0 before a median made 13 of
    # 16 citable runs read exactly 1.00, an artifact five documents then
    # quoted as evidence.
    ticks = {}
    for r in samples:
        if float(r.get("served_rate_per_cpu", -1)) > 0:
            ticks.setdefault(r["ts"], {})[r["pod"]] = float(r["served_rate_per_cpu"])
    after = []
    for row in samples:
        if row.get("pod") != pod:
            continue
        if float(row.get("seconds_since_start", -1)) < float(w["seconds_since_start"]):
            continue
        at_tick = ticks.get(row["ts"], {})
        ref = [v for p, v in at_tick.items() if p in e["seeded"]]
        if pod in at_tick and len(ref) >= MIN_WARM_PODS_FOR_MEDIAN:
            after.append(at_tick[pod] / statistics.median(ref))
    out["post_latch_min"] = min(after) if after else None
    out["post_latch_samples"] = len(after)
    return out, e


def served_load_rule(round_list, offered):
    """check-run.py's rule 6 over the measurement window.

    The sum over pods of each pod's whole-window average rate -- its
    first-to-last `request_count` delta over its first-to-last elapsed
    time -- divided by the offered rate. It is what separates a DEAD
    request path from a live one, and it is NOT `achieved_rate`: that
    figure is the generator's open-loop send rate and read 199.96/200
    while a service served 0.2 req/s.
    """
    per_pod = {}
    for rnd in round_list:
        for r in rnd["rows"]:
            if r.get("error") or "request_count" not in r:
                continue
            per_pod.setdefault(r["pod"], []).append(
                (float(r["seconds_since_start"]), float(r["request_count"])))
    total = 0.0
    for v in per_pod.values():
        v.sort()
        if len(v) > 1 and v[-1][0] > v[0][0]:
            total += (v[-1][1] - v[0][1]) / (v[-1][0] - v[0][0])
    return total, (total / offered if offered else None)


def measurement_stage(meta, results):
    """The profile-runner stage this run's figures are quoted at.

    By INDEX, which run-probe.sh records in run.json, rather than by
    guessing which stage was the measurement from its duration or rate: a
    probe profile holds the same rate for the measurement and the drain, so
    any inference would have two candidates.
    """
    stages = results.get("stages") or []
    idx = meta.get("measurement_stage_index")
    if not isinstance(idx, int) or idx < 1 or idx > len(stages):
        return None, (f"run.json names measurement stage {idx!r}, which is not one of the "
                      f"{len(stages)} stage(s) the results artifact records")
    stage = stages[idx - 1]
    for field in ("configured_rate", "achieved_rate"):
        if stage.get(field) is None:
            return None, f"the measurement stage records no {field}"
    return stage, None


def admit(data, fig):
    """The admission rules. Every FAIL means the run is not a measurement.

    Each rule is here because the I/O matrix names the state it catches,
    or because `calibration/check-run.py` was bought it by a run that
    looked fine and was not.
    """
    out = []
    meta = data["meta"]
    for name, err in data["problems"]:
        out.append(("FAIL" if name == "artifacts" else "INFO", name, err))
    if not meta:
        return out

    # The script's own refusals, carried forward by name rather than
    # re-derived. A refused run keeps its artifacts as evidence; it is not
    # a measurement.
    if meta.get("refusal"):
        out.append(("FAIL", "refused", f"run-probe.sh refused this run: {meta['refusal']}"))
    if meta.get("reset_skipped"):
        out.append(("FAIL", "reset", "this run skipped its closing episode reset (--no-reset), so it is a pilot: the next repeat did not start from a declared baseline and this run may not be pooled with ones that did"))

    # The marker, demonstrated in-run rather than assumed. A run during
    # which an operator scale() would have SUCCEEDED has a replica series
    # that is not the autoscaler's alone.
    if meta.get("operator_scale_refused") is not True:
        out.append(("FAIL", "autoscaler-owned", f"the in-run operator scale() was not shown to be refused 409 autoscaler_owned (operator_scale_refused = {meta.get('operator_scale_refused')!r}): the replica series cannot be attributed to the autoscaler alone"))
    else:
        out.append(("PASS", "autoscaler-owned", f"an operator scale() was refused 409 autoscaler_owned mid-window; replicas unchanged at {meta.get('replicas_after_operator_scale')}"))

    # An ABSENT restart count is not a count of zero -- the rule
    # check-run.py was bought by three runs that predate the field.
    for k in ("restarts_before_record", "restarts_after_record"):
        if meta.get(k) is None:
            out.append(("FAIL", "restarts", f"{k} is not recorded: an absent restart count is not a count of zero"))
        elif meta[k] != 0:
            out.append(("FAIL", "restarts", f"{k} = {meta[k]}: a restart resets every counter the sampler reads, so the series is not one continuous measurement"))
    for k in ("recorder_exit", "runner_exit"):
        if meta.get(k) is None:
            out.append(("FAIL", "exits", f"{k} is not recorded, so the run cannot be shown to have completed"))
        elif meta[k] != 0:
            out.append(("FAIL", "exits", f"{k} = {meta[k]}"))

    # The instrument. Absent, it is not a run with a flat replica count --
    # it is a run with no instrument, indistinguishable afterwards from an
    # autoscaler that correctly decided to do nothing.
    hpa = meta.get("hpa") or {}
    if not hpa.get("name"):
        out.append(("FAIL", "hpa", "run.json records no HPA: the instrument this probe measures through was not present"))
    elif (hpa.get("min_replicas") or 0) < MIN_WARM_PODS_FOR_MEDIAN:
        out.append(("FAIL", "hpa", f"the HPA's minReplicas was {hpa.get('min_replicas')}: below warmjudge's MinWarmPodsForMedian={MIN_WARM_PODS_FOR_MEDIAN} the newcomer is judged against the single-pod baseline and the AuthorityBaseline confound returns silently (Finding 5)"))
    else:
        out.append(("PASS", "hpa", f"{hpa.get('scale_target_ref')} on CPU at {hpa.get('target_cpu_utilization_percentage')}%, bounds {hpa.get('min_replicas')}-{hpa.get('max_replicas')}"))

    # The two warm reference pods the median authority needs.
    gap = fig["gap"]
    if gap["seeded_pods"] < MIN_WARM_PODS_FOR_MEDIAN:
        out.append(("FAIL", "seeding", f"{gap['seeded_pods']} pod(s) were warm at the start of the window, want {MIN_WARM_PODS_FOR_MEDIAN}: with fewer, the newcomer is judged against the single-pod warmBaseline, which Finding 5 measured as up to 15.8% too high for a pod sharing the offered rate -- so the gap would be the moment a noise excursion cleared a bar the pod cannot hold, not the moment it warmed"))
    else:
        out.append(("PASS", "seeding", f"{gap['seeded_pods']} warm reference pods before the first scale"))

    # The scale itself. An HPA that never scaled is a DATUM, not an error:
    # it is what the arm produced, and section 6 has to be able to report
    # it. So this is INFO either way, and only the figures that need a
    # newcomer go missing.
    if gap["newcomers"] == 0:
        out.append(("INFO", "hpa scaled", "the HPA never produced a measured-warm newcomer: either it did not scale (CPU stayed under target for the whole run) or the pod it added never latched warm inside the window. This is a datum about the arm, not a failed run -- but it contributes no Ready-to-warmed gap"))
    elif gap["newcomers"] > 1:
        out.append(("FAIL", "newcomer", f"{gap['newcomers']} pods were measured warm inside the window: with maxReplicas-minReplicas = 1 a run adds one pod, so no single gap can be attributed"))
    else:
        if gap["authority"] != "median-warm-pod":
            out.append(("FAIL", "authority", f"the newcomer latched under {gap['authority']!r}, not median-warm-pod: the authority is per-round, so if a reference pod was unscrapable in precisely the latching round the judge fell back to the stored baseline and the gap is confounded (Finding 6)"))
        else:
            out.append(("PASS", "authority", "median-warm-pod"))
        if "held for" not in gap.get("detail", ""):
            out.append(("FAIL", "sustained", "the warmed row does not state a sustained streak: it latched on a single round (Findings 10, 12)"))
        else:
            out.append(("PASS", "sustained", gap["detail"].split(";")[0].split(", ")[-1]))
        if gap["post_latch_min"] is None:
            out.append(("INFO", "post-latch hold", "no comparable samples after the latch: the window ended at it, so the latch is unconfirmed"))
        elif gap["post_latch_min"] < POST_LATCH_FLOOR:
            out.append(("FAIL", "post-latch hold", f"the pod fell to {gap['post_latch_min']:.2f} of the reference after latching warm for life: the criterion was cleared by an excursion, not by warming (Finding 10)"))
        else:
            out.append(("PASS", "post-latch hold", f"stayed at >= {gap['post_latch_min']:.2f} of the reference over {gap['post_latch_samples']} samples after the latch (uncapped; only the minimum is a quality signal)"))
    if gap["seeded_pods"] and gap["never_warmed_pods"]:
        contradiction = sorted(set(gap["never_warmed_pods"]))
        out.append(("INFO", "never-warmed", f"{len(contradiction)} pod(s) ended the window still ready-warming: {contradiction}"))

    # The rate. A run whose generator never reached the rate is not a run
    # at that rate, and a figure from it names a load that never happened.
    offered = meta.get("offered_rate")
    achieved = meta.get("achieved_rate_at_settle")
    if not offered:
        out.append(("FAIL", "rate", "run.json records no offered rate, so nothing can be compared to it"))
    elif achieved is None:
        out.append(("FAIL", "rate", "run.json records no achieved rate at the settle, so the run cannot be shown to have happened at its offered rate"))
    elif achieved < (1.0 - SHORTFALL_EPSILON) * offered:
        out.append(("FAIL", "rate", f"the generator achieved {achieved:.1f} of {offered} req/s at the settle"))
    else:
        out.append(("PASS", "rate", f"the generator achieved {achieved:.1f} of {offered} req/s at the settle"))
    stage = fig.get("stage")
    if stage:
        cfg, ach = stage["configured_rate"], stage["achieved_rate"]
        if cfg != offered:
            out.append(("FAIL", "stage", f"the measurement stage was configured at {cfg} req/s but run.json claims {offered}: the run and the profile disagree about the load"))
        elif ach < (1.0 - SHORTFALL_EPSILON) * cfg:
            out.append(("FAIL", "stage", f"over the whole measurement stage the generator achieved {ach:.1f} of {cfg} req/s"))
        else:
            out.append(("PASS", "stage", f"over the whole measurement stage the generator achieved {ach:.1f} of {cfg} req/s"))
    elif fig.get("stage_problem"):
        out.append(("INFO", "stage", f"the measurement stage's own achieved rate could not be cross-checked: {fig['stage_problem']}"))

    # The request path actually carried the load. Rule 6's own case: a
    # generator reporting success while the service was down.
    total, share = fig["served_load"]
    if share is None:
        out.append(("FAIL", "served load", "no offered rate, so the load carried cannot be compared to the load asked for"))
    elif share < SERVED_LOAD_FLOOR:
        out.append(("FAIL", "served load", f"the pods served {total:.1f} req/s against {offered} offered ({share:.3f} of it) over the measurement window: the service did not carry the load, so nothing here is a measurement of it at {offered} req/s"))
    else:
        out.append(("PASS", "served load", f"the pods served {total:.1f} req/s against {offered} offered ({share:.3f} of it) over the measurement window"))

    # Enough window to have measured anything. The recorder's own window is
    # the longest smoothing applied to the reference, so a measurement
    # window shorter than one is not a measurement.
    if fig["window_rounds"] < 2:
        out.append(("FAIL", "window", f"{fig['window_rounds']} round(s) fall inside the measurement window: there is no series to read"))
    else:
        out.append(("INFO", "window", f"{fig['window_rounds']} rounds over {fig['window_seconds']:.0f}s from t={fig['starts_at_seconds']:.0f}s, grouped by {fig['grouping']}"))
    if fig["start_note"]:
        out.append(("INFO", "figure start", fig["start_note"]))
    return out


def analyse(run, settled_from=None):
    """One run: its three figures, its admission rows, its provenance."""
    data = load(run)
    meta = data["meta"]
    samples, events = data["samples"], data["events"]
    offered = float(meta.get("offered_rate") or 0.0)
    starts_at, start_note = figure_start(meta, settled_from)

    all_rounds, grouping = rounds(samples)
    window = in_window(all_rounds, starts_at)
    secs = round_seconds(window)

    slo = (meta.get("declared_slo") or {})
    threshold = slo.get("latency_p99_ms")
    gap, _ = gap_figures(events, samples)
    stage, stage_problem = (None, "no results artifact")
    if data["results"]:
        stage, stage_problem = measurement_stage(meta, data["results"])

    fig = {
        "slo": slo_figures(window, secs, threshold),
        "served": served_figures(window, secs, offered),
        "gap": gap,
        "served_load": served_load_rule(window, offered),
        "window_rounds": len(window),
        "window_seconds": sum(secs),
        "grouping": grouping,
        "starts_at_seconds": starts_at,
        "start_note": start_note,
        "stage": stage,
        "stage_problem": stage_problem,
    }
    rows = admit(data, fig)
    report = {
        "run": data["run"],
        "arm": meta.get("arm"),
        "repeat": meta.get("repeat"),
        "is_measurement": not any(lvl == "FAIL" for lvl, _, _ in rows),
        "declared_slo_violation_seconds": fig["slo"]["violation_seconds"],
        "served_rate_shortfall_seconds": fig["served"]["shortfall_seconds"],
        "served_rate_shortfall_requests": fig["served"]["shortfall_requests"],
        "ready_to_warmed_gap_seconds": gap["gap_seconds"],
        "hpa_scaled": gap["newcomers"] == 1,
        "figures": {k: fig[k] for k in ("slo", "served", "gap")},
        "served_load_share": fig["served_load"][1],
        "window": {"rounds": fig["window_rounds"], "seconds": fig["window_seconds"],
                   "grouping": grouping, "starts_at_seconds": starts_at,
                   "start_note": start_note},
        "measurement_stage": stage,
        "provenance": {k: meta.get(k) for k in HELD_IDENTICAL + ("arm", "preset_file", "preset_sha256", "run_id", "started_at", "ended_at", "conditions")},
        "hpa": meta.get("hpa"),
        "rows": [{"level": l, "rule": n, "detail": d} for l, n, d in rows],
    }
    # The per-round series is large and is the raw material, not the
    # figure: dropped from the report so report.json stays readable, since
    # the JSONL it came from is retained in full beside it.
    report["figures"]["served"] = {k: v for k, v in fig["served"].items() if k != "series"}
    return report, rows


def matrix(reports):
    """The arms, aggregated -- and the check that they are comparable.

    Nothing is pooled before this: a run that failed a rule is EXCLUDED by
    name with its reason, because a quietly dropped repeat is how a figure
    stops being reproducible. Deriving by "whichever runs are in the
    directory" is the mistake `calibration/runs/citable.txt` exists to
    prevent.
    """
    # `comparability` holds the HARD findings -- each one means a
    # difference between the arms is not attributable to the preset, so it
    # clears `comparable` and fails the exit status. `notes` holds the soft
    # ones (too few repeats, only one arm), which are loud but do not make
    # the runs incomparable: a pilot or a half-finished matrix must still
    # be analysable.
    out = {"arms": {}, "excluded": [], "comparability": [], "notes": [], "comparable": True}
    admitted = []
    for rep in reports:
        if rep["is_measurement"]:
            admitted.append(rep)
            continue
        why = [r["detail"] for r in rep["rows"] if r["level"] == "FAIL"]
        out["excluded"].append({"run": rep["run"], "arm": rep["arm"], "reasons": why})

    for rep in admitted:
        arm = out["arms"].setdefault(rep["arm"], {
            "runs": [], "preset_sha256": set(),
            "declared_slo_violation_seconds": [],
            "served_rate_shortfall_seconds": [],
            "ready_to_warmed_gap_seconds": [],
            "runs_without_a_scale": [],
        })
        arm["runs"].append(rep["run"])
        arm["preset_sha256"].add(rep["provenance"].get("preset_sha256"))
        for key in ("declared_slo_violation_seconds", "served_rate_shortfall_seconds",
                    "ready_to_warmed_gap_seconds"):
            if rep[key] is not None:
                arm[key].append(rep[key])
        if not rep["hpa_scaled"]:
            arm["runs_without_a_scale"].append(rep["run"])

    for name, arm in out["arms"].items():
        arm["preset_sha256"] = sorted(s for s in arm["preset_sha256"] if s)
        arm["repeats"] = len(arm["runs"])
        for key in ("declared_slo_violation_seconds", "served_rate_shortfall_seconds",
                    "ready_to_warmed_gap_seconds"):
            vals = arm[key]
            arm[key] = {
                "n": len(vals), "values": vals,
                "mean": statistics.mean(vals) if vals else None,
                "median": statistics.median(vals) if vals else None,
                "min": min(vals) if vals else None,
                "max": max(vals) if vals else None,
                # The range, reported rather than a standard deviation: a
                # JIT runtime's warm-up does not warm consistently
                # (Barrett et al., OOPSLA 2017), and with three to five
                # repeats a spread is bounded, not characterised.
                "range": (max(vals) - min(vals)) if len(vals) > 1 else None,
            }
        if len(arm["preset_sha256"]) > 1:
            out["comparability"].append(f"arm {name!r} pooled runs under {len(arm['preset_sha256'])} different preset files: its repeats are not repeats of one treatment")
            out["comparable"] = False

    # Everything except the preset held identical, checked across arms.
    for field in HELD_IDENTICAL:
        seen = sorted({json.dumps(r["provenance"].get(field), sort_keys=True) for r in admitted})
        if len(seen) > 1:
            out["comparability"].append(f"{field} differs across the admitted runs ({', '.join(seen)}): a difference between the arms is not attributable to the preset")
            out["comparable"] = False
    for field in HELD_IDENTICAL_HPA:
        seen = sorted({json.dumps((r.get("hpa") or {}).get(field), sort_keys=True) for r in admitted})
        if len(seen) > 1:
            out["comparability"].append(f"the live HPA's {field} differs across the admitted runs ({', '.join(seen)}): the instrument was not the same in both arms")
            out["comparable"] = False
    # And the preset must actually differ BETWEEN arms, or the two arms are
    # one arm run twice.
    presets = {name: tuple(arm["preset_sha256"]) for name, arm in out["arms"].items()}
    if len(presets) > 1 and len(set(presets.values())) == 1:
        out["comparability"].append(f"every arm ran the same preset ({sorted(set(presets.values()))}): there is no treatment to attribute a difference to")
        out["comparable"] = False
    if len(out["arms"]) < 2:
        out["notes"].append(f"only {len(out['arms'])} arm(s) admitted at least one run: section 6's claim needs both")
    for name, arm in sorted(out["arms"].items()):
        if arm["repeats"] < 3:
            out["notes"].append(f"arm {name!r} has {arm['repeats']} admitted repeat(s), below the >= 3 the figure is quoted over")
    return out


def _fmt(value, unit="s"):
    if value is None:
        return "n/a"
    return f"{value:.2f}{unit}"


def print_run(report, rows):
    print(f"== {report['run']}  (arm {report['arm']!r}, repeat {report['repeat']})")
    for level, name, detail in rows:
        print(f"   [{level:<4}] {name}: {detail}")
    slo, served, gap = (report["figures"][k] for k in ("slo", "served", "gap"))
    if slo["threshold_ms"] is None:
        print(f"   -- declared-SLO violation: not computed -- {slo['reason']}")
    else:
        print(f"   -- declared-SLO violation: {_fmt(slo['violation_seconds'])} above the "
              f"declared {slo['threshold_ms']:.0f}ms (worst pod p95 "
              f"{_fmt(slo.get('worst_pod_p95_ms'), 'ms')}); "
              f"{_fmt(slo.get('unusable_seconds'))} of the window had an underivable p95")
    line = (f"   -- served-rate shortfall: {_fmt(served['shortfall_seconds'])} below "
            f"{(1 - served['epsilon']) * served['offered_rate']:.0f} req/s "
            f"({served['shortfall_requests']:.0f} requests unserved); "
            f"{_fmt(served['unusable_seconds'])} of the window was underivable")
    if served.get("fanout_ratio") is not None:
        line += (f"; median served {_fmt(served['median_served_rate'], ' req/s')}, "
                 f"min {_fmt(served['min_served_rate'], ' req/s')}, fan-out ratio "
                 f"{served['fanout_ratio']:.3f} (catalog serves this many requests per "
                 f"offered one, so the detector is conservative by that much)")
    else:
        line += "; no round was usable, so there is no served-rate figure"
    print(line)
    if gap["gap_seconds"] is None:
        print("   -- Ready-to-warmed gap: none (no measured-warm newcomer in this run)")
    else:
        extra = ""
        if gap.get("declared_gap_seconds") is not None:
            d, m = gap["declared_gap_seconds"], gap["gap_seconds"]
            extra = (f"; the dial DECLARED warm at Ready+{d:.2f}s, so the declaration is "
                     f"{'optimistic' if d < m else 'pessimistic'} by {abs(m - d):.2f}s "
                     f"(AD-24: the measurement is the sole authority)")
        print(f"   -- Ready-to-warmed gap: {_fmt(gap['gap_seconds'])} for {gap['pod']} "
              f"(Ready +{gap['ready_seconds']:.2f}s from the recording's start, "
              f"created-to-Ready {_fmt(gap.get('created_to_ready_seconds'))}){extra}")
    print()


def print_matrix(m):
    print("== matrix")
    for name in sorted(m["arms"]):
        arm = m["arms"][name]
        print(f"   arm {name!r}: {arm['repeats']} admitted repeat(s) {sorted(arm['runs'])}")
        for key, label in (("declared_slo_violation_seconds", "declared-SLO violation"),
                           ("served_rate_shortfall_seconds", "served-rate shortfall"),
                           ("ready_to_warmed_gap_seconds", "Ready-to-warmed gap")):
            f = arm[key]
            print(f"      {label:<22} n={f['n']} mean {_fmt(f['mean'])} median {_fmt(f['median'])} "
                  f"min {_fmt(f['min'])} max {_fmt(f['max'])} range {_fmt(f['range'])}")
        if arm["runs_without_a_scale"]:
            print(f"      the HPA produced no measured-warm newcomer in {sorted(arm['runs_without_a_scale'])} "
                  f"-- a datum about this arm, carried here rather than dropped")
    for run in m["excluded"]:
        print(f"   EXCLUDED {run['run']} (arm {run['arm']!r}): {'; '.join(run['reasons'])}")
    for note in m["comparability"]:
        print(f"   [FAIL] comparability: {note}")
    for note in m["notes"]:
        print(f"   [WARN] matrix: {note}")
    if m["comparable"]:
        print("   [PASS] comparability: profile, offered rate, HPA settings, image digest, probe runway "
              "and thresholds are identical across every admitted run; only the preset differs")
    print()


def main(argv):
    as_json = False
    out_path = None
    settled_from = None
    dirs = []
    i = 0
    while i < len(argv):
        if argv[i] == "--json":
            as_json = True
        elif argv[i] == "--out":
            i += 1
            if i >= len(argv):
                print("analyse-probe: --out needs a path", file=sys.stderr)
                return 2
            out_path = argv[i]
        elif argv[i] == "--settled-from":
            i += 1
            try:
                settled_from = float(argv[i])
            except (IndexError, ValueError):
                print("analyse-probe: --settled-from needs a number of seconds "
                      "(the recorder's own window, for a run whose run.json predates "
                      "thresholds_window_seconds)", file=sys.stderr)
                return 2
        elif argv[i].startswith("--"):
            print(f"analyse-probe: unknown option {argv[i]}", file=sys.stderr)
            return 2
        else:
            dirs.append(argv[i])
        i += 1
    if not dirs:
        print("usage: analyse-probe.py [--json] [--out FILE] [--settled-from SECONDS] "
              "<run-dir> [...]", file=sys.stderr)
        return 2

    reports, all_rows = [], []
    for d in dirs:
        report, rows = analyse(d, settled_from)
        reports.append(report)
        all_rows.append(rows)
        # Written beside the run it describes, always: the figures have to
        # live with their raw material, not only in a terminal.
        try:
            with open(os.path.join(d, "report.json"), "w") as f:
                json.dump(report, f, indent=2, sort_keys=True)
        except OSError as err:
            print(f"analyse-probe: warning: could not write {d}/report.json: {err}", file=sys.stderr)

    m = matrix(reports)
    whole = {"runs": reports, "matrix": m}
    if as_json:
        print(json.dumps(whole, indent=2, sort_keys=True))
    else:
        for report, rows in zip(reports, all_rows):
            print_run(report, rows)
        if len(reports) > 1:
            print_matrix(m)
    if out_path:
        with open(out_path, "w") as f:
            json.dump(whole, f, indent=2, sort_keys=True)
        print(f"analyse-probe: wrote {out_path}", file=sys.stderr)

    bad = sum(1 for r in reports if not r["is_measurement"])
    if bad:
        print(f"VERDICT: {bad} of {len(reports)} run(s) are NOT measurements", file=sys.stderr)
        return 1
    if len(reports) > 1 and not m["comparable"]:
        print("VERDICT: the runs are measurements but are NOT comparable, so no difference "
              "between the arms is attributable to the preset", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
