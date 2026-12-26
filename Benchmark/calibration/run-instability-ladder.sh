#!/usr/bin/env bash
# The controlled-instability arm: inject a KNOWN disturbance inside the
# selected window and see whether the frozen gates fire.
#
# Two interventions, each with a magnitude ladder, each verified by a witness
# that does NOT read p95 -- otherwise a gate firing would be its own evidence
# that the disturbance happened.
#
#   A  offered-rate step, 200 -> 200+delta -> 200 req/s, through the Workload
#      API. Witness: the served-rate series.
#   B  a co-scheduled CPU competitor on the same node, scaled up for the
#      window and back to zero after. Witness: the competitor's own observed
#      CPU, captured mid-window. Chosen over CB AD-5's cpu-stress because the
#      Fault API carries target and fault_type only -- "magnitudes are not
#      this package's concern" -- so it cannot drive a magnitude ladder, and
#      over kubectl exec because cloudbench/catalog:dev carries no shell.
#
# The injection window is DECLARED in each run's own conditions before the run
# starts, and the stepper obeys the declaration by watching the series' own
# seconds_since_start. The declaration is therefore authoritative and a run
# cannot be reclassified afterwards.
#
# Usage: ./run-instability-ladder.sh [--session N] [--max N] [--plan-only]

set -uo pipefail
cd "$(dirname "$0")"
die() { echo "run-instability-ladder: $*" >&2; exit 1; }

SESSION=1 ; MAX=0 ; PLAN_ONLY=0 ; RESUME_ONLY=0 ; ONLY= ; ARM=full
while [ $# -gt 0 ]; do
    case "$1" in
        --session) SESSION="$2"; shift 2 ;;
        --max) MAX="$2"; shift 2 ;;
        --plan-only) PLAN_ONLY=1; shift ;;
        --resume-only) RESUME_ONLY=1; shift ;;
        --only) ONLY="$2"; shift 2 ;;
        --arm) ARM="$2"; shift 2 ;;
        -h|--help) sed -n '2,24p' "$0"; exit 0 ;;
        *) die "unknown argument $1" ;;
    esac
done

python3 validation_plan.py >/dev/null || die "validation-plan.json is not current"
PLAN_HASH=$(python3 -c 'import validation_plan as v; print(v.committed()["registration"]["content_sha256"])')
REPEATS=$(python3 -c 'import validation_plan as v; print(v.REPEATS_PER_RUNG)')
CONTROLS=$(python3 -c 'import validation_plan as v; print(v.NEGATIVE_CONTROLS_PER_RUNTIME)')
ORDER=$(python3 - "$SESSION" <<'PY'
import random, sys, validation_plan
rts = list(validation_plan.RUNTIMES)
random.Random(int(sys.argv[1])).shuffle(rts)
print(" ".join(rts))
PY
)

# The ladder. Three rungs each, as the plan declares.
A_MAGNITUDES="20 40 80"          # req/s added to the offered 200
B_MAGNITUDES="8 16 32"           # competitor cores requested on the node

# The window opens at 40% from the end of a 240-sample run: sample 144. The
# injection sits well inside it and ends before the series does, so the gates
# see a disturbance surrounded by steady samples rather than a truncated tail.
INJECT_FROM=160
INJECT_TO=185
# Enough tries at 2 s to cover the ~25 s before a competitor is observable.
WITNESS_POLL_TRIES=20

CP="http://127.0.0.1:18080"
NS=cloudbench
COMPETITOR=cloudbench-cpu-competitor

competitor_up() {   # $1 = cores
    kubectl -n "$NS" delete deploy "$COMPETITOR" --ignore-not-found >/dev/null 2>&1
    kubectl -n "$NS" create deployment "$COMPETITOR" \
        --image=cloudbench/catalog-python:dev --replicas="$1" \
        -- python3 -c '
while True:
    pass' >/dev/null 2>&1 \
        || return 1
    kubectl -n "$NS" patch deploy "$COMPETITOR" --type=json \
        -p '[{"op":"add","path":"/spec/template/spec/containers/0/imagePullPolicy","value":"Never"}]' \
        >/dev/null 2>&1
    return 0
}
competitor_down() {
    kubectl -n "$NS" delete deploy "$COMPETITOR" --ignore-not-found >/dev/null 2>&1
}
trap competitor_down EXIT

# Fire one intervention once the run's own series reaches the declared window.
stepper() {   # $1 = run dir, $2 = kind, $3 = magnitude
    local dir="$1" kind="$2" mag="$3" secs=0 tries=0
    while [ "$tries" -lt 900 ]; do
        secs=$(python3 - "$dir" <<'PY'
import glob, json, os, sys
paths = sorted(glob.glob(os.path.join(sys.argv[1], "scaleout-samples-*.jsonl")))
if not paths:
    print(-1); raise SystemExit
last = -1
with open(paths[0]) as fh:
    for line in fh:
        line = line.strip()
        if line:
            try:
                last = json.loads(line).get("seconds_since_start", last)
            except Exception:
                pass
print(last)
PY
)
        awk -v s="$secs" -v f="$INJECT_FROM" 'BEGIN{exit !(s>=f)}' && break
        tries=$(( tries + 1 )); sleep 1
    done
    [ "$tries" -lt 900 ] || { echo "   stepper: the window never arrived"; return 1; }

    echo "   stepper: injecting $kind magnitude $mag at ${secs}s"
    case "$kind" in
        A) curl -sS --max-time 15 -X POST -H 'Content-Type: application/json' \
               -d "{\"rate\":$(( 200 + mag ))}" "$CP/api/workload/rate" >/dev/null ;;
        B) competitor_up "$mag" || echo "   stepper: competitor failed to start" ;;
    esac

    # In-window witness, independent of p95.
    #
    # POLLED, not captured at a fixed offset. A competitor is NOT visible to
    # `kubectl top` until roughly 25 s after creation -- measured: none at
    # t+5/10/15/20 s, first reading at t+25 s -- while a fixed mid-window
    # capture landed at 12.5 s and reported "none" every time. The B32
    # diagnostic came back CONFOUNDED for exactly that reason, with both gates
    # firing hard and the witness claiming the competitor never ran.
    #
    # The poll also guards STALE entries: for a while after a delete,
    # metrics-server still lists the previous deployment's pods, and a sum
    # over them double-counts -- 64 pods and 15769m were reported for a
    # 32-replica deployment at t+25 s, settling to 32 pods and 7115m by
    # t+50 s. So a reading is only accepted once the pod count it is summed
    # over matches the replica count actually asked for.
    witness_cpu=none ; witness_pods=0 ; witness_at=
    if [ "$kind" = "B" ]; then
        for _ in $(seq 1 "$WITNESS_POLL_TRIES"); do
            read -r wc wn <<<"$(kubectl -n "$NS" top pod -l app="$COMPETITOR" \
                --no-headers 2>/dev/null \
                | awk '{c+=$2} END{printf "%s %d", (NR?c:"none"), NR}')"
            if [ "${wn:-0}" = "$mag" ] && [ "$wc" != "none" ]; then
                witness_cpu="$wc" ; witness_pods="$wn"
                witness_at="$(python3 - "$dir" <<'PYEOF'
import glob, json, os, sys
paths = sorted(glob.glob(os.path.join(sys.argv[1], "scaleout-samples-*.jsonl")))
last = -1
if paths:
    with open(paths[0]) as fh:
        for line in fh:
            line = line.strip()
            if line:
                try:
                    last = json.loads(line).get("seconds_since_start", last)
                except Exception:
                    pass
print(last)
PYEOF
)"
                break
            fi
            witness_pods="${wn:-0}"
            sleep 2
        done
    else
        sleep $(( (INJECT_TO - INJECT_FROM) / 2 ))
    fi
    {
        echo "intervention=$kind magnitude=$mag"
        echo "at_seconds=$secs"
        echo "competitor_cpu=$witness_cpu"
        echo "competitor_pods=$witness_pods"
        echo "witness_at_seconds=${witness_at:-none}"
        echo "node_loadavg=$(cut -d' ' -f1-3 /proc/loadavg)"
        curl -sS --max-time 10 "$CP/api/workload/status" 2>/dev/null
        echo
    } > "$dir/intervention-witness.txt" 2>&1

    while :; do
        secs=$(python3 - "$dir" <<'PY'
import glob, json, os, sys
paths = sorted(glob.glob(os.path.join(sys.argv[1], "scaleout-samples-*.jsonl")))
last = -1
if paths:
    with open(paths[0]) as fh:
        for line in fh:
            line = line.strip()
            if line:
                try:
                    last = json.loads(line).get("seconds_since_start", last)
                except Exception:
                    pass
print(last)
PY
)
        awk -v s="$secs" -v t="$INJECT_TO" 'BEGIN{exit !(s>=t)}' && break
        sleep 1
    done

    echo "   stepper: clearing $kind at ${secs}s"
    case "$kind" in
        A) curl -sS --max-time 15 -X POST -H 'Content-Type: application/json' \
               -d '{"rate":200}' "$CP/api/workload/rate" >/dev/null ;;
        B) competitor_down ;;
    esac
}

# Build the schedule: controls first, so a disturbed session is caught before
# any injected run is read as evidence.
SCHEDULE=""
for rt in $ORDER; do
    for i in $(seq 1 "$CONTROLS"); do SCHEDULE="$SCHEDULE $rt:control:0:$i"; done
done
case "$ARM" in
    full|a-only) ;;
    *) die "unknown --arm $ARM (expected full or a-only)" ;;
esac
# a-only: the controls and intervention A, holding B. Intervention B's three
# declared magnitudes were measured to deliver 7.90, 6.88 and 6.87 cores --
# saturated and NON-MONOTONE -- so its ladder has one effective rung in the
# quantity its own witness measures, and 24 B runs would spend three hours
# producing rungs that differ by less than their own noise. Deferred by
# decision, recorded in diagnostics/shakedown/README.md, pending a re-specified
# magnitude axis. The A arm is unaffected and is proven end to end.
for rep in $(seq 1 "$REPEATS"); do
    for rt in $ORDER; do
        for m in $A_MAGNITUDES; do SCHEDULE="$SCHEDULE $rt:A:$m:$rep"; done
        if [ "$ARM" = "full" ]; then
            for m in $B_MAGNITUDES; do SCHEDULE="$SCHEDULE $rt:B:$m:$rep"; done
        fi
    done
done

# One targeted slot, for a diagnostic shakedown through exactly the code path
# the campaign uses. A repeat label that is not `r<n>` cannot satisfy a ladder
# slot, so a diagnostic can never be mistaken for published evidence.
[ -z "$ONLY" ] || SCHEDULE=" $ONLY"

count=$(echo $SCHEDULE | wc -w)
echo "instability ladder, session $SESSION"
echo "plan hash: ${PLAN_HASH:0:12}"
echo "A magnitudes: $A_MAGNITUDES req/s   B magnitudes: $B_MAGNITUDES cores"
echo "injection window: seconds_since_start $INJECT_FROM..$INJECT_TO (inside the selected window, which opens at 144)"
echo "scheduled: $count run(s)"
echo
if [ "$PLAN_ONLY" = "1" ]; then
    for item in $SCHEDULE; do echo "   would run: $item"; done
    exit 0
fi

# RESUME, derived from the runs on disk and never from a side file, so it
# survives a terminal or agent restart and cannot desync from the evidence.
# A schedule slot counts as done when a run exists for that exact
# runtime/intervention/magnitude/repeat AND accept_run judges it admissible.
# An inadmissible attempt is retained and its slot is retried.
# A slot is satisfied only by a run carrying a SCIENTIFICALLY USABLE
# classification, which is a stronger test than admissibility: an admissible
# run can still be CONFOUNDED or INEFFECTIVE, and neither measured the thing.
# The usable set lives in classify_instability.USABLE_VERDICTS so the runner
# and the supervisor cannot drift apart, and MISSED DETECTION and FALSE
# POSITIVE are in it -- re-running a legitimate negative result until it came
# out the other way would be fishing.
slot_done() {   # $1 = runtime, $2 = kind, $3 = magnitude, $4 = repeat
    local want="$1-instability-$2$3-r$4"
    for d in runs/*"$want"; do
        [ -d "$d" ] || continue
        [ -f "$d/run.json" ] || continue
        if python3 classify_instability.py "$(basename "$d")" --usable \
               >/dev/null 2>&1; then
            return 0
        fi
    done
    return 1
}

# FAIL-FAST on a broken pipeline, never on a scientific result. INADMISSIBLE
# means the run was not a measurement of the declared condition at all, and a
# run of them means the harness or the cluster is broken -- that is worth
# stopping for. A gate staying quiet on a verified disturbance is a MISSED
# DETECTION: a legitimate negative result, and exactly what the arm exists to
# establish, so it never stops anything.
CONSECUTIVE_INADMISSIBLE=0
FAIL_FAST_AFTER=3

if [ "$RESUME_ONLY" = "1" ]; then
    satisfied=0 ; outstanding=0
    for item in $SCHEDULE; do
        IFS=: read -r rt kind mag rep <<< "$item"
        if slot_done "$rt" "$kind" "$mag" "$rep"; then
            satisfied=$(( satisfied + 1 ))
            echo "   satisfied : $item"
        else
            outstanding=$(( outstanding + 1 ))
        fi
    done
    echo
    echo "resume: $satisfied of $count slot(s) satisfied on disk, $outstanding outstanding"
    exit 0
fi

n=0 ; done_already=0
for item in $SCHEDULE; do
    IFS=: read -r rt kind mag rep <<< "$item"
    if slot_done "$rt" "$kind" "$mag" "$rep"; then
        done_already=$(( done_already + 1 ))
        continue
    fi
    if [ "$MAX" != "0" ] && [ "$n" -ge "$MAX" ]; then
        echo "=== CAP REACHED: $n run(s) this invocation ==="; exit 0
    fi
    n=$(( n + 1 ))
    tag="$kind$mag-r$rep"
    run_id="$(date -u +%Y%m%dT%H%M%SZ)-${rt}-instability-${tag}"
    dir="runs/$run_id"
    conds="validation-run,instability-case,barred-from-baselines,plan-${PLAN_HASH:0:12},session-${SESSION},intervention-${kind},magnitude-${mag},injected-${INJECT_FROM}to${INJECT_TO}"

    echo "=== START $run_id (intervention $kind magnitude $mag) ==="
    ./run-calibration.sh "$rt" bootstrap --rate 200 --duration 4m --from 1 \
        --run-id "$run_id" --conditions "$conds" &
    harness=$!
    if [ "$kind" != "control" ]; then
        ( stepper "$dir" "$kind" "$mag" ) &
        step=$!
    else
        step=""
    fi
    wait "$harness"; rc=$?
    [ -z "$step" ] || wait "$step" 2>/dev/null
    competitor_down

    # The same environment capture the clean-arm driver writes. The ladder was
    # missing it, so when three runs collapsed there was nothing recorded to
    # tell a loaded node from a restarted control plane.
    {
        echo "loadavg=$(cut -d' ' -f1-3 /proc/loadavg)"
        echo "nproc=$(nproc)"
        echo "time_wait=$(ss -tan 2>/dev/null | grep -c TIME-WAIT)"
        echo "conntrack=$(cat /proc/sys/net/netfilter/nf_conntrack_count 2>/dev/null || echo na)"
        echo "control_plane_restarts=$(kubectl -n "$NS" get pods -l app.kubernetes.io/name=control-plane \
              -o jsonpath='{.items[*].status.containerStatuses[0].restartCount}' 2>/dev/null)"
    } > "$dir/environment.txt" 2>&1

    # A harness error is a failed attempt too, and it is the WORST kind: it
    # produced no measurement at all. This branch used to `continue` straight
    # past the fail-fast counter below, so a harness fault could not trip it
    # however often it repeated -- which is exactly what happened: 13
    # consecutive `go: command not found` exits ran for 1.5 hours under the
    # supervisor without stopping, because the counter only ever saw verdicts
    # and a run that cannot be recorded has no verdict to show. Count it here,
    # and let the shared fail-fast test below decide.
    if [ "$rc" != "0" ]; then
        echo "=== FAILED $run_id (harness error, retained) ==="
        CONSECUTIVE_INADMISSIBLE=$(( CONSECUTIVE_INADMISSIBLE + 1 ))
        echo "=== RETRY $run_id (retained, slot retried; $CONSECUTIVE_INADMISSIBLE failed attempt(s) in a row) ==="
        if [ "$CONSECUTIVE_INADMISSIBLE" -ge "$FAIL_FAST_AFTER" ]; then
            echo
            echo "=== FAIL-FAST: $CONSECUTIVE_INADMISSIBLE consecutive failed attempts ==="
            echo "The harness is exiting non-zero, so nothing is being"
            echo "recorded at all. Stopping rather than burning the rest of"
            echo "the schedule. Every attempt is retained; re-running this"
            echo "script resumes from the runs on disk."
            exit 3
        fi
        echo; continue
    fi
    verdict_out="$(python3 classify_instability.py "$run_id" 2>&1)"
    printf '%s\n' "$verdict_out"
    # Fail-fast counts every FAILED ATTEMPT, not only an inadmissible one: a
    # run of CONFOUNDED or UNREADABLE runs is just as much a broken pipeline,
    # and the B32 diagnostic came back CONFOUNDED from a witness fault rather
    # than anything scientific. A RESULT never increments it.
    if printf '%s' "$verdict_out" | grep -qE "=> (INADMISSIBLE|CONFOUNDED|INEFFECTIVE INTERVENTION|UNREADABLE)"; then
        CONSECUTIVE_INADMISSIBLE=$(( CONSECUTIVE_INADMISSIBLE + 1 ))
        echo "=== RETRY $run_id (retained, slot retried; $CONSECUTIVE_INADMISSIBLE failed attempt(s) in a row) ==="
        if [ "$CONSECUTIVE_INADMISSIBLE" -ge "$FAIL_FAST_AFTER" ]; then
            echo
            echo "=== FAIL-FAST: $CONSECUTIVE_INADMISSIBLE consecutive failed attempts ==="
            echo "The pipeline is not producing measurements of the declared"
            echo "condition. Stopping rather than burning the rest of the"
            echo "schedule. Every attempt is retained; re-running this script"
            echo "resumes from the runs on disk."
            exit 3
        fi
    else
        CONSECUTIVE_INADMISSIBLE=0
        echo "=== DONE $run_id ==="
    fi
    echo
done
echo "=== INSTABILITY LADDER SESSION $SESSION COMPLETE ==="
echo "    $n run(s) executed this invocation, $done_already slot(s) already satisfied on disk"
