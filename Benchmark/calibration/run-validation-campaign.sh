#!/usr/bin/env bash
# Drive the frozen steadiness validation campaign.
#
# Every number comes from validation-plan.json. This script computes nothing
# and decides nothing: accept_run.py judges each run against the frozen plan
# and this script acts on that verdict.
#
# Usage:
#   ./run-validation-campaign.sh --arm clean [--session N] [--max N] [--plan-only]
#
#   --arm clean       the N-per-runtime admissible-run arm
#   --session N       session number; recorded in the run id and used to seed
#                     the runtime order so sessions interleave differently
#   --max N           stop after N runs this invocation (for a single probe run)
#   --plan-only       print the resume state and schedule, run nothing
#
# RESUME STATE IS DERIVED FROM THE RUNS THEMSELVES, never from a side file
# that could desync: every validation run on disk is re-judged, so a
# runtime's pass count, its invalid attempts and its REJECTION all survive an
# interruption exactly as the evidence does.
#
#   admissible + both gates pass -> counts toward N
#   admissible + either gate fails -> the runtime is REJECTED. Pre-declared
#       early termination: that runtime's arm stops and is not re-fitted.
#   inadmissible -> INVALID. Does not count, is preserved, and is retried in
#       position by the shortfall this script schedules.

set -uo pipefail
cd "$(dirname "$0")"

die() { echo "run-validation-campaign: $*" >&2; exit 1; }

ARM="" ; SESSION=1 ; PLAN_ONLY=0 ; MAX=0
while [ $# -gt 0 ]; do
    case "$1" in
        --arm) ARM="$2"; shift 2 ;;
        --session) SESSION="$2"; shift 2 ;;
        --max) MAX="$2"; shift 2 ;;
        --plan-only) PLAN_ONLY=1; shift ;;
        -h|--help) sed -n '2,27p' "$0"; exit 0 ;;
        *) die "unknown argument $1" ;;
    esac
done
[ -n "$ARM" ] || die "--arm is required (clean or instability)"
command -v python3 >/dev/null 2>&1 || die "python3 not found"

python3 validation_plan.py >/dev/null \
    || die "validation-plan.json is not current: regenerate it before running a campaign against it"

if [ "$ARM" = "instability" ]; then
    exec ./run-instability-ladder.sh --session "$SESSION" \
        $( [ "$PLAN_ONLY" = "1" ] && echo --plan-only ) \
        $( [ "$MAX" != "0" ] && echo --max "$MAX" )
fi
[ "$ARM" = "clean" ] || die "unknown arm $ARM"

CLEAN_N=$(python3 -c 'import validation_plan as v; print(v.committed()["acceptance"]["clean_runs_per_runtime"])')
PLAN_HASH=$(python3 -c 'import validation_plan as v; print(v.committed()["registration"]["content_sha256"])')
ORDER=$(python3 - "$SESSION" <<'PY'
import random, sys, validation_plan
rts = list(validation_plan.RUNTIMES)
random.Random(int(sys.argv[1])).shuffle(rts)
print(" ".join(rts))
PY
)

echo "campaign: clean arm, session $SESSION"
echo "plan hash: ${PLAN_HASH:0:12}"
echo "target:    $CLEAN_N admissible, both-gates-passing runs per runtime"
echo "order:     $ORDER"
echo

# One python pass reports every runtime's resume state, so a rejected runtime
# stays rejected across invocations without any stored flag.
STATE=$(python3 - <<'PY'
import json, os
import accept_run, records, validation_plan
out = {}
for rt in validation_plan.RUNTIMES:
    out[rt] = {"passed": 0, "invalid": 0, "rejected_by": None}
for run_id in sorted(os.listdir(records.RUNS)):
    if not os.path.isfile(os.path.join(records.RUNS, run_id, "run.json")):
        continue
    try:
        rec = records._run_record(run_id)
    except Exception:
        continue
    # ONE classifier, the same records.run_corpus the reporter uses. This
    # read the conditions itself and tested `validation-run` without
    # excluding `instability-case`, so a resumed clean campaign would have
    # counted injected runs toward its 29 and could have been stopped by one.
    # Latent only because the clean arm finished before the ladder ran.
    if records.run_corpus(rec) != records.CORPUS_CLEAN:
        continue
    try:
        rt = records.run_runtime(run_id)
    except Exception:
        continue
    if rt not in out:
        continue
    try:
        v = accept_run.judge(run_id)
    except Exception:
        out[rt]["invalid"] += 1
        continue
    if not v["admissible"]:
        out[rt]["invalid"] += 1
    elif v.get("joint_gate_pass"):
        out[rt]["passed"] += 1
    # Early termination is declared on the FIRST rejection, so the first is
    # the one that must survive a resume. Assigning unconditionally let the
    # last rejection in sort order win.
    elif out[rt]["rejected_by"] is None:
        out[rt]["rejected_by"] = run_id
print(json.dumps(out))
PY
)
[ -n "$STATE" ] || die "could not read the campaign's resume state"

declare -A NEED PASSED
TOTAL=0
for rt in $ORDER; do
    passed=$(echo "$STATE" | python3 -c "import json,sys;print(json.load(sys.stdin)['$rt']['passed'])")
    invalid=$(echo "$STATE" | python3 -c "import json,sys;print(json.load(sys.stdin)['$rt']['invalid'])")
    rejected=$(echo "$STATE" | python3 -c "import json,sys;print(json.load(sys.stdin)['$rt']['rejected_by'] or '')")
    PASSED[$rt]=$passed
    if [ -n "$rejected" ]; then
        NEED[$rt]=0
        echo "== $rt: REJECTED by $rejected -- arm stopped (pre-declared early termination). $passed passing, $invalid invalid"
    else
        need=$(( CLEAN_N - passed )); [ "$need" -ge 0 ] || need=0
        NEED[$rt]=$need
        TOTAL=$(( TOTAL + need ))
        echo "== $rt: $passed passing, $invalid invalid, $need to go"
    fi
done

echo
[ "$TOTAL" -gt 0 ] || { echo "nothing to schedule: every runtime is complete or rejected"; exit 0; }
[ "$MAX" = "0" ] || { echo "capped at $MAX run(s) this invocation"; }
echo "scheduling up to $TOTAL run(s), round-robin across runtimes"
echo
[ "$PLAN_ONLY" = "0" ] || { echo "(--plan-only: nothing run)"; exit 0; }

DONE_THIS_RUN=0
round=0
while [ "$TOTAL" -gt 0 ]; do
    round=$(( round + 1 ))
    progressed=0
    for rt in $ORDER; do
        [ "${NEED[$rt]}" -gt 0 ] || continue
        if [ "$MAX" != "0" ] && [ "$DONE_THIS_RUN" -ge "$MAX" ]; then
            echo "=== CAP REACHED: $DONE_THIS_RUN run(s) this invocation ==="
            exit 0
        fi
        progressed=1
        n=$(( PASSED[$rt] + round ))
        run_id="$(date -u +%Y%m%dT%H%M%SZ)-${rt}-validation-r${n}"

        echo "=== START $run_id ==="
        # Environmental conditions, recorded per run as the plan requires.
        env_file=$(mktemp)
        {
            echo "run_id=$run_id"
            echo "session=$SESSION"
            echo "plan_hash=$PLAN_HASH"
            echo "loadavg=$(cut -d' ' -f1-3 /proc/loadavg)"
            echo "nproc=$(nproc)"
            echo "time_wait=$(ss -tan 2>/dev/null | grep -c TIME-WAIT || echo n/a)"
            echo "conntrack=$(cat /proc/sys/net/netfilter/nf_conntrack_count 2>/dev/null || echo n/a)/$(cat /proc/sys/net/netfilter/nf_conntrack_max 2>/dev/null || echo n/a)"
            echo "port_range=$(cat /proc/sys/net/ipv4/ip_local_port_range 2>/dev/null || echo n/a)"
        } > "$env_file"

        # POSITIONAL runtime and mode: run-calibration.sh takes
        # `<runtime> <mode> [options]`, and rejects --mode/--runtime as
        # unknown options.
        if ./run-calibration.sh "$rt" bootstrap \
                --rate 200 --duration 4m --from 1 --run-id "$run_id" \
                --conditions "validation-run,barred-from-baselines,plan-${PLAN_HASH:0:12},session-${SESSION}"
        then
            [ -d "runs/$run_id" ] && cp "$env_file" "runs/$run_id/environment.txt"
            rm -f "$env_file"
            DONE_THIS_RUN=$(( DONE_THIS_RUN + 1 ))

            # Judge IMMEDIATELY: a rejected runtime must stop now, not at the
            # end of a 13-hour campaign.
            verdict=$(python3 accept_run.py "$run_id" 2>&1)
            echo "$verdict"
            if echo "$verdict" | grep -q "=> ACCEPTED"; then
                PASSED[$rt]=$(( PASSED[$rt] + 1 ))
                NEED[$rt]=$(( NEED[$rt] - 1 ))
                TOTAL=$(( TOTAL - 1 ))
                echo "=== PASS $run_id (${PASSED[$rt]}/$CLEAN_N for $rt) ==="
            elif echo "$verdict" | grep -q "=> JOINT-GATE FAILURE"; then
                TOTAL=$(( TOTAL - NEED[$rt] ))
                NEED[$rt]=0
                echo "=== REJECTED: $rt fails a gate on $run_id ==="
                echo "    Pre-declared early termination. This runtime's arm stops."
                echo "    The thresholds are NOT re-fitted and NOT widened."
            else
                # Inadmissible: preserved, not counted, retried in position by
                # the next round.
                echo "=== INVALID $run_id (retained, retried in position) ==="
            fi
        else
            rm -f "$env_file"
            echo "=== FAILED $run_id (harness error, retained, retried in position) ==="
            DONE_THIS_RUN=$(( DONE_THIS_RUN + 1 ))
        fi
        echo
    done
    [ "$progressed" = "1" ] || break
done

echo "=== CLEAN ARM SESSION $SESSION COMPLETE ==="
for rt in $ORDER; do
    echo "   $rt: ${PASSED[$rt]}/$CLEAN_N passing"
done
