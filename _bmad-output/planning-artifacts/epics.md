---
stepsCompleted: [1, 2, 3]
inputDocuments: [_bmad-output/specs/spec-reference-benchmark/SPEC.md, _bmad-output/planning-artifacts/architecture/architecture-CloudBench-2026-09-15/ARCHITECTURE-SPINE.md]
---

# CloudBench Reference Benchmark - Epic Breakdown

## Overview

This document provides the complete epic and story breakdown for the CloudBench Reference Benchmark, decomposing the requirements from SPEC.md (in place of a PRD — this project used bmad-spec rather than bmad-prd) and the ARCHITECTURE-SPINE.md's 21 architecture decisions into implementable stories. No UX design document exists (no UI in scope).

## Requirements Inventory

### Functional Requirements

FR1: The benchmark declares its Metadata — service list, dependency topology (sync/async links, database/cache links marked as such), a declared SLO per service, and declared resource requirements — with the topology referencing only services in the service list. (SPEC CAP-1)

FR2: The benchmark exposes Metrics — `list_services()`, `get_metrics(service_id)`, `get_resource_usage(service_id)` — per service, with offered rate and served throughput reported as two distinct values, never the same number. (SPEC CAP-2)

FR3: The benchmark exposes Workload — `start()`, `stop()`, `set_rate(rate)`, `get_status()` — to control generated traffic, with `set_rate`'s effect observable through Metrics' offered rate. (SPEC CAP-3)

FR4: The benchmark exposes Lifecycle — `install()`, `deploy()`, `scale(service_id, replicas)`, `teardown()`, `status()` — to control its own running state on a Kubernetes cluster, with `scale`'s effect observable via `get_resource_usage`. (SPEC CAP-4)

FR5: The benchmark exposes Fault — `inject(target, fault_type)`, `clear(target)`, `status(target)` — for controlled fault injection, with `inject` producing an observable fault and `clear` restoring the target to its exact pre-injection condition. (SPEC CAP-5)

### NonFunctional Requirements

NFR1: Implementation language is Go — locked, not open for this deliverable. (SPEC Constraint)

NFR2: Runs on a Kubernetes cluster. (SPEC Constraint)

NFR3: Lifecycle MUST use `deploy`/`teardown`, never `start`/`stop` — `start`/`stop` is reserved for Workload's traffic control. (SPEC Constraint)

NFR4: The benchmark itself MUST NOT self-classify service health (HEALTHY/DEGRADED/FAILED) from Metadata or Metrics values — that judgment belongs to the future Evaluator. (SPEC Constraint / Spine AD-16)

NFR5: This implementation is an existence proof, not the Standard's definition — it must not be narrowed to, or narrow, the Standard. (SPEC Constraint)

### Additional Requirements

**Starter template:** None — greenfield Go monorepo. The spine's Structural Seed (source tree under `Benchmark/`) is the scaffold for Epic 1 Story 1; no external starter/scaffolding tool is used.

- **AD-1** Control-plane / data-plane split: one Go control-plane binary implements all 5 interfaces; the 4 domain services carry zero control logic.
- **AD-2 / AD-3** Transport is HTTP+JSON; every HTTP client (workload generator, inter-service calls) MUST use a short `IdleConnTimeout` (≤1s here) and bound each connection's lifetime to ≤5s (amended 2026-09-22 from a low `MaxIdleConnsPerHost`; see AD-3) so Kubernetes Service load balancing picks up newly scaled pods.
- **AD-4 / AD-15 / AD-17** Shared `metricsmw` Prometheus library with fixed metric names/types (`cloudbench_requests_offered_total`, `cloudbench_requests_served_total` as Counters; `cloudbench_request_duration_seconds` as a Histogram, not Summary). `get_resource_usage` is served via client-go + metrics-server, not Prometheus. Units: p50/p95/p99 latency in ms, 10s rolling windows, CPU in millicores, memory in MiB.
- **AD-5 / AD-14 / AD-18** Fault mechanism is a privileged per-node DaemonSet (Chaos-Mesh-like pattern): tc/netem for `latency`/`packet-loss`, iptables for `abort`, stress-ng for `cpu-stress`. `target` is always a Service name; `inject` fans out to all current replica pods and records that set; `clear` reverses only the recorded set (missing pods are a no-op).
- **AD-6 / AD-7 / AD-8 / AD-9** 4-service topology: `frontend` (stateless) → `catalog` (Redis cache + own Postgres) and `frontend` → `checkout` → `orders` (own Postgres) via NATS, subject `cloudbench.checkout.order-placed`, durable queue group `orders-workers`.
- **AD-10 / AD-20 / AD-21** Packaging via a Helm v4 chart (control-plane + 4 domain services + Postgres x2 + Redis + NATS + Prometheus + metrics-server) with literal, non-templated Kubernetes Service names. Images build locally and load into the cluster (`kind load docker-image` / `k3d image import`) — no registry yet.
- **AD-11** Target environment is a local `kind`/`k3d` cluster for now; a larger/cloud cluster is deferred.
- **AD-12** Metadata is a static YAML file shipped as a ConfigMap, read by the control-plane at startup.
- **AD-13** Every interface operation reports failure via HTTP status codes plus a `{"error":{"code":...,"message":...}}` JSON envelope.
- **AD-22** (2026-09-16) Metadata startup validation: required fields per entry, unique names, resolvable dependency references, acyclic sync/async subgraph.
- **AD-23** (2026-09-16) Workload operation semantics: `start()` has no Lifecycle precondition check; `stop()` is idempotent; `set_rate()` rejects `<=0` with no upper bound.

### UX Design Requirements

None — no UI is in scope for the Reference Benchmark.

### FR Coverage Map

FR1: Epic 3 — Metadata declaration and retrieval
FR2: Epic 4 — Metrics per-service observability
FR3: Epic 5 — Workload traffic control (depends on Epic 4 for its own success criterion — offered-rate observability)
FR4: Epic 1 (minimal skeleton: install/deploy/teardown) + Epic 2 (full topology: scale, all 4 services) — Lifecycle
FR5: Epic 6 — Fault injection and clearing (depends on Epic 4 to demonstrate effect; benefits from, but does not require, Epic 5)

## Epic List

### Epic 1: Minimal Deployable Skeleton
An operator can install, deploy, and tear down a minimal version of the benchmark — the control-plane binary plus one domain service (`frontend`) — via the Helm chart, proving out the core Lifecycle plumbing before the full topology is built.
**FRs covered:** FR4 (partial — install/deploy/teardown only, not scale)
**Implementation notes:** No starter template — this epic's Story 1 is the Go monorepo scaffold (spine's Structural Seed tree) plus the minimal Helm chart. Threads through AD-1, AD-10 (deploy/teardown half), AD-11, AD-20 (partial), AD-21.

### Epic 2: Full Four-Service Topology
An operator can deploy, scale, and tear down the complete benchmark — all four domain services (`frontend`, `catalog`, `checkout`, `orders`), both Postgres instances, Redis, and NATS — as a single Helm release.
**FRs covered:** FR4 (remainder — scale, full topology)
**Implementation notes:** Builds on Epic 1's skeleton. Threads through AD-6, AD-7, AD-8, AD-9, AD-10 (scale half), AD-19, AD-20 (remainder).

### Epic 3: Declare and Discover Benchmark Metadata
An operator can retrieve the benchmark's declared service list, dependency topology, SLOs, and resource requirements.
**FRs covered:** FR1
**Implementation notes:** Static, no live traffic needed — can build independently of Epics 1–2's runtime, though the ConfigMap ships via the same Helm chart. Threads through AD-12, AD-16, AD-22.

### Epic 4: Observe Benchmark Metrics
An operator can retrieve per-service latency, error rate, offered rate, served throughput, and resource usage (CPU/memory/replica count).
**FRs covered:** FR2
**Implementation notes:** Requires Epic 2's full topology to have real services to measure. Introduces `metricsmw`, Prometheus, metrics-server. Threads through AD-4, AD-15, AD-16, AD-17.

### Epic 5: Drive Controlled Workload
An operator can start, stop, and adjust the rate of traffic driven at the benchmark, and see the effect reflected in Metrics.
**FRs covered:** FR3
**Forward dependency:** Requires Epic 4 (Metrics) — this epic's own success criterion is "set_rate's effect observable through Metrics' offered rate," so Epic 5 cannot be demonstrated as done until Epic 4 exists.
**Implementation notes:** Threads through AD-2, AD-3, AD-23.

### Epic 6: Inject and Clear Controlled Faults
An operator can inject a configurable fault (latency, packet-loss, abort, cpu-stress) into a named service and clear it, restoring normal behavior.
**FRs covered:** FR5
**Forward dependency:** Requires Epic 4 (Metrics) to demonstrate a fault's effect (e.g. a latency spike or error-rate increase). Benefits from, but does not require, Epic 5 (Workload) being in place to generate load during the fault.
**Implementation notes:** Threads through AD-5, AD-14, AD-18.

## Epic 1: Minimal Deployable Skeleton

An operator can install, deploy, and tear down a minimal version of the benchmark — the control-plane binary plus one domain service (`frontend`) — via the Helm chart, proving out the core Lifecycle plumbing before the full topology is built.

### Story 1.1: Install cluster prerequisites

As an operator,
I want to install the CloudBench chart's prerequisites onto my Kubernetes cluster,
So that the namespace, secrets, and any other setup the chart's templates assume exist before anything is deployed.

**Acceptance Criteria:**

**Given** a target `kind`/`k3d` cluster with nothing CloudBench-related on it
**When** the operator calls `install()`
**Then** the CloudBench namespace, secrets, and PVCs are created and idempotently re-creatable on a second call
**And** no workload (control-plane or `frontend`) is started by this call alone

### Story 1.2: Deploy the minimal benchmark

As an operator,
I want to deploy the control-plane and `frontend` service via the Helm chart,
So that a running minimal benchmark exists on my cluster.

**Acceptance Criteria:**

**Given** `install()` has completed
**When** the operator calls `deploy()`
**Then** the Helm v4 release installs, and the control-plane and `frontend` pods reach Ready
**And** both Kubernetes Service objects use their literal names (`control-plane`, `frontend`) with no Helm fullname prefixing (AD-20)
**And** calling `deploy()` again performs a Helm upgrade rather than erroring, running with Helm's `--atomic` flag so a failed upgrade auto-rolls-back to the last successful release (AD-10)
**And** calling `deploy()` when `install()`'s prerequisites are missing returns the AD-13 400 envelope naming `install()` as the fix, rather than attempting a partial apply
**And** calling `scale()`, `deploy()`, or `teardown()` while another lifecycle-mutating call is already in flight returns the AD-13 409 envelope (AD-10)

### Story 1.3: Check benchmark status

As an operator,
I want to query the benchmark's lifecycle status,
So that I can confirm whether the control-plane and `frontend` are actually running.

**Acceptance Criteria:**

**Given** the benchmark has been deployed
**When** the operator calls `status()`
**Then** the response reflects each deployed component's real running state (not a cached assumption)
**And** calling `status()` before any `deploy()` (including before `install()` has ever run) returns the same well-formed "not deployed" state, not an error
**And** calling `status()` while a `deploy()`/`teardown()` operation is in flight returns an explicit transitional value (`"deploying"` / `"tearing-down"`), not the pre- or post-operation state (AD-10)

### Story 1.4: Tear down the benchmark

As an operator,
I want to tear down the deployed benchmark,
So that I can cleanly remove it from my cluster when I'm done.

**Acceptance Criteria:**

**Given** the benchmark is deployed
**When** the operator calls `teardown()`
**Then** the Helm release uninstalls and the control-plane/`frontend` pods terminate
**And** `install()`'s prerequisites (namespace, secrets, PVCs) are also removed, returning the cluster to its exact pre-`install()` state (AD-10)
**And** calling `teardown()` when nothing is deployed returns the AD-13 error envelope (404), not a crash

## Epic 2: Full Four-Service Topology

An operator can deploy, scale, and tear down the complete benchmark — all four domain services (`frontend`, `catalog`, `checkout`, `orders`), both Postgres instances, Redis, and NATS — as a single Helm release.

### Story 2.1: Deploy the full four-service topology

As an operator,
I want `deploy()` to bring up `catalog`, `checkout`, `orders`, and their datastores (Postgres x2, Redis, NATS) alongside the control-plane and `frontend`,
So that the complete benchmark topology is running and its dependency edges are live.

**Acceptance Criteria:**

**Given** `install()` has completed and only the Epic 1 skeleton exists
**When** `deploy()` is called
**Then** `catalog`, `checkout`, `orders`, both Postgres instances, Redis, and NATS (with JetStream enabled) all reach Ready
**And** `frontend` can successfully call `catalog` and `checkout` over HTTP
**And** `checkout` publishes to `cloudbench.checkout.order-placed`, and `orders` (subscribed via the durable JetStream `orders-workers` queue-group consumer) consumes it, persists it to its own Postgres instance, and acks only after the write succeeds (AD-19)
**And** redelivering the same message (e.g. after `orders` crashes before acking) does not produce a duplicate row — the insert is idempotent, keyed on order ID (AD-19)
**And** `catalog` reads through Redis before falling back to its Postgres instance

### Story 2.2: Scale a domain service

As an operator,
I want to call `scale(service_id, replicas)` on any of the four domain services,
So that I can change its replica count for capacity experiments.

**Acceptance Criteria:**

**Given** the full topology is deployed
**When** the operator calls `scale("catalog", 3)`
**Then** `catalog`'s Deployment spec updates to 3 replicas and the running pod count converges to 3
**And** calling `scale` on an unknown `service_id` returns the AD-13 404 error envelope
**And** `scale` only accepts the four domain service names — the control-plane and datastores are not independently scalable through this operation
**And** `scale(service_id, 0)` is accepted as a valid replica count, not rejected as "unreachable" (AD-13)
**And** calling `scale` while another lifecycle-mutating call is already in flight returns the AD-13 409 envelope (AD-10)

### Story 2.3: Tear down the full topology

As an operator,
I want `teardown()` to remove the entire deployed topology,
So that nothing CloudBench-related is left on the cluster.

**Acceptance Criteria:**

**Given** the full topology is deployed
**When** the operator calls `teardown()`
**Then** all domain service pods, both Postgres instances, Redis, and NATS terminate and their PVCs are removed
**And** calling `teardown()` a second time returns the AD-13 404 envelope, not a crash

## Epic 3: Declare and Discover Benchmark Metadata

An operator can retrieve the benchmark's declared service list, dependency topology, SLOs, and resource requirements.

### Story 3.1: Author and ship the Metadata declaration

As an operator,
I want the benchmark's Metadata (service list, dependency topology, declared SLOs, resource requirements) authored as a static YAML file, following AD-12's schema, and shipped via the Helm chart,
So that it's available as soon as the benchmark is deployed.

**Acceptance Criteria:**

**Given** the Helm chart is installed
**When** the chart renders
**Then** a ConfigMap containing the Metadata YAML exists in the cluster, with a flat `services` list (the four domain services, each with `slo` and `resources`; the four datastores, each `kind: datastore`) and a flat `dependencies` list of `{from, to, kind}` edges per AD-12's schema
**And** its dependency topology references only services present in its own service list

### Story 3.2: Retrieve Metadata via the control-plane

As an operator,
I want to call the Metadata endpoint,
So that I can read the declared service list, topology, SLOs, and resource requirements without inspecting the cluster directly.

**Acceptance Criteria:**

**Given** the control-plane is deployed and the Metadata ConfigMap exists
**When** the operator calls the Metadata endpoint
**Then** the response contains all four required fields exactly as authored
**And** no field is a derived or computed value — Metadata only ever echoes the static declaration (AD-16)

### Story 3.3: Reject malformed Metadata at startup

As an operator,
I want the control-plane to fail fast if the Metadata YAML is malformed, incomplete, or its topology references an undeclared service or contains a cycle,
So that a broken configuration doesn't silently serve inconsistent data.

**Acceptance Criteria (AD-22):**

**Given** a Metadata YAML whose topology references a service not in its service list
**When** the control-plane starts up
**Then** it fails to start with a clear error, rather than serving the invalid declaration
**And** the same fail-fast behavior applies when: a domain service entry is missing its `slo` or `resources` field; two `services` entries share a name; or the `sync`/`async` subgraph of `dependencies` contains a cycle

## Epic 4: Observe Benchmark Metrics

An operator can retrieve per-service latency, error rate, offered rate, served throughput, and resource usage (CPU/memory/replica count).

### Story 4.1: Instrument domain services with RED metrics

As an operator,
I want every domain service to emit standardized RED metrics via the shared `metricsmw` library,
So that Prometheus can scrape consistent, comparable metrics from all four services.

**Acceptance Criteria:**

**Given** a domain service is running
**When** it handles an HTTP request
**Then** it increments `cloudbench_requests_offered_total` at request start and `cloudbench_requests_served_total` only on a 2xx/3xx response, and records `cloudbench_request_duration_seconds` as a Histogram — all labeled `service`, `route`
**And** Prometheus successfully scrapes the `/metrics` endpoint of each of the four domain services

### Story 4.2: Read per-service metrics via `list_services()` and `get_metrics()`

As an operator,
I want to call `list_services()` and `get_metrics(service_id)`,
So that I can see which services exist and read each one's latency, error rate, offered rate, and served throughput.

**Acceptance Criteria:**

**Given** the full topology is deployed and receiving traffic
**When** the operator calls `list_services()`
**Then** all four domain service names are returned
**When** the operator calls `get_metrics("catalog")`
**Then** the response includes p50/p95/p99 latency (ms), error rate, offered rate, and served throughput, each over the same rolling 10-second window (computed over whatever samples exist if the window isn't full yet, zero if none — AD-4)
**And** offered rate and served throughput reflect distinct counter values, never forced equal (they may coincide only when error rate is exactly zero)
**And** the response never includes a derived health/state label (AD-16)
**And** an unknown `service_id`, or a non-domain target (a datastore or the control-plane itself), returns the AD-13 404 envelope

### Story 4.3: Read resource usage via `get_resource_usage()`

As an operator,
I want to call `get_resource_usage(service_id)`,
So that I can see a service's current CPU, memory, and replica count.

**Acceptance Criteria:**

**Given** the full topology is deployed
**When** the operator calls `get_resource_usage("catalog")`
**Then** CPU is reported in millicores and memory in MiB, sourced from metrics-server
**And** replica count is reported as two fields — `replicas_desired` (Deployment spec) and `replicas_ready` (status), both sourced via client-go (not Prometheus) — per AD-17
**And** an unknown `service_id`, or a non-domain target (a datastore or the control-plane itself), returns the AD-13 404 envelope

## Epic 5: Drive Controlled Workload

An operator can start, stop, and adjust the rate of traffic driven at the benchmark, and see the effect reflected in Metrics.

### Story 5.1: Start and stop traffic

As an operator,
I want to call `start()` and `stop()`,
So that I can begin and end generated load against the benchmark.

**Acceptance Criteria:**

**Given** the full topology is deployed
**When** the operator calls `start()`
**Then** the workload generator begins issuing requests to `frontend` and `get_status()` reflects "running" (`start()` does not verify `frontend` is deployed first — AD-23; if it isn't, requests simply fail and offered rate reads zero)
**When** the operator calls `stop()`
**Then** request generation ceases and `get_status()` reflects "stopped"
**And** calling `start()` while already running is idempotent — no duplicate generator is spun up
**And** calling `stop()` while already stopped is likewise idempotent — no error (AD-23)

### Story 5.2: Adjust the offered rate

As an operator,
I want to call `set_rate(rate)`,
So that I can change how much load is being driven at the benchmark.

**Acceptance Criteria:**

**Given** the workload generator is running
**When** the operator calls `set_rate(50)`
**Then** the offered rate observed via `get_metrics("frontend")` converges to approximately 50 req/s
**And** calling `set_rate` before `start()` returns the AD-13 error envelope (400) rather than silently queuing
**And** calling `set_rate` with a value `<= 0` returns the AD-13 400 envelope — `stop()` is the correct call for zero (AD-23)
**And** no upper bound is enforced on `rate` — the API accepts a rate high enough to exceed a service's capacity, since that's the point of a capacity experiment (AD-23)

### Story 5.3: Traffic redistributes after a scale-up

As an operator,
I want the workload generator's HTTP client to recycle connections per AD-3,
So that scaling `frontend` up mid-run actually sends new traffic to the new pods instead of pinning to the original one.

**Acceptance Criteria:**

**Given** the workload generator is running and driving traffic at `frontend` (1 replica)
**When** `frontend` is scaled to 3 replicas via Epic 2's `scale()`
**Then** within the client's idle-timeout window (≤5s), traffic distributes across all 3 pods — verified by comparing per-pod request counts, not just the aggregate

## Epic 6: Inject and Clear Controlled Faults

An operator can inject a configurable fault (latency, packet-loss, abort, cpu-stress) into a named service and clear it, restoring normal behavior.

### Story 6.1: Inject a fault

As an operator,
I want to call `inject(target, fault_type)` with one of `latency`, `packet-loss`, `abort`, or `cpu-stress`,
So that I can study a named service's behavior under a controlled failure condition.

**Acceptance Criteria:**

**Given** the full topology is deployed and `catalog` has 2 replicas
**When** the operator calls `inject("catalog", "latency")`
**Then** the fault DaemonSet applies tc/netem delay to every currently-running `catalog` pod, and the control-plane records that exact pod set
**And** `get_metrics("catalog")`'s p95 latency visibly increases versus its pre-injection baseline
**And** the fault provably affects only pods currently backing the `catalog` Service — an unrelated service's pods show no injected fault
**And** calling `inject` with an unsupported `fault_type` returns the AD-13 400 envelope
**And** calling `inject` on a target that already has an active fault returns the AD-13 409 envelope — `clear()` must be called first (AD-18)
**And** calling `inject` on a target currently backing zero pods succeeds trivially, recording an empty pod set (AD-18)
**And** if the DaemonSet fails to apply the fault to some but not all recorded pods, the control-plane reverses whatever it did apply before returning the AD-13 failure response — never a partial success (AD-18)

### Story 6.2: Clear a fault

As an operator,
I want to call `clear(target)`,
So that I can restore a service to its pre-injection condition.

**Acceptance Criteria:**

**Given** a fault is active on `catalog` (from Story 6.1)
**When** the operator calls `clear("catalog")`
**Then** the fault is reversed only on the recorded pod set, and `catalog`'s latency returns to baseline
**And** if one of the recorded pods no longer exists (e.g. scaled down since injection), clearing it is a silent no-op for that pod rather than an error — the call still succeeds for the remaining pods
**And** calling `clear` on a target with no active fault is a no-op success, not an error (AD-18)

### Story 6.3: Check fault status

As an operator,
I want to call `status(target)`,
So that I can see what faults, if any, are currently active on a service.

**Acceptance Criteria:**

**Given** a fault is active on `catalog`
**When** the operator calls `status("catalog")`
**Then** the active `fault_type` is reported, scoped to currently-existing pods from the recorded set
**And** calling `status` on a target with no active fault returns an empty/clear result, not an error
