# Epic 5 Context: Drive Controlled Workload

<!-- Generated from planning artifacts. Regenerate with compile-epic-context if planning docs change. -->

## Goal

This epic gives an operator control over the traffic driven at the benchmark — starting it, stopping it, and adjusting its rate — and requires that adjusting the rate produces a visible, measurable change in the benchmark's own reported metrics. It exists to close the loop between "drive load" and "observe load": a capacity experiment is only useful if the rate you asked for is the rate the system can be shown to have received. This epic's own success criterion cannot be demonstrated without Metrics already working, so it is effectively built on top of that capability rather than standing alone.

## Stories

- Story 5.1: Start and stop traffic
- Story 5.2: Adjust the offered rate
- Story 5.3: Traffic redistributes after a scale-up

## Requirements & Constraints

- The benchmark must expose four Workload operations: `start()`, `stop()`, `set_rate(rate)`, `get_status()`, controlling generated traffic against the benchmark.
- `set_rate`'s effect must be observable through Metrics' offered rate (this epic's stated success criterion) — not through any internal generator counter.
- `start()`/`stop()` must measurably begin/cease traffic, and `get_status()` must reflect the generator process's real running state, independent of whether its target service actually exists.
- `start()` performs no precondition check against deployment state — if the target service isn't deployed, requests simply fail/time out and offered rate reads zero, but `get_status()` still correctly reports "running."
- `start()` while already running is idempotent (no duplicate generator spun up); `stop()` while already stopped is likewise idempotent — neither is an error.
- `set_rate()` called before `start()` is rejected (400 error envelope), not silently queued.
- `set_rate()` rejects any `rate <= 0` (400) — `stop()` is the correct call for zero, not `set_rate(0)`.
- No upper bound is enforced on `rate` — accepting a rate that exceeds a service's capacity is intentional; that is the point of a capacity experiment.
- The benchmark must not derive or expose a health/state classification anywhere in this surface — only real, measured/declared values.
- All failure responses use a consistent JSON error envelope paired with the matching HTTP status code (400/404/409 as applicable) — no endpoint returns 200 on failure.

## Technical Decisions

- Workload is exposed as HTTP/1.1 JSON endpoints on the control-plane (no gRPC, no CLI-only operations) — `start`/`stop`/`set_rate`/`get_status` are all reachable via the running control-plane's `serve` mode.
- The workload generator's HTTP client to its target service is a distinct client instance that must bound each connection's lifetime (≤5s) and set `IdleConnTimeout` short (≤1s here), with an idle pool sized to concurrency (AD-3, amended 2026-09-22; the old `MaxIdleConnsPerHost` ≤2 rule exhausted ephemeral ports under sustained load); `http.DefaultClient` unmodified must never be used. This is what allows traffic to redistribute onto newly-scaled pods rather than pinning to a stale Kubernetes Service connection — the mechanism Story 5.3 verifies. The same window (lifetime + `IdleConnTimeout`) applies symmetrically on scale-down (a dead pod's connections are replaced the same way).
- "Offered" is counted at the target service's own inbound HTTP edge (via the shared `metricsmw` middleware instrumented in that service), not by the workload generator itself — so verifying `set_rate`'s effect means reading `get_metrics(service_id)` on the receiving service, never a generator-side counter.
- Code for this capability lives in the control-plane's workload port/adapter (load generator adapter with the connection-recycling client) plus its HTTP handler — kept separate from Lifecycle, Metrics, and Fault per the control-plane/data-plane and ports-and-adapters split.

## Cross-Story Dependencies

- This epic requires Metrics (Epic 4) to already be functioning: Story 5.2's acceptance criterion is verified by reading `get_metrics()`'s offered-rate field, not by any Workload-internal signal.
- Story 5.3 requires Epic 2's `scale()` (full topology) to trigger the replica change it verifies traffic redistributes across.
- Within the epic, Story 5.2 (`set_rate`) depends on Story 5.1 (`start`) having been called first — calling `set_rate` before `start()` is an explicit error case. Story 5.3 depends on Story 5.1's generator already running when the scale-up occurs.
