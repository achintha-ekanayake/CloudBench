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
        # ONE classifier, shared with run-validation-campaign.sh's resume
        # counter, which read the conditions itself and read them the same
        # wrong way round. records.run_corpus tests the MARKER before the
        # CLASS: an instability run declares `validation-run` so that A7's
        # exclusivity check has a class to accept, so testing the class first
        # counts every injected run as a clean one.
        corpus = records.run_corpus(rec)

        if corpus == records.CORPUS_CLEAN:
            try:
                v = accept_run.judge(run_id)
            except Exception:
                clean[rt]["invalid"] += 1
                continue
            if not v["admissible"]:
                clean[rt]["invalid"] += 1
            elif v.get("joint_gate_pass"):
                clean[rt]["passing"] += 1
            # The plan declares early termination on the FIRST rejection, so
            # the first is what the report must name. Assigning
            # unconditionally let the LAST rejection in sort order win, which
            # attributed java's and node's clean-arm rejections to instability
            # runs recorded hours later.
            elif clean[rt]["rejected_by"] is None:
                clean[rt]["rejected_by"] = run_id
        elif corpus == records.CORPUS_INSTABILITY:
            try:
                c = classify_instability.classify(run_id)
            except Exception as exc:
                c = {"run_id": run_id, "verdict": "UNREADABLE",
                     "disposition": str(exc)}
            ladder[rt].append(c)
    return target, clean, ladder


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--json", action="store_true")
    args = ap.parse_args(argv)
    target, clean, ladder = collect()

    if args.json:
        retained = {rt: len(v) for rt, v in ladder.items()}
        counted = {rt: sum(1 for c in v
                           if c["verdict"] in classify_instability.USABLE_VERDICTS)
                   for rt, v in ladder.items()}
        print(json.dumps({"target": target, "clean": clean,
                          "instability": ladder,
                          "instability_retained": retained,
                          "instability_counted": counted},
                         indent=2, sort_keys=True))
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

    # Three different numbers, and conflating any two of them misreports the
    # arm: every attempt is RETAINED on disk (nothing is deleted), only some
    # attempts produced a scientifically usable verdict, and only those COUNT
    # toward the schedule. 56 instability attempts are retained; 32 count.
    attempts = sum(len(v) for v in ladder.values())
    counted = {rt: [c for c in ladder[rt]
                    if c["verdict"] in classify_instability.USABLE_VERDICTS]
               for rt in validation_plan.RUNTIMES}
    n_counted = sum(len(v) for v in counted.values())
    print()
    print("INSTABILITY LADDER -- %d attempt(s) retained, %d counted"
          % (attempts, n_counted))
    print("  retained = every attempt on disk, nothing deleted")
    print("  counted  = attempts whose verdict is scientifically usable (%s)"
          % ", ".join(classify_instability.USABLE_VERDICTS))
    if attempts:
        print("%-8s %6s %7s  %s" % ("runtime", "retain", "counted",
                                    "verdicts"))
        for rt in validation_plan.RUNTIMES:
            tally = {}
            for c in ladder[rt]:
                tally[c["verdict"]] = tally.get(c["verdict"], 0) + 1
            print("%-8s %6d %7d  %s"
                  % (rt, len(ladder[rt]), len(counted[rt]),
                     ", ".join("%s=%d" % kv for kv in sorted(tally.items()))))
        print()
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
