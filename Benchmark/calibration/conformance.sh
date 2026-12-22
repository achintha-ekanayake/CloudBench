#!/usr/bin/env bash
# conformance.sh -- runtime-agnostic conformance check for one `catalog`
# image, Story 6 (spec-autoscaler-readiness, CAP-8).
#
# It brings up redis + postgres + the image under test (docker-compose.yaml,
# or the equivalent plain `docker run` stack where no compose plugin is
# installed), then asserts every row of the story's I/O-and-edge-case
# matrix, plus the three metric families the scale-out delay recorder
# actually requires -- cloudbench_requests_served_total,
# process_cpu_seconds_total and cloudbench_request_duration_seconds
# (internal/scaleout/sampler.go:312-321) -- and
# cloudbench_requests_offered_total, which the recorder does not require
# but AD-4 does.
#
# Run it against the Go catalog FIRST, as the oracle:
#
#   ./conformance.sh cloudbench/catalog:dev
#   ./conformance.sh cloudbench/catalog-java:dev
#   ./conformance.sh cloudbench/catalog-node:dev
#   ./conformance.sh cloudbench/catalog-python:dev
#
# It is also Story 8.7's pre-flight check: a runtime that fails here
# cannot be measured, because the thing being compared across runtimes is
# exactly this surface. No cluster and no Helm are needed.
#
# Environment:
#   CONFORMANCE_PORT  host port for the catalog under test (default 18080)
#   POSTGRES_PASSWORD password for the throwaway Postgres (default "calibration")
#   READY_TIMEOUT     seconds to wait for /readyz (default 180; a JVM is slow)
#   EXPECT_DIAL_REJECTION  1/0 override for the --warmup-config row, which
#                     is a ported runtime's contract and NOT the Go
#                     catalog's (the Go service owns the real dial)
#   KEEP_STACK        1 leaves the containers running for inspection

set -uo pipefail

# Answered before anything is allocated: this used to sit after mktemp but
# before the EXIT trap was installed, so every --help leaked a temp
# directory. USAGE_LAST_LINE is the last line of the header comment above,
# so --help cannot run off the end of it into the code.
USAGE_LAST_LINE=33
case "${1:-}" in
-h | --help)
        sed -n "2,${USAGE_LAST_LINE}p" "${BASH_SOURCE[0]}"
        exit 0
        ;;
esac

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
IMAGE="${1:-cloudbench/catalog:dev}"
PORT="${CONFORMANCE_PORT:-18080}"
PASSWORD="${POSTGRES_PASSWORD:-calibration}"
READY_TIMEOUT="${READY_TIMEOUT:-180}"
BASE="http://127.0.0.1:${PORT}"
PROJECT="cloudbench-calibration"
WORK="$(mktemp -d)"

PRODUCT_ID="widget-1"
CACHE_KEY="catalog:product:widget-1"
WARM_PRODUCT_JSON='{"id":"widget-1","name":"Widget","price_cents":1999}'
# A value no database row could produce, so "returned verbatim from the
# cache" is proven rather than inferred -- and so is "Postgres was not
# consulted on a hit".
SENTINEL_JSON='{"id":"widget-1","name":"CACHE SENTINEL","price_cents":1}'
DOMAIN_ROUTE='route="GET /catalog/{id}"'
# Byte-exact expectations. $(...) strips trailing newlines and check_has
# only matches substrings, so a port that dropped json.Encoder's trailing
# \n, or emitted `{"error": "..."}` with a space, would pass every other
# row. These two are compared as bytes instead: the 404 body (which must
# carry the newline) and the cache-hit body (which must be the cached
# string and nothing else, with no newline added).
NOT_FOUND_BODY='{"error":"product \"nope\" not found"}'
EXPECTED_BUCKETS="+Inf 0.0001 0.00025 0.0005 0.001 0.0025 0.005 0.01 0.025 0.05 0.1 0.25 0.5 1 10 2.5 5 5e-05"

PASSED=0
FAILED=0
SKIPPED=0

ok() { printf 'ok       %s\n' "$1"; PASSED=$((PASSED + 1)); }
bad() { printf 'FAIL     %s\n           %s\n' "$1" "$2"; FAILED=$((FAILED + 1)); }
skip() { printf 'skip     %s\n           %s\n' "$1" "$2"; SKIPPED=$((SKIPPED + 1)); }
note() { printf '         %s\n' "$1"; }
section() { printf '\n-- %s\n' "$1"; }

check_eq() { # <description> <expected> <actual>
        if [ "$2" = "$3" ]; then ok "$1"; else bad "$1" "expected [$2], got [$3]"; fi
}
check_has() { # <description> <substring> <text>
        case "$3" in
        *"$2"*) ok "$1" ;;
        *) bad "$1" "expected to contain [$2], got [$3]" ;;
        esac
}
check_lacks() { # <description> <substring> <text>
        case "$3" in
        *"$2"*) bad "$1" "expected NOT to contain [$2]" ;;
        *) ok "$1" ;;
        esac
}
# Byte-exact, unlike check_eq on "$(body)": command substitution strips
# trailing newlines and check_has only matches substrings, so only this can
# tell `{"error":...}\n` from `{"error":...}`, or spot a space after the
# colon.
check_body_exact() { # <description> <expected exact body bytes>
        printf '%s' "$2" >"$WORK/expected"
        if cmp -s "$WORK/expected" "$WORK/body"; then
                ok "$1"
        else
                bad "$1" "body differs byte for byte: expected $(wc -c <"$WORK/expected") bytes [$(cat -A "$WORK/expected" | tr -d '\n')], got $(wc -c <"$WORK/body") bytes [$(cat -A "$WORK/body" | tr -d '\n')]"
        fi
}
is_positive() { awk -v v="$1" 'BEGIN { exit (v + 0 > 0) ? 0 : 1 }'; }

# --- the stack --------------------------------------------------------
#
# docker-compose.yaml is the definition of the environment. The plain
# `docker run` path below exists because this project's own dev machine
# has the docker CLI without the compose plugin, and a conformance check
# that cannot run is worth nothing; it is a transcription of the compose
# file, and the two must be changed together.

if docker compose version >/dev/null 2>&1; then
        ENGINE="compose"
        COMPOSE_CMD=(docker compose)
elif command -v docker-compose >/dev/null 2>&1; then
        ENGINE="compose"
        COMPOSE_CMD=(docker-compose)
else
        ENGINE="docker-run"
fi

NET="${PROJECT}-net"
C_REDIS="${PROJECT}-redis"
C_POSTGRES="${PROJECT}-postgres-catalog"
C_CATALOG="${PROJECT}-catalog"

compose() {
        CATALOG_IMAGE="$IMAGE" POSTGRES_PASSWORD="$PASSWORD" CONFORMANCE_PORT="$PORT" \
                "${COMPOSE_CMD[@]}" -f "$HERE/docker-compose.yaml" "$@"
}

stack_up() {
        if [ "$ENGINE" = "compose" ]; then
                compose up -d --wait >/dev/null || return 1
                return 0
        fi
        docker network create "$NET" >/dev/null || return 1
        docker run -d --name "$C_REDIS" --network "$NET" --network-alias redis \
                redis:8.10 redis-server --save '' --appendonly no >/dev/null || return 1
        docker run -d --name "$C_POSTGRES" --network "$NET" --network-alias postgres-catalog \
                -e POSTGRES_USER=cloudbench -e POSTGRES_PASSWORD="$PASSWORD" -e POSTGRES_DB=catalog \
                postgres:18.6 >/dev/null || return 1
        # Both dependencies are waited for before the service starts, so a
        # slow initdb cannot be mistaken for a startup-retry failure in the
        # image under test.
        local waited=0
        until docker exec "$C_POSTGRES" pg_isready -U cloudbench -d catalog >/dev/null 2>&1 &&
                docker exec "$C_REDIS" redis-cli ping >/dev/null 2>&1; do
                waited=$((waited + 1))
                [ "$waited" -gt 60 ] && { echo "dependencies did not become ready" >&2; return 1; }
                sleep 1
        done
        # --read-only plus a tmpfs /tmp is how the "no writable
        # filesystem needed" half of the contract is checked: no port may
        # write anywhere but /tmp, and nothing needs a mounted volume.
        # /tmp is granted because Spring Boot's embedded Tomcat creates
        # its work directory there and cannot be told not to -- see
        # README.md "Writable paths". The Go, Node and Python images pass
        # this with the tmpfs unused. It is granted to all four so every
        # runtime is measured in the same environment.
        docker run -d --name "$C_CATALOG" --network "$NET" --user 65532:65532 --read-only --tmpfs /tmp:rw,size=64m \
                -p "127.0.0.1:${PORT}:8080" -e POSTGRES_PASSWORD="$PASSWORD" "$IMAGE" \
                --addr ":8080" \
                --redis-addr "redis:6379" \
                --postgres-host "postgres-catalog" \
                --postgres-port "5432" \
                --postgres-user "cloudbench" \
                --postgres-db "catalog" >/dev/null || return 1
}

stack_down() {
        if [ "$ENGINE" = "compose" ]; then
                compose down -v --remove-orphans >/dev/null 2>&1
                return
        fi
        docker rm -f "$C_CATALOG" "$C_POSTGRES" "$C_REDIS" >/dev/null 2>&1
        docker network rm "$NET" >/dev/null 2>&1
}

redis_stop() {
        if [ "$ENGINE" = "compose" ]; then compose stop redis >/dev/null 2>&1; else docker stop "$C_REDIS" >/dev/null 2>&1; fi
}
redis_start() {
        if [ "$ENGINE" = "compose" ]; then compose start redis >/dev/null 2>&1; else docker start "$C_REDIS" >/dev/null 2>&1; fi
}
postgres_stop() {
        if [ "$ENGINE" = "compose" ]; then compose stop postgres-catalog >/dev/null 2>&1; else docker stop "$C_POSTGRES" >/dev/null 2>&1; fi
}
postgres_start() {
        if [ "$ENGINE" = "compose" ]; then compose start postgres-catalog >/dev/null 2>&1; else docker start "$C_POSTGRES" >/dev/null 2>&1; fi
}
redis_cli() {
        if [ "$ENGINE" = "compose" ]; then compose exec -T redis redis-cli "$@"; else docker exec "$C_REDIS" redis-cli "$@"; fi
}
catalog_logs() {
        if [ "$ENGINE" = "compose" ]; then compose logs --no-color --tail 40 catalog; else docker logs --tail 40 "$C_CATALOG" 2>&1; fi
}

cleanup() {
        if [ "${KEEP_STACK:-0}" = "1" ]; then
                note "KEEP_STACK=1: leaving the stack up ($BASE)"
        else
                stack_down
        fi
        rm -rf "$WORK"
}

# --- HTTP helpers -----------------------------------------------------

request() { # request <path> -> prints status code; body in $WORK/body, headers in $WORK/headers
        curl -sS -o "$WORK/body" -D "$WORK/headers" -w '%{http_code}' --max-time 15 "${BASE}$1" 2>"$WORK/curl.err" ||
                echo "000"
}
body() { cat "$WORK/body"; }
header() { tr -d '\r' <"$WORK/headers" | grep -i "^$1:" | head -1 | sed 's/^[^:]*: *//'; }

# A wall-clock deadline, not an iteration count: each attempt costs a
# `curl --max-time 15` plus a 1s sleep, so counting loops let a hung image
# stretch the documented 180s bound by ~16x.
wait_ready() {
        local deadline=$(($(date +%s) + READY_TIMEOUT))
        while [ "$(date +%s)" -lt "$deadline" ]; do
                if [ "$(request /readyz)" = "200" ]; then return 0; fi
                sleep 1
        done
        return 1
}

# --- metrics helpers --------------------------------------------------

fetch_metrics() { curl -sS --max-time 15 "${BASE}/metrics" >"$WORK/metrics" 2>/dev/null; }

metric_type() { awk -v m="$1" '$1 == "#" && $2 == "TYPE" && $3 == m { print $4; exit }' "$WORK/metrics"; }

# Summed across label sets, exactly as internal/scaleout.parseScrape sums
# its counters across the `route` label.
metric_sum() {
        awk -v m="$1" '
                index($0, m "{") == 1 || index($0, m " ") == 1 { total += $NF }
                END { printf "%.6f", total + 0 }
        ' "$WORK/metrics"
}

metric_lines() { grep "^$1[{ ]" "$WORK/metrics"; }

bucket_bounds() {
        grep '^cloudbench_request_duration_seconds_bucket{' "$WORK/metrics" |
                sed -n 's/.*le="\([^"]*\)".*/\1/p' |
                awk '{ if ($1 == "+Inf") print "+Inf"; else printf "%g\n", $1 }' |
                sort -u | tr '\n' ' ' | sed 's/ $//'
}

route_labels() {
        grep '^cloudbench_' "$WORK/metrics" |
                sed -n 's/.*route="\([^"]*\)".*/\1/p' | sort -u | tr '\n' ' ' | sed 's/ $//'
}

# --- rows -------------------------------------------------------------

row_cache_miss() {
        section "Cache miss (Redis empty, row present)"
        redis_cli FLUSHALL >/dev/null 2>&1
        local status
        status="$(request "/catalog/${PRODUCT_ID}")"
        check_eq "miss: 200" "200" "$status"
        check_has "miss: Content-Type" "application/json" "$(header Content-Type)"
        check_eq "miss: X-Cache" "miss" "$(header X-Cache)"
        check_eq "miss: body is the seeded product" "$WARM_PRODUCT_JSON" "$(body)"
        check_eq "miss: cache populated afterwards" "$WARM_PRODUCT_JSON" "$(redis_cli GET "$CACHE_KEY")"
        status="$(request "/catalog/${PRODUCT_ID}")"
        check_eq "miss then hit: X-Cache" "hit" "$(header X-Cache)"
}

row_cache_hit() {
        section "Cache hit (key set, returned verbatim)"
        redis_cli SET "$CACHE_KEY" "$SENTINEL_JSON" >/dev/null 2>&1
        local status
        status="$(request "/catalog/${PRODUCT_ID}")"
        check_eq "hit: 200" "200" "$status"
        check_has "hit: Content-Type" "application/json" "$(header Content-Type)"
        check_eq "hit: X-Cache" "hit" "$(header X-Cache)"
        # Byte-identical to what was cached: not re-encoded, and Postgres
        # was never consulted (no row could produce this value).
        check_body_exact "hit: cached string returned verbatim, byte for byte" "$SENTINEL_JSON"
        redis_cli FLUSHALL >/dev/null 2>&1
}

row_populate_failure() {
        section "Cache populate fails (the request still succeeds)"
        # maxmemory=1 byte with the default noeviction policy makes every
        # write fail with OOM while reads keep working -- so the cache
        # MISSES, Postgres answers, and the populate that follows fails.
        # The read-through contract says that must not fail the request
        # (internal/domain/catalog: `_ = cache.Set(...)`), and no amount
        # of stopping Redis can test it, because then the read fails
        # first and the 500 path takes over.
        redis_cli FLUSHALL >/dev/null 2>&1
        redis_cli CONFIG SET maxmemory 1 >/dev/null 2>&1
        local status
        status="$(request "/catalog/${PRODUCT_ID}")"
        check_eq "populate fails: still 200" "200" "$status"
        check_eq "populate fails: still X-Cache miss" "miss" "$(header X-Cache)"
        check_eq "populate fails: body is the seeded product" "$WARM_PRODUCT_JSON" "$(body)"
        check_eq "populate fails: nothing was cached" "" "$(redis_cli GET "$CACHE_KEY")"
        redis_cli CONFIG SET maxmemory 0 >/dev/null 2>&1
        redis_cli FLUSHALL >/dev/null 2>&1
}

row_unknown_id() {
        section "Unknown id"
        local status
        status="$(request "/catalog/nope")"
        check_eq "unknown id: 404" "404" "$status"
        check_body_exact "unknown id: error body, byte for byte" "$NOT_FOUND_BODY
"
}

row_probes() {
        section "Probe routes (and that they count as nothing)"
        local status
        status="$(request /healthz)"
        check_eq "healthz: 200" "200" "$status"
        check_has "healthz: body" '{"status":"ok"}' "$(body)"
        check_has "healthz: Content-Type" "application/json" "$(header Content-Type)"

        status="$(request /readyz)"
        check_eq "readyz: 200" "200" "$status"
        check_has "readyz: body" "ready" "$(body)"

        fetch_metrics
        local offered_before served_before observed_before
        offered_before="$(metric_sum cloudbench_requests_offered_total)"
        served_before="$(metric_sum cloudbench_requests_served_total)"
        observed_before="$(metric_sum cloudbench_request_duration_seconds_count)"
        local i
        for i in 1 2 3; do
                request /healthz >/dev/null
                request /readyz >/dev/null
                request /metrics >/dev/null
        done
        fetch_metrics
        check_eq "probes increment no offered counter" "$offered_before" "$(metric_sum cloudbench_requests_offered_total)"
        check_eq "probes increment no served counter" "$served_before" "$(metric_sum cloudbench_requests_served_total)"
        check_eq "probes observe no duration" "$observed_before" "$(metric_sum cloudbench_request_duration_seconds_count)"
        check_eq "no probe path appears as a route label" "GET /catalog/{id}" "$(route_labels)"
}

row_scrape() {
        section "Scrape (the three families parseScrape requires, plus offered)"
        fetch_metrics

        check_eq "offered is a counter" "counter" "$(metric_type cloudbench_requests_offered_total)"
        check_eq "served is a counter" "counter" "$(metric_type cloudbench_requests_served_total)"
        # parseScrape reads this one as a real Histogram, so a Summary or a
        # bare gauge set would be rejected.
        check_eq "duration is a histogram" "histogram" "$(metric_type cloudbench_request_duration_seconds)"
        # parseScrape tolerates counter/gauge/untyped for the CPU series.
        case "$(metric_type process_cpu_seconds_total)" in
        counter | gauge | untyped) ok "process CPU type is counter/gauge/untyped" ;;
        *) bad "process CPU type is counter/gauge/untyped" "got [$(metric_type process_cpu_seconds_total)]" ;;
        esac

        if is_positive "$(metric_sum cloudbench_requests_served_total)"; then
                ok "ServedTotal is non-zero"
        else
                bad "ServedTotal is non-zero" "got [$(metric_sum cloudbench_requests_served_total)]"
        fi
        if is_positive "$(metric_sum cloudbench_requests_offered_total)"; then
                ok "offered is non-zero"
        else
                bad "offered is non-zero" "got [$(metric_sum cloudbench_requests_offered_total)]"
        fi
        if is_positive "$(metric_sum process_cpu_seconds_total)"; then
                ok "CPUSeconds is non-zero"
        else
                bad "CPUSeconds is non-zero" "got [$(metric_sum process_cpu_seconds_total)]"
        fi

        check_eq "histogram buckets match internal/metricsmw (17 + Inf)" "$EXPECTED_BUCKETS" "$(bucket_bounds)"

        local family
        for family in cloudbench_requests_offered_total cloudbench_requests_served_total; do
                check_has "$family carries service=\"catalog\"" 'service="catalog"' "$(metric_lines "$family")"
                check_has "$family carries the domain route" "$DOMAIN_ROUTE" "$(metric_lines "$family")"
        done
        check_has "duration buckets carry service=\"catalog\"" 'service="catalog"' "$(grep '^cloudbench_request_duration_seconds_bucket' "$WORK/metrics")"
        check_has "duration buckets carry the domain route" "$DOMAIN_ROUTE" "$(grep '^cloudbench_request_duration_seconds_bucket' "$WORK/metrics")"
}

row_postgres_unreachable() {
        section "Postgres unreachable"
        # The cache has to be empty first, or the read-through is answered
        # from Redis and never reaches Postgres -- the row would pass
        # without having tested anything.
        redis_cli FLUSHALL >/dev/null 2>&1
        postgres_stop
        local status
        status="$(request "/catalog/${PRODUCT_ID}")"
        check_eq "postgres down: 500" "500" "$status"
        check_has "postgres down: store-read error body" '{"error":"store read failed:' "$(body)"
        # The mirror of the Redis row's own order check: a cache miss must
        # reach Postgres, so this failure may NOT be reported as a cache
        # read failure.
        check_lacks "postgres down: the failure is not blamed on the cache" "cache read failed" "$(body)"

        status="$(request /readyz)"
        check_eq "postgres down: readyz 503" "503" "$status"
        check_has "postgres down: readyz names the dependency" "postgres not reachable" "$(body)"

        postgres_start
        if wait_ready; then
                ok "readyz recovers once Postgres is back"
        else
                bad "readyz recovers once Postgres is back" "still not ready after ${READY_TIMEOUT}s"
        fi
}

row_redis_unreachable() {
        section "Redis unreachable"
        redis_stop
        local status
        status="$(request "/catalog/${PRODUCT_ID}")"
        check_eq "redis down: 500" "500" "$status"
        # The message proves the read-through order too: a port that
        # consulted Postgres first would fail with "store read failed" or
        # answer 200 from the database.
        check_has "redis down: cache-read error body" '{"error":"cache read failed:' "$(body)"
        check_lacks "redis down: Postgres was not consulted" "store read failed" "$(body)"

        status="$(request /readyz)"
        check_eq "redis down: readyz 503" "503" "$status"
        check_has "redis down: readyz names the dependency" "redis not reachable" "$(body)"

        redis_start
        if wait_ready; then
                ok "readyz recovers once Redis is back"
        else
                bad "readyz recovers once Redis is back" "still not ready after ${READY_TIMEOUT}s"
        fi
}

row_dial_rejected() {
        section "Dial config passed (--warmup-config)"
        local expect="${EXPECT_DIAL_REJECTION:-}"
        local runtime=""
        case "$IMAGE" in
        *catalog-java*) runtime="java" ;;
        *catalog-node*) runtime="node" ;;
        *catalog-python*) runtime="python" ;;
        esac
        if [ -z "$expect" ]; then
                [ -n "$runtime" ] && expect=1 || expect=0
        fi
        if [ "$expect" != "1" ]; then
                skip "--warmup-config is rejected" "not a ported runtime: the Go catalog owns the real dial (AD-25)"
                return
        fi

        local output exit_code
        output="$(docker run --rm -e POSTGRES_PASSWORD="$PASSWORD" "$IMAGE" \
                --warmup-config /etc/cloudbench/warmup/warmup.yaml 2>&1)"
        exit_code=$?
        if [ "$exit_code" -ne 0 ]; then
                ok "--warmup-config exits non-zero (exit $exit_code)"
        else
                bad "--warmup-config exits non-zero" "exited 0; a silently ignored dial config is the one failure this epic cannot afford"
        fi
        check_has "--warmup-config error names the flag" "--warmup-config" "$output"
        check_has "--warmup-config error names the runtime" "$runtime" "$output"
}

row_image_identity() {
        section "Image identity"
        local user
        user="$(docker image inspect -f '{{.Config.User}}' "$IMAGE" 2>/dev/null)"
        case "$IMAGE" in
        *catalog-java* | *catalog-node* | *catalog-python*)
                check_eq "image USER is 65532:65532" "65532:65532" "$user"
                ;;
        *)
                note "image USER is [$user] (the Go image's distroless nonroot, which is 65532)"
                ;;
        esac
}

# --- main -------------------------------------------------------------

printf '== catalog conformance\n'
printf '   image:  %s\n' "$IMAGE"
printf '   engine: %s\n' "$ENGINE"
printf '   base:   %s\n' "$BASE"
if [ "$ENGINE" = "docker-run" ]; then
        note "no compose plugin found; using the docker-run transcription of docker-compose.yaml"
fi

trap cleanup EXIT
stack_down
if ! stack_up; then
        echo "FATAL: could not bring the stack up" >&2
        catalog_logs >&2
        exit 1
fi

row_image_identity

if ! wait_ready; then
        bad "readyz within ${READY_TIMEOUT}s" "the image under test never became ready"
        catalog_logs >&2
        printf '\n%d passed, %d failed, %d skipped\n' "$PASSED" "$FAILED" "$SKIPPED"
        exit 1
fi
ok "readyz within ${READY_TIMEOUT}s"

row_cache_miss
row_cache_hit
row_unknown_id
row_populate_failure
row_probes
row_scrape
# Destructive, so these run after everything that needs live dependencies.
# Each stops one dependency, asserts, then restarts it and waits for
# readiness again, so the row after it starts from a working stack.
row_postgres_unreachable
row_redis_unreachable
row_dial_rejected

printf '\n%d passed, %d failed, %d skipped\n' "$PASSED" "$FAILED" "$SKIPPED"
[ "$FAILED" -eq 0 ] || exit 1
