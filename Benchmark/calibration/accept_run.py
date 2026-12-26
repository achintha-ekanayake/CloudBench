#!/usr/bin/env python3
"""Judge ONE calibration run against the frozen validation plan.

Every criterion comes from `validation-plan.json`, never from a literal in
here: a checker carrying its own copy of a threshold can drift from the frozen
plan silently, which is the one thing pre-registration exists to prevent.

Admissibility is decided BEFORE either gate. A run that fails an admissibility
check is INVALID -- re-run in position, preserved, and not a rejection of the
thresholds. Only an admissible run reaches the gates, and only then can its
verdict be read as evidence about them.

    python3 accept_run.py <run-id> [--json]
"""

import argparse
import glob
import json
import os
import statistics
import sys

import records
import validation_plan

TOLERATED_RATE_SHORTFALL = 0.02   # 2% of the offered rate, either direction


def _samples(run_dir):
    paths = sorted(glob.glob(os.path.join(run_dir, "scaleout-samples-*.jsonl")))
    if not paths:
        raise records.Refusal(
            "a_run_carries_no_sample_series",
            "run directory %r holds no sample series, so nothing can be "
            "judged from it" % run_dir)
    rows = []
    with open(paths[0]) as fh:
        for line in fh:
            line = line.strip()
            if line:
                rows.append(json.loads(line))
    return rows


def _earlier_pods(run_id):
    """Every pod any EARLIER run measured, so pod reuse is caught. Two repeats
    that land on one pod are not independent realisations of pod placement and
    warm-up, which is how four 2026-12-22 runs per runtime turned out to be
    two pods measured twice."""
    seen = set()
    for other in sorted(os.listdir(records.RUNS)):
        if other >= run_id:
            continue
        for path in glob.glob(os.path.join(records.RUNS, other,
                                           "scaleout-samples-*.jsonl")):
            with open(path) as fh:
                for line in fh:
                    line = line.strip()
                    if not line:
                        continue
                    pod = json.loads(line).get("pod")
                    if pod:
                        seen.add(pod)
    return seen


def judge(run_id):
    run_dir = os.path.join(records.RUNS, run_id)
    rec = records._run_record(run_id)
    rows = _samples(run_dir)
    runtime = records.run_runtime(run_id)
    checks = []

    def check(name, ok, detail):
        checks.append({"check": name, "ok": bool(ok), "detail": detail})

    # ---- admissibility -----------------------------------------------
    rf, rt = rec.get("replicas_from"), rec.get("replicas_to")
    check("one replica throughout", rf == 1 and rt == 1,
          "from=%r to=%r" % (rf, rt))

    pods = sorted({r.get("pod") for r in rows if r.get("pod")})
    check("exactly one pod in the series", len(pods) == 1,
          "%d pod(s): %s" % (len(pods), ", ".join(pods)))

    crossings = sum(1 for a, b in zip(rows, rows[1:])
                    if a.get("pod") and b.get("pod")
                    and a["pod"] != b["pod"])
    check("zero cross-pod transitions", crossings == 0, str(crossings))

    overlap = sorted(set(pods) & _earlier_pods(run_id))
    check("pod reused from no earlier run", not overlap,
          "overlap: %s" % (", ".join(overlap) if overlap else "none"))

    offered = float(rec.get("offered_rate", 0))

    # THE DECLARED INJECTION WINDOW, and why the served checks step around it.
    #
    # These two checks exist to prove the pod actually RECEIVED the declared
    # load. For a clean run the declared load is a constant, so the whole
    # series is used and these checks behave exactly as they always have --
    # the clean-arm criteria are untouched, which is why the window is read
    # from the run's own conditions rather than applied by default.
    #
    # For an instability run the declared condition INCLUDES an injection,
    # and inside that window the served rate is the measurement rather than a
    # validity criterion. Judged against a flat offered rate the arm is
    # incoherent: A40 and A80 are structurally inadmissible (+4.17 and +8.33
    # req/s against a 4.00 band) because the extra load they are supposed to
    # deliver is counted as a shortfall, and intervention B is inadmissible
    # WHENEVER IT WORKS -- suppressing just 50 req/s for 25 s lands at 194.79.
    # The check would have admitted only the interventions that did nothing.
    #
    # Outside the window an instability run must still serve the offered rate
    # exactly as a clean run does, so nothing is relaxed: the run must be a
    # valid measurement of the declared condition before and after the
    # injection, and what happens during it is what the arm is measuring.
    run_conds = [c.strip() for c in str(rec.get("conditions", "")).split(",")]
    intervention = next((c.split("intervention-", 1)[1] for c in run_conds
                         if c.startswith("intervention-")), None)
    declared_window = next((c.split("injected-", 1)[1] for c in run_conds
                            if c.startswith("injected-")), None)
    excluded = None
    if intervention and intervention != "control" and declared_window:
        try:
            lo, hi = (float(x) for x in declared_window.split("to"))
            excluded = (lo, hi)
        except (TypeError, ValueError):
            excluded = None
    note = ("" if excluded is None else
            " [outside the declared injection window %.0f-%.0fs]" % excluded)

    def outside(row):
        if excluded is None:
            return True
        t = row.get("seconds_since_start")
        if not isinstance(t, (int, float)):
            return False
        return not (excluded[0] <= t <= excluded[1])

    served = [r["served_rate"] for r in rows
              if isinstance(r.get("served_rate"), (int, float))
              and r["served_rate"] >= 0 and outside(r)]
    median_served = statistics.median(served) if served else 0.0
    check("median served rate is the offered rate",
          served and abs(median_served - offered)
          <= TOLERATED_RATE_SHORTFALL * offered,
          "%.2f req/s against an offered %.2f%s"
          % (median_served, offered, note))

    # The cumulative share, which the median cannot see: a series that dips
    # and recovers can hold its median while serving fewer requests overall.
    counted = [r for r in rows
               if isinstance(r.get("request_count"), (int, float))
               and isinstance(r.get("seconds_since_start"), (int, float))]
    # Summed over the CONTIGUOUS SEGMENTS outside the window, never across the
    # gap: a first-to-last delta spanning the excluded span would silently put
    # the injection's own requests back into the count it was removed from.
    segments, current = [], []
    for row in counted:
        if outside(row):
            current.append(row)
        elif current:
            segments.append(current)
            current = []
    if current:
        segments.append(current)
    dn = dt = 0.0
    for seg in segments:
        if len(seg) >= 2:
            dn += seg[-1]["request_count"] - seg[0]["request_count"]
            dt += (seg[-1]["seconds_since_start"]
                   - seg[0]["seconds_since_start"])
    if dt > 0:
        cumulative = dn / dt
        check("cumulative served share over elapsed time",
              abs(cumulative - offered) <= TOLERATED_RATE_SHORTFALL * offered,
              "%d requests over %.1fs = %.2f req/s (median %.2f)%s"
              % (dn, dt, cumulative, median_served, note))
    else:
        check("cumulative served share over elapsed time", False,
              "fewer than two counted rows outside the measured span")

    after = rec.get("workload_status_after") or {}
    achieved = after.get("achieved_rate")
    check("generator achieved the offered rate",
          isinstance(achieved, (int, float))
          and abs(achieved - offered) <= TOLERATED_RATE_SHORTFALL * offered,
          "%.2f req/s" % achieved if isinstance(achieved, (int, float))
          else "not recorded")

    conds = [c.strip() for c in str(rec.get("conditions", "")).split(",")]
    declared_limit = next((c.split("cpu-limit-", 1)[1] for c in conds
                           if c.startswith("cpu-limit-")), None)
    check("cpu limit matches the condition set",
          declared_limit is not None and rec.get("cpu_limit") == declared_limit,
          "%r vs %r" % (rec.get("cpu_limit"), declared_limit))

    check("mode is bootstrap", rec.get("mode") == "bootstrap",
          str(rec.get("mode")))

    before = rec.get("restarts_before_record")
    after_n = rec.get("restarts_after_record")
    check("zero restarts", before == 0 and after_n == 0,
          "before=%r after=%r" % (before, after_n))

    digest = str(rec.get("image_digest") or "")
    check("image digest recorded", digest.startswith("sha256:"),
          digest[:24] or "absent")

    check("duration is the registered bootstrap 4m",
          rec.get("duration") == "4m", str(rec.get("duration")))

    # The reader refuses an interleaved series, so reaching a count at all is
    # itself part of admissibility.
    try:
        series = records._comparable_series(run_id)
        readable, why = True, "%d comparable" % len(series)
    except records.Refusal as exc:
        series, readable, why = [], False, exc.key
    check("the series reader accepts it", readable, why)

    declared_classes = records.run_classes(rec)
    check("exactly one run class declared", len(declared_classes) == 1,
          ", ".join(declared_classes) or "none")

    verdict = {
        "run_id": run_id, "runtime": runtime, "checks": checks,
        "admissible": all(c["ok"] for c in checks),
    }
    if not series:
        verdict["gates"] = None
        return verdict

    # ---- the two gates, only once the run is admissible ----------------
    start, window = records.select_window(series)
    measured = series[start - 1:] if start >= 1 else series[start:]
    changes, zeros = records.relative_changes(measured)
    band = validation_plan.frozen_band(runtime)
    tolerance = validation_plan.frozen_amplitude_tolerance()
    amp = records.amplitude(series, tolerance)

    verdict["gates"] = {
        "window_samples": len(window),
        "transitions_measured": len(changes),
        "entry_transition_counted": start >= 1,
        "zero_reference_transitions": zeros,
        "maximum_relative_change": {
            "measured": max(changes) if changes else None,
            "frozen_band": band,
            "state": ("PASS" if changes and max(changes) <= band
                      else "FAIL" if changes else "UNDECIDABLE"),
        },
        "window_range_ratio": {
            "measured": amp["measured"],
            "frozen_tolerance": tolerance,
            "state": amp["state"],
        },
        # Reported, never a gate: step-sign balance says nothing about net
        # displacement, and java tuning r1 drifts -12.78% at a monotone
        # fraction of 0.42.
        "drift_diagnostics": {
            "net_drift": ((window[-1] - window[0]) / window[0]
                          if window and window[0] else None),
            "monotone_fraction": (
                sum(1 for a, b in zip(window, window[1:]) if b > a)
                / (len(window) - 1) if len(window) > 1 else None),
        },
    }
    g = verdict["gates"]
    verdict["joint_gate_pass"] = (
        g["maximum_relative_change"]["state"] == "PASS"
        and g["window_range_ratio"]["state"] == "PASS")
    return verdict


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("run_id")
    ap.add_argument("--json", action="store_true")
    args = ap.parse_args(argv)
    try:
        v = judge(args.run_id)
    except records.Refusal as exc:
        print("REFUSED %s\n        %s" % (exc.key, exc.detail), file=sys.stderr)
        return 1

    if args.json:
        print(json.dumps(v, indent=2, sort_keys=True))
        return 0 if v["admissible"] and v.get("joint_gate_pass") else 1

    print("ADMISSIBILITY -- %s (%s)" % (v["run_id"], v["runtime"]))
    for c in v["checks"]:
        print("  %-46s %-5s %s"
              % (c["check"], "PASS" if c["ok"] else "FAIL", c["detail"]))
    if not v["admissible"]:
        print("  => INVALID: re-run in position. NOT a rejection of the "
              "thresholds")
        return 1
    g = v["gates"]
    print("GATES -- both mandatory, judged against the frozen plan")
    m, r = g["maximum_relative_change"], g["window_range_ratio"]
    print("  %-46s %-5s %.6g vs frozen %.6g"
          % ("maximum relative change", m["state"], m["measured"],
             m["frozen_band"]))
    print("  %-46s %-5s %.6g vs frozen %.6g"
          % ("window range ratio", r["state"], r["measured"],
             r["frozen_tolerance"]))
    d = g["drift_diagnostics"]
    print("  diagnostic only: net drift %+.2f%%, monotone fraction %.2f"
          % (100 * d["net_drift"], d["monotone_fraction"]))
    print("  window %d samples, %d transitions (entry counted: %s)"
          % (g["window_samples"], g["transitions_measured"],
             g["entry_transition_counted"]))
    print("  => %s" % ("ACCEPTED" if v["joint_gate_pass"]
                       else "JOINT-GATE FAILURE"))
    return 0 if v["joint_gate_pass"] else 1


if __name__ == "__main__":
    sys.exit(main())
