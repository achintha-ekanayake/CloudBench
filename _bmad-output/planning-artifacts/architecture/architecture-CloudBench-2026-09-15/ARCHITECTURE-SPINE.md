---
name: 'CloudBench Reference Benchmark'
type: architecture-spine
purpose: build-substrate
altitude: feature
paradigm: 'Control-Plane / Data-Plane split (control-plane internally Ports & Adapters)'
scope: 'Reference Benchmark (Go) — implements SPEC-reference-benchmark''s five Standard interfaces'
status: final
created: '2026-09-15'
updated: '2026-09-15'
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

### AD-3 — Connection lifecycle

- **Binds:** the Workload adapter's client to `frontend`; every domain-service-to-domain-service HTTP call.
- **Prevents:** Kubernetes' `ClusterIP` load balancing (per-connection, not per-request) sticking all traffic to pre-scale-up pods, silently corrupting every capacity measurement taken after a scale event. Confirmed this affects gRPC identically (single multiplexed HTTP/2 connection) unless client-side LB is configured, so it is not a transport-specific problem AD-2 could dodge.
- **Rule:** Every `http.Client` used for inter-service or generated traffic MUST set `MaxIdleConnsPerHost` low (≤2) and `IdleConnTimeout` short (≤5s). No component may use `http.DefaultClient` unmodified.

### AD-4 — Metrics instrumentation

- **Binds:** all domain services' HTTP handlers.
- **Prevents:** inconsistent or missing per-service latency/error-rate/offered-rate/served-throughput reporting; keeps AD-1 intact since this library carries no control logic.
- **Rule:** Every domain service imports the shared `metricsmw` middleware and exposes a `/metrics` Prometheus scrape endpoint using exactly these metric names (no per-service variation): `cloudbench_requests_offered_total` (Counter; labels `service`, `route`), `cloudbench_requests_served_total` (Counter; same labels; incremented only on 2xx/3xx — not 4xx/5xx, not a client timeout/cancellation), `cloudbench_request_duration_seconds` (**Histogram**, not Summary — required so PromQL `histogram_quantile` can compute AD-15's p50/p95/p99 cluster-wide across a service's replicas; same labels). "Offered" is incremented at that service's own inbound edge (per-boundary, not the global Workload drive rate). The control-plane's Metrics port reads these RED values only from Prometheus, never by calling a domain service directly; `get_resource_usage` is served separately per AD-17.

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

### AD-11 — Target environment

- **Binds:** Helm chart resource defaults, packaging assumptions.
- **Prevents:** over-tuning for a specific cloud provider before the Reference Benchmark itself is complete.
- **Rule:** The chart's default values target a local `kind`/`k3d` cluster. See Deferred for when this is revisited.

### AD-12 — Metadata format

- **Binds:** CAP-1 (Metadata port and adapter).
- **Prevents:** a live CRD/watch-loop the existence-proof scope doesn't need.
- **Rule:** Metadata (service list, dependency topology, declared SLO per service, declared resource requirements) is authored as a static YAML file in-repo, shipped as a ConfigMap by the Helm chart, and read once by the control-plane at startup.

### AD-13 — Error semantics

- **Binds:** CAP-1, CAP-2, CAP-3, CAP-4, CAP-5 (every interface operation's failure path).
- **Prevents:** inconsistent per-endpoint error shapes that a future Evaluator would need special-casing to parse.
- **Rule:** Failures return the matching HTTP status code — 404 for an unknown `service_id`/`target`, 400 for an invalid/unsupported `fault_type` or an unreachable replica count — with a JSON body `{"error":{"code":"...","message":"..."}}`. No endpoint returns HTTP 200 on failure.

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

### AD-18 — Fault target resolution and clear-safety under scaling

- **Binds:** CAP-5 (Fault port and adapter).
- **Prevents:** `inject` applying to an arbitrarily-chosen single pod vs. all replicas depending on who built it, and `clear` silently failing to fully reverse a fault after a scale event changed the pod set.
- **Rule:** `target` is always a Service name, never an individual pod. `inject()` fans out to every pod currently backing that Service at the moment of injection, and the control-plane records that exact pod set. `clear()` reverses the fault only on the recorded set — a recorded pod that no longer exists is a silent no-op, not an error. `status(target)` reports faults still active on any currently-existing pod from the recorded set.

### AD-19 — NATS contract

- **Binds:** the `checkout` → `orders` link (AD-9).
- **Prevents:** mismatched subject/payload names silently dropping every message, and N-fold duplicate order writes when `orders` has more than one replica.
- **Rule:** `checkout` publishes to subject `cloudbench.checkout.order-placed`. `orders` subscribes via a durable queue group named `orders-workers` (never a plain fan-out subscription), so scaling `orders` (AD-6) shares the queue instead of duplicate-processing every message into its Postgres instance (AD-8). Payload schema lives in Structural Seed.

### AD-20 — Chart naming

- **Binds:** the Helm chart's Service templates (AD-10) and every place `service_id`/`target` is read or written.
- **Prevents:** a chart author using Helm's idiomatic `{{ include "chart.fullname" }}` prefixing while control-plane code hardcodes bare names, causing every Metrics/Fault lookup to silently 404 or match zero pods.
- **Rule:** The chart pins literal Kubernetes Service names — `frontend`, `catalog`, `checkout`, `orders`, `control-plane`, `postgres-catalog`, `postgres-orders`, `redis`, `nats` — with Helm's default fullname/release-name prefixing disabled for these Services. `service_id` and `target` values are always these exact literal names.

### AD-21 — Local image build and load

- **Binds:** the build/deploy pipeline's image handling.
- **Prevents:** container image build/registry/tagging strategy being left fully undecided — a real cross-story divergence point.
- **Rule:** Each of the 5 Go binaries builds to an image tagged `cloudbench/<service>:dev` and loads into the target cluster via `kind load docker-image` / `k3d image import`. No registry is used while AD-11 targets a local cluster.

## Consistency Conventions

| Concern | Convention |
| --- | --- |
| Naming (entities, files, interfaces, events) | `service_id` and Fault's `target` are always the literal Kubernetes Service name of the domain service (`frontend`, `catalog`, `checkout`, `orders`) — no separate ID scheme, no Helm fullname prefixing (AD-20). Lifecycle uses `deploy`/`teardown`, never `start`/`stop` (reserved for Workload's traffic control — docs/01-standard.md §3.4). NATS subject: `cloudbench.checkout.order-placed` (AD-19). |
| Data & formats (ids, dates, error shapes, envelopes) | Timestamps are RFC3339 UTC. Error envelope per AD-13. Numeric units/windows per AD-15. |
| State & cross-cutting (mutation, errors, logging, config, auth) | Each service owns its own datastore (AD-8) — no cross-service DB access. Structured JSON logs to stdout. Configuration via environment variables plus the static Metadata YAML (AD-12); no other config source. |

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
| NATS server | 2.14.6 |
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
  deploy/
    helm/
      cloudbench-benchmark/  # Helm chart: control-plane + 4 domain services + Postgres x2 + Redis + NATS
      metadata.yaml           # AD-12 static Metadata declaration, packaged as a ConfigMap
```

## Capability → Architecture Map

| Capability / Area | Lives in | Governed by |
| --- | --- | --- |
| CAP-1 Metadata | `internal/controlplane/api` (metadata handler) + `deploy/helm/metadata.yaml` | AD-1, AD-12, AD-13, AD-16, AD-20 |
| CAP-2 Metrics | `internal/controlplane/api` (metrics handler) + `internal/controlplane/metricsquery` + `internal/metricsmw` + `internal/controlplane/k8sclient` | AD-1, AD-4, AD-13, AD-15, AD-16, AD-17 |
| CAP-3 Workload | `internal/controlplane/api` (workload handler) + `internal/controlplane/workloadgen` | AD-1, AD-2, AD-3, AD-13 |
| CAP-4 Lifecycle | `internal/controlplane/api` (lifecycle handler) + `internal/controlplane/k8sclient` | AD-1, AD-10, AD-11, AD-13, AD-20, AD-21 |
| CAP-5 Fault | `internal/controlplane/api` (fault handler) + `internal/controlplane/faultinject` | AD-1, AD-5, AD-13, AD-14, AD-18, AD-20 |

## Deferred

- **Realistic multi-node capacity numbers / cloud or bare-metal target cluster** — AD-11 targets local kind/k3d for now; revisit once the Reference Benchmark is feature-complete and real capacity experiments begin.
- **Live/CRD-based Metadata updates** — AD-12 chose a static file; revisit only if a use case needs Metadata to change without a redeploy.
- **Wider fault taxonomy** (DNS faults, disk faults, etc.) — AD-14's four types are sufficient for the existence-proof; extend only if a specific Resilience Profile need arises.
- **Multiple concurrent benchmark runs on one cluster / multi-tenancy** — out of scope; the chart assumes a single release per cluster.
- **The Evaluator and its classification method** (Normal Operating Envelope, DEGRADED/FAILED signal, termination condition) — explicitly out of scope per SPEC.md non-goals; not this spine's concern.
- **gRPC or any alternative transport** — decided against in AD-2; not revisited unless HTTP+JSON proves insufficient.
- **Helm v3 compatibility** — not maintained; AD-10 binds to v4 only.
