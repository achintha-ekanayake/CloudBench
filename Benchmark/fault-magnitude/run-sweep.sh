#!/bin/sh
# run-sweep.sh -- drive ONE candidate latency delay end to end against one
# service and RECORD what happened. It judges nothing: no pass, no fail, no
# verdict. The decision rule (replicas_ready holds, p95 at least 2x the
# healthy baseline, offered/served/p95 all non-zero) is applied by a human
# reading the artifact, per the harness decision recorded in
# _bmad-output/specs/spec-observable-latency-fault/stories/2-measure-the-observable-delay.md
# -- which also records what that costs: there is no analyser and no
# make-verify target holding the rule, so the rule lives in prose.
#
# One candidate per invocation, the way probe/run-probe.sh takes one arm and
# one repeat. The reason is not style: --latency-delay is a flag on the
# fault-daemon DaemonSet, NOT a field on the inject request, so moving to the
# next candidate means `helm upgrade` and a daemon restart. A sweep is
# therefore a sequence of runs, and this script refuses to measure unless the
# LIVE DaemonSet already carries the candidate it was asked for.
#
# NOTE: the pod selector is app.kubernetes.io/name, not app. The first
# version of this script used app= and every pod-level check -- the restart
# comparison AND the pre-run phase precondition -- silently matched nothing
# and passed vacuously. Run 20261215T104614Z-catalog-5ms carries that empty
# evidence and is kept as recorded.
#
# Usage:
#   ./run-sweep.sh --delay 20ms [--service catalog] [--rate 50] [--hold 60]
#                  [--settle 20] [--sample 5] [--cp URL] [--ns NS] [--out DIR]
#
# Preconditions it REFUSES on, each with a reason written to refusal.json:
#   - the control plane is unreachable
#   - any HPA exists (another controller owning replicas makes replicas_ready
#     unreadable as a fault signal)
#   - the live DaemonSet's --latency-delay is absent or is not the candidate
#   - a fault is already active on the target
#   - the target has a pod that is not Running before the run starts
set -eu

HERE="$(cd "$(dirname "$0")" && pwd)"
DELAY=""; SERVICE="catalog"; RATE=50; HOLD=60; SETTLE=20; SAMPLE=5
CP="http://127.0.0.1:18080"; NS="cloudbench"; OUT=""; NOTE=""

while [ $# -gt 0 ]; do
	case "$1" in
	--delay) DELAY="$2"; shift 2 ;;
	--service) SERVICE="$2"; shift 2 ;;
	--rate) RATE="$2"; shift 2 ;;
	--hold) HOLD="$2"; shift 2 ;;
	--settle) SETTLE="$2"; shift 2 ;;
	--sample) SAMPLE="$2"; shift 2 ;;
	--cp) CP="$2"; shift 2 ;;
	--ns) NS="$2"; shift 2 ;;
	--out) OUT="$2"; shift 2 ;;
	--note) NOTE="$2"; shift 2 ;;
	*) echo "run-sweep: unknown argument $1" >&2; exit 2 ;;
	esac
done

[ -n "$DELAY" ] || { echo "run-sweep: --delay is required" >&2; exit 2; }

TS="$(date -u +%Y%m%dT%H%M%SZ)"
[ -n "$OUT" ] || OUT="$HERE/runs/$TS-$SERVICE-$DELAY"
mkdir -p "$OUT"
LOG="$OUT/run.log"
: >"$OUT/observations.jsonl"

jsonstr() { printf '%s' "$1" | python3 -I -c 'import json,sys; print(json.dumps(sys.stdin.read()))'; }

die() {
	echo "run-sweep: REFUSED -- $*" >&2
	printf '{"refused": true, "reason": %s, "delay": "%s", "service": "%s", "ts": "%s"}\n' \
		"$(jsonstr "$*")" "$DELAY" "$SERVICE" "$TS" >"$OUT/refusal.json"
	exit 1
}

say() { echo "$*" | tee -a "$LOG"; }

api() {
	_m="$1"; _p="$2"; _b="${3:-}"
	if [ "$_m" = "GET" ]; then
		curl -sS --max-time 20 "$CP$_p"
	else
		curl -sS --max-time 20 -X "$_m" -H 'Content-Type: application/json' \
			--data-binary "$_b" "$CP$_p"
	fi
}

# record <phase> <label> <json-value>
record() {
	printf '{"phase": "%s", "label": "%s", "t": "%s", "value": %s}\n' \
		"$1" "$2" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$3" >>"$OUT/observations.jsonl"
}

# The API server's own view, which is the cross-check the Metrics port cannot
# provide for itself: E1's Lifecycle row proves the port REPORTS a replica
# count, not that the number is right.
kube_view() {
	_ready="$(kubectl -n "$NS" get "deploy/$SERVICE" -o jsonpath='{.status.readyReplicas}' 2>/dev/null)"
	_desired="$(kubectl -n "$NS" get "deploy/$SERVICE" -o jsonpath='{.spec.replicas}' 2>/dev/null)"
	_restarts="$(kubectl -n "$NS" get pods -l "app.kubernetes.io/name=$SERVICE" \
		-o jsonpath='{range .items[*]}{.metadata.name}={.status.containerStatuses[0].restartCount};{end}' 2>/dev/null)"
	_phases="$(kubectl -n "$NS" get pods -l "app.kubernetes.io/name=$SERVICE" \
		-o jsonpath='{range .items[*]}{.status.phase};{end}' 2>/dev/null)"
	printf '{"ready": %s, "desired": %s, "restarts": "%s", "phases": "%s"}' \
		"${_ready:-0}" "${_desired:-0}" "$_restarts" "$_phases"
}

# Every domain service's restarts and phases, not just the target's. The
# fault's effect on the services AROUND it is the one conformance/README.md
# records biting: frontend OOMKilled four times inside a 250ms window at 200
# req/s, from requests queueing upstream of the delayed pod. Watching only
# the target would have recorded that run as clean.
neighbours() {
	for _s in frontend catalog checkout orders; do
		printf '"%s": "%s", ' "$_s" \
			"$(kubectl -n "$NS" get pods -l "app.kubernetes.io/name=$_s" \
				-o jsonpath='{range .items[*]}{.metadata.name}={.status.containerStatuses[0].restartCount}/{.status.phase};{end}' 2>/dev/null)"
	done | sed 's/, $//'
}

snapshot() {
	_phase="$1"
	record "$_phase" "neighbours" "{$(neighbours)}"
	record "$_phase" "metrics" "$(api GET "/api/metrics/$SERVICE")"
	record "$_phase" "resources" "$(api GET "/api/metrics/$SERVICE/resources")"
	record "$_phase" "fault_status" "$(api GET "/api/fault/$SERVICE/status")"
	record "$_phase" "kube" "$(kube_view)"
}

say "== fault-magnitude sweep run $TS"
say "   candidate delay: $DELAY"
say "   service:         $SERVICE"
say "   offered rate:    $RATE req/s"
say "   hold:            ${HOLD}s, sampling every ${SAMPLE}s, ${SETTLE}s settle"
say "   out:             $OUT"

# --- preconditions ------------------------------------------------------
api GET /api/workload/status >/dev/null 2>&1 ||
	die "control plane unreachable at $CP -- start a port-forward first (kubectl -n $NS port-forward svc/control-plane 18080:8080) or pass --cp"

HPA_COUNT="$(kubectl -n "$NS" get hpa -o name 2>/dev/null | wc -l | tr -d ' ')"
[ "$HPA_COUNT" = "0" ] ||
	die "$HPA_COUNT HorizontalPodAutoscaler(s) exist in $NS: replicas_ready cannot be read as a fault signal while another controller also owns replicas"

DS_ARGS="$(kubectl -n "$NS" get ds/fault-daemon -o jsonpath='{.spec.template.spec.containers[0].args}' 2>/dev/null)" ||
	die "cannot read the fault-daemon DaemonSet in $NS"
case "$DS_ARGS" in
*'"--latency-delay"'*) ;;
*) die "the live fault-daemon carries no --latency-delay flag, so it is not this spec's build: its magnitude is compiled in and this run would measure the wrong thing. Rebuild (make load-images-kind) and helm upgrade first" ;;
esac
# The flag's VALUE has to be the candidate, or the run measures whatever the
# daemon was last upgraded with -- the single easiest way to record a
# mislabelled measurement.
case "$DS_ARGS" in
*"\"--latency-delay\",\"$DELAY\""*) ;;
*) die "the live fault-daemon's --latency-delay is not $DELAY (args: $DS_ARGS). Run: helm upgrade --install cloudbench-benchmark deploy/helm/cloudbench-benchmark -n $NS --set faultDaemon.latencyDelay=$DELAY --wait, and wait for the DaemonSet pod to restart" ;;
esac

ACTIVE="$(api GET "/api/fault/$SERVICE/status" | python3 -I -c 'import json,sys; print(json.load(sys.stdin).get("fault_type",""))')"
[ -z "$ACTIVE" ] ||
	die "a $ACTIVE fault is already active on $SERVICE -- clear it before measuring"

PRE_PHASES="$(kubectl -n "$NS" get pods -l "app.kubernetes.io/name=$SERVICE" -o jsonpath='{range .items[*]}{.status.phase};{end}')"
case "$PRE_PHASES" in
*Pending*|*Failed*|*Unknown*) die "$SERVICE has a pod that is not Running before the run starts (phases: $PRE_PHASES)" ;;
esac

RESTARTS_BEFORE="$(kubectl -n "$NS" get pods -l "app.kubernetes.io/name=$SERVICE" \
	-o jsonpath='{range .items[*]}{.metadata.name}={.status.containerStatuses[0].restartCount};{end}')"
say "   restarts before: $RESTARTS_BEFORE"
record pre restarts_before "$(jsonstr "$RESTARTS_BEFORE")"
record pre daemonset_args "$(jsonstr "$DS_ARGS")"

# --- baseline -----------------------------------------------------------
say ""
say "-- baseline: workload at $RATE req/s, no fault"
record baseline start_response "$(api POST /api/workload/start '{}')"
record baseline rate_response "$(api POST /api/workload/rate "{\"rate\": $RATE}")"
sleep "$SETTLE"
snapshot "baseline"
say "   $(api GET "/api/metrics/$SERVICE")"
say "   $(kube_view)"

# --- inject and hold ----------------------------------------------------
say ""
say "-- inject latency on $SERVICE, hold ${HOLD}s"
record fault inject_response "$(api POST /api/fault/inject "{\"target\": \"$SERVICE\", \"fault_type\": \"latency\"}")"

ELAPSED=0
while [ "$ELAPSED" -lt "$HOLD" ]; do
	sleep "$SAMPLE"
	ELAPSED=$((ELAPSED + SAMPLE))
	snapshot "fault_t${ELAPSED}s"
	say "   t+${ELAPSED}s  metrics=$(api GET "/api/metrics/$SERVICE")  kube=$(kube_view)"
done

# --- clear and recover --------------------------------------------------
say ""
say "-- clear, then observe recovery"
record recovery clear_response "$(api POST /api/fault/clear "{\"target\": \"$SERVICE\"}")"
sleep "$SETTLE"
snapshot "recovery"
say "   $(api GET "/api/metrics/$SERVICE")"
say "   $(kube_view)"

RESTARTS_AFTER="$(kubectl -n "$NS" get pods -l "app.kubernetes.io/name=$SERVICE" \
	-o jsonpath='{range .items[*]}{.metadata.name}={.status.containerStatuses[0].restartCount};{end}')"
say "   restarts after:  $RESTARTS_AFTER"
record recovery restarts_after "$(jsonstr "$RESTARTS_AFTER")"

api POST /api/workload/stop '{}' >/dev/null 2>&1 || true

# --- provenance ---------------------------------------------------------
CHART="$HERE/../deploy/helm/cloudbench-benchmark/values.yaml"
python3 -I - "$OUT" "$TS" "$DELAY" "$SERVICE" "$RATE" "$HOLD" "$SETTLE" "$SAMPLE" \
	"$CHART" "$RESTARTS_BEFORE" "$RESTARTS_AFTER" "$NOTE" <<'PYEOF' >"$OUT/run.json"
import hashlib, json, os, subprocess, sys
out, ts, delay, service, rate, hold, settle, sample, chart, rb, ra, note = sys.argv[1:13]

def sha(p):
    try:
        return hashlib.sha256(open(p, "rb").read()).hexdigest()
    except OSError:
        return None

def git(*a):
    try:
        return subprocess.run(("git",) + a, cwd=os.path.dirname(chart),
                              capture_output=True, text=True, check=True).stdout.strip()
    except Exception:
        return None

print(json.dumps({
    "run_id": os.path.basename(out),
    "spec": "spec-observable-latency-fault story 2 (the shipped latency magnitude)",
    "ts": ts,
    "candidate_delay": delay,
    "service": service,
    "offered_rate": int(rate),
    "hold_seconds": int(hold),
    "settle_seconds": int(settle),
    "sample_seconds": int(sample),
    "values_file": "deploy/helm/cloudbench-benchmark/values.yaml",
    "values_sha256": sha(chart),
    "git_commit": git("rev-parse", "HEAD"),
    "git_dirty": bool(git("status", "--porcelain")),
    "restarts_before": rb,
    "restarts_after": ra,
    "restarts_changed": rb != ra,
    "note": note,
    # This runner records. It does not judge: no verdict field, by design.
    "verdict": None,
    "decision_rule": ("replicas_ready == replicas_desired for every sample of the "
                      "fault window (port AND API server), p95 >= 2x the baseline, "
                      "and offered/served/p95 all non-zero throughout"),
}, indent=2, sort_keys=True))
PYEOF

say ""
say "== recorded: $OUT"
say "   this run states no verdict; read it against the rule in run.json"
