---
name: 'CloudBench Reference Benchmark'
type: architecture-spine
purpose: build-substrate
altitude: feature
paradigm: 'Control-Plane / Data-Plane split (control-plane internally Ports & Adapters)'
scope: 'Reference Benchmark (Go) — implements SPEC-reference-benchmark''s five Standard interfaces'
status: final
created: '2026-09-15'
updated: '2026-10-26'
binds: [CAP-1, CAP-2, CAP-3, CAP-4, CAP-5]
sources: []
companions: [../../../specs/spec-reference-benchmark/SPEC.md]
---

# Architecture Spine — CloudBench Reference Benchmark

## Design Paradigm

**Control-Plane / Data-Plane split.** One Go binary (the control-plane) is the only component that implements the five Standard interfaces and the only component allowed to talk to the Kubernetes API, Helm, Prometheus, or tc/netem. Everything else (frontend, catalog, checkout, orders, and their datastores) is the data-plane: plain business-logic microservices carrying real traffic, instrumented for metrics but otherwise unaware they are being benchmarked.

Internally, the control-plane is **Ports & Adapters (hexagonal)**: one HTTP port per Standard interface (`api/metadata`, `api/metrics`, `api/workload`, `api/lifecycle`, `api/fault`), each backed by exactly one adapter to a concrete external system.

```mermaid
flowchart LR
    subgraph ControlPlane["Control Plane (Go binary)"]
        P1[Metadata port] --> A1[Static-YAML adapter]
        P2[Metrics port] --> A2[Prometheus adapter]
        P3[Workload port] --> A3[Load-gen adapter]
        P4[Lifecycle port] --> A4[Helm v4 adapter]
        P5[Fault port] --> A5[tc/netem adapter]
    end
    A1 -->|reads| CM[(Metadata ConfigMap)]
    A2 -->|PromQL| Prom[(Prometheus)]
    A3 -->|HTTP, short-lived conns| FE[frontend]
    A4 -->|client-go + Helm SDK| K8S[(Kubernetes API)]
    A5 -->|privileged debug pod| Targets[(domain pods)]
    FE --> CO[checkout]
    FE --> CAT[catalog]
    CO -->|NATS| ORD[orders]
    CAT --> REDIS[(Redis)]
    CAT --> PGCAT[(Postgres: catalog)]
    ORD --> PGORD[(Postgres: orders)]
```

## Invariants & Rules

### AD-1 — Control-plane / data-plane split

- **Binds:** all (CAP-1..CAP-5, all domain services)
- **Prevents:** control logic leaking into domain services (each independently reinventing how it reports itself), and domain services being unusable as plain benchmarking subjects.
- **Rule:** Only the control-plane binary may call the Kubernetes API, Helm, Prometheus's query API, or tc/netem. Domain services carry business logic plus passive metrics instrumentation (AD-4) only — no Metadata/Workload/Lifecycle/Fault code.

### AD-2 — Transport: HTTP + JSON

- **Binds:** CAP-1, CAP-2, CAP-3, CAP-4, CAP-5
- **Prevents:** per-endpoint protocol drift; keeps the surface scriptable for research use and for a future Evaluator implementing against any conforming benchmark.
- **Rule:** All five interfaces are exposed as HTTP/1.1 JSON endpoints on the control-plane. No gRPC, no CLI-only operations.
- **Bootstrap exception (2026-09-17, reconciling Stories 1.1/1.2/1.4):** `install()`, `deploy()`, and `teardown()` are CLI-only, never `serve`-exposed — each must run before or in a way that can't rely on a running, HTTP-reachable control-plane (bootstrapping the cluster, or deleting the very Deployment the handler would run in). This Rule's "no CLI-only operations" applies once the control-plane is deployed and reachable; `status()` remains HTTP-exposed via `serve` as originally stated.
- **`scale()` CLI-only-for-now exception (2026-09-19, reconciling Story 2.2, epic-2 retro Finding C):** `scale()` is safely re-invocable while `serve` is already running, unlike `install()`/`deploy()`/`teardown()` above — it was never bootstrap-constrained in the same structural sense. It shipped CLI-only anyway (Story 2.2), simply because HTTP exposure wasn't built in that story's scope, not because of a bootstrapping conflict. This is a scope deferral, not a structural exception like the one above: `deferred-work.md` tracks HTTP exposure as real, prioritizable future work (Epic 5's Story 5.3 is a concrete named consumer), and this Rule's "no CLI-only operations" is expected to eventually cover `scale()` too, once that work lands.

### AD-3 — Connection lifecycle

- **Binds:** the Workload adapter's client to `frontend`; every domain-service-to-domain-service HTTP call.
- **Prevents:** Kubernetes' `ClusterIP` load balancing (per-connection, not per-request) sticking all traffic to pre-scale-up pods, silently corrupting every capacity measurement taken after a scale event. Confirmed this affects gRPC identically (single multiplexed HTTP/2 connection) unless client-side LB is configured, so it is not a transport-specific problem AD-2 could dodge.
- **Rule:** Every `http.Client` on a high-rate hop (the workload generator's client to `frontend`, and `frontend`'s client to `catalog`/`checkout`) MUST bound each connection's lifetime to ≤5s (a connection is retired after the first request that finds it that old) and set `IdleConnTimeout` short (≤1s in this codebase), with an idle pool sized to the client's concurrency. A connection is only checked against its lifetime when a request picks it, so one idle in the pool can carry one more request; the transport's own idle timer bounds that, making the effective bound on a connection's age at the start of any request `lifetime + IdleConnTimeout` (≤2s here). No component may use `http.DefaultClient` unmodified.
- **Lifetime bound replaces idle-count bound (2026-09-22, Story 8 / SPEC-load-profile-driver CAP-8):** The original Rule's mechanism, `MaxIdleConnsPerHost` ≤2, is withdrawn; its purpose above is unchanged. Measured live at 3000 req/s, a pool of 2 forced nearly every request to dial a new TCP connection and each client pod exhausted its 28,232-port ephemeral range within ~20s (TIME_WAIT flat at ~27.7k on the generator's pod, ~56.4k on `frontend`'s two destinations), collapsing the whole path. Raising only the idle limit is not the fix either: after scaling `frontend` 1→3 under load, per-pod rates were 555/408/239 req/s (vs 368/448/387 with the old rule) because long-lived connections pin to the original pods. Kubernetes balances per connection, so what matters is how long a connection lives, not how many sit idle: connections are pooled (`MaxIdleConnsPerHost` sized to concurrency, `MaxIdleConns` unlimited) but each is retired once its age reaches the lifetime (1s in this codebase, within the ≤5s ceiling), so new pods receive traffic within about `lifetime + IdleConnTimeout` (≈2s) at roughly concurrency/lifetime dials per second instead of one per request. A shorter lifetime evens out which pod each of the few reused connections lands on (measured worst pod imbalance after a 1→3 scale at 1200 req/s: 6.9× at 5s, 2.3× at 1s); it is bounded below by port headroom, since dials per second must stay far under the ~470/s a pod can sustain. Implemented once in `internal/httpclient`, shared by the load generator's client and `frontend`'s downstream client. This amendment does not change the low-rate clients (`faultinject`'s fault-daemon client, `cmd/profile-runner`, `metricsquery`).
- **The `lifetime + IdleConnTimeout` bound holds under load, not for every request (2026-10-25, epic-7 retro A39):** the Rule above, and the Scale-down bullet below, state that bound (≤2s here) as the age of a connection at the start of *any* request. It is the right figure for the regime this rule exists for — under sustained load a pooled connection is idle for microseconds, so the transport's idle timer really does evict it — but the timer only evicts connections that are *idle*. A request that runs longer than `IdleConnTimeout` keeps its connection continuously busy, so the next request can pick it at `lifetime + that request's duration`, worst case `lifetime + the client Timeout` — about 6s for the generator (1s + 5s), past this Rule's own 5s ceiling, and it degrades precisely when the target is slow and a scale-up is most likely in flight. No mechanism change follows: a hard age cap at pick time was measured to fail real requests (about 1 in 20k closing at pick, 1 in 164k for a `CloseIdleConnections` sweep), so only the race-free idle timer is used. `internal/httpclient`'s `DefaultIdleConnTimeout` comment carries the full derivation.
- **Scale-down (2026-09-16, restated 2026-09-22):** This rule is symmetric by construction — a scaled-down pod's connections are replaced within the same window as a scale-up (connection lifetime plus `IdleConnTimeout`, ≤2s here). No separate rule needed; an in-flight request to a terminated pod fails and is retried like any other transient error.
- **Explicit connection creation rate limit (2026-10-26, epic-7 retro item 45):** Every client this Rule binds MUST enforce a cap on the rate at which it opens new connections as a limit of its own, and MUST NOT rely on `concurrency / lifetime` to keep that rate safe. The arithmetic it was relying on does not hold: `internal/controlplane/workloadgen` sizes `MaxIdleConnsPerHost` equal to `maxInFlightRequests` (1000, `workloadgen.go:182`) and `DefaultConnLifetime` is 1s, so at saturation the pool turns over at about 1000 dials/s, while `internal/httpclient`'s own comment (`httpclient.go:35`) asserts that figure is “far below the ~470/s a pod can sustain”. **Replica count gives no relief, and an earlier draft of this bullet wrongly claimed it did.** The ~470/s is the *client's* ephemeral-port budget **per destination** — 28,232 ports over a 60s `TIME_WAIT` with `tcp_tw_reuse` effectively off (`deferred-work.md:165`) — and the generator dials one `frontend` ClusterIP, so its port consumption does not divide by the number of backing pods; the project's own measurement counted 56.4k `TIME_WAIT` as 2 × 28,232, one budget per *Service*. The breach therefore holds at every replica count. `frontend`'s own downstream client is the larger breach and MUST be in scope: `cmd/frontend/main.go` sets `downstreamMaxIdleConnsPerHost = 1000` against two hosts, so ~2000 dials/s and ~4.3s of full turnover. **The ~470/s figure is arithmetic, not a measurement, and this AD does not treat it as one:** epic-7's retrospective lists settling whether it is a real constraint or an observation as an open question, in the one saturating regime the epic never measured. The cap's operative value is therefore a configured budget, recorded as provisional with the arithmetic that produced it, and MUST NOT be presented as measured until that live run exists. **Consequence, stated rather than hidden:** a cap below `concurrency / lifetime` means the pool cannot fully turn over within one lifetime, so under saturation a connection's effective age exceeds `ConnLifetime` and new pods receive traffic more slowly than the Rule's `lifetime + IdleConnTimeout` window implies (at 1000 pooled connections and a ~470/s cap, full turnover takes ~2.1s rather than 1s). Scale-out responsiveness is traded for port and dial-rate headroom; the achieved turnover window is measured and recorded, not assumed. That trade has a second cost this AD states rather than hides: a longer turnover worsens the per-pod rate imbalance AD-3 exists to limit (measured 6.9× at a 5s lifetime against 2.3× at 1s), and AD-24 makes per-pod measurements the sole authority on warm, so a looser turnover degrades the very signal that judgement reads. **Open item — what happens when the cap binds is not yet decided, and the choice is constrained on both sides:** blocking the dial adds latency that contaminates AD-24's p95 judgement, while failing the request raises error rate, which AD-25 forbids as a warm-up signal. No implementation may pick silently; the behaviour is settled before the cap ships. **Open item — and as of 2026-10-26 the mechanism itself is reopened, so a cap is one candidate rather than the settled answer.** Four stand, logged with their costs and catches in this run’s memlog: (a) the client-side rate limit described above; (b) the **server** closing connections instead of the client, so `TIME_WAIT` is paid by the side that sends the first FIN and the cost lands where it is cheap — a server socket is made unique by the remote address rather than by a scarce local port, so it tolerates orders of magnitude more of them — which is the only candidate that addresses the larger `frontend`→`catalog`/`checkout` breach; (c) **per-request client-side balancing in the generator**, reading EndpointSlices and choosing a pod per request, which gives each pod IP its own port budget, lets connections live long because respreading no longer depends on churning them, and would make bare per-pod served rate trustworthy enough to resolve the standing DRAKE AD-9 tension; or (d) a **standalone L7 proxy** Deployment — never a service-mesh sidecar, whose CPU would land inside the measured pod and corrupt AD-24’s served-rate-per-CPU, and which AD-5 already rejected as a hard dependency. Whichever lands, two constraints bind any proxying or balancing answer: the policy MUST be round-robin or random, never least-request or latency-aware, which would route around a warming pod and read warm-up backwards; and L7 retries MUST be off, since a retried `abort` fault (AD-14) lands on a healthy pod and disappears.

### AD-4 — Metrics instrumentation

- **Binds:** all domain services' HTTP handlers.
- **Prevents:** inconsistent or missing per-service latency/error-rate/offered-rate/served-throughput reporting; keeps AD-1 intact since this library carries no control logic.
- **Rule:** Every domain service imports the shared `metricsmw` middleware and exposes a `/metrics` Prometheus scrape endpoint using exactly these metric names (no per-service variation): `cloudbench_requests_offered_total` (Counter; labels `service`, `route`), `cloudbench_requests_served_total` (Counter; same labels; incremented only on 2xx/3xx — not 4xx/5xx, not a client timeout/cancellation), `cloudbench_request_duration_seconds` (**Histogram**, not Summary — required so PromQL `histogram_quantile` can compute AD-15's p50/p95/p99 cluster-wide across a service's replicas; same labels). "Offered" is incremented at that service's own inbound edge (per-boundary, not the global Workload drive rate). The control-plane's Metrics port reads these RED values only from Prometheus, never by calling a domain service directly; `get_resource_usage` is served separately per AD-17.
- **Histogram buckets (2026-09-16):** `cloudbench_request_duration_seconds` uses the Prometheus client library's default bucket boundaries (5ms–10s range) — sufficient resolution for the millisecond-scale SLOs declared in Metadata (AD-12), no custom tuning needed. **SUPERSEDED 2026-12-22 — see the note below; kept because the reasoning it records is the instructive part.**
- **Histogram buckets, revised (2026-12-22, Story 10.1 of `spec-calibration-records`):** `cloudbench_request_duration_seconds` now carries the default decade pattern **extended two decades down**, from a 5 ms floor to a 0.05 ms floor: `0.00005, 0.0001, 0.00025, 0.0005, 0.001, 0.0025` ahead of the eleven defaults, which are **all preserved** so a figure recorded under the old boundaries stays comparable at its own resolution. **What the 2026-09-16 decision got wrong was not the arithmetic but the quantity it reasoned about:** it sized the buckets against *the declared SLO* ("the millisecond-scale SLOs declared in Metadata (AD-12)") rather than against *the latency the services actually exhibit*. A histogram must resolve the observed distribution, because that is what a quantile is computed from; the declared threshold only says where to draw a line through it. Measured on the live kind cluster at the ratified 200 req/s reference load, reading `sum/count`, which carries no bucket quantization: catalog `GET /catalog/{id}` mean **0.1294 ms** (n=15,990), checkout `POST /checkout` mean **0.2340 ms** (n=16,808), frontend `POST /orders` mean **0.7965 ms** (n=18,445). Latency here is **sub-millisecond** — the lowest mean sits ~39× below the old floor — and every one of catalog's 12,199 observations fell in the first bucket, so `histogram_quantile` interpolated across `(0, 5 ms]` and returned ~4.75 ms whatever the service did. The consequence was not cosmetic: AD-25 derives the SLO threshold from this histogram's **normal range**, so a floor above the entire distribution blocked AD-29 step 2 and, behind it, steps 3 and 4, the capacity ladder, and Story 9.14 with the five Epic 9 stories that depend on it. Two measurements had recorded the symptom without it being filed as a defect — the 2026-10-27 calibration runs (94,594 of 94,597 observations in the first bucket; all four runtimes' p95 pinned to the edge, agreeing to three decimals because none was measured) and the 2026-12-14 conformance run (`p95_ms` 4.75 → 4.75 → 4.75 across an injected fault and its clear). **Cardinality**, measured rather than estimated on the same cluster and load: 12 `le` values × 3 (service, route) pairs = 36 of 62 total TSDB series; at 18 `le` values that becomes 54 of 80, **+29%**, against a Prometheus observed at 4m CPU / 31Mi, with `prometheus-config.yaml`'s ingestion allowlist already bounding what is kept. The series count is linear in boundaries × routes × scrape targets, so revisit this if route cardinality or the replica ceiling grows materially. `internal/scaleout/sampler.go`'s `quantileFromBucketDeltas` needed no change — it sorts whatever upper bounds the exposition carries — and `recorder_test.go` now pins both readings of one sub-millisecond distribution, 4.75 ms through the old boundaries against 0.25 ms through the new, so the pair demonstrates what the change bought instead of asserting the new figure alone.
- **Cold-start reads (2026-09-16):** `get_metrics` computed over less than a full 10s window (service just started or scaled) serves whatever samples exist in the window so far — `histogram_quantile`/`rate` degrade gracefully over a partial window — and reports zero values if literally no samples exist yet. No "insufficient data" error is returned.

### AD-5 — Fault mechanism

- **Binds:** CAP-5 (Fault port and adapter).
- **Prevents:** taking on a service mesh as a hard dependency for the whole benchmark just to get fault injection.
- **Rule:** A small privileged per-node DaemonSet (mirroring Chaos Mesh's `chaos-daemon` pattern) nsenters into a target pod's network namespace to apply the fault. `latency` and `packet-loss` use tc/netem; `abort` uses iptables DROP/REJECT rules. `cpu-stress` runs `stress-ng` in an ephemeral debug container sharing the target pod's PID namespace. No mesh sidecar is required for any domain service.

### AD-6 — Domain scope

- **Binds:** the set of domain services.
- **Prevents:** under-building (too few dependency types to exercise the Architecture Profile) or over-building relative to the existence-proof purpose.
- **Rule:** Exactly four domain services: `frontend` (sync HTTP, stateless) → `catalog` (sync HTTP, Redis + own Postgres) and `frontend` → `checkout` (sync HTTP) → `orders` (async via NATS, own Postgres). No service is added or removed without a new AD.

### AD-7 — Cache dependency

- **Binds:** `catalog`'s read path.
- **Prevents:** the reference benchmark reporting zero cache-backed services against the Standard's Architecture Profile.
- **Rule:** `catalog` checks Redis before its Postgres instance on every read.

### AD-8 — Database: one instance per owning service

- **Binds:** all persistent storage (`catalog`, `orders`).
- **Prevents:** a shared-DB shortcut that couples services and undermines the Data Realism Profile's "real DB, real queries" intent.
- **Rule:** `catalog` and `orders` each get their own PostgreSQL instance. No service queries another service's database directly.

### AD-9 — Async transport

- **Binds:** the `checkout` → `orders` link.
- **Prevents:** an incompatible messaging choice if the two services were built independently.
- **Rule:** NATS carries the `checkout` → `orders` message. No other async link exists in this topology (AD-6).

### AD-10 — Deploy mechanism

- **Binds:** CAP-4 (Lifecycle port and adapter).
- **Prevents:** a mix of ad hoc `kubectl apply` logic and chart-based packaging coexisting; avoids building new work against Helm v3, which is maintenance-only (bug fixes ended 2026-07, security fixes extended through 2027-02-10).
- **Rule:** The control-plane embeds `helm.sh/helm/v4`'s `pkg/action` package and installs/upgrades/uninstalls a single Helm chart containing the control-plane, all four domain services, both Postgres instances, Redis, NATS, **Prometheus, and metrics-server** (the observability stack CAP-2 depends on — AD-4, AD-17). `Lifecycle.scale` calls the same Helm-managed release's underlying Deployment object via client-go, not a separate untracked patch path. `install()` and `deploy()` are distinct, not aliases: `install()` idempotently prepares the cluster via client-go directly (namespace, secrets, PVCs, any prerequisite the chart's templates assume) and starts no workload; `deploy()` then runs the Helm release install/upgrade itself.
- **Ordering (2026-09-16):** `deploy()` checks that `install()`'s prerequisites exist before proceeding; if they don't, it returns AD-13's 400 envelope naming `install()` as the fix, rather than attempting a partial apply.
- **Concurrency (2026-09-16):** The control-plane holds an in-process lock per release. A second lifecycle-mutating call (`deploy`/`scale`/`teardown`) that arrives while one is already in flight is rejected with AD-13's 409 envelope rather than racing.
- **Upgrade failure (2026-09-16):** Helm's install/upgrade action runs with `--atomic`, so a repeat `deploy()` that fails partway automatically rolls back to the release's last successful state. `status()` then reports that pre-upgrade state, and `deploy()` can simply be retried.
- **Status states (2026-09-16):** `status()` before any `install()` has run reports the same well-formed "not deployed" state as before `deploy()` (no separate pre-install state). While a `deploy()`/`teardown()` operation is in flight, `status()` reports an explicit transitional value (`"deploying"` / `"tearing-down"`) distinct from running/not-deployed. `teardown()` removes both the Helm release's workload *and* `install()`'s namespace/secrets/PVCs, returning the cluster to its exact pre-`install()` state.

### AD-11 — Target environment

- **Binds:** Helm chart resource defaults, packaging assumptions.
- **Prevents:** over-tuning for a specific cloud provider before the Reference Benchmark itself is complete.
- **Rule:** The chart's default values target a local `kind`/`k3d` cluster. See Deferred for when this is revisited.

### AD-12 — Metadata format

- **Binds:** CAP-1 (Metadata port and adapter).
- **Prevents:** a live CRD/watch-loop the existence-proof scope doesn't need.
- **Rule:** Metadata (service list, dependency topology, declared SLO per service, declared resource requirements) is authored as a static YAML file in-repo, shipped as a ConfigMap by the Helm chart, and read once by the control-plane at startup.
- **Schema (2026-09-16):** One flat `services` list holds every node — the four domain services (each declaring `slo` and `resources`) and the datastores (`postgres-catalog`, `postgres-orders`, `redis`, `nats`; marked `kind: datastore`, no `slo`/`resources`). One flat `dependencies` list holds every edge, each `{from, to, kind}` with `kind` one of `sync`, `async`, `db`, `cache`. This makes CAP-1's success criterion ("topology references only services that exist in the service list") a literal, single-pass check: every `to` value resolves against `services`.

  ```yaml
  services:
    - name: frontend
      slo: {latency_p99_ms: 200, error_rate_max: 0.01}
      resources: {cpu_millicores: 250, memory_mib: 384}  # measured 2026-12-14, under an injected fault
    - name: catalog
      slo: {latency_p99_ms: 150, error_rate_max: 0.01}
      resources: {cpu_millicores: 250, memory_mib: 256}
    - name: checkout
      slo: {latency_p99_ms: 200, error_rate_max: 0.01}
      resources: {cpu_millicores: 250, memory_mib: 128}
    - name: orders
      slo: {latency_p99_ms: 300, error_rate_max: 0.01}
      resources: {cpu_millicores: 250, memory_mib: 256}
    - name: postgres-catalog
      kind: datastore
    - name: postgres-orders
      kind: datastore
    - name: redis
      kind: datastore
    - name: nats
      kind: datastore
  dependencies:
    - {from: frontend, to: catalog, kind: sync}
    - {from: frontend, to: checkout, kind: sync}
    - {from: checkout, to: orders, kind: async}
    - {from: catalog, to: redis, kind: cache}
    - {from: catalog, to: postgres-catalog, kind: db}
    - {from: orders, to: postgres-orders, kind: db}
  ```

  Units for `slo` fields match AD-15 (latency in ms, error rate as a 0–1 fraction) and for `resources` fields match AD-15/AD-17 (CPU in millicores, memory in MiB), so declared and measured values are directly comparable.

### AD-13 — Error semantics

- **Binds:** CAP-1, CAP-2, CAP-3, CAP-4, CAP-5 (every interface operation's failure path).
- **Prevents:** inconsistent per-endpoint error shapes that a future Evaluator would need special-casing to parse.
- **Rule:** Failures return the matching HTTP status code — 404 for an unknown `service_id`/`target`, 400 for an invalid/unsupported `fault_type` or an unreachable replica count — with a JSON body `{"error":{"code":"...","message":"..."}}`. No endpoint returns HTTP 200 on failure.
- **`scale()` to 0 (2026-09-16):** 0 is a valid replica count, not "unreachable" — it lets an operator simulate a hard-down dependency for resilience experiments without needing the Fault interface for that scenario. Only negative values and cluster-scheduling failures are 400/"unreachable".
- **Non-domain targets (2026-09-16):** `get_metrics`, `get_resource_usage`, `inject`, `clear`, and `status` all recognize only the four domain service names (`frontend`, `catalog`, `checkout`, `orders`) as valid `service_id`/`target` values. Any other name — a datastore (`postgres-catalog`, `postgres-orders`, `redis`, `nats`) or the control-plane itself — returns 404 on all five operations. This matches AD-6's fixed domain scope: nothing outside the four domain services emits RED metrics (AD-4), and ruling out the control-plane as a fault target removes a self-harm risk entirely.

### AD-14 — Fault taxonomy

- **Binds:** CAP-5 (`Fault.inject`'s accepted `fault_type` values).
- **Prevents:** an ad hoc or undocumented fault vocabulary.
- **Rule:** `fault_type` accepts exactly four values: `latency` (configurable delay via tc/netem), `abort` (drop/reset connections to the target), `packet-loss` (randomized loss via tc/netem), `cpu-stress` (CPU contention on the target). Any other value is a 400 (AD-13).

### AD-15 — Units and measurement windows

- **Binds:** CAP-2 (every numeric value `Metrics` returns).
- **Prevents:** two components reporting incomparable units/windows, silently breaking every downstream capacity number.
- **Rule:** Latency is p50/p95/p99 in milliseconds. Error rate, offered rate, and served throughput are each computed over the same rolling 10-second window, in requests/second. CPU is millicores; memory is MiB.

### AD-16 — No self-classification

- **Binds:** CAP-1 (Metadata port/adapter), CAP-2 (Metrics port/adapter).
- **Prevents:** health-classification logic (HEALTHY/DEGRADED/FAILED or any derived state label) creeping into the benchmark itself — that judgment belongs to the future Evaluator, reading the benchmark's raw declared and measured values.
- **Rule:** Metadata and Metrics responses carry only declared or measured values, never a derived state label. No component computes or exposes a health classification.

### AD-17 — Resource-usage data path

- **Binds:** CAP-2, specifically `get_resource_usage` (the rest of Metrics stays on AD-4's Prometheus path).
- **Prevents:** assuming Prometheus carries CPU/memory/replica-count data it never will unless `kube-state-metrics` is separately added.
- **Rule:** `get_resource_usage` is served by the control-plane's `k8sclient` adapter directly via client-go — CPU and memory from the Kubernetes metrics-server API (`metrics.k8s.io`), replica count from the Deployment/ReplicaSet spec. metrics-server is a chart prerequisite (AD-10).
- **Replica count (2026-09-16):** Reported as two distinct fields — `replicas_desired` (`.spec.replicas`) and `replicas_ready` (`.status.readyReplicas`) — rather than one number. A crash-looping or not-yet-scheduled pod set is now visible instead of masked behind the desired count alone.

### AD-18 — Fault target resolution and clear-safety under scaling

- **Binds:** CAP-5 (Fault port and adapter).
- **Prevents:** `inject` applying to an arbitrarily-chosen single pod vs. all replicas depending on who built it, and `clear` silently failing to fully reverse a fault after a scale event changed the pod set.
- **Rule:** `target` is always a Service name, never an individual pod. `inject()` fans out to every pod currently backing that Service at the moment of injection, and the control-plane records that exact pod set. `clear()` reverses the fault only on the recorded set — a recorded pod that no longer exists is a silent no-op, not an error. `status(target)` reports faults still active on any currently-existing pod from the recorded set.
- **Stacking (2026-09-16):** `inject()` on a target with an already-active fault is rejected with AD-13's 409 — the operator must `clear()` first. The model is one active fault per target at a time, matching `status(target)` reporting a single `fault_type`.
- **Zero-pod target (2026-09-16):** `inject()` on a target currently backing zero pods succeeds trivially, recording an empty pod set — consistent with the "snapshot at injection time" model. A pod that scales up after injection is not retroactively faulted.
- **Partial injection failure (2026-09-16):** If the fault DaemonSet applies successfully to some but not all of a target's recorded pods, the control-plane reverses whatever it did manage to apply before returning AD-13's failure response — all-or-nothing from the caller's perspective, with no partial-application state to track.
- **`clear()` on a fault-free target (2026-09-16):** No-op success, matching `status()`'s existing explicit empty-result case rather than being left undefined.
- **Pod restart in place — out of scope (2026-09-16):** If a recorded pod survives a fault but its container restarts in place (resetting its tc/netem/iptables state without the pod being evicted), the control-plane does not detect or re-apply the fault. Explicitly deferred — see Deferred section.

### AD-19 — NATS contract

- **Binds:** the `checkout` → `orders` link (AD-9).
- **Prevents:** mismatched subject/payload names silently dropping every message, N-fold duplicate order writes when `orders` has more than one replica, and order events being silently lost while `orders` is unavailable during a scale event (Epic 2) or fault injection (Epic 6) — exactly the conditions this benchmark is built to exercise.
- **Rule:** `checkout` publishes to subject `cloudbench.checkout.order-placed`. NATS runs with **JetStream enabled**, at-least-once delivery: a stream is bound to the subject, and `orders` subscribes via a **durable JetStream consumer** in queue-group mode named `orders-workers` (never a plain fan-out or core-NATS subscription), so scaling `orders` (AD-6) shares the queue instead of duplicate-processing every message into its Postgres instance (AD-8). `orders` acks a message only after its Postgres write succeeds; an unacked message is redelivered. `orders`' insert is therefore idempotent — `ON CONFLICT DO NOTHING` keyed on order ID — so a redelivery after a crash-before-ack never produces a duplicate row. Payload schema lives in Structural Seed. (Decided 2026-09-16 — resolves the ambiguity between core NATS's at-most-once delivery and this AD's own "durable" wording; JetStream is what makes "durable" true in the persistence sense.)

### AD-20 — Chart naming

- **Binds:** the Helm chart's Service templates (AD-10) and every place `service_id`/`target` is read or written.
- **Prevents:** a chart author using Helm's idiomatic `{{ include "chart.fullname" }}` prefixing while control-plane code hardcodes bare names, causing every Metrics/Fault lookup to silently 404 or match zero pods.
- **Rule:** The chart pins literal Kubernetes Service names — `frontend`, `catalog`, `checkout`, `orders`, `control-plane`, `postgres-catalog`, `postgres-orders`, `redis`, `nats` — with Helm's default fullname/release-name prefixing disabled for these Services. `service_id` and `target` values are always these exact literal names.

### AD-21 — Local image build and load

- **Binds:** the build/deploy pipeline's image handling.
- **Prevents:** container image build/registry/tagging strategy being left fully undecided — a real cross-story divergence point.
- **Rule:** Each of the 5 Go binaries builds to an image tagged `cloudbench/<service>:dev` and loads into the target cluster via `kind load docker-image` / `k3d image import`. No registry is used while AD-11 targets a local cluster.
- **Extended to three non-Go calibration images (2026-10-27, SPEC-autoscaler-readiness Story 6):** the Java, Node and Python ports of `catalog` live outside the production path in `Benchmark/calibration/catalog-{java,node,python}/`, each with its own Dockerfile and build context rather than the shared `SERVICE`-arg one, and each builds to `cloudbench/catalog-<runtime>:dev` and loads into the local cluster by the same registry-free `kind load docker-image` / `k3d image import` path (`make build-calibration-images`, `make load-calibration-images-kind`/`-k3d`); they are deployed only by overriding `catalog.image.repository` on the shipped chart, so no ported image can reach a default install.

### AD-22 — Metadata validation (2026-09-16)

- **Binds:** CAP-1 (Metadata port and adapter) — the control-plane's startup validation of the YAML declared in AD-12.
- **Prevents:** the control-plane starting up and silently serving an incomplete or self-contradictory Metadata declaration.
- **Rule:** At startup, the control-plane fails fast with a clear error (does not start serving) if any of: a `services` entry is missing a required field for its kind (`slo`+`resources` for a domain service; nothing extra required for `kind: datastore`); two `services` entries share a name; a `dependencies` entry's `from`/`to` does not resolve to a declared `services` name; or the subgraph of `sync`/`async` edges (not `db`/`cache`, which are terminal and cannot participate in a call-graph cycle) contains a cycle.
- **Rule 4 permits a declared cycle and reports it, instead of refusing to start (2026-12-16):** A cycle in the `sync`/`async` subgraph is no longer a validation failure. Rules 1-3 are unchanged and still fail fast; `db`/`cache` edges remain terminal; the cycle is still detected, and is now logged at startup as a structural observation naming the path it walks. **Reject invalid metadata, not undesirable architectures** is the line this draws, and rule 4 was on the wrong side of it: rules 1-3 each catch a declaration that *cannot be true* (a name cannot be two services, an edge cannot point at a service that was never declared, a domain service cannot have no declared SLO), whereas a cycle is a declaration that is perfectly capable of being true. It describes a real shape a real system can have. This decision's own **Prevents** clause - "serving an incomplete or self-contradictory Metadata declaration" - never reached it, because a cyclic declaration is neither.
  - Three things were checked before relaxing it, and none of them held the rule up. The Standard never required acyclicity: `acyclic`, `DAG` and `cycle` appear nowhere in [the locked definition v3](../../../../docs/00-locked-definition-v3.md) or [the Standard](../../../../docs/01-standard.md), so this was one implementation enforcing a constraint the specification does not state. The Evaluator cannot have required it, being unstarted and out of scope per SPEC.md's non-goals - so the restriction was never serving a capacity-testing algorithm. And no shipped code depended on it: nothing reads `Metadata.Dependencies` except `Validate` itself, with no topological sort or depth computation anywhere in the module.
  - The cost of keeping it was a class of experiment the benchmark could not represent. Comparing fault propagation, latency or scalability between a cyclic and an acyclic topology is a legitimate subject of study, and refusing the declaration made the cyclic arm of that comparison undeclarable - the benchmark could still be *built* that way, but could not honestly *say* so, which defeats Metadata's purpose as the declared ground truth measured behaviour is read against.
  - **A self-loop (`A -> A`) is permitted on the same reasoning, reversing this spine's earlier instinct to keep it rejected.** An async self-edge is how a service that re-enqueues its own work declares itself, so a self-loop is indistinguishable from a legitimate declaration and cannot be called invalid metadata. It is also the likeliest copy-paste error in a dependency list, which is an argument for making the startup log prominent, not for refusing to start.
  - **Not changed, and deliberately:** nothing here computes dependency depth, critical paths or a strongly-connected-component condensation. Those are Layer 2 Architecture Profile metrics, v3 defines neither, and v3 is silent on cycles - so defining them would add a requirement the locked definition does not state. The question is registered as [Open Decision B13](../../../../docs/04-open-decisions.md) and needs a v4, not an edit to a derived document. The startup log therefore reports *a* cycle and its path, not an enumeration of every cyclic component; a complete enumeration belongs with the definitions, not ahead of them.
  - **Consequence accepted:** a benchmark author who declares a cycle by mistake now starts successfully and has to read the log to find out. That is the price of not conflating a typo with an architecture, and it is the same price rules 1-3 do not pay, because they can tell the difference.

### AD-23 — Workload operation semantics (2026-09-16)

- **Binds:** CAP-3 (Workload port and adapter).
- **Prevents:** `start()`/`stop()`/`set_rate()` behaving inconsistently at their boundaries (already-running, already-stopped, invalid rate) or gaining an implicit dependency on Lifecycle state that AD-1's port/adapter split doesn't otherwise have.
- **Rule:** `start()` performs no precondition check against Lifecycle state — it does not verify `frontend` is deployed. If `frontend` doesn't exist, the generator's requests simply fail or time out, and since `metricsmw` (AD-4) runs inside `frontend`, the offered rate it would report is zero; `get_status()` still correctly reports `"running"` (the generator process is running, independent of whether its target exists). `start()` while already running is idempotent — no duplicate generator. `stop()` while already stopped is likewise idempotent. `set_rate(rate)` rejects `rate <= 0` with AD-13's 400 (use `stop()` for zero); no upper bound is imposed by the API itself — capping it would work against the benchmark's purpose of testing services past their capacity.
- **Achieved rate is bounded even though the accepted rate is not (2026-10-25, reconciling Stories 7.1/7.4/7.7, epic-7 retro A2):** The Rule above still holds literally — `set_rate` accepts and reports every `rate > 0` and no API-level cap was added — but the *achieved* offered rate now has a real ceiling, and no single story owned recording it. Story 7.1 added `maxInFlightRequests = 1000` (`internal/controlplane/workloadgen/workloadgen.go:74`), a semaphore bounding the generator's own concurrent in-flight requests; Story 7.7's clock-based pacer then caps each wake-up's batch at that capacity and **drops** the remainder rather than queueing it (`workloadgen.go:571-574`), which is what keeps the pacer open-loop. Achieved rate therefore saturates at roughly `maxInFlightRequests` / per-request latency, regardless of the rate configured. This is observable rather than silent: Story 7.4 split the generator's reporting into `TargetRate()` (what was asked) and `AchievedRate()` (what was actually sent), returned as one snapshot by `Status()` and exposed on `get_status` as `target_rate`/`achieved_rate`, so a caller tells "the target is slow" apart from "the generator is the bottleneck" by comparing the two. Two consequences are tracked, not settled, in the epic-7 retrospective: the bound is a package `var` with no flag, env var or Helm value, so an operator cannot move the ceiling without a rebuild (retro item 50), and it is allocated per Start/Stop generation rather than process-wide (retro item 57).
- **The in-flight bound is generator-wide, not per generation (2026-10-26, epic-7 retro item 57):** The bound MUST be one limit shared across every `start()`/`stop()` generation for the life of the process, not a fresh allowance allocated per generation. Today `inFlightCapacity()` is read once in `New` and each generation builds its own semaphore from it (`workloadgen.go:102-105, 205`), so N rapid start/stop cycles against a target that never answers leave up to N × the bound in live `fireRequest` goroutines — on an endpoint that carries no authentication. A shared limit makes the ceiling a property of the process, so a caller cannot multiply it by cycling the port. This matters more with AD-25's optional request-time knob, because a deliberately slowed target is exactly what holds those requests open long enough to accumulate. **This reverses a deliberate, documented decision, and the reason it was made still holds:** `workloadgen.go`'s `Start` explains that `inFlight` is allocated fresh per generation precisely because `Stop()` never waits for outstanding `fireRequest` goroutines, so a single shared channel lets a fresh `Start()` inherit a partially or fully occupied semaphore — firing near-zero requests for up to the request timeout while `get_status` reports `running` with `achieved_rate: 0`, which a caller reads as target slowness rather than generator starvation. The process-wide ceiling is required regardless; **the form that delivers it without reintroducing that failure is an open item** — the candidates are a shared ceiling plus a `Stop()` that cancels its own generation's in-flight requests so slots free promptly, a shared ceiling with explicit drop-rather-than-block semantics and the degradation documented, or a per-generation semaphore under a cap on concurrently live generations. Whichever lands must keep AD-23's existing guarantees: `start()` idempotent, the pacer dropping rather than queueing, and `Stop()`'s “no new requests after it returns”.

### AD-24 — Pod warm-up stages and who decides them (2026-10-26)

- **Binds:** SPEC-autoscaler-readiness CAP-2 (the warm-up dial's logs), CAP-3 (the scale-out delay tool and its report), CAP-4 (episode reset to a warm baseline), and every consumer of a pod's warm-up state, including DRAKE.
- **Prevents:** two definitions of “warm” coexisting — the dial's self-declared end-of-table and the tool's measured judgement — so the Ready-to-warmed gap, the episode-reset precondition and an external policy's state each silently mean something different; and a second stage vocabulary growing beside the one DRAKE AD-9 already models.
- **Rule:** There is one stage vocabulary, shared with DRAKE AD-9 and defined by meaning only, never by detection mechanism: **pending** (pod exists but has not yet been scheduled onto a node), **starting** (scheduled but not yet Ready), **ready-warming** (Ready but has not reached its normal serving capacity), **warm** (has reached its normal serving capacity). **Measurement is the sole authority** on which stage a pod is in. `pending` and `starting` are read from the Kubernetes API; `ready-warming` versus `warm` is decided by CAP-3's measured judgement — the pod's own p95 latency and served-rate-per-CPU against the median warm pod, under configurable thresholds, with the raw per-pod series retained so thresholds can be re-applied offline. The warm-up dial (AD-25) is never the authority on any stage: readiness is never gated on warm-up, so a dialled pod is Ready from its first instant and the dial's entire life sits inside `ready-warming`, emitting one transition to `warm`. That transition is a **declared marker** the report overlays against the measured curve and validates, never a substitute for it — and it does not exist at all when the dial is off, which is its state during real autoscaler runs. The dial's own finer detail (startup delay, ramp, each table point crossed) is sub-detail carried alongside the stage and the current capacity factor, not a stage of its own. **The comparison has a base case, which is not optional:** “the median warm pod” is undefined when no pod is warm — a release starting cold, a scale from zero, an episode reset (CAP-4), or CAP-8's single-pod calibration — so the judgement takes a **supplied warm baseline** (a recorded p95 and served-rate-per-CPU from a prior run, carried in the same threshold artifact, **together with the per-pod offered rate those figures were measured at** — added 2026-10-30 by Story 8.9 as `warmBaseline.recordedAtPerPodRate`, required and validated, because the baseline is load-specific and that has to be machine-checkable rather than merely recorded in prose: served-rate-per-CPU is not independent of a pod's own load, so an already-warm pod reads 2.2% to 15.8% below a single-pod baseline once it shares the offered rate, and a consumer that compares against it without matching the load measures a noise excursion rather than a warm pod; the artifact's free-text `recordedFrom` must never be parsed for that figure) and falls back to it whenever fewer than two warm pods exist. A consumer that cannot match the baseline's recorded load **refuses** rather than stretching it: CAP-4's reset does exactly that below two already-Ready pods. Without it one author's tool hangs forever waiting for a median and another's declares warm at t=0. The judgement has exactly **one implementation**, shared by CAP-3's tool and CAP-4's reset rather than written twice, reading one threshold artifact; and because a measured judgement can oscillate, the transition to `warm` is **latched for the pod's lifetime** — a pod that has been judged warm does not revert to `ready-warming` on a noisy sample. The stage is carried on the wire and in logs as the field `stage`, spelled exactly `pending` / `starting` / `ready-warming` / `warm`, with a declared marker from the dial distinguished from a measured judgement by its own field rather than by a second enum. No component introduces a fifth stage, and no component derives a health classification from a stage (AD-16). **Open item — closed 2026-10-27 (SPEC-autoscaler-readiness Story 5/8.5, pending that story's own review).** Per-pod served-rate-per-CPU now has a data path, and it is not the one this clause assumed. `resourceusage.go` still sums CPU across every pod and is deliberately left alone: metrics-server resolves at ~15s, too coarse for served-rate-per-CPU to move during a short ramp. Instead `internal/scaleout` scrapes each pod directly through the apiserver's pod-proxy subresource and reads `process_cpu_seconds_total`, which client_golang's default process collector already exposes on every service's `/metrics` (`promhttp.Handler()` serves the default registry). That series is **not** reachable through Prometheus: the chart's ingestion allowlist keeps only the three `cloudbench_*` series, by design. Two consequences worth stating here rather than rediscovering: per-pod p95 also needed a new path, because `metricsquery.quantileQuery` sums by `(le)` and drops the pod label by construction; and the judgement itself lives in `internal/warmjudge`, which is the single shared implementation this Rule requires and the one CAP-4's reset must call rather than re-deriving.

### AD-25 — Warm-up cost model (2026-10-26)

- **Binds:** SPEC-autoscaler-readiness CAP-2 (the dial itself), CAP-8 (named presets calibrated per runtime), and CAP-3's dial-versus-measured overlay.
- **Prevents:** a slowdown mechanism that moves the wrong signal — one lowering served rate and CPU together, or raising latency at no cost — so a cold pod reads as warm to both AD-24's measured judgement and DRAKE AD-9's per-pod-served-rate detection; and per-service variation in what a capacity factor means, which would make one preset uncomparable with another.
- **Rule:** The dial's cost is a **capacity factor** interpolated from a table of points — seconds since start and/or requests handled against a capacity fraction in `(0, 1]` — never a formula, with the last point necessarily `1`. Where both axes are configured the factor is the lower of the two, so a pod is only as warm as its less-advanced axis — and because the request-count axis advances only while traffic arrives, **the last-point rule alone does not guarantee convergence under both axes**: a pod that stops receiving requests holds its request-axis factor indefinitely. Convergence is therefore guaranteed by the time axis alone, which MUST be configured whenever the request axis is, and the request axis may only ever lower the factor below what the time axis has already reached. A declared `warm` under AD-24 requires both axes complete. **Extra CPU cost per request is the mandatory primary mechanism:** it is the only candidate that lowers served rate and raises CPU use at once, so served-rate-per-CPU falls (AD-24's judgement) and bare per-pod served rate falls with it (what DRAKE AD-9 actually reads — a signal this project's own constraints call unreliable on its own, since AD-3's connection balancing splits traffic unevenly, and one that AD-3's 2026-10-26 turnover trade-off makes noisier still; that tension is DRAKE's to resolve, not this spine's, but no CloudBench component may rely on bare per-pod rate as a warmed signal). That cost is derived from the pod's own measurement (an EWMA of the inner handler's duration, excluding the dial's own burn) rather than from a configured capacity figure, so no throughput constant is invented. An optional **startup CPU burn** (a one-off cost before serving begins, bounded by AD-26) and an optional **extra request-time** knob may be configured alongside it — the latter representing cold-start costs that are waiting rather than working (cold connection pools, cold caches, lazily fetched resources). The request-time knob MUST NOT be the only knob imposing cost, and that condition is **checkable, not merely stated**: a configuration carrying a request-time ramp whose per-request CPU table has no point below `1` is rejected, because such a table is a legal no-op that satisfies the letter while leaving served-rate-per-CPU rising — the precise outcome this AD exists to prevent. The check is enforced twice, at render time by the chart's guard template (AD-26) and at load time by the service's strict loader, so neither a hand-written ConfigMap nor a chart value can get past it. The dial never changes a status code — it never rejects, sheds or queues to failure — so error rate is never a warm-up signal. The dial sits inside `metricsmw` so its cost is measured (AD-4, whose metric names, labels and counter semantics are unchanged), and probe and scrape routes never pass through it. Every value comes from Helm configuration; no preset ships before the runs that produced it are recorded (CAP-8). With the dial off, the request path and the rendered manifests are byte-for-byte today's.

### AD-26 — Warm-up safety bounds are per-service and probe-derived (2026-10-26)

- **Binds:** the Helm chart's warm-up guards (SPEC-autoscaler-readiness CAP-2) and every service that can carry a dial.
- **Prevents:** a warm-up setting turning into an unreachable pod with no error anywhere near the cause — a startup CPU burn runs to completion **before** the pod's HTTP server starts (corrected 2026-10-27 when the burn landed, SPEC-autoscaler-readiness Story 11/8.11), so a burning pod answers nothing at all: a probe connection sits unanswered in the accept backlog, readiness failure silently drops the pod from its Service's endpoints and stops the traffic the warm-up measurement needs, and liveness failure restarts a pod that was only ever warming. An earlier draft of this clause described the alternative — a concurrent burn starving the pod's own `/healthz` through CPU throttling — which can only happen once the server is already up, and is not the mechanism that shipped; a blocking burn was chosen for determinism, since its wall clock is then exactly `burn ÷ limit` and this Rule's arithmetic is therefore exact. Also prevents one shared guard constant being wrong for two of the three dialled services.
- **Rule:** **Scoped to the startup burn (clarified 2026-10-26, SPEC-autoscaler-readiness Story 4).** The render-time MUST below binds any warm-up setting that consumes CPU **before serving begins** -- today that is the startup burn alone. It does **not** reach the per-request CPU cost, and an earlier draft reading "before or during serving" implied a bound this spine cannot specify: what a per-request cost costs depends on the offered rate, which the chart cannot see, so there is no probe-derived figure to compare it against. That leaves the per-request cost with **no numeric ceiling at all** -- `capacity` is bounded only to `(0, 1]`, and `capacity: 1e-6` asks for ~1e6x a request's warm duration -- which is a real, currently unowned exposure rather than a thing this AD covers: it is recorded in `_bmad-output/implementation-artifacts/deferred-work.md` with a preferred fix, and **no story owns it**. An earlier draft of this Rule assigned it to the startup-burn story (8.11) alongside the guard below; that is withdrawn (2026-10-27). Story 8.11 implemented the guard below and the burn it bounds (landed 2026-10-27, pending that story's own review), and the per-request ceiling was split off at that story's own token gate as separate work on a separate code path -- `extraCost`/`axis.validate` in `internal/warmup`, not the chart -- which this Rule itself explains the chart cannot derive a bound for. The shipped per-request dial's only protection is that its burn and wait stop on request-context cancellation. The MUST itself: any warm-up setting that can consume CPU before serving begins MUST be bounded at render time against **that service's own rendered probe fields**, taking the **tighter of its liveness and readiness budgets** — `initialDelaySeconds` plus (`failureThreshold` − 1) × `periodSeconds` — and never against a shared constant or a figure typed into the guard. **The deadline is a one-period-wide range, and the guard MUST take its lower end:** the kubelet's prober ticker runs independently of `initialDelaySeconds` and Failure is recorded on the `failureThreshold`-th consecutive failure, so a restart lands somewhere in `initialDelay + (failureThreshold − 1) × period` to `initialDelay + failureThreshold × period`; for a crash-loop guard the error direction matters, so the earlier bound governs. The budgets differ per probe, and for the three dialled services the governing one turns out to be the same: **~12s for all three** (corrected 2026-10-26 during SPEC-autoscaler-readiness Story 4; an earlier draft of this Rule presented `catalog` and `checkout` as governed by their 85s liveness, which this Rule's own tighter-of-two test does not select). `frontend` renders liveness `initialDelaySeconds: 5`, `periodSeconds: 10` (**25s**) and readiness `initialDelaySeconds: 2`, `periodSeconds: 5` (**12s**). `catalog` and `checkout` render liveness `initialDelaySeconds: 65` with `failureThreshold: 3` (**85s**, matching `catalog-deployment.yaml`'s own “65s + 2*10s = 85s of runway”, sized past `catalog`'s Postgres prepare-and-seed retry chain and `checkout`'s NATS/JetStream wait respectively) — but they render **the same readiness probe as `frontend`**, `initialDelaySeconds: 2` / `periodSeconds: 5`, so their readiness budget is **12s** too, and that is the tighter of the two. Readiness is also the budget that matters for the same reason it does on `frontend`: a warming pod that fails readiness leaves the Service endpoints and stops receiving the traffic the warm-up measurement needs, so a guard that spent the 85s liveness runway would be 73s looser than the real bound and would starve the measurement rather than crash-loop the pod. The generous liveness figure buys the startup retry chains their runway; it does not buy a warm-up setting anything. Because none of the three dialled services' readiness probes renders `failureThreshold` today, nor does `frontend`'s liveness probe, the chart MUST render that field explicitly on every probe a guard reads, so “computed from the chart” stays literally true and no author supplies Kubernetes' default from memory. The burn's configured value is **CPU-seconds, which the container's CPU limit converts to wall-clock before the probe sees it** (at a 250m limit, 1 CPU-second costs ~4s of wall clock), so the guard MUST compare budget against burn ÷ the rendered CPU limit, not against the raw figure. That divisor is right in form but needs **one cap**: a burn is a single goroutine, so it cannot accrue more than one CPU-second per wall-clock second however many cores the limit allows, and the guard MUST therefore cap the divisor at one core -- dividing by a raw limit above one core models less wall clock than really elapses, which is the inverted-safety direction (`limits.cpu: 2` with a 20s burn would model 10s and really block ~20s). It is also only exact against a burn that is **metered in consumed CPU time**: a wall-clock-bounded loop handed the same figure spends that figure of wall clock whatever the limit, which under-rejects above one core (dividing by 2 models half the wall clock that actually elapses) and over-rejects below it. Any implementation of the burn MUST therefore meter itself against the process's own consumed CPU time, not against a wall-clock deadline (added 2026-10-27; Story 8.11's first implementation metered wall clock and was reverted for exactly this). All such guards live in one named template so near-identical copies cannot drift, every guard message names the file holding it (Helm attributes a `fail` to whichever template was rendering), and a chart test pins each guard's bound to the probe fields the same chart renders. This is the third instance of the startup-step-versus-liveness-probe race this project has hit (Epic 2 Finding A, Epic 3 Finding A); the bound is computed from the chart, not asserted.


## Consistency Conventions

| Concern | Convention |
| --- | --- |
| Naming (entities, files, interfaces, events) | `service_id` and Fault's `target` are always the literal Kubernetes Service name of the domain service (`frontend`, `catalog`, `checkout`, `orders`) — no separate ID scheme, no Helm fullname prefixing (AD-20). Lifecycle uses `deploy`/`teardown`, never `start`/`stop` (reserved for Workload's traffic control — docs/01-standard.md §3.4). NATS subject: `cloudbench.checkout.order-placed` (AD-19). |
| Data & formats (ids, dates, error shapes, envelopes) | Timestamps are RFC3339 UTC. Error envelope per AD-13. Numeric units/windows per AD-15. |
| State & cross-cutting (mutation, errors, logging, config, auth) | Each service owns its own datastore (AD-8) — no cross-service DB access. Structured JSON logs to stdout; a pod's warm-up stage transitions (AD-24) are logged this way, carrying the stage, the capacity factor and the pod name. Configuration comes from command-line flags, from YAML mounted into the pod and selected by one of those flags (a warm-up table per AD-25, a load profile for `cmd/profile-runner`), and from the static Metadata ConfigMap, which the control-plane reads through the Kubernetes API (`k8sclient.LoadMetadata`, AD-12) rather than from a mount; all of it is rendered by the Helm chart. Environment variables carry secrets, never tuning values. No component reads a tuning value from any other source. |

## Stack

| Name | Version |
| --- | --- |
| Go | 1.27.1 |
| Kubernetes (target: kind/k3d) | 1.37.x |
| k8s.io/client-go | v0.37.x |
| helm.sh/helm/v4 (pkg/action) | v4.3.0 |
| github.com/prometheus/client_golang | v1.24.1 |
| github.com/redis/go-redis/v9 | v9.22.0 |
| github.com/jackc/pgx/v5 | v5.11.0 (requires Go 1.25+, PostgreSQL 14+) |
| PostgreSQL | 18.6 |
| Redis | 8.10-compatible |
| NATS server | 2.14.6 (JetStream enabled — AD-19) |
| github.com/nats-io/nats.go | v1.53.1 |
| kubernetes-sigs/metrics-server | v0.9.0 |
| Prometheus | v3.14.0 |

## Structural Seed

```mermaid
flowchart TB
    subgraph Cluster["kind / k3d cluster"]
        subgraph CP["control-plane Deployment"]
            CPBin[control-plane binary]
        end
        subgraph Data["domain services"]
            FE[frontend]
            CAT[catalog]
            CHK[checkout]
            ORD[orders]
        end
        PG1[(Postgres: catalog)]
        PG2[(Postgres: orders)]
        RD[(Redis)]
        NT[(NATS)]
        PR[(Prometheus)]
    end
    Researcher["researcher / script (pre-Evaluator)"] -->|HTTP| CPBin
    CPBin -->|Helm v4 install/scale/teardown| Cluster
    CPBin -->|PromQL| PR
    CPBin -->|tc/netem via debug pod| FE & CAT & CHK & ORD
    FE --> CAT
    FE --> CHK
    CHK -->|NATS| ORD
    CAT --> RD
    CAT --> PG1
    ORD --> PG2
    PR -.scrapes /metrics.-> FE & CAT & CHK & ORD
```

```text
Benchmark/
  cmd/
    control-plane/        # main.go — wires the 5 HTTP ports to their adapters
    frontend/
    catalog/
    checkout/
    orders/
    fault-daemon/         # privileged per-node DaemonSet: nsenter+tc/netem+iptables applier, no K8s API access (AD-1, AD-5, AD-14)
    profile-runner/       # operator-facing load-profile driver, a pure Workload-API client (SPEC-load-profile-driver)
  internal/
    controlplane/
      api/                 # HTTP handlers: metadata, metrics, workload, lifecycle, fault
      k8sclient/           # client-go + Helm v4 adapter (AD-10)
      metricsquery/        # Prometheus query adapter (AD-4)
      faultinject/         # tc/netem adapter (AD-5, AD-14)
      workloadgen/         # load generator, connection-recycling client (AD-3)
    domain/
      frontend/
      catalog/
      checkout/
      orders/
    metricsmw/             # shared RED-metrics HTTP middleware (AD-4), imported by internal/domain/*
    httpclient/            # shared connection-lifetime http.Client (AD-3), used by workloadgen and frontend
    httpserver/            # shared health handler + graceful-shutdown serve loop; outside controlplane/ so data-plane binaries can import it (AD-1)
    startup/               # shared startup retry helper for catalog/checkout/orders getting through the pod-startup window
  deploy/
    helm/
      cloudbench-benchmark/  # Helm chart: control-plane + 4 domain services + Postgres x2 + Redis + NATS
      metadata.yaml           # AD-12 static Metadata declaration, packaged as a ConfigMap
```

## Capability → Architecture Map

An unprefixed `CAP-n` is the Reference Benchmark SPEC's capability. Follow-up specs
number their own capabilities from 1 independently, so theirs are named with their
spec id to keep the two from colliding.

| Capability / Area | Lives in | Governed by |
| --- | --- | --- |
| CAP-1 Metadata | `internal/controlplane/api` (metadata handler) + `deploy/helm/cloudbench-benchmark/files/metadata.yaml` (content) + `.../templates/metadata-configmap.yaml` (ConfigMap wrapper, Story 3.1) | AD-1, AD-12, AD-13, AD-16, AD-20, AD-22 |
| CAP-2 Metrics | `internal/controlplane/api` (metrics handler) + `internal/controlplane/metricsquery` + `internal/metricsmw` + `internal/controlplane/k8sclient` | AD-1, AD-4, AD-13, AD-15, AD-16, AD-17 |
| CAP-3 Workload | `internal/controlplane/api` (workload handler) + `internal/controlplane/workloadgen` + `internal/httpclient` (the generator's connection-lifetime client, AD-3) + `cmd/profile-runner` (operator-facing driver, a pure client of this port) | AD-1, AD-2, AD-3, AD-13, AD-23 |
| CAP-4 Lifecycle | `internal/controlplane/api` (lifecycle handler) + `internal/controlplane/k8sclient` | AD-1, AD-10, AD-11, AD-13, AD-20, AD-21 |
| CAP-5 Fault | `internal/controlplane/api` (fault handler) + `internal/controlplane/faultinject` | AD-1, AD-5, AD-13, AD-14, AD-18, AD-20 |
| SPEC-load-profile-driver CAP-1/4/5/6 — profile running, stage primitives, results artifact, multi-file chaining | `cmd/profile-runner` | AD-2, AD-13, AD-23 |
| SPEC-load-profile-driver CAP-2/3/7 — in-flight bound, target-vs-achieved reporting, clock-based pacing | `internal/controlplane/workloadgen` | AD-23 (see its 2026-10-25 amendment) |
| SPEC-load-profile-driver CAP-8 — connection lifecycle | `internal/httpclient`, shared by `internal/controlplane/workloadgen` and `cmd/frontend` | AD-3 (see its 2026-09-22 amendment) |
| SPEC-autoscaler-readiness CAP-2 — warm-up dial and its stage logs | `internal/warmup` (new, neutral like `internal/metricsmw`) + the dialled `cmd/{frontend,catalog,checkout}` binaries + the chart's warm-up ConfigMap, named guard template and per-service Deployment wiring | AD-4, AD-16, AD-24, AD-25, AD-26 |
| SPEC-autoscaler-readiness CAP-3 — per-pod scale-out delay measurement and its report | the scale-out delay tool (package not yet fixed — AD-1 reserves Kubernetes API access to the control-plane, so a tool reading pod events needs a home this run did not settle) + `internal/controlplane/metricsquery`'s per-pod series | AD-4, AD-15, AD-24; **not** AD-17, which sums CPU across a service's pods and supplies no per-pod figure |
| SPEC-autoscaler-readiness CAP-4 — episode reset to a warm baseline | **`internal/episode`** (shipped Story 8.9, 2026-10-30) — the ordered reset itself plus the NATS purge over a CLI port-forward — composing `internal/controlplane/k8sclient` (the `ScaleWith` path, the autoscaler-owned guard that detects an active run, and the episode-id ConfigMap), `internal/scaleout` (the sampler it drives through `Recorder.Tick`) and `internal/warmjudge` (the one warmed judgement); reached only from `cmd/control-plane lifecycle reset` | AD-2 (CLI-only, `scale()`'s carve-out), AD-10, AD-13, AD-19, AD-24 |
| SPEC-autoscaler-readiness CAP-8 — calibrated warm-up presets | preset tables + CAP-3's dial-versus-measured overlay | AD-24, AD-25 |
| SPEC-autoscaler-readiness CAP-9 — the trace replay check | **`Benchmark/trace-replay/`** (added Story 8.10, 2026-10-30) — external Python tooling plus one retained live run, mirroring `Benchmark/calibration/`'s shape; it adds **no production component**, reads `cmd/profile-runner`'s results artifact and `cmd/scaleout-recorder`'s raw sample series, and is wired into `make verify` as `check-trace-replay` | AD-23 (unchanged — open-loop pacing and `set_rate`'s range are preserved), AD-24 (reuse `internal/scaleout`, no second sampler), AD-4/AD-15 (untouched) |

SPEC-autoscaler-readiness' remaining capabilities (CAP-1 per-pod scrape discovery, CAP-5
autoscaler-owned flag, CAP-6 CPU requests and limits, CAP-7) are
not yet mapped here — the 2026-10-26 run scoped itself to the warm-up dial and the two open
epic-7 items. Absence from this table means unmapped, not ungoverned.

## Deferred

- **Realistic multi-node capacity numbers / cloud or bare-metal target cluster** — AD-11 targets local kind/k3d for now; revisit once the Reference Benchmark is feature-complete and real capacity experiments begin.
- **Live/CRD-based Metadata updates** — AD-12 chose a static file; revisit only if a use case needs Metadata to change without a redeploy.
- **Wider fault taxonomy** (DNS faults, disk faults, etc.) — AD-14's four types are sufficient for the existence-proof; extend only if a specific Resilience Profile need arises.
- **Fault-state reconciliation after an in-place pod restart** — AD-18's fault mechanism does not detect or re-apply a fault when a recorded pod survives but its container restarts in place, resetting its tc/netem/iptables state. Adding detection (e.g. comparing restart counts) means an active reconciliation loop the rest of the architecture doesn't otherwise need; disproportionate to the existence-proof scope. Revisit only if a specific Resilience Profile need arises.
- **Multiple concurrent benchmark runs on one cluster / multi-tenancy** — out of scope; the chart assumes a single release per cluster.
- **The Evaluator and its classification method** (Normal Operating Envelope, DEGRADED/FAILED signal, termination condition) — explicitly out of scope per SPEC.md non-goals; not this spine's concern.
- **gRPC or any alternative transport** — decided against in AD-2; not revisited unless HTTP+JSON proves insufficient.
- **Helm v3 compatibility** — not maintained; AD-10 binds to v4 only.
- **A memory cost knob on the warm-up dial** — AD-25 admits CPU and request-time costs only. Nothing in the benchmark reads memory as a warm-up signal today (every warmed judgement in AD-24 is latency, served-rate-per-CPU or CPU utilisation), and exceeding a container's memory limit is an immediate kill with no probe budget to compute a safe bound against the way AD-26 can for CPU — so the guard would have to be an invented figure, which this spec's constraints forbid. A drafted version of this entry also claimed that holding extra live memory adds CPU through Go's garbage collector; that is refuted — Go's GC cost tracks allocation rate and a larger live heap largely cancels (the ballast effect), biting only under a `GOMEMLIMIT` this chart does not set — so the deferral rests on the two reasons above, not three. Revisit if a memory-based or multi-resource autoscaler comes into scope and gives the signal a reader.
- **Per-request variance in the warm-up cost (“spread”)** — AD-25's factor is deterministic, so during warm-up p95 and p50 are nearly the same number and the latency tail carries no information, even though AD-24's judgement reads p95; a smooth monotone ramp is also the easiest possible curve for a policy to forecast, which flatters it. Real cold starts are lumpy rather than symmetrically noisy (a JIT compiles at a call-count threshold; a cache either hits or misses), so the shape must come from CAP-8's measured runtimes, not a chosen distribution. Reserved as a second column on AD-25's existing table (`at → capacity, spread`) so the data model does not change when it lands. Whatever lands must be mean-preserving about the interpolated capacity, or CAP-8's overlay stops matching the table, and must stay inside the bounds AD-25 already enforces. Revisit after CAP-8's runtime measurements (Stories 8.6 and 8.7).
