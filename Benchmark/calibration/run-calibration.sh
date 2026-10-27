#!/usr/bin/env bash
# run-calibration.sh -- one calibration run of one `catalog` runtime, Story 7
# (spec-autoscaler-readiness, CAP-8).
#
# A repeat has to be a re-run of one command rather than a remembered
# sequence of steps: CAP-8 requires the same load, image-cache state and
# node conditions across runtimes, and a hand-driven sequence is where that
# stops being true. Everything that identifies a run -- runtime, image
# digest, offered rate, CPU limit, replica counts, conditions, UTC start and
# end -- is written beside the JSONL so a preset can name the run that
# produced it.
#
# Usage:
#   ./run-calibration.sh <runtime> <mode> [options]
#
#   <runtime>  go | java | node | python
#   <mode>     bootstrap   one pod, no scale: produces the runtime's warm
#                          baseline from the steady tail of the series
#              scale       record a scale-out from --from to --to replicas
#
# Options:
#   --rate N          offered req/s through the Workload API (required)
#   --duration D      recorder duration, Go duration (default 4m bootstrap,
#                     3m scale)
#   --interval D      sampling cadence (default: the recorder's own)
#   --from N          replicas before a scale run (default 1)
#   --to N            replicas to scale to in a scale run (default 2)
#   --settle D        seconds of load before the recorder starts (default 30)
#   --repeat N        repeat number, recorded in the run id (default 1)
#   --conditions CSV  extra condition names, appended to the derived ones
#   --run-id ID       override the generated run id
#   --cp URL          control-plane base URL (default http://127.0.0.1:18080)
#
# The control-plane must be reachable (a port-forward is fine) and all four
# images must already be loaded into the cluster:
#   make load-images-kind && make load-calibration-images-kind
set -uo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BENCHMARK="$(cd "$HERE/.." && pwd)"
NS=cloudbench
SERVICE=catalog

RUNTIME="${1:-}"
MODE="${2:-}"
shift 2 2>/dev/null || true

RATE=""
DURATION=""
INTERVAL=""
FROM=1
TO=2
SETTLE=30
REPEAT=1
EXTRA_CONDITIONS=""
RUN_ID=""
CP="http://127.0.0.1:18080"

while [ $# -gt 0 ]; do
        case "$1" in
        --rate) RATE="$2"; shift 2 ;;
        --duration) DURATION="$2"; shift 2 ;;
        --interval) INTERVAL="$2"; shift 2 ;;
        --from) FROM="$2"; shift 2 ;;
        --to) TO="$2"; shift 2 ;;
        --settle) SETTLE="$2"; shift 2 ;;
        --repeat) REPEAT="$2"; shift 2 ;;
        --conditions) EXTRA_CONDITIONS="$2"; shift 2 ;;
        --run-id) RUN_ID="$2"; shift 2 ;;
        --cp) CP="$2"; shift 2 ;;
        *) echo "unknown option $1" >&2; exit 2 ;;
        esac
done

die() { echo "run-calibration: $*" >&2; exit 1; }

case "$RUNTIME" in
go) IMAGE="cloudbench/catalog:dev" ;;
java | node | python) IMAGE="cloudbench/catalog-$RUNTIME:dev" ;;
*) die "runtime must be go|java|node|python (got \"$RUNTIME\")" ;;
esac
case "$MODE" in
bootstrap) [ -n "$DURATION" ] || DURATION=4m ;;
scale) [ -n "$DURATION" ] || DURATION=3m ;;
*) die "mode must be bootstrap|scale (got \"$MODE\")" ;;
esac
[ -n "$RATE" ] || die "--rate is required: CAP-8 compares runtimes at ONE offered rate"

THRESHOLDS="$HERE/thresholds/$RUNTIME.yaml"
[ "$MODE" = "bootstrap" ] && THRESHOLDS="$HERE/thresholds/bootstrap.yaml"
[ -f "$THRESHOLDS" ] || die "no thresholds file at $THRESHOLDS"

[ -n "$RUN_ID" ] || RUN_ID="$(date -u +%Y%m%dT%H%M%SZ)-$RUNTIME-$MODE-r$REPEAT"
OUT="$HERE/runs/$RUN_ID"
mkdir -p "$OUT" || die "cannot create $OUT"

# Conditions the operator declares because the recorder cannot read them
# (its own --conditions doc says so). image-cached is true by construction:
# every image is loaded into the node before the first run and never
# pulled during one.
CONDITIONS="runtime-$RUNTIME,rate-$RATE,cpu-limit-250m,image-cached,single-node,serialised-runs,mode-$MODE"
[ -n "$EXTRA_CONDITIONS" ] && CONDITIONS="$CONDITIONS,$EXTRA_CONDITIONS"

api() { # api <method> <path> [body]
        if [ -n "${3:-}" ]; then
                curl -sS --max-time 15 -X "$1" -H 'Content-Type: application/json' -d "$3" "$CP$2"
        else
                curl -sS --max-time 15 -X "$1" "$CP$2"
        fi
}

stop_load() { api POST /api/workload/stop >/dev/null 2>&1; }
cleanup() {
        stop_load
        echo "run-calibration: load stopped"
}
trap cleanup EXIT

echo "== run $RUN_ID"
echo "   runtime=$RUNTIME image=$IMAGE mode=$MODE rate=$RATE duration=$DURATION"

# --- the runtime under test -------------------------------------------
# Image override on the shipped Deployment, which is the whole deployment
# difference (calibration/README.md): nothing else about the pod changes,
# so a comparison across runtimes is not also a comparison of pod specs.
kubectl -n "$NS" scale "deployment/$SERVICE" --replicas="$FROM" >/dev/null || die "scale to $FROM failed"
kubectl -n "$NS" set image "deployment/$SERVICE" "$SERVICE=$IMAGE" >/dev/null || die "set image failed"
kubectl -n "$NS" rollout status "deployment/$SERVICE" --timeout=300s >/dev/null || die "rollout did not complete"
READY="$(kubectl -n "$NS" get deployment "$SERVICE" -o jsonpath='{.status.readyReplicas}')"
[ "$READY" = "$FROM" ] || die "expected $FROM ready replicas, got ${READY:-0}"

IMAGE_DIGEST="$(kubectl -n "$NS" get pods -l "app.kubernetes.io/name=$SERVICE" \
        -o jsonpath='{.items[0].status.containerStatuses[0].imageID}')"
CPU_LIMIT="$(kubectl -n "$NS" get deployment "$SERVICE" \
        -o jsonpath='{.spec.template.spec.containers[0].resources.limits.cpu}')"

# --- load -------------------------------------------------------------
# start BEFORE set_rate: set_rate is rejected with `workload_not_running`
# while the generator is stopped (api/workload.go), so setting the rate
# first silently leaves the previous run's rate in place -- which is how
# this story's first rate ladder came back with four identical rungs.
api POST /api/workload/stop >/dev/null 2>&1
api POST /api/workload/start >/dev/null || die "start failed"
RATE_SET="$(api POST /api/workload/rate "{\"rate\":$RATE}")"
case "$RATE_SET" in
*'"rate":'*) : ;;
*) die "set_rate did not take effect: $RATE_SET" ;;
esac
echo "   settling ${SETTLE}s at $RATE req/s"
sleep "$SETTLE"
STATUS_BEFORE="$(api GET /api/workload/status)"
echo "   workload: $STATUS_BEFORE"
# A run whose generator never reached the requested rate is not a run at
# that rate, and a preset derived from it would name a load that never
# happened. Refuse rather than record it.
ACHIEVED="$(printf '%s' "$STATUS_BEFORE" | sed -n 's/.*"achieved_rate":\([0-9.]*\).*/\1/p')"
awk -v a="$ACHIEVED" -v r="$RATE" 'BEGIN { exit (a >= 0.95 * r) ? 0 : 1 }' ||
        die "generator achieved only $ACHIEVED of $RATE req/s after ${SETTLE}s -- the backend is saturated at this rate, so this is not a run at $RATE"

# --- record -----------------------------------------------------------
STARTED_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
RECORDER_ARGS=(
        --thresholds "$THRESHOLDS"
        --service "$SERVICE"
        --duration "$DURATION"
        --conditions "$CONDITIONS"
        --output-dir "$OUT"
)
[ -n "$INTERVAL" ] && RECORDER_ARGS+=(--interval "$INTERVAL")
[ "$MODE" = "scale" ] && RECORDER_ARGS+=(--scale-to "$TO")

( cd "$BENCHMARK" && go run ./cmd/scaleout-recorder "${RECORDER_ARGS[@]}" ) 2>&1 | tee "$OUT/recorder.log"
RECORDER_EXIT="${PIPESTATUS[0]}"
ENDED_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"

STATUS_AFTER="$(api GET /api/workload/status)"
stop_load

# --- provenance -------------------------------------------------------
# Everything a preset must be able to cite about the run behind it.
cat > "$OUT/run.json" <<JSON
{
  "run_id": "$RUN_ID",
  "story": "spec-autoscaler-readiness Story 7 / sprint 8.7",
  "runtime": "$RUNTIME",
  "mode": "$MODE",
  "image": "$IMAGE",
  "image_digest": "$IMAGE_DIGEST",
  "cpu_limit": "$CPU_LIMIT",
  "offered_rate": $RATE,
  "replicas_from": $FROM,
  "replicas_to": $([ "$MODE" = "scale" ] && echo "$TO" || echo "$FROM"),
  "duration": "$DURATION",
  "settle_seconds": $SETTLE,
  "repeat": $REPEAT,
  "conditions": "$CONDITIONS",
  "thresholds": "$(basename "$THRESHOLDS")",
  "started_at": "$STARTED_AT",
  "ended_at": "$ENDED_AT",
  "workload_status_before": $STATUS_BEFORE,
  "workload_status_after": $STATUS_AFTER,
  "recorder_exit": $RECORDER_EXIT
}
JSON

echo "   artifacts: $OUT"
[ "$RECORDER_EXIT" -eq 0 ] || die "recorder exited $RECORDER_EXIT"
