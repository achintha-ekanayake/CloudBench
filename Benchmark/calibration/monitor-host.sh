#!/usr/bin/env bash
# Story 10.4b Phase 2a -- continuous host and co-tenant monitor.
#
# SEPARATE from run-calibration.sh's per-run sampler and does not touch it.
# Two reasons it exists:
#
#   1. The per-run sampler covers only the 4-minute recording -- 13% of a
#      30-minute cadence -- and the uncovered 26 minutes is exactly the
#      inter-run gap in which a bracketed regime transition must occur. This
#      one runs continuously, so the gap is observed.
#   2. The ratified condition "single node with nothing else scheduled" is
#      NOT met: another kind cluster shares the host. Researcher direction
#      (2026-12-25) is to measure it rather than stop it.
#
# Read-only: /proc and /sys, plus one `docker inspect` per container at
# start to resolve cgroup paths. Counters are monotonic, so a per-tick delta
# is exact. Absent sources are null, never 0.
#
# Phase 2a is a DIAGNOSTIC under shared-host conditions. It cannot certify
# compliance with the isolation requirement and does not claim to.
set -u
cd "$(dirname "$0")"

INTERVAL="${INTERVAL:-5}"
OUT="host-series/host-series-$(date -u +%Y%m%dT%H%M%SZ).jsonl"
META="${OUT%.jsonl}.meta.json"

# Resolve each non-CloudBench node container's cgroup. Re-resolved whenever
# the cached path stops being readable, NOT once at startup: a co-tenant that
# stops and comes back would otherwise never be seen again. Re-resolution is
# triggered by a failed read rather than polled, so the steady state costs no
# docker calls on the measured host.
resolve() {
    names=""; paths=""
    for c in $(docker ps --format '{{.Names}}' 2>/dev/null); do
        case "$c" in cloudbench-*) continue ;; esac
        id="$(docker inspect --format '{{.Id}}' "$c" 2>/dev/null)" || continue
        [ -n "$id" ] || continue
        cg="$(find /sys/fs/cgroup -maxdepth 3 -type d -name "*${id}*" 2>/dev/null | head -1)"
        [ -n "$cg" ] || continue
        names="$names $c"; paths="$paths $cg"
    done
}
resolve
ticks=0

# When monitoring began. Attempts before this retain MISSING co-tenant
# measurements; they are not imputed.
cat > "$META" <<EOF
{
  "monitoring_began_utc": "$(date -u +%Y-%m-%dT%H:%M:%SZ)",
  "interval_seconds": $INTERVAL,
  "co_tenants":$(printf '%s' "$names" | awk '{printf "["; for(i=1;i<=NF;i++) printf "%s\"%s\"", (i>1?",":""), $i; printf "]"}'),
  "note": "Attempts recorded before monitoring_began_utc carry no co-tenant measurement. Absent is absent: do not impute."
}
EOF
echo "monitoring from $(date -u +%Y-%m-%dT%H:%M:%SZ), co-tenants:$names" >&2
echo "  -> $OUT" >&2

while :; do
    psi_cpu="$(awk '/^some/{split($2,a,"=");split($5,b,"=");print a[2]" "b[2];exit}' /proc/pressure/cpu 2>/dev/null)"
    psi_io="$(awk '/^some/{split($5,b,"=");print b[2];exit}' /proc/pressure/io 2>/dev/null)"
    pc_avg=""; pc_tot=""
    if [ -n "$psi_cpu" ]; then pc_avg="${psi_cpu%% *}"; pc_tot="${psi_cpu##* }"; fi
    la="$(cut -d' ' -f1 /proc/loadavg 2>/dev/null)"
    khz="$(cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_cur_freq 2>/dev/null)"
    temp="$(cat /sys/class/thermal/thermal_zone0/temp 2>/dev/null)"

    # With no co-tenant the read loop below never runs, so a failed read can
    # never trigger re-resolution and a co-tenant that COMES BACK would be
    # missed for the rest of the campaign. Re-resolve on a slow timer while
    # the list is empty: one `docker ps` a minute on the measured host.
    ticks=$((ticks + 1))
    if [ -z "$names" ] && [ $((ticks % 12)) -eq 0 ]; then
        resolve
        [ -n "$names" ] && echo "co-tenant appeared:$names" >&2
    fi

    # A read that comes back empty means the cgroup is gone: re-resolve once
    # and retry, so a co-tenant that restarts is picked up again.
    tries=0
    while :; do
        ct="["; first=1; i=0; miss=0
        set -- $paths
        for n in $names; do
            i=$((i+1)); cg="$(eval echo \${$i})"
            u="$(awk '/^usage_usec/{print $2;exit}' "$cg/cpu.stat" 2>/dev/null)"
            m="$(cat "$cg/memory.current" 2>/dev/null)"
            t="$(awk '/^throttled_usec/{print $2;exit}' "$cg/cpu.stat" 2>/dev/null)"
            # No reading means the cgroup is gone. Omit the entry entirely
            # rather than emitting its name with null fields: a consumer
            # counting co_tenants would otherwise read a departed container
            # as still present. The first campaign's series carries 547 such
            # rows over the 45 min after the co-tenant exited.
            if [ -z "$u" ]; then miss=1; continue; fi
            [ "$first" = "1" ] || ct="$ct,"
            first=0
            ct="$ct{\"name\":\"$n\",\"usage_usec\":$u,\"memory_bytes\":${m:-null},\"throttled_usec\":${t:-null}}"
        done
        ct="$ct]"
        [ "$miss" = "0" ] && break
        [ "$tries" -ge 1 ] && break
        tries=$((tries+1)); resolve
    done

    printf '{"ts":"%s","loadavg1":%s,"psi_cpu_some_avg10":%s,"psi_cpu_some_total":%s,"psi_io_some_total":%s,"cpu_khz":%s,"thermal_mc":%s,"co_tenants":%s}\n' \
        "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
        "${la:-null}" "${pc_avg:-null}" "${pc_tot:-null}" "${psi_io:-null}" \
        "${khz:-null}" "${temp:-null}" "$ct" >> "$OUT"
    sleep "$INTERVAL"
done
