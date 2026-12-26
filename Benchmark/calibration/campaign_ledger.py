#!/usr/bin/env python3
"""Build a path-free ledger of the Phase 2a campaign from the driver log.

The driver log is NOT committed: it embeds absolute home paths, which carry
the operator's username. The evidence it uniquely holds -- the attempt
sequence, each attempt's exit code, and any SKIPPED attempt that left no run
directory behind -- is extracted here with no path in it.

Everything else in the log is reconstructable from the committed run
directories, so this is the only part that would otherwise be lost.
"""
import glob
import json
import os
import re
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
OUT = os.path.join(HERE, "campaign-ledger.json")

ATTEMPT = re.compile(
    r"^\[(\d{2}:\d{2}:\d{2}Z)\] attempt (\d+)/(\d+)\s+(\S+)\s+(\S+)")
EXIT = re.compile(r"^\s*exit=(\d+)")
SKIP = re.compile(r"^\s*SKIPPED[: ]*(.*)")
STOP = re.compile(r"counted host transitions so far: (\d+)")


def build(*log_paths):
    attempts, cur = [], None
    lines = []
    for log_path in log_paths:
        with open(log_path, errors="replace") as fh:
            lines.extend(fh.readlines())
    for line in lines:
        m = ATTEMPT.match(line)
        if m:
            if cur:
                attempts.append(cur)
            cur = {"attempt": int(m.group(2)), "of": int(m.group(3)),
                   "started_utc": m.group(1), "runtime": m.group(4),
                   "run_id": m.group(5), "exit": None, "skipped": None,
                   "counted_transitions_after": None}
            continue
        if cur is None:
            continue
        m = EXIT.match(line)
        if m:
            cur["exit"] = int(m.group(1))
            continue
        m = SKIP.match(line)
        if m:
            cur["skipped"] = m.group(1).strip() or "unstated"
            continue
        m = STOP.search(line)
        if m:
            cur["counted_transitions_after"] = int(m.group(1))
    if cur:
        attempts.append(cur)

    # A run directory on disk is the independent check: an attempt the log
    # records but that left no directory is a real finding, not a parse bug.
    runs = {os.path.basename(p) for p in glob.glob(os.path.join(HERE, "runs", "*"))}
    for a in attempts:
        a["run_directory_present"] = a["run_id"] in runs

    return {
        "note": "Built by campaign_ledger.py from the uncommitted driver log, "
                "which embeds absolute home paths. No path appears here.",
        "attempts_started": len(attempts),
        "clean_exits": sum(1 for a in attempts if a["exit"] == 0),
        "nonzero_exits": [a["attempt"] for a in attempts
                          if a["exit"] not in (0, None)],
        "skipped": [a["attempt"] for a in attempts if a["skipped"]],
        "missing_run_directory": [a["attempt"] for a in attempts
                                  if not a["run_directory_present"]],
        "attempts": attempts,
    }


def main(argv=None):
    argv = sys.argv[1:] if argv is None else argv
    named = [a for a in argv if not a.startswith("-")]
    if named:
        logs = named
    else:
        logs = sorted(glob.glob(os.path.join(HERE, "campaign-phase2a-*.log")))
    if not logs:
        print("no driver log found", file=sys.stderr)
        return 1
    # Every log, not just the last. A campaign interrupted and resumed writes
    # more than one, and reading only the newest silently dropped the earlier
    # attempts from every count -- including `missing_run_directory`, whose
    # whole job is to notice something absent.
    if len(logs) > 1:
        print("reading %d driver log(s): %s"
              % (len(logs), ", ".join(os.path.basename(p) for p in logs)))
    led = build(*logs)
    with open(OUT, "w") as fh:
        json.dump(led, fh, indent=2, sort_keys=True)
        fh.write("\n")
    print("%d attempt(s), %d clean, %d non-zero, %d skipped, %d without a "
          "run directory" % (led["attempts_started"], led["clean_exits"],
                             len(led["nonzero_exits"]), len(led["skipped"]),
                             len(led["missing_run_directory"])))
    print("  -> %s" % os.path.basename(OUT))
    return 0


if __name__ == "__main__":
    sys.exit(main())
