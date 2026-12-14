#!/usr/bin/env bash
# Measure frontend's peak memory UNDER AN INJECTED FAULT, with the limit
# raised out of the way so the peak is observable rather than truncated by
# an OOMKill.
#
# Why this run exists: the 64Mi limit set on 2026-12-14 was derived from a
# 10 Mi peak measured with `kubectl top` under the probe's dialled load
# with NO fault injected. On the same day a `latency` fault on `catalog` at
# ~200 req/s OOMKilled `frontend` (exit 137) eight seconds into a life,
# four times, and cost the first cpu-stress E1 run. values.yaml's own
# provenance block says: "Raise it back, and say why, if a run is ever lost
# to it." One was.
#
# TWO INSTRUMENT CHANGES from the no-fault run, both deliberate:
#
# 1. `memory.peak`, not `kubectl top`. kubectl top reads metrics-server,
#    which samples on its own ~15s cadence and reports a working-set
#    average; a kill that happens 8s into a life is invisible to it.
#    cgroup v2's memory.peak is the kernel's own high-water mark and cannot
#    be missed by sampling. The surviving pod read 40.3 MiB of peak against
#    its 64 MiB limit BEFORE this run started, while kubectl top had
#    reported ~10 Mi -- so the figure the limit was set from came from an
#    instrument that understates the quantity the limit actually bounds.
# 2. 2s sampling of memory.current from the node's cgroup, for the curve.
#    The peak figure does not depend on it; it is there to show the shape.
set -uo pipefail

B=/home/achintha-ekanayake/github_projects/CloudBench/Benchmark
OUT="$(cd "$(dirname "$0")" && pwd)"
CP=http://127.0.0.1:18080
NS=cloudbench
NODE=cloudbench-control-plane
RATE=200
FAULT_HOLD=240

cg_for() {
        # Only a LIVE pod: during a rollout `items[0]` can be the old
        # Terminating pod whose cgroup the kubelet has already removed, and
        # the find then returns nothing silently. That is exactly what
        # happened on the first attempt of this run (2026-12-14 16:08) --
        # frontend, the one service the run exists for, went unrecorded in
        # every stamp while the three un-rolled services resolved fine.
        _svc="$1"
        _cid="$(kubectl -n "$NS" get pod -l "app.kubernetes.io/name=$_svc" \
                -o jsonpath='{range .items[*]}{.status.phase}{" "}{.metadata.deletionTimestamp}{"|"}{.status.containerStatuses[0].containerID}{"\n"}{end}' 2>/dev/null |
                awk -F'|' '{split($1, a, " "); if (a[1]=="Running" && a[2]=="" && $2!="") {print $2; exit}}' |
                sed 's#containerd://##')"
        [ -n "$_cid" ] || return 1
        docker exec "$NODE" sh -c "find /sys/fs/cgroup -maxdepth 4 -type d -name '*${_cid}*' 2>/dev/null | head -1"
}

read_mem() {  # read_mem <cgroup> <file>  -> bytes
        docker exec "$NODE" cat "$1/$2" 2>/dev/null | tr -d '\r'
}

mib() { echo "scale=1; $1/1048576" | bc; }

stamp() {  # stamp <label>
        for svc in frontend checkout orders catalog; do
                cg="$(eval echo "\$CG_$svc")"
                [ -n "$cg" ] || continue
                cur="$(read_mem "$cg" memory.current)"
                pk="$(read_mem "$cg" memory.peak)"
                printf '%s,%s,%s,%s,%s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$1" \
                        "$svc" "${cur:-}" "${pk:-}" >>"$OUT/stages.csv"
                echo "   $1  $svc: current $(mib "${cur:-0}") MiB, peak $(mib "${pk:-0}") MiB"
        done
}

echo "== phase 0: raise frontend's memory ceiling to 1Gi so the peak is observable"
timeout 600 helm upgrade --install cloudbench-benchmark "$B/deploy/helm/cloudbench-benchmark" \
        --namespace "$NS" --reset-values \
        --set frontend.resources.requests.memory=1Gi \
        --set frontend.resources.limits.memory=1Gi >/dev/null ||
        { echo "helm failed"; exit 1; }

echo "== rolling frontend so it starts cold and memory.peak starts from zero"
kubectl -n "$NS" rollout restart deployment frontend >/dev/null
kubectl -n "$NS" rollout status deployment frontend --timeout=300s >/dev/null || exit 1
kubectl -n "$NS" get deploy frontend \
        -o jsonpath='{.spec.template.spec.containers[0].resources}' >"$OUT/frontend-resources.json"
echo "   frontend resources now: $(cat "$OUT/frontend-resources.json")"

for svc in frontend checkout orders catalog; do
        eval "CG_$svc=\"\$(cg_for $svc)\""
        eval "echo \"   cgroup $svc: \$CG_$svc\""
        eval "[ -n \"\$CG_$svc\" ]" ||
                { echo "FATAL: no cgroup resolved for $svc -- it would be silently missing from every stamp"; exit 1; }
done

echo "iso,stage,service,memory_current_bytes,memory_peak_bytes" >"$OUT/stages.csv"
echo "iso,service,memory_current_bytes" >"$OUT/samples.csv"

echo "== sampling memory.current every 2s"
(
        while :; do
                now="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
                for svc in frontend catalog; do
                        cg="$(eval echo "\$CG_$svc")"
                        [ -n "$cg" ] || continue
                        v="$(read_mem "$cg" memory.current)"
                        [ -n "$v" ] && printf '%s,%s,%s\n' "$now" "$svc" "$v" >>"$OUT/samples.csv"
                done
                sleep 2
        done
) &
SAMPLER=$!
trap 'kill $SAMPLER 2>/dev/null' EXIT

stamp cold

echo "== phase 1: load at $RATE req/s, NO fault (the no-fault leg, same instrument)"
curl -s -m 10 -X POST -H 'Content-Type: application/json' -d '{}' "$CP/api/workload/start" >/dev/null
curl -s -m 10 -X POST -H 'Content-Type: application/json' -d "{\"rate\": $RATE}" "$CP/api/workload/rate" >/dev/null
sleep 90
stamp no-fault

echo "== phase 2: inject latency on catalog and hold ${FAULT_HOLD}s -- the condition that killed it"
curl -s -m 20 -X POST -H 'Content-Type: application/json' \
        -d '{"target": "catalog", "fault_type": "latency"}' "$CP/api/fault/inject" >"$OUT/inject.json"
echo "   inject: $(cat "$OUT/inject.json")"
for i in $(seq 1 $((FAULT_HOLD / 30))); do
        sleep 30
        stamp "faulted-$((i * 30))s"
done

echo "== phase 3: clear the fault and let it settle"
curl -s -m 20 -X POST -H 'Content-Type: application/json' \
        -d '{"target": "catalog"}' "$CP/api/fault/clear" >"$OUT/clear.json"
echo "   clear: $(cat "$OUT/clear.json")"
sleep 60
stamp cleared

curl -s -m 10 -X POST -H 'Content-Type: application/json' -d '{}' "$CP/api/workload/stop" >/dev/null
sleep 30
stamp drained

kill $SAMPLER 2>/dev/null

echo
echo "== restarts during the run (a restart resets memory.peak and invalidates it)"
kubectl -n "$NS" get pods --no-headers |
        awk '$1 ~ /^(frontend|catalog|checkout|orders)-/ {print "   " $1, "restarts=" $4}' |
        tee "$OUT/restarts.txt"

echo
echo "== PEAKS (cgroup v2 memory.peak, the kernel high-water mark)"
for svc in frontend checkout orders catalog; do
        cg="$(eval echo "\$CG_$svc")"
        [ -n "$cg" ] || continue
        pk="$(read_mem "$cg" memory.peak)"
        printf '   %-9s peak %s MiB\n' "$svc" "$(mib "${pk:-0}")" | tee -a "$OUT/peaks.txt"
done
