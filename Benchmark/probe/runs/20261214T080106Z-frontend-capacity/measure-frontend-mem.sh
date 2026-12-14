#!/usr/bin/env bash
# Measure frontend's peak memory under the section 6 probe's own dialled
# load, with the memory limit raised out of the way so the PEAK is
# observable rather than truncated by an OOMKill.
#
# Conditions reproduce run-probe.sh phase 1 exactly (chart defaults +
# jvm-like preset + probe-apparatus.yaml), plus a generous frontend memory
# ceiling. No HPA: catalog stays at 2, which is the WORST case for
# frontend's queue and therefore the conservative direction for sizing.
set -uo pipefail

B=/home/achintha-ekanayake/github_projects/CloudBench/Benchmark
OUT=/tmp/claude-1000/-home-achintha-ekanayake-github-projects-CloudBench/cef9eec8-77e0-4726-bf4e-a942c858ab50/scratchpad/frontend-mem
mkdir -p "$OUT"
CP=http://127.0.0.1:18080
NS=cloudbench

echo "== building profile-runner"
BIN="$(mktemp -d)"
(cd "$B" && go build -o "$BIN/profile-runner" ./cmd/profile-runner) || exit 1

echo "== helm upgrade: jvm-like + apparatus + frontend memory headroom 1Gi"
timeout 600 helm upgrade --install cloudbench-benchmark "$B/deploy/helm/cloudbench-benchmark" \
  --namespace "$NS" --create-namespace \
  -f "$B/deploy/helm/cloudbench-benchmark/presets/jvm-like.yaml" \
  -f "$B/probe/values/probe-apparatus.yaml" \
  --set frontend.resources.requests.memory=1Gi \
  --set frontend.resources.limits.memory=1Gi >/dev/null || { echo "helm failed"; exit 1; }

kubectl -n "$NS" scale deployment catalog --replicas=2 >/dev/null
echo "== rolling catalog and frontend so both start cold"
kubectl -n "$NS" rollout restart deployment catalog frontend >/dev/null
kubectl -n "$NS" rollout status deployment catalog --timeout=300s >/dev/null || exit 1
kubectl -n "$NS" rollout status deployment frontend --timeout=300s >/dev/null || exit 1
kubectl -n "$NS" get deploy frontend -o jsonpath='{.spec.template.spec.containers[0].resources}' > "$OUT/frontend-resources.json"
echo; echo "   frontend resources now: $(cat "$OUT/frontend-resources.json")"

echo "== sampling memory every 5s -> $OUT/samples.csv"
: > "$OUT/samples.csv"
echo "iso,pod,cpu_millicores,memory_mi" >> "$OUT/samples.csv"
(
  while :; do
    now="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    kubectl -n "$NS" top pods --no-headers 2>/dev/null |
      awk -v t="$now" '$1 ~ /^(frontend|catalog|checkout|orders)-/ {
        cpu=$2; sub(/m$/,"",cpu); mem=$3; sub(/Mi$/,"",mem);
        print t "," $1 "," cpu "," mem }' >> "$OUT/samples.csv"
    sleep 5
  done
) &
SAMPLER=$!

echo "== stopping any running workload, then driving the probe's own profile"
curl -s -m 10 -X POST "$CP/api/workload/stop" >/dev/null 2>&1
"$BIN/profile-runner" --control-plane-addr "$CP" \
  --profile "$B/probe/profiles/discriminating-probe.yaml" \
  --output "$OUT/profile-result.json" > "$OUT/profile-runner.log" 2>&1
RUNNER_STATUS=$?

kill "$SAMPLER" 2>/dev/null
curl -s -m 10 -X POST "$CP/api/workload/stop" >/dev/null 2>&1
echo "== profile-runner exited $RUNNER_STATUS"
echo "== restarts during the run:"
kubectl -n "$NS" get pods --no-headers | awk '$1 ~ /^(frontend|catalog)-/ {print "   " $1, "restarts=" $4}'
