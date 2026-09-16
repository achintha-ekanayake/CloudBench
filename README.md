# CloudBench

A **standard** and an **evaluator** for Kubernetes benchmark applications
(Online Boutique, TeaStore, and similar), plus a **reference benchmark** that
proves the standard is implementable.

It evaluates the benchmark applications themselves — not autoscalers, and not
any other tool that *uses* a benchmark.

**Project stage: documentation.** No implementation has started. The
specification is locked at v3; several parameters are deliberately unresolved
and tracked in the [Open Decisions register](docs/04-open-decisions.md).

---

## The Three Deliverables

| # | Deliverable | What it is | Where |
|---|---|---|---|
| 1 | **The Standard** | A specification defining what a benchmark application must expose to be usable | [`docs/01-standard.md`](docs/01-standard.md) |
| 2 | **The Evaluator** | A tool that checks any benchmark against the Standard and produces a report | [`Evaluator/`](Evaluator) |
| 3 | **Reference Benchmark** | An application built to satisfy the Standard, proving it is implementable (Go) | [`Benchmark/`](Benchmark) |

## The Core Design Principle

**Profiles, not single scores.**

No part of this system reduces a benchmark to one number. Every result is
reported as a set of separate values, because a single combined score hides
trade-offs and is easy to game by optimizing one number at the expense of
everything else.

Three consequences that run through every document here:

- **Layer 1 (conformance) is the only pass/fail.** Layer 2 describes; it never
  grades.
- **Declared values are claims; measured values are facts.** They are reported
  side by side and never mixed — in particular, the author's declared SLO is
  never used to classify anything.
- **Served throughput, never offered load.** A system driven at 500 RPS whose
  service completes 320 RPS has a capacity of 320.

## Documentation

Read in this order:

| Document | What it covers |
|---|---|
| [Locked Definition v3](docs/00-locked-definition-v3.md) | **Source of truth.** The locked specification, verbatim. Everything else derives from it. |
| [The Standard](docs/01-standard.md) | The specification: two conformance layers, the five interfaces, the four quality profiles, the reporting rules |
| [The Evaluator](docs/02-evaluator.md) | Design document: pipeline, inputs and outputs, the rules it cannot break |
| [Capacity Testing Method](docs/03-capacity-testing.md) | Per-service measurement: offered load vs served throughput, the three-state model, the Capacity Profile |
| [Open Decisions](docs/04-open-decisions.md) | Everything not yet decided — v3's four, plus gaps found while documenting |
| [Glossary](docs/05-glossary.md) | Exact meanings, and the ambiguities they exist to remove |

## The Standard in Brief

### Layer 1 — Conformance (pass/fail)

Five interfaces, which must be **present and behaving according to their
contracts** — not merely present by name:

```
Metadata   (data contract)  service list · dependency topology · declared SLO · declared resources
Metrics                     list_services · get_metrics · get_resource_usage
Workload                    start · stop · set_rate · get_status          ← controls traffic
Lifecycle                   install · deploy · scale · teardown · status  ← controls the app
Fault                       inject · clear · status
```

What the benchmark uses internally — language, framework, database — is not
restricted. Only these five contracts are fixed.

### Layer 2 — Quality Profile (descriptive, never scored)

- **Architecture** — structure, measured from the declared topology
- **Resilience** — behavior under stress, measured through the Fault interface
- **Data Realism** — real database and queries, or mocks
- **Maintenance / Currency** — dependency and tooling currency (has a shelf
  life; must be re-checked)

### Capacity Testing

Rather than judging whether a traffic pattern was realistic, the Evaluator
measures behavior directly: a baseline phase at minimal load, then a stepped
ramp, classifying **every service independently** as

```
HEALTHY → DEGRADED → FAILED
```

from its own served throughput and latency. The run does **not** stop at the
first failure — that would hide every other service's ceiling. Results are
reported per service, per resource dimension, at both the soft (DEGRADED) and
hard (FAILED) ceiling, always alongside the raw resource allocation.

## Repository Layout

```
CloudBench/
├── README.md              this file
├── docs/                  the Standard and its supporting documents
│   ├── 00-locked-definition-v3.md   source of truth
│   ├── 01-standard.md
│   ├── 02-evaluator.md
│   ├── 03-capacity-testing.md
│   ├── 04-open-decisions.md
│   └── 05-glossary.md
├── Evaluator/             deliverable 2 — not yet implemented
└── Benchmark/             deliverable 3 — not yet implemented (Go)
```

## Contributing to the Documents

- [Locked Definition v3](docs/00-locked-definition-v3.md) is not edited in
  place. Changes to it happen by publishing a new version.
- Every other document derives from it. If a derived document contradicts v3,
  the derived document is wrong.
- Open questions go in the [Open Decisions register](docs/04-open-decisions.md)
  as questions. They are not resolved by writing an answer into a
  specification document.
