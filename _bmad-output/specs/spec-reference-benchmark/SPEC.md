
---
id: SPEC-reference-benchmark
companions: [../../../docs/01-standard.md, ../../../docs/05-glossary.md, ../../planning-artifacts/architecture/architecture-CloudBench-2026-09-15/ARCHITECTURE-SPINE.md]
sources: [../../../Benchmark/README.md]
---
> **Canonical contract.** This SPEC and the files in `companions:` are the complete, preservation-validated contract for what to build, test, and validate. Source documents listed in frontmatter are for traceability — consult them only if you need narrative rationale or prose color this contract intentionally omits.

# Reference Benchmark (Go)

## Why

CloudBench's Standard claims that a Kubernetes benchmark application can expose five fixed interfaces without constraining its internals — but a claim like that needs an existence proof, not just a specification. The Reference Benchmark is that proof: a Go application built to satisfy the Standard, demonstrating it is actually implementable rather than aspirational. It is not the definition of the Standard — if the two ever disagree, the Standard wins and this implementation is the bug. Work here is scoped to this deliverable alone: the Evaluator (Deliverable 2) is explicitly deferred until the Reference Benchmark is complete.

## Capabilities

- **CAP-1**

  - **intent:** The benchmark declares its Metadata — service list, dependency topology (sync/async links, database/cache links marked as such), a declared SLO per service, and declared resource requirements.
  - **success:** All four fields are present; the topology references only services that exist in the service list; the declaration is retrievable in whatever form Open Question Q2 resolves to.
- **CAP-2**

  - **intent:** The benchmark exposes Metrics — `list_services()`, `get_metrics(service_id)`, `get_resource_usage(service_id)` — per service.
  - **success:** `get_metrics` returns latency, error rate, offered rate, and served throughput as four distinct values (offered rate and served throughput are never the same number); `get_resource_usage` returns CPU, memory, and replica count; all three operations answer per service, not only at the system front door.
- **CAP-3**

  - **intent:** The benchmark exposes Workload — `start()`, `stop()`, `set_rate(rate)`, `get_status()` — to control the traffic driven at it.
  - **success:** `set_rate`'s effect is observable through Metrics' offered rate; `start`/`stop` measurably begin and cease traffic; `get_status` reflects the generator's real state.
- **CAP-4**

  - **intent:** The benchmark exposes Lifecycle — `install()`, `deploy()`, `scale(service_id, replicas)`, `teardown()`, `status()` — to control its own running state on a Kubernetes cluster.
  - **success:** `scale`'s effect is observable via `get_resource_usage`; `deploy`/`teardown` measurably bring the application up/down; `status` reflects real state; none of these operations is aliased to `start`/`stop`.
- **CAP-5**

  - **intent:** The benchmark exposes Fault — `inject(target, fault_type)`, `clear(target)`, `status(target)` — for controlled fault injection.
  - **success:** `inject` produces an observable fault at the named target; `clear` restores the target to its exact pre-injection condition; `status` reports what faults, if any, are currently active at a target.

## Constraints

- Implementation language is Go — locked, not open for this deliverable.
- Runs on a Kubernetes cluster — `deploy`/`teardown`/`scale` target a cluster, matching the Standard's scope of Kubernetes benchmark applications.
- Lifecycle MUST use `deploy`/`teardown`, never `start`/`stop` — `start`/`stop` is reserved for Workload's traffic control, and reusing the words re-introduces the exact naming ambiguity the Standard exists to remove.
- Metadata fields are the author's declared claims only — the benchmark itself MUST NOT use them to self-classify service health (HEALTHY/DEGRADED/FAILED); that classification is the Evaluator's job, out of scope here.
- This implementation is an existence proof, not the Standard's definition — it must not be narrowed to, or narrow the Standard to, whatever it happens to do.

## Non-goals

- The Evaluator (checking a benchmark against the Standard, producing a report) — deferred until the Reference Benchmark is complete.
- Evaluating autoscalers, schedulers, service meshes, or any other consumer of a benchmark — out of scope for the whole project.
- Deciding or implementing the Evaluator's classification method (Normal Operating Envelope, DEGRADED/FAILED signal choice, load-ramp termination condition) — this deliverable only needs to report raw per-service metrics correctly, not classify them.

## Success signal

A Go application is deployed to a Kubernetes cluster and, through manual inspection or ad hoc scripting (the Evaluator does not exist yet), all five interfaces can be exercised end to end: Metadata returns internally-consistent declared data; Metrics reports distinct offered-rate and served-throughput values per service; Workload's `set_rate` visibly moves the offered rate; Lifecycle's `scale` visibly moves the replica count; and Fault's `inject`/`clear` cycle is observable and reversible.

## Open Questions

- Q1 (v3 Open Decision B1) — What transport/wire form do the five interfaces use: HTTP, gRPC, a CLI, or a Go interface a plugin implements? Blocks implementation of CAP-2 through CAP-5.
- Q2 (v3 Open Decision B2) — Where does the Metadata declaration live (file in repo, served endpoint, cluster resource) and in what schema? Blocks CAP-1.
- Q3 (v3 Open Decision B3) — What units and measurement windows apply: latency percentiles, error-rate window, offered/served-rate averaging window, CPU units (cores vs millicores), memory units (GB vs GiB)? Blocks CAP-2 comparability.
- Q4 (v3 Open Decision B4) — What do interface operations return when they cannot be satisfied (unknown `service_id`, unsupported `fault_type`, an unreachable replica count)? Blocks conformance-grade behavior for CAP-2, CAP-4, CAP-5.
- Q5 (v3 Open Decision B5) — What `fault_type` values must `inject()` support? At least a slow-dependency fault and a hard-failure fault are implied by the Resilience Profile, but none are enumerated yet. Blocks CAP-5.
- Q6 (v3 Open Decision B12) — How many services does the Reference Benchmark have, and what domain do they model? Only needs to be enough to exercise all five interfaces meaningfully, but shapes the entire implementation.
