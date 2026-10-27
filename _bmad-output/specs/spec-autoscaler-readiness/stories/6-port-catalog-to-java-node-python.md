---
title: 'Port catalog to Java Spring Boot, Node and Python'
type: 'feature'
created: '2026-10-27'
status: 'done'
route: 'dispatch'
baseline_commit: '51909bdbfe524b8f756fa90eb0668fb3beb7325f'
review_loop_iteration: 1
context:
  - '{project-root}/_bmad-output/specs/spec-autoscaler-readiness/SPEC.md'
  - '{project-root}/_bmad-output/implementation-artifacts/epic-8-context.md'
  - '{project-root}/_bmad-output/planning-artifacts/architecture/architecture-CloudBench-2026-09-15/ARCHITECTURE-SPINE.md'
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** CAP-8 forbids shipping a warm-up preset before a real runtime has been measured, and the only `catalog` that exists is Go. Story 8.7 has no calibration subjects, and Story 8.5's "works against a single pod of any runtime" promise — whose `parseScrape` comment names this story's runtimes as the case it must not reject — is unproven.

**Approach:** Three ports of `catalog` (Java Spring Boot, Node, Python as the no-JIT control) in a calibration tree outside the production path, each doing the same JSON-plus-Redis-plus-Postgres work behind the same endpoints, payloads and metric names as the Go original, built to `cloudbench/catalog-<runtime>:dev` and deployed by overriding `catalog.image.repository` on the existing chart. No port carries a warm-up dial: their own real startup behaviour is what 8.7 measures.

**Decided at planning (2026-10-27), not open:**
- Lives in `Benchmark/calibration/catalog-{java,node,python}/`, with image targets in `Benchmark/Makefile` and a `/calibration/` line in `Benchmark/.dockerignore` so the Go image build context stays clean.
- Deployed by Helm image override on the shipped `catalog` Deployment. No new template, no new value, no change to `values.yaml` defaults — the ports stay out of the default install by construction.
- Verified by a `docker compose` file plus one runtime-agnostic `conformance.sh`, run against the Go catalog first as the oracle. No cluster or Helm needed; it is also 8.7's pre-flight check.
- Each port **rejects** `--warmup-config` with a named startup error rather than ignoring it: a silently-ignored dial config is the failure this epic can least afford.
- One process per pod — no gunicorn/uvicorn worker fan-out, no Node `cluster`, one JVM — so `/metrics` and `process_cpu_seconds_total` describe the whole pod, which is what served-rate-per-CPU is computed from.
- Histogram buckets pinned to client_golang's 11 defaults (`.005 .01 .025 .05 .1 .25 .5 1 2.5 5 10`), so quantiles are comparable across runtimes.
- Flags are parsed in the chart's space-separated `--flag value` form (Spring Boot's own `--flag=value` relaxed binding does not see it).

## Boundaries & Constraints

**Always:** Identical observable surface to the Go catalog — `GET /catalog/{id}`, `/healthz`, `/readyz`, `/metrics`, the same JSON bodies and `X-Cache` headers, the same flags and `POSTGRES_PASSWORD`-only secret. The three AD-4 families keep their names, label names (`service`, `route`), types (two Counters, one Histogram in seconds) and values (`service="catalog"`, `route="GET /catalog/{id}"`); probe routes stay out of them; every port also exposes `process_cpu_seconds_total`. Schema-create and seed are idempotent behind a retry chain mirroring `internal/startup` (one 30s budget per step, 1s between attempts). Containers run as UID/GID 65532, no privilege escalation, no writable filesystem needed. Images are `cloudbench/catalog-<runtime>:dev`, kind/k3d-loaded, no registry (AD-21 extended to three non-Go images).

**Never:** No change to `cmd/catalog`, `internal/domain/catalog`, `internal/metricsmw`, `internal/scaleout`, or any chart template or default value. No warm-up dial, no stage logging, no second stage vocabulary. No Go module dependency, and `make verify` stays green without knowing the calibration tree exists. No measurement, preset, tolerance or repeat count — all Story 8.7's. No registry, no CI, no new control-plane or Lifecycle path.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|---|---|---|---|
| Cache hit | `GET /catalog/widget-1`, key `catalog:product:widget-1` set | 200, `application/json`, `X-Cache: hit`, cached string returned verbatim | N/A |
| Cache miss | same, Redis empty, row present | 200, `X-Cache: miss`, `{"id","name","price_cents"}`; cache populated after | A failed populate still returns 200 |
| Unknown id | `GET /catalog/nope` | 404, `{"error":"product \"nope\" not found"}` | N/A |
| Redis unreachable | `GET /catalog/widget-1` | 500, `{"error":"cache read failed: ..."}` | Postgres not consulted |
| Probe routes | `GET /healthz`; `GET /readyz` | `{"status":"ok"}`; 200 `ready` when both deps ping, else 503 naming the dep | Neither increments any `cloudbench_*` counter |
| Dial config passed | `--warmup-config /etc/.../warmup.yaml` | exits non-zero naming the flag and the runtime | Never starts serving |
| Scrape | `GET /metrics` | Prometheus text with all three `cloudbench_*` families plus `process_cpu_seconds_total` | `internal/scaleout.parseScrape` accepts it |

</frozen-after-approval>

## Code Map

- `Benchmark/cmd/catalog/main.go` -- the reference: flag set (`--addr`, `--redis-addr`, `--postgres-host/-port/-user/-db`, `--warmup-config`), `buildPostgresDSN` (`:170`, password from env only), `withProbes` (`:200`) registering `/healthz` `/readyz` `/metrics` as siblings **outside** the metrics middleware, `ensureSchema`/`seed` SQL with the `42P07`/`23505` tolerance (`:300-350`), 2s readiness ping budget, seed row `widget-1`/`Widget`/`1999` (`:47`). Read it; do not change it.
- `Benchmark/internal/domain/catalog/catalog.go` -- behaviour to reproduce exactly: `DefaultProductID`, `CacheKey` = `catalog:product:<id>`, read-through order, `X-Cache` hit/miss, 400/404/500 `{"error": ...}` bodies, `Set` with no expiry, populate failure ignored (`:100-150`).
- `Benchmark/internal/metricsmw/metricsmw.go` -- the metric contract (`:30-60`): offered incremented at request start, served only on 200-399, duration always observed, `route` is the matched pattern string, probe paths excluded.
- `Benchmark/internal/scaleout/sampler.go` -- the consumer each port must satisfy: required families (`:45`), counters summed across `route`, histogram read as a real Histogram (`:342`), CPU tolerated as counter/gauge/untyped (`:340`), scrape through the pod-proxy on the container port named `http` (`:24`, `:226`). The comment at `:306` names this story.
- `Benchmark/deploy/helm/cloudbench-benchmark/templates/catalog-deployment.yaml` -- what a ported image must satisfy unchanged: the exact arg list, pod `securityContext` 65532 + `runAsNonRoot`, port named `http`, readiness `/readyz` (12s budget), liveness `/healthz` (65s + 2x10s = 85s runway, which a JVM's startup must fit inside), label `app.kubernetes.io/name: catalog` that Prometheus discovery and the recorder both select on.
- `Benchmark/deploy/helm/cloudbench-benchmark/values.yaml` -- `catalog.image.*`, `catalog.resources` (250m CPU / 256Mi) and `catalog.probes.*` are already values, which is why no chart change is needed. A JVM under a 250m limit is the known risk; raising it for a run is 8.7's call, not a default change here.
- `Benchmark/internal/controlplane/k8sclient/deploy.go:88` -- `values: map[string]any{}` is hardcoded, so Lifecycle `deploy()` cannot carry an image override; calibration deploys are operator-side, as Story 8.4's live check already was.
- `Benchmark/Dockerfile`, `Benchmark/Makefile` -- the `cloudbench/<svc>:dev` + `kind load docker-image` pattern to mirror. `SERVICES :=` (`:5`) is Go-only and stays that way so `make build-images` is unaffected.

## Tasks & Acceptance

**Execution:**
- [x] `Benchmark/calibration/README.md` -- state the shared contract, the three image tags, the `--set catalog.image.repository=...` deploy line, the dial-off and one-process rules -- so 8.7 inherits the invariants instead of re-deriving them.
- [x] `Benchmark/calibration/catalog-java/` -- Spring Boot (Tomcat) port: hand-parsed args, JDBC + Jedis, Prometheus Java client **with its JVM/process exports** so `process_cpu_seconds_total` exists (Micrometer's `process_cpu_usage` is the wrong name), pinned buckets, Maven-builder `Dockerfile` running on a JRE as 65532.
- [x] `Benchmark/calibration/catalog-node/` -- Node port on `node:24-slim`: `prom-client` default metrics for the process CPU series, `pg` + `redis`, no `cluster`, committed lockfile, `USER 65532:65532`.
- [x] `Benchmark/calibration/catalog-python/` -- Python port, single-process ASGI (one worker): `prometheus_client` with its `ProcessCollector`, `psycopg` + `redis`, pinned requirements, `USER 65532:65532`.
- [x] `Benchmark/calibration/docker-compose.yaml` + `conformance.sh` -- redis + postgres + one selectable catalog image; the script asserts every I/O-matrix row and all four metric families, and is run against the Go catalog first as the oracle.
- [x] `Benchmark/Makefile`, `Benchmark/.dockerignore` -- three calibration image build/load targets, `/calibration/` ignored, `make build-images`/`verify` untouched.
- [x] `ARCHITECTURE-SPINE.md` AD-21 + `AGENTS.md` -- one sentence each covering the three calibration images (own Dockerfiles, same no-registry kind/k3d load) and where the tree lives; AD-21 as written says "each of the 5 Go binaries".

**Acceptance Criteria:**
- Given any one ported image deployed with `--set catalog.image.repository=cloudbench/catalog-<runtime>`, when the chart installs unchanged, then the pod passes `/readyz`, serves `GET /catalog/widget-1`, and `frontend`'s order path succeeds through it.
- Given a ported pod's `/metrics`, when `internal/scaleout.parseScrape` reads it, then it returns a `Scrape` with non-zero `ServedTotal` and `CPUSeconds` and populated `Buckets` — no "metric absent" error.
- Given `make verify` from `Benchmark/`, when run after this story, then it passes unchanged and reports no new Go package.
- Given a ported pod, when Prometheus' `catalog` job discovers it, then `up` is 1 and the three allowlisted series carry `service="catalog"`, `route="GET /catalog/{id}"`.

## Implementation Notes

**What landed.** `Benchmark/calibration/` holds the three ports plus the
harness: `catalog-java/` (Spring Boot 3.5.16 on Tomcat, Java 21, hand-parsed
args, HikariCP + the Postgres JDBC driver, Jedis, `io.prometheus` simpleclient
0.16.0 with `simpleclient_hotspot`'s `DefaultExports` for
`process_cpu_seconds_total` and `simpleclient_common`'s `TextFormat.write004`
for the exposition), `catalog-node/` (`node:24-slim`, plain `node:http`,
`prom-client` 15.1.3 default metrics, `pg` 8.23.1, `redis` 6.3.0, committed
`package-lock.json`), `catalog-python/` (`python:3.14-slim`, one uvicorn
worker over a hand-written ASGI app, `psycopg[binary,pool]` 3.3.6, `redis`
8.1.0, `prometheus_client` 0.26.0, fully pinned `requirements.txt` including
transitives), `README.md` (the shared contract, the image tags, the
`--set catalog.image.repository` line, the dial-off and one-process rules),
`docker-compose.yaml` and `conformance.sh`. `Benchmark/Makefile` gained
`build-calibration-images` and `load-calibration-images-{kind,k3d}` over a
`CALIBRATION_RUNTIMES := java node python` list, deliberately separate from
`SERVICES` (which feeds the shared Go Dockerfile's `SERVICE` build-arg and is
unchanged); `.dockerignore` gained `/calibration/`, and the repository `.gitignore`
gained the two local build-output paths (`catalog-node/node_modules/`,
`catalog-java/target/`) that appear only when someone regenerates the Node
lockfile or builds the jar by hand. No Go file, chart template
or default value changed -- the whole Go diff for this story is empty.

**Both the Python and Java ports fail fast at startup when
`process_cpu_seconds_total` is absent** (`assert_process_cpu_exported`,
`Metrics.assertProcessCpuExported`). This is not in the frozen matrix; it was
added because `internal/scaleout.parseScrape`'s own comment at `sampler.go:309`
names exactly this failure for exactly these runtimes, and a pod that is
missing the series sits in `ready-warming` forever with no stated cause. Node
needs no equivalent check: `prom-client`'s `collectDefaultMetrics` is
unconditional.

**`internal/scaleout`'s forward-pointing comment needs no change.** The Code
Map flagged `sampler.go:306`. Read in place, it is rationale for the
required-metric check rather than an instruction to a later story, and it
remains true now that all three ports satisfy it -- so it was left alone, as
the story's Never requires. A grep of the Go tree and the chart for `8.6` /
`catalog-java|node|python` / `any runtime` markers found nothing else
addressed to this story.

**One deviation from the frozen Boundaries, flagged for human review: the
JVM port needs a writable `/tmp`.** Spring Boot's embedded Tomcat creates its
work directory under `java.io.tmpdir` during context refresh and cannot be
told not to; with a read-only filesystem and no tmpfs it fails startup with
`Unable to create tempDir`, which is how this was found (the conformance run,
not a guess). The Go, Node and Python images need no writable path at all.
This costs the shipped chart nothing, because `catalog-deployment.yaml` does
not set `readOnlyRootFilesystem`, so the container's own root filesystem is
writable and `/tmp` works with no volume, value or template change; an
operator who later hardens the Deployment must mount an `emptyDir` at `/tmp`
for the JVM image. The harness therefore runs every image `--read-only` plus a
64Mi tmpfs at `/tmp` -- stricter than the chart, uniform across the four
runtimes -- and `README.md` has a "Writable paths" section stating which
runtime uses it. The frozen "no writable filesystem needed" wording was NOT
edited; see the Spec Change Log.

**Pre-existing, not introduced here:** `make load-calibration-images-kind`
mirrors `load-images-kind` exactly, including its omission of
`kind load --name`, so both load into kind's default cluster and not into this
project's `cloudbench` cluster. The live check below loaded with an explicit
`--name cloudbench`. Worth fixing for both targets together, in a story that
owns the existing one.

**Deliberate divergences where parity needed a different mechanism** (each is
recorded in `README.md` with its reason): the JVM's
`-XX:MaxRAMPercentage=75.0` and `-XX:-UsePerfData`; Hikari's
`initializationFailTimeout = -1` (parity with `pgxpool.New` not connecting)
and its `connectionTimeout` set to the 2s readiness budget (safe because
Postgres is off the hot path after the first miss); node-redis'
`disableOfflineQueue` (its default queues commands while disconnected, which
would turn a Redis outage into a hanging request instead of go-redis' fast
failure); and the Python port's `access_log=False` plus
`disable_created_metrics()` (CPU and series the Go original does not spend).

**Registry reachability (asked for explicitly):** all three builds reached
their registries from this environment -- Maven Central (Spring Boot 3.5.16,
Jedis 5.2.0, simpleclient 0.16.0, the Postgres driver), npm (`npm ci` from the
committed lockfile) and PyPI (pinned wheels, including `psycopg-binary`). No
offline workaround was needed anywhere.

## Spec Change Log

- **2026-10-27 -- flagged, not applied: "no writable filesystem needed"
  (frozen Boundaries & Constraints, "Always").** True for the Go, Node and
  Python images; false for the Java one, which needs a writable `/tmp` for
  Spring Boot's Tomcat work directory (see Implementation Notes for the
  mechanism and why the shipped chart is unaffected). The frozen text is
  human-owned, so it was left as written and the precise claim lives in
  `Benchmark/calibration/README.md` ("Writable paths") instead. A human should
  either accept that wording as "no writable *volume* needed" or renegotiate
  the sentence.

## Review Triage Log

Pass 1 (2026-10-27, blind-hunter over the full diff; 17 findings, every one verified at its cited location before a verdict).

| # | Finding | Verdict | Evidence | Route |
|---|---|---|---|---|
| 1 | `catalog-java/Dockerfile`'s ENTRYPOINT comment claims the container "needs no writable filesystem" | low | Real contradiction: `README.md` "Writable paths" and this story's Spec Change Log both say the JVM is the one port that needs a writable `/tmp`. The claim is true only of `hsperfdata`. Someone hardening from the Dockerfile comment gets `Unable to create tempDir`. | patch |
| 2 | Node port has no `process_cpu_seconds_total` startup assertion, though README says every port fails fast without it | low | Confirmed: `Metrics.assertProcessCpuExported()` (Java) and `assert_process_cpu_exported()` (Python) exist; `index.js` only calls `prom.collectDefaultMetrics()`. README asserts something false (AGENTS.md's directing-artifact pitfall), and prom-client sources the series from `/proc`, so a non-Linux build would serve a scrape `parseScrape` rejects, silently. | patch |
| 3 | `/readyz` gives each dependency its own 2s budget; the oracle shares one | low | Confirmed: `cmd/catalog/main.go:240` wraps both pings in one `context.WithTimeout(r.Context(), 2s)`; all three ports time each ping separately, and Java can spend ~6s (Hikari `connectionTimeout` + `setQueryTimeout` + Jedis). Cannot affect probe outcomes — the chart sets no `timeoutSeconds`, so the kubelet gives up at its 1s default either way — but it holds a worker thread and makes README's "within a 2s budget" false. | patch |
| 4 | Python's `assert_process_cpu_exported()` raises `RuntimeError`, which `main()` does not catch | low | Confirmed: `main()` catches `StartupError` only, so the one failure mode this port added prints a traceback instead of the documented single stderr line. Near-unreachable inside `python:3.14-slim`, but the fix is a one-word direct correction. | patch |
| 5 | `--addr` hardcoded in the address-parse error of both Node and Python, which also parse `--redis-addr` | low (Python) / false (Node) | Python confirmed: `split_addr(flags["--redis-addr"])` at `app.py:430` reports `--addr "..."`. Node refuted: `index.js` calls `splitAddr` only on `flags['--addr']` (`:198`) and builds the Redis URL by template (`:247`), so it never misnames a flag. | patch (Python half) |
| 6 | No per-command timeout on the hot path in the Node and Python clients | low | Confirmed and asymmetric with the oracle: go-redis carries a 3s read/write timeout and Jedis gets 2s from its pool constructor, while `app.py` sets `socket_connect_timeout` only and `index.js` relies on `disableOfflineQueue`, which covers the disconnected case and not a connected-but-stalled server. Same shape on Postgres: Hikari is bounded at 2s, `pg` has no `connectionTimeoutMillis`. Direct-parameter half is patched; the node-redis per-command half has no one-parameter equivalent and is deferred. | patch + defer |
| 7 | Node and Python report any unexpected exception as `500 {"error":"store read failed: ..."}` | medium | Confirmed reachable: `GET /catalog/%zz` makes `decodeURIComponent` throw `URIError`, so Node answers `store read failed: URI malformed` where Go rejects the bad escape at the HTTP layer and never touches the store. Worse, `conformance.sh`'s `check_lacks ... "store read failed"` uses that exact string as proof the store was not consulted, so the harness's own evidence is corruptible. | patch |
| 8 | Non-GET and unmatched-path behaviour diverges three ways and is untested | low | Confirmed: Go's `ServeMux` answers `POST /catalog/widget-1` with 405 + `Allow: GET` where the ports answer 404; Go's `/readyz` and `/metrics` have no method check where Node/Python 405; Go's `http.Error`/`NotFound` set `X-Content-Type-Options: nosniff` and no port does. Nothing in the benchmark sends a non-GET to `catalog`, and the `route` labels agree (Go's method mismatch also resolves to `unmatched`), so implementing 405 parity adds branches for a case never met. The frozen "identical observable surface" clause enumerates routes, bodies, `X-Cache`, flags and metrics — all of which hold — so only README's unscoped claim is corrected. | patch (doc scope only) |
| 9 | No Postgres-down conformance row; the startup-retry chain and the `42P07`/`23505` tolerance are never exercised | medium | Confirmed: `conformance.sh` has `redis_stop`/`redis_start` and no Postgres equivalent, so half the dependency-failure surface named in README (`store read failed`, `/readyz` 503 `postgres not reachable`) is unverified across four runtimes — and both are "Always" boundaries. The Postgres-down row is mechanical and patched; exercising a late-arriving dependency needs a different stack order and is deferred. | patch + defer |
| 10 | Trailing-newline and verbatim-body parity are claimed but unverifiable by the harness | low | Confirmed: `body()` is always read through `$(...)`, which strips trailing newlines, and the error rows assert with `check_has` substrings. A port that dropped `json.Encoder`'s `\n`, or emitted `{"error": "..."}` with a space, passes every row today. | patch |
| 11 | `conformance.sh --help` prints past the header and leaks a temp directory | low | Confirmed: the header comment ends at line 28 but `sed -n '2,32p'` also dumps `set -uo pipefail` and `HERE=...`; and the `-h\|--help` case sits after `WORK="$(mktemp -d)"` (`:39`) and before `trap cleanup EXIT`, so `--help` leaves the directory behind. | patch |
| 12 | `READY_TIMEOUT` is documented in seconds but counted in loop iterations | low | Confirmed: `wait_ready()` adds 1 per iteration, and each iteration is `curl --max-time 15` plus `sleep 1`, so the documented 180s bound can stretch toward ~16x in wall clock on a hung image. | patch |
| 13 | `docker-compose.yaml` waits differently from its own `docker run` transcription | medium | Confirmed: both dependencies declare healthchecks, yet `depends_on` uses `condition: service_started` twice, so the compose path starts the catalog against a still-initialising Postgres and burns the 30s retry budget — precisely what the `docker run` path's explicit `pg_isready`/`redis-cli ping` wait exists to prevent, and the script states the two paths must stay transcriptions of each other. The compose path is also the unexercised one on this machine, so nothing caught it. | patch |
| 14 | "All four metric families the scale-out delay recorder reads" — it requires three | low | Confirmed: `internal/scaleout/sampler.go:312-321` requires `cloudbench_requests_served_total`, `process_cpu_seconds_total` and `cloudbench_request_duration_seconds`; `cloudbench_requests_offered_total` is not among them. The wrong count appears in `conformance.sh`'s header and its `row_scrape` title. | patch |
| 15 | The Code Map directs the ports to reproduce a 400 body none of them has | low | Confirmed both halves: `internal/domain/catalog/catalog.go:99` does return `400 {"error":"id is required"}`, and it is unreachable through `GET /catalog/{id}` because the mux wildcard cannot match an empty segment — so the ports are right to omit it and the directive is misleading. The half that would edit this build's spec is rejected by triage's own rule; the README gains the clarifying sentence instead. | patch (README half) |
| 16 | The new `kind`/`k3d` load targets replicate a known-broken pattern the ledger entry does not cover | medium | Confirmed: `deferred-work.md`'s existing entry names only `load-images-kind` and `load-images-k3d` in its "Fix, when picked up", so whoever picks it up fixes two of four targets and leaves the two added here broken. Pre-existing defect, widened by this story; the fix touches a shared Go-image target, so it is recorded rather than taken unilaterally. | defer |
| 17 | Base images float while the dependency pins insist drift is unacceptable (plus five smaller notes in the same area) | medium | Confirmed: `maven:3.9-eclipse-temurin-21`, `eclipse-temurin:21-jre`, `node:24-slim` and `python:3.14-slim` are all moving tags, while `npm ci` and the fully-pinned `requirements.txt` argue the opposite — and the runtime patch level is the largest single input to the startup measurement Story 8.7 compares across runs. Smaller notes all verified: the lockfile does carry `"deprecated": "prom-client has been replaced by @prometheus-io/client"` with no note on why it is still right; `pip install` precompiles site-packages before `PYTHONDONTWRITEBYTECODE=1` is set, so the per-start-compilation claim is mostly untrue; `uvicorn.Config(..., workers=1)` is a no-op when driving `Server.serve()`; and the three rejection messages say "Story 8.6" where the rest of the tree says "Story 6". | patch |

**Pass 1 fixes applied (2026-10-27).** Every `patch` route above is done; the
two `defer` halves and finding 16 were left as triaged, not quietly absorbed.

- **Ports:** Node gained `assertProcessCpuExported` (findings 2); Python's
  CPU assertion now raises `StartupError` (4) and `split_addr` takes the flag
  name (5, Python half only -- Node was refuted and left alone); both ports'
  request catch-all now answers `request failed: ...` instead of borrowing the
  store's message (7), verified live:
  `GET /catalog/%zz` -> `{"error":"request failed: URI malformed"}`.
- **Bounds (6, direct-parameter half):** `socket_timeout=3.0` on Python's
  Redis client (go-redis' own figure) and `connectionTimeoutMillis` on Node's
  `pg` Pool. Adding the Postgres-down row then exposed a third instance of the
  same class -- `psycopg_pool`'s default 30s acquisition timeout -- so
  Python's pool now takes `timeout=READINESS_TIMEOUT`, matching Hikari. The
  node-redis per-command half stays deferred, as triaged.
- **Harness:** `row_postgres_unreachable` with `postgres_stop`/`postgres_start`
  mirroring the Redis row, including the inverse order check that the failure
  is not blamed on the cache (9, patch half); `check_body_exact` (a `cmp`
  against expected bytes) on the 404 body and the cache-hit body, so the
  trailing newline and its absence are both proven (10); `--help` moved above
  `mktemp` with a named `USAGE_LAST_LINE` (11); `wait_ready` on a wall-clock
  deadline (12); `depends_on: service_healthy` for both dependencies (13); the
  family count corrected in the header and the `row_scrape` title (14).
- **Pins and comments (17):** `maven:3.9.16-eclipse-temurin-21`,
  `eclipse-temurin:21.0.12.1_1-jre`, `node:24.22.1-slim`,
  `python:3.14.10-slim`, all three images rebuilt so the pins resolve; the
  `-XX:-UsePerfData` comment scoped to `hsperfdata` and pointed at README's
  "Writable paths" (1); the Python Dockerfile's per-start-compilation claim
  corrected rather than adding `--no-compile` (the dependency set is identical
  every run, and precompiled site-packages is the state a normal deployment of
  this image is in); the `workers=1` comment now names what actually enforces
  one process; `package.json` carries the reason `prom-client` 15.1.3 stays;
  all three rejection messages now read "spec-autoscaler-readiness Story 6 /
  sprint 8.6".
- **README (3, 8, 15):** the `/readyz` budget claim was not merely unscoped,
  it was **wrong** -- finding 3's own evidence shows `cmd/catalog` wraps both
  pings in one 2s context, so the oracle's budget is per *probe* and the
  ports' is per *dependency*. It is now stated that way and listed under
  "Deliberate divergences" with the worst cases (~4s Node/Python, ~6s Java)
  and why matching it buys nothing measurable. The "identical observable
  surface" claim is scoped to the paths and methods the benchmark drives, with
  a divergence entry for the three non-GET differences (404 vs 405 +
  `Allow: GET`; method guards the oracle lacks on `/readyz`/`/metrics`; no
  `X-Content-Type-Options: nosniff`) and no 405 parity implemented. A further
  entry records that Go's `400 {"error":"id is required"}` is unreachable
  through the non-empty wildcard and is absent from every port by design.
- **Re-verified after the fixes:** `conformance.sh` on all four images --
  oracle **52 passed / 0 failed / 1 skipped**, each port **56 passed / 0
  failed / 0 skipped**. No Go file was touched by any of these fixes.

## Design Notes

**Why an image override and not a chart addition.** Everything the ports need in order to be measured — the pod label Prometheus and the recorder select on, the `http` port name, the probe budgets, the CPU limit, the Postgres Secret — is already rendered by the `catalog` Deployment. A parallel `catalog-java` Deployment would duplicate all of it, change the pod set the generator's traffic splits across, and put a second `app.kubernetes.io/name` value in front of per-pod discovery. Overriding one image value changes the runtime under test and nothing else, which is the only way 8.7's "same load, image-cache state and node conditions" stays credible.

**Why the dial is absent rather than optional.** AD-25's dial exists to simulate warm-up where none is observable; these three runtimes are the observable article. A dial on a calibration subject would measure the dial against itself.

## Verification

**Commands:**
- `cd Benchmark && make verify` -- expected: unchanged pass; the calibration tree is invisible to it.
- `docker build` each runtime's image -- expected: three `cloudbench/catalog-<runtime>:dev` images, each running as 65532.
- `calibration/conformance.sh` against each image, Go catalog first -- expected: every I/O-matrix row passes and all four metric families are present, with offered/served moving and the probe routes contributing nothing.

**Results (2026-10-27):**
- `make verify` from `Benchmark/`: **pass**, with `go clean -testcache` first so nothing was cached. Package list unchanged -- no new Go package, and `git diff --stat` shows no `.go` file touched by this story.
- `make build-calibration-images`: **pass**, three images built from their own contexts. `docker image inspect` reports `USER` `65532:65532` on all three (asserted by the harness' "Image identity" row).
- `calibration/conformance.sh`, final script version, all four images:
  **`cloudbench/catalog:dev` (oracle) 52 passed / 0 failed / 1 skipped**
  (the skip is the `--warmup-config` row, which is the ports' contract and not
  the Go service's -- it owns the real dial), and
  **`catalog-java:dev`, `catalog-node:dev`, `catalog-python:dev` 56 passed /
  0 failed / 0 skipped each** (46 / 50 before review pass 1 added the
  Postgres-down row and the two byte-exact body assertions). Re-run independently at task-verification time,
  with the same results. The last four of each count come from the
  `row_populate_failure` row added during that verification pass: the matrix's
  cache-miss row carries "a failed cache populate still returns 200" in its
  error-handling cell and nothing covered it, because stopping Redis makes the
  *read* fail first and the 500 path take over. The row instead sets
  `maxmemory 1` with the default `noeviction` policy, so reads keep working
  while every write fails with OOM, and asserts the request still answers
  `200`/`X-Cache: miss` with the right body and nothing cached afterwards. All
  four runtimes pass it. Every matrix row is covered, including: the
  cache hit returning a sentinel value verbatim (which also proves Postgres was
  not consulted); the miss populating the cache and the next read reporting
  `hit`; the 404 body; Redis stopped mid-run giving `500`
  `{"error":"cache read failed: ...` with no `store read failed` anywhere in
  the body, `/readyz` 503 naming Redis, and recovery once Redis is back;
  `/healthz` and `/readyz` bodies; the probe routes incrementing neither
  counter nor the histogram and contributing no `route` label value
  (`GET /catalog/{id}` is the only one present); and `--warmup-config` exiting
  non-zero with a message naming both the flag and the runtime.
- **`parseScrape` acceptance, measured not inferred:** each runtime's real
  `/metrics` body was captured from its running container and fed to the actual
  unexported `internal/scaleout.parseScrape` through a temporary test in that
  package (deleted again -- nothing was added to the Go tree). All four parse
  with no "metric absent" error and non-zero `ServedTotal`/`CPUSeconds` and 12
  populated buckets: go `served=3 cpu=0.10`, java `served=3 cpu=7.94`, node
  `served=3 cpu=0.187`, python `served=3 cpu=0.43`.

**Manual checks -- performed, not skipped** (no local `helm`; the chart was
already installed on the `cloudbench` kind cluster, so the image was overridden
operator-side with `kubectl -n cloudbench set image deployment/catalog`, which
changes exactly what `--set catalog.image.repository` changes and leaves the
rendered args, probes, `securityContext`, port name and labels untouched):
- **All three ported images became Ready with 0 restarts** under the chart's
  unchanged 250m CPU / 256Mi limits and probe budgets -- including the JVM,
  which was the named risk, inside the readiness budget and well inside the 85s
  liveness runway.
- **Java pod:** `/readyz` 200, `GET /catalog/widget-1` 200 with
  `X-Cache`/`application/json` and the right body, and `POST /orders` on
  `frontend` succeeded through it end to end. Node and Python likewise answered
  `frontend`'s order path 200 (one transient 502 during the Python rollout, at
  the moment the old pod's endpoint was still being withdrawn; 200 on retry and
  thereafter).
- **Prometheus:** `up{job="catalog"}` is **1** for the ported pod, and
  `cloudbench_requests_offered_total`, `cloudbench_requests_served_total` and
  `cloudbench_request_duration_seconds_bucket` all carry
  `service="catalog"`, `route="GET /catalog/{id}"` and the pod label.
  `_count`/`_sum` are absent **by chart design** -- `values.yaml`'s
  `metricAllowlist` keeps only `_bucket` because that is all
  `histogram_quantile` needs -- not because of anything in the ports.
- **G3 recorder against the Java pod** (`cmd/scaleout-recorder`, 45s at 5s
  cadence, under live `frontend` traffic, with a scratch thresholds file kept
  outside the repo because every real number is Story 8.7's): the samples JSONL
  carries real per-pod values -- `p95_latency_ms: 4.75`,
  `served_rate_per_cpu: ~250`, `stage: warm` after the first row (the first row
  is `-1/-1` by design, having no earlier scrape to difference against).
- The cluster was returned to `cloudbench/catalog:dev` afterwards and
  re-verified: one Ready pod, 0 restarts, `frontend`'s order path 200.
