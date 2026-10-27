# Calibration subjects: `catalog` in four runtimes

Three ports of the `catalog` domain service -- Java (Spring Boot on
Tomcat), Node, and Python as the no-JIT control -- plus the Go original
they are copied from. They exist so **Story 8.7** can calibrate the
warm-up dial's presets against runtimes whose startup behaviour was
actually measured, instead of inventing numbers (CAP-8, and the spec's
"no invented numbers" constraint), and so the G3 scale-out delay
recorder's promise to work "against a single pod of any runtime"
(`internal/scaleout`) is proven rather than assumed.

Nothing here ships. The tree is outside the production path, outside the
Go module, and outside the chart's default install; `make verify` from
`Benchmark/` does not know it exists.

| Runtime | Directory | Image |
|---|---|---|
| Go (the original, and the oracle) | `cmd/catalog` | `cloudbench/catalog:dev` |
| Java (Spring Boot / Tomcat) | `catalog-java/` | `cloudbench/catalog-java:dev` |
| Node | `catalog-node/` | `cloudbench/catalog-node:dev` |
| Python (no-JIT control) | `catalog-python/` | `cloudbench/catalog-python:dev` |

## Build, load, deploy

Build all three ports and load them into the local cluster (AD-21: no
registry, same `kind load` / `k3d image import` path as the five Go
images), from `Benchmark/`:

```sh
make build-calibration-images          # three own-Dockerfile builds
make load-calibration-images-kind      # or load-calibration-images-k3d
```

Deploy one by **overriding the image on the shipped `catalog` Deployment**.
There is no new template, no new value and no change to `values.yaml`:

```sh
helm upgrade --install cloudbench-benchmark deploy/helm/cloudbench-benchmark \
  --set catalog.image.repository=cloudbench/catalog-java    # tag stays `dev`
```

That is the whole deployment difference, and it is deliberate. Everything
the ports need in order to be measured is already rendered by the
`catalog` Deployment: the `app.kubernetes.io/name: catalog` pod label that
Prometheus' per-pod discovery and the scale-out recorder both select on,
the container port named `http` that the recorder scrapes through the pod
proxy, the probe budgets, the CPU limit, and the Postgres Secret. A
parallel `catalog-java` Deployment would duplicate all of it, change the
pod set the generator's traffic splits across, and put a second
`app.kubernetes.io/name` value in front of per-pod discovery -- so
"same load, image-cache state and node conditions" would stop being true,
which is the one thing Story 8.7's comparison rests on.

Two consequences worth knowing before a run:

- **Lifecycle `deploy()` cannot do this.** `internal/controlplane/k8sclient/deploy.go`
  passes a hardcoded empty values map, so a calibration deploy is
  operator-side (`helm` / `kubectl`), exactly as Story 8.4's live check
  was.
- **The 250m CPU limit is the known risk for the JVM.** Raising
  `catalog.resources` for a calibration run is Story 8.7's call to make
  and to record with its data; it is not a default change, and this story
  did not make one.

## Verifying a port before measuring it

`conformance.sh` brings up Redis + Postgres + one selectable catalog image
(from `docker-compose.yaml`, or an equivalent plain-`docker run` stack
where no compose plugin is installed) and asserts the whole contract
below. Run it against the **Go catalog first, as the oracle**: it is the
definition of correct, so a row the Go service fails is a bug in the
script, not in a port.

```sh
./conformance.sh cloudbench/catalog:dev          # oracle
./conformance.sh cloudbench/catalog-java:dev
./conformance.sh cloudbench/catalog-node:dev
./conformance.sh cloudbench/catalog-python:dev
```

No cluster and no Helm are needed. This is also Story 8.7's pre-flight
check: a runtime that fails here cannot be measured, because the thing
being compared across runtimes is exactly this surface.

## The shared contract

Every port reproduces the Go service's **observable surface** on the paths
and methods the benchmark actually drives: `GET` on the one domain route,
and `GET` on the three probe/scrape siblings. These are not style
guidelines; a port that drifts on any of them makes 8.7's comparison
measure the port instead of the runtime. Behaviour *outside* that surface
-- wrong methods, unmatched paths -- is deliberately not matched
byte-for-byte; see "Deliberate divergences" for the three places it
differs and why none of them is on a path the generator, the probes,
Prometheus or the recorder touch.

**Routes and bodies** (`internal/domain/catalog`, `cmd/catalog`):

- `GET /catalog/{id}` reads Redis first and Postgres only on a miss
  (AD-7), caches with **no expiry** before responding, and does **not**
  fail the request when the populate fails.
- `X-Cache: hit` returns the cached string **verbatim**, not re-encoded.
  `X-Cache: miss` returns `{"id","name","price_cents"}` in that field
  order.
- A missing row is `404` `{"error":"product \"<id>\" not found"}`; a
  cache failure is `500` `{"error":"cache read failed: ..."}` with
  Postgres **not consulted**; a store failure is `500`
  `{"error":"store read failed: ..."}`. Error bodies carry Go's
  `json.Encoder` trailing newline.
- `/healthz` is `{"status":"ok"}` and checks nothing (AD-16 -- no derived
  health judgement anywhere). `/readyz` pings Postgres **then** Redis and
  answers `503` naming the dependency that failed, or `200 ready`. **The
  budget's shape differs from the oracle's and is listed as a divergence
  below:** `cmd/catalog` wraps *both* pings in one 2s context
  (`newReadinessHandler`), so 2s is its whole-probe budget, while each port
  budgets each dependency separately -- worst case roughly 4s for Node and
  Python and roughly 6s for Java (Hikari's `connectionTimeout`, then the
  statement's `setQueryTimeout`, then Jedis). It cannot change a probe
  outcome, because the chart sets no `timeoutSeconds` and the kubelet gives
  up at its 1s default either way, but it is the number to check first if a
  ported pod ever flaps readiness.
- The three probe/scrape paths are **siblings** of the domain route, not
  behind the metrics middleware.

**Flags and secrets** (identical to `cmd/catalog`): `--addr`,
`--redis-addr`, `--postgres-host`, `--postgres-port`, `--postgres-user`,
`--postgres-db`, parsed in the chart's **space-separated `--flag value`
form**. The Postgres password comes from `POSTGRES_PASSWORD` only, never a
flag, so it never appears in a pod's argv.

**Startup** mirrors `internal/startup`: schema-create and seed are
idempotent (`CREATE TABLE IF NOT EXISTS`, `ON CONFLICT DO NOTHING`, plus
tolerance of Postgres' `42P07`/`23505` for the losing side of a real
race), each behind its own independent 30s budget with 1s between
attempts. The seed row is `widget-1` / `Widget` / `1999`.

**Metrics** (AD-4, `internal/metricsmw`): exactly three families --
`cloudbench_requests_offered_total` and `cloudbench_requests_served_total`
(Counters) and `cloudbench_request_duration_seconds` (a real Histogram, in
seconds) -- labeled `service="catalog"` and
`route="GET /catalog/{id}"`. Offered increments at request start, served
only on a 2xx/3xx, duration is observed for every request, and the probe
paths contribute to none of them. Histogram boundaries are pinned to
client_golang's 11 defaults (`.005 .01 .025 .05 .1 .25 .5 1 2.5 5 10`) so
quantiles are comparable across runtimes. Every port also exposes
`process_cpu_seconds_total`, and each one fails fast at startup if its
client library does not -- `internal/scaleout.parseScrape` rejects a
scrape without it, and a pod missing it would sit in `ready-warming`
forever with no stated cause.

## Rules that are not negotiable

**No warm-up dial, and `--warmup-config` is rejected.** Passing it exits
non-zero with an error naming the flag and the runtime. The dial (AD-25)
exists to simulate warm-up where none is observable; these three runtimes
are the observable article, so a dial on a calibration subject would
measure the dial against itself. Rejecting rather than ignoring is the
point: a silently ignored dial config would make 8.7 report a curve that
was never applied. There is also no stage logging and no second stage
vocabulary here -- AD-24's four stages belong to the dial and to the
recorder.

**One process per pod.** No gunicorn or uvicorn worker fan-out, no Node
`cluster`, one JVM, no process manager. `/metrics` and
`process_cpu_seconds_total` therefore describe the whole pod, which is
what served-rate-per-CPU -- the signal the warmed judgement reads -- is
computed from. A second worker would silently halve it.

**Same identity as the chart.** Each image declares `USER 65532:65532`,
matching the pod `securityContext` the chart renders, so an image that
only works as root fails in `conformance.sh` rather than on the cluster.

**No tuning, no measurement here.** No preset, tolerance, repeat count or
threshold lives in this tree; all of that is Story 8.7's, recorded with
the runs that produced it.

## Writable paths

The conformance harness runs the image under test with a **read-only root
filesystem** plus a `tmpfs` at `/tmp`, so "no writable filesystem needed"
is checked rather than claimed. The Go, Node and Python images pass with
that tmpfs unused: nothing in them writes at runtime (the Python image
sets `PYTHONDONTWRITEBYTECODE=1`, the Node image installs its
dependencies at build time).

**The Java port is the exception and needs a writable `/tmp`.** Spring
Boot's embedded Tomcat creates its work directory under
`java.io.tmpdir` before the context finishes refreshing and cannot be
told not to; with no writable path it fails startup with
`Unable to create tempDir`. This costs the shipped chart nothing -- it
does not set `readOnlyRootFilesystem`, so the container's own root
filesystem is writable and `/tmp` works with no volume, no value and no
template change. An operator who hardens the Deployment with
`readOnlyRootFilesystem: true` must mount an `emptyDir` at `/tmp` for the
JVM image. The JVM also runs with `-XX:-UsePerfData` so it writes no
`hsperfdata` file.

## Deliberate divergences from the Go original

Everything observable matches; these are the places where "the same
behaviour" needed a different mechanism, and each is a measurement
decision rather than a free choice.

- **Java: `-XX:MaxRAMPercentage=75.0`.** The JVM's default heap sizing
  (a quarter of the container's memory limit) leaves roughly 64Mi of the
  chart's 256Mi for a Spring Boot context. A pod that OOM-kills or
  GC-thrashes is a startup behaviour of the deployment, not of the
  runtime 8.7 means to measure. Nothing else is tuned: no
  tiered-compilation, AppCDS or AOT flag, because the JIT's own warm-up
  **is** the measurement subject.
- **Java: Hikari `connectionTimeout` = the 2s readiness budget, and
  `initializationFailTimeout = -1`.** The latter is parity (`pgxpool.New`
  does not connect either, so the retry chain owns the race with a
  still-starting Postgres). The former is safe because Postgres is off
  the hot path: after the first cache miss every request is a Redis hit.
- **Node: `disableOfflineQueue`.** node-redis queues commands while
  disconnected by default, which would turn a Redis outage into a hanging
  request; go-redis fails fast, which is what produces the contract's
  `500 cache read failed`.
- **`/readyz` budgets each dependency separately; the oracle shares one
  budget.** `cmd/catalog` puts both pings under a single 2s context, so its
  whole probe is bounded at 2s. Each port bounds each dependency instead
  (two 2s waits in Node and Python; in Java, Hikari's `connectionTimeout`,
  the statement's `setQueryTimeout` and Jedis' pool timeout in sequence), so
  the worst case is ~4s and ~6s respectively. Matching the oracle exactly
  would mean threading one deadline through two different client libraries'
  timeout models in three runtimes; it buys nothing measurable, because the
  chart sets no probe `timeoutSeconds` and the kubelet's 1s default fires
  long before either budget, and `/readyz` is outside the metrics middleware
  so none of it reaches a measured series.
- **Non-GET requests are not matched byte-for-byte.** Three differences,
  none on a path anything in the benchmark drives: a wrong method on the
  domain route (`POST /catalog/widget-1`) answers `404` where Go's
  `ServeMux` answers `405` with an `Allow: GET` header -- an *unmatched
  path* is `404 page not found` in all four runtimes alike, so only the
  method case differs; the ports check the method on
  `/readyz` and `/metrics`, which the oracle does not (its `withProbes`
  mux registers them without a method guard, so Go answers them for any
  method); and the ports' plain-text error bodies carry no
  `X-Content-Type-Options: nosniff`, which Go's `http.Error` adds. 405
  parity was deliberately **not** implemented: it would be code on a path
  no measurement reads, and `metricsmw`'s own labelling already collapses
  every such request to `route="unmatched"` in all four runtimes.
- **Go's `400 {"error":"id is required"}` has no counterpart, because it
  is unreachable.** `internal/domain/catalog.handleGet` guards against an
  empty id, but `GET /catalog/{id}`'s wildcard only matches a non-empty
  path segment, so the mux never dispatches that case -- `/catalog/`
  falls through to a 404. The ports match the reachable behaviour (their
  route predicate requires one non-empty, slash-free segment) and omit
  the dead branch rather than reproducing a body no caller can elicit.
  This is why the I/O matrix has no 400 row.
- **Python: `access_log=False`, `_created` series disabled.** The Go
  service logs nothing per request, and client_golang emits no `_created`
  series in the text format -- both would otherwise be CPU and series
  this port spends and the original does not.
