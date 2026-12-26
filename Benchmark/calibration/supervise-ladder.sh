#!/usr/bin/env bash
# Keep the instability ladder running across terminal and agent restarts.
#
# The ladder was launched once with `setsid nohup` and still died when the
# session that started it was torn down, taking the control-plane port-forward
# with it -- and the port-forward is what the harness drives load through, so
# losing it silently turns every subsequent run into a run that offers load
# nothing receives. This script exists for both halves of that:
#
#   * it re-establishes the port-forward before every attempt, and
#   * it re-invokes the ladder, which resumes from the runs on disk, until the
#     schedule is satisfied.
#
# Run it as a transient systemd user unit so it lives in its own cgroup:
#
#   systemd-run --user --unit=cloudbench-ladder --same-dir \
#       --setenv=ARM=a-only ./supervise-ladder.sh
#   journalctl --user -u cloudbench-ladder -f
#
# It stops for exactly three reasons, and says which: the schedule is
# satisfied, the ladder fail-fasted on a broken pipeline (exit 3), or the
# attempt budget is spent. It never stops for a scientific result.

set -uo pipefail
cd "$(dirname "$0")"

NS=cloudbench
PF_PORT=18080
MAX_ATTEMPTS="${MAX_ATTEMPTS:-40}"
SESSION="${SESSION:-1}"
# Which arm. a-only holds intervention B, whose three declared magnitudes
# measured 7.90, 6.88 and 6.87 cores -- saturated and non-monotone -- so its
# ladder has one effective rung in the quantity its own witness measures.
ARM="${ARM:-a-only}"
LOG="${LOG:-/tmp/cb-logs/ladder-supervised.log}"
mkdir -p "$(dirname "$LOG")"

say() { echo "[supervisor $(date -u +%H:%M:%S)] $*" | tee -a "$LOG"; }

# `systemd-run --user` starts the unit with a minimal PATH -- no
# /usr/local/go/bin -- and the recorder is invoked as `go run`. The first
# supervised launch therefore drove 13 attempts, each one warming up for
# 2m45s and then exiting 127, recording nothing for 1.5 hours. Do not
# inherit that: put the usual toolchain directories on PATH, then refuse
# to start at all if anything is still missing, rather than discovering it
# once per attempt.
for d in /usr/local/go/bin "$HOME/go/bin" /usr/local/bin /usr/bin /bin; do
    case ":$PATH:" in *":$d:"*) ;; *) PATH="$PATH:$d" ;; esac
done
export PATH
missing=""
for tool in go kubectl curl python3; do
    command -v "$tool" >/dev/null 2>&1 || missing="$missing $tool"
done
if [ -n "$missing" ]; then
    say "REFUSING TO START: not on PATH:$missing"
    say "PATH=$PATH"
    say "Nothing can be recorded without these, and retrying cannot find"
    say "them. Fix the environment and re-launch."
    exit 2
fi

ensure_port_forward() {
    if curl -sS --max-time 5 -o /dev/null "http://127.0.0.1:$PF_PORT/healthz"; then
        return 0
    fi
    say "port-forward is down; re-establishing"
    pkill -f "port-forward svc/control-plane $PF_PORT:8080" 2>/dev/null
    sleep 2
    setsid nohup kubectl -n "$NS" port-forward "svc/control-plane" \
        "$PF_PORT:8080" >/dev/null 2>&1 < /dev/null &
    for _ in $(seq 1 30); do
        sleep 2
        curl -sS --max-time 5 -o /dev/null "http://127.0.0.1:$PF_PORT/healthz" \
            && { say "port-forward is up"; return 0; }
    done
    say "port-forward would not come up"
    return 1
}

attempt=0
while [ "$attempt" -lt "$MAX_ATTEMPTS" ]; do
    attempt=$(( attempt + 1 ))

    remaining="$(./run-instability-ladder.sh --arm "$ARM" --resume-only 2>/dev/null \
                 | sed -n 's/.*, \([0-9]*\) outstanding/\1/p')"
    say "attempt $attempt/$MAX_ATTEMPTS, arm=$ARM, ${remaining:-?} slot(s) outstanding"
    if [ "${remaining:-1}" = "0" ]; then
        say "SCHEDULE SATISFIED -- every slot has an admissible run"
        exit 0
    fi

    ensure_port_forward || { say "retrying after a pause"; sleep 60; continue; }

    ./run-instability-ladder.sh --arm "$ARM" --session "$SESSION" >> "$LOG" 2>&1
    rc=$?
    case "$rc" in
        0) say "ladder returned 0" ;;
        3) say "FAIL-FAST: the ladder stopped on a broken pipeline."
           say "Every attempt is retained. Not restarting: a run of"
           say "inadmissible runs is a fault to look at, not to retry."
           exit 3 ;;
        *) say "ladder exited $rc; will re-invoke and resume" ; sleep 30 ;;
    esac
done
say "attempt budget spent with slots still outstanding"
exit 1
