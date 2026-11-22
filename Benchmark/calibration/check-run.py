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

# SERVED_LOAD_FLOOR is the fraction of the offered rate the service's pods
# must actually be serving for a run to be a measurement of it. Rule 6
# below applies it; it is a named constant rather than a literal because
# two other implementations compare against the same figure and a bare
# literal in the authoritative copy could drift through a green gate
# (epic-8 retrospective F-20: this copy passed its whole suite with the
# floor set to 0.05 and again at 0.9).
#
# THE STATISTIC THIS FLOOR WAS CALIBRATED ON, stated because two other
# sites apply the same number to a different one (F-14): the sum over pods
# of each pod's WHOLE-RUN AVERAGE rate -- its first-to-last `request_count`
# delta divided by its first-to-last elapsed time -- over the run's offered
# rate. One figure per pod per run. The sixteen citable runs land between
# 1.053 and 1.116 on exactly this quantity, and the collapsed run at 0.001.
#
# The other two sites and what they compute instead:
#   - `internal/episode/reset.go` sums ONE round's windowed instantaneous
#     rates. Higher variance than a whole-run average, so the same floor is
#     a weaker guard there, not an equivalent one.
#   - `trace-replay/analyse-run.py` divides served request COUNTS by
#     expected counts over the replay window. A count ratio over a short
#     window is biased low.
# Nothing asserts the three agree, because on these definitions they need
# not: they are three readings, one calibrated figure. Re-measuring the
# floor per statistic is open work (epic-8 retrospective action item 63).
SERVED_LOAD_FLOOR = 0.5


def load(run):
    ev = glob.glob(os.path.join(run, "scaleout-events-*.jsonl"))
    sa = glob.glob(os.path.join(run, "scaleout-samples-*.jsonl"))
    rj = os.path.join(run, "run.json")
    if not ev or not sa or not os.path.exists(rj):
        return None, None, None
    # More than one recording in one directory is ambiguous, and taking
    # glob[0] would pick one silently. It happens for real: a re-run into
    # an existing run id leaves two pairs behind.
    if len(ev) != 1 or len(sa) != 1:
        return "ambiguous", len(ev), len(sa)
    try:
        # Context-managed: these used to leak three descriptors per run,
        # which `check-run.py *` over 48 runs made visible as a
        # ResourceWarning storm in the gate's own output.
        with open(ev[0]) as f:
            events = [json.loads(l) for l in f if l.strip()]
        with open(sa[0]) as f:
            samples = [json.loads(l) for l in f if l.strip()]
        with open(rj) as f:
            meta = json.load(f)
    except ValueError as err:
        # run.json is assembled by a shell heredoc interpolating kubectl
        # output, so an empty read makes it unparseable. Say which file.
        return "malformed", str(err), None
    return events, samples, meta


def check(run):
    events, samples, meta = load(run)
    if events is None:
        return [("FAIL", "artifacts", "events, samples or run.json missing")]
    if events == "ambiguous":
        return [("FAIL", "artifacts", f"{samples} events and {meta} samples files in one run directory: which recording this run is cannot be decided, so nothing may be derived from it")]
    if events == "malformed":
        return [("FAIL", "artifacts", f"a run artifact is not valid JSON ({samples}): the run cannot be read")]

    out = []
    # Filtered on `source`, which is NOT optional here. A dialled pod also
    # emits a `warmed` row with source `declared` when its configured ramps
    # reach capacity 1 -- the marker AD-24 requires be reported beside the
    # measured verdict, never instead of it. This list used to take every
    # `warmed` row and relied on the measured one happening to be written
    # first; that held only because the dial flushes its rows at close-out
    # (Finding 21).
    measured = [r for r in events if r["event"] == "warmed" and r.get("source") == "measured"]
    declared = [r for r in events if r["event"] == "warmed" and r.get("source") == "declared"]
    seeded = {r["pod"] for r in events if r["event"] == "warm-at-start"}
    never = {r["pod"] for r in events if r["event"] == "never-warmed"}
    ready_all = {r["pod"]: r["seconds_since_start"] for r in events if r["event"] == "ready"}

    # Which pod is THE newcomer, decided by the same rule derive-preset.py
    # uses so the two tools cannot disagree about a run.
    #
    # Filtering on `source` was necessary but not sufficient. This script
    # took `[0]` and derive-preset.py's loop kept the LAST, and five
    # retained runs carry two measured rows -- on 20261027T191806Z the two
    # tools reported 540.39s and 5.40s for the same run. All five are
    # superseded 1 -> 2 pilot runs so no shipped figure moved, but the
    # divergence was live for any future run.
    #
    # A newcomer is a measured-warm pod that was NOT seeded as a reference
    # and whose Ready falls inside the run. A pod Ready before t=0 has no
    # observed warming transition, so its "gap" is its age.
    newcomers = [r for r in measured
                 if r["pod"] not in seeded and ready_all.get(r["pod"], -1.0) >= 0.0]
    if len(newcomers) > 1:
        out.append(("FAIL", "newcomer", f"{len(newcomers)} pods were measured warm inside the run ({sorted(p['pod'][-5:] for p in newcomers)}): a scale run adds one pod, so no single gap can be attributed"))
    if len(measured) > len(newcomers):
        skipped = [r["pod"][-5:] for r in measured if r not in newcomers]
        out.append(("INFO", "newcomer", f"ignored {len(skipped)} measured-warm pod(s) {sorted(skipped)} that were seeded or Ready before the run: no observed warming transition"))

    # `w` is bound here, before any rule reads it. It used to be assigned
    # only inside rule 1's `else`, so a run with no measured-warm row --
    # exactly the class this script exists to reject -- raised
    # UnboundLocalError at rule 5 and aborted the whole argv list without
    # printing a VERDICT. 16 of the 48 retained runs hit it.
    w = newcomers[0] if newcomers else None

    # 1. the reference must have been the live median, not the stored baseline
    if not newcomers:
        out.append(("FAIL", "warmed", "no pod was MEASURED warm: the run is too short, or the newcomer never held the criterion" + (f" ({len(declared)} declared row(s) present -- the dial's own claim, which is not a measurement)" if declared else "")))
    else:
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
        ready = ready_all
        if w["pod"] in ready:
            gap = w["seconds_since_start"] - ready[w["pod"]]
            out.append(("INFO", "gap", f"Ready-to-warmed {gap:.2f}s for {w['pod'][-5:]} (Ready +{ready[w['pod']]:.2f}s, warm +{w['seconds_since_start']:.2f}s from run start)"))
        else:
            out.append(("FAIL", "gap", f"no ready event for the warmed pod {w['pod']}, so no gap can be computed"))

    # 1b. AD-24's report: the declared marker BESIDE the measured verdict.
    #     Only a dial-on run has these, and the whole point of the dial-on
    #     validation run is the size and sign of this difference.
    if newcomers and declared:
        w0 = w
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
    elif not offered:
        out.append(("FAIL", "rate", "run.json records no offered rate, so the achieved rate cannot be compared to anything"))
    elif rate < 0.95 * offered:
        out.append(("FAIL", "rate", f"achieved {rate:.1f} of {offered} req/s"))
    else:
        out.append(("PASS", "rate", f"achieved {rate:.1f} of {offered} req/s"))
    # An ABSENT restart count is not a count of zero. The three 350 req/s
    # bootstrap runs predate the field and record it as null, and a
    # `.get(k, 0)` read those as clean.
    for k in ("restarts_before_record", "restarts_after_record"):
        if meta.get(k) is None:
            out.append(("FAIL", "restarts", f"{k} is not recorded: an absent restart count is not a count of zero"))
        elif meta[k] != 0:
            out.append(("FAIL", "restarts", f"{k} = {meta[k]}: a restart resets the counters the sampler reads (Finding 2)"))
    if meta.get("recorder_exit", 0) != 0:
        out.append(("FAIL", "recorder", f"recorder_exit = {meta['recorder_exit']}: the recorder did not finish its window, so the series is truncated"))

    # 4. the reference's own stability over the judged part of the run,
    #    which is what the window was chosen to deliver
    series = {}
    for r in samples:
        if "request_count" not in r or r.get("error"):
            continue
        series.setdefault(r["pod"], []).append((r["seconds_since_start"], r["request_count"], r["cpu_seconds"]))
    for p in series:
        series[p].sort()
    # Read from the recorder's own WINDOWED served_rate_per_cpu, which is
    # what every verdict is actually decided on, and what rule 5 below
    # already uses.
    #
    # This rule used to difference the pod's CUMULATIVE counters with a
    # `latest[0] - x[0] <= 1e9` lookback -- 1e9 SECONDS, so the filter
    # never excluded anything and the baseline was always the pod's first
    # sample. That made the statistic the spread of a cumulative average,
    # which converges mechanically as a run gets longer, so it could not
    # be compared between runs of different durations. It was nevertheless
    # quoted across five documents to rank one run as "the cleanest
    # recorded", on a 6.2% that a windowed recomputation puts level with
    # another run's 7.6%. Windowed figures are comparable; cumulative ones
    # are not.
    ref_ticks = {}
    for r in samples:
        if r["pod"] in seeded and r.get("served_rate_per_cpu", -1) > 0:
            ref_ticks.setdefault(r["ts"], []).append(r["served_rate_per_cpu"])
    vals = [statistics.median(v) for ts, v in sorted(ref_ticks.items()) if len(v) >= 2]
    if len(vals) > 5:
        med = statistics.median(vals)
        if med <= 0:
            out.append(("FAIL", "reference spread", "the reference pods' median served-rate-per-CPU is zero: they served nothing, so there was no reference to judge against"))
        else:
            spread = 100 * (max(vals) - min(vals)) / med
            out.append(("INFO", "reference spread", f"{spread:.1f}% of the median over {len(vals)} ticks (windowed, so comparable across runs)"))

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
                            after.append(at_tick[w["pod"]] / statistics.median(ref))
                        break
        if not after:
            out.append(("INFO", "post-latch hold", "no samples after the latch: the run ended at it, so the latch is unconfirmed"))
        elif min(after) < 0.75:
            out.append(("FAIL", "post-latch hold", f"the pod fell to {min(after):.2f} of the reference after latching warm for life: the criterion was cleared by an excursion, not by warming (Finding 10)"))
        else:
            # Only the MINIMUM is a quality signal. The ratios used to be
            # capped at 1.0 before the median was taken, so a pod running
            # at or above the reference contributed exactly 1.00 and the
            # median read 1.00 for 13 of the 16 citable runs -- a
            # saturation artifact that five documents then quoted as
            # evidence one run was cleaner than another. Reported uncapped.
            out.append(("PASS", "post-latch hold", f"stayed at >= {min(after):.2f} of the reference over {len(after)} samples after the latch (median {statistics.median(after):.2f}, uncapped; only the minimum is a quality signal)"))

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
    # The quantity: the sum over pods of each pod's WHOLE-RUN AVERAGE rate
    # (first-to-last counter delta over first-to-last elapsed time), over
    # the offered rate. This is the statistic SERVED_LOAD_FLOOR was
    # calibrated on and the reason this copy is the authority; see the
    # constant for what the other two sites compute instead.
    #
    # The floor is SERVED_LOAD_FLOOR (0.5), set from the data rather than
    # picked: the sixteen
    # citable runs land between 1.053 and 1.116 on this statistic, the
    # collapsed run at 0.001. That is ~2.1x of margin below the lowest sound run and ~500x
    # above the failure. (An earlier comment here said "~500x" on both
    # sides, overstating the headroom below by ~250x.)
    #
    # TWO LIMITS, because this rule is quoted in four documents as the
    # guard against a collapsed request path and a reader will reasonably
    # infer more:
    #   - It separates a DEAD service from a live one. It has no
    #     calibrated behaviour between 0.5 and 1.0 and does not catch a
    #     merely degraded one -- it passes the contaminated 213338Z at
    #     0.945.
    #   - The sum skips `error` rows, which is 308 of 4440 samples in the
    #     very run it was built for, so a partially unscrapable service is
    #     measured only over the ticks it answered.
    # The >1 values are not explained by frontend fan-out as first
    # written: two sound runs (214332Z, 215122Z) sit at 1.004/1.003.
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
        if share < SERVED_LOAD_FLOOR:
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
