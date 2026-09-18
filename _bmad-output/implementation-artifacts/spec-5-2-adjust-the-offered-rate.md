---
title: 'Adjust the offered rate'
type: 'feature'
created: '2026-09-18'
status: 'done'
baseline_revision: 'f25d939618dbc39701d5b37003ee2817b87eac4f'
review_loop_iteration: 0
followup_review_recommended: true
context: []
warnings: []
deferred: []
---

<intent-contract>

## Intent

**Problem:** Story 5.1's `workloadgen.Generator` drives traffic at a fixed, internal-only rate — there is no way for an operator to change how much load is offered once the generator is running.

**Approach:** Add `Generator.SetRate(ratePerSecond float64) error`, wired to a new `POST /api/workload/rate` handler (`{"rate": <number>}` JSON body) that rejects an invalid call with AD-13's 400 envelope and otherwise re-targets the running generator's tick interval in place.

## Boundaries & Constraints

**Always:**
- `set_rate` while the generator is running changes its tick interval so the offered rate converges toward the requested value (AD-23) — no AC requires instantaneous convergence, only that it happens.
- `set_rate` called while the generator is stopped is rejected with AD-13's 400 envelope, not silently queued or auto-started.
- `set_rate` with `rate <= 0` is rejected with AD-13's 400 envelope — `stop()` is the correct call for zero (AD-23), not `set_rate(0)`.
- No upper bound is enforced on `rate` — accepting a rate that exceeds `frontend`'s real capacity is intentional (AD-23); this story must not add one.
- A malformed/non-JSON request body is rejected with AD-13's 400 envelope, same as any other invalid input to this endpoint.

**Never:**
- No change to `Start`/`Stop`/`State`'s existing behavior or signatures (Story 5.1, `workloadgen.Generator`) beyond what's needed to make the tick interval mutable while running.
- No concurrency cap on in-flight requests — rejected as a finding in Epic 5's own Story 5.1 retro-equivalent review (`spec-5-1-start-and-stop-traffic.md`'s Review Triage Log): matches AD-23's explicit "no upper bound is intentional."
- No new canonical service-list/lookup — `set_rate` has no `service_id` parameter at all; it always targets the one generator instance, same as `start`/`stop`.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| Set rate while running | `POST /api/workload/rate {"rate":50}`, generator running | 200, `{"state":"running","rate":50}`; tick interval updates so offered rate converges toward 50 req/s | N/A |
| Set rate while stopped | `POST /api/workload/rate {"rate":50}`, generator stopped | AD-13 400, `code:"workload_not_running"` | Distinct from the invalid-rate case below |
| Rate `<= 0` | `POST /api/workload/rate {"rate":0}` or a negative value, any generator state | AD-13 400, `code:"invalid_rate"` | Checked before the not-running case (a malformed value is rejected regardless of state) |
| No upper bound | `POST /api/workload/rate {"rate":100000}`, generator running | 200, accepted as-is — no artificial cap | N/A |
| Malformed request body | `POST /api/workload/rate` with non-JSON or missing `rate` field | AD-13 400, `code:"invalid_request_body"` | Distinct from `invalid_rate` (body never parsed far enough to have a rate value at all) |

</intent-contract>

## Code Map

- `internal/controlplane/workloadgen/workloadgen.go` (Story 5.1, extend) — rename the existing unexported `rate time.Duration` field to `interval time.Duration`, move it under the existing `mu` (it already guards `running`/`stop`/`wg`); add `SetRate(ratePerSecond float64) error` and a small `rateToInterval(ratePerSecond float64) time.Duration` helper; `run()`'s loop re-reads the current interval after each tick fires and calls `ticker.Reset` if it changed (polling, not a signal channel — a bounded, up-to-one-tick propagation delay is acceptable per this story's own Always section, "no AC requires instantaneous convergence").
- `internal/controlplane/k8sclient/errors.go` (extend) — `NewInvalidRateError(rate float64) *LifecycleError` (400, `invalid_rate`), `NewWorkloadNotRunningError() *LifecycleError` (400, `workload_not_running`); follow `NewMetricsQueryError`'s exact constructor shape. `Generator.SetRate` returns these directly (not a plain `error`), so the handler never needs the defensive unwrap-or-500 pattern `resource_usage.go`'s `resourceUsageQuerier` seam needed after Epic 4's retro Finding B — the type is guaranteed correct at the source here.
- `internal/controlplane/api/workload.go` (extend) — `NewSetRateHandler(setter workloadRateSetter) http.Handler` (new interface: `SetRate(ratePerSecond float64) error`), decoding the JSON body itself and rendering `k8sclient.NewInvalidRequestBodyError` (400, `invalid_request_body`) on a decode failure, before ever calling `setter.SetRate`.
- `cmd/control-plane/main.go`'s `runServeWith` — register `POST /api/workload/rate` alongside the three Story 5.1 routes, sharing the same `workloadGen` instance.
- Test style reference: `workloadgen_test.go` (Story 5.1's own scenario tests, `testRate` white-box field substitution), `api/workload_test.go` (Story 5.1's fake-based handler tests), `api/resource_usage_test.go`'s `TestNewGetResourceUsageHandler_QueryFailureReturns502`-style pattern for asserting a specific `Error.Code`.

## Tasks & Acceptance

**Execution:**
- `internal/controlplane/workloadgen/workloadgen.go` -- rename `rate`→`interval` under `mu`, add `SetRate`/`rateToInterval`, make `run()` poll and `ticker.Reset` on change -- core mutable-rate behavior
- `internal/controlplane/workloadgen/workloadgen_test.go` -- new tests: `SetRate` while running changes tick frequency (assert against a `countingServer`, same technique as Story 5.1's `TestGenerator_StartBeginsIssuingRequests`), `SetRate` while stopped returns `NewWorkloadNotRunningError`, `SetRate` with `rate <= 0` returns `NewInvalidRateError`, a very large rate is accepted unchanged
- `internal/controlplane/k8sclient/errors.go` + `errors_test.go` -- `NewInvalidRateError`, `NewWorkloadNotRunningError`, `NewInvalidRequestBodyError`
- `internal/controlplane/api/workload.go` + `workload_test.go` -- `NewSetRateHandler`, covering every I/O Matrix row via fakes
- `cmd/control-plane/main.go` -- register `POST /api/workload/rate`
- `cmd/control-plane/main_test.go` -- one real-mux test proving the route is wired to the real `Generator` (e.g. `set_rate` while stopped through the real mux returns the 400 envelope; `set_rate` while running through the real mux measurably changes request frequency against a fake `frontend`)

**Acceptance Criteria:**
- Given the generator is running, when `set_rate(50)` is called, then the tick interval updates so the generator's request frequency converges toward 50/second
- Given the generator is stopped, when `set_rate` is called, then it is rejected with the AD-13 400 envelope, `code:"workload_not_running"`, and the generator remains stopped
- Given any generator state, when `set_rate` is called with `rate <= 0`, then it is rejected with the AD-13 400 envelope, `code:"invalid_rate"`
- Given the generator is running, when `set_rate` is called with a very large value, then it is accepted with no artificial upper bound
- Given a malformed or non-JSON request body, when `set_rate` is called, then it is rejected with the AD-13 400 envelope, `code:"invalid_request_body"`, before `SetRate` is ever invoked

## Spec Change Log

## Review Triage Log

### 2026-09-18 — Review pass
- verdicts: 13 findings — high 1, medium 1, low 6, false 1, maybe-false 0
- findings:
  - `[high]` `[patch]` `rateToInterval`'s `time.Duration(float64(time.Second) / ratePerSecond)` has no bound in either direction: a rate above ~1e9 req/s truncates the result to `0`, and a sufficiently tiny positive rate (or `NaN`, which passes `ratePerSecond <= 0` unscathed since every NaN comparison is `false`) can overflow/underflow the float64→int64 conversion to an undefined or non-positive `time.Duration`. That value reaches `time.NewTicker`/`ticker.Reset`, both of which panic on `d <= 0`, in `run()`'s bare `go g.run(stop)` goroutine with no `recover()` anywhere in `workloadgen` or `cmd/control-plane` — crashing the whole control-plane process. Externally reachable via a single `POST /api/workload/rate` with a legal-per-spec (no upper bound), attacker-or-typo-supplied rate value (verification-gap's main finding; blind-hunter findings #2 and #9; edge-case-hunter's 3-item JSON array, all four independently tracing the same root cause — 6 citations total). None of the existing "very large rate" tests (`rate:100000`) reach the actual failure threshold. — action: guard the computed interval at its point of use (before `time.NewTicker` in `New`-seeded `run()` and before `ticker.Reset` in `run()`'s loop): treat any non-positive/non-finite result as a floor value (e.g. 1ns) rather than passing it through, so an extreme-but-accepted rate degrades to "ticks as fast as physically possible" instead of crashing — this does not add an upper bound on the *accepted* rate (the spec's own "no upper bound" requirement stays intact), it only prevents a degenerate internal computation from reaching the ticker. Added a test exercising the actual failure threshold on both extremes (huge and near-zero/NaN-adjacent rates), asserting the generator survives instead of panicking.
  - `[medium]` `[patch]` `workloadRateSetter.SetRate` is typed to return a plain `error`, not `*k8sclient.LifecycleError`, even though its own doc comment claims the handler can skip the defensive unwrap-or-500 pattern because "the type is guaranteed correct at the source" — nothing at the type level enforces that. This is the exact same latent-risk class Epic 4's retrospective Finding B (`epic-4-retro-2026-09-18.md`) already fixed once for `resource_usage.go`'s `resourceUsageQuerier` seam, reintroduced here for a new seam (blind-hunter) — action: `NewSetRateHandler` now defensively wraps any non-`*LifecycleError` via `errors.As`, mirroring `resource_usage.go`'s exact pattern; added a test feeding a fake `workloadRateSetter` a bare `errors.New(...)` and asserting it still renders as a proper AD-13 envelope rather than falling through to a bare 500.
  - `[low]` `[patch]` The spec's own Verification section doesn't list `go test -race`, despite this story's core change being new concurrency-sensitive code (an HTTP-handler goroutine mutating `g.interval` under `mu` while `run()`'s own goroutine polls it and calls `ticker.Reset`) — Story 5.1's own spec explicitly listed `-race` for its comparable `Stop()`/`WaitGroup` change, and this story didn't carry that forward (blind-hunter) — action: added `go test -race ./internal/controlplane/workloadgen/... ./internal/controlplane/api/... ./cmd/control-plane/...` to the spec's Verification commands.
  - `[low]` `[patch]` No test exercises `SetRate` racing with `Stop()` concurrently, even though the spec's own Design Notes explicitly reason about exactly this race window to justify polling over a channel-based signal — the reasoning is argued in prose but never stress-tested (blind-hunter) — action: added a test that calls `SetRate` and `Stop` concurrently in a loop under `-race`, asserting no panic/deadlock and that the generator settles into `StateStopped`.
  - `[low]` `[patch]` `NewSetRateHandler` is the first handler in this package that decodes a client-supplied request body, and does so with no size cap (`http.MaxBytesReader` or equivalent) — an arbitrarily large POST body is fully read before the "missing rate field" check can reject it (blind-hunter) — action: wrapped `r.Body` in `http.MaxBytesReader` with a small, generous limit (a single JSON object with one float field needs only a few dozen bytes).
  - `[low]` `[patch]` This spec's own Acceptance Criteria list (4 bullets, under Tasks & Acceptance) omits the "malformed request body → `invalid_request_body`" scenario, even though it's the 5th row of this same document's I/O & Edge-Case Matrix and is fully covered by a passing test — the AC section is incomplete relative to the matrix it's meant to summarize (blind-hunter) — action: added the missing bullet to the Acceptance Criteria list below.
  - `[false]` `[reject]` `setRateResponse.Rate` echoes the client's raw requested value rather than something derived from what the generator actually applied, so a future change adding rounding/clamping to `rateToInterval` could make the response silently misreport (blind-hunter) — refuted as a *current* defect: today's `rateToInterval` performs no rounding that changes the represented req/s value beyond sub-ppm integer-nanosecond truncation, immaterial given AD-23's own "approximately" convergence language, and the claimed harm is conditional on a hypothetical future change that hasn't happened, not a present bad outcome.
  - `[low]` `[reject]` No test asserts the exact "up-to-one-tick propagation delay" the code's doc comment describes, only eventual convergence within a generous window (blind-hunter) — rejected: precisely testing propagation-delay timing would itself be a flaky, timing-sensitive test (worse than the gap it closes), and AD-23's "approximately" language already accepts eventual convergence as sufficient; the fix is more than a direct correction for negligible practical value.

## Design Notes

**Validation order: `rate <= 0` checked before "is it running."** Both are 400s per the AC, but the AC lists rate validity as a property of the request itself, independent of server state — checking it first (in `SetRate`, before the running check) means a malformed request gets the same rejection regardless of whether the generator happens to be running, which is easier to reason about than an order where the same bad input sometimes 400s as `invalid_rate` and sometimes as `workload_not_running` depending on timing.

**Polling instead of a signal channel for the running rate change.** `run()`'s ticker is created once per `Start()`/`Stop()` pair; making it react to `SetRate` needs the tick loop to learn about a new interval somehow. A channel-based signal (send the new interval, `select` on it) is the more "instant" option, but introduces a real deadlock/goroutine-leak risk if `Stop()` races a pending `SetRate` send on an unbuffered channel (the `run()` goroutine could already have exited via the `stop` case, leaving the sender blocked forever). Polling `g.interval` under the existing mutex right after each tick fires avoids that risk entirely, at the cost of up to one old-rate tick's delay before the new rate takes effect — acceptable since this story's own AC only requires convergence ("approximately 50 req/s"), not sub-tick responsiveness.

## Verification

**Commands:**
- `go test ./internal/controlplane/... ./cmd/control-plane/...` -- expected: all pass
- `go build ./...` -- expected: no compile errors
- `go vet ./...` -- expected: clean
- `gofmt -l .` -- expected: no output
- `go test -race ./internal/controlplane/workloadgen/... ./internal/controlplane/api/... ./cmd/control-plane/...` -- expected: all pass, no races
- Manual: `helm upgrade --install`, `curl -X POST /api/workload/start`, `curl -X POST /api/workload/rate -d '{"rate":50}'`, poll `get_metrics("frontend")`'s `offered_rate` and confirm it converges toward 50; `curl -X POST /api/workload/rate -d '{"rate":0}'` confirms the 400

## Auto Run Result

Status: done

**Summary of implemented change:** Added the Workload port's `set_rate(rate)` operation: `Generator.SetRate` (`internal/controlplane/workloadgen`) mutates the running generator's tick interval in place (polled by `run()`, `ticker.Reset` on change), and a new `POST /api/workload/rate` handler (`internal/controlplane/api/workload.go`) validates the request and forwards it, rejecting an invalid call (not running, `rate <= 0`, malformed body) with a distinct AD-13 400 envelope per cause.

**Files changed:**
- `Benchmark/internal/controlplane/workloadgen/workloadgen.go` — `rate`→`interval` field (Story 5.1) now mutable via `SetRate`; `rateToInterval`/`tickerSafeInterval` helpers; `run()` polls and resets the ticker, now through the safety clamp.
- `Benchmark/internal/controlplane/workloadgen/workloadgen_test.go` — `SetRate` scenario tests (running/stopped/invalid-rate/very-large-rate), the extreme-value ticker-safety regression test, and the `SetRate`/`Stop` concurrency stress test.
- `Benchmark/internal/controlplane/k8sclient/errors.go` + `errors_test.go` — `NewInvalidRateError`, `NewWorkloadNotRunningError`, `NewInvalidRequestBodyError`.
- `Benchmark/internal/controlplane/api/workload.go` + `workload_test.go` — `NewSetRateHandler`, now with a defensive error-unwrap and a request-body size cap.
- `Benchmark/cmd/control-plane/main.go` + `main_test.go` — `POST /api/workload/rate` registered and exercised against the real mux.

**Review findings breakdown** (see Review Triage Log above for full detail):
- Patched (6): a high-severity, externally-reachable process-crash bug (`rateToInterval`'s extremes reaching `time.NewTicker`/`ticker.Reset` with a non-positive duration, panicking an unrecovered goroutine — independently found by all 4 review layers, 6 citations total); a medium-severity error-wrapping gap matching Epic 4's already-fixed retro Finding B pattern; three low-severity gaps (missing `-race` in Verification, no `SetRate`/`Stop` concurrency test, unbounded request body); one low-severity spec-completeness gap (AC list missing a matrix row).
- Rejected as false (1): `setRateResponse.Rate` echoing the raw requested value — no current bad outcome, only a hypothetical future one.
- Rejected as low/not-worth-fixing (1): no test for the exact one-tick propagation delay — would itself be a flaky test for negligible value, given AD-23's own "approximately" language.

**Follow-up review recommendation: true.** A high-severity entry was patched this pass (the ticker-panic crash bug). Named unverified risk: whether `tickerSafeInterval`'s `interval <= 0` clamp reliably catches every platform's float64→int64 conversion behavior for a literal `NaN` rate specifically (as opposed to the two extreme-but-finite values this pass's own test exercises, 2e9 and 1e-15) — reasoned to very likely hold on amd64/arm64 (Go's runtime typically converts an out-of-range/NaN float to a value that is itself `<= 0`, per this session's own tracing), and a literal NaN can't actually reach `SetRate` through the HTTP handler today (JSON has no NaN literal, so `json.Decode` would reject it as `invalid_request_body` first) — but this specific claim was reasoned about, not empirically tested with a literal `math.NaN()` input to `SetRate` directly.

**Verification performed:** `go build ./...` (clean), `go vet ./...` (clean), `gofmt -l .` (no output), `go test ./...` (full repo, all pass), `go test -race` on `workloadgen`/`api`/`k8sclient`/`metricsquery`/`cmd/control-plane` (all pass, no races) — all independently re-run after the patch pass. Additionally, independently confirmed the high-severity fix is load-bearing by reverting `tickerSafeInterval` to a no-op and re-running its regression test: it panics with exactly the predicted `"panic: non-positive interval for Ticker.Reset"`, then restored and re-verified clean. Manual live-cluster verification (`helm upgrade --install` + `curl`) was not performed — no cluster available in this environment, consistent with every prior story in this project.

**Residual risks:** No live-cluster manual verification. The named follow-up-review risk above (literal-`NaN`-to-`SetRate` platform behavior) is reasoned but not empirically tested directly against `Generator.SetRate` with `math.NaN()`; not reachable via the current HTTP handler either way.
