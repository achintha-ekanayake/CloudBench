# The Evaluator - Design Document (Draft, derived from Locked Definition v3)

**Status:** Draft. Derived strictly from [Locked Definition v3](00-locked-definition-v3.md)
and [The Standard](01-standard.md). This document describes *what the Evaluator
must do*. Where v3 does not fix *how*, the question is deferred to
[Open Decisions](04-open-decisions.md) instead of being answered here.

---

## 1. Purpose

The Evaluator is a tool that **checks any benchmark application against the
Standard and produces a report**.

It evaluates the benchmark application. It does not evaluate autoscalers,
schedulers, or any other consumer of a benchmark, and it does not tune,
optimize, or fix the benchmark under test.

## 2. What the Evaluator Is Not

Stated explicitly because each of these is an easy thing to drift into:

- **Not a scorer.** It never emits a single combined number, grade, or rank.
- **Not a judge of traffic realism.** v3 replaces "was this traffic pattern
  realistic?" with direct measurement of behavior under a controlled ramp.
- **Not a consumer of the author's SLO for classification.** The declared SLO
  is reported, never used to classify state.
- **Not a front-door-only measurer.** Every measurement is per service.

## 3. Inputs and Outputs

**Inputs**

| Input | Source |
|---|---|
| The benchmark under test | Its five Standard interfaces |
| Declared metadata | The benchmark's Metadata contract |
| Run configuration | Evaluator settings for the load ramp and phases - the specific parameters are an [Open Decision](04-open-decisions.md) |

**Output**

A **report** containing:

1. Layer 1 conformance result - pass/fail, per interface, per operation.
2. Layer 2 quality profiles - Architecture, Resilience, Data Realism,
   Currency; each reported separately.
3. Capacity Profile - per service, per resource dimension, with raw resource
   allocation alongside.
4. Declared-vs-measured comparison - the author's declared SLO shown beside
   what the Evaluator measured, labeled informational.

The report's file format and structure are not fixed by v3 - see
[Open Decisions](04-open-decisions.md).

## 4. Evaluation Pipeline

```
   ┌─────────────────────────────┐
   │ 1. Conformance check        │  Layer 1 - pass/fail gate
   │    five interfaces,         │
   │    behavior not names       │
   └──────────────┬──────────────┘
                  │  (fail → report and stop; see §4.1)
                  ▼
   ┌─────────────────────────────┐
   │ 2. Static profiles          │  Architecture (declared topology)
   │    no load required         │  Data Realism, Currency
   └──────────────┬──────────────┘
                  ▼
   ┌─────────────────────────────┐
   │ 3. Baseline phase           │  minimal load, measured directly
   │    per-service latency      │  → Normal Operating Envelope
   │    and error rate           │
   └──────────────┬──────────────┘
                  ▼
   ┌─────────────────────────────┐
   │ 4. Load ramp                │  step → settle → classify every
   │    per-service state track  │  service independently → repeat
   └──────────────┬──────────────┘
                  ▼
   ┌─────────────────────────────┐
   │ 5. Fault phase              │  Resilience Profile via Fault
   │                             │  interface
   └──────────────┬──────────────┘
                  ▼
   ┌─────────────────────────────┐
   │ 6. Report                   │  profiles side by side,
   │                             │  never combined
   └─────────────────────────────┘
```

> **Not fixed by v3:** whether the fault phase runs before, after, or
> interleaved with the load ramp, and whether the ramp is repeated per fault.
> Tracked in [Open Decisions](04-open-decisions.md).

### 4.1 Conformance is a gate

Layer 2 measurements are read *through* the Standard's interfaces. If Metrics
does not honour its contract, every capacity number downstream is built on an
unreliable reading. So a Layer 1 failure is reported as a failure with the
specific unmet contracts named, and the Evaluator does not present Layer 2
results as if they were trustworthy.

Whether a partial Layer 2 run is attempted and clearly marked as
unverified-input, or skipped entirely, is an [Open Decision](04-open-decisions.md).

### 4.2 Checking behavior, not names

Each Layer 1 check MUST verify an **observable effect**, since the Standard's
conformance is behavioral:

| Contract | The effect that is checked |
|---|---|
| Metadata | Required fields present and internally consistent (topology references services that exist in the service list) |
| Metrics | Per-service values returned; offered rate and served throughput are distinct values |
| Workload | `set_rate` changes the observed offered rate; `start`/`stop` begin and cease traffic; `get_status` tracks reality |
| Lifecycle | `deploy` brings the app up; `scale` changes the replica count observed via `get_resource_usage`; `teardown` brings it down; `status` tracks reality |
| Fault | `inject` produces an observable fault; `clear` restores the prior condition; `status` reports what is active |

The exact tolerance and method for each check is an implementation matter, not
fixed by v3.

## 5. Measurement Rules the Evaluator Must Obey

These come straight from the Standard and are non-negotiable for any
implementation:

1. **Per service, always.** Never only at the front door.
2. **Served throughput, never offered load**, for every classification and
   every capacity ratio.
3. **The measured baseline is the only basis for classification.** The
   declared SLO is never an input to it.
4. **Every service is tracked for the whole run**, not just until the first
   one reaches FAILED.
5. **Raw resource allocation is always reported** alongside normalized ratios.
6. **Nothing is combined into a single score**, at any stage, including
   intermediate ones.

## 6. Report Requirements

The report MUST make the following distinctions visible on its face:

- **Declared vs measured** - every declared value labeled as the author's
  claim, every measured value attributed to the Evaluator's method.
- **Layer 1 vs Layer 2** - a pass/fail result and a descriptive profile are
  never presented as one verdict.
- **Soft ceiling vs hard ceiling** - the DEGRADED point and the FAILED point
  are separate figures.
- **Ratio vs raw** - normalized throughput-per-resource shown beside the raw
  CPU, memory, and replica allocation.
- **Currency measurement date** - because the Currency Profile expires.

A useful transparency figure falls out of the declared-vs-measured pairing for
free: how close the author's declared SLO was to what the Evaluator actually
measured. It is **informational, not a pass/fail gate**, and MUST be labeled
as such.

## 7. Implementation Notes

The Evaluator's implementation language and internal architecture are **not
fixed by v3**. The reference benchmark is being built in Go
(see [`Benchmark/`](../Benchmark)); whether the Evaluator shares that choice is
an [Open Decision](04-open-decisions.md).

What v3 *does* constrain, regardless of implementation:

- The Evaluator talks to the benchmark **only through the five Standard
  interfaces**. It MUST NOT depend on any benchmark-specific detail, since it
  must be able to evaluate *any* conforming benchmark, not just the reference
  one.
- It runs against a Kubernetes cluster, because the subject of evaluation is a
  Kubernetes benchmark application.

## 8. Open Questions Specific to the Evaluator

Carried in [Open Decisions](04-open-decisions.md):

- Load-ramp step size and settle time (v3 Open Decision 1)
- Statistical method for the Normal Operating Envelope (v3 Open Decision 2)
- Signals defining DEGRADED vs FAILED (v3 Open Decision 3)
- Termination condition for the ramp (v3 Open Decision 4)
- Report format and structure
- Behavior when Layer 1 fails
- Placement of the fault phase relative to the load ramp
- Implementation language and distribution form
