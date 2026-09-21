---
title: 'Clock-based pacer so the generator reaches the requested rate'
type: 'feature'
created: '2026-09-21'
status: 'done'
route: 'dispatch'
review_loop_iteration: 0
baseline_commit: '71b7769fcd4cb7f7a2b6420f4df60d34e12a3b26'
context:
  - '{project-root}/_bmad-output/specs/spec-load-profile-driver/SPEC.md'
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** `workloadgen.Generator` fires one request per `time.Ticker` tick, and a Go ticker delivers about 1000 ticks/s regardless of the interval asked for, so the generator falls short of any rate above ~1000 req/s (measured live: targets 1000/3000/6000 achieved 954/2351/3699, confirmed independently by `frontend`'s own offered rate). SPEC.md CAP-7.

**Approach:** Keep the ticker only as a wake-up signal. On each wake-up compute how many requests are due from the clock (`elapsed/interval - issued`) and fire them, capped at the free in-flight slots; anything due beyond that is dropped and counted as issued, so there is never a backlog. Also make `rateToInterval` saturate instead of overflowing, since the ticker ceiling that hid that bug disappears.

## Boundaries & Constraints

**Always:**
- Open loop: never delay or queue a send because of an earlier response; the in-flight bound may only drop a send.
- `SetRate` accepts every rate > 0, no upper or lower bound (AD-23); `TargetRate()` reports the exact value given.
- `AchievedRate()` keeps its meaning: requests that got an in-flight slot over the window; a dropped send does not count.
- Pacer state (epoch, issued count) is local to `run()`; no new `Generator` fields. `g.interval` stays the per-request period (about 22 white-box tests write it) and `Start()` must not reset it.
- `firedCount` grows once per wake-up by the number fired, under the existing lock, gated on `g.running` (the Story 4 race fix stays intact).
- Wake period is `clamp(interval, 1ms, 100ms)`. The floor bounds CPU and produces batches at high rates; the ceiling keeps a `SetRate` from a very slow rate taking effect within 100ms.
- Per wake-up, attempt at most `inFlightCapacity()` sends and stop at the first full-slot failure.

**Never:**
- Do not change `MaxIdleConnsPerHost` or AD-3 connection recycling.
- Do not change `fireRequest`, the HTTP API, or `Status()`.
- No `min(interval, 1ms)` wake period: it busy-loops at extreme rates.
- No hard cap on the rate `SetRate` accepts.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| Above the old ceiling | fast local server, `SetRate(3000)` and `SetRate(6000)`, run ~2s | `AchievedRate()` >= 85% of target | N/A |
| Below the old ceiling | `SetRate(100)` | request spacing and count match today's behavior | N/A |
| Saturated bound | `maxInFlightRequests` overridden small, server never responds | fired stops at the bound, extra due sends dropped, `AchievedRate()` < target | dropped, never queued |
| Rate change | `SetRate` while running | epoch and issued reset; new rate takes effect within one wake-up | N/A |
| Very slow to fast | `SetRate(0.0001)` then `SetRate(1000)` | fast rate takes effect within ~100ms, not after the old interval | N/A |
| Extreme high rate | `SetRate(2e9)` | accepted; sends per wake-up bounded by in-flight capacity; survives | N/A |
| Extreme low rate | `SetRate(1e-15)` | accepted; interval saturates, effectively never fires; does NOT flood | N/A |
| Stall | loop delayed (e.g. GC) | one bounded catch-up batch, the rest dropped; no unbounded burst | N/A |
| Stop mid-batch | `Stop()` during a wake-up | no `firedCount` growth after `windowEnd` freezes | N/A |

</frozen-after-approval>

## Code Map

- `Benchmark/internal/controlplane/workloadgen/workloadgen.go` -- `run()` (~476-535) is the only loop to change; `rateToInterval` (~424) gets the overflow saturation; `minTickerInterval`/`tickerSafeInterval` (~436-450) stay for the ticker's own safety. Reuse the existing `inFlight` semaphore, `g.mu`, `g.running`, `g.interval`, `g.firedCount`.
- `Benchmark/internal/controlplane/workloadgen/workloadgen_test.go` -- reuse `countingServer`, `newTestGenerator`, `waitForCount`; existing saturation test `TestGenerator_AchievedRateBelowTargetWhenSaturated` (~854) and `TestGenerator_SetRateExtremeValuesDoNotCrashTicker` (~384) must pass unchanged in intent (the latter gains an assertion).
- `_bmad-output/specs/spec-load-profile-driver/SPEC.md` -- CAP-7 is the contract; no edit needed.
- `Benchmark/ARCHITECTURE.md` -- "The generator bounds its own in-flight requests" sentence stays true; no edit unless wording implies a tick loop.
- Not to touch: `cmd/profile-runner`, `api/workload.go`, `fireRequest`, the HTTP client setup in `New`.

## Tasks & Acceptance

**Execution:**
- [x] `workloadgen_test.go` -- add the red test first: fast `httptest` server, `SetRate(3000)` then `SetRate(6000)`, run ~2s each, assert `AchievedRate()` >= 85% of target; run it and record that it FAILS on current code -- proves the test detects the defect
- [x] `workloadgen_test.go` -- add tests for the I/O matrix rows: saturated bound drops and stays below target, very-slow-to-fast rate change takes effect promptly, extreme-low rate does not flood (request count stays small), and a batch never exceeds `inFlightCapacity()`
- [x] `workloadgen.go` -- `rateToInterval`: saturate to the maximum `time.Duration` instead of overflowing; keep the doc comment accurate
- [x] `workloadgen.go` -- `run()`: replace tick-per-request with the clock-based pacer per Boundaries; update comments that describe the fixed-clock ticker
- [x] `workloadgen_test.go` -- extend `TestGenerator_SetRateExtremeValuesDoNotCrashTicker` so the 1e-15 case also asserts the generator is not flooding the server

**Acceptance Criteria:**
- Given a fast local target, when `SetRate(3000)` or `SetRate(6000)` runs for ~2s, then `AchievedRate()` is at least 85% of the target
- Given the in-flight bound saturates, when ticks are due, then `AchievedRate()` is below target and no request is queued or delayed
- Given `SetRate(1e-15)`, when it runs, then the target is not flooded and `TargetRate()` still reports 1e-15
- Given every pre-existing `workloadgen` test, when run unchanged, then all pass under `go test -race`

## Implementation Notes

- `workloadgen.go`: `run()` is now a clock-based pacer (`wakePeriod` = `clamp(interval, 1ms, 100ms)`; per wake-up `due = elapsed/interval - issued`, fired via the new `fireBatch` up to `cap(inFlight)`, the rest counted as issued and dropped). `rateToInterval` saturates to the maximum duration, and also saturates a NaN quotient, which the spec did not list. `fireRequest`, the client setup, the API and `Status()` are untouched.
- Batch cap uses `cap(inFlight)` rather than `inFlightCapacity()`: same value at `Start`, but `run()` never reads the test-overridden global.
- Red-first verified independently on the original implementation: `AchievedRate()` 1177 at a 3000 target and 1511 at 6000; the 1e-15 case flooded the target with 5718 requests; `rateToInterval(1e-15)` returned a negative duration. The overflow flood was a real existing bug hidden by the ticker ceiling.
- Matrix audit found two rows without a covering test and added `TestGenerator_StallProducesOneBoundedCatchUpBatch` and `TestGenerator_FastToSlowRateChangeResumesAtNewRate`. The review then found the first draft of the stall test (real HTTP against a local server, threshold 500) did not fail when the backlog was carried forward: two idle pooled connections kept the semaphore full, hiding it. It now uses an in-process instant `http.RoundTripper` (`roundTripFunc`) and a running epoch established first; carrying the backlog forward fails it with 1709 requests in the window against a 600 limit.
- Review patches (see Review Triage Log) added: `addFired` (the `g.running` accounting gate, now directly testable), a `stop` re-check before `fireBatch`, `TestGenerator_AddFiredOnlyWhileRunning`, `TestGenerator_RateChangeRestartsPacerEpoch`, `TestWakePeriod`, hardened `StopFreezesFiredCount`/`ExtremeHighRate...`/`SaturatedBound...`, corrected stale one-request-per-tick comments, and a README note on the burst pattern. Independently sabotage-verified: each of `issued += fired`, removing `epoch = now`, removing `issued = 0`, removing `wakePeriod`'s floor, and removing the `g.running` gate makes exactly its test fail; the correct code passes.
- Not observable: `fireBatch`'s stop-at-first-full-slot and the per-wake-up attempt cap bound loop iterations, not sends, so no test can see them through request counts. The earlier task line about "a batch never exceeds `inFlightCapacity()`" is therefore covered only indirectly (total sends against a blocked target equal the bound).
- Verified by me at the end: `go build`, `go vet`, `gofmt` clean; `go test -race ./internal/controlplane/workloadgen/... -count=5` passes; full `go test ./...` passes except `TestRunServeWith_MetricsAndResourceUsageRoutesReachDistinctHandlers`, which fails on untouched `development` too while a live benchmark is the kube context (logged in deferred-work).
- `README.md`: one word, "dropped ticks" -> "dropped sends", outside the spec's file list because the old wording became inaccurate.
- Removed the story/capability references the implementation added to code comments (including two "(CAP-2)" references caught in review).
- Timing-sensitive tests (`ReachesRequestedRate...`, `HoldsRateBelowOldCeiling`, the two new ones) take about 5s together and are skipped under `-short`; the 85% bar had headroom here.
- Not done yet: the live-cluster sweep (rebuild and `kind load` the control-plane image, rollout restart, then 1000/3000/6000 against the pre-fix 954/2351/3699).
- One phrase in the frozen Boundaries is garbled ("keeps a `SetRate` from a very slow rate taking effect within 100ms") and means "keeps a SetRate from a very slow rate taking effect promptly, within 100ms". The Matrix row states it correctly and the code follows the Matrix. Frozen text left unedited.

## Spec Change Log

## Review Triage Log

Three layers ran (blind-hunter, edge-case-hunter, verification-gap); none skipped. 31 findings in all. Layer keys: BH = blind-hunter, EC = edge-case-hunter, VG = verification-gap. Every claim below was checked against the code, and the test-gap claims against the sabotage runs done during implementation. Routed: 0 intent_gap, 0 bad_spec, so no loopback.

**Blind-hunter**
- BH1 `medium` `patch` -- `TestGenerator_StopFreezesFiredCount` cannot detect the `g.running` gate: `Stop()` waits for `run()` to exit before any test reads `firedCount`. Verified by VG's sabotage (gate removed, suite green). Fix: unexported `addFired` helper plus a direct unit test with `running` false and true.
- BH2 `low` `defer` -- `SetRate(NaN)`/`SetRate(+Inf)` pass the `<= 0` check. Pre-existing, and unreachable over HTTP (JSON cannot carry NaN/Inf; out-of-range numbers 400). Logged to deferred-work.
- BH3a `low` `reject` -- task "a batch never exceeds `inFlightCapacity()`" ticked without a test. The guard is unobservable through request counts (the loop already stops at the first full slot; the cap bounds iterations, not sends). Not fixable without a seam; Implementation Notes corrected instead.
- BH3b `false` -- frozen text says `inFlightCapacity()` while code uses `cap(inFlight)`. Same value at `Start`; already explained in the notes.
- BH3c `low` `reject` -- Code Map line numbers stale. Fix would edit this spec.
- BH3d `low` `reject` -- no `-race` run recorded in the story. Fix would edit this spec; the run (3x, passing) is now in Implementation Notes.
- BH3e `false` -- pending review/live check not named as a risk. The review is this log; the pending live sweep is named in Implementation Notes.
- BH4 `low` `patch` -- notes said story/capability references were removed, but new "(CAP-2)" references were added in `run()`/`fireBatch` docs. Verified. Removed; notes corrected.
- BH5 `low` `patch` -- stale one-request-per-tick comments in untouched code (`maxInFlightRequests`, `inFlightCapacity`, `requestTimeout`, `Stop()`/`Start()` docs, `AchievedRate()` caveat). Verified by grep; the `Stop()` doc is now factually wrong (a wake-up can leave a batch outstanding).
- BH6 `low` `patch` -- garbled/mis-wrapped comments (`run()` doc, `interval` field, the 1e-15 test block, the rate-test doc calling itself "the red test").
- BH7a `low` `patch` -- `SaturatedBound` and `StopFreezesFiredCount` lack `defer g.Stop()`, so a failed assertion leaks a firing generator. Verified.
- BH7b `maybe-false` `reject` -- 85%/[80,120] thresholds may flake under `-race`. Passed 3 consecutive `-race` runs (30s each) and the subagent's 5x; the one demonstrated timing weakness (EC9) is patched. Would need a loaded CI box to settle.
- BH8 `low` `reject` -- rate fidelity above ~1e6/s (interval truncated to whole nanoseconds). Unlikely to matter (the in-flight bound dominates far below that); the fix (pace from the float rate) would change the `g.interval` semantics ~22 white-box tests depend on.
- BH9 `low` `patch` -- the batched, bursty offered-load shape above ~1000 req/s and the per-wake-up bound are undocumented. README updated.
- BH10 `low` `reject` -- `SetRate` window/epoch skew and untested fast-to-faster change. The skew is accepted in Design Notes and bounded (one wake-up, at most 100ms); the fast-to-faster path uses the same reset covered by the new epoch test; the pre-existing `SetRateRacesStop`/`SetRateRacesStart` race tests pass under `-race` with the new loop.

**Edge-case-hunter**
- EC1 `low` `patch` -- `Stop()` and `ticker.C` both ready: `select` may pick the tick after `stop` closed, so a batch (up to `cap(inFlight)`) fires after `Stop()` began; the old loop fired at most one. Reachable. Added a `stop` re-check before `fireBatch`; the residual check-to-fire window is one bounded batch.
- EC2 `low` `defer` -- frequent `SetRate` at slow rates: each change restarts the epoch, so the next request waits a full new interval. Equivalent to the old behavior (`ticker.Reset` also waited a full new interval), so not caused by this change. Logged to deferred-work.
- EC3 `low` `reject` -- a batch fired under the old rate is counted in the new window. Accepted in Design Notes; bounded to one wake-up.
- EC4 `low` `reject` -- `SetRate` resets the window immediately but the epoch at the next wake-up (up to 100ms), so `AchievedRate()` skews briefly. Same accepted trade-off; the window is read over seconds.
- EC5 `low` `reject` -- below 10 req/s sends land on a 100ms grid. The 100ms ceiling was in the approved spec; the long-run rate is exact and only spacing jitter (<= 100ms) changes. The matrix row is about 100/s.
- EC6 `low` `defer` -- duplicate of BH2.
- EC7 `medium` `patch` -- `StopFreezesFiredCount` is vacuous: the generator starts at the default 1s interval, its first wake-up is ~100ms away, and `Stop()` at 5ms lands first. Verified by reading `Start`/`run`.
- EC8 `medium` `patch` -- the stall test can hit the rate-change branch (epoch reset, `due = 0`) instead of a real catch-up, because the first wake-up follows the stall. Patch establishes a running epoch first and re-verifies discrimination by sabotage.
- EC9 `low` `patch` -- `ExtremeHighRateStaysWithinInFlightBound` uses a fixed 100ms sleep against a ~100ms first wake-up plus 7 HTTP requests; can fail under load.
- EC10 `low` `patch` -- duplicate of BH7a.
- EC11 `low` `reject` -- duplicate of BH3a.
- EC12 `false` -- the 1e-15 "not flooding" assertion is too weak. It fails on the original code (5718 extra requests, reproduced independently); a wrapped negative interval fires immediately, well inside the window.
- EC13 `low` `reject` -- request spacing at 100/s is not asserted. Count is asserted within [80,120] and spacing is not part of CAP-7.
- EC14 `low` `patch` -- duplicate of BH5.

**Verification-gap**
- VG1 `medium` `patch` -- epoch reset unpinned: deleting only `epoch = now` leaves the suite green, though after a long run every `SetRate` would burst up to `cap(inFlight)` requests. Pre-verified by VG's throwaway test (burst of 12 vs none). New test required, sabotage-verified.
- VG2 `medium` `patch` -- duplicate root cause of BH1 (`g.running` gate unpinned).
- VG3 `low` `patch` -- `wakePeriod`'s 1ms floor untested (removing it leaves the suite green; it guards against a busy loop at extreme rates). `TestWakePeriod` table test.
- VG4 `low` `reject` -- `fireBatch`'s stop-at-first-full-slot and attempt cap unobserved. Filed as defer; rejected because no test can observe it through request counts without a fireRequest seam, and adding one for this is more than a direct correction. Recorded in Implementation Notes.
- VG-other1 `low` `patch` -- the post-release tail assertion in the saturated-bound test cannot fail on a carried backlog (threshold 175 above the reachable ~105) and its comment overstates it; also no `defer g.Stop()`. Comment reworded (the stall test pins no-backlog); `defer` added.
- VG-other2 `low` `patch` -- duplicate of BH6.
- VG-other3 `low` `reject` -- duplicate of EC5.


### 2026-09-21 -- `code-review` skill, PR #7

Six findings; no correctness bug in the pacing arithmetic.
- `medium` `patch` -- `addFired` only checked `g.running`, so after `Stop()` released `mu` and a new `Start()` began, the old generation's still-finishing `run()` could credit a batch (up to `cap(inFlight)`) to the new generation's `firedCount`. Verified reachable: `Stop()` unlocks before `wg.Wait()`. The same race existed with one request per tick; batching made the overshoot larger. Fixed: `addFired` takes the run's own `stop` channel and credits only if it is still `g.stop`. `TestGenerator_AddFiredIgnoresAStaleGeneration` fails (503 vs 3) with the check removed.
- `low` `patch` -- stale one-request-per-tick comments missed by the earlier pass: three in `workloadgen.go`, two in `cmd/control-plane/main.go`. Reworded.
- `low` `defer` -- collapse under sustained load from connection churn (`MaxIdleConnsPerHost = 2`). Already measured and recorded in deferred-work; the follow-up is a connection-lifetime cap on both hops.
- `low` `defer` -- a rate change restarts the epoch so a stage shorter than the new interval can starve. Already in deferred-work.
- `low` `defer` -- `SetRate` accepts NaN/+Inf. Already in deferred-work.
- `low` `reject` -- `g.mu` is taken twice per wake-up (interval read, then `addFired`), about 2000 acquisitions/s at the 1ms wake. Negligible cost; merging the two would delay accounting past `Stop()`'s freeze and add complexity.
- Verified: build, vet, gofmt clean; `go test -race ./internal/controlplane/workloadgen/... -count=3` passes; full suite passes except the known cluster-dependent serve test.

## Design Notes

**Pacer loop, per wake-up:**

```go
interval := g.interval (under lock); if changed: epoch=now, issued=0, ticker.Reset(wake)
due := int64(now.Sub(epoch)/interval) - issued
attempts := min(due, inFlightCapacity())
for i < attempts { select { case inFlight <- {}: fired++; go fire() ; default: break } }
issued += due            // fired + dropped: no backlog
g.mu.Lock(); if g.running { g.firedCount += fired }; g.mu.Unlock()
```

Reading `g.interval` before computing `due` keeps a `SetRate` from being paced against the old epoch. The one wake-up already in progress when `SetRate` lands may fire under the old rate; that is one bounded batch and the window already resets in `SetRate`.

**Consequence to know about:** with the ticker's accidental ~1000/s ceiling gone, an absurd rate (2e9) really offers as fast as in-flight slots free up, bounded by the 1000 slots, not by the timer. That is AD-23 working as written (no upper bound on the rate asked for); the bound protects the control-plane process, not the target.

## Verification

**Commands:**
- `cd Benchmark && go build ./... && go vet ./... && gofmt -l .` -- expected: clean
- `go test -race ./internal/controlplane/workloadgen/... -count=1` -- expected: all pass, including the new tests
- `go test ./... -count=1` -- expected: all pass except `TestRunServeWith_MetricsAndResourceUsageRoutesReachDistinctHandlers` while a live benchmark is the kube context (known, logged in deferred-work)

**Manual checks:**
- Live cluster: rebuild and `kind load` the `control-plane` image, `rollout restart deployment/control-plane`, then repeat the 1000 / 3000 / 6000 sweep and compare achieved rates against the pre-fix table (954 / 2351 / 3699).
