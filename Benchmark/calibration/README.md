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

## The calibration procedure (Story 8.7)

`run-calibration.sh` is one run of one runtime, so a repeat is a re-run of
one command rather than a remembered sequence of steps. Everything that
identifies a run goes into `runs/<run-id>/run.json` beside the raw JSONL,
and `runs/README.md` is the ledger saying which runs are authoritative.

    ./run-calibration.sh <go|java|node|python> <bootstrap|scale> --rate 200 [...]

**The condition set every run shares**, recorded verbatim into every row:
200 req/s offered, 250m CPU / 256Mi, a single node with nothing else
scheduled, runs serialised one runtime at a time, all four images
pre-loaded so nothing is pulled mid-run, the liveness runway widened to
`initialDelaySeconds` 180 / `failureThreshold` 6, and a 50+100+150 req/s
warm-up ladder at 45s per rung ahead of the measurement window.

Three of those are not obvious and each was forced by a measurement:

- **200 req/s** is not a comfortable rate chosen for headroom. It is the
  highest rate a JVM pod sustains at 250m before it saturates (measured:
  150 and 200 req/s clean, 250 req/s achieves only 201). Go, Node and
  Python use 0.056, 0.061 and 0.142 of 0.25 cores there. A higher rate
  buys nothing on CPU grounds.
  **Corrected 2026-12-22 (Story 10.1/10.2, `spec-calibration-records`).**
  This bullet used to end "all four runtimes' latencies fall inside
  `internal/metricsmw`'s first histogram bucket, so p95 carries no signal
  and warm detection rests on served-rate-per-CPU regardless." The first
  clause was true and is now fixed: the boundaries reach 0.05ms, and
  catalog's measured p95 at this rate is 0.4617ms rather than the 4.75ms
  artifact. **The second clause still holds, but for a different reason** --
  the shipped `warmBaseline.p95LatencyMs` figures are themselves the old
  artifact, so the latency half of a warm verdict passes anything at or
  below 4.9875ms and still decides nothing. It decides nothing *because the
  baseline is stale*, no longer *because the metric cannot resolve*. Warm
  detection therefore continues to rest on served-rate-per-CPU until
  Story 10.4 re-measures the baselines.
- **The widened liveness runway** lets a *cold* JVM reach Ready while load
  flows, which every scale run needs. It does not save a *saturated* one:
  the field that fails is `timeoutSeconds`, which this chart's three-key
  probe block deliberately does not expose. The widening is a `kubectl
  patch` on the live Deployment, never a chart default.
- **The warm-up ladder** exists because a pod that is Ready is not a pod
  that can carry the offered rate. Spring Boot's `/readyz` returns as soon
  as its context is up, so a cold JVM taking 100% of 200 req/s saturates
  immediately and its liveness probe kills it -- measured as two restarts
  inside one unladdered window, with 104 usable rows against the 241 every
  other run produced. The script now also refuses to open the recording
  window at all if the pod restarted on the way up. The ladder is applied
  to all four runtimes, not the JVM alone: the other three are warm within
  seconds either way, and one procedure across the matrix is what
  "identical conditions" means.

**`records.py`** declares what every measurement here is taken under: the ratified
reference load (200 req/s per pod, with its condition set and its four binding
conditions) and the steady-state selection rule (the last 40% of each run's
comparable samples), registered together under one content hash in `records.json`
with `RECORDS.md` generated from it -- regenerate that document, never edit it.
The rule is registered **before** any baseline is measured, which is what makes it
a rule rather than a description of whatever was done. A gate on it decides
baseline *validity* and **cannot move the selected window**; its band is
provisional, so the gate is `UNDECIDABLE` and no baseline can be stamped valid
yet. `records.py --verify-baseline <file>` checks one threshold file's claim
against the records it names, and `make verify` runs it over all of them.

**`bootstrap` mode** produces a runtime's warm baseline and nothing else.
It runs one pod with no scale, and its output is the steady tail of the raw
series -- never the `stage` column, which is inert by construction because
`thresholds/bootstrap.yaml` supplies a baseline nothing can match. Each
`thresholds/<runtime>.yaml` is then written from two independent bootstrap
runs pooled, naming both.

**`scale` mode** records a scale-out against that runtime's own measured
thresholds, which is where the Ready-to-warmed gap and the capacity curve
come from. It needs `thresholds/<runtime>.yaml` to exist, so a runtime's
bootstrap always comes first.

It scales **2 -> 3** by default, and refuses `--from` below 2. That is the
fourth non-obvious condition forced by a measurement (Finding 5, decided
2026-10-28): a warm baseline measured on one pod carrying the whole rate is
not a valid reference for a pod that shares it, because per-pod overhead
that does not scale with requests is amortised over fewer requests. After a
1 -> 2 scale an already-warm pod read 2.2% (Go), 5.3% (Python), 11.5%
(Java) and 15.8% (Node) below its own baseline -- three of the four below
their own warm threshold while fully warm, so `warm` latched on noise
rather than on warming. Leaving two warm pods in place instead reaches
`warmjudge`'s `MinWarmPodsForMedian = 2`, so the newcomer is judged under
`AuthorityMedian` against pods at its own per-pod load. Below two the judge
falls back to the single-pod baseline and the confound returns silently,
which is why the script refuses rather than warns. Both pre-existing pods
must be warm before the scale -- the ladder and `--settle` have to deliver
that for two pods, and the JVM is the binding case.

Scaling 2 -> 3 is necessary but not sufficient, and the second half is a
change to the recorder (Finding 7). The judge starts each run with nothing
latched, and the only reference available before anything is latched is the
single-pod baseline -- which the pre-existing pods cannot clear at their
shared load, for exactly the reason above. They would therefore never
latch, the median would never be reached, and the newcomer would be judged
against the baseline after all. So a `scale` run passes
`--seed-prewindow-warm true`: every pod already Ready before the recording
window opens is treated as warm from the first tick, and becomes the
reference instead of the stored figure. The assumption is the operator's to
make and this script makes it honestly -- those pods were warmed by its own
ladder and settle, and it refuses to record a run whose generator never
reached the rate or whose pods restarted on the way up.

Such a pod is written as **`warm-at-start`** with source
**`assumed-pre-window`**, never as `warmed`/`measured`: it has no observed
warming transition and no Ready-to-warmed gap, and a reader counting
`event == "warmed" && source == "measured"` must not be able to pick it up.
A `bootstrap` run never passes the flag -- its single pod predates the
window too, and seeding it would fill the deliberately-inert stage column
with false `warm`.

**Run-acceptance rule.** A scale run is a valid measurement only if the row
where the newcomer latches `warm` names authority `median-warm-pod`. The
authority is per-round, so if one reference pod is unscrapable in precisely
the latching round the judge falls back to the baseline for that round and
the gap is confounded again (Finding 6). Check it against the retained
events JSONL; a run that latched under `supplied-baseline` is discarded and
re-run, not interpreted.

A run is discarded, not kept, if its conditions drifted -- co-scheduled
work, a cold image, or any restart inside the window, since a restart
resets the counters the sampler reads. The raw JSONL of every run is
retained either way, so changing a threshold re-applies offline with no new
cluster run.

**The acceptance rules are a script, not a checklist.** `check-run.py`
accepts or rejects a run by the same rules every time: the authority above,
a stated sustained streak, two seeded reference pods with no contradicting
`never-warmed` row, the achieved rate within 5% of the offered one, zero
restarts either side of the window, and -- added after a run passed every
other rule and was still wrong -- that **the latch HELD**. `warm` latches
for a pod's lifetime (AD-24), so a pod that falls back well below warm
capacity afterwards was never warm: the criterion was cleared by an
excursion. That rule rejects `runs/20261028T015124Z-java-scale-r1`
automatically, where only a human reading the series had caught it.

**From a run to a preset.** `derive-preset.py <runtime>` pools a runtime's
accepted runs and reads the ramp off them: capacity(t) is the newcomer's
served-rate-per-CPU as a fraction of the median of the warm pods beside it,
sampled from its own Ready instant, which is exactly what the dial's `cpu`
knob moves. Nothing is fitted. Only `cpu` gets a ramp, and **the reason
changed on 2026-12-22 without the conclusion changing** (Story 10.1/10.2):
p95 latency at this rate no longer sits inside the first histogram bucket --
the boundaries now reach 0.05ms and catalog measures 0.4617ms -- but no
run has yet been taken *under the new resolution*, so there is still no
measured request-time curve, and inventing one is what CAP-8 forbids. The
ramp becomes derivable once Story 10.4 measures a baseline at the ratified
reference load; deriving it from the retained runs is not possible, because
those runs recorded only the interpolated p95 and resolution lost at write
time cannot be recovered at read time.

**Which runs may be cited is `runs/citable.txt`, not a glob.** Deriving by
filename pattern silently pooled four superseded runs on the first attempt
and produced a mean half the real figure. Three retained runs are
structurally indistinguishable from the citable ones -- same method, same
`replicas_from`, a real `warmed` row -- and are invalid for reasons only the
ledger knows, so `derive-preset.py` refuses any run the ledger does not
list.

**Repeat counts are per class, and the fast ones are bounds.** Go and
Python are measured three times; Node and Java five. Below roughly half its
window this instrument measures its own estimator settling rather than the
pod warming, so Go's and Python's figures are *upper bounds* and more
repeats of them would not change that. Node's and Java's gaps exceed their
windows, so those are quantities -- and they needed the extra repeats:
three put Node's run-to-run spread at 9.8% of the mean, five put it at
**55.9%**.

**Expect a JIT runtime's warm-up to vary, and report the spread.** Barrett,
Bolz-Tereick, Killick, Mount and Tratt, *Virtual Machine Warmup Blows Hot
and Cold* (OOPSLA 2017, doi:10.1145/3133876), measured V8 among other VMs
and found only 43.3-56.5% of (VM, benchmark) pairs warm up the way the
two-phase model assumes, and that **none of the VMs warms up
consistently**. The mechanism fits what we measured: V8 promotes code
through tiers on accumulated call counts, and with connection balancing
deciding the traffic split (AD-3) a pod accumulates those calls at a rate
that differs run to run. Their method used 30 fresh process executions per
configuration -- five bounds a spread, it does not characterise one, and
every overlay artifact says so.

Node's `NODE_COMPILE_CACHE` is a documented way to cut that variance by
persisting V8 code cache to disk. It is deliberately **not** used here: it
would reduce the very warm-up these presets exist to describe, it slows the
first load, and its cache is tied to the Node version. It belongs in a
researcher's experiment design, not in the calibration subject.

**The overlay artifacts** (`overlays/`, written by `overlay.py`) report the
configured curve against the measured one, point by point, with the
deviation and a verdict. See `overlays/README.md` for the one distinction
that matters there: a preset checked against the runs it came from proves
nothing about the dial, and is marked `"circular": true` so a reader cannot
mistake it for the run that does.

**Only one dial-on run supports a conclusion.** `jvm-like` applied to the
Go `catalog` **alone** measured `within-tolerance` in the one run recorded
-- 400.73s against 371.5s declared, +7.9%, under the equality test
(reference spread 7.4% windowed, post-latch hold at >= 0.92 over 1033
samples). The delivered curve is systematically flatter than configured
(`0.11` delivers ~`0.25` at the first measured instant), so read a preset's
`capacity` as a control input and its **gap** as the thing validated.

Two cleanliness claims about that run are withdrawn, and the verdict is
unaffected by either. It was called the cleanest run of the set on a 6.2%
reference spread computed from **cumulative** counters, which converges
mechanically with run length and so cannot rank runs of different
durations; windowed it is 7.4%, level with another run's 7.7%, and one
citable run reaches 5.5%. And its "post-latch median 1.00" was a capping
artifact -- the ratios were clamped at 1.0 before the median, so 13 of the
16 citable runs read 1.00. Only the **minimum** of that series is a quality
signal.

**The `go-like` dial-on runs are unresolvable.** Dial off 26.20s over 3 reps
with a 16.32s range; one dial 48.74s; three dials 56.93s -- single reps
differing by less than that range. A near-no-op curve is indistinguishable
from no curve at this instrument's resolution, which is what `go-like`'s
window-floor tolerance already says.

**A preset dialling three services is not a validated configuration, which
is why no preset ships that way any more (2026-10-29).** The three measured
presets dial `catalog` alone and carry `frontend` and `checkout` as
commented aliases, because `-f jvm-like.yaml` at `capacity: 0.11` on all
three killed the request path:
85 requests in 25 minutes, 308 failed scrapes, `served load` 0.001. That run
also showed `achieved_rate` to be the generator's open-loop **send** rate --
it read 199.96/200 while nothing was served -- so `check-run.py` now has a
`served load` rule. Read that rule for what it is: it separates a **dead**
service from a live one (~2.1x of margin below the lowest sound run, ~500x
above the collapse) and has no calibrated behaviour between 0.5 and 1.0, so
it does not catch a merely degraded one. `overlays/README.md` carries the
full comparison.

**The analysis tools are now inside the gate.** `make verify` runs
`make check-calibration`, a stdlib-`unittest` suite over the committed
artifacts (~1.5s, `calibration/test_calibration.py`) that pins: every run in
`citable.txt` passes every rule; the post-latch rule still rejects Finding
10's false latch; the served-load rule still rejects the collapsed run; no
retained run crashes the checker; `check-run.py` and `derive-preset.py`
agree on which pod a run is about; and each shipped preset's ramp still
equals what `derive-preset.py` derives. Until a review of this story these
scripts had no test at all, and a crash on 16 of the 48 retained runs plus a
535s disagreement between the two tools had gone unnoticed.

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
