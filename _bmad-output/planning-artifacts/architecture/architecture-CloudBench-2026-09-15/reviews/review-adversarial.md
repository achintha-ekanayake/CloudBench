---
review: adversarial
target: ARCHITECTURE-SPINE.md (CloudBench Reference Benchmark, 2026-09-15)
lens: >
  Attack the spine as an adversary: construct two units one level down that each
  obey every AD to the letter yet still build incompatibly — clashing shared-data
  shapes, two owners of one entity, conflicting state-mutation paths. Every pair
  found is a hole to close with a new or tightened AD.
date: 2026-09-15
---

# Adversarial Review — CloudBench Reference Benchmark Spine

## Verdict

The spine correctly fixes the *macro* topology (5 interfaces, 4 services, one DB
per service, Helm v4, tc/netem) but leaves almost every **wire-level shared
contract** — JSON field names, Prometheus metric/label names, NATS subject and
payload schema, Helm resource-naming convention, and "target → pod" resolution
for multi-replica services — undefined. Every AD is locally satisfiable by a
narrow reading, but several *pairs* of ADs (or an AD plus an un-stated
assumption) leave two independent, fully-compliant builders free to pick
incompatible concrete shapes. Four of the findings below (F1–F4) are
structural: they will produce a build that runs but silently fails its own
success criteria (CAP-2 metrics never populate, CAP-5 faults hit the wrong or
no pod, checkout/orders never talk, or the Service the control-plane looks for
doesn't exist under that name). This gate should not pass without new/tightened
ADs for at least F1–F4.

---

## Findings

### F1 — Prometheus metric names/labels are never fixed, so CAP-2 can silently return nothing

**AD basis:** AD-4 (metricsmw increments "an offered counter" and "a served
counter"), AD-15 (units/windows), Capability map (CAP-2 lives in
`internal/controlplane/metricsquery`, i.e. PromQL against Prometheus).

**Scenario:** Developer A writes `internal/metricsmw` and picks:
```
http_requests_offered_total{service="catalog", route="/products"}
http_requests_served_total{service="catalog", route="/products"}
http_request_duration_seconds{service="catalog"}   // a Histogram
```
Developer B writes `internal/controlplane/metricsquery` independently (they
only have AD-4's English description, not A's code) and, reasonably, queries:
```
rate(cloudbench_offered_total{service_id="catalog"}[10s])
histogram_quantile(0.95, rate(cloudbench_offered_bucket{service_id="catalog"}[10s]))
```
Both fully satisfy AD-4's rule ("increments an offered counter... a served
counter") — the AD never names the metric, the label key (`service` vs
`service_id` vs `job`), or whether latency is a Histogram or a Summary
(`histogram_quantile` over `_bucket` series is structurally incompatible with
a Summary's `{quantile="0.5"}` series — one dev's choice makes the other dev's
query return an empty vector, not an error). Result: `get_metrics` returns
zeros/empty for every service, and CAP-2's success signal ("offered rate and
served throughput are never the same number") is unfalsifiable because both
are silently absent — a passing-looking build that has actually failed CAP-2.

**Also unresolved:** what counts as an "error" for the error-rate figure.
AD-4 defines *served* precisely (2xx/3xx only) and *offered* precisely (every
received request), but never defines the error counter. Is error = offered −
served (which would silently include client-cancelled requests that AD-4
explicitly excludes from "served" for a *different* reason)? Or a dedicated
4xx/5xx-only counter? Two devs building metricsmw vs. metricsquery could
reconcile offered/served/error three different, non-additive ways.

**Fix:** A new AD fixing (a) exact metric names, (b) the label key used for
service identity end-to-end (must match F4's Service-naming AD), (c) Histogram
vs Summary for latency, and (d) an explicit definition of "error" as a named
counter (not a derived subtraction).

---

### F2 — Fault's "target" is a Service name, but tc/netem attaches to one pod's netns: no AD says which pod, or how many, when replicas > 1

**AD basis:** AD-5 ("applied to a target pod's network namespace"), AD-6/AD-10
(services are independently scalable via `Lifecycle.scale`), Consistency
Convention ("target is always the Kubernetes Service name").

**Scenario:** `checkout` has been scaled to 3 replicas via `Lifecycle.scale`.
A calls `Fault.inject("checkout", "abort")`. Developer building `faultinject`
resolves "target" → pod by listing pods matching the Service's selector and
picking `pods[0]` from whatever order client-go's List call happens to return
(no explicit sort — list order is not guaranteed stable across calls).
Developer B, working from the same AD-5 text, instead reasonably reads
"a target pod" as "the target, expressed as a pod-per-replica fault" and
fans the debug container out to *every* pod backing the Service. Both comply
with AD-5's literal words ("applied to a target pod's network namespace ...
or an equivalent per-node helper" — plural application is arguably "an
equivalent helper"). The two implementations produce observably different
faults: implementation A corrupts ~33% of `checkout` traffic (whichever
replica kube-proxy round-robins a caller onto, made worse by AD-3's forced
short idle timeouts, which increase how often traffic actually redistributes
across the 3 pods), while implementation B corrupts 100%. Neither is
wrong per the spine text, so a benchmark run's fault-injection result is not
reproducible even by re-implementing to the same document.

**Compounds with `clear`:** CAP-5 success requires `clear` to "restore the
target to its exact pre-injection condition." If `inject` picked pod A (by
whatever tie-break) and, between inject and clear, a scale event or pod
eviction replaces pod A with pod A′, `clear("checkout")` has nothing to
target — a silent no-op that leaves a false "fault cleared" status while the
control-plane's own `status(target)` (also unspecified: per-pod list, or one
aggregate boolean?) has no defined shape to reveal the discrepancy either.

**Fix:** A new AD must state: whether `target` fault semantics are
all-replicas or single-replica; if single-replica, the deterministic
selection rule (e.g. lexicographically-lowest pod name at inject time,
recorded and re-used by `clear`/`status` regardless of subsequent scaling);
and the exact JSON shape of `status(target)` (list of per-pod fault records
vs. one aggregate).

---

### F3 — `checkout` → `orders` NATS contract (subject name, payload schema, delivery semantics, queue-group use) is entirely unspecified

**AD basis:** AD-9 ("NATS carries the checkout → orders message. No other
async link exists.")

**Scenario A (schema/subject clash):** the `checkout` developer picks subject
`orders.create` and payload
`{"order_id": "...", "items": [...], "total_cents": 1999}`;
the `orders` developer, building independently against the same AD-9 text (which
names no subject and no schema), subscribes to `checkout.order.created` and
expects `{"orderId": "...", "cart": [...], "amountCents": 1999}`. Both comply
with AD-9 to the letter ("NATS carries the message"). Nothing is ever
delivered — `orders`' Postgres never receives a row, and the failure is
silent (no error surfaces anywhere; NATS core pub/sub simply has no
subscriber on the wrong subject).

**Scenario B (duplicate-processing under scale — a genuine "conflicting
state-mutation path"):** `orders` is a domain service and is scalable via
`Lifecycle.scale("orders", N)` per AD-6/AD-10, exactly like the other three
services. If the `orders` developer subscribes with plain
`nc.Subscribe(subject, handler)` (no queue group), then scaling `orders` to
N>1 replicas means **every** replica receives and processes **every**
message — N-fold duplicate inserts into the single shared `orders` Postgres
instance (AD-8: one instance, so the duplication isn't even isolated per
replica, it collides in the same DB). If instead the developer used
`nc.QueueSubscribe(subject, "orders-workers", handler)`, scaling is safe.
AD-9 mandates the transport but is silent on subscription mode, so a
developer honoring AD-9 to the letter can produce a service that is
*correct at replica=1 and silently corrupts data the moment CAP-4's own
`scale` operation is exercised on `orders`* — i.e., two ADs (AD-9 and
AD-6/CAP-4's scaling contract) are individually satisfied while their
combination breaks data integrity.

**Scenario C (delivery guarantee mismatch):** `checkout` developer assumes
fire-and-forget core NATS is fine because "the message was published"; `orders`
developer assumes JetStream (durable stream + ack) because "orders must not
lose a sale." If only one side configures JetStream, publishes to a
non-existent stream either silently succeed as core-NATS (message dropped
if no live subscriber) or error depending on which side set up the stream —
another silent divergence when `orders` restarts (e.g., during a `cpu-stress`
fault injection killing it via OOM, or during a `scale` rollout).

**Fix:** A new AD must pin: exact subject name, exact JSON payload schema
(field names/types), whether JetStream (with stream/consumer/ack policy) or
core NATS is used, and — given AD-6 permits scaling `orders` — mandatory use
of a queue group / durable consumer with equivalent shared-work semantics.

---

### F4 — No AD pins the actual Kubernetes Service *name* that `service_id`/`target` must resolve to, and Helm's own naming defaults contradict the Consistency Convention

**AD basis:** Consistency Convention table ("`service_id` and Fault's `target`
are always the Kubernetes Service name of the domain service (`frontend`,
`catalog`, `checkout`, `orders`)"), AD-10 (single Helm chart, `helm.sh/helm/v4`
`pkg/action`).

**Scenario:** The engineer authoring `deploy/helm/cloudbench-benchmark`
scaffolds each service's Service/Deployment templates the conventional Helm
way, with names derived from the chart's `fullname` helper —
`{{ include "cloudbench-benchmark.fullname" . }}-catalog`, which (per Helm's
own generated-chart convention) resolves to something like
`cloudbench-benchmark-catalog` or `<release-name>-catalog` depending on
`nameOverride`/`fullnameOverride` values not fixed anywhere in the spine. This
chart author has followed AD-10 to the letter (a single Helm chart containing
all components) and produced a working, installable chart. Independently, the
engineer writing `internal/controlplane/faultinject` and `metricsquery` hard-codes
(per the Consistency Convention's literal reading) the bare strings
`"frontend"`, `"catalog"`, `"checkout"`, `"orders"` as both the pod-selector
lookup key and the PromQL `service` label value. At runtime, `client-go`'s
`Services("ns").Get(ctx, "catalog", ...)` 404s (AD-13 → the control-plane
correctly reports 404 for every request naming a real, running service) or,
worse, the label-selector fallback path silently matches zero pods. Both
builders satisfied their respective ADs; the two most fundamental identifiers
in the whole system — "what is this domain service called" — were never
pinned to one value by any AD, and Helm's own idiomatic defaults actively
push toward the wrong answer.

**Fix:** A new/tightened AD (extending AD-10 or the Consistency Convention)
must state that every domain-service Helm (sub)chart sets
`fullnameOverride: <service-name>` (or equivalent) so the rendered Service
object's `metadata.name` is *exactly* `frontend`/`catalog`/`checkout`/`orders`
with no release-name prefix — and that this is a chart-authoring MUST, not
an incidental outcome of copying `helm create` scaffolding.

---

### F5 — AD-10's chart component list omits Prometheus, but AD-1/AD-4/CAP-2 require it to already exist

**AD basis:** AD-10 ("a single Helm chart containing the control-plane, all
four domain services, both Postgres instances, Redis, and NATS" — Prometheus
is not in this list), vs. AD-1 ("only the control-plane... may call ...
Prometheus's query API"), AD-4 ("Every domain service ... exposes a `/metrics`
Prometheus scrape endpoint"), Structural Seed diagram (shows `PR[(Prometheus)]`
inside the same cluster, scraped from all four services), Capability map (CAP-2
governed by AD-4/AD-15, living in `metricsquery`, a PromQL adapter).

**Scenario:** The Lifecycle/Helm-chart developer, building strictly to AD-10's
enumerated component list, ships a chart that installs everything named in the
rule — and nothing named Prometheus, since it isn't named. `deploy()` succeeds,
`status()` reports all listed components healthy (per AD-10's own component
list), and CAP-4's success criteria are fully met. Meanwhile the
`metricsquery` developer, building strictly to AD-4 and the Capability map,
writes real PromQL against a Prometheus that AD-10 never promised to deploy.
CAP-2 (`get_metrics`, `get_resource_usage`) has no server to query — every
call either hangs, connection-refuses, or (if a Prometheus happens to be
pre-installed out-of-band by whoever runs `kind`/`k3d`, an assumption AD-11
never makes) works only in some environments and not others, non-reproducibly.
Neither developer violated their AD; the two ADs jointly leave the one
component both of them depend on unowned.

**Also unresolved even if Prometheus is added to the chart:** service
discovery/scrape-config mechanism — static `scrape_configs` vs.
`ServiceMonitor` CRDs (which require the separate prometheus-operator, not
just a `prometheus` binary) — determines whether the `job`/`service` labels
metricsquery needs (see F1) even exist on the resulting series.

**Fix:** Add Prometheus (and, if `ServiceMonitor`-based discovery is chosen,
prometheus-operator or its CRDs) explicitly to AD-10's chart component
enumeration, and pin the scrape-config mechanism so F1's label contract has
a deployment-time source of truth.

---

### F6 — Debug-container mechanism for Fault (AD-5) is a two-way "or" with no chosen RBAC/PSA owner

**AD basis:** AD-5 ("a privileged ephemeral debug container ... or an
equivalent per-node helper").

**Scenario:** The `faultinject` developer implements via Kubernetes' native
ephemeral-containers subresource (`kubectl debug`-style, attaching into the
target pod's network namespace via `--target`), which needs a ClusterRole
granting `pods/ephemeralcontainers` update plus a container image capable of
`NET_ADMIN`/`NET_RAW`. The Helm-chart/RBAC author, reading the same AD-5 text
and picking the other disjunct, provisions a privileged per-node DaemonSet
(hostPID/hostNetwork, `nsenter` into the target's netns) with a ClusterRole
for DaemonSet management and a namespace-level Pod Security Admission
exemption for `privileged` workloads — a completely different permission set
and a completely different admission-control posture. Whichever developer
wrote second discovers at runtime that the RBAC the chart grants doesn't
match the verbs `faultinject`'s client-go calls actually need, and/or that
the domain-services namespace's PSA `enforce` level (chosen by the chart
author, unaware faultinject needs `privileged`) rejects the debug container
outright. AD-5 permits both mechanisms, so neither developer is "wrong,"
but only one RBAC/PSA shape can be correct and AD-5 never says which.

**Fix:** AD-5 should commit to one mechanism (ephemeral containers *or*
DaemonSet helper, not "or"), and the chart's RBAC/PSA templates should be
listed as governed by that same AD so the two are authored against one
decision.

---

### F7 — No routing/envelope convention across the five HTTP interfaces (AD-2 fixes the transport, not the shape)

**AD basis:** AD-2 ("HTTP/1.1 JSON endpoints on the control-plane. No gRPC,
no CLI-only operations.").

**Scenario:** The developer building the Lifecycle port implements a
REST-ish scheme — `POST /lifecycle/scale {"service_id":"catalog","replicas":3}`,
`GET /lifecycle/status`. The developer building the Fault port, working from
the same AD-2 text, implements a single-endpoint RPC-style scheme —
`POST /fault {"operation":"inject","target":"catalog","fault_type":"latency"}`,
`POST /fault {"operation":"status","target":"catalog"}`. Both are "HTTP/1.1
JSON endpoints," so both comply with AD-2 to the letter. The two interfaces
are individually internally consistent (single owner each) so nothing
*breaks* at build time, but AD-2's own stated purpose — "keeps the surface
scriptable ... for a future Evaluator implementing against any conforming
benchmark" — is defeated: an Evaluator (or a human wiring up ad hoc scripts,
per the spec's own Success Signal) must learn five unrelated conventions
instead of one. Lower severity than F1–F5 because it doesn't break the
Reference Benchmark's own internal correctness, but it is exactly the kind
of two-owners-one-surface drift the lens is looking for, and it directly
undercuts AD-2's stated "Prevents."

**Fix:** Extend AD-2 (or add a new AD) with one routing convention — e.g.
one path per interface, one JSON body shape per operation (verb+noun paths
with a fixed request/response envelope), applied uniformly to all five ports.

---

### F8 — CAP-1 Metadata's YAML/JSON schema has no field-level shape, and no rule on whether datastores appear in the "service list"

**AD basis:** AD-12 (four content categories named in prose — service list,
dependency topology, declared SLO per service, declared resource
requirements — with no schema), spec CAP-1 ("dependency topology ... marked
database/cache links as such").

**Scenario:** Developer A authors `deploy/helm/metadata.yaml` as:
```yaml
services:
  - name: catalog
    depends_on:
      - {service: redis, kind: cache}
      - {service: postgres-catalog, kind: db}
    slo: {p99_ms: 200}
    resources: {cpu_m: 250, mem_mi: 256}
```
i.e. datastores are listed as first-class entries in the same `services`
array as the four domain services (each with its own SLO/resources block).
Developer B, building the Metadata HTTP handler independently against AD-12's
prose alone, assumes "service list" means only the four benchmarked domain
services (matching the Consistency Convention's `service_id` set and AD-6's
"exactly four domain services"), and writes a parser/response shape that
treats `catalog`'s dependency edges to redis/postgres as annotations on
`catalog`, not as independent list entries with their own SLO. Handed
developer A's YAML, developer B's parser either errors on unexpected
top-level list entries lacking a matching `service_id` semantics, or (worse)
silently exposes Redis/Postgres as queryable "services" through CAP-2's
`list_services()` — each with a nonsensical declared SLO — because AD-16
("no self-classification") never says whether a datastore counts as
something Metrics can report on at all. CAP-1's own success test
("topology references only services that exist in the service list") is
satisfiable under *either* reading, so it doesn't catch the mismatch.

**Fix:** Pin the YAML schema (exact keys, exact nesting) in AD-12 or an
appendix it points to, and state explicitly whether infrastructure
dependencies (Redis, Postgres, NATS) are service-list members or
edge-only annotations excluded from `list_services()`.

---

### F9 — `get_resource_usage`'s CPU/memory/replica-count source is unspecified, and the chart (AD-10) never provisions it

**AD basis:** AD-15 (units: millicores/MiB), Capability map (CAP-2 →
`metricsquery`, i.e. Prometheus-only per AD-1), AD-10's chart component list.

**Scenario:** Developer A (metricsquery) assumes CPU/memory come from
cAdvisor/kube-state-metrics series already available to any Prometheus
(`container_cpu_usage_seconds_total`, `kube_pod_container_resource_...`) and
writes PromQL against them; Developer B, deploying to `kind` per AD-11
(vanilla `kind` does **not** bundle `metrics-server` or `kube-state-metrics`,
unlike `k3d`, which is also named as a valid target), never adds those
exporters to the chart because AD-10's enumerated component list doesn't
mention them. `get_resource_usage` is well-formed and reachable but returns
no data on a `kind` cluster while appearing to work on `k3d` — an
environment-dependent silent failure of CAP-2's own success criterion
("get_resource_usage returns CPU, memory, and replica count"), never called
out as a difference between the two clusters AD-11 explicitly endorses as
interchangeable targets.

**Fix:** Add kube-state-metrics (and/or metrics-server, depending on the
PromQL chosen per F1) to AD-10's chart enumeration, or add a new AD naming
the exact resource-usage data source and confirming it is portable across
both `kind` and `k3d`.

---

### F10 — AD-13's "unreachable replica count" boundary and error-code vocabulary are undefined

**AD basis:** AD-13 (400 for "an unreachable replica count"; JSON body
`{"error":{"code":"...","message":"..."}}` with no enumerated `code` values).

**Scenario:** The Lifecycle-handler developer treats "unreachable" as
"negative or the request itself is malformed" and delegates everything else
to whatever `client-go`/the Kubernetes API server returns, propagating a raw
k8s API error (which could arrive as a 500-shaped internal error, e.g. if the
target namespace lacks quota for the requested replica count) rather than a
400 — silently violating AD-13's "No endpoint returns HTTP 200 on failure"
sibling rule only by accident, but definitely violating the 400 mapping.
Separately, two different handler authors invent different `code` strings for
conceptually identical failures (`"NOT_FOUND"` vs `"service_not_found"` vs
`"unknown_service_id"` for a bad `service_id` in Metrics vs. Fault vs.
Lifecycle) — each individually AD-13-compliant (AD-13 only constrains the
envelope's *shape*, not its vocabulary), but incompatible for any client
trying to branch on `code` across interfaces.

**Fix:** Enumerate the `code` vocabulary (or at least a shared taxonomy) in
AD-13, and define "unreachable replica count" concretely (e.g., negative,
zero when the Deployment forbids zero, or exceeding a documented cap) so all
five handlers map failures to codes/status the same way.

---

### F11 — Workload `set_rate`/`get_status` and Lifecycle `scale`/`status` JSON bodies are unspecified (lower severity — single-owner, but still a latent Evaluator-compatibility gap)

**AD basis:** AD-2 (transport only), CAP-3/CAP-4 (operation names only).

Both interfaces live entirely inside the control-plane with (presumably) one
owner per port, so this does not create a *build-time* incompatibility today.
But since AD-2's stated purpose is explicitly forward-looking ("for a future
Evaluator implementing against any conforming benchmark"), and nothing pins
`set_rate`'s body (`{"rate": 100}`? requests/sec across the whole system, or
per-connection?), `get_status`'s response fields, or `scale`'s body/response,
a second Reference-Benchmark-conformant implementation (which is the entire
point of "Standard" per SPEC.md's own Why section) is free to diverge here
exactly as in F1–F3. Recorded for completeness at lower severity because nothing
inside *this* codebase breaks from it today.

---

### F12 — Cache/DB write-path and readiness/health semantics for `status()` are unaddressed (minor)

- AD-7 pins the read path (Redis-before-Postgres) but says nothing about
  cache invalidation on writes to `catalog`'s own data — only a risk if
  `catalog` has a write path at all (unspecified by the spine).
- Lifecycle's `status()` "reflects real state" (CAP-4 success), but no AD
  says what "real" is sourced from: Kubernetes Pod phase (which can read
  `Running` while the app is not ready) vs. an app-level readiness endpoint
  domain services are never asked to expose (AD-4 only mandates `/metrics`).
  Two developers could reasonably wire `status()` to either source and get
  different answers for the same cluster state.

---

## Summary Table

| # | Seam | Severity | New/tightened AD needed |
|---|------|----------|---------------------------|
| F1 | Prometheus metric names/labels/histogram-vs-summary + "error" definition | Critical | Yes — extend AD-4 |
| F2 | Fault `target` → pod resolution under multi-replica services | Critical | Yes — extend AD-5 |
| F3 | NATS subject/schema/delivery-guarantee/queue-group for checkout→orders | Critical | Yes — extend AD-9 |
| F4 | Helm-rendered Service name vs. hardcoded bare `service_id`/`target` | Critical | Yes — extend AD-10/Convention |
| F5 | Prometheus itself missing from AD-10's chart component list | High | Yes — extend AD-10 |
| F6 | Ephemeral-container vs. DaemonSet fault mechanism + RBAC/PSA owner | High | Yes — tighten AD-5 |
| F7 | No shared HTTP routing/envelope convention across 5 ports | Medium | Yes — extend AD-2 |
| F8 | Metadata YAML schema + datastore-as-service ambiguity | Medium | Yes — extend AD-12 |
| F9 | CPU/memory/replica-count data source not provisioned, kind vs. k3d drift | Medium | Yes — extend AD-10 |
| F10 | AD-13 error-code vocabulary and "unreachable" boundary undefined | Low-Medium | Yes — extend AD-13 |
| F11 | Workload/Lifecycle JSON body shapes unpinned | Low (future-Evaluator risk) | Optional now |
| F12 | Cache invalidation + status() readiness source | Low | Optional now |
