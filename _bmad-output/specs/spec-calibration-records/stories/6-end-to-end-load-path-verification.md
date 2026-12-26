---
story_id: '6'
spec: spec-calibration-records
title: End-to-end load-path verification
created: '2026-12-26'
status: 'drafted'
route: 'dispatch'
---

# Story 10.6 — End-to-end load-path verification

> The rate the four-service path sustains at served share 1.0000 under the
> current connection-lifetime configuration. Depends on 10.1. A ladder
> prerequisite. — `epics.md`

Unblocked: Story 10.1 is done. A ladder prerequisite feeding
**10.7 → 10.8 → Story 9.14**, and Story 9.14 blocks five more.

## Why this is not a formality

Story 10.3's reference load carries four **binding conditions**, and the
third is `harness_saturation_ruled_out_by_evidence`. A binding condition is a
condition of *acceptance*: a baseline that ignores one is **incomplete**, not
merely unusual. Today nothing in the repository measures the load path's own
ceiling, so that condition is unmet by evidence for every figure the epic
has published. This story is what makes it meetable.

It also decides whether the ratified 200 req/s per pod is offered at all. If
the four-service path saturates below the rate a baseline requests, the
baseline measured the harness and not the service.

## What is being measured, declared before any run

**Served share** is the fraction of offered requests the path actually
served. The quantity sought is the **highest offered rate at which served
share remains 1.0000** — not the highest rate at which it is *close* to one.
`1.0000` is exact: any non-served request means the rate is above the
sustained ceiling, because an unserved request is unmet demand and the whole
point of the figure is the rate below which there is none.

**The path is all four services**, not `catalog` alone. A per-service figure
would not answer the question, because the ceiling is set by whichever hop
binds first and that hop is not known in advance.

**Connection lifetime is a named condition of the measurement, not a
variable.** The figure is only meaningful attached to the configuration it
was taken under, which is why the epic's own sentence says "under the current
connection-lifetime configuration". A later configuration change invalidates
the figure rather than scaling it.

## Declarations this story owes before it measures

Following the pattern Stories 10.3, 10.4b and 10.4c established — the rule is
fixed before the measurement, or it is a description of what already
happened:

1. **The sweep schedule** — the rate ladder, fixed in advance, and whether it
   is bisected or walked. Bisection assumes monotone served share; walking
   does not. The assumption must be stated and, if assumed, checked.
2. **The per-rate duration and repeat count**, with the steady-state
   selection rule from `records.json` applied unchanged. No new selection
   rule is introduced here.
3. **The refusals** — at minimum: a restart on the request path, a set
   autoscaler-owned marker, an existing HPA, and a co-tenant reading, each
   refusing the rate rather than being noted. Story 10.4b's campaign shows
   why: a masked failure reads as a measurement.
4. **The non-monotonicity rule** — what is reported if served share recovers
   above a rate where it fell. The honest answer is likely that the ceiling
   is the *lowest* rate at which it fell, with the recovery published beside
   it, but that must be declared rather than decided after seeing the data.
5. **Host isolation.** The researcher recorded host isolation as a
   **prerequisite for future authoritative calibration measurements**, so
   this story must record the isolation evidence per rate, not once at the
   start. This paragraph previously read that the Phase 2a co-tenant "has
   stopped (verified 2026-12-26: the cluster carries the `cloudbench`
   namespace and nothing else)". **That verification did not hold out the
   day, which is itself the argument for per-rate evidence.** Verified
   2026-12-26T13:16:41Z. Every instant here is read from docker's own UTC
   fields; the host runs at **UTC+0530**, and an earlier draft of this
   paragraph mislabelled a local wall-clock time as `Z`, which is exactly
   the error a per-rate isolation record has to not make:

   | instant (UTC) | event |
   |---|---|
   | 2026-12-25T07:38:50Z | `cloudbench-control-plane` started |
   | 2026-12-25T19:40:02Z | `drake-teastore-control-plane` stopped |
   | 2026-12-26T08:18:02Z | `drake-teastore-control-plane` started again |
   | 2026-12-26T08:40:06Z | `cloudbench-control-plane` SIGKILLed, exit 137 |

   The two clusters **alternate rather than overlap**, which is what makes
   the 22 minutes between the last two rows read as a deliberate swap: exit
   137 with `OOMKilled: false`, no kernel OOM kill, no memory limit and no
   restart attempt under an `on-failure` policy is the signature of a
   `docker stop` that outran its grace period — not a crash, and not
   resource pressure (14 GiB was available). The active kube context is
   `kind-drake-teastore`. So the host is **not** isolated, the CloudBench
   cluster is **down**, and a reading taken now would measure a co-tenanted
   host — or, worse, the wrong cluster. A once-at-the-start isolation check
   would have recorded "isolated" and been wrong by lunchtime.

## What blocks it

**An experimental budget has not been set.** The sweep's cost is the number
of rates times the per-rate duration times the repeat count, and none of the
three is declared. Every prior campaign in this epic had its budget approved
before execution, and the researcher's standing instruction reserves
experimental budgets for escalation. **The declarations above can be written
and tested without one; the sweep cannot start without one.**

## Acceptance

- The five declarations registered under a content hash, generated document
  beside them, in `make verify` — the idiom `records.py`, `criteria.py` and
  `vocabulary.py` share.
- The sweep driver records and judges nothing; the analyser judges and
  touches no cluster. Story 10.4b's split, which is what let its outcome be
  recomputed after the fact.
- The sustained rate reported **with** its connection-lifetime configuration,
  its isolation evidence and its refusals; a rate with no positive evidence
  is UNPROVEN, not a pass.
- Story 10.3's `harness_saturation_ruled_out_by_evidence` reported as met or
  unmet **by this evidence**, for each runtime measured.

## What this story does NOT close

- The replica ceiling (10.7) and the capacity ladder (10.8).
- Any baseline validity claim. `p95LatencyMsValid` stays false: the
  steadiness band is still provisional and Story 10.4's re-measurement is
  still owed.
- Story 10.4c's MME provisionality, which rests on 10.4b's NOT ESTABLISHED
  and not on anything this story measures.
