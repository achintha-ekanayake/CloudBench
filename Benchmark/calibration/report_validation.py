#!/usr/bin/env python3
"""Report the validation campaign's state, per runtime and never pooled.

Reads the runs on disk and re-judges them, so the report is derived from the
evidence rather than from any running process's bookkeeping. Safe to run while
the campaign is in flight: a run with no record yet is counted as in flight,
not as a failure.

    python3 report_validation.py [--json]
"""

import argparse
import json
import os
import sys

import accept_run
import classify_instability
import records
import validation_plan


def collect():
    plan = validation_plan.committed()
    target = plan["acceptance"]["clean_runs_per_runtime"]
    clean = {rt: {"passing": 0, "invalid": 0, "rejected_by": None,
                  "in_flight": 0}
             for rt in validation_plan.RUNTIMES}
    ladder = {rt: [] for rt in validation_plan.RUNTIMES}

    for run_id in sorted(os.listdir(records.RUNS)):
        d = os.path.join(records.RUNS, run_id)
        if not os.path.isdir(d):
            continue
        in_flight = os.path.isfile(os.path.join(d, ".in-progress"))
        if not os.path.isfile(os.path.join(d, "run.json")) and not in_flight:
            continue
        if in_flight:
            # run_runtime reads the RECORD, which an in-flight run has not
            # written yet, so the runtime comes from the id here. Resolving it
            # the usual way raised a_named_run_carries_no_record and the
            # in-flight run was silently skipped.
            rt = next((r for r in validation_plan.RUNTIMES
                       if "-%s-" % r in run_id), None)
            if rt in clean:
                clean[rt]["in_flight"] += 1
            continue
        try:
            rt = records.run_runtime(run_id)
        except Exception:
            continue
        if rt not in clean:
            continue
        rec = records._run_record(run_id)
        conds = [c.strip() for c in str(rec.get("conditions", "")).split(",")]

        if "validation-run" in conds:
            try:
                v = accept_run.judge(run_id)
            except Exception:
                clean[rt]["invalid"] += 1
                continue
            if not v["admissible"]:
                clean[rt]["invalid"] += 1
            elif v.get("joint_gate_pass"):
                clean[rt]["passing"] += 1
            else:
                clean[rt]["rejected_by"] = run_id
        elif "instability-case" in conds:
            try:
                ladder[rt].append(classify_instability.classify(run_id))
            except Exception as exc:
                ladder[rt].append({"run_id": run_id, "verdict": "UNREADABLE",
                                   "disposition": str(exc)})
    return target, clean, ladder


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--json", action="store_true")
    args = ap.parse_args(argv)
    target, clean, ladder = collect()

    if args.json:
        print(json.dumps({"target": target, "clean": clean,
                          "instability": ladder}, indent=2, sort_keys=True))
        return 0

    print("CLEAN ARM -- target %d admissible both-gates-passing runs per "
          "runtime" % target)
    print("%-8s %8s %8s %9s  %s" % ("runtime", "passing", "invalid",
                                    "in flight", "state"))
    for rt in validation_plan.RUNTIMES:
        c = clean[rt]
        if c["rejected_by"]:
            state = "REJECTED by %s -- arm stopped" % c["rejected_by"]
        elif c["passing"] >= target:
            bound = validation_plan.exact_upper_bound(c["passing"])
            state = ("COMPLETE: 0 exceedances in %d, exact one-sided 95%% "
                     "upper bound %.2f%%" % (c["passing"], 100 * bound))
        elif c["passing"] == 0:
            state = "no passing runs yet"
        else:
            bound = validation_plan.exact_upper_bound(c["passing"])
            state = ("in progress -- at %d clean the bound would be %.2f%%"
                     % (c["passing"], 100 * bound))
        print("%-8s %8d %8d %9d  %s"
              % (rt, c["passing"], c["invalid"], c["in_flight"], state))

    total = sum(len(v) for v in ladder.values())
    print()
    print("INSTABILITY LADDER -- %d classified run(s)" % total)
    if total:
        print("%-8s %-28s %-24s %s" % ("runtime", "run", "verdict", "detail"))
        for rt in validation_plan.RUNTIMES:
            for c in ladder[rt]:
                v = c.get("verification") or {}
                print("%-8s %-28s %-24s %s"
                      % (rt, c["run_id"].split("-", 1)[1][:28],
                         c["verdict"], v.get("detail", "")[:60]))
    print()
    print("Registration, baseline measurement and CAP-4 stay blocked until "
          "every runtime's clean arm completes and the ladder establishes a "
          "detection floor.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
