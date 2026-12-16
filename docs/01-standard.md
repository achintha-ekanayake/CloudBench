# The Standard - Specification (Draft, derived from Locked Definition v3)

**Status:** Draft. Derived strictly from [Locked Definition v3](00-locked-definition-v3.md).
Nothing in this document adds a requirement that v3 does not state. Where v3 is
silent, this document says so explicitly and defers the question to
[Open Decisions](04-open-decisions.md) rather than inventing an answer.

**Requirement keywords:** MUST / MUST NOT / SHOULD / MAY are used in the RFC 2119 sense.

---

## 1. Scope

This Standard applies to **Kubernetes benchmark applications** - applications
deployed to a Kubernetes cluster for the purpose of being measured (Online
Boutique, TeaStore, and similar).

**In scope:** the benchmark application itself - what it exposes, how it
behaves, and what can be measured about it.

**Out of scope:** autoscalers, schedulers, service meshes, or any other tool
that *uses* a benchmark. This Standard never evaluates the consumer of a
benchmark, only the benchmark.

**Not restricted:** the benchmark's internal language, framework, database,
messaging system, or deployment tooling. Only the five contracts in Section 3
are fixed. Two conforming benchmarks may share nothing internally.

## 2. Conformance Model

Conformance is a two-layer model. The layers answer different questions and
are never merged into one result.

| | Question | Result form |
|---|---|---|
| **Layer 1 - Conformance** | Does the benchmark expose the five interfaces and honour their contracts? | Pass / Fail |
| **Layer 2 - Quality Profile** | What kind of benchmark is it? | A profile - a set of separate values |

**Layer 1 is the only pass/fail gate in this Standard.** Layer 2 never
produces a pass, a fail, a grade, or a score. See Section 6.

### 2.1 Layer 1 is behavioral, not nominal

A benchmark does not conform by having an endpoint at each of the required
names. It conforms by **behaving according to the contract** at each name.
An implementation that exposes `scale(service_id, replicas)` but does not
change the running replica count does not conform.

This is the property that makes conformance checkable instead of a
formality: every operation in Section 3 has an observable effect, and the
Evaluator checks the effect, not the presence of the name.

## 3. Layer 1 - The Five Interfaces

All five MUST be present and MUST honour their contracts.

Four are **behavioral contracts**: the operations are fixed, the
implementation behind them is free. One - Metadata - is a **data contract**:
the required fields are fixed, and it defines no operations.

### 3.1 Metadata (data contract)

The benchmark MUST declare:

| Field | Content |
|---|---|
| Service list | Every service that makes up the benchmark |
| Dependency topology | The links between services, each marked **sync** or **async**, and links to **databases** and **caches** identified as such |
| Declared SLO per service | The author's stated service-level objective for each service |
| Declared resource requirements | The resources the benchmark asks for |

**Declared values are claims, not facts.** The Evaluator reports every
declared field **as-is, unmodified, labeled as the author's claim**. In
particular the declared SLO MUST NOT be used to classify service state during
capacity testing - see [Capacity Testing](03-capacity-testing.md) §5 for the
full reasoning.

The dependency topology declared here is the input to the Architecture
Profile (Section 4.1); it is read from the declaration, not inferred by the
Evaluator.

### 3.2 Metrics (behavioral contract)

```
Metrics Interface
    ├── list_services()
    ├── get_metrics(service_id)        → latency, error rate, offered rate, served throughput
    └── get_resource_usage(service_id) → CPU, memory, replica count
```

- `list_services()` MUST enumerate the services the benchmark is composed of.
- `get_metrics(service_id)` MUST report, for that one service: latency, error
  rate, **offered rate**, and **served throughput**.
- `get_resource_usage(service_id)` MUST report, for that one service: CPU,
  memory, and replica count.

**Offered rate and served throughput are two distinct required values, not one
value under two names.** A benchmark that reports the same number for both
does not satisfy this contract. The distinction is defined in
[Capacity Testing](03-capacity-testing.md) §3 and is load-bearing for every
capacity result in this Standard.

Metrics MUST be available **per service**, not only at the system front door.
Per-service measurement is what makes the Capacity Profile possible.

### 3.3 Workload (behavioral contract)

```
Workload Interface
    ├── start()
    ├── stop()
    ├── set_rate(rate)
    └── get_status()
```

These operations control **traffic**.

- `start()` MUST begin generating load.
- `stop()` MUST cease generating load.
- `set_rate(rate)` MUST change the offered load to the requested rate.
- `get_status()` MUST report the workload generator's current state.

`set_rate` is the operation the Evaluator drives the load ramp with, so its
effect MUST be observable through the Metrics interface's offered rate.

### 3.4 Lifecycle (behavioral contract)

```
Lifecycle Interface
    ├── install()
    ├── deploy()
    ├── scale(service_id, replicas)
    ├── teardown()
    └── status()
```

These operations control **the application's own running state**.

- `install()` MUST prepare whatever the benchmark needs before deployment.
- `deploy()` MUST bring the application up.
- `scale(service_id, replicas)` MUST change that service's replica count, and
  the change MUST be observable through `get_resource_usage(service_id)`.
- `teardown()` MUST bring the application down.
- `status()` MUST report the application's current running state.

**On the naming:** these are `deploy`/`teardown`, not `start`/`stop`, because
Workload already uses `start`/`stop` for traffic. One word meaning two
different things is exactly the ambiguity this Standard exists to remove.
Implementations MUST NOT re-introduce that collision by aliasing these names.

### 3.5 Fault (behavioral contract)

```
Fault Interface
    ├── inject(target, fault_type)
    ├── clear(target)
    └── status(target)
```

- `inject(target, fault_type)` MUST introduce the named fault at the named target.
- `clear(target)` MUST remove the fault, returning the target to its
  pre-injection condition.
- `status(target)` MUST report what faults, if any, are active at that target.

This interface is what makes the Resilience Profile (Section 4.2) measurable
rather than a documentation claim.

> **Not fixed by v3:** the set of valid `fault_type` values. v3 requires the
> operation, not a fault taxonomy. See [Open Decisions](04-open-decisions.md).

## 4. Layer 2 - The Quality Profile

Layer 2 describes a benchmark. It does not rank it. Each of the four profiles
below is reported separately and none is combined with another.

### 4.1 Architecture Profile - structure

Objective, no judgment. Measured directly from the declared topology:

- Number of services
- Dependency depth
- Fan-out
- Fan-in
- Synchronous dependencies
- Asynchronous dependencies
- Database dependencies
- Cache dependencies
- Critical paths
- Single-dependency components / structurally critical dependencies

> **Not fixed by v3:** how *dependency depth* and *critical paths* are computed
> when the declared topology contains a circular dependency. v3 lists both
> metrics without defining either, and is silent on cycles entirely - on a
> cyclic graph, depth is unbounded and "the critical path" has no unique
> referent. A benchmark MAY declare a cyclic topology (nothing in v3 forbids
> one), so this is reachable, not hypothetical. See
> [Open Decisions B13](04-open-decisions.md).
>
> Until it is decided, a cycle in the declared topology is reported as a
> structural characteristic of the architecture. It is **not** a conformance
> failure: Layer 1 fixes the five interfaces and their contracts, and acyclicity
> is not among them.

**Realism evidence (secondary, optional).** Where published production data
exists - large-scale trace studies, for example - the Architecture Profile MAY
be shown alongside it as context. This is supporting evidence only.

**Realism is never defined as "distance from a reference company's numbers."**
The Standard MUST NOT derive a realism score, rank, or pass/fail from such a
comparison.

### 4.2 Resilience Profile - behavior under stress

Architecture is structure; resilience is behavior. They are reported
separately because a benchmark can have deep, realistic structure and still
collapse under stress, or the reverse.

Measured using the Fault interface:

- Are timeouts, retries, or circuit breakers configured?
- Does a slow or failed dependency **degrade** the service, or take it down
  entirely?

### 4.3 Data Realism Profile

- Does the benchmark use a real database and cache with real queries, or
  mocked / hardcoded data?
- Is state reset and seeding handled through the Lifecycle interface?

### 4.4 Maintenance / Currency Profile

- Age of dependencies and runtime versions
- Compatibility with current observability tooling (cgroup v2, current metrics
  collectors, and equivalents)

**This profile has a shelf life.** It describes the benchmark *at the time it
was checked* and MUST be re-checked periodically. A Currency result MUST carry
the date it was measured, because unlike the other profiles it is not a
permanent property of the benchmark.

## 5. Capacity Testing

Capacity testing is specified in its own document:
**[Capacity Testing Method](03-capacity-testing.md)**.

It is the Evaluator's measurement procedure, and it produces the **Capacity
Profile** - per service, per resource dimension, computed from served
throughput and reported alongside raw resource allocation.

## 6. Reporting Rules (normative)

These rules apply to every result this Standard produces.

1. **Profiles, not single scores.** No result MUST be reduced to one number.
   A single combined score hides trade-offs and is easy to game by optimizing
   one number at the expense of everything else.
2. **No cross-profile aggregation.** Architecture, Resilience, Data Realism,
   Currency, and Capacity MUST NOT be blended, weighted, or averaged into a
   combined figure.
3. **Layer 1 is the only pass/fail.** Layer 2 MUST NOT emit a pass, fail,
   grade, letter, or rank.
4. **Declared values are labeled as claims.** Anything from the Metadata
   interface MUST be reported as-is and attributed to the author.
5. **Measured values are attributed to the Evaluator's own method**, and MUST
   NOT be derived from declared values.
6. **Raw measurements survive normalization.** Normalized ratios are reported
   *alongside* raw resource allocation, never in place of it.
7. **Served throughput, never offered load**, is the basis of every capacity
   number and every state classification.

## 7. Deliverables Governed by This Standard

| Deliverable | Role | Location |
|---|---|---|
| The Standard | This specification | [`docs/`](.) |
| The Evaluator | Checks a benchmark against this Standard, produces a report | [`Evaluator/`](../Evaluator) |
| Reference Benchmark | An application built to satisfy this Standard, proving it is implementable | [`Benchmark/`](../Benchmark) |

The Reference Benchmark's purpose is **existence proof**: it demonstrates the
Standard is implementable. It is not the definition of the Standard, and the
Standard MUST NOT be narrowed to whatever the reference implementation
happens to do.

## 8. What This Document Deliberately Does Not Say

v3 is silent on the following. They are listed here so the gaps are visible
rather than filled in silently, and they are tracked in
[Open Decisions](04-open-decisions.md).

- The **transport / wire form** of the five interfaces (HTTP, gRPC, CLI, or a
  Go interface a plugin implements).
- The **data format** of Metadata (file on disk, served endpoint, schema).
- **Units and time windows** for latency, error rate, offered rate, and served
  throughput.
- **Error and failure semantics** of the interface operations (what a
  conforming implementation returns when an operation cannot be satisfied).
- The **fault taxonomy** for `fault_type`.
- **Versioning** of the Standard itself and how a benchmark declares which
  version it targets.
