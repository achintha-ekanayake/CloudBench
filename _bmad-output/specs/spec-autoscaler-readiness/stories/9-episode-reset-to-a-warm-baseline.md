---
title: 'Episode reset to a warm baseline'
type: 'feature'
created: '2026-10-30'
status: 'draft'
route: 'dispatch'
baseline_commit: '6a8d69c61fd0fd855442792874e3e5fee49007a7'
review_loop_iteration: 0
context:
  - '{project-root}/_bmad-output/specs/spec-autoscaler-readiness/SPEC.md'
  - '{project-root}/_bmad-output/implementation-artifacts/epic-8-context.md'
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** A run cannot start from a known state (SPEC.md CAP-4). Replicas are wherever the last run or the last `scale` left them, the JetStream stream `CLOUDBENCH_CHECKOUT` keeps whatever `orders` did not consume, and nothing names the run that produced a given set of measurements -- so two episodes are not comparable and nothing says so.

**Approach:** One CLI operation that brings the application to a declared baseline: scale `catalog` (or any domain service) to N, wait until every pod is Ready and **measured** warm through `internal/warmjudge` -- CAP-3's one shared judgement, never the dial's declared marker -- purge the stream, and record a new episode id as cluster state. Refused while the autoscaler-owned flag is set, which is how CAP-4's "a run is active" is detected.

**Decided at planning (2026-10-30), not open:**
- **The refusal and the flag are the same signal.** CAP-4 refuses a reset while a run is active and CAP-5's flag is what marks an active run, so the reset reads `k8sclient.ReadAutoscalerOwnership` first and refuses with 409 when it is set. The reset therefore never scales while the flag is set, and needs no bypass of the `ScaleWith` guard: the clear-scale-re-set dance and the reset-only scale path that `deferred-work.md` offered as alternatives are both unnecessary. A read failure fails closed -- never flattened into "not owned".
- **`sustainedRounds` is derived, not chosen:** `Thresholds.SustainedRounds(interval)` over the threshold artifact's measured `warmSustainedFor` and the wait step's own sampling interval. No new tunable, and no second definition of warm.
- **The episode id is cluster state in its own ConfigMap**, following `autoscalerowned.go` exactly: presence plus a value, written by the CLI, surviving a control-plane restart, readable from `lifecycle status`. A fresh id is generated per reset and is opaque -- nothing parses it.
- **Reset is CLI-only** (AD-2's `scale()` exception, and `serve`'s Role is read-only), spelled as a positional verb in the existing `lifecycle` family, string flags only.
- **R24 is not this story's gate.** The reset waits for `warm`; it reports no Ready-to-warmed gap, so the back-dating floor and the post-latch-hold rule cannot affect it. Its ledger entry stays open against `internal/scaleout`, and names Story 8.12 rather than this story.
- **The backlog is purged by the CLI over a port-forward** (Open Question 1, option A). `k8s.io/client-go/tools/portforward` plus the `jetstream` client already in `go.mod`, so the reset stays one command, one process, the operator's own credentials. Verified at the gate: `k8s.io/client-go` is already a direct dependency and `github.com/moby/spdystream` -- the SPDY transport the port-forward needs -- is already an indirect one, so this adds imports and no module. The rejected alternative's premise was false (see the planning-gate record below): `serve` does **not** already reach NATS.
- **The caller offers the load; the reset refuses what it cannot judge** (Open Question 2, option A). The offered rate is a required flag. Pods already warm are seeded via `Judge.SeedPreWindowWarm` and the wait judges under `AuthorityMedian` once at least two are warm; with fewer than two warm it refuses unless the offered rate matches the per-pod load the threshold artifact's baseline was recorded at. This is the contract `cmd/scaleout-recorder` already ships -- the operator declares the conditions (`--conditions`, `--seed-prewindow-warm`), the tool measures and invents nothing -- and the reset is CAP-3's sibling, not a new convention.
- **The reset verifies served load, never `achieved_rate`** (`epic-8-context.md`:56, Story 8.7 Finding 24b). `achieved_rate` is the generator's open-loop send rate and read 199.96/200 while the service served 0.2 req/s, so nothing gating on it can detect a dead backend. The reset needs `calibration/check-run.py`'s served-load equivalent: each pod's own served rate, summed, against the offered rate.
- **The autoscaler-owned guard needs no bypass and no clear-scale-re-set dance.** The ledger's human decision (`deferred-work.md`, Story 8.8) is dissolved rather than answered: the flag marks an active run, a reset during an active run is refused, so every reset runs with the flag already clear and never scales while it is set. `setAt` keeps meaning when the run's ownership began.

## Boundaries & Constraints

**Always:** Warm is `internal/warmjudge`'s measured verdict over a threshold artifact supplied by path, with no defaults and no second implementation (AD-24). Pods already warm before the reset are seeded as the load-matched reference via `Judge.SeedPreWindowWarm`, as Finding 7 requires. Two consecutive resets leave the same observable state. The reset reports what it did per step, so a refusal names the step that refused. Every cluster rule the scale path already enforces -- service validation, replica validation, the lifecycle Lease, AD-13's envelopes -- is reached through `k8sclient.ScaleWith`, never restated.

**Never:** No new tunable that a measurement could supply instead. No `flag.Bool` anywhere. No second warm judgement, no reading the dial's declared `warm`, and no health label on any interface response (AD-16). No bypass of the autoscaler-owned guard. No change to `scale`, `deploy`, `teardown`, `install`, or to what `set_rate` accepts. The reset does not measure or report a Ready-to-warmed gap -- that is CAP-3's instrument, not this one.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|---|---|---|---|
| Clean reset | flag clear, replicas != N, messages queued | Scales to N, waits for N Ready and warmed, purges the stream, writes a new episode id; reports each step | N/A |
| Reset twice | a completed reset, then the same command | Same observable state: N ready and warmed replicas, empty backlog, a new episode id (the id is the one thing that changes) | Idempotent, no error |
| Run active | autoscaler-owned flag set | Refused with 409 `autoscaler_owned`-shaped envelope naming the flag and its `setAt`; nothing scaled, nothing purged, no new id | Guard precedes every mutation |
| Ownership unreadable | the marker read fails | Refused, reporting the read failure | Fails closed, never "not owned" |
| Already at N | flag clear, replicas == N and warm | Skips the scale, still waits, purges, writes a new id | N/A |
| Warm never reached | a pod stays `ready-warming` past the timeout | Fails, naming the pods still warming and their last verdict; the episode id is NOT written | The id marks a reached baseline, never an attempted one |
| Fewer than 2 warm pods, rate matches the baseline | reset from 0 or 1 warm replicas, offered rate == the artifact baseline's recorded per-pod load | Judges under `supplied-baseline` authority and waits normally | N/A |
| Fewer than 2 warm pods, rate does not match | reset from 0 or 1 warm replicas, any other offered rate | Refused before scaling, naming the offered rate, the baseline's recorded load and `recordedFrom` | The baseline is load-specific (Finding 5); it is never stretched to another rate |
| No offered load | the required rate flag is absent, or no traffic is flowing | Refused: `warmjudge.comparable` needs `ServedRatePerCPU > 0`, so an unserved pod yields no verdict and the wait could only time out | Refused client-side when the flag is absent; failed with the served-load reading when traffic is not arriving |
| Served load collapses mid-wait | offered rate is accepted but pods' own summed served rate falls far below it | Fails, reporting the served-load ratio rather than waiting out the timeout | Never gated on `achieved_rate`, which cannot see a dead backend (Finding 24b) |
| Malformed thresholds | artifact missing a required field | Refused before any cluster call, naming the field | Validated client-side first |

</frozen-after-approval>

## Planning-gate record (2026-10-30)

Both of this story's Open Questions were settled by human decision at the planning gate, before the spec froze. Kept here as the record of what was considered and what decided it, so the rejected options are not re-litigated and the two corrected premises are not re-inherited.

### 1. How the backlog is purged

`cmd/orders` creates `CLOUDBENCH_CHECKOUT` with a durable consumer and `FileStorage`, so an unconsumed backlog survives a pod restart, and `nats://nats:4222` is a ClusterIP the operator's host cannot route to.

- **A -- the CLI port-forwards and purges. CHOSEN.** One command, one process, the operator's credentials. Cost checked rather than assumed: `k8s.io/client-go` direct, `github.com/moby/spdystream` already indirect, `github.com/nats-io/nats.go v1.53.1` direct -- imports only, no new module. It does add the module's first port-forward.
- **B -- a control-plane endpoint purges in-cluster. Rejected, and its stated advantage does not exist.** This story's own earlier draft justified B with "`serve` already reaches NATS". It does not: only `cmd/checkout` and `cmd/orders` import `nats-io`, and `cmd/control-plane` and `internal/controlplane` carry no NATS reference at all. B therefore adds a NATS client to the control-plane binary *and* a new mutating endpoint, while AD-2 keeps `serve`'s Role read-only so the scale half stays CLI regardless -- leaving one operation split across two processes and two protocols.
- **C -- restart NATS or drop its volume. Rejected.** Not a purge: it destroys the stream's durability guarantee and the durable consumer's position with it.

### 2. At what offered load the warm wait is judged

Two mechanics set the shape of this answer, both in code rather than in prose:

- `warmjudge.comparable` requires `ServedRatePerCPU > 0` ("an idle pod is not a fast pod"), so a pod receiving no traffic yields **no verdict at all** -- a reset that waits for warm against an idle application waits out its timeout every time. The reset cannot be load-agnostic.
- `warmjudge.reference` uses the median across latched-warm pods only once `minWarmPodsForMedian` (2) qualify, and otherwise the supplied `warmBaseline` -- which `calibration/thresholds/go.yaml` recorded at 200 req/s offered, 250m CPU, single pod. Story 8.7's Finding 5 measured a fully warm pod reading 2.2% (Go), 5.3% (Python), 11.5% (Java) and 15.8% (Node) below that figure once it shares the rate, putting three of four runtimes under their own threshold while warm. Load-sharing pods therefore never latch, two warm pods are never reached, and the baseline keeps governing -- the circle `SeedPreWindowWarm` exists to break (Finding 7).

Note that SPEC.md:27 lists "a CAP-4 reset" among the fewer-than-two-warm-pods cases where the supplied baseline governs. That was written before Finding 5; the baseline is a bar a load-sharing pod cannot hold, which is why the reset refuses instead of waiting on it.

- **A -- the caller offers the load; the reset refuses what it cannot judge. CHOSEN.** Required rate flag, seed the already-warm pods, judge under median authority at two or more warm, refuse below that unless the offered rate matches the baseline's recorded per-pod load. Decided by precedent as much as by argument: `cmd/scaleout-recorder` -- CAP-3, whose judgement this story reuses -- does not drive load either, and records operator-declared `--conditions` because "node load and image-cache state have no honest reading from inside this tool".
- **B -- the reset drives the generator itself. Rejected.** Couples CAP-4 to workload control, every `set_rate` resets the achieved-rate window, and `achieved_rate` is the open-loop send rate (Finding 24b) -- gating a baseline on a figure that cannot see a dead backend.
- **C -- wait on Ready only, warm not measured. Rejected.** Fails CAP-4's success criterion, which is the story.

## Design Notes

**Why the reset never needs to scale while the flag is set.** CAP-4 says a reset during an active run is refused, and CAP-5's flag is the marker for an active run -- so the two rules compose: the flag is set during a run, the reset is refused, and every reset therefore runs with the flag clear. `deferred-work.md` recorded this as a human decision between a guard bypass and a clear-scale-re-set dance; both exist only if the reset has to scale while the flag is set, which it does not. Closed as dissolved at this story's planning gate (2026-10-30) with that reasoning rather than answered, so `setAt` keeps meaning when the run's ownership began.

**Why a new package rather than more `k8sclient`.** The reset is the first operation that composes three subsystems (scale, warm judgement, messaging) and the first that waits. `k8sclient` is a cluster-call library; putting a minutes-long wait loop in it would make every caller carry that. `internal/episode` depends on `k8sclient` and `scaleout` and is depended on only by `cmd/control-plane`.

## Verification

**Commands:**
- `make verify` (from `Benchmark/`) -- expected: pass, including the new tests.
- `go test -race ./internal/episode/ ./internal/controlplane/k8sclient/` -- expected: pass; the wait step owns a ticker and a clock, and the port-forward owns a goroutine and a ready channel.

**Manual checks (live cluster, after `make build-images` and `make load-images-kind`):**
- Scale `catalog` away from N and post orders to build a backlog, then, with the generator offering the baseline's recorded rate, run the reset: `kubectl get deploy catalog` reports N, the stream reports 0 messages, `lifecycle status` reports a new episode id.
- Run the reset from one warm replica at a rate the baseline was not recorded at: refused, naming both rates, with nothing scaled or purged.
- Run the reset with no traffic offered: refused or failed on the served-load reading, never silently waiting out the timeout.
- Set the autoscaler-owned flag and run the reset: refused, with all three observables unchanged.
