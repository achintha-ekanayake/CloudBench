#!/usr/bin/env python3
"""check-run.py -- accept or reject one calibration run, Story 7 (CAP-8).

Every rule here was bought with a run that looked fine and was not. A run
is a measurement only if all of them hold, and the point of a script is
that the same checks are applied to every run instead of whichever ones
the reader remembered.

Usage: check-run.py <run-dir> [...]
"""
import json
import glob
import os
import statistics
import sys


def load(run):
    ev = glob.glob(os.path.join(run, "scaleout-events-*.jsonl"))
    sa = glob.glob(os.path.join(run, "scaleout-samples-*.jsonl"))
    rj = os.path.join(run, "run.json")
    if not ev or not sa or not os.path.exists(rj):
        return None, None, None
    events = [json.loads(l) for l in open(ev[0]) if l.strip()]
    samples = [json.loads(l) for l in open(sa[0]) if l.strip()]
    return events, samples, json.load(open(rj))


def check(run):
    events, samples, meta = load(run)
    if events is None:
        return [("FAIL", "artifacts", "events, samples or run.json missing")]

    out = []
    # Filtered on `source`, which is NOT optional here. A dialled pod also
    # emits a `warmed` row with source `declared` when its configured ramps
    # reach capacity 1 -- the marker AD-24 requires be reported beside the
    # measured verdict, never instead of it. This list used to take every
    # `warmed` row and relied on the measured one happening to be written
    # first; that held only because the dial flushes its rows at close-out
    # (Finding 21).
    newcomers = [r for r in events if r["event"] == "warmed" and r.get("source") == "measured"]
    declared = [r for r in events if r["event"] == "warmed" and r.get("source") == "declared"]
    seeded = {r["pod"] for r in events if r["event"] == "warm-at-start"}
    never = {r["pod"] for r in events if r["event"] == "never-warmed"}

    # 1. the reference must have been the live median, not the stored baseline
    if not newcomers:
        out.append(("FAIL", "warmed", "no pod was MEASURED warm: the run is too short, or the newcomer never held the criterion" + (f" ({len(declared)} declared row(s) present -- the dial's own claim, which is not a measurement)" if declared else "")))
    else:
        w = newcomers[0]
        auth = w.get("authority")
        if auth != "median-warm-pod":
            out.append(("FAIL", "authority", f"newcomer latched under {auth!r}, not median-warm-pod (Finding 6)"))
        else:
            out.append(("PASS", "authority", f"median-warm-pod, reference {w.get('ref_served_rate_per_cpu', 0):.1f}"))
        if "held for" not in w.get("detail", ""):
            out.append(("FAIL", "sustained", "the warmed row does not state a sustained streak: it latched on a single round (Findings 10, 12)"))
        else:
            out.append(("PASS", "sustained", w["detail"].split(";")[0].split(", ")[-1]))
        # The gap is Ready -> warm FOR THAT POD, not the warmed row's
        # seconds_since_start: that is measured from the run's start, and
        # since the scale is held until the reference has a full window it
        # carries the whole window as an offset. Getting this wrong
        # overstated every figure in this run set by the window length.
        ready = {r["pod"]: r["seconds_since_start"] for r in events if r["event"] == "ready"}
        if w["pod"] in ready:
            gap = w["seconds_since_start"] - ready[w["pod"]]
            out.append(("INFO", "gap", f"Ready-to-warmed {gap:.2f}s for {w['pod'][-5:]} (Ready +{ready[w['pod']]:.2f}s, warm +{w['seconds_since_start']:.2f}s from run start)"))
        else:
            out.append(("FAIL", "gap", f"no ready event for the warmed pod {w['pod']}, so no gap can be computed"))

    # 1b. AD-24's report: the declared marker BESIDE the measured verdict.
    #     Only a dial-on run has these, and the whole point of the dial-on
    #     validation run is the size and sign of this difference.
    if newcomers and declared:
        w0 = newcomers[0]
        ready_all = {r["pod"]: r["seconds_since_start"] for r in events if r["event"] == "ready"}
        mine = [r for r in declared if r["pod"] == w0["pod"]]
        if mine and w0["pod"] in ready_all:
            d = mine[0]["seconds_since_start"] - ready_all[w0["pod"]]
            m = w0["seconds_since_start"] - ready_all[w0["pod"]]
            sign = "optimistic" if d < m else "pessimistic"
            out.append(("INFO", "declared vs measured", f"the dial declared warm at Ready+{d:.2f}s, measurement at Ready+{m:.2f}s: the declaration is {sign} by {abs(m - d):.2f}s (AD-24: measurement is the sole authority)"))
        else:
            out.append(("INFO", "declared vs measured", f"{len(declared)} declared row(s), none for the measured newcomer {w0['pod'][-5:]}"))

    # 2. the reference pods must be seeded and must not also be reported never-warmed
    if len(seeded) < 2:
        out.append(("FAIL", "seeding", f"{len(seeded)} pod(s) seeded as warm-at-start, want 2 for median authority"))
    else:
        out.append(("PASS", "seeding", f"{len(seeded)} reference pods warm-at-start"))
    if seeded & never:
        out.append(("FAIL", "contradiction", f"pods both warm-at-start and never-warmed: {sorted(seeded & never)} (Finding 8)"))

    # 3. conditions: the generator held the rate and nothing restarted
    # The achieved rate lives inside the recorded workload status envelope,
    # not as a top-level key: read it from there rather than silently
    # skipping the check, which is what a .get() on a guessed key would do.
    offered = meta.get("offered_rate")
    status = meta.get("workload_status_before") or {}
    if isinstance(status, str):
        try:
            status = json.loads(status)
        except ValueError:
            status = {}
    rate = status.get("achieved_rate")
    if rate is None:
        out.append(("FAIL", "rate", "run.json records no achieved rate, so the run cannot be shown to have happened at its offered rate"))
    elif offered and rate < 0.95 * offered:
        out.append(("FAIL", "rate", f"achieved {rate:.1f} of {offered} req/s"))
    else:
        out.append(("PASS", "rate", f"achieved {rate:.1f} of {offered} req/s"))
    for k in ("restarts_before_record", "restarts_after_record"):
        if meta.get(k, 0) != 0:
            out.append(("FAIL", "restarts", f"{k} = {meta[k]}: a restart resets the counters the sampler reads (Finding 2)"))

    # 4. the reference's own stability over the judged part of the run,
    #    which is what the window was chosen to deliver
    series = {}
    for r in samples:
        if "request_count" not in r or r.get("error"):
            continue
        series.setdefault(r["pod"], []).append((r["seconds_since_start"], r["request_count"], r["cpu_seconds"]))
    for p in series:
        series[p].sort()
    refs = [p for p in series if p in seeded]
    if len(refs) >= 2:
        vals = []
        for t in range(0, int(max(x[0] for p in refs for x in series[p])) + 1):
            per = []
            for p in refs:
                cur = [x for x in series[p] if x[0] <= t + 0.01]
                if len(cur) < 2:
                    continue
                latest = cur[-1]
                older = [x for x in cur if latest[0] - x[0] <= 1e9]
                e = older[0]
                if latest[0] - e[0] > 0 and latest[2] - e[2] > 0:
                    per.append((latest[1] - e[1]) / (latest[2] - e[2]))
            if len(per) == len(refs):
                vals.append(statistics.median(per))
        if len(vals) > 5:
            spread = 100 * (max(vals) - min(vals)) / statistics.median(vals)
            out.append(("INFO", "reference spread", f"{spread:.1f}% over the run (cumulative, not windowed)"))

    # 5. the latch HELD -- Finding 10's own test, which that false latch
    #    would have failed and every acceptance rule above passed. `warm`
    #    latches for a pod's lifetime (AD-24), so a pod that falls back
    #    well below warm capacity after latching was never warm: the
    #    criterion was cleared by an excursion. Checked here rather than
    #    left to a reader, because the eye that spots it is exactly the
    #    one a script is meant to replace.
    if w is not None and len(seeded) >= 2:
        ticks = {}
        for r in samples:
            if r.get("served_rate_per_cpu", -1) > 0:
                ticks.setdefault(r["ts"], {})[r["pod"]] = r["served_rate_per_cpu"]
        after = []
        for ts in sorted(ticks):
            at_tick = ticks[ts]
            ref = [v for p, v in at_tick.items() if p in seeded]
            if w["pod"] in at_tick and len(ref) >= 2:
                for r in samples:
                    if r["ts"] == ts and r["pod"] == w["pod"]:
                        if r["seconds_since_start"] >= w["seconds_since_start"]:
                            after.append(min(at_tick[w["pod"]] / statistics.median(ref), 1.0))
                        break
        if not after:
            out.append(("INFO", "post-latch hold", "no samples after the latch: the run ended at it, so the latch is unconfirmed"))
        elif min(after) < 0.75:
            out.append(("FAIL", "post-latch hold", f"the pod fell to {min(after):.2f} of the reference after latching warm for life: the criterion was cleared by an excursion, not by warming (Finding 10)"))
        else:
            out.append(("PASS", "post-latch hold", f"stayed at >= {min(after):.2f} of the reference over {len(after)} samples after the latch (median {statistics.median(after):.2f})"))

    # 6. the service actually CARRIED the load it was offered.
    #
    # Bought with 20261028T205446Z-go-scale-r1, where three dialled
    # services on one request path at capacity 0.11 left the newcomer
    # serving 85 requests in 25 minutes -- and rule 3 above passed it at
    # "199.96 of 200 req/s", because run.json's achieved_rate is the
    # generator's OPEN-LOOP SEND rate, not successful responses. The
    # generator reported success while the service was down. Nothing here
    # tested the one thing that would have caught it, so this does: sum
    # each pod's own served rate over its own span and compare the total
    # against the offered rate.
    #
    # The floor is 0.5, set from the data rather than picked: the sixteen
    # citable runs land between 1.053 and 1.116 (above 1 because a
    # frontend request fans out to catalog), the collapsed run at 0.001.
    # That leaves ~500x of margin below the lowest sound run and ~500x
    # above the failure, so this separates a dead service from a slow one
    # without policing ordinary variation.
    per_pod = {}
    for r in samples:
        if "request_count" in r and not r.get("error"):
            per_pod.setdefault(r["pod"], []).append((r["seconds_since_start"], r["request_count"]))
    total = 0.0
    for v in per_pod.values():
        v.sort()
        if len(v) > 1 and v[-1][0] > v[0][0]:
            total += (v[-1][1] - v[0][1]) / (v[-1][0] - v[0][0])
    if not offered:
        out.append(("FAIL", "served load", "run.json records no offered rate, so the load carried cannot be compared to the load asked for"))
    else:
        share = total / offered
        if share < 0.5:
            out.append(("FAIL", "served load", f"the pods served {total:.1f} req/s against {offered} offered ({share:.3f} of it): the service did not carry the load, so nothing measured here is a measurement of it at {offered} req/s -- note achieved_rate is the generator's send rate and passes anyway"))
        else:
            out.append(("PASS", "served load", f"the pods served {total:.1f} req/s against {offered} offered ({share:.3f} of it)"))

    errs = sum(1 for r in samples if r.get("error"))
    if samples:
        out.append(("INFO", "scrape health", f"{errs}/{len(samples)} samples failed to scrape ({errs / len(samples):.3f}); the citable set runs at <= 0.018"))
    return out


def main(argv):
    worst = 0
    for run in argv:
        print(f"== {os.path.basename(run.rstrip('/'))}")
        for level, name, detail in check(run):
            print(f"   [{level:<4}] {name}: {detail}")
            if level == "FAIL":
                worst = 1
        print()
    print("VERDICT:", "at least one run is NOT a measurement" if worst else "every run checked is a valid measurement")
    return worst


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
