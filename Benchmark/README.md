# Reference Benchmark

**Deliverable 3 of 3.** An application built to satisfy the Standard, proving
the Standard is implementable.

**Status:** Documentation stage. No implementation yet - this directory holds
the component's scope and constraints only.

---

## Purpose

This is an **existence proof**. Its job is to demonstrate that a benchmark
application can expose all five Standard interfaces and honour their
contracts.

It is explicitly **not** the definition of the Standard. If the Reference
Benchmark and [the Standard](../docs/01-standard.md) disagree, the Standard is
correct and this implementation is the bug. The Standard must never be
narrowed to whatever this implementation happens to do.

## What It Must Expose

All five interfaces, behaving according to their contracts -
see [The Standard §3](../docs/01-standard.md#3-layer-1--the-five-interfaces):

| Interface | Kind | Operations |
|---|---|---|
| Metadata | Data contract | service list, dependency topology, declared SLO per service, declared resource requirements |
| Metrics | Behavioral | `list_services`, `get_metrics`, `get_resource_usage` |
| Workload | Behavioral | `start`, `stop`, `set_rate`, `get_status` |
| Lifecycle | Behavioral | `install`, `deploy`, `scale`, `teardown`, `status` |
| Fault | Behavioral | `inject`, `clear`, `status` |

Points that are easy to get wrong and are checked behaviorally:

- **Metrics reports per service**, not only at the front door.
- **Offered rate and served throughput are two distinct values.** Reporting
  the same number for both does not satisfy the contract.
- **`scale` actually changes the replica count**, observably through
  `get_resource_usage`.
- **Lifecycle uses `deploy`/`teardown`**, not `start`/`stop` - those belong to
  Workload and mean traffic.
- **`clear` restores the target** to its pre-injection condition.

## Implementation

**Language:** Go.

Nothing else about the internals is constrained. The Standard does not
restrict language, framework, database, or messaging system - only the five
contracts. That freedom is a property of the Standard, and this
implementation exercising it is part of what the existence proof demonstrates.

## Deliberately Undecided

Recorded in the [Open Decisions register](../docs/04-open-decisions.md), not
answered here:

- **Interface transport** (B1) - until this is fixed, "expose the Metrics
  interface" has no single concrete meaning to build against.
- **Metadata format** (B2) - where the declaration lives and in what schema.
- **Units and measurement windows** (B3) - what `get_metrics` actually returns.
- **Error semantics** (B4) - behavior when an operation cannot be satisfied.
- **Fault taxonomy** (B5) - which `fault_type` values this benchmark supports.
- **Scope** (B12) - how many services, and what domain they model.

B1, B2, and B3 block implementation. B12 shapes it.

## Related Documents

- [Locked Definition v3](../docs/00-locked-definition-v3.md) - source of truth
- [The Standard](../docs/01-standard.md) - what this must satisfy
- [Open Decisions](../docs/04-open-decisions.md)
