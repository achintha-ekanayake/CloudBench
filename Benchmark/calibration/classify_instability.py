#!/usr/bin/env python3
"""Classify ONE controlled-instability run by the frozen plan's 2x2.

The verification of an intervention must NOT read p95, or it is circular: a
gate firing would then be its own evidence that the disturbance happened.
Intervention A is verified from the served-rate series, B from the pod's CPU
series. Both are independent of the statistic under test.

    python3 classify_instability.py <run-id>
"""

import argparse
import glob
import json
import os
import statistics
import sys

import accept_run
import records
import validation_plan

# An intervention counts as verified when the independent witness moved by at
# least this fraction of its declared magnitude. Below that the intervention
# did not take, and the run says nothing about the gates.
VERIFICATION_FRACTION = 0.5
CPU_RISE_FRACTION = 0.20

# WHICH CLASSIFICATIONS ARE SCIENTIFIC RESULTS, and which are failed attempts.
#
# The distinction decides what a resumed campaign re-runs, so it has to live
# in one place that both the runner and the supervisor read rather than being
# restated in shell. A result is kept and never repeated; a failed attempt is
# retained for audit and its schedule slot is retried.
#
# MISSED DETECTION and FALSE POSITIVE are RESULTS, not failures. A gate that
# stays quiet on a verified disturbance is exactly what a detection floor is
# made of, and a gate that fires on an undisturbed control is a finding about
# specificity. Re-running either until it came out the other way would be
# fishing.
USABLE_VERDICTS = (
    "TRUE POSITIVE",          # verified disturbance, a gate fired
    "MISSED DETECTION",       # verified disturbance, gates quiet -- the floor
    "CORRECT NEGATIVE",       # control, gates quiet -- specificity
    "FALSE POSITIVE",         # control, a gate fired -- against specificity
)
RETRY_VERDICTS = (
    "INADMISSIBLE",           # not a measurement of the declared condition
    "CONFOUNDED",             # a gate fired on something else
    "INEFFECTIVE INTERVENTION",   # the disturbance did not take
    "UNREADABLE",             # the series could not be read
)


def _rows(run_id):
    paths = sorted(glob.glob(os.path.join(
        records.RUNS, run_id, "scaleout-samples-*.jsonl")))
    if not paths:
        raise records.Refusal(
            "a_run_carries_no_sample_series",
            "run %r holds no sample series" % run_id)
    out = []
    with open(paths[0]) as fh:
        for line in fh:
            line = line.strip()
            if line:
                out.append(json.loads(line))
    return out


def _conditions(rec):
    return [c.strip() for c in str(rec.get("conditions", "")).split(",")]


def _declared(rec):
    """The intervention this run's OWN record declares, read from conditions
    rather than passed in, so a run cannot be reclassified afterwards."""
    conds = _conditions(rec)
    kind = next((c.split("intervention-", 1)[1]
                 for c in conds if c.startswith("intervention-")), None)
    mag = next((c.split("magnitude-", 1)[1]
                for c in conds if c.startswith("magnitude-")), None)
    window = next((c.split("injected-", 1)[1]
                   for c in conds if c.startswith("injected-")), None)
    return kind, mag, window


def verify(run_id):
    rec = records._run_record(run_id)
    rows = _rows(run_id)
    kind, mag, window = _declared(rec)
    if kind is None:
        raise records.Refusal(
            "a_run_declares_no_intervention",
            "run %r carries no `intervention-<id>` condition, so there is "
            "nothing to verify. A negative control declares "
            "`intervention-control`" % run_id)

    if kind == "control":
        return {"intervention": "control", "magnitude": None,
                "verified": True, "witness": "none required",
                "detail": "a negative control injects nothing"}

    lo, hi = (float(x) for x in window.split("to")) if window else (0.0, 0.0)

    def during(field):
        return [r[field] for r in rows
                if isinstance(r.get(field), (int, float)) and r[field] >= 0
                and lo <= r.get("seconds_since_start", -1) <= hi]

    def before(field):
        return [r[field] for r in rows
                if isinstance(r.get(field), (int, float)) and r[field] >= 0
                and r.get("seconds_since_start", -1) < lo]

    if kind == "A":
        d, b = during("served_rate"), before("served_rate")
        if not d or not b:
            return {"intervention": kind, "magnitude": mag, "verified": False,
                    "witness": "served_rate",
                    "detail": "no served-rate samples inside or before the "
                              "declared injection window"}
        md, mb = statistics.median(d), statistics.median(b)
        want = VERIFICATION_FRACTION * float(mag)
        # SIGNED, not absolute. Intervention A adds offered load, so only an
        # INCREASE is the declared disturbance. An absolute difference
        # verified a collapse as a successful step: a pod whose served rate
        # fell by 80 req/s -- the opposite disturbance, and usually a sign the
        # run is broken -- reported the +80 injection as confirmed.
        moved = md - mb
        return {"intervention": kind, "magnitude": mag,
                "verified": moved >= want,
                "witness": "served_rate",
                "detail": "served %.2f -> %.2f req/s (moved %+.2f, needed an "
                          "INCREASE of at least %.2f of a declared +%s)"
                          % (mb, md, moved, want, mag)}

    if kind == "B":
        # The witness is the COMPETITOR's own observed CPU, captured
        # mid-window. The measured pod's own CPU is the wrong witness here:
        # under node pressure it may fall rather than rise, so a threshold on
        # it would read throttling as an ineffective intervention.
        path = os.path.join(records.RUNS, run_id, "intervention-witness.txt")
        if not os.path.isfile(path):
            return {"intervention": kind, "magnitude": mag, "verified": False,
                    "witness": "competitor cpu (mid-window capture)",
                    "detail": "no witness file was captured, so the "
                              "competitor cannot be shown to have run"}
        with open(path) as fh:
            text = fh.read()
        line = next((l for l in text.splitlines()
                     if l.startswith("competitor_cpu=")), "")
        value = line.split("=", 1)[1].strip() if "=" in line else "none"
        if value in ("", "none"):
            return {"intervention": kind, "magnitude": mag, "verified": False,
                    "witness": "competitor cpu (mid-window capture)",
                    "detail": "the competitor reported no CPU at all, so it "
                              "did not run: an ineffective intervention, not "
                              "a missed detection"}
        millicores = float(value.rstrip("m") or 0)
        want = CPU_RISE_FRACTION * float(mag) * 1000
        return {"intervention": kind, "magnitude": mag,
                "verified": millicores >= want,
                "witness": "competitor cpu (mid-window capture)",
                "detail": "competitor consumed %.0fm against a declared %s "
                          "core(s); needed at least %.0fm"
                          % (millicores, mag, want)}

    raise records.Refusal(
        "a_run_declares_an_unknown_intervention",
        "run %r declares intervention %r, which the plan does not define"
        % (run_id, kind))


def classify(run_id):
    v = verify(run_id)
    judged = accept_run.judge(run_id)
    gates = judged.get("gates")
    if gates is None:
        fired = None
    else:
        fired = not judged.get("joint_gate_pass")

    if not judged["admissible"]:
        # ADMISSIBILITY FIRST, which the plan declares for accept_run and this
        # tool did not honour. An inadmissible run says NOTHING about the
        # gates: it was not a measurement of the declared condition at all.
        # Classifying one anyway produced a CONFOUNDED verdict on a run whose
        # pod served 7 req/s against an offered 200, and CORRECT NEGATIVE on
        # seven runs that were inadmissible for want of a declared run class.
        failed = [c["check"] for c in judged["checks"] if not c["ok"]]
        verdict, disposition = "INADMISSIBLE", (
            "the run failed %d admissibility check(s) (%s), so it is not a "
            "measurement of the declared condition and neither the "
            "intervention nor the gates can be judged from it. Re-run"
            % (len(failed), "; ".join(failed)))
    elif fired is None:
        verdict, disposition = "UNREADABLE", (
            "the series could not be read, so neither the intervention nor "
            "the gates can be judged. Re-run")
    elif v["intervention"] == "control":
        # A CONTROL IS A DIFFERENT QUESTION and needs its own axis. Nothing
        # was injected, so there is nothing to detect: calling a quiet control
        # a MISSED DETECTION reads as a gate failing to catch a disturbance
        # that never existed, and calling a firing control a TRUE POSITIVE
        # reads as evidence of detection when the evidence is the opposite.
        # The first draft did both, because verify() reports a control as
        # verified -- meaning CORRECTLY SET UP, not DISTURBED -- and the 2x2
        # then treated it as a verified disturbance.
        if fired:
            verdict, disposition = "FALSE POSITIVE", (
                "a gate fired with NOTHING injected. This is not evidence of "
                "detection: it is evidence against the gate's specificity on "
                "this runtime, and it is the clean arm's rejection showing up "
                "again rather than an independent finding")
        else:
            verdict, disposition = "CORRECT NEGATIVE", (
                "the gates stayed quiet on an undisturbed run, which is the "
                "specificity half of discrimination. It is a necessary "
                "condition for any detection claim and NOT itself one")
    elif v["verified"] and fired:
        verdict, disposition = "TRUE POSITIVE", "evidence of detection"
    elif v["verified"] and not fired:
        verdict, disposition = "MISSED DETECTION", (
            "defines the detection floor at this magnitude")
    elif not v["verified"] and fired:
        verdict, disposition = "CONFOUNDED", (
            "a gate fired on something other than the intervention. Invalid, "
            "re-run")
    else:
        verdict, disposition = "INEFFECTIVE INTERVENTION", (
            "the intervention did not take. Says nothing about the gates. "
            "Invalid, re-run")

    return {"run_id": run_id, "runtime": judged.get("runtime"),
            "verification": v, "a_gate_fired": fired,
            "admissible": judged["admissible"],
            "verdict": verdict, "disposition": disposition,
            "gates": gates}


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("run_id")
    ap.add_argument("--json", action="store_true")
    ap.add_argument("--usable", action="store_true",
                    help="exit 0 if this run carries a scientifically usable "
                         "classification, 1 otherwise. Used by the ladder's "
                         "resume, so a failed attempt is retried and a "
                         "legitimate negative result is not")
    args = ap.parse_args(argv)
    try:
        c = classify(args.run_id)
    except records.Refusal as exc:
        if args.usable:
            return 1
        print("REFUSED %s\n        %s" % (exc.key, exc.detail), file=sys.stderr)
        return 1
    if args.usable:
        return 0 if c["verdict"] in USABLE_VERDICTS else 1
    if args.json:
        print(json.dumps(c, indent=2, sort_keys=True))
        return 0
    print("INSTABILITY CASE -- %s (%s)" % (c["run_id"], c["runtime"]))
    v = c["verification"]
    print("  intervention            %s magnitude %s" % (v["intervention"],
                                                         v["magnitude"]))
    print("  independent witness     %s" % v["witness"])
    print("  intervention verified   %s -- %s"
          % ("YES" if v["verified"] else "NO", v["detail"]))
    if c["gates"]:
        g = c["gates"]
        print("  maximum relative change %s (%.6g vs frozen %.6g)"
              % (g["maximum_relative_change"]["state"],
                 g["maximum_relative_change"]["measured"],
                 g["maximum_relative_change"]["frozen_band"]))
        print("  window range ratio      %s (%.6g vs frozen %.6g)"
              % (g["window_range_ratio"]["state"],
                 g["window_range_ratio"]["measured"],
                 g["window_range_ratio"]["frozen_tolerance"]))
    print("  a gate fired            %s" % c["a_gate_fired"])
    print("  => %s: %s" % (c["verdict"], c["disposition"]))
    return 0


if __name__ == "__main__":
    sys.exit(main())
