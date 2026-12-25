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
#   --from N          replicas before a scale run (default 2, see below)
#   --to N            replicas to scale to in a scale run (default 3)
#   --settle D        seconds of load before the recorder starts (default 30)
#   --repeat N        repeat number, recorded in the run id (default 1)
#   --conditions CSV  extra condition names, appended to the derived ones
#   --run-id ID       override the generated run id
#   --cp URL          control-plane base URL (default http://127.0.0.1:18080)
#   --liveness-initial-delay N    liveness initialDelaySeconds (default 180)
#   --liveness-failure-threshold N  liveness failureThreshold (default 6)
#   --warm-ladder CSV rates to step through before the measurement rate
#                     (default 50,100,150; empty string disables)
#   --ladder-step N   seconds held at each ladder rung (default 45)
#
# Why the ladder: a pod that is Ready is not necessarily a pod that can
# carry the full offered rate. A cold JVM is declared Ready by /readyz as
# soon as its context is up, but it is still JIT-compiling, so taking 100%
# of the offered rate immediately saturates it, /healthz goes past its 1s
# timeout, and the liveness probe kills it -- measured: two restarts inside
# one 200 req/s bootstrap window, a series of mostly-unscrapable samples,
# and p95 up to 3.6s. The ladder walks the rate up so the pod reaches the
# measurement rate alive and warm. It is applied to EVERY runtime, not just
# the JVM: Go, Node and Python are warm within seconds either way, so it
# costs them nothing, and one procedure across the matrix is what
# "identical conditions" means. The recorded window is still the full
# measurement rate in every case -- the ladder is how the pod gets there,
# not what is measured.
#
# Why a scale run goes 2 -> 3 and not 1 -> 2 (Finding 5, human decision
# 2026-10-28): a pod's served-rate-per-CPU is not independent of its load,
# because per-pod overhead that does not scale with requests is amortised
# over fewer requests when the load is split. A baseline measured on ONE pod
# carrying the whole rate is therefore the wrong reference for a pod that
# shares it -- measured, an already-warm pod read 2.2% (Go), 5.3% (Python),
# 11.5% (Java) and 15.8% (Node) below its own baseline after a 1 -> 2 scale,
# putting three of the four below their own warm threshold while fully warm,
# so `warm` latched on a noise excursion instead of on the pod warming.
# Scaling 2 -> 3 leaves two already-warm pods in place, which is
# `warmjudge`'s `MinWarmPodsForMedian`, so the newcomer is judged under
# AuthorityMedian against pods carrying ITS OWN per-pod load -- load-matched
# by construction rather than by arithmetic (AD-24). Below two the judge
# falls back to AuthorityBaseline and silently reproduces the confound,
# which is why --from under 2 is refused rather than warned about.
#
# The liveness runway is widened from the chart's 65s/3 for EVERY run, not
# just the JVM's (frozen-bullet amendment, 2026-10-27). At 350 req/s a cold
# JVM at 250m exceeds the kubelet's 1s `timeoutSeconds` on /healthz while it
# is still JIT-compiling and is restarted before it ever joins the Service;
# 180s/6 is what Stage 0 measured as sufficient (Ready in 52s, 0 restarts).
# It is applied to all four because a 180s liveness delay never fires on a
# runtime that is Ready in seconds, so one probe spec holds across the whole
# matrix instead of the JVM being measured under a different one. This
# patches the live Deployment only -- the chart's own defaults are unchanged
# -- and the figures are recorded in `conditions` and `run.json` because a
# preset describes the probe runway it was measured under.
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
FROM=""        # per-mode default: bootstrap 1, scale 2 (set below)
TO=3
SETTLE=30
REPEAT=1
EXTRA_CONDITIONS=""
RUN_ID=""
CP="http://127.0.0.1:18080"
LIVENESS_DELAY=180
LIVENESS_FAILURES=6
WARM_LADDER="50,100,150"
LADDER_STEP=45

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
        --liveness-initial-delay) LIVENESS_DELAY="$2"; shift 2 ;;
        --liveness-failure-threshold) LIVENESS_FAILURES="$2"; shift 2 ;;
        --warm-ladder) WARM_LADDER="$2"; shift 2 ;;
        --ladder-step) LADDER_STEP="$2"; shift 2 ;;
        *) echo "unknown option $1" >&2; exit 2 ;;
        esac
done

die() { echo "run-calibration: $*" >&2; exit 1; }

# Every external tool this script needs, checked BEFORE the cluster is
# touched. The recorder is invoked as `go run ./cmd/scaleout-recorder` at
# the very end, so a missing Go toolchain used to surface only after the
# 2m45s warm-up ladder had already been driven: `go: command not found`,
# exit 127, no series, and a retained run directory holding a run.json
# with nothing measured in it. Under `systemd-run --user` that is not
# hypothetical -- the unit gets a minimal PATH with no /usr/local/go/bin,
# which is how 13 consecutive attempts burned 1.5 hours and recorded
# nothing. Fail here instead, naming the tool and the PATH it was sought
# on, so the fault is legible from the first line of the log.
for tool in go kubectl curl; do
        command -v "$tool" >/dev/null 2>&1 \
            || die "\"$tool\" is not on PATH, and this script cannot record without it. PATH=$PATH"
done

case "$RUNTIME" in
go) IMAGE="cloudbench/catalog:dev" ;;
java | node | python) IMAGE="cloudbench/catalog-$RUNTIME:dev" ;;
*) die "runtime must be go|java|node|python (got \"$RUNTIME\")" ;;
esac
case "$MODE" in
bootstrap)
        [ -n "$DURATION" ] || DURATION=4m
        # ONE pod carrying the whole offered rate: the registered reference
        # condition is 200 req/s PER POD (calibration/records.json), and a
        # bootstrap run is what measures a single pod's baseline.
        #
        # The default is per MODE because commit a5a5e96 raised the GLOBAL
        # default from 1 to 2 to settle Finding 5 -- correct for a scale run,
        # where two warm pods are what gives `warmjudge` AuthorityMedian --
        # and every bootstrap run after it silently split its rate in two.
        # Measured on the 2026-12-22 tuning runs: per-pod load was 99.0 and
        # 102.5 req/s against a registered 200, and since the recorder writes
        # one row per pod per round, 3,063 of 3,063 selected-window
        # transitions compared two pods at one instant instead of one pod
        # across time. Refused rather than warned about: such a run looks
        # ordinary in every field a reader checks.
        [ -n "$FROM" ] || FROM=1
        [ "$FROM" = "1" ] || die "a bootstrap run must be --from 1 (got $FROM): the registered reference condition is ONE pod carrying the whole offered rate, so at $FROM replicas each pod receives only a share of --rate, and the recorder's one-row-per-pod-per-round series would interleave $FROM pods so that every adjacent pair is two pods at one instant rather than one pod across time"
        ;;
scale)
        [ -n "$FROM" ] || FROM=2
        # Per-runtime default, because the window is now per runtime
        # (Finding 13) and a scale run has to outlast window + the
        # newcomer's warm-up + the 30s sustained confirmation, with
        # margin. The recorder refuses a run no longer than its window,
        # since the scale is held until the reference pods have a full
        # window of history.
        #
        # These are measured, not guessed: Stage 2's three reps put the
        # mean Ready-to-warmed gap at 7.5s (python), 26.2s (go), 244.8s
        # (node) and 380.6s (java), and each duration is that plus the
        # window, the 30s confirmation and the ladder, with margin. Node's
        # was 5m until rep 1 ran out of recording with the pod still
        # climbing at 0.90 of the reference and produced no gap at all --
        # the one duration here that has been wrong in practice.
        if [ -z "$DURATION" ]; then
                case "$RUNTIME" in
                go) DURATION=4m ;;       # window 60s,  mean gap 26.2s
                python) DURATION=3m ;;   # window 30s,  mean gap 7.5s
                node) DURATION=12m ;;    # window 105s, mean gap 244.8s
                java) DURATION=15m ;;    # window 150s, mean gap 380.6s
                esac
        fi
        # Under two pre-existing warm pods `warmjudge` falls back from
        # AuthorityMedian to AuthorityBaseline, and the single-pod baseline
        # is not a valid reference for a pod sharing the offered rate
        # (Finding 5). Refuse rather than record a run under the authority
        # the measurement method was changed to avoid.
        # Numeric before use: `--settle 30s` is accepted by sleep and then written
# into run.json as `"settle_seconds": 30s`, which is invalid JSON.
for pair in "RATE:$RATE" "SETTLE:$SETTLE" "REPEAT:$REPEAT" "FROM:$FROM" "TO:$TO"; do
        name="${pair%%:*}"; val="${pair#*:}"
        case "$val" in
        ""|*[!0-9]*) die "--$(printf %s "$name" | tr "[:upper:]" "[:lower:]") must be a whole number (got \"$val\"): a non-numeric value is written into run.json and makes it unparseable" ;;
        esac
done
[ "$FROM" -ge 2 ] || die "scale runs need --from >= 2 (got $FROM): below warmjudge's MinWarmPodsForMedian=2 the newcomer is judged against the single-pod warmBaseline, which Finding 5 measured as up to 15.8% too high for a load-sharing pod"
        [ "$TO" -gt "$FROM" ] || die "--to ($TO) must exceed --from ($FROM): a scale run has to add a pod"
        ;;
*) die "mode must be bootstrap|scale (got \"$MODE\")" ;;
esac
[ -n "$RATE" ] || die "--rate is required: CAP-8 compares runtimes at ONE offered rate"

THRESHOLDS="$HERE/thresholds/$RUNTIME.yaml"
[ "$MODE" = "bootstrap" ] && THRESHOLDS="$HERE/thresholds/bootstrap.yaml"
[ -f "$THRESHOLDS" ] || die "no thresholds file at $THRESHOLDS"

[ -n "$RUN_ID" ] || RUN_ID="$(date -u +%Y%m%dT%H%M%SZ)-$RUNTIME-$MODE-r$REPEAT"
OUT="$HERE/runs/$RUN_ID"
mkdir -p "$OUT" || die "cannot create $OUT"
# IN FLIGHT. Removed when run.json lands. A directory carrying this marker is
# a run happening right now; a directory with neither the marker nor a record
# is one whose harness died before writing a record, and belongs in
# diagnostics/non-citable/. Without the marker the two are indistinguishable,
# so `make verify` could not tell a campaign in progress from an abandoned
# directory -- and a 172-run campaign would redden the gate for days.
: > "$OUT/.in-progress"

# The ladder is a list inside a comma-separated list, so its own commas
# have to go: `warm-ladder-50,100,150` would split into three bogus
# conditions (`warm-ladder-50`, `100`, `150@45s`) in every recorded row.
LADDER_TAG="$(printf '%s' "${WARM_LADDER:-none}" | tr ',' '+')"

# Conditions the operator declares because the recorder cannot read them
# (its own --conditions doc says so). image-cached is true by construction:
# every image is loaded into the node before the first run and never
# pulled during one.
# `env-sampler-5s` is a CONDITION, not a note. The sampler runs on the
# measured host for the whole recording, so a run that carries it was not
# taken under the same conditions as the 32 runs recorded before Story 10.4b
# -- and records.py's validity path compares condition sets. Without the tag
# the two populations compare as identical when they are not.
CONDITIONS="runtime-$RUNTIME,rate-$RATE,cpu-limit-250m,image-cached,single-node,serialised-runs,mode-$MODE,liveness-initial-${LIVENESS_DELAY}s,liveness-failures-$LIVENESS_FAILURES,warm-ladder-${LADDER_TAG}@${LADDER_STEP}s,env-sampler-5s"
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
        # The sampler first: it writes into this run's directory, and a
        # stranded one would keep appending after the run is judged.
        [ -n "${ENV_SAMPLER_PID:-}" ] && kill "$ENV_SAMPLER_PID" 2>/dev/null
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
# The liveness runway goes in the SAME patch as the image so a run costs one
# rollout and not two; see the header for why it is widened at all.
kubectl -n "$NS" scale "deployment/$SERVICE" --replicas="$FROM" >/dev/null || die "scale to $FROM failed"
kubectl -n "$NS" patch "deployment/$SERVICE" --type=strategic -p "$(cat <<PATCH
{"spec":{"template":{"spec":{"containers":[{"name":"$SERVICE","image":"$IMAGE","livenessProbe":{"initialDelaySeconds":$LIVENESS_DELAY,"failureThreshold":$LIVENESS_FAILURES}}]}}}}
PATCH
)" >/dev/null || die "patch (image + liveness runway) failed"
# A FRESH pod for every run. Without this, a repeat whose image and liveness
# patch are unchanged is a no-op rollout: `rollout status` returns at once
# with the SAME pods, so two "independent" repeats are repeated measures of
# one process rather than two realisations. Measured on the 2026-12-22 tuning
# runs: r1 and r2 shared one pod pair and r3 and r4 another, so four runs per
# runtime were two pod instantiations, which is why a per-run spread could
# not be read as run-to-run variation.
kubectl -n "$NS" rollout restart "deployment/$SERVICE" >/dev/null || die "rollout restart failed"
kubectl -n "$NS" rollout status "deployment/$SERVICE" --timeout=420s >/dev/null || die "rollout did not complete"
READY="$(kubectl -n "$NS" get deployment "$SERVICE" -o jsonpath='{.status.readyReplicas}')"
[ "$READY" = "$FROM" ] || die "expected $FROM ready replicas, got ${READY:-0}"

# Identify the pods by the image under test, NOT by `.items[0]`: a pod that
# is Terminating still reports phase Running, so during a rollout the first
# item can be the OUTGOING pod -- which is how the first python run recorded
# the node image's digest. A preset names the digest it was measured on, so
# this has to be the pod that actually served the load.
PODS="$(kubectl -n "$NS" get pods -l "app.kubernetes.io/name=$SERVICE" \
        --field-selector=status.phase=Running \
        -o jsonpath='{range .items[*]}{.metadata.name}{"\t"}{.spec.containers[0].image}{"\t"}{.status.containerStatuses[0].imageID}{"\t"}{.status.containerStatuses[0].restartCount}{"\t"}{.metadata.deletionTimestamp}{"\n"}{end}' |
        awk -F'\t' -v img="$IMAGE" '$2 == img && $5 == ""')"
[ -n "$PODS" ] || die "no Running pod carries $IMAGE -- refusing to record a run whose runtime cannot be identified"
IMAGE_DIGEST="$(printf '%s\n' "$PODS" | awk -F'\t' 'NR==1 {print $3}')"
DIGEST_COUNT="$(printf '%s\n' "$PODS" | awk -F'\t' '{print $3}' | sort -u | wc -l)"
[ "$DIGEST_COUNT" = "1" ] || die "pods disagree on image digest ($DIGEST_COUNT distinct) -- a run spanning two images measures neither"
# Restarts across every pod of the runtime under test. A restart mid-run
# resets the counters the sampler reads, so a non-zero count is a reason to
# discard the run rather than a detail.
#
# TERMINATING pods are excluded above ($5 == "", no deletionTimestamp).
# `--field-selector=status.phase=Running` still matches a pod from the
# PREVIOUS ReplicaSet while it drains, so the rollout restart this script
# performs leaves the outgoing pod visible here for a few seconds and its
# restart count was being summed into the fresh pod's. The first validation
# run inherited `before=2` from a pod that had restarted 57 minutes earlier
# and was judged INVALID for it. The same filter protects the image digest
# and the digest-agreement check, which the outgoing pod could equally skew.
RESTARTS="$(printf '%s\n' "$PODS" | awk -F'\t' '{t += $4} END {print t+0}')"
CPU_LIMIT="$(kubectl -n "$NS" get deployment "$SERVICE" \
        -o jsonpath='{.spec.template.spec.containers[0].resources.limits.cpu}')"
# Read the probe back off the Deployment rather than echoing the flags: what
# a preset must cite is the runway the pods actually ran under.
LIVENESS_PROBE="$(kubectl -n "$NS" get deployment "$SERVICE" \
        -o jsonpath='{.spec.template.spec.containers[0].livenessProbe}')"

# --- load -------------------------------------------------------------
# start BEFORE set_rate: set_rate is rejected with `workload_not_running`
# while the generator is stopped (api/workload.go), so setting the rate
# first silently leaves the previous run's rate in place -- which is how
# this story's first rate ladder came back with four identical rungs.
api POST /api/workload/stop >/dev/null 2>&1
api POST /api/workload/start >/dev/null || die "start failed"
# Walk the rate up before asking for the measurement rate; see the header.
if [ -n "$WARM_LADDER" ]; then
        OLD_IFS="$IFS"; IFS=','
        for rung in $WARM_LADDER; do
                IFS="$OLD_IFS"
                api POST /api/workload/rate "{\"rate\":$rung}" >/dev/null ||
                        die "ladder rung $rung: set_rate failed"
                echo "   ladder: ${rung} req/s for ${LADDER_STEP}s"
                sleep "$LADDER_STEP"
                IFS=','
        done
        IFS="$OLD_IFS"
fi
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
# A pod that has already been restarted getting to the measurement rate is
# not the pod the ladder was meant to deliver: its counters were reset and
# its warm-up clock restarted under load. Refuse rather than record it.
RESTARTS_AT_RECORD="$(kubectl -n "$NS" get pods -l "app.kubernetes.io/name=$SERVICE" \
        --field-selector=status.phase=Running \
        -o jsonpath='{range .items[*]}{.spec.containers[0].image}{"\t"}{.status.containerStatuses[0].restartCount}{"\t"}{.metadata.deletionTimestamp}{"\n"}{end}' |
        awk -F'\t' -v img="$IMAGE" '$1 == img && $3 == "" {t += $2} END {print t+0}')"
[ "$RESTARTS_AT_RECORD" = "0" ] ||
        die "pod restarted $RESTARTS_AT_RECORD time(s) before the recording window -- it did not survive the climb to $RATE req/s, so this is not a measurement of a warm pod at $RATE"
# run.json is assembled by the heredoc below, which interpolates these
# kubectl/curl reads RAW and unquoted. An empty read makes the file
# unparseable JSON ("liveness_probe": ,) and then check-run.py and
# derive-preset.py both die on json.load -- so a long cluster run becomes
# unrecoverable as a measurement, discovered only at derivation time.
# Every raw-JSON interpolation gets a literal `null` fallback.
[ -n "$LIVENESS_PROBE" ] || LIVENESS_PROBE=null
[ -n "$STATUS_BEFORE" ] || STATUS_BEFORE=null
STARTED_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
RECORDER_ARGS=(
        --thresholds "$THRESHOLDS"
        --service "$SERVICE"
        --duration "$DURATION"
        --conditions "$CONDITIONS"
        --output-dir "$OUT"
)
[ -n "$INTERVAL" ] && RECORDER_ARGS+=(--interval "$INTERVAL")
# --seed-prewindow-warm: the pods that predate the recording window are
# the reference this run judges the newcomer against, instead of the
# single-pod warmBaseline that a load-sharing pod cannot clear (Finding
# 7). Sound here and only here: this script warmed those pods itself,
# via the ladder and --settle above, and refuses to start if the
# generator never reached the rate. A bootstrap passes it NEVER -- its
# one pod predates the window too, and seeding it would fill the
# deliberately-inert stage column with false `warm`.
[ "$MODE" = "scale" ] && RECORDER_ARGS+=(--scale-to "$TO" --seed-prewindow-warm true)

# --- Story 10.4b Phase 1: timestamped environment series -------------------
#
# environment.txt is one snapshot, which cannot establish that a transient
# host event coincided with anything: regime B's one-minute load lies inside
# regime A's range in both runtimes, so no snapshot could have identified it.
# Sampled every 5s instead. The monotonic counters (psi `total`,
# `throttled_usec`) matter more than `avg10`, which is already smoothed over
# twice the interval. Reads /proc and /sys plus one kubectl call, so the
# measured condition is unperturbed.
ENV_SERIES="$OUT/environment-series.jsonl"
env_sampler() {
    local uid cg="" started
    uid="$(kubectl -n "$NS" get pods -l "app.kubernetes.io/name=$SERVICE" \
        --field-selector=status.phase=Running \
        -o jsonpath='{range .items[*]}{.spec.containers[0].image}{"\t"}{.metadata.uid}{"\t"}{.metadata.deletionTimestamp}{"\n"}{end}' 2>/dev/null |
        awk -F'\t' -v img="$IMAGE" '$1 == img && $3 == "" {print $2; exit}' | tr -- '-' '_')"
    if [ -n "$uid" ]; then
        # The pod's cgroup, under the kind node container's scope. Resolved
        # once; a restarted pod gets a new UID, which the restart counts
        # already refuse.
        cg="$(find /sys/fs/cgroup -maxdepth 6 -type d -name "*pod${uid}*" 2>/dev/null | head -1)"
    fi
    started="$(date +%s)"
    # `null` where a source is absent, never 0 -- SampleRow's convention.
    while :; do
        local now psi_cpu psi_io psi_cpu_avg psi_cpu_tot la khz temp per thr thrus use
        now="$(date +%s)"
        # Split on '=': the fields are `avg10=0.14`, `total=142763923`, and
        # printing them whole is not JSON.
        psi_cpu="$(awk '/^some/{split($2,a,"=");split($5,b,"=");print a[2]" "b[2];exit}' /proc/pressure/cpu 2>/dev/null)"
        psi_io="$(awk '/^some/{split($5,b,"=");print b[2];exit}' /proc/pressure/io 2>/dev/null)"
        # Split here, not in the printf: `${x:+...}` expands to the EMPTY
        # STRING when x is unset, which emits `"psi_cpu_some_avg10":,` -- not
        # JSON. Every line of the series is lost on a host with no PSI.
        psi_cpu_avg=""; psi_cpu_tot=""
        if [ -n "$psi_cpu" ]; then
            psi_cpu_avg="${psi_cpu%% *}"; psi_cpu_tot="${psi_cpu##* }"
        fi
        la="$(cut -d' ' -f1 /proc/loadavg 2>/dev/null)"
        khz="$(cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_cur_freq 2>/dev/null)"
        temp="$(cat /sys/class/thermal/thermal_zone0/temp 2>/dev/null)"
        per=""; thr=""; thrus=""; use=""
        if [ -n "$cg" ] && [ -f "$cg/cpu.stat" ]; then
            # One awk, not four: the sampler's own footprint is part of the
            # measured condition.
            read -r per thr thrus use <<<"$(awk '
                /^nr_periods/{a=$2} /^nr_throttled/{b=$2}
                /^throttled_usec/{c=$2} /^usage_usec/{d=$2}
                END{print a" "b" "c" "d}' "$cg/cpu.stat")"
        fi
        printf '{"t":%s,"ts":"%s","loadavg1":%s,"psi_cpu_some_avg10":%s,"psi_cpu_some_total":%s,"psi_io_some_total":%s,"cpu_khz":%s,"thermal_mc":%s,"pod_nr_periods":%s,"pod_nr_throttled":%s,"pod_throttled_usec":%s,"pod_usage_usec":%s,"pod_cgroup":%s}\n' \
            "$(( now - started ))" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
            "${la:-null}" \
            "${psi_cpu_avg:-null}" "${psi_cpu_tot:-null}" \
            "${psi_io:-null}" "${khz:-null}" "${temp:-null}" \
            "${per:-null}" "${thr:-null}" "${thrus:-null}" "${use:-null}" \
            "$([ -n "$cg" ] && printf '"%s"' "$cg" || printf 'null')" \
            >> "$ENV_SERIES"
        sleep 5
    done
}
env_sampler >/dev/null 2>&1 &
ENV_SAMPLER_PID=$!
( cd "$BENCHMARK" && go run ./cmd/scaleout-recorder "${RECORDER_ARGS[@]}" ) 2>&1 | tee "$OUT/recorder.log"
RECORDER_EXIT="${PIPESTATUS[0]}"
kill "$ENV_SAMPLER_PID" 2>/dev/null; ENV_SAMPLER_PID=""
ENDED_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"

STATUS_AFTER="$(api GET /api/workload/status)"
[ -n "$STATUS_AFTER" ] || STATUS_AFTER=null
# Re-read restarts: a pod killed and restarted mid-run resets the counters
# the sampler reads, so the pair before/after is what says whether the
# series is one continuous measurement. A JVM saturated past its /healthz
# budget is the live case -- see the header on the liveness runway.
RESTARTS_AFTER="$(kubectl -n "$NS" get pods -l "app.kubernetes.io/name=$SERVICE" \
        --field-selector=status.phase=Running \
        -o jsonpath='{range .items[*]}{.spec.containers[0].image}{"\t"}{.status.containerStatuses[0].restartCount}{"\t"}{.metadata.deletionTimestamp}{"\n"}{end}' |
        awk -F'\t' -v img="$IMAGE" '$1 == img && $3 == "" {t += $2} END {print t+0}')"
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
  "liveness_probe": $LIVENESS_PROBE,
  "restarts_before_record": ${RESTARTS:-0},
  "restarts_after_record": ${RESTARTS_AFTER:-0},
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
rm -f "$OUT/.in-progress"

echo "   artifacts: $OUT"
[ "$RECORDER_EXIT" -eq 0 ] || die "recorder exited $RECORDER_EXIT"
