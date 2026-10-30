#!/usr/bin/env bash
# run-replay.sh -- take one trace-replay run, Story 10
# (spec-autoscaler-readiness, CAP-9).
#
# One command, for the reason run-calibration.sh gives: a run that has to
# be reproduced from a remembered sequence of steps is a run that stops
# being reproducible. Everything that identifies the run -- the trace's
# seed, the service recorded, the scrape interval, the replica counts, the
# images, UTC start and end -- is written beside the artifacts so a later
# story can cite it.
#
# WHY THE REPLAY AND THE RECORDER RUN CONCURRENTLY. CAP-9 wants three
# figures. Two of them (stage timing error and the achieved-rate series)
# come out of cmd/profile-runner's own results artifact. The third -- how
# quickly each rate change takes effect -- has no source in that artifact:
# its `achieved_rate` is a cumulative average since the change, which
# converges with stage length and so cannot separate an instant switch
# from a 90ms one. The signal is cmd/scaleout-recorder's sample rows,
# whose RAW per-pod `request_count` differences into a served rate at the
# scrape interval's resolution. The recorder therefore has to be sampling
# WHILE the replay runs -- the two artifacts describe one run or they
# describe nothing. No new sampler and no generator change: that is what
# keeps this a check (AD-24's reasoning, Story 8.9's precedent).
#
# The service recorded is `frontend`, because that is the one the
# generator sends to (workloadgen posts /orders at frontend, AD-2), so its
# `cloudbench_requests_served_total` is the generator's own traffic
# arriving. The recorder's warmed judgement is deliberately inert here --
# see thresholds-inert.yaml.
#
# Usage:
#   ./run-replay.sh [options]
#
# Options:
#   --seed N          trace seed (default 20261030)
#   --stages N        trace stage count (default 2000)
#   --markers N       marker step pairs (default 12)
#   --interval D      recorder scrape interval; this IS the rate-change
#                     latency figure's resolution (default 250ms)
#   --pre-roll D      recorder seconds before the replay starts (default 15)
#   --post-roll D     recorder seconds after the replay ends (default 15)
#   --service NAME    service to record (default frontend)
#   --run-id ID       override the generated run id
#   --cp URL          control-plane base URL (default http://127.0.0.1:18080)
#
# The control-plane must be reachable (a port-forward is fine) and the
# benchmark already deployed:
#   make build-images && make load-images-kind && helm upgrade --install ...
#   kubectl -n cloudbench port-forward svc/control-plane 18080:8080
set -uo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BENCHMARK="$(cd "$HERE/.." && pwd)"
NS=cloudbench

SEED=20261030
STAGES=2000
MARKERS=12
INTERVAL=250ms
PRE_ROLL=15
POST_ROLL=15
SERVICE=frontend
RUN_ID=""
CP="http://127.0.0.1:18080"

while [ $# -gt 0 ]; do
        case "$1" in
        --seed) SEED="$2"; shift 2 ;;
        --stages) STAGES="$2"; shift 2 ;;
        --markers) MARKERS="$2"; shift 2 ;;
        --interval) INTERVAL="$2"; shift 2 ;;
        --pre-roll) PRE_ROLL="$2"; shift 2 ;;
        --post-roll) POST_ROLL="$2"; shift 2 ;;
        --service) SERVICE="$2"; shift 2 ;;
        --run-id) RUN_ID="$2"; shift 2 ;;
        --cp) CP="$2"; shift 2 ;;
        *) echo "unknown option $1" >&2; exit 2 ;;
        esac
done

die() { echo "run-replay: $*" >&2; exit 1; }

# RFC3339 with sub-second precision. `date -u +%N` is a GNU extension: on
# BSD/macOS date it is emitted LITERALLY, so the field would read
# "...T18:07:30.%NZ" and the two instants run.json records for the replay
# would be unparseable -- discovered only at analysis time. Probed once,
# with python3 (already required by this script) as the fallback. Whole
# seconds are never silently substituted: these two fields exist to locate
# the replay inside the recorder's series.
_nanos="$(date -u +%N 2>/dev/null)"
if [ "$_nanos" = "%N" ] || [ -z "$_nanos" ]; then
        now_rfc3339() { python3 -c "import datetime;print(datetime.datetime.now(datetime.timezone.utc).strftime('%Y-%m-%dT%H:%M:%S.%f')+'Z')"; }
else
        now_rfc3339() { date -u "+%Y-%m-%dT%H:%M:%S.%NZ"; }
fi

# Numeric before use, the same guard run-calibration.sh carries: a
# non-numeric value is interpolated into run.json and makes it
# unparseable, which is discovered only at analysis time -- after the
# cluster run is over.
for pair in "SEED:$SEED" "STAGES:$STAGES" "MARKERS:$MARKERS" "PRE_ROLL:$PRE_ROLL" "POST_ROLL:$POST_ROLL"; do
        name="${pair%%:*}"; val="${pair#*:}"
        case "$val" in
        "" | *[!0-9]*) die "--$(printf %s "$name" | tr '[:upper:]' '[:lower:]' | tr '_' '-') must be a whole number (got \"$val\")" ;;
        esac
done

THRESHOLDS="$HERE/thresholds-inert.yaml"
[ -f "$THRESHOLDS" ] || die "no inert thresholds file at $THRESHOLDS"

api() { # api <method> <path> [body]
        if [ -n "${3:-}" ]; then
                curl -sS --max-time 15 -X "$1" -H 'Content-Type: application/json' -d "$3" "$CP$2"
        else
                curl -sS --max-time 15 -X "$1" "$CP$2"
        fi
}

RECORDER_PID=""
cleanup() {
        api POST /api/workload/stop >/dev/null 2>&1
        [ -n "$RECORDER_PID" ] && kill "$RECORDER_PID" 2>/dev/null
        echo "run-replay: load stopped"
}
trap cleanup EXIT

# --- the control-plane, checked FIRST ----------------------------------
# A go build and a full pre-roll are spent before the first call that needs
# the control-plane, so an unreachable --cp (no port-forward, wrong port)
# otherwise fails minutes in, having started a recorder and left a
# half-written run directory behind it. GET /api/workload/status is
# read-only and changes no state.
api GET /api/workload/status >/dev/null 2>&1 ||
        die "control-plane unreachable at $CP -- start a port-forward first (kubectl -n $NS port-forward svc/control-plane 18080:8080) or pass --cp"

# The run directory is created only once the run can actually proceed, so a
# refused run leaves nothing behind to be mistaken for a measurement.
[ -n "$RUN_ID" ] || RUN_ID="$(date -u +%Y%m%dT%H%M%SZ)-trace-replay"
OUT="$HERE/runs/$RUN_ID"
mkdir -p "$OUT" || die "cannot create $OUT"

# --- the trace ---------------------------------------------------------
python3 "$HERE/gen-trace.py" --out-dir "$OUT" --seed "$SEED" \
        --stages "$STAGES" --markers "$MARKERS" || die "gen-trace failed"
CONFIGURED_SECONDS="$(python3 -c "import json,sys;print(json.load(open(sys.argv[1]))['configured_total_seconds'])" "$OUT/manifest.json")"
# The recorder is duration-bounded, so its duration has to cover the whole
# replay plus both rolls, or the series stops mid-trace and figure 3 loses
# the marker steps that fall after it.
#
# A replay takes LONGER than its configured total, by a per-stage cost that
# accumulates: the set_rate and status round trips between stages. The
# retained 2,000-stage run drifted +4.497s, a flat ~2.25ms per stage, and
# that alone ate 4.5s of a 15s post-roll -- so budgeting only `ceil()` plus
# the rolls scales wrong, and a larger --stages would stop the recorder
# mid-replay. DRIFT_PER_STAGE_MS is the measured figure, doubled for
# headroom, and the budget is proportional to the stage count rather than
# fixed.
DRIFT_PER_STAGE_MS=5
RECORD_SECONDS="$(python3 -c "
import math, sys
configured, stages, per_stage_ms, pre, post = (float(a) for a in sys.argv[1:6])
drift = stages * per_stage_ms / 1000.0
print(int(math.ceil(configured + drift)) + int(pre) + int(post))
" "$CONFIGURED_SECONDS" "$STAGES" "$DRIFT_PER_STAGE_MS" "$PRE_ROLL" "$POST_ROLL")"
[ -n "$RECORD_SECONDS" ] || die "could not compute the recorder duration from $OUT/manifest.json"

echo "== run $RUN_ID"
echo "   trace: seed $SEED, $STAGES stages, ${CONFIGURED_SECONDS}s configured"
echo "   record: $SERVICE for ${RECORD_SECONDS}s at $INTERVAL"

# --- binaries, BUILT before anything is timed --------------------------
# `go run` compiles first, and a cold compile is seconds. The recorder is
# started one pre-roll ahead of the replay, so a compile inside either
# launch would land inside the window the figures are measured over --
# figure 1 is a timing measurement and figure 3 joins two clocks across
# it. Building both up front takes the compiler out of the run.
BIN="$(mktemp -d)" || die "cannot create a build directory"
trap 'rm -rf "$BIN"; cleanup' EXIT
( cd "$BENCHMARK" && go build -o "$BIN/profile-runner" ./cmd/profile-runner ) || die "go build profile-runner failed"
( cd "$BENCHMARK" && go build -o "$BIN/scaleout-recorder" ./cmd/scaleout-recorder ) || die "go build scaleout-recorder failed"

# --- provenance read BEFORE the run ------------------------------------
REPLICAS="$(kubectl -n "$NS" get deploy -o jsonpath='{range .items[*]}{.metadata.name}={.status.readyReplicas}{" "}{end}')"
IMAGES="$(kubectl -n "$NS" get deploy -o jsonpath='{range .items[*]}{.spec.template.spec.containers[0].image}{" "}{end}')"
RECORDED_PODS="$(kubectl -n "$NS" get pods -l "app.kubernetes.io/name=$SERVICE" \
        --field-selector=status.phase=Running -o jsonpath='{range .items[*]}{.metadata.name}={.status.containerStatuses[0].restartCount}{" "}{end}')"
[ -n "$RECORDED_PODS" ] || die "no Running pod for service $SERVICE -- there is nothing to sample"

# --- load, then the recorder, then the replay --------------------------
# cmd/profile-runner issues its own start() before its first set_rate,
# because set_rate is rejected with `workload_not_running` while the
# generator is stopped (api/workload.go). This stop is NOT about clearing
# the configured rate and must not be described as if it were:
# Generator.Stop() touches `running`, `stop`, `wg` and `windowEnd` only, so
# `interval` and `targetRate` survive both Stop and Start. Whatever rate an
# earlier run left configured is therefore still in effect at the head of
# this one, until the first set_rate lands -- which is exactly why
# warnShortStages worst-cases the FIRST stage's composed floor at a 100ms
# wake period rather than reading a predecessor it does not have. What this
# stop actually buys is a known STATE: a generator left running by an
# interrupted earlier run would otherwise still be offering that rate while
# the recorder takes its pre-roll, putting load in the series before the
# replay starts.
api POST /api/workload/stop >/dev/null 2>&1

STARTED_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
"$BIN/scaleout-recorder" \
        --thresholds "$THRESHOLDS" \
        --service "$SERVICE" \
        --duration "${RECORD_SECONDS}s" \
        --interval "$INTERVAL" \
        --conditions "trace-replay,seed-$SEED,stages-$STAGES,interval-$INTERVAL,dial-off,single-node" \
        --output-dir "$OUT" >"$OUT/recorder.log" 2>&1 &
RECORDER_PID=$!

# The pre-roll is what gives figure 3 a left edge: the first derivable
# interval needs two ticks, and the plateau before the first marker step
# needs several. It also lets the clock alignment see enough rows to
# narrow the truncated-`ts` interval (see analyse-run.py's
# align_run_start).
echo "   pre-roll ${PRE_ROLL}s"
sleep "$PRE_ROLL"
kill -0 "$RECORDER_PID" 2>/dev/null || die "the recorder exited during the pre-roll; see $OUT/recorder.log"

REPLAY_STARTED_AT="$(now_rfc3339)"
"$BIN/profile-runner" \
        --control-plane-addr "$CP" \
        --profile "$OUT/trace.yaml" \
        --output "$OUT/profile-result-$RUN_ID.json" >"$OUT/profile-runner.log" 2>&1
REPLAY_EXIT=$?
REPLAY_ENDED_AT="$(now_rfc3339)"
echo "   replay exited $REPLAY_EXIT"

echo "   post-roll: waiting for the recorder to finish"
wait "$RECORDER_PID"
RECORDER_EXIT=$?
RECORDER_PID=""
ENDED_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"

# Interpolated RAW into the heredoc below, so a non-JSON body (an error
# page, a dropped port-forward's empty read, curl's own stderr) would make
# run.json unparseable -- and that is only discovered at analysis time,
# after the cluster run is spent. Validated here instead, with a literal
# `null` fallback, the same guard run-calibration.sh carries.
STATUS_AFTER="$(api GET /api/workload/status)"
if [ -z "$STATUS_AFTER" ] || ! printf '%s' "$STATUS_AFTER" | python3 -c "import json,sys; json.load(sys.stdin)" 2>/dev/null; then
        echo "run-replay: warning: GET /api/workload/status did not return JSON; recording null" >&2
        STATUS_AFTER=null
fi
RESTARTS_AFTER="$(kubectl -n "$NS" get pods -l "app.kubernetes.io/name=$SERVICE" \
        --field-selector=status.phase=Running -o jsonpath='{range .items[*]}{.metadata.name}={.status.containerStatuses[0].restartCount}{" "}{end}')"

cat > "$OUT/run.json" <<JSON
{
  "run_id": "$RUN_ID",
  "story": "spec-autoscaler-readiness Story 10 / sprint 8.10 (CAP-9)",
  "trace_seed": $SEED,
  "trace_stages": $STAGES,
  "trace_markers": $MARKERS,
  "service_recorded": "$SERVICE",
  "scrape_interval": "$INTERVAL",
  "record_seconds": $RECORD_SECONDS,
  "pre_roll_seconds": $PRE_ROLL,
  "post_roll_seconds": $POST_ROLL,
  "warmup_dial": "off",
  "replicas_ready": "$REPLICAS",
  "images": "$IMAGES",
  "recorded_pods_before": "$RECORDED_PODS",
  "recorded_pods_after": "$RESTARTS_AFTER",
  "started_at": "$STARTED_AT",
  "replay_started_at": "$REPLAY_STARTED_AT",
  "replay_ended_at": "$REPLAY_ENDED_AT",
  "ended_at": "$ENDED_AT",
  "workload_status_after": $STATUS_AFTER,
  "replay_exit": $REPLAY_EXIT,
  "recorder_exit": $RECORDER_EXIT,
  "thresholds": "thresholds-inert.yaml (sentinel; the warmed judgement is inert by construction)"
}
JSON

echo "   artifacts: $OUT"
# analyse-run.py exits non-zero for the one verdict it is allowed to make:
# an unreadable run, or the served-load rule saying the request path did not
# carry the trace. This script has no `set -e`, so that status has to be
# captured and propagated explicitly -- otherwise a run that measured
# nothing exits 0 and reads as a success.
python3 "$HERE/analyse-run.py" "$OUT" --json
ANALYSIS_EXIT=$?
[ "$REPLAY_EXIT" -eq 0 ] || die "cmd/profile-runner exited $REPLAY_EXIT -- the report above covers the stages that ran"
[ "$RECORDER_EXIT" -eq 0 ] || die "cmd/scaleout-recorder exited $RECORDER_EXIT"
[ "$ANALYSIS_EXIT" -eq 0 ] || die "analyse-run.py exited $ANALYSIS_EXIT -- see the FAIL line(s) above: this run is either unreadable or did not carry the trace"
echo "run-replay: $RUN_ID is readable and carried the trace; the three figures are above and in $OUT/report.json"
