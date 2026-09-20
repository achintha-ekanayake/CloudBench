---
title: 'Bound the generator''s concurrency'
type: 'bugfix'
created: '2026-09-20'
status: 'done'
baseline_revision: 'ca8385ccbacfeeeb258df34d582a8319720c98fa'
review_loop_iteration: 0
followup_review_recommended: true
context: []
warnings: []
deferred:
  - summary: >-
      Under sustained saturation near the maxInFlightRequests default (1000),
      AD-3's low MaxIdleConnsPerHost (2) means most connections are dialed
      fresh rather than reused, risking ephemeral-port/fd churn at the top of
      that bound.
    evidence: |-
      Real secondary resource concern (2026-09-20 review pass, blind-hunter +
      intent-alignment): the concurrency semaphore already transitively bounds
      simultaneous connections too (at most one connection per in-flight
      request), so this is bounded, not unbounded -- but raising the idle
      pool to reduce churn would directly conflict with AD-3's own deliberate
      low-idle-pool requirement (a separate, non-negotiable constraint for a
      different reason: picking up newly-scaled pods quickly). Not a
      direct-correction fix; needs a real design decision if picked up.
    location: >-
      Benchmark/internal/controlplane/workloadgen/workloadgen.go (New's
      *http.Transport construction)
    severity: low
---

<intent-contract>

## Intent

**Problem:** `workloadgen.Generator`'s `run()` loop spawns an unbounded new goroutine per tick (`go g.fireRequest()`), so an extreme configured rate against a slow/unresponsive target can grow concurrent in-flight requests without limit, risking the control-plane process's own resource exhaustion (epic-5-retro-2026-09-18.md Finding E; spec-load-profile-driver `SPEC.md` CAP-2).

**Approach:** Bound concurrent in-flight `fireRequest` calls via a fixed-capacity semaphore (buffered channel) on `Generator`; a tick that finds the semaphore full silently drops that request (never queues/blocks), matching `fireRequest`'s own existing "dropped, not retried" failure model. `SetRate`'s accepted rate value is completely untouched.

## Boundaries & Constraints

**Always:**
- The concurrency bound must never change what rate `SetRate` accepts or reports (AD-13/AD-23, `SPEC.md` Constraints).
- A saturated tick is dropped non-blockingly — the ticker's own `select` loop (and thus `Stop()`'s responsiveness via `<-stop`) must never be delayed waiting for a semaphore slot.
- The bound is a named, documented, test-overridable package var (mirrors `cmd/fault-daemon`'s `faultDaemonPort` convention) — not hardcoded inline.
- `run()`'s existing rate-poll/`ticker.Reset` logic (Story 5.2) stays unchanged.

**Never:**
- No queueing/backpressure that fires a dropped tick's request late — dropped means dropped.
- No exported "achieved rate" reporting in this story — that is CAP-3's own separate story, not this one's scope.
- No change to `fireRequest`'s own body/behavior — only its caller in `run()` changes.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| Normal rate, healthy target | `interval=testRate`, fast `httptest.Server` | Every tick fires; concurrency stays well under the bound | N/A |
| Extreme rate, slow/blocked target | `interval=testRate`, target blocks indefinitely, small `maxInFlightRequests` override | Concurrent in-flight requests never exceed `maxInFlightRequests`; excess ticks silently dropped | N/A (dropped, not an error) |
| `SetRate` at any rate | any rate > 0 | Accepted/reported exactly as before this story — no narrower range, no rejection tied to the bound | Existing `invalid_rate`/`workload_not_running` errors unaffected |
| `Stop()` during saturation | Generator running, semaphore full | `Stop()` still returns promptly | N/A |

</intent-contract>

## Code Map

- `Benchmark/internal/controlplane/workloadgen/workloadgen.go` -- add a `maxInFlightRequests` package var (test-overridable) and an `inFlight chan struct{}` field on `Generator`, sized in `New()`; `run()`'s `case <-ticker.C:` gates `go g.fireRequest()` behind a non-blocking semaphore acquire, dropping the tick on saturation.
- `Benchmark/internal/controlplane/workloadgen/workloadgen_test.go` -- add `TestGenerator_BoundsConcurrentInFlightRequests`, driving a blocked-target stress scenario with `maxInFlightRequests` overridden small, asserting peak concurrency never exceeds the bound.

## Tasks & Acceptance

**Execution:**
- `workloadgen.go` -- add `maxInFlightRequests` var + `inFlight` field + gate `run()`'s fire-goroutine behind it -- bounds concurrency without touching `SetRate`
- `workloadgen_test.go` -- add `TestGenerator_BoundsConcurrentInFlightRequests` -- proves the bound holds under a slow/blocked target; existing `SetRate`-related tests must keep passing unmodified

**Acceptance Criteria:**
- Given a Generator running at a fast tick rate against a target that never responds, when in-flight requests reach `maxInFlightRequests`, then further ticks are silently dropped and concurrency never exceeds that bound
- Given any rate value `SetRate` already accepted before this story, when this story's fix is applied, then `SetRate` still accepts and reports that exact same value
- Given a saturated semaphore, when `Stop()` is called, then it still returns promptly

## Spec Change Log

## Review Triage Log

### 2026-09-20 — Review pass (blind-hunter, edge-case-hunter, verification-gap, intent-alignment)
- verdicts: 16 findings — high 0, medium 2, low 7, false 7, maybe-false 0
- findings:
  - `[medium]` `[patch]` (blind-hunter) `g.inFlight` is a single long-lived channel reused across every Start/Stop generation; `Stop()` only waits on `wg`, never on outstanding `fireRequest` goroutines releasing their semaphore slot — a `Start()` immediately following a `Stop()` against a slow/hung target can inherit a partially-occupied semaphore from the previous generation for up to `requestTimeout` (5s), silently reducing the new generation's effective concurrency budget. Verified real by direct trace; not "everyday use" in general but plausible during iterative load-profile testing (this tool's own primary use case involves slow/degrading targets). Action: applied — `inFlight` removed as a `Generator` field; `Start()` now allocates a fresh local channel per generation (mirroring `wg`) and passes it into `run()` as a third parameter, so acquire/release always reference the same generation's channel, never a field re-read.
  - `[low]` `[reject]` (blind-hunter) No metric/log distinguishes a saturation-drop from `fireRequest`'s own failure accounting, so an operator can't tell capacity-bound from target-down. Real, but out of scope by intent: this story's own intent is narrowly CAP-2 (bound concurrency) only, and achieved-vs-target rate reporting is explicitly CAP-3's own separately-tracked future story (`stories.yaml` id 4, `SPEC.md`).
  - `[low]` `[patch]` (blind-hunter + edge-case-hunter, merged — same root cause) `maxInFlightRequests` is used directly in `make(chan struct{}, maxInFlightRequests)` with no guard: a future override to `0` would silently drop every tick forever with no diagnostic, and a negative value would panic `make`. Currently unreachable in production (hardcoded to 1000, no setter), but the var is explicitly documented as "retunable later." Action: applied — a new `inFlightCapacity()` helper clamps `<=0` to `1`; called from `Start()` (not `New()`, since fix #1 above also moved channel construction there) at the one place sizing now actually happens.
  - `[low]` `[defer]` (blind-hunter + intent-alignment, merged — same root cause) The semaphore bounds concurrent goroutines/requests (and transitively bounds simultaneous connections too, since each `fireRequest` holds at most one connection), but under sustained saturation near the 1000 default, `MaxIdleConnsPerHost=2` (AD-3) means most connections are dialed fresh rather than reused, risking ephemeral-port/fd churn at the top of that bound. Real secondary concern, but raising the idle pool would directly conflict with AD-3's own deliberate low-idle-pool requirement (a different, non-negotiable constraint) — not a direct-correction fix. Recorded to `deferred` for future awareness; not currently tracked elsewhere.
  - `[false]` `[reject]` (blind-hunter) No component-level doc (`ARCHITECTURE.md`/`README.md`) mentions the new bound — refuted: checked `ARCHITECTURE.md` directly; it documents Workload at one sentence of capability level and mentions no other component's internal concurrency mechanism either (not the existing per-generation `WaitGroup` fix, not `SetRate`'s polling design) — omitting this one is consistent with the doc's own established scope, not a gap this diff introduces.
  - `[low]` `[reject]` (blind-hunter) `TestGenerator_BoundsConcurrentInFlightRequests` uses a fixed `time.Sleep(50 * testRate)` rather than a deterministic signal, a timing-based assertion window. Real, but rejected: this matches this exact test file's own long-established, previously-accepted convention used throughout nearly every other test in the package (`time.Sleep(N * testRate)`), not a new problem this story introduces, and the fix is more than a direct correction.
  - `[low]` `[patch]` (blind-hunter) The test only asserts `peak <= testMaxInFlight`, which would also pass under a (spec-forbidden) queueing implementation that capped concurrent processing at the bound while still queuing goroutines — it doesn't directly prove ticks are genuinely dropped rather than delayed. The actual code is independently verified correct (non-blocking `select`/`default`, no queue) by direct trace from two layers; this is a test-strengthening gap, not a code defect. Action: applied — added a `totalStarted atomic.Int64` counter incremented per handler invocation; after the peak/`Stop()` assertions, the test explicitly releases the blocked handlers, waits, and asserts `totalStarted` unchanged from its value at peak — a queueing implementation would let its backlog drain into new invocations once slots freed; a dropping one never does, since `Stop()` already halted new ticks first.
  - `[false]` `[reject]` (blind-hunter) No indication `-race` was run before this diff was put up for review — refuted: it was run, both by the implementing subagent (`go test -race -count=20` on the new test, `-race -count=3` on the package) and independently re-verified by this review pass's own Verify step, both clean.
  - `[medium]` `[patch]` (edge-case-hunter) In `TestGenerator_BoundsConcurrentInFlightRequests`, all three `t.Fatalf`/`t.Fatal` calls occur before the trailing `close(release)` statement; since `t.Fatal*` unwinds the goroutine immediately (running deferred cleanups only, never later plain statements), a failure on any of those three assertions means `close(release)` never runs, blocked handlers never unblock, and `t.Cleanup(srv.Close)` then blocks indefinitely in `httptest.Server.Close()`'s own `wg.Wait()` for the still-active connections — hanging the whole test binary on exactly the failure path the test exists to catch. Verified against real `net/http/httptest` source (`Close` force-closes only idle connections, blocks on active ones). Action: applied — a `sync.Once`-guarded `closeRelease` helper is deferred immediately after `release := make(chan struct{})`, so it always runs on any exit path; the same helper is also called explicitly mid-test (for the drop-vs-queue check above), with the `sync.Once` preventing a double-close panic.
  - `[false]` `[reject]` (intent-alignment) "Resource usage" (broad) vs. concurrent-goroutine count (narrow) as separate, unaddressed axes — refuted as an unaddressed-gap framing: bounding request concurrency transitively bounds simultaneous connections too (at most one connection per in-flight request), directly addressing Finding E's original unbounded-growth concern; folded into the connection-churn-at-scale finding above (same root cause) rather than double-counted as a distinct gap.
  - `[false]` `[reject]` (intent-alignment) Test uses a target that never responds rather than merely "slow" — refuted: a fully-blocking handler is a strict superset/harder case than a finite-but-slow one; proving the bound holds under permanent saturation necessarily proves it holds under any milder, self-clearing slow-target scenario too.
  - `[false]` `[reject]` (intent-alignment) Test simulates an extreme rate by shrinking the internal cap rather than calling `SetRate` with a literally extreme value — refuted: the semaphore's `select`/`default` code path is entirely decoupled from which numeric rate triggered a tick; shrinking a fixed threshold to make a boundary condition reachable in a fast, deterministic unit test is standard technique, matching this same file's own established `testRate`-shrinking convention and the `faultDaemonPort` override convention the diff's own comments cite.
  - `[false]` `[reject]` (intent-alignment) No test affirmatively re-asserts `SetRate`'s behavior is unchanged post-fix — refuted: the full pre-existing `SetRate` test suite (7 tests) was re-run against the modified file as part of this change's own verification (both by the implementer and independently by this review pass) and passed unmodified — that re-run is exactly the affirmative re-assertion the finding claims is missing.
  - `[false]` `[reject]` (intent-alignment) Drop-vs-queue-vs-block overflow policy is a design choice the intent text doesn't dictate — descriptive, not a defect: the story's own Design Notes already reasoned through and resolved this exact ambiguity (drop, matching `fireRequest`'s own established "dropped, not retried" model, and avoiding tick-timing/`<-stop`-responsiveness distortion), consistent with the codebase's existing conventions.
  - `[false]` `[reject]` (intent-alignment) Default cap value (1000) is asserted, not validated against real resource limits — refuted as a hidden gap: the story's own Design Notes already transparently discloses this exact limitation ("no live cluster available... generous, documented default"), matching this entire project's own repeatedly-accepted pattern for unverifiable-without-a-live-cluster constants (`crictl` JSON shape, tc/iptables error text, RBAC grants, etc.) — not new or hidden.

## Auto Run Result

**Summary:** `workloadgen.Generator`'s per-tick request firing is now bounded by a fixed-capacity, per-generation semaphore (default 1000, test-overridable), so an extreme configured rate against a slow/unresponsive target can no longer grow concurrent in-flight requests without limit — the rate `SetRate` itself accepts is completely unaffected. A saturated tick is dropped, never queued or retried. Fixes epic-5-retro-2026-09-18.md Finding E / spec-load-profile-driver `SPEC.md` CAP-2.

**Files changed:**
- `Benchmark/internal/controlplane/workloadgen/workloadgen.go` — added `maxInFlightRequests` (test-overridable) and `inFlightCapacity()` (guards `<=0`); `Start()` allocates a fresh per-generation semaphore channel and passes it into `run()`, which gates `fireRequest`'s goroutine spawn behind a non-blocking acquire, dropping the tick on saturation.
- `Benchmark/internal/controlplane/workloadgen/workloadgen_test.go` — added `TestGenerator_BoundsConcurrentInFlightRequests`, proving the bound holds under sustained saturation, `Stop()` stays prompt while saturated, and excess ticks are genuinely dropped (not queued) once the target unblocks.

**Review findings breakdown** (16 total across blind-hunter, edge-case-hunter, verification-gap, intent-alignment):
- **Patched (4):** cross-generation semaphore bleed (medium); unguarded `maxInFlightRequests` (low); test-hang-on-failure risk in the new test (medium); test didn't distinguish drop from queue (low).
- **Deferred (1):** TCP connection churn under sustained saturation, given AD-3's deliberately low idle-pool setting — real but conflicts with a separate non-negotiable constraint; recorded to frontmatter `deferred` for future visibility.
- **Rejected (11):** no saturation-drop metric (out of scope — CAP-3's own separately-tracked story); no `ARCHITECTURE.md` mention (false — that doc documents no other component's internal concurrency mechanism either); fixed-sleep test timing (low, matches this file's own pervasive pre-existing convention); no evidence `-race` was run (false — it was, independently reconfirmed); and 6 intent-alignment divergence points, all refuted on direct verification (goroutine-bound already transitively bounds connections; a fully-blocked test target is a stricter superset of "slow"; a shrunk test threshold exercises the identical code path as a real extreme rate; the pre-existing `SetRate` test suite already re-proves it's unaffected; the drop-vs-queue policy was already reasoned through in Design Notes; the 1000 default's live-cluster-unverifiability was already transparently disclosed).

**Follow-up review recommendation: `true`.** Two medium-severity findings were patched this pass (the cross-generation semaphore fix and the test-hang fix) — per this workflow's own rule, two-or-more patched mediums on a first pass warrants a fresh look. Specific unverified risk to name: the cross-generation semaphore fix (channel-per-generation, passed as a parameter rather than read from a field) is a nontrivial concurrency-lifecycle change in the same family as epic-5-retro-2026-09-18.md's own `WaitGroup`-reuse bug — independently verified clean here (30x `-race` reruns of the new test, full package `-race` suite, full-repo build/vet/test), but this project's own history shows exactly this class of fix has hidden a subtle race before.

**Verification performed:**
- `go build ./...`, `go vet ./...`, `gofmt -l .` — clean (both pre- and post-patch)
- `go test ./internal/controlplane/workloadgen/...` — all 18 tests pass
- `go test -race ./internal/controlplane/workloadgen/...` — pass, no races
- `go test -race -run TestGenerator_BoundsConcurrentInFlightRequests -count=30` — pass 30/30, no flakiness
- Full-repo `go test ./...` — all 17 packages pass
- I/O & Edge-Case Matrix audit: all 4 rows covered by tests that ran and passed

**Residual risks:** the deferred connection-churn finding (see frontmatter `deferred`); the follow-up-review risk named above.

## Design Notes

- **Why drop, not queue/block.** Queueing would distort a tick's own timing semantics (a "tick" spawning a late request no longer means what `SetRate` callers expect), and blocking the ticker's `select` would also delay observing `<-stop`, weakening `Stop()`'s existing "no more new ticks after `Stop()` returns" guarantee. Dropping on saturation matches `fireRequest`'s own already-documented "dropped, not retried" model exactly.
- **Sizing `maxInFlightRequests`.** No live cluster is available in this environment to load-test a production value, so 1000 is a generous, documented default: at `requestTimeout`=5s worst-case hold per request, 1000 goroutines is a small, fixed resource ceiling, well above any realistic demo-scale rate against a healthy target -- retunable later without any interface change, since it's a private, test-overridable var.

## Verification

**Commands:**
- `go test ./internal/controlplane/workloadgen/...` -- expected: all pass
- `go build ./...` -- expected: no compile errors
- `go vet ./...` -- expected: clean
- `gofmt -l .` -- expected: no output
- `go test -race ./internal/controlplane/workloadgen/...` -- expected: pass, no races
