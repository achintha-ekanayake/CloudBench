# Brainstorm Intent: CloudBench Load Generator Design

## 1. Problem

CloudBench's Reference Benchmark currently drives load with `workloadgen.Generator`, which only supports a single constant rate — there is no way to describe or run a load profile (ramps, stages, spikes). The generator's ticker fires requests on a fixed clock with no bound on concurrency, so a slow or unresponsive target can cause unbounded per-tick goroutine spawning.

## 2. Chosen direction

A two-layer design:

- **External profile-driving component**: a schedule/stage-driven load-profile runner that lives outside `workloadgen.Generator`. It drives load profiles entirely by calling the existing `set_rate` / `start` / `stop` HTTP API — it never bypasses the API or talks to the generator internals directly.
- **Internal `workloadgen.Generator` engine upgrade**: the generator itself is upgraded (not redesigned) by grafting proven traits from established load-testing tools (k6, Locust, Vegeta, wrk2, Gatling, Fortio) onto its existing open-loop firing model.

## 3. Scope (MoSCoW)

**Must**
- External stage-driven profile runner that calls `set_rate` to execute a profile.
- Bounded/capped internal firing engine in `workloadgen.Generator` (fixes the unbounded-concurrency risk).

**Should**
- Generator self-reports achieved-vs-target rate (Fortio trait).
- Named ramp/hold/spike profile primitives layered on top of flat stage arrays (Gatling trait).

**Could**
- Vegeta-style durable, replayable results-artifact dump.
- Locust-style live mid-run steering UI (change a running profile without restart).

**Won't (this pass)**
- Bypassing `set_rate` to drive the frontend directly.
- Building the full Evaluator.

## 4. Key discoveries

- `workloadgen.Generator`'s ticker already fires on a fixed clock independent of request completion — it is already open-loop like wrk2; the Must-have fix is adding a concurrency bound, not a redesign of the firing model.
- The bounded-concurrency fix and the Fortio-style self-reported achieved-vs-target rate are a matched pair — one prevents the problem, the other makes it visible — not two independent features.
- The external profile runner is a legitimate minimal prototype of the future Evaluator's load-ramp driver, not throwaway scaffolding.

## 5. Explicitly out of scope

- Bypassing the `set_rate` API to drive load generation directly.
- Building the full Evaluator component.
