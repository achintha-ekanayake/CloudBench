#!/usr/bin/env bash
# run-probe.sh -- one arm, one repeat of the section 6 discriminating probe
# (spec-s6-hpa-discriminating-probe, paper 1 figure F4).
#
# WHAT THE PROBE ASKS. Does a consumer of the benchmark behave measurably
# differently when the benchmark DECLARES different startup dynamics? One
# consumer -- the stock Kubernetes HPA on CPU -- is pointed at `catalog` and
# offered one identical declared load profile under two warm-up presets,
# `off` and `jvm-like`. Everything else is held: same profile, same offered
# rate, same HPA bounds, control law and behaviour, same probe runway, same
# image digest, one node, runs serialised. The arms differ by exactly one
# file, the preset, so a difference in what the HPA produced is
# attributable to the declared startup dynamics and nothing else.
#
# THE HPA IS AN INSTRUMENT, NOT A SUBJECT. Nothing here ranks autoscalers,
# no second autoscaler appears, `docs/00-locked-definition-v3.md` stays at
# v3, and no control-plane code reads an HPA object. The claim this probe
# supports is about BENCHMARKS: a benchmark that cannot declare or vary its
# startup delay cannot support a fair comparison of the things that react
# to it. If a sentence about a probe run starts to read as HPA-vs-anything,
# it is the wrong sentence.
#
# ONE COMMAND, for the reason `calibration/run-calibration.sh` and
# `trace-replay/run-replay.sh` both give: a run that has to be reproduced
# from a remembered sequence of steps stops being reproducible. Everything
# that identifies a run -- arm, preset file and its sha256, profile file
# and its sha256, the values overlay and its sha256, offered rate, HPA
# spec, image digest, CPU request/limit, both probe specs, replica counts,
# restart counts, UTC start and end -- is written to run.json beside the
# raw JSONL, and `analyse-probe.py` refuses to aggregate runs whose
# provenance disagrees.
#
# Usage:
#   ./run-probe.sh <off|jvm-like> [options]
#
# Options:
#   --repeat N        repeat number, recorded in the run id (default 1)
#   --rate N          the measurement rate, req/s (default 400). MUST equal
#                     the profile's measurement stage; test_probe.py pins
#                     the two together.
#   --run-id ID       override the generated run id
#   --cp URL          control-plane base URL (default http://127.0.0.1:18080)
#   --interval D      recorder sampling cadence (default 1s)
#   --pre-roll N      seconds of recording BEFORE the measurement stage
#                     begins (default 90). This is the reference window the
#                     newcomer is judged against, so it must be at least
#                     the thresholds' window and must not exceed the
#                     profile's last pre-measurement stage.
#   --pre-measurement N  seconds the profile spends before the measurement
#                     stage (default 600: 60+60+480). What has to clear the
#                     dialled preset's declared climb (`jvm-like`: 377.1s)
#                     is not this figure but this figure MINUS --pre-roll:
#                     the recorder starts a pre-roll early, and that window
#                     is the reference the newcomer is judged against, so a
#                     climb still running inside it makes the reference a
#                     climbing pod's capacity -- Decision 1b, corrected
#                     2026-12-14. See the gate below for the margin rule.
#   --measurement N   seconds the measurement stage holds (default 780)
#   --measurement-stage N  that stage's 1-based index in the profile
#                     (default 4), recorded so no reader has to infer it
#   --settle N        seconds into the measurement stage before the achieved
#                     rate is checked (default 45)
#   --reset-rate N    req/s offered while the episode reset runs (default
#                     200, the rate the thresholds were calibrated at)
#   --reset-timeout D the reset's own budget (default 6m)
#   --release NAME    Helm release name (default cloudbench-benchmark)
#   --no-reset        skip the closing episode reset. For the PILOT only:
#                     a pilot answers "is 400 req/s achievable", and a
#                     matrix repeat must never skip the reset, which is why
#                     run.json records the flag and analyse-probe.py
#                     EXCLUDES any run that carries it.
#
# Prerequisites:
#   make build-images && make load-images-kind
#   kubectl -n cloudbench port-forward svc/control-plane 18080:8080
# and a cluster whose metrics-server is serving (the chart ships one): an
# HPA with no metrics reports <unknown> and never scales, which looks
# exactly like an autoscaler that chose to do nothing.
set -uo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BENCHMARK="$(cd "$HERE/.." && pwd)"
NS=cloudbench
SERVICE=catalog

ARM="${1:-}"
shift 1 2>/dev/null || true

REPEAT=1
RATE=400
RUN_ID=""
CP="http://127.0.0.1:18080"
INTERVAL=1s
PRE_ROLL=90
PRE_MEASUREMENT=600
MEASUREMENT=780
MEASUREMENT_STAGE=4
SETTLE=45
RESET_RATE=200
RESET_TIMEOUT=6m
RELEASE=cloudbench-benchmark
NO_RESET=false

while [ $# -gt 0 ]; do
        case "$1" in
        --repeat) REPEAT="$2"; shift 2 ;;
        --rate) RATE="$2"; shift 2 ;;
        --run-id) RUN_ID="$2"; shift 2 ;;
        --cp) CP="$2"; shift 2 ;;
        --interval) INTERVAL="$2"; shift 2 ;;
        --pre-roll) PRE_ROLL="$2"; shift 2 ;;
        --pre-measurement) PRE_MEASUREMENT="$2"; shift 2 ;;
        --measurement) MEASUREMENT="$2"; shift 2 ;;
        --measurement-stage) MEASUREMENT_STAGE="$2"; shift 2 ;;
        --settle) SETTLE="$2"; shift 2 ;;
        --reset-rate) RESET_RATE="$2"; shift 2 ;;
        --reset-timeout) RESET_TIMEOUT="$2"; shift 2 ;;
        --release) RELEASE="$2"; shift 2 ;;
        --no-reset) NO_RESET=true; shift 1 ;;
        *) echo "unknown option $1" >&2; exit 2 ;;
        esac
done

die() { echo "run-probe: $*" >&2; exit 1; }

# The request path POST /orders traverses (AD-2), minus $SERVICE which is
# handled separately throughout because it is the dialled and autoscaled one.
REQUEST_PATH_OTHERS="frontend checkout orders"
# Datastores: checked for Ready, never rolled -- see the rollout block.
DATASTORES="postgres-catalog postgres-orders redis nats"

# check_request_path refuses a run whose request path is not in a state a
# measurement can rest on. Added 2026-12-14; see the rollout block for what
# its absence cost.
#
# Two conditions, and the second is the one that matters. Ready is the
# obvious half. The other is restartCount: every pod on this path has just
# been rolled, so a non-zero count means the pod has died SINCE the roll --
# a crash loop in progress, which is exactly the state that produced two
# 25-minute refusals reading as "the request path is already saturated".
# Checking the count rather than a Ready flag catches it, because a
# crash-looping pod is Ready for most of each cycle.
check_request_path() {
        when="$1"
        for svc in $SERVICE $REQUEST_PATH_OTHERS; do
                # deletionTimestamp comes last so an absent one is simply a
                # missing trailing field. A pod being deleted still matches the
                # selector and still reports `phase: Running` -- the same
                # Terminating-pod hazard the provenance block below names -- so
                # right after a rollout the OLD pod, with its whole restart
                # history, is still here. Judging it would refuse every run.
                pods="$(kubectl -n "$NS" get pods -l "app.kubernetes.io/name=$svc" \
                        -o jsonpath='{range .items[*]}{.metadata.name}{" "}{.status.containerStatuses[0].restartCount}{" "}{.status.phase}{" "}{.metadata.deletionTimestamp}{"\n"}{end}' 2>/dev/null)"
                [ -n "$pods" ] || die "no pods found for $svc ($when): the request path is incomplete"
                live=0
                while read -r name restarts phase deleting; do
                        [ -n "$name" ] || continue
                        [ -z "${deleting:-}" ] || continue
                        live=$((live + 1))
                        [ "$phase" = "Running" ] ||
                                die "$name is $phase ($when): a run started here would measure a request path that is not serving"
                        [ "${restarts:-0}" = "0" ] ||
                                die "$name has restarted ${restarts} time(s) since this run rolled it ($when): that is a crash loop in progress, and it presents downstream as a saturated request path rather than as the restart it is -- two jvm-like pilots were lost to exactly this on 2026-12-14"
                done <<EOFPODS
$pods
EOFPODS
                # Every pod skipped as Terminating is a pod not serving, so a
                # service with none left standing fails here rather than
                # passing on an empty loop.
                [ "$live" -gt 0 ] ||
                        die "every pod for $svc is Terminating ($when): nothing on the request path is serving for that service"
        done
        for ds in $DATASTORES; do
                ready="$(kubectl -n "$NS" get pods -l "app.kubernetes.io/name=$ds" \
                        -o jsonpath='{.items[0].status.conditions[?(@.type=="Ready")].status}' 2>/dev/null)"
                [ "$ready" = "True" ] ||
                        die "datastore $ds is not Ready ($when): it is not rolled by this script, so it has to be healthy before the run rather than after it"
        done
        echo "   request path checked $when: $SERVICE $REQUEST_PATH_OTHERS Running with no restarts, $DATASTORES Ready"
}

PRESETS="$BENCHMARK/deploy/helm/cloudbench-benchmark/presets"
CHART="$BENCHMARK/deploy/helm/cloudbench-benchmark"
PROFILE="$HERE/profiles/discriminating-probe.yaml"
APPARATUS="$HERE/values/probe-apparatus.yaml"
HPA_VALUES="$HERE/values/hpa-catalog.yaml"
THRESHOLDS="$BENCHMARK/calibration/thresholds/go.yaml"
# The recorder's own derivation window, read off the artifact rather than
# restated here. It is not a tuning knob for this harness: it is the length
# of the trailing window `internal/scaleout` derives served rate, CPU and
# p95 over, so it is also how long AFTER the step to the measurement rate
# each of those figures still has part of the ladder's top rung inside it.
# `analyse-probe.py` starts the sample-derived figures one window late, and
# can only do so because run.json carries this number.
#
# Measured on the first pilot, which is why this exists: the aggregate
# windowed served rate read exactly 300.0 req/s at the step and climbed
# from there, so a shortfall detector started at the step flagged the whole
# first window -- in every run of every arm alike.
#
# `sed`, not a YAML parser: this gate does not require pyyaml (see
# check-calibration's own treatment), and `window:` is a flat scalar at the
# document's top level. test_probe.py pins the same field from the same
# file, so a format change breaks the gate rather than a run.

# --- argument validation, before anything touches the cluster ----------
# The arm IS the treatment, so it is a closed set: a typo must not become a
# third arm with a chart default behind it.
case "$ARM" in
off | jvm-like) PRESET="$PRESETS/$ARM.yaml" ;;
*) die "arm must be off|jvm-like (got \"$ARM\") -- these are the two arms section 6 compares, and the one thing allowed to differ between them" ;;
esac

# Numeric before use, the guard run-calibration.sh and run-replay.sh both
# carry: a non-numeric value is interpolated RAW into run.json, which makes
# it unparseable -- and that is discovered at analysis time, after the
# cluster run is spent.
for pair in "REPEAT:$REPEAT" "RATE:$RATE" "PRE_ROLL:$PRE_ROLL" "PRE_MEASUREMENT:$PRE_MEASUREMENT" \
        "MEASUREMENT:$MEASUREMENT" "MEASUREMENT_STAGE:$MEASUREMENT_STAGE" "SETTLE:$SETTLE" "RESET_RATE:$RESET_RATE"; do
        name="${pair%%:*}"; val="${pair#*:}"
        case "$val" in
        "" | *[!0-9]*) die "--$(printf %s "$name" | tr '[:upper:]' '[:lower:]' | tr '_' '-') must be a whole number (got \"$val\")" ;;
        esac
done
[ "$PRE_ROLL" -le "$PRE_MEASUREMENT" ] ||
        die "--pre-roll $PRE_ROLL exceeds --pre-measurement $PRE_MEASUREMENT: the recorder would have to start before the profile does"
[ "$SETTLE" -lt "$MEASUREMENT" ] ||
        die "--settle $SETTLE is not inside the --measurement $MEASUREMENT window: the achieved-rate check would fire after the stage it checks"

for f in "$PROFILE" "$APPARATUS" "$HPA_VALUES" "$PRESET" "$THRESHOLDS"; do
        [ -f "$f" ] || die "missing $f"
done
for tool in kubectl helm python3 go curl; do
        command -v "$tool" >/dev/null 2>&1 || die "$tool is required and was not found on PATH"
done

# --- Decision 1b's invariant, checked against the preset itself --------
# The arm's own preset dials the WHOLE `catalog` Deployment, so the two
# pre-window REFERENCE pods are dialled too. If the pre-measurement does
# not clear the preset's declared climb, those pods are still ramping at
# the measurement step: seeding them `warm-at-start` would make the
# reference a cold pod's capacity -- the AuthorityBaseline confound in a
# different costume -- and their per-request CPU burn would fire the HPA
# early. Read off the preset's last `at:` rather than restated here, so a
# preset with a longer climb refuses the run instead of silently producing
# one whose reference pods were never warm.
CLIMB="$(sed -n 's/^[[:space:]]*-[[:space:]]*{at:[[:space:]]*\([0-9]\{1,\}\)s,.*/\1/p' "$PRESET" | sort -n | tail -1)"
if [ -n "${CLIMB:-}" ]; then
        # Decision 1b, corrected 2026-12-14 by the first live `jvm-like`
        # pilot (runs/20261214T062602Z-jvm-like-r0).
        #
        # The invariant is NOT `pre-measurement >= climb`. That was the
        # rule until this date, 390 >= 377 passed it, and the arm was
        # still unmeasurable -- because the recorder starts --pre-roll
        # seconds BEFORE the step, and that window is the reference the
        # newcomer is judged against. With 390/90 it opened at t=300s,
        # inside the steepest stretch of jvm-like's S-curve (capacity
        # 0.55 -> 1.0), so the two reference pods climbed THROUGH the
        # window whose median has to hold still inside the artifact's
        # 0.05 epsilon. That is Finding 5's confound again, wearing the
        # reference window instead of the baseline authority.
        #
        # So the lead -- pre-measurement minus pre-roll -- is what must
        # clear the climb. The same pilot refused at that lead for the
        # related reason: the ladder's achieved-rate check reads the
        # request path at exactly that instant, measured 205 of 300 req/s,
        # and 0.68 is the dial's OWN declared capacity at t=300s, not a
        # saturated path (the same path served 400 req/s at share 1.0000
        # in runs/20261122T120651Z-off-confirm).
        #
        # The 1.2 factor is this project's own tolerance rule, not a new
        # number: presets state tolerance as max(20% of the measured gap,
        # half the window, half the observed range), and for jvm-like the
        # relative term binds at 75.4s. A lead of exactly `climb` would
        # refuse the slow half of runs -- the five calibration reps ran
        # 322.67-421.15s against a 377.1s mean.
        LADDER_LEAD=$((PRE_MEASUREMENT - PRE_ROLL))
        [ $((LADDER_LEAD * 10)) -ge $((CLIMB * 12)) ] ||
                die "--pre-measurement $PRE_MEASUREMENT minus --pre-roll $PRE_ROLL leaves a ${LADDER_LEAD}s lead, which does not clear $ARM's declared ${CLIMB}s climb with the 20% tolerance the preset states (needs $(( (CLIMB * 12 + 9) / 10 ))s): the recorder's reference window would open while that arm's own REFERENCE pods are still ramping, making the reference a climbing pod's capacity (Finding 5's confound) and leaving the ladder's achieved-rate check reading the dial rather than the request path (Decision 1b)"
        echo "   preset declares a ${CLIMB}s climb; the lead before the recorder is ${LADDER_LEAD}s (pre-measurement ${PRE_MEASUREMENT}s - pre-roll ${PRE_ROLL}s)"
fi

THRESHOLDS_WINDOW="$(sed -n 's/^window:[[:space:]]*\([0-9]\{1,\}\)s[[:space:]]*$/\1/p' "$THRESHOLDS" | head -1)"
case "${THRESHOLDS_WINDOW:-}" in
"" | *[!0-9]*) die "could not read a whole number of seconds from \`window:\` in $THRESHOLDS: without it every figure would be quoted over an interval whose first window straddles the step to the measurement rate" ;;
esac
[ "$MEASUREMENT" -gt "$THRESHOLDS_WINDOW" ] ||
        die "--measurement $MEASUREMENT does not exceed the thresholds' window ${THRESHOLDS_WINDOW}s: the whole measurement stage would be the straddle, so there would be no figure to read"

RECORD_SECONDS=$((PRE_ROLL + MEASUREMENT))

api() { # api <method> <path> [body]
        if [ -n "${3:-}" ]; then
                curl -sS --max-time 15 -X "$1" -H 'Content-Type: application/json' -d "$3" "$CP$2"
        else
                curl -sS --max-time 15 -X "$1" "$CP$2"
        fi
}

sha256() { # sha256 <file> -- the one id a reader can re-check a file against
        python3 -I -c "import hashlib,sys;print(hashlib.sha256(open(sys.argv[1],'rb').read()).hexdigest())" "$1"
}

# json_or_null: every value interpolated RAW into run.json's heredoc goes
# through this. An empty read (a dropped port-forward) or an error page
# otherwise makes the file unparseable, and nothing notices until the
# analysis -- the exact failure run-calibration.sh added its `null`
# fallbacks for.
json_or_null() {
        if [ -z "${1:-}" ] || ! printf '%s' "$1" | python3 -I -c "import json,sys;json.load(sys.stdin)" >/dev/null 2>&1; then
                printf 'null'
        else
                printf '%s' "$1"
        fi
}

RECORDER_PID=""
RUNNER_PID=""
cleanup() {
        api POST /api/workload/stop >/dev/null 2>&1
        [ -n "$RECORDER_PID" ] && kill "$RECORDER_PID" 2>/dev/null
        [ -n "$RUNNER_PID" ] && kill "$RUNNER_PID" 2>/dev/null
        [ -n "${BIN:-}" ] && rm -rf "$BIN"
        echo "run-probe: load stopped"
}
trap cleanup EXIT

# --- the control-plane, checked FIRST ----------------------------------
# A helm upgrade, a rollout and two go builds are spent before the first
# call that needs the control-plane, so an unreachable --cp otherwise fails
# minutes in with a half-written run directory behind it. GET status is
# read-only.
api GET /api/workload/status >/dev/null 2>&1 ||
        die "control-plane unreachable at $CP -- start a port-forward first (kubectl -n $NS port-forward svc/control-plane 18080:8080) or pass --cp"

echo "== arm $ARM, repeat $REPEAT"
echo "   preset:  $PRESET"
echo "   profile: $PROFILE"
echo "   record:  ${RECORD_SECONDS}s at $INTERVAL (pre-roll ${PRE_ROLL}s + measurement ${MEASUREMENT}s)"

# --- the arm: chart defaults + the preset + the apparatus --------------
# PHASE ONE of two (Decision 1b). Everything that touches the pod template
# goes on now, before the pods exist: the preset (the treatment), and
# `probe-apparatus.yaml`'s 100m CPU request against the untouched 250m
# limit plus the widened liveness runway. The HPA is deliberately NOT here
# -- see phase two at the measurement step.
#
# Deliberately NOT --reuse-values: an arm's configuration has to be exactly
# "chart defaults plus these named files", or two repeats of the same arm
# can differ by whatever a previous command left in the release.
echo "   helm upgrade, phase 1 (preset + apparatus; no HPA yet)"
timeout 600 helm upgrade --install "$RELEASE" "$CHART" \
        --namespace "$NS" --create-namespace \
        -f "$PRESET" -f "$APPARATUS" >/dev/null ||
        die "helm upgrade (phase 1) failed for arm $ARM"

# --- the instrument must RENDER, BEFORE any load -----------------------
# An absent HPA is not a run with a flat replica count: it is a run with no
# instrument, and it is indistinguishable afterwards from an autoscaler
# that correctly decided to do nothing. The object itself cannot be checked
# yet -- it is attached at the measurement step -- so what is checked here
# is that it RENDERS from the same three files phase two will apply. That
# keeps the matrix's "refuse before load" row honest: a misconfigured
# overlay fails now, not 7 minutes into a run.
helm template "$RELEASE" "$CHART" --namespace "$NS" \
        -f "$PRESET" -f "$APPARATUS" -f "$HPA_VALUES" 2>/dev/null |
        grep -q 'kind: HorizontalPodAutoscaler' ||
        die "the three values files do not render a HorizontalPodAutoscaler: the instrument this probe measures through would be missing (is autoscaling.hpa.enabled true in $HPA_VALUES?). Nothing has been loaded and no run directory was created"

# The bounds and the target, read from the FILE rather than from a live
# object, because the object does not exist yet and the replica floor has
# to be set before it does. `sed` for the same reason the thresholds window
# uses it: this gate does not require pyyaml. These are re-read off the
# LIVE object after phase two and compared, so a mismatch between the file
# and what Kubernetes accepted is caught rather than assumed.
hpa_field() { sed -n "s/^[[:space:]]*$1:[[:space:]]*\([0-9]\{1,\}\)[[:space:]]*$/\1/p" "$HPA_VALUES" | head -1; }
HPA_MIN="$(hpa_field minReplicas)"
HPA_MAX="$(hpa_field maxReplicas)"
HPA_TARGET="$(hpa_field targetCPUUtilizationPercentage)"
HPA_REF="Deployment/$SERVICE"
for pair in "minReplicas:$HPA_MIN" "maxReplicas:$HPA_MAX" "targetCPUUtilizationPercentage:$HPA_TARGET"; do
        name="${pair%%:*}"; val="${pair#*:}"
        case "$val" in
        "" | *[!0-9]*) die "could not read a whole number for $name out of $HPA_VALUES (got \"$val\"): a bound or target this run would be read against is unreadable" ;;
        esac
done
# Below warmjudge's MinWarmPodsForMedian the newcomer is judged against the
# single-pod warmBaseline, which Finding 5 measured as up to 15.8% too high
# for a pod that shares the offered rate -- so the gap would be the moment
# a noise excursion cleared a bar the pod cannot hold. Refuse rather than
# record a run under that authority.
[ "$HPA_MIN" -ge 2 ] ||
        die "the HPA's minReplicas is $HPA_MIN: below warmjudge's MinWarmPodsForMedian=2 the newcomer is judged against the single-pod baseline and the AuthorityBaseline confound returns silently (Finding 5)"
[ "$HPA_MAX" -gt "$HPA_MIN" ] ||
        die "the HPA's maxReplicas ($HPA_MAX) does not exceed minReplicas ($HPA_MIN): it can never scale out, so there is no scale-up path to read"

# --- the replica floor, set operator-side BEFORE the marker ------------
# The HPA's own scale-down stabilisation is deliberately longer than the
# run (values/hpa-catalog.yaml), so a run that STARTED above minReplicas
# would simply stay there and never scale out. The floor is therefore set
# here, by the operator, which is why this happens before the
# autoscaler-owned marker is set -- after it, this write is refused, which
# is the whole point of the marker. The HPA does not exist yet either, so
# nothing contends for the field.
kubectl -n "$NS" scale "deployment/$SERVICE" --replicas="$HPA_MIN" >/dev/null ||
        die "scale to $HPA_MIN failed"

# Fresh pods for BOTH arms. Without this the arm whose preset did not change
# the Deployment template gets no rollout, so its reference pods are
# whatever the last run left running -- days old, with their own restart
# history -- while the other arm's are newly created. That is a second
# difference between the arms, and the one thing this probe may not have.
# It follows the scale above so only `minReplicas` pods are ever rolled.
#
# THE WHOLE REQUEST PATH, not just $SERVICE -- added 2026-12-14, after two
# jvm-like pilots were lost to it. The paragraph above argues that a pod
# "whatever the last run left running -- days old, with their own restart
# history" is a second difference between the arms. That argument does not
# stop at the dialled service: `frontend` is on the same request path
# (AD-2's POST /orders goes through it), and it was rolled by nothing.
#
# What it cost: `20261214T062602Z-jvm-like-r0` and `20261214T070038Z-jvm-like-r0`
# both refused at the ladder's 300 req/s rung, 25 minutes each, against a
# `frontend` pod that had been up 46 days with 69 restarts and was being
# OOMKilled in a crash loop. A freshly rolled pod carries the same 400 req/s
# at 10 Mi (`runs/20261214T080106Z-frontend-capacity`). The harness rolled
# `catalog` and judged `catalog`'s restarts, and was blind to the pod that
# was actually failing.
#
# The datastores are deliberately NOT rolled: they are StatefulSets holding
# the seeded schema, rolling them is slow and risks the data the run needs.
# They are checked for Ready instead, below.
echo "   rollout restart $SERVICE + the rest of the request path (every arm starts from freshly created pods)"
for d in $SERVICE $REQUEST_PATH_OTHERS; do
        kubectl -n "$NS" rollout restart "deployment/$d" >/dev/null || die "rollout restart failed for $d"
done
for d in $SERVICE $REQUEST_PATH_OTHERS; do
        kubectl -n "$NS" rollout status "deployment/$d" --timeout=420s >/dev/null ||
                die "the rollout of $d did not settle: a run started here would be measuring a request path that is still coming up"
done
check_request_path "after the rollout, before any load"
READY="$(kubectl -n "$NS" get deployment "$SERVICE" -o jsonpath='{.status.readyReplicas}')"
[ "${READY:-0}" = "$HPA_MIN" ] ||
        die "expected $HPA_MIN Ready replica(s) before the run, got ${READY:-0}: fewer than two warm reference pods means the newcomer is judged under AuthorityBaseline (Finding 5)"

# --- provenance read BEFORE the run ------------------------------------
# Pods identified by image, not by .items[0]: a Terminating pod still
# reports phase Running, so during a rollout the first item can be the
# OUTGOING pod -- which is how one calibration run recorded the wrong
# image digest.
IMAGE="$(kubectl -n "$NS" get deployment "$SERVICE" -o jsonpath='{.spec.template.spec.containers[0].image}')"
PODS="$(kubectl -n "$NS" get pods -l "app.kubernetes.io/name=$SERVICE" \
        --field-selector=status.phase=Running \
        -o jsonpath='{range .items[*]}{.metadata.name}{"\t"}{.spec.containers[0].image}{"\t"}{.status.containerStatuses[0].imageID}{"\t"}{.status.containerStatuses[0].restartCount}{"\n"}{end}' |
        awk -F'\t' -v img="$IMAGE" '$2 == img')"
[ -n "$PODS" ] || die "no Running pod carries $IMAGE -- refusing to record a run whose subject cannot be identified"
IMAGE_DIGEST="$(printf '%s\n' "$PODS" | awk -F'\t' 'NR==1 {print $3}')"
DIGEST_COUNT="$(printf '%s\n' "$PODS" | awk -F'\t' '{print $3}' | sort -u | wc -l)"
[ "$DIGEST_COUNT" = "1" ] || die "pods disagree on image digest ($DIGEST_COUNT distinct): a run spanning two images measures neither"
RESTARTS_BEFORE="$(printf '%s\n' "$PODS" | awk -F'\t' '{t += $4} END {print t+0}')"
# The exact pod identities, kept so phase two's `helm upgrade` can be shown
# not to have rolled the Deployment. The HPA overlay touches no pod
# template, so the rendered Deployment is byte-identical and Helm's
# three-way merge should leave the pods alone -- but "should" is not a
# measurement, and a rollout in the middle of the window would replace the
# two warm reference pods with cold ones while every other rule still
# passed.
PODS_BEFORE="$(printf '%s\n' "$PODS" | awk -F'\t' '{print $1}' | sort | tr '\n' ' ')"
[ "$RESTARTS_BEFORE" = "0" ] ||
        die "the pods have already restarted $RESTARTS_BEFORE time(s) before any load: a restart resets the counters the sampler reads"
CPU_REQUEST="$(kubectl -n "$NS" get deployment "$SERVICE" -o jsonpath='{.spec.template.spec.containers[0].resources.requests.cpu}')"
CPU_LIMIT="$(kubectl -n "$NS" get deployment "$SERVICE" -o jsonpath='{.spec.template.spec.containers[0].resources.limits.cpu}')"
LIVENESS_PROBE="$(kubectl -n "$NS" get deployment "$SERVICE" -o jsonpath='{.spec.template.spec.containers[0].livenessProbe}')"
READINESS_PROBE="$(kubectl -n "$NS" get deployment "$SERVICE" -o jsonpath='{.spec.template.spec.containers[0].readinessProbe}')"
WARMUP_ARGS="$(kubectl -n "$NS" get deployment "$SERVICE" -o jsonpath='{.spec.template.spec.containers[0].args}')"

# --- binaries, BUILT before anything is timed --------------------------
# `go run` compiles first, and a cold compile is seconds. Both halves of
# this run are timed and joined against each other, so a compile inside
# either launch would land inside the measured window.
BIN="$(mktemp -d)" || die "cannot create a build directory"
for c in profile-runner scaleout-recorder control-plane; do
        ( cd "$BENCHMARK" && go build -o "$BIN/$c" "./cmd/$c" ) || die "go build $c failed"
done

# The run directory is created only once the run can actually proceed, so a
# refused run leaves nothing behind to be mistaken for a measurement.
[ -n "$RUN_ID" ] || RUN_ID="$(date -u +%Y%m%dT%H%M%SZ)-$ARM-r$REPEAT"
OUT="$HERE/runs/$RUN_ID"
mkdir -p "$OUT" || die "cannot create $OUT"

CONDITIONS="probe-s6,arm-$ARM,rate-$RATE,hpa-cpu-${HPA_TARGET}pct,hpa-bounds-${HPA_MIN}-${HPA_MAX},cpu-request-$CPU_REQUEST,image-cached,single-node,serialised-runs,autoscaler-owned,repeat-$REPEAT"

# refuse: abandon the run as a MEASUREMENT while keeping everything it
# produced as evidence. The matrix's refusals are not errors to be hidden
# -- they are the reason a figure can be trusted -- so each one is written
# into run.json, where analyse-probe.py reads it and excludes the run by
# name rather than silently averaging it in.
REFUSAL=""
write_run_json() {
        cat > "$OUT/run.json" <<JSON
{
  "run_id": "$RUN_ID",
  "spec": "spec-s6-hpa-discriminating-probe (paper 1 section 6, figure F4)",
  "arm": "$ARM",
  "repeat": $REPEAT,
  "service": "$SERVICE",
  "preset_file": "presets/$ARM.yaml",
  "preset_sha256": "$PRESET_SHA",
  "values_file": "probe/values/hpa-catalog.yaml",
  "apparatus_file": "probe/values/probe-apparatus.yaml",
  "apparatus_sha256": "$APPARATUS_SHA",
  "hpa_attached_at": "${HPA_ATTACHED_AT:-}",
  "values_sha256": "$VALUES_SHA",
  "profile_file": "probe/profiles/discriminating-probe.yaml",
  "profile_sha256": "$PROFILE_SHA",
  "thresholds_file": "calibration/thresholds/go.yaml",
  "thresholds_sha256": "$THRESHOLDS_SHA",
  "thresholds_window_seconds": $THRESHOLDS_WINDOW,
  "offered_rate": $RATE,
  "measurement_stage_index": $MEASUREMENT_STAGE,
  "pre_measurement_seconds": $PRE_MEASUREMENT,
  "measurement_seconds": $MEASUREMENT,
  "pre_roll_seconds": $PRE_ROLL,
  "record_seconds": $RECORD_SECONDS,
  "settle_seconds": $SETTLE,
  "interval": "$INTERVAL",
  "hpa": {
    "name": "$SERVICE",
    "scale_target_ref": "$HPA_REF",
    "min_replicas": $HPA_MIN,
    "max_replicas": $HPA_MAX,
    "target_cpu_utilization_percentage": $HPA_TARGET,
    "spec": $(json_or_null "${HPA_SPEC:-}"),
    "status_at_settle": $(json_or_null "${HPA_STATUS_AT_SETTLE:-}"),
    "status_after": $(json_or_null "${HPA_STATUS_AFTER:-}")
  },
  "image": "$IMAGE",
  "image_digest": "$IMAGE_DIGEST",
  "cpu_request": "$CPU_REQUEST",
  "cpu_limit": "$CPU_LIMIT",
  "liveness_probe": $(json_or_null "$LIVENESS_PROBE"),
  "readiness_probe": $(json_or_null "$READINESS_PROBE"),
  "container_args": $(json_or_null "$WARMUP_ARGS"),
  "declared_slo": $(json_or_null "$DECLARED_SLO"),
  "replicas_at_record_start": ${REPLICAS_AT_START:-null},
  "replicas_at_record_end": ${REPLICAS_AT_END:-null},
  "restarts_before_record": $RESTARTS_BEFORE,
  "restarts_after_record": ${RESTARTS_AFTER:-null},
  "autoscaler_owned": $(json_or_null "$MARKER_STATUS"),
  "operator_scale_refused": ${SCALE_REFUSED:-null},
  "operator_scale_detail": "${SCALE_DETAIL:-}",
  "replicas_before_operator_scale": ${REPLICAS_BEFORE_SCALE:-null},
  "replicas_after_operator_scale": ${REPLICAS_AFTER_SCALE:-null},
  "conditions": "$CONDITIONS",
  "reset_skipped": $NO_RESET,
  "reset_exit": ${RESET_EXIT:-null},
  "started_at": "$STARTED_AT",
  "ended_at": "${ENDED_AT:-}",
  "measurement_started_at": "${MEASUREMENT_STARTED_AT:-}",
  "workload_status_at_settle": $(json_or_null "${STATUS_AT_SETTLE:-}"),
  "workload_status_after": $(json_or_null "${STATUS_AFTER:-}"),
  "achieved_rate_at_settle": ${ACHIEVED:-null},
  "runner_exit": ${RUNNER_EXIT:-null},
  "recorder_exit": ${RECORDER_EXIT:-null},
  "refusal": $([ -n "$REFUSAL" ] && printf '"%s"' "$REFUSAL" || printf 'null')
}
JSON
}
refuse() {
        REFUSAL="$1"
        ENDED_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
        [ -n "$RECORDER_PID" ] && { kill "$RECORDER_PID" 2>/dev/null; wait "$RECORDER_PID" 2>/dev/null; RECORDER_PID=""; }
        [ -n "$RUNNER_PID" ] && { kill "$RUNNER_PID" 2>/dev/null; wait "$RUNNER_PID" 2>/dev/null; RUNNER_PID=""; }
        write_run_json
        echo "run-probe: REFUSED: $1" >&2
        echo "run-probe: the artifacts in $OUT are kept as evidence; analyse-probe.py will exclude this run by name" >&2
        exit 1
}

PRESET_SHA="$(sha256 "$PRESET")"
VALUES_SHA="$(sha256 "$HPA_VALUES")"
APPARATUS_SHA="$(sha256 "$APPARATUS")"
PROFILE_SHA="$(sha256 "$PROFILE")"
THRESHOLDS_SHA="$(sha256 "$THRESHOLDS")"
# The declared SLO this run's headline figure is read against comes from the
# Metadata interface -- the application's own declaration, not a threshold
# this harness invented. Read off the rendered ConfigMap so the figure cites
# what the deployed release actually declares.
DECLARED_SLO="$(kubectl -n "$NS" get configmap cloudbench-metadata -o jsonpath='{.data}' 2>/dev/null |
        python3 -I -c '
import json, sys
raw = sys.stdin.read()
try:
    data = json.loads(raw)
except ValueError:
    sys.exit(1)
blob = next(iter(data.values())) if isinstance(data, dict) and data else ""
# metadata.yaml is YAML, and pyyaml is not a dependency of this gate. The
# two fields wanted are flat scalars on the catalog service entry, so they
# are read by scanning rather than by parsing a document this script has no
# parser for. A miss prints nothing and run.json records null -- the figure
# then has no declared threshold to cite, which analyse-probe.py reports.
svc = None
out = {}
for line in blob.splitlines():
    s = line.strip()
    if s.startswith("- name:"):
        svc = s.split(":", 1)[1].strip()
    if svc == "catalog" and s.startswith("slo:"):
        body = s.split(":", 1)[1].strip().strip("{}")
        for part in body.split(","):
            if ":" in part:
                k, v = part.split(":", 1)
                try:
                    out[k.strip()] = float(v.strip())
                except ValueError:
                    pass
        break
print(json.dumps(out) if out else "")
' 2>/dev/null)"
[ -n "$DECLARED_SLO" ] ||
        echo "run-probe: warning: could not read catalog's declared SLO from the metadata ConfigMap; run.json records null and the SLO figure will say so" >&2

# --- the autoscaler-owned marker ---------------------------------------
# Set for EVERY run, not just as a courtesy: for the duration of a probe
# run the autoscaler under test is the only legitimate writer of
# `replicas`, and the marker is what makes an operator scale() a refusal
# rather than a silent corruption of the data. The HPA writes through the
# Deployment's scale subresource, so the marker does not block it -- that
# asymmetry is the design (templates/hpa.yaml).
"$BIN/control-plane" lifecycle autoscaler-owned set \
        --note "probe-s6 arm=$ARM repeat=$REPEAT run=$RUN_ID" >/dev/null ||
        die "could not set the autoscaler-owned marker"
MARKER_STATUS="$(kubectl -n "$NS" get configmap cloudbench-autoscaler-owned -o jsonpath='{.data}' 2>/dev/null)"

STARTED_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"

# --- load: the declared profile, driven by cmd/profile-runner ----------
# profile-runner issues its own start() before its first set_rate (set_rate
# is rejected with `workload_not_running` while the generator is stopped).
# This stop buys a known STATE: a generator left running by an interrupted
# earlier run would otherwise be offering that rate through the ladder.
api POST /api/workload/stop >/dev/null 2>&1
"$BIN/profile-runner" \
        --control-plane-addr "$CP" \
        --profile "$PROFILE" \
        --output "$OUT/profile-result-$RUN_ID.json" >"$OUT/profile-runner.log" 2>&1 &
RUNNER_PID=$!

# The recorder starts PRE_ROLL seconds before the measurement stage, so the
# two reference pods have a full window of history at a STABLE rate behind
# them when the HPA fires -- the same thing run-calibration.sh buys with
# the recorder's own ScaleAfter=window, and for the same reason: the
# newcomer is judged against the live median of those pods, which has to
# hold still inside the artifact's epsilon.
LEAD=$((PRE_MEASUREMENT - PRE_ROLL))
echo "   ladder: ${LEAD}s before the recorder starts"
sleep "$LEAD"
kill -0 "$RUNNER_PID" 2>/dev/null || die "cmd/profile-runner exited during the ladder; see $OUT/profile-runner.log"

# The generator has to be keeping up BEFORE any recording is spent. This
# reads the ladder's current rung rather than the measurement rate -- the
# step to 400 has not happened yet -- and it is the cheap half of the
# achieved-rate refusal: a request path already saturated at the ladder's
# top rung cannot carry the measurement rate, and catching it here costs
# seconds instead of the whole window.
STATUS_LADDER="$(api GET /api/workload/status)"
LADDER_TARGET="$(printf '%s' "$STATUS_LADDER" | sed -n 's/.*"target_rate":\([0-9.]*\).*/\1/p')"
LADDER_ACHIEVED="$(printf '%s' "$STATUS_LADDER" | sed -n 's/.*"achieved_rate":\([0-9.]*\).*/\1/p')"
if [ -n "$LADDER_TARGET" ] && [ -n "$LADDER_ACHIEVED" ]; then
        awk -v a="$LADDER_ACHIEVED" -v r="$LADDER_TARGET" 'BEGIN { exit (a >= 0.95 * r) ? 0 : 1 }' ||
                die "the generator achieved only $LADDER_ACHIEVED of the ladder's $LADDER_TARGET req/s: the request path is already saturated below the measurement rate, so this would not be a run at $RATE -- refusing before any recording is spent"
else
        echo "run-probe: warning: could not read the ladder's achieved rate from the workload status; the measurement-stage check still applies" >&2
fi

# Again, here: the first check was before the ladder, and the ladder is
# 510s of real load during which a pod can die. Catching it now costs one
# API call and saves the 13-minute measurement window.
check_request_path "at the recorder's start, after the ladder"

REPLICAS_AT_START="$(kubectl -n "$NS" get deployment "$SERVICE" -o jsonpath='{.status.readyReplicas}')"
[ "${REPLICAS_AT_START:-0}" = "$HPA_MIN" ] ||
        die "there are ${REPLICAS_AT_START:-0} Ready pod(s) at the recorder's start, not the HPA's floor of $HPA_MIN: with fewer than two warm pods the newcomer is judged under AuthorityBaseline (Finding 5), and with more the HPA has nothing to scale out from"

echo "   recording $SERVICE for ${RECORD_SECONDS}s at $INTERVAL"
# No --scale-to: the HPA owns `replicas` for this run, and the recorder's
# own flag documents exactly this case. --seed-prewindow-warm true makes
# the two pods already Ready the reference the newcomer is judged against,
# instead of the single-pod baseline a load-sharing pod cannot clear
# (Finding 7). Sound here for the reason it is sound in
# run-calibration.sh: this script warmed those pods itself, with the
# profile's own ladder, and refuses to record a run whose generator never
# reached the rate or whose pods restarted on the way up.
"$BIN/scaleout-recorder" \
        --thresholds "$THRESHOLDS" \
        --service "$SERVICE" \
        --duration "${RECORD_SECONDS}s" \
        --interval "$INTERVAL" \
        --seed-prewindow-warm true \
        --conditions "$CONDITIONS" \
        --output-dir "$OUT" >"$OUT/recorder.log" 2>&1 &
RECORDER_PID=$!

echo "   pre-roll ${PRE_ROLL}s (the reference window)"
sleep "$PRE_ROLL"
kill -0 "$RECORDER_PID" 2>/dev/null || refuse "the recorder exited during the pre-roll; see $OUT/recorder.log"
kill -0 "$RUNNER_PID" 2>/dev/null || refuse "cmd/profile-runner exited before the measurement stage; see $OUT/profile-runner.log"
MEASUREMENT_STARTED_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
echo "   measurement stage ($MEASUREMENT_STAGE) begins: $RATE req/s for ${MEASUREMENT}s"

# --- PHASE TWO: the instrument is attached HERE ------------------------
# Decision 1b. The chart dials the whole `catalog` Deployment, so in the
# `jvm-like` arm the two REFERENCE pods are themselves climbing through the
# ladder, and the dial's `cpu` knob is a per-request CPU BURN -- so an HPA
# present during the ladder would see those pods above any workable target
# and scale out before the measurement step, leaving three pods and nothing
# to scale out from. Attaching it at the step is what makes that arm
# possible, and it is done identically in both arms so the arms still
# differ by one file.
#
# Safe as an in-run `helm upgrade` because `hpa-catalog.yaml` contains
# `autoscaling.hpa` and nothing else: the rendered Deployment is
# byte-identical to phase one's, so Helm's three-way merge has nothing to
# patch on the pod template. That is checked below rather than trusted --
# the pod identities and restart counts are compared across the upgrade.
echo "   helm upgrade, phase 2: attaching the HPA"
timeout 300 helm upgrade "$RELEASE" "$CHART" \
        --namespace "$NS" \
        -f "$PRESET" -f "$APPARATUS" -f "$HPA_VALUES" >/dev/null ||
        refuse "helm upgrade (phase 2, attaching the HPA) failed: the instrument never reached the cluster, so the measurement window has no autoscaler in it"
HPA_ATTACHED_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"

# The live object, now, against the figures read out of the file before it
# existed. A mismatch means Kubernetes accepted something other than what
# this run claims to have been read against.
HPA_SPEC="$(kubectl -n "$NS" get hpa "$SERVICE" -o jsonpath='{.spec}' 2>/dev/null)"
[ -n "$HPA_SPEC" ] ||
        refuse "no HorizontalPodAutoscaler named $SERVICE in namespace $NS after phase two: the instrument this probe measures through is missing"
LIVE_REF="$(kubectl -n "$NS" get hpa "$SERVICE" -o jsonpath='{.spec.scaleTargetRef.kind}/{.spec.scaleTargetRef.name}')"
LIVE_MIN="$(kubectl -n "$NS" get hpa "$SERVICE" -o jsonpath='{.spec.minReplicas}')"
LIVE_MAX="$(kubectl -n "$NS" get hpa "$SERVICE" -o jsonpath='{.spec.maxReplicas}')"
LIVE_TARGET="$(kubectl -n "$NS" get hpa "$SERVICE" -o jsonpath='{.spec.metrics[0].resource.target.averageUtilization}')"
[ "$LIVE_REF" = "$HPA_REF" ] ||
        refuse "the live HPA targets $LIVE_REF, not $HPA_REF: it is not the instrument on the service being measured"
[ "$LIVE_MIN" = "$HPA_MIN" ] && [ "$LIVE_MAX" = "$HPA_MAX" ] && [ "$LIVE_TARGET" = "$HPA_TARGET" ] ||
        refuse "the live HPA reads bounds $LIVE_MIN-$LIVE_MAX target $LIVE_TARGET%, but this run was set up against $HPA_MIN-$HPA_MAX target $HPA_TARGET% from $HPA_VALUES: the figures the run would be reported with are not the ones in force"

# Did phase two roll the Deployment? If it did, the two warm reference pods
# were replaced with cold ones inside the window and every figure that
# rests on them is void -- while the seeding, authority and restart rules
# would all still pass, because the new pods have their own clean counters.
PODS_AT_STEP="$(kubectl -n "$NS" get pods -l "app.kubernetes.io/name=$SERVICE" \
        --field-selector=status.phase=Running \
        -o jsonpath='{range .items[*]}{.metadata.name}{"\n"}{end}' | sort | tr '\n' ' ')"
[ "$PODS_AT_STEP" = "$PODS_BEFORE" ] ||
        refuse "attaching the HPA changed the pod set (before: $PODS_BEFORE / at the step: $PODS_AT_STEP): phase two rolled the Deployment, so the reference pods the newcomer is judged against are not the ones the ladder warmed"
echo "   hpa attached: ${HPA_REF} on CPU at ${HPA_TARGET}% of the request, bounds ${HPA_MIN}-${HPA_MAX}; pod set unchanged"

# --- the achieved-rate refusal -----------------------------------------
# `achieved_rate` measures only the CURRENT rate window (CAP-7), so after
# the settle it describes the measurement rate and not the ladder. A run
# whose generator never reached the rate is not a run at that rate, and a
# figure derived from it would name a load that never happened.
sleep "$SETTLE"
STATUS_AT_SETTLE="$(api GET /api/workload/status)"
ACHIEVED="$(printf '%s' "$STATUS_AT_SETTLE" | sed -n 's/.*"achieved_rate":\([0-9.]*\).*/\1/p')"
[ -n "$ACHIEVED" ] || refuse "GET /api/workload/status reported no achieved rate ${SETTLE}s into the measurement stage, so the run cannot be shown to have happened at $RATE req/s"
awk -v a="$ACHIEVED" -v r="$RATE" 'BEGIN { exit (a >= 0.95 * r) ? 0 : 1 }' ||
        refuse "the generator achieved only $ACHIEVED of $RATE req/s ${SETTLE}s into the measurement stage: this is not a run at $RATE"
echo "   achieved $ACHIEVED of $RATE req/s"
# The HPA's OWN view, recorded at the settle and again at the end. Without
# it, a run in which the autoscaler never scaled cannot distinguish "CPU
# stayed under target" from "the metrics API returned no utilisation and the
# HPA reported <unknown>" -- which look identical in a replica series and
# mean opposite things.
HPA_STATUS_AT_SETTLE="$(kubectl -n "$NS" get hpa "$SERVICE" -o jsonpath='{.status}' 2>/dev/null)"
echo "   hpa: $(kubectl -n "$NS" get hpa "$SERVICE" --no-headers 2>/dev/null)"

# --- the marker, demonstrated rather than asserted ---------------------
# One operator scale() inside the measured window. It MUST be refused 409
# autoscaler_owned, and the HPA's own writes must carry on regardless --
# that division is what lets this run claim the replica series is the
# autoscaler's alone. A scale that SUCCEEDS here ends the run: an operator
# write landed inside the window and the series is no longer the
# autoscaler's.
REPLICAS_BEFORE_SCALE="$(kubectl -n "$NS" get deployment "$SERVICE" -o jsonpath='{.spec.replicas}')"
SCALE_OUT="$("$BIN/control-plane" lifecycle scale --service "$SERVICE" --replicas "$((HPA_MAX + 2))" 2>&1)"
SCALE_STATUS=$?
REPLICAS_AFTER_SCALE="$(kubectl -n "$NS" get deployment "$SERVICE" -o jsonpath='{.spec.replicas}')"
SCALE_DETAIL="$(printf '%s' "$SCALE_OUT" | tr -d '"\\' | tr '\n\t' '  ' | cut -c1-400)"
if [ "$SCALE_STATUS" -eq 0 ]; then
        SCALE_REFUSED=false
        refuse "an operator scale() to $((HPA_MAX + 2)) replicas SUCCEEDED inside the measured window: the autoscaler-owned marker did not hold, so the replica series is not the autoscaler's alone"
fi
# Matched on the MESSAGE, not on the literal code `autoscaler_owned`.
# AD-13's envelope carries HTTPStatus 409 and Code `autoscaler_owned`, but
# `scale()` has no HTTP route -- it is operator-side CLI only (there is no
# mux.Handle for it in cmd/control-plane) -- and `LifecycleError.Error()`
# returns the Message alone, so the code never reaches a CLI caller. The
# fingerprint used instead is the pair of literals only
# k8sclient.NewAutoscalerOwnedError produces: the phrase and the marker
# ConfigMap's own name. test_probe.py pins both against errors.go, so a
# change to that message breaks the gate rather than a cluster run.
#
# This check is why the first pilot refused itself: it matched the code
# string, which the CLI does not print, and reported a correct refusal as
# the wrong one.
case "$SCALE_OUT" in
*"autoscaler-owned flag is set"*cloudbench-autoscaler-owned*) SCALE_REFUSED=true ;;
*)
        SCALE_REFUSED=false
        refuse "an operator scale() was rejected, but not as the autoscaler-owned refusal ($SCALE_DETAIL): the refusal this run rests on is not the one that happened"
        ;;
esac
[ "$REPLICAS_BEFORE_SCALE" = "$REPLICAS_AFTER_SCALE" ] ||
        refuse "the Deployment's replicas moved from $REPLICAS_BEFORE_SCALE to $REPLICAS_AFTER_SCALE across a refused operator scale(): the refusal did not actually refuse"
echo "   operator scale() refused 409 autoscaler_owned; replicas unchanged at $REPLICAS_AFTER_SCALE"

# --- wait out the window ------------------------------------------------
echo "   holding: $((MEASUREMENT - SETTLE))s of measurement left"
wait "$RECORDER_PID"
RECORDER_EXIT=$?
RECORDER_PID=""
ENDED_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"

REPLICAS_AT_END="$(kubectl -n "$NS" get deployment "$SERVICE" -o jsonpath='{.status.readyReplicas}')"
HPA_STATUS_AFTER="$(kubectl -n "$NS" get hpa "$SERVICE" -o jsonpath='{.status}' 2>/dev/null)"
echo "   hpa at end: $(kubectl -n "$NS" get hpa "$SERVICE" --no-headers 2>/dev/null)"
STATUS_AFTER="$(api GET /api/workload/status)"
# Re-read restarts: a pod killed mid-run resets every counter the sampler
# reads, so the before/after pair is what says whether the series is one
# continuous measurement.
RESTARTS_AFTER="$(kubectl -n "$NS" get pods -l "app.kubernetes.io/name=$SERVICE" \
        --field-selector=status.phase=Running \
        -o jsonpath='{range .items[*]}{.spec.containers[0].image}{"\t"}{.status.containerStatuses[0].restartCount}{"\n"}{end}' |
        awk -F'\t' -v img="$IMAGE" '$1 == img {t += $2} END {print t+0}')"

# The drain stage keeps load flowing past the last sample, so the recorder
# never sees profile-runner's own stop(). Wait it out rather than killing
# it: the results artifact is written at the end of the run and the
# measurement stage's achieved rate lives in it.
echo "   drain: waiting for cmd/profile-runner to finish"
wait "$RUNNER_PID"
RUNNER_EXIT=$?
RUNNER_PID=""

write_run_json
echo "   artifacts: $OUT"

[ "$RESTARTS_AFTER" = "0" ] ||
        refuse "a pod restarted $RESTARTS_AFTER time(s) inside the recorded window: a restart resets the counters the sampler reads, so the series is not one continuous measurement"
[ "$RECORDER_EXIT" -eq 0 ] ||
        refuse "cmd/scaleout-recorder exited $RECORDER_EXIT: the series is truncated"
[ "$RUNNER_EXIT" -eq 0 ] ||
        refuse "cmd/profile-runner exited $RUNNER_EXIT: the arms were not offered the same load"

# --- the episode reset, so the next repeat starts from a baseline ------
# Order forced by the marker: `lifecycle reset` is refused while the
# autoscaler-owned flag is set (it marks an active run, and a reset during
# one is refused), so the marker is cleared, the reset runs, and the marker
# is set again -- left set either way, so an interrupted repeat does not
# leave the cluster open to an operator write.
#
# The reset needs load: its warmed judgement reads served-rate-per-CPU, so
# a service nobody is driving yields no verdict at all and its own load
# gate refuses. This drives the reset's rate directly through the Workload
# API rather than through the profile, because this is not part of the
# measurement.
RESET_EXIT=0
if [ "$NO_RESET" = "true" ]; then
        echo "   reset SKIPPED (--no-reset): this run is a pilot and analyse-probe.py will exclude it"
else
        echo "   episode reset: clearing the marker, resetting to $HPA_MIN at $RESET_RATE req/s"
        "$BIN/control-plane" lifecycle autoscaler-owned clear >/dev/null ||
                die "could not clear the autoscaler-owned marker, so the reset cannot run"
        api POST /api/workload/start >/dev/null 2>&1
        api POST /api/workload/rate "{\"rate\":$RESET_RATE}" >/dev/null ||
                echo "run-probe: warning: could not set the reset's load rate; the reset's own load gate will report it" >&2
        sleep 30
        "$BIN/control-plane" lifecycle reset \
                --service "$SERVICE" \
                --replicas "$HPA_MIN" \
                --thresholds "$THRESHOLDS" \
                --offered-rate "$RESET_RATE" \
                --timeout "$RESET_TIMEOUT" 2>&1 | tee "$OUT/reset.log"
        RESET_EXIT="${PIPESTATUS[0]}"
        api POST /api/workload/stop >/dev/null 2>&1
        # Set BEFORE the exit check, so a failed reset still leaves the
        # cluster owned rather than open.
        "$BIN/control-plane" lifecycle autoscaler-owned set \
                --note "probe-s6 post-reset run=$RUN_ID" >/dev/null ||
                echo "run-probe: warning: could not re-set the autoscaler-owned marker" >&2
fi

write_run_json

python3 -I "$HERE/analyse-probe.py" "$OUT"
ANALYSIS_EXIT=$?

[ "$RESET_EXIT" -eq 0 ] ||
        die "lifecycle reset exited $RESET_EXIT (see $OUT/reset.log): the next repeat would not start from the declared baseline, so the matrix stops here. This run's own artifacts are complete"
[ "$ANALYSIS_EXIT" -eq 0 ] ||
        die "analyse-probe.py exited $ANALYSIS_EXIT -- see the FAIL line(s) above: this run is not a measurement"
echo "run-probe: $RUN_ID is a measurement of arm $ARM; figures above and in $OUT/report.json"
