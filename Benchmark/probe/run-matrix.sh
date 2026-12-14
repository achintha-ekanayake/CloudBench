#!/usr/bin/env bash
# run-matrix.sh -- the section 6 matrix: both arms, N repeats each, strictly
# serialised (spec-s6-hpa-discriminating-probe).
#
# This is a loop around `run-probe.sh` and nothing else. It holds no
# measurement logic, no refusal and no figure: every rule lives in
# `run-probe.sh` (which refuses a run that is not a measurement) and in
# `analyse-probe.py` (which excludes one by name). What this file owns is
# the ORDER -- one run at a time, never two, because "same load, image-cache
# state and node conditions" stops being true the moment two runs overlap,
# and because the HPA, the marker and the episode reset are all
# cluster-global state that a second concurrent run would fight over.
#
# Usage:
#   ./run-matrix.sh [--repeats N] [--arms "off jvm-like"] [-- <run-probe args>]
#
# A refused run does NOT stop the matrix: it keeps its artifacts, run.json
# records why, and the analyser excludes it -- so the remaining repeats are
# still worth having. Two refusals IN A ROW do stop it, because that is a
# systemic failure and the remaining runs would cost hours to reproduce it.
#
# A refused episode reset is inside that count rather than special-cased:
# `run-probe.sh` dies on it, so the run exits non-zero and the very next
# repeat -- which is the one that would start from an undeclared state --
# is the second of the two that stops the matrix. One wasted repeat buys a
# rule with no second code path in it.
set -uo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

REPEATS=3
ARMS="off jvm-like"
EXTRA=()
while [ $# -gt 0 ]; do
        case "$1" in
        --repeats) REPEATS="$2"; shift 2 ;;
        --arms) ARMS="$2"; shift 2 ;;
        --) shift; EXTRA=("$@"); break ;;
        *) echo "unknown option $1" >&2; exit 2 ;;
        esac
done
case "$REPEATS" in
"" | *[!0-9]*) echo "run-matrix: --repeats must be a whole number" >&2; exit 2 ;;
esac

STARTED="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
DIRS=()
CONSECUTIVE=0
FAILED=0
for arm in $ARMS; do
        for r in $(seq 1 "$REPEATS"); do
                id="$(date -u +%Y%m%dT%H%M%SZ)-$arm-r$r"
                echo "=== matrix: arm $arm repeat $r -> $id"
                "$HERE/run-probe.sh" "$arm" --repeat "$r" --run-id "$id" ${EXTRA[@]+"${EXTRA[@]}"}
                status=$?
                DIRS+=("$HERE/runs/$id")
                if [ "$status" -eq 0 ]; then
                        CONSECUTIVE=0
                        echo "=== matrix: $id OK"
                        continue
                fi
                FAILED=$((FAILED + 1))
                CONSECUTIVE=$((CONSECUTIVE + 1))
                echo "=== matrix: $id exited $status -- kept as evidence; analyse-probe.py will say why" >&2
                if [ "$CONSECUTIVE" -ge 2 ]; then
                        echo "=== matrix: two runs in a row failed -- stopping rather than spending the rest of the matrix reproducing a systemic fault" >&2
                        break 2
                fi
        done
done

echo "=== matrix: started $STARTED, finished $(date -u +%Y-%m-%dT%H:%M:%SZ), $FAILED of ${#DIRS[@]} run(s) did not exit 0"
echo "=== matrix: analysing ${#DIRS[@]} run(s)"
python3 -I "$HERE/analyse-probe.py" "${DIRS[@]}" --out "$HERE/runs/matrix-$(date -u +%Y%m%dT%H%M%SZ).json"
exit $?
