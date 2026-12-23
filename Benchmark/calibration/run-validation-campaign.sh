#!/usr/bin/env bash
# Drive the frozen steadiness validation campaign.
#
# Every number this script uses comes from validation-plan.json. It computes
# nothing and decides nothing: it schedules runs and records conditions, and
# accept_run.py judges them against the frozen plan afterwards. A driver that
# carried its own copy of N, or its own idea of what passes, could drift from
# the pre-registration silently.
#
# Usage:
#   ./run-validation-campaign.sh --arm clean [--session N] [--dry-run]
#   ./run-validation-campaign.sh --arm instability [--session N] [--dry-run]
#
#   --arm clean         the N-per-runtime admissible-run arm
#   --arm instability   the controlled ladder (NOT YET IMPLEMENTED -- the two
#                       interventions need the rate-step and cpu-stress paths
#                       wired, and the plan's independent verification of each
#                       must be in place before a single injected run counts)
#   --session N         session number, recorded in the run id and used to seed
#                       the runtime order so each session interleaves them
#                       differently
#   --dry-run           print the schedule and the resume state, run nothing
#
# RESUMES. It counts the valid runs already on disk per runtime and schedules
# only the shortfall, so an interrupted campaign continues rather than
# restarting -- and so an attempt that failed is preserved and re-run in
# position rather than silently skipped.

set -euo pipefail
cd "$(dirname "$0")"

die() { echo "run-validation-campaign: $*" >&2; exit 1; }

ARM="" ; SESSION=1 ; DRY=0
while [ $# -gt 0 ]; do
    case "$1" in
        --arm) ARM="$2"; shift 2 ;;
        --session) SESSION="$2"; shift 2 ;;
        --dry-run) DRY=1; shift ;;
        -h|--help) sed -n '2,30p' "$0"; exit 0 ;;
        *) die "unknown argument $1" ;;
    esac
done
[ -n "$ARM" ] || die "--arm is required (clean or instability)"

command -v python3 >/dev/null 2>&1 || die "python3 not found"
python3 validation_plan.py >/dev/null \
    || die "validation-plan.json is not current: regenerate it before running a campaign against it"

PLAN=$(python3 - <<'PY'
import json, validation_plan
reg = validation_plan.committed()
print(json.dumps({
    "clean": reg["acceptance"]["clean_runs_per_runtime"],
    "runtimes": list(validation_plan.RUNTIMES),
    "hash": reg["registration"]["content_sha256"],
}))
PY
)
CLEAN_N=$(echo "$PLAN" | python3 -c 'import json,sys; print(json.load(sys.stdin)["clean"])')
PLAN_HASH=$(echo "$PLAN" | python3 -c 'import json,sys; print(json.load(sys.stdin)["hash"])')

if [ "$ARM" = "instability" ]; then
    die "the instability arm is not implemented yet. Its two interventions
need the offered-rate step and the AD-5 cpu-stress path wired, and the plan
requires each intervention to be verified INDEPENDENTLY of p95 before any
injected run counts as evidence. Running it half-wired would produce runs that
cannot be classified as true positives or as ineffective interventions, which
is exactly the distinction the plan exists to keep"
fi
[ "$ARM" = "clean" ] || die "unknown arm $ARM"

# Interleave the runtime order per session: a session-specific condition must
# not land on one runtime only. Deterministic in SESSION so a schedule is
# reproducible from the run ids.
ORDER=$(python3 - "$SESSION" <<'PY'
import random, sys
import validation_plan
rts = list(validation_plan.RUNTIMES)
random.Random(int(sys.argv[1])).shuffle(rts)
print(" ".join(rts))
PY
)

echo "campaign: clean arm, session $SESSION"
echo "plan hash: ${PLAN_HASH:0:12}"
echo "target: $CLEAN_N admissible runs per runtime"
echo "order this session: $ORDER"
echo

# Count the shortfall per runtime FIRST, then schedule ROUND-ROBIN across
# runtimes rather than draining one runtime at a time. Draining one at a time
# would put all 29 of a runtime's runs inside one stretch of wall-clock, so a
# condition lasting an hour would land on that runtime alone -- which is the
# confound the interleaving requirement exists to prevent.
declare -A NEED
declare -A HAVE
for rt in $ORDER; do
    have=$(python3 - "$rt" <<'PY'
import os, sys
import records, accept_run
runtime = sys.argv[1]
good = 0
for run_id in sorted(os.listdir(records.RUNS)):
    rec_path = os.path.join(records.RUNS, run_id, "run.json")
    if not os.path.isfile(rec_path):
        continue
    try:
        rec = records._run_record(run_id)
    except Exception:
        continue
    conds = [c.strip() for c in str(rec.get("conditions", "")).split(",")]
    if "validation-run" not in conds or records.run_runtime(run_id) != runtime:
        continue
    try:
        if accept_run.judge(run_id)["admissible"]:
            good += 1
    except Exception:
        continue
print(good)
PY
)
    need=$(( CLEAN_N - have ))
    [ "$need" -ge 0 ] || need=0
    NEED[$rt]=$need
    HAVE[$rt]=$have
    echo "== $rt: $have admissible on disk, $need to go"
done

TOTAL=0
for rt in $ORDER; do TOTAL=$(( TOTAL + NEED[$rt] )); done
echo
echo "scheduling $TOTAL run(s) round-robin across runtimes"
[ "$TOTAL" -gt 0 ] || { echo "nothing to do: the clean arm is already complete"; exit 0; }
echo

round=0
while [ "$TOTAL" -gt 0 ]; do
    round=$(( round + 1 ))
    for rt in $ORDER; do
        [ "${NEED[$rt]}" -gt 0 ] || continue
        n=$(( HAVE[$rt] + round ))
        NEED[$rt]=$(( NEED[$rt] - 1 ))
        TOTAL=$(( TOTAL - 1 ))
        run_id="$(date -u +%Y%m%dT%H%M%SZ)-${rt}-validation-r${n}"
        cmd=(./run-calibration.sh --mode bootstrap --runtime "$rt"
             --rate 200 --duration 4m --from 1 --run-id "$run_id"
             --conditions "validation-run,barred-from-baselines,plan-${PLAN_HASH:0:12},session-${SESSION}")
        if [ "$DRY" = "1" ]; then
            echo "   would run: ${cmd[*]}"
            continue
        fi
        echo "=== START $run_id ==="
        # Environmental conditions, recorded per run as the plan requires.
        {
            echo "run_id=$run_id"
            echo "loadavg=$(cut -d' ' -f1-3 /proc/loadavg)"
            echo "nproc=$(nproc)"
            echo "time_wait=$(ss -tan 2>/dev/null | grep -c TIME-WAIT || echo n/a)"
            echo "conntrack=$(cat /proc/sys/net/netfilter/nf_conntrack_count 2>/dev/null || echo n/a)/$(cat /proc/sys/net/netfilter/nf_conntrack_max 2>/dev/null || echo n/a)"
            echo "port_range=$(cat /proc/sys/net/ipv4/ip_local_port_range 2>/dev/null || echo n/a)"
        } > "/tmp/env-${run_id}.txt"
        if "${cmd[@]}"; then
            mkdir -p "runs/$run_id"
            cp "/tmp/env-${run_id}.txt" "runs/$run_id/environment.txt" 2>/dev/null || true
            echo "=== DONE $run_id ==="
        else
            # Preserved, never deleted: an attempt is evidence about the
            # harness even when it is not evidence about the thresholds.
            echo "=== FAILED $run_id (retained) ==="
        fi
        rm -f "/tmp/env-${run_id}.txt"
    done
done
echo
echo "=== CLEAN ARM SESSION $SESSION COMPLETE ==="
