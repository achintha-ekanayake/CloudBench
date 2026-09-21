---
id: SPEC-load-profile-driver
companions: []
sources: ["../../brainstorming/brainstorm-cloudbench-load-generator-design-2026-09-20/brainstorm-intent.md"]
---

> **Canonical contract.** This SPEC and the files in `companions:` are the complete, preservation-validated contract for what to build, test, and validate. Source documents listed in frontmatter are for traceability — consult them only if you need narrative rationale or prose color this contract intentionally omits.

# Load Profile Driver

## Why

CloudBench's Reference Benchmark can only drive load at a single constant rate today (`workloadgen.Generator`, Workload's `start`/`stop`/`set_rate`/`get_status`): there is no way to describe or run a load profile — a ramp, a hold, a spike, any pattern over time — without an operator manually re-calling `set_rate` at the right moments. Separately, the generator's own request-firing has no bound on concurrency, so an extreme configured rate against a slow or unresponsive target can grow unboundedly (an epic-5-retrospective finding, still open). And it cannot deliver the rate it is given: it fires one request per timer tick, and measured on 2026-09-21 a Go ticker delivers ~1000 ticks/s regardless of target, so against a live cluster targets of 1000/3000/6000 req/s achieved 954/2351/3699 — confirmed independently by `frontend`'s own offered rate, so the requests were genuinely never sent. This is a gap to close for anyone — a human operator today, the not-yet-built Evaluator tomorrow — who needs the benchmark to run a real capacity-testing load pattern rather than a flat line.

## Capabilities

- **CAP-1**
  - **intent:** An operator (or a future automated driver) can describe a load profile as a sequence of `{rate, duration}` stages and have it executed against the running benchmark automatically, end to end, using only the Workload interface's existing public contract (`start`/`set_rate`/`stop`) — never anything else.
  - **success:** Given an N-stage profile, running it produces exactly the expected sequence of `start`, then one `set_rate` call per stage at the correct value and time, then `stop` — and no call outside those documented Workload HTTP endpoints is ever made.

- **CAP-2**
  - **intent:** `workloadgen.Generator` bounds its own concurrent in-flight request-firing, so an extreme configured rate against a slow/unresponsive target cannot grow the generator's own resource usage without limit.
  - **success:** A stress test driving `SetRate` at an extreme rate against a slow/unresponsive target shows bounded (not unbounded/linear-growing) in-flight-request concurrency, while `SetRate` still accepts and reports the exact same requested rate unchanged — the accepted rate value itself is never narrowed or rejected by this fix.

- **CAP-3** *(should-have; lower priority than CAP-1/CAP-2)*
  - **intent:** The generator reports both its configured target rate and its actually-achieved rate, so a caller can tell "the target service is slow" apart from "the generator itself is the bottleneck."
  - **success:** Once CAP-2's concurrency bound is saturated (achieved rate < target rate), a test that saturates the bound shows the reported achieved rate visibly below the configured target rate.

- **CAP-4** *(should-have; lower priority than CAP-1/CAP-2)*
  - **intent:** The external profile format supports named stage primitives (ramp, hold, spike) in addition to raw `{rate, duration}` stages, so common shapes don't require hand-rolling a stage array.
  - **success:** A profile expressed via ramp/hold/spike primitives resolves to the identical underlying stage sequence an equivalent hand-written raw array would, demonstrated on a canonical ramp-up → hold → ramp-down scenario.

- **CAP-5** *(depends on CAP-1/CAP-6 and CAP-3)*
  - **intent:** Running a profile produces a durable artifact tying each stage's timing (start, end, configured rate) to the generator's own achieved rate during that stage, so a caller can correlate it against `get_metrics`/Prometheus afterward. Deliberately does not re-capture latency/error-rate/throughput itself — Metrics (Epic 4) already owns that; this is the index, not a second copy of Metrics.
  - **success:** After running an N-stage profile, one artifact exists naming the profile and, per stage, its start/end time and configured-vs-achieved rate, matching the stages actually executed.

- **CAP-6** *(depends on CAP-1)*
  - **intent:** An operator can name several independently-authored profile files and have the runner execute them back-to-back as one continuous run, without hand-merging them into a single profile file.
  - **success:** Given 2+ profile files, running them together executes every stage across all files in the given file order, end to end, with no stop/restart gap between files — the last stage of file N flows directly into the first stage of file N+1, verified by the same start-once/`set_rate`-per-stage/stop-once call sequence CAP-1 already tests, just spanning multiple input files.

- **CAP-7** *(depends on CAP-2 and CAP-3)*
  - **intent:** `workloadgen.Generator` offers the rate `SetRate` was given whenever the target and its own in-flight bound allow, instead of being limited by how many timer ticks the operating system delivers.
  - **success:** Against a fast local target at 3000/s and 6000/s, `AchievedRate` is at least 85% of the target; when the in-flight bound saturates, achieved still falls below target and is reported as such (CAP-2 and CAP-3 behavior preserved).

## Constraints

- The profile runner is a pure client of the existing Workload HTTP API (`start`/`set_rate`/`stop`/`status`) — it must never bypass `set_rate` to drive `frontend` directly, and must never reach into `workloadgen` internals. (Rules out pointing an off-the-shelf tool like k6/Locust/Vegeta straight at `frontend`, a design explicitly considered and rejected.)
- CAP-2's concurrency bound must never narrow the rate `SetRate` accepts or reject a high rate — AD-13/AD-23's existing "no upper bound on offered rate" rule is non-negotiable; the fix bounds the generator's own resource usage, never the caller-visible rate contract.
- Pacing is open-loop: the generator never delays a send because of an earlier response. CAP-2's bound may drop a send, never queue or delay it. (Rules out a closed-loop pacer, which would hide target slowness by lowering the offered load.)

## Non-goals

- Building the full Evaluator component. This profile runner is a minimal, reusable prototype of the future Evaluator's load-ramp driver — not the Evaluator itself.
- Bypassing the Workload HTTP API to drive `frontend` directly with an off-the-shelf load-testing tool (see Constraints).
- A Locust-style live mid-run steering UI (changing a running profile without restarting it) — deferred.
- CAP-5's results dump re-implementing latency/error-rate/throughput capture — that stays Metrics' job; CAP-5 only indexes stage timing and rate against it.
- Changing the generator's HTTP connection reuse (`MaxIdleConnsPerHost`, AD-3 recycling) — out of scope for CAP-7 unless measurement after the new pacer lands shows it is the next limit.

## Success signal

An operator can hand the profile runner a multi-stage load profile (e.g., ramp 10→200 req/s over 5 minutes, hold, ramp down) and walk away: the benchmark's offered rate visibly follows that shape end to end in its own Metrics, purely through calls the Workload interface already exposes — and doing so at an extreme stage rate does not cause the control-plane process's own resource usage to grow unboundedly. Each stage's offered rate matches its configured rate up to the generator's own bound.

## Assumptions

- Assumed `workloadgen.Generator`'s open-loop, fire-and-forget firing model is correct and preserved; CAP-2 adds a concurrency bound on top of it. The original assumption that its per-tick pacing was also correct did not hold above ~1000 req/s (measured 2026-09-21), so CAP-7 replaces the pacing mechanism only, not the firing model.
- Assumed the profile file/schedule format's exact shape (file format, CLI invocation, named-primitive syntax) is an implementation decision for Story Breakdown/build, not a spec-kernel commitment — CAP-1/CAP-4 constrain behavior, not file format.
- Assumed CAP-6's chaining is seamless (one `start()`/one `stop()` for the whole chained run, no restart between files) rather than restarting between each file — more useful for realistic testing and keeps CAP-5's results dump spanning one continuous run instead of needing to stitch multiple dumps together.
