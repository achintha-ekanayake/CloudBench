# Reference Benchmark — Architecture Walkthrough

A light walkthrough of how the Reference Benchmark is put together, for anyone
reviewing this repository who wants the shape of the system without reading
the code. For the binding technical contract, see
[`ARCHITECTURE-SPINE.md`](../_bmad-output/planning-artifacts/architecture/architecture-CloudBench-2026-09-15/ARCHITECTURE-SPINE.md);
for what it must do and why, see
[`SPEC.md`](../_bmad-output/specs/spec-reference-benchmark/SPEC.md) and
[the Standard](../docs/01-standard.md).

## Why this shape

The Reference Benchmark exists to prove [the Standard](../docs/01-standard.md)
is implementable: a Kubernetes benchmark application that exposes five fixed
interfaces — Metadata, Metrics, Workload, Lifecycle, Fault — without
constraining anything else about how it's built. That freedom is a property
of the Standard itself, and this implementation exercises it as part of the
existence proof.

## Control plane, data plane

The system splits cleanly into two halves:

- **The control plane** — one Go binary. It is the *only* component that
  implements the five Standard interfaces, and the only one that talks to the
  Kubernetes API, Helm, Prometheus, or the fault-injection mechanism.
- **The data plane** — four small business-logic services (`frontend`,
  `catalog`, `checkout`, `orders`) plus their datastores. They carry real
  traffic and know nothing about being benchmarked, beyond emitting standard
  metrics.

```mermaid
flowchart LR
    subgraph ControlPlane["Control Plane"]
        API["Metadata / Metrics / Workload /\nLifecycle / Fault (HTTP)"]
    end
    API -->|Helm install/scale/teardown| K8S[(Kubernetes API)]
    API -->|PromQL| Prom[(Prometheus)]
    API -->|inject/clear faults| DataPlane
    subgraph DataPlane["Data Plane"]
        FE[frontend] --> CAT[catalog]
        FE --> CHK[checkout]
        CHK -->|async| ORD[orders]
        CAT --> Cache[(cache)]
        CAT --> DB1[(database)]
        ORD --> DB2[(database)]
    end
```

Keeping control logic out of the data plane means the domain services stay
ordinary — nothing about `frontend` or `catalog` reveals that a benchmark
harness is driving them, which is exactly what lets the Standard's five
interfaces be checked without touching business logic.

## The five interfaces, briefly

The control plane exposes each of the Standard's interfaces as a small HTTP
API:

- **Metadata** — declares the service list, dependency topology, and each
  service's claimed SLO and resource needs. A static declaration, not a live
  computation.
- **Metrics** — per-service latency, error rate, offered rate, and served
  throughput (the last two are deliberately distinct — see the Standard §3.2),
  plus CPU/memory/replica counts.
- **Workload** — starts, stops, and adjusts the rate of traffic driven at the
  system.
- **Lifecycle** — installs, deploys, scales, and tears the benchmark down.
- **Fault** — injects and clears controlled faults at a named service, for
  studying degraded behavior.

The full behavioral contract for each — what "conforming" actually means — is
in [the Standard](../docs/01-standard.md); this walkthrough only sketches the
shape.

## Why four services, this shape

`frontend → catalog` and `frontend → checkout → orders` give the benchmark a
synchronous path, an asynchronous path, a cache-backed read, and two
independently-owned databases — enough dependency variety for the Standard's
Architecture Profile (fan-out, dependency depth, sync/async/database/cache
counts) to describe something real, without building more application than an
existence proof needs.

## Deployment

The whole system — control plane, four services, both databases, cache, and
message queue — ships as a single Helm chart. For now it targets a local
`kind`/`k3d` cluster while the benchmark itself is under construction;
running it against a larger cluster for real capacity measurements is a
later step.

## Where to go next

- [`SPEC.md`](../_bmad-output/specs/spec-reference-benchmark/SPEC.md) — the
  five capabilities, constraints, and open questions this implementation
  answers.
- [`ARCHITECTURE-SPINE.md`](../_bmad-output/planning-artifacts/architecture/architecture-CloudBench-2026-09-15/ARCHITECTURE-SPINE.md) —
  every binding design decision (`AD-1`…`AD-21`), with what each one prevents.
- [Open Decisions](../docs/04-open-decisions.md) — what the wider project
  still hasn't settled.
