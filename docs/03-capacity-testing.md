# Capacity Testing Method (Draft, derived from Locked Definition v3)

**Status:** Draft. Derived strictly from [Locked Definition v3 §6](00-locked-definition-v3.md#6-capacity-testing).
Four parameters of this method are deliberately unresolved; they are marked
**OPEN** below and tracked in [Open Decisions](04-open-decisions.md).

---

## 1. The Problem This Replaces

The obvious way to evaluate a benchmark's capacity is to ask whether the
traffic it was tested with was *realistic*. That question has no defensible
answer - it invites an argument about what realistic means, and whoever picks
the reference wins the argument.

v3 replaces it. Instead of judging the traffic pattern, the Evaluator
**measures real behavior directly, per service, under a controlled ramp**.
The measurement stands on its own; no one has to agree on what realistic means
for it to be meaningful.

## 2. Method

1. **Baseline phase.** Run a short phase at minimal load. Record actual
   latency and error rate **per service**. This is the *measured baseline* -
   observed directly by the Evaluator, not declared by the benchmark author.
2. **Ramp.** Increase the offered load step by step.
   *(Step size and wait time between steps: **OPEN** - v3 Open Decision 1.)*
3. **Classify.** After each step, classify **every service's state
   independently**, using that service's own served throughput and latency.
4. **Continue.** Run until the termination condition is reached, recording
   every service's state transitions the whole way - not just the first
   service to reach FAILED.
   *(Termination condition: **OPEN** - v3 Open Decision 4.)*

## 3. Offered Load vs. Served Throughput

These are **not the same number**, and treating them as interchangeable
silently inflates capacity results. This distinction is the foundation of
every number in this document.

| Term | Definition |
|---|---|
| **Offered load** | The rate of requests arriving at a service's boundary - whether from the Workload interface directly or from an upstream caller. |
| **Served throughput** | The rate that service actually **completes successfully**, read from the Metrics interface. |

**Worked example.** The system is driven at 500 RPS. A service can only
process 320 RPS; the remaining 180 RPS queue, time out, or error. That
service's capacity is **320 RPS**, not 500. Reporting 500 would credit the
service with work it never completed.

> **Rule.** Every state classification and every Capacity Profile number is
> computed from **served throughput, never from offered load.**

Note that offered load is a **per-boundary** quantity. A service deep in the
topology sees the load its upstream callers actually pass to it, which is not
the rate the Workload interface was set to. This is why the Metrics interface
must report offered rate per service, not just the global drive rate.

## 4. State Model

Not a single break point. **Three states, tracked per service:**

```
HEALTHY → DEGRADED → FAILED
```

- **HEALTHY** - the service is operating within the Normal Operating Envelope
  derived from its own measured baseline.
- **DEGRADED** - the service has left that envelope but is still serving. The
  load at this transition is its **soft ceiling**.
- **FAILED** - the service is no longer serving acceptably. The load at this
  transition is its **hard ceiling**.

*(The exact signal or combination of signals - latency alone, error rate
alone, or both - that defines each transition: **OPEN**, v3 Open Decision 3.)*

## 5. Threshold Definition - Why the Declared SLO Is Excluded

The declared SLO from the Metadata interface is **not** used to define these
states.

**The reasoning, in full:**

An author could declare an unreasonably loose SLO - "p95 < 10s" - specifically
to make the benchmark look unbreakable. Any classification rule that consumes
that number inherits the weakness. And the obvious patch, a multiplier such as
"valid if within 3× baseline", does not fix it: it just moves the arbitrary
choice one level down and invites the same objection, *why 3× and not 2×*.

So the two are kept **fully separate**:

| | Source | Used for classification? |
|---|---|---|
| **Declared SLO** | The author's claim, via Metadata | **No.** Reported as-is, unmodified, labeled as the author's claim. |
| **Evaluator's classification** | The measured baseline only | **Yes.** Built independently of anything the author declared. |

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

*(The statistical method that turns the measured baseline into a Normal
Operating Envelope - a percentile margin, a variance-based band, a
change-point method - is **OPEN**, v3 Open Decision 2.)*

### 5.1 The transparency figure that falls out for free

Because the declared SLO and the measured result are reported **side by side**,
a useful figure appears at no extra cost: *how close the author's declared SLO
was to what the Evaluator actually measured*.

This comparison is **informational, not a pass/fail gate**. It describes the
author's calibration. It does not gate conformance, and it does not feed back
into classification - doing so would re-introduce the exact dependency
Section 5 removes.

## 6. Termination Condition

The experiment **does not stop the moment one service reaches FAILED.** Doing
so would cut off measurement of every other service before its own ceiling is
found.

Every service is tracked independently against the same offered-load ramp, and
the run continues until a separately defined termination condition is met -
not until the first failure:

```
                    Load
                      │
Service A ── H ── H ── D ── D ── F
Service B ── H ── H ── H ── D ── D
Service C ── H ── D ── F
                      │
                      └── experiment continues
```

Service C reached FAILED early; A and B are still being measured. Stopping at
C would have hidden both of their ceilings.

**OPEN (v3 Open Decision 4):** the exact condition - all services reach
FAILED, a maximum load ceiling, a maximum duration, or some combination.

## 7. The Capacity Profile

Reported **per service, per resource dimension - not one number**:

| Resource | Metric |
|---|---|
| CPU | Served throughput per CPU core |
| Memory | Served throughput per GB |
| Replicas | Served throughput per replica |

Each ratio is computed **twice**: once at the point the service reaches
DEGRADED (**soft ceiling**) and again at FAILED (**hard ceiling**) - using
served throughput, never offered load.

So per service the profile carries, at minimum:

```
Service X
├── soft ceiling (DEGRADED)
│   ├── served throughput per CPU core
│   ├── served throughput per GB
│   └── served throughput per replica
├── hard ceiling (FAILED)
│   ├── served throughput per CPU core
│   ├── served throughput per GB
│   └── served throughput per replica
└── raw resource allocation  ← always present, never replaced
    ├── CPU actually given to the cluster
    ├── memory actually given
    └── replica count actually given
```

### 7.1 What normalization does and does not buy

These normalized measurements **improve comparability** across different
resource allocations while retaining the underlying raw measurements. They
**do not guarantee full comparability.**

CPU is not the only thing capacity depends on. A database-bound service can
have identical CPU usage and a completely different capacity ceiling depending
on storage or database configuration - and none of the three ratios above
capture that.

> **Rule.** Raw resource allocation - the CPU, memory, and replica count
> actually given to the cluster - is **always reported alongside the ratios,
> never replaced by them.**

## 8. Summary of Open Parameters

| # | Parameter | v3 Open Decision |
|---|---|---|
| 1 | Step size and wait time between load increases | 1 |
| 2 | Statistical method for the Normal Operating Envelope | 2 |
| 3 | Signal(s) defining DEGRADED vs FAILED | 3 |
| 4 | Termination condition for the ramp | 4 |

Until these are decided, any capacity run is a prototype and its numbers are
not comparable across runs that used different values.
