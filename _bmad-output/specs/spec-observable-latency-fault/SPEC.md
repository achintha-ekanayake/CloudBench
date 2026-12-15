---
id: SPEC-observable-latency-fault
companions: [probe-budgets.md]
sources: []
---

> **Canonical contract.** This SPEC and the files in `companions:` are the complete, preservation-validated contract for what to build, test, and validate. Source documents listed in frontmatter are for traceability — consult them only if you need narrative rationale or prose color this contract intentionally omits.

# Observable latency fault

## Why

A pain, and a deviation from the spine. AD-14 specifies `latency` as a *configurable* delay via tc/netem; `cmd/fault-daemon/main.go:76` ships it as `latencyDelay = "250ms"`, a fixed magnitude its own comment says was "chosen to be unambiguously visible in `get_metrics`'s p95/error-rate output … not tuned against any specific SLO." It was never held against the readiness-probe budget, and the probe wins: E1 run `20261214T154235Z-e1` records `replicas_ready` falling to 0 of 3 under an injected latency fault, Prometheus stops scraping unready endpoints, and both `offered_rate` and `served_throughput` read `0.00`. T1's Metrics row is therefore UNPROVEN, which by the harness's own rule makes the whole conformance run `is_measurement: false`, and the Fault row survives only because `analyse-e1.py` falls back to reading the effect through the readiness series instead of the RED channel the fault was sized for. The paper's conformance table is the first thing a reviewer reads, so the benchmark needs a latency fault that perturbs its target without silencing the port that measures it.

## Capabilities

- **CAP-1**
  - **intent:** An operator sets the latency fault's delay for a deployment, instead of inheriting one magnitude compiled into the daemon.
  - **success:** The rendered DaemonSet carries the configured value, and a live injection shows that value on the target's qdisc; the default renders the same delay the measured run of record used.
- **CAP-2**
  - **intent:** A delay that would push a faultable service out of its own Service is refused before it can reach a cluster.
  - **success:** A render carrying a breaching delay fails with a message naming the service, its budget and the arithmetic that produced it; a render at the shipped value succeeds. Both are covered by chart tests.
- **CAP-3**
  - **intent:** A pod under a latency fault keeps serving traffic through the Service it belongs to.
  - **success:** Across inject, the whole fault window and clear, `replicas_ready` holds at `replicas_desired` for the faulted service, read from the Metrics port and cross-checked against the API server.
- **CAP-4**
  - **intent:** The Fault interface is shown through the RED metrics it was designed to be observable in, not through a fallback channel.
  - **success:** Observed p95 rises at least 2× under the fault and returns within 1.5× of the healthy value after clear, with offered, served and p95 all non-zero throughout — no readiness-series fallback invoked.
- **CAP-5**
  - **intent:** E1 can decide the Metrics row on evidence strong enough to mean something, rather than on whichever sample happens to differ.
  - **success:** A recorded E1 run whose T1 shows five PASS rows and `is_measurement: true`, with the Metrics row carried by a faulted observation whose deficit exceeds the stated floor — the floor and its derivation recorded in the run artifact, and the row left UNPROVEN below it.

## Constraints

- The delay is a cluster-wide Helm value feeding a fault-daemon flag. AD-13's `inject` request schema and the daemon's `applyRequest` wire (`container_id` + `fault_type`) are unchanged.
- The bound is enforced at render time, mirroring AD-26's startup-burn guard: the chart fails rather than the cluster.
- The guard must not reuse `cloudbench.warmup.probeBudget`. That helper computes a *startup deadline* (`initialDelay + (failureThreshold-1) × period`, 12s for catalog); a steady-state fault is bounded by the *per-probe timeout*. Different quantity, different helper — see `probe-budgets.md`.
- `timeoutSeconds` is unreachable on the probes that carry a `probes:` block — values.yaml defines it as a closed three-key set — so it sits at Kubernetes' 1s default. The bound is computed against that default, and whoever makes the timeout configurable must teach the guard to read it.
- netem is applied as an egress root qdisc, so a probe pays the delay on SYN-ACK and response, not on SYN and request: the per-probe cost is about 2× the delay, not 4×. The multiplier is settled by measurement, not by this arithmetic alone.
- No probe may be widened to buy a larger fault room. values.yaml already states this for the startup burn; it binds here identically, because widening trades a render failure for a silent outage.
- `orders` carries its readiness timings as literals in `orders-deployment.yaml` and is a valid fault target under AD-18. Those timings move into a `probes:` block so the guard reads every field it checks from the same chart — AD-26's own principle — rather than covering three faultable services out of four.
- A probe-safe delay is necessary but not sufficient for CAP-5. `judge_metrics` decides independence from a strict inequality over one observation per phase, and `run-e1.sh` samples `fault_injected` only after `SETTLE` (45s); a latency fault that keeps pods Ready re-converges to `offered == served` once the pipeline has filled. The divergence lives in the rolling 10s window containing the injection transition, where the served count is short by roughly `rate × delay`.
- E1 takes an additional Metrics observation inside that transition window. Its position is justified by the queue the fault forms — expressing a queue is something two counters can do and one cannot — never by the verdict it produces. Sampling chosen for the difference it yields is evidence-selection.
- The Metrics row may not be carried by jitter. The faulted deficit must exceed a floor stated **by value** in `analyse-e1.py`, derived from `rate × delay` over the 10s window and pinned by a boundary case either side. Below the floor the row stays UNPROVEN. Without this, `offered 49.98 / served 50.01` passes exactly as a 2× separation does, and the change would trade a row that fails safe for one that passes on noise.
- Stated rather than hidden: even above the floor, a windowed deficit is consistent with a single counter sampled with lag — it shows a pipeline filled, not that two counters exist. The row's evidence is bounded, and the paper says so rather than claiming the interface is proven independent.
- The shipped delay value is an outcome of this work, not an input to it: no value ships before the run that produced it is recorded.

## Non-goals

- Per-injection fault magnitude. Useful for sweeping magnitude in later experiments; it changes the public request schema and needs a runtime refusal, and neither is required to close T1.
- Making `cpu-stress` observable. Measured 2026-12-14: injected on `catalog` at 50 req/s, p95 did not move (4.75 → 4.75 → 4.75) and the target's own CPU *fell* from 52 to 26 millicores, because the ephemeral container competes with the node rather than with the targeted container's share. A separate finding, recorded as a decision rather than a patch.
- Magnitudes for `packet-loss` and `abort`. Same hardcoded shape, not on T1's path.
- Measuring the queue amplification that OOMKilled `frontend` four times inside a latency fault window at 200 req/s. E1 is not where that gets measured.
- Any change to the fault phase's reduced 50 req/s rate, or removing `cpu-stress` as a `--fault-type` option.
- A green Metrics row at the cost of a meaningless one. Publishing T1 with Metrics UNPROVEN and a stated reason stays acceptable if the floor is not met; `is_measurement: false` is a true statement about a run that did not show the thing.

## Success signal

An E1 conformance run, committed to `Benchmark/conformance/runs/`, whose `T1.md` shows five PASS rows and `is_measurement: true`, produced with `latency` as the default fault type — and in which `replicas_ready` never left `replicas_desired` while the fault was active. The paper can then state all five interfaces as exercised end to end, with no row carried by a fallback channel and none marked UNPROVEN.

## Assumptions

- E1 keeps its 50 req/s fault phase, and `cpu-stress` stays reachable via `--fault-type`; only the default changes.
- Moving `orders`' probe timings into values is in scope here rather than deferred, on the grounds that a guard covering three of four faultable services is a hole rather than a milestone.
- The egress-only per-probe cost (~2× delay) makes a delay in the low tens of milliseconds the likely safe region at the shipped 1s probe timeout, but the figure that ships comes from the measured run.

## Open Questions

- Does `orders`' new `probes:` block join the same closed three-key set and the same render-time type checks as the other three? The existing checks iterate *dialled* services, and `orders` carries no warm-up dial.
- Does `cloudbench_requests_failed_total` land — the fix `deferred-work.md` already names for the inferred `error_rate` — which would let the Metrics row be judged on a three-counter identity (`offered − served ≈ failed`) instead of an inequality, and close the approximation at the same time? It is the only candidate that answers the single-counter objection above, and it changes instrumentation in all four domain services and AD-4's metric surface, so it is not this spec.
- Should the guard bound the delay against every faultable service's budget (the tightest wins, since the value is cluster-wide), or only against the service E1 targets? The tightest-wins reading is assumed.
