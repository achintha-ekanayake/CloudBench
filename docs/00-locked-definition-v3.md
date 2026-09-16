# Kubernetes Benchmark Standard - Locked Definition (v3)

> **Status:** Locked. This document is the source of truth for the project.
> It is reproduced here verbatim as authored. Every other document in this
> repository is a derivation of it and must not contradict it. If a
> derived document disagrees with this one, this one wins and the derived
> document is the bug.
>
> Changes to this document happen by publishing a new version (v4, …), not
> by editing v3 in place.

---

## 1. What This Is

A standard and an evaluator for **Kubernetes benchmark applications** (e.g. Online Boutique, TeaStore). It does not evaluate autoscalers or any other tool that uses a benchmark. It evaluates the benchmark applications themselves.

## 2. Three Deliverables

1. **The Standard** - a specification defining what a benchmark application must expose to be usable.
2. **The Evaluator** - a tool that checks any benchmark application against the Standard and produces a report.
3. **A Reference Benchmark** - an application built to satisfy the Standard, proving it is implementable.

## 3. Design Principle: Profiles, Not Single Scores

No part of this system reduces a benchmark to one number. Every result is reported as a set of separate values (a profile), because a single combined score hides trade-offs and is easy to game by optimizing one number at the expense of everything else.

## 4. Layer 1 - Conformance (Pass/Fail)

A benchmark must expose all five interfaces below **and behave according to their contract**, not merely have something present at each name. The Standard defines the observable operations; the internal implementation is free. This is what makes conformance checkable rather than a formality.

Four of the five are behavioral contracts (fixed operations, any implementation). Metadata is a data contract (fixed required fields, not operations).

**Metadata** (data contract)
Required fields: service list, dependency topology (sync/async, database/cache links), declared SLO per service, declared resource requirements. Reported as-is - see Section 6 for why the declared SLO is not treated as authoritative.

**Metrics**
```
Metrics Interface
    ├── list_services()
    ├── get_metrics(service_id)       → latency, error rate, offered rate, served throughput
    └── get_resource_usage(service_id) → CPU, memory, replica count
```

**Workload**
```
Workload Interface
    ├── start()
    ├── stop()
    ├── set_rate(rate)
    └── get_status()
```

**Lifecycle**
```
Lifecycle Interface
    ├── install()
    ├── deploy()
    ├── scale(service_id, replicas)
    ├── teardown()
    └── status()
```
Named `deploy`/`teardown` rather than `start`/`stop` to avoid colliding with the Workload interface's `start`/`stop` - those control traffic, these control the application's own running state. Same word, two different meanings, was exactly the kind of ambiguity this Standard is supposed to remove.

**Fault**
```
Fault Interface
    ├── inject(target, fault_type)
    ├── clear(target)
    └── status(target)
```

What the benchmark uses internally (language, framework, database) is not restricted. Only these five contracts are fixed.

## 5. Layer 2 - Quality Profile

### 5a. Architecture Profile (objective, no judgment)
Measured directly from the declared topology:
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

**Realism evidence (secondary, optional):** where published production data exists (e.g. large-scale trace studies), the Architecture Profile can be shown alongside it as context. This is supporting evidence, not the definition of realism. Realism is never defined as "distance from a reference company's numbers."

### 5b. Resilience Profile (separate from architecture)
Architecture is structure. Resilience is behavior under stress. Measured using the Fault interface:
- Are timeouts, retries, or circuit breakers configured?
- Does a slow/failed dependency degrade the service, or take it down entirely?

A benchmark can have deep, realistic structure (5a) and still fail badly under stress, or vice versa. These are reported separately.

### 5c. Data Realism Profile
- Does the benchmark use a real database/cache with real queries, or mocked/hardcoded data?
- Is state reset/seeding handled through the Lifecycle interface?

### 5d. Maintenance / Currency Profile
- Age of dependencies and runtime versions
- Compatibility with current observability tooling (e.g. cgroup v2, current metrics collectors)

This profile has a shelf life and needs to be re-checked periodically - it is not a permanent property of the benchmark.

## 6. Capacity Testing (per service)

Instead of judging whether a test's traffic pattern was realistic, the Evaluator measures real behavior directly, per service, not just at the front door.

### Method
1. Run a short baseline phase at minimal load. Record actual latency and error rate per service - this is the measured baseline, observed directly, not declared by the benchmark author.
2. Increase the offered load step by step.
3. After each step, classify every service's state independently, using that service's own served throughput and latency.
4. Continue until the defined termination condition is reached (see below), recording every service's state transitions the whole way - not just the first service to reach FAILED.

### Offered Load vs. Served Throughput
These are not the same number, and treating them as interchangeable silently inflates capacity results.

- **Offered load** - the rate of requests arriving at a service's boundary, whether from the Workload interface directly or from an upstream caller.
- **Served throughput** - the rate that service actually completes successfully, read from the Metrics interface.

Example: the system is driven at 500 RPS, but a service can only process 320 RPS - the rest queue, time out, or error. That service's capacity is 320 RPS, not 500. Every state classification and every Capacity Profile number in this document is computed from served throughput, never from offered load.

### Termination Condition
The experiment does not stop the moment one service reaches FAILED. Doing so would cut off measurement of every other service before its own ceiling is found. Every service is tracked independently against the same offered-load ramp, and the run continues until a separately defined termination condition is met - not until the first failure:

```
                    Load
                      │
Service A ── H ── H ── D ── D ── F
Service B ── H ── H ── H ── D ── D
Service C ── H ── D ── F
                      │
                      └── experiment continues
```

The exact termination condition (all services reach FAILED, a maximum load ceiling, a maximum duration) is not finalized yet (see Open Decisions).

### State Model
Not a single break point. Three states, tracked per service:

```
HEALTHY → DEGRADED → FAILED
```

### Threshold Definition
The declared SLO from the Metadata interface is **not** used to define these states - an author could declare an unreasonably loose SLO (e.g. "p95 < 10s") specifically to make the benchmark look unbreakable, and any rule that blends the evaluator's classification with that number inherits the same weakness. Trying to fix this with a multiplier ("valid if within 3× baseline") just moves the arbitrary choice one level down - it invites the same "why 3× and not 2×" objection.

So the two are kept fully separate:

- **Declared SLO** - reported as-is, unmodified, labeled as the author's claim. Not used for classification.
- **Evaluator's classification** - built only from the measured baseline, independent of anything the author declared:

```
Measured Baseline
      │
      ▼
Normal Operating Envelope   (defined by the Evaluator's own method)
      │
      ▼
    DEGRADED
      │
      ▼
     FAILED
```

Because both are reported side by side, a useful transparency metric falls out for free: how close the author's declared SLO was to what the Evaluator actually measured. That comparison is informational, not a pass/fail gate.

The exact statistical method for turning the measured baseline into a Normal Operating Envelope (e.g. a percentile margin, a variance-based band, a change-point method) is not finalized yet (see Open Decisions).

### Capacity Profile
Reported per service, per resource dimension - not one number:

| Resource | Metric |
|---|---|
| CPU | Served throughput per CPU core |
| Memory | Served throughput per GB |
| Replicas | Served throughput per replica |

Each ratio is computed at the point the service reaches DEGRADED (soft ceiling) and again at FAILED (hard ceiling), using served throughput - never offered load.

These normalized measurements improve comparability across different resource allocations while retaining the underlying raw measurements - they do not guarantee full comparability. CPU is not the only thing capacity depends on: a database-bound service can have identical CPU usage and a completely different capacity ceiling depending on storage or database configuration, which none of the three ratios above capture. For this reason, **raw resource allocation (CPU, memory, replica count actually given to the cluster) is always reported alongside the ratios, never replaced by them.**

## 7. Open Decisions

1. Step size and wait time between load increases.
2. Exact statistical method the Evaluator uses to turn the measured baseline into a Normal Operating Envelope (percentile margin, variance-based band, change-point detection, etc.).
3. Exact signal(s) that define DEGRADED vs FAILED - latency alone, error rate alone, or a combination.
4. Exact termination condition for the load ramp (all services reach FAILED, a maximum load ceiling, a maximum duration, or some combination).
