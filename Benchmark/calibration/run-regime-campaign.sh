#!/usr/bin/env bash
# Story 10.4b Phase 2a -- the regime discovery campaign.
#
# One run every INTERVAL minutes, alternating go and python, stopping at
# STOP_TRANSITIONS counted host transitions or MAX attempts. Spread rather
# than back to back because the observed transition period is HOURS: 24
# consecutive runs would span under 4 and could plausibly capture nothing.
#
# Every attempt is RETAINED, admissible or not. A run that fails is evidence
# about the host, and dropping it would bias the transition count.
#
# These runs declare `regime-diagnostic`, a MARKER: they must declare a class
# to be admissible at all, and a consumer filtering on `validation-run` alone
# would otherwise pull them into the clean corpus. records.run_corpus tests
# markers first, so they cannot reach the clean statistics, the band fit or
# any published baseline.
#
# Usage: ./run-regime-campaign.sh [--max N] [--interval MIN] [--session N]
#                                 [--dry-run]
set -uo pipefail
cd "$(dirname "$0")"

MAX=24
INTERVAL=30          # minutes between run STARTS
STOP_TRANSITIONS=3
SESSION=2
DRY=0

while [ $# -gt 0 ]; do
    case "$1" in
        --max) MAX="$2"; shift 2 ;;
        --interval) INTERVAL="$2"; shift 2 ;;
        --session) SESSION="$2"; shift 2 ;;
        --stop-transitions) STOP_TRANSITIONS="$2"; shift 2 ;;
        --dry-run) DRY=1; shift ;;
        *) echo "unknown option: $1" >&2; exit 2 ;;
    esac
done

PLAN_HASH=$(python3 -c 'import validation_plan as v; print(v.committed()["registration"]["content_sha256"])') || exit 1

# A 12-hour campaign cannot rest on one `kubectl port-forward`: it drops, and
# every subsequent run would fail at `start failed` with no load offered. Keep
# one alive and re-establish it between runs.
CP="${CP:-http://127.0.0.1:18080}"
PF_PID=""
ensure_cp() {
    curl -s -m 5 "$CP/api/status" >/dev/null 2>&1 && return 0
    [ -n "$PF_PID" ] && kill "$PF_PID" 2>/dev/null
    kubectl -n cloudbench port-forward svc/control-plane 18080:8080 \
        >/dev/null 2>&1 &
    PF_PID=$!
    local i
    for i in 1 2 3 4 5 6 7 8 9 10; do
        sleep 2
        curl -s -m 5 "$CP/api/status" >/dev/null 2>&1 && return 0
    done
    return 1
}
trap '[ -n "$PF_PID" ] && kill "$PF_PID" 2>/dev/null' EXIT
LOG="campaign-phase2a-$(date -u +%Y%m%dT%H%M%SZ).log"

echo "Phase 2a regime campaign"
echo "  max attempts     : $MAX"
echo "  interval         : ${INTERVAL}m between starts"
echo "  stop at          : $STOP_TRANSITIONS counted host transitions"
echo "  plan hash        : ${PLAN_HASH:0:12}"
echo "  log              : $LOG"
echo

# Co-tenant load is a declared condition of this campaign, not a nuisance:
# the ratification requires a node with nothing else scheduled, and a second
# kind cluster is present. Record what it was doing at the start.
cotenant() {
    local t
    for t in $(docker ps --format '{{.Names}}' 2>/dev/null | grep -v '^cloudbench-' || true); do
        echo "  co-tenant: $t $(docker stats --no-stream --format '{{.CPUPerc}} {{.MemUsage}}' "$t" 2>/dev/null)"
    done
}
cotenant | tee -a "$LOG"

attempt=0
transitions=0
while [ "$attempt" -lt "$MAX" ]; do
    attempt=$((attempt + 1))
    # Alternate so a host event is bracketed to within one interval in BOTH
    # runtimes, which is what lets the cross-runtime dedup rule fire.
    if [ $((attempt % 2)) -eq 1 ]; then rt=go; else rt=python; fi

    started=$(date +%s)
    run_id="$(date -u +%Y%m%dT%H%M%SZ)-${rt}-validation-r$((100 + attempt))"
    conds="validation-run,regime-diagnostic,barred-from-baselines,plan-${PLAN_HASH:0:12},session-${SESSION},phase-2a,attempt-${attempt}"

    echo "[$(date -u +%H:%M:%SZ)] attempt $attempt/$MAX  $rt  $run_id" | tee -a "$LOG"
    if [ "$DRY" != "1" ] && ! ensure_cp; then
        # Retained as an attempt: a run that could not start is evidence
        # about the host, and silently skipping it would bias the schedule.
        echo "  SKIPPED: control plane unreachable" | tee -a "$LOG"
        sleep 60
        continue
    fi
    if [ "$DRY" = "1" ]; then
        echo "  (dry run: not executing)" | tee -a "$LOG"
    else
        ./run-calibration.sh "$rt" bootstrap \
            --rate 200 --duration 4m --from 1 \
            --run-id "$run_id" --conditions "$conds" \
            >>"$LOG" 2>&1
        echo "  exit=$?" | tee -a "$LOG"
    fi

    # Classify what exists so far. The stopping rule reads the SAME code the
    # report does -- a second implementation would be a second thing to drift.
    if [ "$DRY" != "1" ]; then
        # Over THIS campaign's own runs. The historical clean corpus already
        # holds one counted transition and is not the thing being collected.
        # NO try/except and NO 2>/dev/null. Both were here, and together
        # they turned a crash into the string "0": transitions() returns two
        # values and this snippet unpacked three, so every evaluation during
        # the 2026-12-25 campaign raised ValueError, printed 0, and logged
        # "counted host transitions so far: 0" as though it were a reading.
        # The stopping rule could not fire for the whole run. A failure here
        # must stop the campaign, because a stopping rule that cannot be
        # evaluated is not a stopping rule.
        if ! transitions=$(python3 -c '
import records, regime
found, events = regime.transitions(
    regime.collect(("go", "python"), records.CORPUS_DIAGNOSTIC))
print(len(events))
'); then
            echo "ABORTING: the stopping rule could not be evaluated at attempt $attempt" | tee -a "$LOG"
            exit 1
        fi
        case "$transitions" in
            ''|*[!0-9]*)
                echo "ABORTING: the stopping rule returned a non-count: $transitions" | tee -a "$LOG"
                exit 1 ;;
        esac
        echo "  counted host transitions so far: $transitions" | tee -a "$LOG"
        if [ "$transitions" -ge "$STOP_TRANSITIONS" ]; then
            echo "STOPPING: $transitions counted transitions reached at attempt $attempt" | tee -a "$LOG"
            break
        fi
    fi

    [ "$attempt" -ge "$MAX" ] && break
    # Pace from the START of the run, so a slow run shortens the gap rather
    # than pushing the whole schedule out past the 12-hour budget.
    elapsed=$(( $(date +%s) - started ))
    wait_s=$(( INTERVAL * 60 - elapsed ))
    if [ "$wait_s" -gt 0 ]; then
        echo "  sleeping ${wait_s}s until the next start" | tee -a "$LOG"
        [ "$DRY" = "1" ] || sleep "$wait_s"
    else
        echo "  run took ${elapsed}s, longer than the interval: starting next immediately" | tee -a "$LOG"
    fi
done

echo | tee -a "$LOG"
echo "Phase 2a finished: $attempt attempt(s), $transitions counted transition(s)" | tee -a "$LOG"
# --diagnostic is REQUIRED here. Without it regime.py reports the historical
# CLEAN corpus -- the campaign driver would end by analysing a different set
# of runs than the one it just produced, and say nothing about either.
# test_regime.py holds this line to carrying the flag.
[ "$DRY" = "1" ] || python3 regime.py --diagnostic 2>&1 | tee -a "$LOG"
