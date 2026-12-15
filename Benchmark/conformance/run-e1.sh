#!/bin/sh
# run-e1.sh -- the E1 conformance run for paper 1 section 5.1 (table T1).
#
# Exercises all five CloudBench interfaces end to end against a LIVE
# cluster and records what it observed. It judges nothing: every verdict
# in T1 comes from `analyse-e1.py` reading this run's `e1.json`, the same
# split the section 6 probe uses (`run-probe.sh` records,
# `analyse-probe.py` decides what may be quoted).
#
# The five claims section 5.1 makes, and where each is exercised:
#
#   Metadata   -- the declaration is internally consistent AND agrees with
#                 the cluster it describes (phase 1)
#   Metrics    -- offered and served are DISTINCT values from separate
#                 counters, never forced equal (phases 3 and 5)
#   Workload   -- set_rate moves the offered rate (phase 2)
#   Lifecycle  -- scale moves the replica count (phase 4)
#   Fault      -- inject/clear are observable and reversible (phase 5)
#
# WHAT THIS REFUSES, AND WHY EACH REFUSAL EXISTS
#
# Every precondition below was paid for by a real failure somewhere in
# this project, so none of them is defensive decoration:
#
# 1. The served Metadata must match the live ConfigMap. The control plane
#    loads Metadata ONCE at startup and a ConfigMap volume update does not
#    reload it. On 2026-12-14 the live API served `frontend.memory_mib:
#    128` for hours after the chart, the ConfigMap and the Deployment had
#    all moved to 64, because the control-plane pod predated the change.
#    A T1 row reading "Metadata internally consistent" off a stale
#    in-process copy is not a measurement of anything.
# 2. No HPA may exist. `scale()` moving the replica count cannot be read
#    while another controller also owns `replicas`.
# 3. The autoscaler-owned marker must be CLEAR. With it set, scale() is
#    refused `409 autoscaler_owned` BY DESIGN -- the section 6 probe rests
#    on exactly that refusal -- so a T1 row would record a correct refusal
#    as a failed interface.
# 4. Every domain service must be Running with no restarts. The section 6
#    probe lost two pilots to a crash-looping `frontend` one hop upstream
#    of the service under test: a crash loop upstream presents downstream
#    as a saturated request path, and nothing in the figures says so.
#
# Usage:
#   ./run-e1.sh [--cp URL] [--ns NS] [--service SVC] [--out DIR]
#               [--rate N] [--settle S] [--no-restore]

set -eu

CP="http://127.0.0.1:18080"
NS="cloudbench"
SERVICE="catalog"
RATE=200
RATE_HIGH=300
SETTLE=45
# cpu-stress by default, and the default is a measured choice. At the time
# it was made, `latency` injected a 250ms netem delay compiled into
# fault-daemon, which blew catalog's 1s readiness budget under load: every
# pod left the Service, Prometheus stopped scraping it, and the RED metrics
# read a flat zero instead of an elevated p95 (measured 2026-12-14,
# runs/20261214T152323Z-e1). cpu-stress is an ephemeral container and
# touches no network, so the effect stayed visible in the port that is
# supposed to show it.
#
# That is history. The delay is no longer compiled in: it is
# faultDaemon.latencyDelay, held at render time against each faultable
# service's probe timeout (deploy/helm/cloudbench-benchmark/templates/
# _fault.tpl), which refuses the 250ms this comment describes. The shipped
# 100ms is measured -- fault-magnitude/runs/ holds eight recorded runs, and
# at 100ms catalog's replicas_ready never left replicas_desired while
# reported p95 rose from 4.75ms to 242.5ms. So the default is `latency`
# again, which is the only fault type that can carry the Metrics row:
# cpu-stress stays reachable with --fault-type, and is recorded as
# unobservable (p95 did not move at all) in this spec's Non-goals.
FAULT_TYPE=latency

# The fault phase runs at a REDUCED rate, and that is a scoping decision
# with a measured reason, not a convenience. At 200 req/s a fault on
# `catalog` slows its responses, `frontend` has no bound on in-flight
# requests, and its working set went past the 64Mi limit set on 2026-12-14
# in seconds: measured that day, frontend was OOMKilled (exit 137) eight
# seconds into a life, four times, inside the latency run's fault window
# (runs/20261214T152323Z-e1). E1's claim is only that inject/clear is
# observable and reversible, which needs no particular rate, so the fault
# phase does not need to reproduce that. The queue amplification is a
# finding in its own right and is recorded in deferred-work.md -- E1 is
# not the place it gets measured, and lowering this rate hides nothing.
FAULT_RATE=50
# How many inject/clear cycles the Metrics row's transition sample is averaged
# over, and where in each cycle that sample is taken. Five is what makes the
# 0.50 req/s signal clear a floor set above the measured 0.37 req/s noise:
# the noise is zero-mean, so averaging n cycles divides it by sqrt(n), and
# 0.367/sqrt(5) = 0.16. analyse-e1.py refuses to average over fewer.
FAULT_CYCLES=5
TRANSITION_AT=8
CYCLE_RECOVER=15
RESTORE=true
HERE="$(cd "$(dirname "$0")" && pwd)"
BENCHMARK="$(cd "$HERE/.." && pwd)"
OUT=""

while [ $# -gt 0 ]; do
	case "$1" in
	--cp) CP="$2"; shift 2 ;;
	--ns) NS="$2"; shift 2 ;;
	--service) SERVICE="$2"; shift 2 ;;
	--rate) RATE="$2"; shift 2 ;;
	--settle) SETTLE="$2"; shift 2 ;;
	--fault-type) FAULT_TYPE="$2"; shift 2 ;;
	--fault-rate) FAULT_RATE="$2"; shift 2 ;;
	--out) OUT="$2"; shift 2 ;;
	--no-restore) RESTORE=false; shift ;;
	*) echo "run-e1: unknown argument $1" >&2; exit 2 ;;
	esac
done

TS="$(date -u +%Y%m%dT%H%M%SZ)"
[ -n "$OUT" ] || OUT="$HERE/runs/$TS-e1"
mkdir -p "$OUT"
JSON="$OUT/e1.json"
LOG="$OUT/run.log"

die() {
	echo "run-e1: REFUSED -- $*" >&2
	printf '{"refused": true, "reason": %s, "ts": "%s"}\n' \
		"$(printf '%s' "$*" | python3 -I -c 'import json,sys; print(json.dumps(sys.stdin.read()))')" \
		"$TS" >"$OUT/refusal.json"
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

snapshot() {
	_phase="$1"
	record "$_phase" "workload_status" "$(api GET /api/workload/status)"
	record "$_phase" "metrics_$SERVICE" "$(api GET "/api/metrics/$SERVICE")"
	record "$_phase" "resources_$SERVICE" "$(api GET "/api/metrics/$SERVICE/resources")"
	record "$_phase" "fault_status_$SERVICE" "$(api GET "/api/fault/$SERVICE/status")"
}

say "== E1 conformance run $TS"
say "   control plane: $CP"
say "   namespace:     $NS"
say "   service:       $SERVICE"
say "   rates:         $RATE -> $RATE_HIGH -> $RATE req/s, ${SETTLE}s settle"
say "   fault:         $FAULT_TYPE at $FAULT_RATE req/s (reduced; see the comment at the top)"
say "   out:           $OUT"
: >"$OUT/observations.jsonl"

# --- preconditions ------------------------------------------------------
api GET /api/workload/status >/dev/null 2>&1 ||
	die "control plane unreachable at $CP -- start a port-forward first (kubectl -n $NS port-forward svc/control-plane 18080:8080) or pass --cp"

HPA_COUNT="$(kubectl -n "$NS" get hpa -o name 2>/dev/null | wc -l | tr -d ' ')"
[ "$HPA_COUNT" = "0" ] ||
	die "$HPA_COUNT HorizontalPodAutoscaler(s) exist in $NS: scale() moving the replica count cannot be read while another controller also owns replicas. Remove them (helm upgrade --reset-values, which is NOT what a bare helm upgrade does) and re-run"

OWNED="$(api GET /api/lifecycle/status |
	python3 -I -c 'import json,sys; print(json.load(sys.stdin).get("autoscalerOwned"))')"
[ "$OWNED" = "False" ] ||
	die "the autoscaler-owned marker is set: scale() is refused 409 autoscaler_owned by design, so this run would record a correct refusal as a failed Lifecycle interface. Clear it with: control-plane lifecycle autoscaler-owned clear"

# The whole request path, not just the service under test.
for svc in frontend catalog checkout orders; do
	POD_LINES="$(kubectl -n "$NS" get pods -l "app.kubernetes.io/name=$svc" \
		-o jsonpath='{range .items[*]}{.metadata.name}{" "}{.status.containerStatuses[0].restartCount}{" "}{.status.phase}{" "}{.metadata.deletionTimestamp}{"\n"}{end}' 2>/dev/null)"
	[ -n "$POD_LINES" ] || die "no pods found for $svc: the request path is incomplete"
	LIVE=0
	echo "$POD_LINES" | while read -r name restarts phase deleting; do
		[ -n "$name" ] || continue
		[ -z "${deleting:-}" ] || continue
		[ "$phase" = "Running" ] || { echo "BAD $name is $phase" >"$OUT/.pathfail"; continue; }
		[ "${restarts:-0}" = "0" ] || { echo "BAD $name has restarted ${restarts} time(s)" >"$OUT/.pathfail"; continue; }
	done
	[ ! -f "$OUT/.pathfail" ] || die "$(cat "$OUT/.pathfail"): a crash loop anywhere on the request path presents downstream as a saturated path, and nothing in T1 would say so"
	LIVE="$(echo "$POD_LINES" | awk 'NF>0 && $4=="" {n++} END {print n+0}')"
	[ "$LIVE" -gt 0 ] || die "every pod for $svc is Terminating"
done
rm -f "$OUT/.pathfail"
say "   preconditions: no HPA, marker clear, frontend/catalog/checkout/orders Running with no restarts"

# The Lifecycle interface is a CLI, not an HTTP route (`control-plane
# lifecycle <install|deploy|status|teardown|scale|autoscaler-owned|reset>`),
# so scale() is exercised through a binary built from this tree -- the same
# way `run-probe.sh` reaches it.
# Built into a gitignored bin/, not into the run directory: a ~30MB
# compiled binary is not evidence, and run directories are committed.
mkdir -p "$HERE/bin"
BIN_CP="$HERE/bin/control-plane"
( cd "$BENCHMARK" && go build -o "$BIN_CP" ./cmd/control-plane ) ||
	die "go build ./cmd/control-plane failed: the Lifecycle interface is a CLI and cannot be exercised without it"
say "   built control-plane CLI for the Lifecycle interface"

# --- phase 1: Metadata --------------------------------------------------
say ""
say "-- phase 1: Metadata -- the declaration, and whether the cluster agrees with it"
record metadata served_metadata "$(api GET /api/metadata)"
record metadata listed_services "$(api GET /api/metrics/services)"

# The live ConfigMap the control plane was meant to load, and the actual
# Deployment resources, so the analyser can hold the declaration against
# both rather than against itself only.
CM="$(kubectl -n "$NS" get cm cloudbench-metadata -o jsonpath='{.data.metadata\.yaml}' 2>/dev/null || true)"
[ -n "$CM" ] || die "configmap cloudbench-metadata has no metadata.yaml key: nothing to hold the served declaration against"
printf '%s' "$CM" >"$OUT/configmap-metadata.yaml"

kubectl -n "$NS" get deploy -l app.kubernetes.io/part-of=cloudbench-benchmark \
	-o json >"$OUT/deployments.json" 2>/dev/null ||
	die "could not read the Deployments the declaration describes"

CP_START="$(kubectl -n "$NS" get pod -l app.kubernetes.io/name=control-plane \
	-o jsonpath='{.items[0].status.startTime}' 2>/dev/null)"
record metadata control_plane_start "\"$CP_START\""
say "   control-plane pod started $CP_START (Metadata is loaded once, at startup)"

# --- phase 2: Workload -- set_rate moves the offered rate ----------------
say ""
say "-- phase 2: Workload -- start, then set_rate at two values"
record workload start_response "$(api POST /api/workload/start '{}')"
say "   started; settling ${SETTLE}s for the metrics window to fill"
sleep "$SETTLE"
record workload rate_set_low "$(api POST /api/workload/rate "{\"rate\": $RATE}")"
sleep "$SETTLE"
snapshot "workload_low"
say "   at $RATE req/s: $(api GET /api/workload/status)"

record workload rate_set_high "$(api POST /api/workload/rate "{\"rate\": $RATE_HIGH}")"
sleep "$SETTLE"
snapshot "workload_high"
say "   at $RATE_HIGH req/s: $(api GET /api/workload/status)"

record workload rate_set_back "$(api POST /api/workload/rate "{\"rate\": $RATE}")"
sleep "$SETTLE"
snapshot "workload_back"
say "   back at $RATE req/s: $(api GET /api/workload/status)"

# --- phase 3: Metrics -- offered and served, under no fault -------------
say ""
say "-- phase 3: Metrics -- offered and served at a healthy steady state"
snapshot "metrics_healthy"
say "   $(api GET "/api/metrics/$SERVICE")"

# --- phase 4: Lifecycle -- scale moves the replica count -----------------
say ""
say "-- phase 4: Lifecycle -- scale()"
BEFORE="$(api GET "/api/metrics/$SERVICE/resources")"
record lifecycle resources_before_scale "$BEFORE"
REPLICAS_BEFORE="$(printf '%s' "$BEFORE" |
	python3 -I -c 'import json,sys; print(json.load(sys.stdin)["replicas_desired"])')"
TARGET=$((REPLICAS_BEFORE + 1))
say "   scaling $SERVICE $REPLICAS_BEFORE -> $TARGET"
SCALE_OUT="$("$BIN_CP" lifecycle scale --service "$SERVICE" --replicas "$TARGET" 2>&1)" || true
record lifecycle scale_out_output "$(printf '%s' "$SCALE_OUT" | python3 -I -c 'import json,sys; print(json.dumps(sys.stdin.read()))')"
say "   scale(): $SCALE_OUT"
kubectl -n "$NS" rollout status "deploy/$SERVICE" --timeout=180s >>"$LOG" 2>&1 || true
sleep "$SETTLE"
snapshot "lifecycle_scaled_out"
record lifecycle resources_after_scale "$(api GET "/api/metrics/$SERVICE/resources")"
say "   after scale: $(api GET "/api/metrics/$SERVICE/resources")"

# --- phase 5: Fault -- inject, observe, clear, observe ------------------
say ""
say "-- phase 5: Fault -- inject $FAULT_TYPE on $SERVICE, then clear it"
record fault rate_for_the_fault_phase "$(api POST /api/workload/rate "{\"rate\": $FAULT_RATE}")"
sleep "$SETTLE"
snapshot "fault_baseline"
say "   baseline at $FAULT_RATE req/s: $(api GET "/api/metrics/$SERVICE")"

# The Metrics row needs the TRANSITION window, not the settled fault. Once
# the pipeline has filled, a latency fault that keeps pods Ready re-converges
# to offered == served, and the row's whole question is whether the two can
# part company at all. They part in the rolling 10s window containing the
# injection, where the served count is short by the queue the fault forms --
# about rate x delay requests, 0.50 req/s at 50 req/s and 100ms.
#
# That signal is SMALLER than the noise between the two counters: measured at
# up to 0.80 req/s with no fault at all, because scraping them a little apart
# contributes rate x misalignment / window to their rate difference. Raising
# the offered rate does not help -- it scales signal and noise together, and
# was measured not to (fault-magnitude/runs/20261215T114806Z-catalog-100ms,
# SNR 1.36 -> 1.62 for a 3x rate). The noise IS zero-mean, so the fix is to
# repeat the transition and average: FAULT_CYCLES of them, with the mean
# compared against a floor analyse-e1.py states by value.
#
# Each cycle samples the transition window and NOT the settled fault, so
# SETTLE stays where it is: shortening it to reach the transition would also
# move the baseline the Fault row's p95 ratio is read against, coupling two
# rows through one knob.
_cycle=1
while [ "$_cycle" -le "$FAULT_CYCLES" ]; do
	say "   cycle $_cycle of $FAULT_CYCLES: inject, sample the transition, clear"
	record "fault_cycle$_cycle" inject_response \
		"$(api POST /api/fault/inject "{\"target\": \"$SERVICE\", \"fault_type\": \"$FAULT_TYPE\"}")"
	# Inside the 10s window that contains the injection, and after the qdisc
	# is actually in effect: at t+5s the delay is not yet applied and p95
	# still reads baseline (measured across all eight fault-magnitude runs).
	sleep "$TRANSITION_AT"
	# Sample ONCE and both record and print that sample. Printing a second
	# api call instead made the log disagree with the artifact -- the first
	# run of this phase logged a 0.40 req/s deficit for a cycle the record
	# puts at 0.60, because they were different samples taken a moment apart.
	_m="$(api GET "/api/metrics/$SERVICE")"
	record "fault_cycle$_cycle" "metrics_$SERVICE" "$_m"
	record "fault_cycle$_cycle" "resources_$SERVICE" "$(api GET "/api/metrics/$SERVICE/resources")"
	record "fault_cycle$_cycle" "fault_status_$SERVICE" "$(api GET "/api/fault/$SERVICE/status")"
	say "      transition: $_m"
	record "fault_cycle$_cycle" clear_response \
		"$(api POST /api/fault/clear "{\"target\": \"$SERVICE\"}")"
	# Long enough for the window to flush the faulted requests, so the next
	# cycle's transition starts from a clean baseline rather than this one's
	# tail.
	sleep "$CYCLE_RECOVER"
	_cycle=$((_cycle + 1))
done

# The settled-fault observation the Fault row reads, taken once after the
# cycles, with the fault held for a full SETTLE as before.
record fault inject_response "$(api POST /api/fault/inject "{\"target\": \"$SERVICE\", \"fault_type\": \"$FAULT_TYPE\"}")"
sleep "$SETTLE"
snapshot "fault_injected"
say "   injected (settled): $(api GET "/api/metrics/$SERVICE")"
say "   fault status: $(api GET "/api/fault/$SERVICE/status")"

record fault clear_response "$(api POST /api/fault/clear "{\"target\": \"$SERVICE\"}")"
sleep "$SETTLE"
snapshot "fault_cleared"
say "   cleared: $(api GET "/api/metrics/$SERVICE")"
say "   fault status: $(api GET "/api/fault/$SERVICE/status")"

# --- restore ------------------------------------------------------------
if [ "$RESTORE" = "true" ]; then
	say ""
	say "-- restoring: stop the workload, scale back to $REPLICAS_BEFORE"
	api POST /api/workload/stop '{}' >/dev/null 2>&1 || true
	"$BIN_CP" lifecycle scale --service "$SERVICE" --replicas "$REPLICAS_BEFORE" >>"$LOG" 2>&1 || true
	api POST /api/fault/clear "{\"target\": \"$SERVICE\"}" >/dev/null 2>&1 || true
fi

# --- assemble -----------------------------------------------------------
E1_FAULT_RATE="$FAULT_RATE" E1_FAULT_CYCLES="$FAULT_CYCLES" E1_TRANSITION_AT="$TRANSITION_AT" python3 -I - "$OUT" "$TS" "$SERVICE" "$RATE" "$RATE_HIGH" "$SETTLE" "$FAULT_TYPE" <<'PYEOF' >"$JSON"
import json, sys, os
out, ts, service, rate, rate_high, settle, fault_type = sys.argv[1:8]
obs = []
with open(os.path.join(out, "observations.jsonl")) as fh:
    for line in fh:
        line = line.strip()
        if line:
            obs.append(json.loads(line))
doc = {
    "run_id": os.path.basename(out),
    "ts": ts,
    "service": service,
    "rate_low": float(rate),
    "rate_high": float(rate_high),
    "settle_seconds": float(settle),
    "fault_type": fault_type,
    "fault_rate": float(os.environ.get("E1_FAULT_RATE", "0")) or None,
    "fault_cycles": int(os.environ.get("E1_FAULT_CYCLES", "0")) or None,
    "transition_at_seconds": float(os.environ.get("E1_TRANSITION_AT", "0")) or None,
    "configmap_metadata_path": "configmap-metadata.yaml",
    "deployments_path": "deployments.json",
    "observations": obs,
}
json.dump(doc, sys.stdout, indent=1)
print()
PYEOF

say ""
say "run-e1: recorded $(wc -l <"$OUT/observations.jsonl" | tr -d ' ') observations to $JSON"
say "run-e1: judge it with: python3 -I $HERE/analyse-e1.py $OUT"
