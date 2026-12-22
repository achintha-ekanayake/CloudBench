#!/usr/bin/env python3
"""catalog-python: the Python calibration port of the Go `catalog` domain
service (Story 6, spec-autoscaler-readiness, CAP-8), and the no-JIT
control for Story 8.7's runtime comparison.

It is NOT part of the shipped benchmark. Everything observable here is a
deliberate copy of cmd/catalog + internal/domain/catalog +
internal/metricsmw: same flags, same routes, same JSON bodies, same
X-Cache semantics, and the same three AD-4 metric families with the same
names, labels, types and histogram buckets. See ../README.md for the
contract and for what must never drift.

There is deliberately no warm-up dial: the flag that configures one is
rejected at startup (parse_args), because a silently ignored dial config
would make 8.7 measure a curve that was never applied.

One process, one event loop, one worker: no gunicorn/uvicorn worker
fan-out, so /metrics and process_cpu_seconds_total describe the whole
pod, which is what served-rate-per-CPU is computed from.
"""

from __future__ import annotations

import asyncio
import json
import os
import sys
import time
from typing import Any, Awaitable, Callable

import psycopg
import redis.asyncio as redis_asyncio
import uvicorn
from prometheus_client import (
    CONTENT_TYPE_LATEST,
    REGISTRY,
    Counter,
    Histogram,
    disable_created_metrics,
    generate_latest,
)
from psycopg.conninfo import make_conninfo
from psycopg_pool import AsyncConnectionPool

# --- the shared contract (README.md "Observable surface") -------------

SERVICE = "catalog"
RUNTIME = "python"
PROG = "catalog-python"
# The AD-4 `route` label value for the one domain route. It is the Go
# ServeMux pattern string verbatim, because metricsmw resolves the label
# from that pattern and Prometheus/the recorder select on the value.
DOMAIN_ROUTE = "GET /catalog/{id}"
DEFAULT_PRODUCT_ID = "widget-1"
SEED_PRODUCT_NAME = "Widget"
SEED_PRODUCT_PRICE_CENTS = 1999
# internal/startup: one independent 30s budget per startup step, 1s
# between attempts.
STEP_TIMEOUT = 30.0
RETRY_INTERVAL = 1.0
# cmd/catalog's readinessCheckTimeout.
READINESS_TIMEOUT = 2.0
SHUTDOWN_TIMEOUT = 10.0
# go-redis' own default read/write timeout, applied to the cache client so
# a stalled (not merely unreachable) Redis fails a request here too.
REDIS_SOCKET_TIMEOUT = 3.0
# internal/metricsmw's bucket boundaries, pinned so quantiles are
# comparable across the four runtimes. The sub-millisecond half was
# added by Story 10.1 (spec-calibration-records, 2026-12-22): the
# previous eleven were client_golang's defaults, whose 5ms floor sat
# ABOVE this service's whole latency distribution, so every runtime's
# p95 interpolated to ~4.75ms whatever it did. Measured at the ratified
# 200 req/s, catalog's mean is 0.1294ms. CHANGE ALL FOUR RUNTIMES AND
# conformance.sh's EXPECTED_BUCKETS TOGETHER -- test_calibration.py's
# HistogramBucketsAgreeAcrossEveryRuntime fails otherwise, which is how
# the drift this comment used to permit was found.
BUCKETS = (
    0.00005, 0.0001, 0.00025, 0.0005, 0.001, 0.0025,
    0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1.0, 2.5, 5.0, 10.0,
)
# Postgres' duplicate_table / unique_violation, tolerated as a no-op
# exactly as cmd/catalog's ignoreAlreadyExists does, so two replicas
# racing the same startup SQL both succeed.
ALREADY_EXISTS = ("42P07", "23505")


def error_text(exc: BaseException | None) -> str:
    """Some client exceptions (an asyncio timeout, a bare ConnectionError)
    stringify to nothing, which would leave a 503 naming the dependency
    but not the reason. The class name is a poor message but never an
    empty one."""
    if exc is None:
        return "unknown error"
    return str(exc) or type(exc).__name__


def cache_key(product_id: str) -> str:
    return f"catalog:product:{product_id}"


# --- metrics (AD-4) ---------------------------------------------------

# client_golang emits no _created series in the text format, and the
# chart's Prometheus allowlist keeps every cloudbench_* series -- leaving
# these on would ingest three series the benchmark never reads and make
# this port's exposition differ from the Go original's for no reason.
disable_created_metrics()

REQUESTS_OFFERED = Counter(
    "cloudbench_requests_offered_total",
    "Total number of requests offered to a domain service, labeled by service and route.",
    ["service", "route"],
)
REQUESTS_SERVED = Counter(
    "cloudbench_requests_served_total",
    "Total number of requests a domain service served successfully (2xx/3xx only), labeled by service and route.",
    ["service", "route"],
)
REQUEST_DURATION = Histogram(
    "cloudbench_request_duration_seconds",
    "Observed request duration in seconds for a domain service, labeled by service and route.",
    ["service", "route"],
    buckets=BUCKETS,
)

# prometheus_client registers its ProcessCollector in the default
# REGISTRY, which is where process_cpu_seconds_total comes from. The G3
# recorder refuses a scrape without it (internal/scaleout.parseScrape),
# so its absence is checked once at startup rather than discovered as a
# pod that never leaves ready-warming.
PROCESS_CPU_METRIC = "process_cpu_seconds_total"


def assert_process_cpu_exported() -> None:
    # StartupError, not a bare RuntimeError: main() turns only StartupError
    # into the documented single stderr line, so anything else would print
    # a traceback for the one failure mode this port added.
    if REGISTRY.get_sample_value(PROCESS_CPU_METRIC) is None:
        raise StartupError(
            f"{PROCESS_CPU_METRIC} is not exported by prometheus_client's ProcessCollector on this "
            "platform; the scale-out delay recorder cannot judge this pod without it"
        )


# --- flags ------------------------------------------------------------

# The chart renders every flag in the space-separated `--flag value`
# form, so that is the only form parsed here.
FLAG_DEFAULTS = {
    "--addr": ":8080",
    "--redis-addr": "redis:6379",
    "--postgres-host": "postgres-catalog",
    "--postgres-port": "5432",
    "--postgres-user": "cloudbench",
    "--postgres-db": "catalog",
}


class StartupError(Exception):
    """A fatal startup condition reported on stderr, not a traceback."""


def parse_args(argv: list[str]) -> dict[str, str]:
    flags = dict(FLAG_DEFAULTS)
    index = 0
    while index < len(argv):
        arg = argv[index]
        # Matches `--warmup-config value` and `--warmup-config=value`
        # alike: the whole point is that no spelling of it can be ignored.
        if arg == "--warmup-config" or arg.startswith("--warmup-config="):
            raise StartupError(
                f"--warmup-config is not supported by the {RUNTIME} calibration port of catalog: "
                "the warm-up dial exists only in the Go cmd/catalog, and these ports are measured "
                "on their own real startup behaviour (spec-autoscaler-readiness Story 6 / sprint "
                "8.6). Deploy this image with "
                "catalog.warmup.enabled=false."
            )
        if arg not in flags:
            raise StartupError(f'unknown argument "{arg}" (flags take the form "--flag value")')
        if index + 1 >= len(argv):
            raise StartupError(f"flag {arg} needs a value")
        flags[arg] = argv[index + 1]
        index += 2
    return flags


def split_addr(addr: str, flag: str) -> tuple[str, int]:
    """Splits Go's `host:port` / `:port` address form. The flag name is a
    parameter because this parses both --addr and --redis-addr, and an
    error that named the wrong one would send an operator to the wrong
    line of the chart."""
    host, separator, port = addr.rpartition(":")
    if not separator or not port.isdigit() or int(port) <= 0:
        raise StartupError(f'{flag} "{addr}" must be in host:port form')
    return host, int(port)


# --- startup ----------------------------------------------------------


async def retry(what: str, attempt: Callable[[], Awaitable[None]]) -> None:
    """Mirrors internal/startup.Retry: a fresh 30s budget per step, a 1s
    pause between attempts, and an error naming the step."""
    deadline = time.monotonic() + STEP_TIMEOUT
    last_error: Exception | None = None
    while True:
        try:
            await attempt()
            return
        except Exception as exc:  # noqa: BLE001 -- any failure is retried, as in Go
            last_error = exc
        if time.monotonic() >= deadline:
            raise StartupError(f"{what}: not ready within {int(STEP_TIMEOUT)}s: {error_text(last_error)}")
        await asyncio.sleep(RETRY_INTERVAL)


def tolerate_already_exists(exc: psycopg.Error) -> None:
    if exc.sqlstate in ALREADY_EXISTS:
        return
    raise exc


async def ensure_schema(pool: AsyncConnectionPool) -> None:
    try:
        async with pool.connection() as conn:
            await conn.execute(
                """CREATE TABLE IF NOT EXISTS products (
                        id TEXT PRIMARY KEY,
                        name TEXT NOT NULL,
                        price_cents BIGINT NOT NULL
                )"""
            )
    except psycopg.Error as exc:
        tolerate_already_exists(exc)


async def seed_product(pool: AsyncConnectionPool) -> None:
    try:
        async with pool.connection() as conn:
            await conn.execute(
                "INSERT INTO products (id, name, price_cents) VALUES (%s, %s, %s) "
                "ON CONFLICT (id) DO NOTHING",
                (DEFAULT_PRODUCT_ID, SEED_PRODUCT_NAME, SEED_PRODUCT_PRICE_CENTS),
            )
    except psycopg.Error as exc:
        tolerate_already_exists(exc)


# --- responses --------------------------------------------------------

Send = Callable[[dict[str, Any]], Awaitable[None]]

JSON_HEADERS = [(b"content-type", b"application/json")]
TEXT_HEADERS = [(b"content-type", b"text/plain; charset=utf-8")]


async def respond(send: Send, status: int, body: bytes, headers: list[tuple[bytes, bytes]]) -> int:
    await send({"type": "http.response.start", "status": status, "headers": headers})
    await send({"type": "http.response.body", "body": body})
    return status


def encode_json(payload: dict[str, Any]) -> bytes:
    """Compact, in Go's key order -- json.Marshal emits no spaces."""
    return json.dumps(payload, separators=(",", ":")).encode()


async def respond_error(send: Send, status: int, message: str) -> int:
    # json.NewEncoder writes a trailing newline; the Go service's error
    # bodies carry one, so these do too.
    return await respond(send, status, encode_json({"error": message}) + b"\n", list(JSON_HEADERS))


# --- request handling -------------------------------------------------

# The probe/scrape surface is a sibling of the domain route and is never
# instrumented (metricsmw's excludedRoutes): counting it would make
# /metrics measure its own scrapes, and would put probe traffic in the
# served/offered rates the benchmark scores.
PROBE_PATHS = ("/healthz", "/readyz", "/metrics")


class Catalog:
    """The ASGI application: one instance, holding the two dependency
    clients for the life of the process."""

    def __init__(self, pool: AsyncConnectionPool, cache: redis_asyncio.Redis) -> None:
        self._pool = pool
        self._cache = cache

    async def __call__(self, scope: dict[str, Any], receive: Any, send: Send) -> None:
        if scope["type"] != "http":
            return
        path: str = scope["path"]
        method: str = scope["method"]

        if path in PROBE_PATHS:
            await self._serve_probe(method, path, send)
            return

        product_id = self._match_domain_route(method, path)
        # An unmatched request is labeled "unmatched", never the raw path:
        # that is metricsmw's own rule and it keeps label cardinality
        # bounded.
        route = DOMAIN_ROUTE if product_id is not None else "unmatched"

        REQUESTS_OFFERED.labels(SERVICE, route).inc()
        started = time.perf_counter()
        status = 500
        try:
            if product_id is not None:
                status = await self._get_product(product_id, send)
            else:
                status = await respond(send, 404, b"404 page not found\n", list(TEXT_HEADERS))
        except Exception as exc:  # noqa: BLE001 -- a handler failure is a 500, not a dropped sample
            # Deliberately NOT "store read failed": that message means
            # Postgres failed, and conformance.sh reads its absence as
            # proof the cache failure path never consulted Postgres, so
            # borrowing it here would make an unrelated bug look like a
            # read-through order violation.
            print(f"{PROG}: {method} {path}: {error_text(exc)}", file=sys.stderr, flush=True)
            status = await respond_error(send, 500, f"request failed: {error_text(exc)}")
        finally:
            # Duration is observed for every request, served only for
            # 2xx/3xx.
            REQUEST_DURATION.labels(SERVICE, route).observe(time.perf_counter() - started)
            if 200 <= status < 400:
                REQUESTS_SERVED.labels(SERVICE, route).inc()

    @staticmethod
    def _match_domain_route(method: str, path: str) -> str | None:
        """Returns the product id for a request the one domain route
        matches, mirroring Go's `GET /catalog/{id}` pattern: GET only, and
        the wildcard is exactly one non-empty path segment."""
        if method != "GET" or not path.startswith("/catalog/"):
            return None
        product_id = path[len("/catalog/") :]
        if not product_id or "/" in product_id:
            return None
        return product_id

    async def _get_product(self, product_id: str, send: Send) -> int:
        """internal/domain/catalog.handleGet: Redis first, Postgres only
        on a miss (AD-7), the cache populated before responding, and a
        populate failure deliberately not failing the request."""
        key = cache_key(product_id)

        try:
            cached = await self._cache.get(key)
        except Exception as exc:  # noqa: BLE001
            # Postgres is not consulted: the read-through order is part of
            # the contract, not an optimisation.
            return await respond_error(send, 500, f"cache read failed: {error_text(exc)}")
        if cached is not None:
            # The cached string is returned verbatim, not re-encoded.
            return await respond(
                send, 200, cached.encode(), list(JSON_HEADERS) + [(b"x-cache", b"hit")]
            )

        try:
            async with self._pool.connection() as conn:
                cursor = await conn.execute(
                    "SELECT id, name, price_cents FROM products WHERE id = %s", (product_id,)
                )
                row = await cursor.fetchone()
        except Exception as exc:  # noqa: BLE001
            return await respond_error(send, 500, f"store read failed: {error_text(exc)}")
        if row is None:
            return await respond_error(send, 404, f'product "{product_id}" not found')

        encoded = encode_json({"id": row[0], "name": row[1], "price_cents": int(row[2])})

        try:
            # No expiry, as in the Go service's Set.
            await self._cache.set(key, encoded)
        except Exception as exc:  # noqa: BLE001
            print(f"{PROG}: populate cache for {key}: {error_text(exc)}", file=sys.stderr, flush=True)

        return await respond(send, 200, encoded, list(JSON_HEADERS) + [(b"x-cache", b"miss")])

    async def _serve_probe(self, method: str, path: str, send: Send) -> None:
        if method != "GET":
            await respond(
                send, 405, b"method not allowed\n", list(TEXT_HEADERS) + [(b"allow", b"GET")]
            )
            return
        if path == "/healthz":
            # Liveness only: "the process is up", no dependency checks and
            # no derived health judgement (AD-16).
            await respond(send, 200, encode_json({"status": "ok"}) + b"\n", list(JSON_HEADERS))
            return
        if path == "/readyz":
            await self._serve_readyz(send)
            return
        await respond(
            send,
            200,
            generate_latest(REGISTRY),
            [(b"content-type", CONTENT_TYPE_LATEST.encode())],
        )

    async def _serve_readyz(self, send: Send) -> None:
        """Pings both dependencies, Postgres first, and reports 503 naming
        the one that failed -- so Kubernetes pulls this pod out of the
        Service's endpoints without restarting a process that is not
        broken."""
        try:
            await asyncio.wait_for(self._ping_postgres(), READINESS_TIMEOUT)
        except Exception as exc:  # noqa: BLE001
            await respond(
                send, 503, f"postgres not reachable: {error_text(exc)}\n".encode(), list(TEXT_HEADERS)
            )
            return
        try:
            await asyncio.wait_for(self._cache.ping(), READINESS_TIMEOUT)
        except Exception as exc:  # noqa: BLE001
            await respond(send, 503, f"redis not reachable: {error_text(exc)}\n".encode(), list(TEXT_HEADERS))
            return
        await respond(send, 200, b"ready", list(TEXT_HEADERS))

    async def _ping_postgres(self) -> None:
        async with self._pool.connection() as conn:
            await conn.execute("SELECT 1")


# --- main -------------------------------------------------------------


async def serve(argv: list[str]) -> None:
    flags = parse_args(argv)
    host, port = split_addr(flags["--addr"], "--addr")
    assert_process_cpu_exported()

    # The password comes from the environment only (a Kubernetes Secret),
    # never a flag, so it never appears in this process's argv.
    password = os.environ.get("POSTGRES_PASSWORD", "")
    if not password:
        raise StartupError("POSTGRES_PASSWORD environment variable is required")

    conninfo = make_conninfo(
        host=flags["--postgres-host"],
        port=flags["--postgres-port"],
        user=flags["--postgres-user"],
        dbname=flags["--postgres-db"],
        password=password,
        sslmode="disable",
    )
    # timeout is the pool-acquisition bound, set to the readiness budget
    # for the same reason the Java port sets Hikari's connectionTimeout
    # there: psycopg_pool's own default is 30s, which would turn an
    # unreachable Postgres into a 30s hang where the Go original fails
    # the request promptly.
    pool = AsyncConnectionPool(
        conninfo, min_size=1, max_size=10, open=False, timeout=READINESS_TIMEOUT
    )
    await pool.open()
    try:
        # Each step gets its own independent budget, so a slow schema
        # prepare cannot starve the seed of its own chance to succeed.
        await retry(f"{SERVICE}: prepare postgres schema", lambda: ensure_schema(pool))
        await retry(f"{SERVICE}: seed product", lambda: seed_product(pool))

        redis_host, redis_port = split_addr(flags["--redis-addr"], "--redis-addr")
        # go-redis connects lazily and reports a failure per command, not
        # at startup: an unreachable Redis fails /readyz and 500s the
        # domain route, and does not stop this process from starting.
        cache = redis_asyncio.Redis(
            host=redis_host or "localhost",
            port=redis_port,
            decode_responses=True,
            socket_connect_timeout=READINESS_TIMEOUT,
            # go-redis carries a 3s read/write timeout; without the
            # equivalent here a connected-but-stalled Redis would hang a
            # request that the Go original fails.
            socket_timeout=REDIS_SOCKET_TIMEOUT,
        )
        try:
            config = uvicorn.Config(
                Catalog(pool, cache),
                host=host or "0.0.0.0",  # noqa: S104 -- Go's ":8080" is every interface
                port=port,
                # workers is a no-op when driving Server.serve() directly,
                # as this does -- what actually enforces one process is
                # that nothing here forks: no gunicorn, no --workers
                # multiprocessing supervisor, one asyncio loop in one
                # container process. It is passed only so the intent is
                # visible beside the server config rather than only in
                # this module's docstring.
                workers=1,
                lifespan="off",
                # The Go service logs nothing per request; an access log
                # here would be CPU this port spends and the original
                # does not, which is exactly what 8.7 measures.
                access_log=False,
                timeout_graceful_shutdown=int(SHUTDOWN_TIMEOUT),
            )
            print(f"{PROG}: listening on {host}:{port}", flush=True)
            await uvicorn.Server(config).serve()
        finally:
            await cache.aclose()
    finally:
        await pool.close()


def main() -> int:
    try:
        asyncio.run(serve(sys.argv[1:]))
    except StartupError as exc:
        print(f"{PROG}: {error_text(exc)}", file=sys.stderr, flush=True)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
