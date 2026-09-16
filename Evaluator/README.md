# The Evaluator

**Deliverable 2 of 3.** A tool that checks any benchmark application against
the Standard and produces a report.

**Status:** Documentation stage. No implementation yet - the design document is
[`docs/02-evaluator.md`](../docs/02-evaluator.md).

---

## Purpose

Check a benchmark application against [the Standard](../docs/01-standard.md)
and report the result as a set of profiles.

It evaluates **benchmark applications**. It does not evaluate autoscalers,
schedulers, or any other tool that *uses* a benchmark.

## What It Produces

1. **Layer 1 conformance** - pass/fail, per interface, per operation, checked
   behaviorally.
2. **Layer 2 quality profiles** - Architecture, Resilience, Data Realism,
   Currency. Each reported separately.
3. **Capacity Profile** - per service, per resource dimension, at both the soft
   and hard ceiling, alongside raw resource allocation.
4. **Declared vs measured** - the author's declared SLO shown beside what was
   actually measured, labeled informational.

Never a single combined score, at any stage.

## Rules It Cannot Break

From [the Standard §6](../docs/01-standard.md#6-reporting-rules-normative) and
[Capacity Testing](../docs/03-capacity-testing.md):

1. **Per service, always** - never only at the front door.
2. **Served throughput, never offered load** - for every classification and
   every ratio.
3. **The measured baseline is the only classification input** - the declared
   SLO is reported, never consumed.
4. **Every service tracked for the whole run** - not just until the first one
   reaches FAILED.
5. **Raw resource allocation always reported** alongside normalized ratios.
6. **No single score**, no cross-profile aggregation.
7. **Only the five Standard interfaces** - no benchmark-specific knowledge, or
   it can only evaluate one benchmark.

## Deliberately Undecided

Everything in [Section A of the Open Decisions register](../docs/04-open-decisions.md#section-a--open-decisions-from-locked-definition-v3)
- step size and settle time, the Normal Operating Envelope method, the
DEGRADED/FAILED signals, the termination condition - plus B1 (transport), B7
(report format), B8 (behavior on conformance failure), B9 (fault phase
placement), B10 (implementation language), and B11 (cluster assumptions).

A2 is the highest-leverage of these: every state transition and every capacity
ratio depends on it.

## Related Documents

- [Locked Definition v3](../docs/00-locked-definition-v3.md) - source of truth
- [Evaluator Design](../docs/02-evaluator.md) - the full design document
- [Capacity Testing Method](../docs/03-capacity-testing.md) - its measurement procedure
- [Open Decisions](../docs/04-open-decisions.md)
