---
title: 'Start and stop traffic'
type: 'feature'
created: '2026-09-18'
status: 'done'
baseline_revision: '528fbdaf5cfc73e65dafd349796272bccd556e18'
review_loop_iteration: 0
followup_review_recommended: true
context: []
warnings: []
deferred:
  - summary: >-
      epic-5-context.md states a blanket "consistent JSON error envelope" requirement that no
      handler in internal/controlplane/api actually implements for its 405 case, including the
      three new Workload handlers.
    evidence: |-
      Pre-existing, project-wide pattern, not introduced by this story: every handler in
      internal/controlplane/api (metrics.go, metadata.go, status.go, and now workload.go) uses
      plain-text http.Error for its 405 case. Epic 3's retrospective already diagnosed and
      settled the identical pattern (Finding G, epic-3-retro-2026-09-17.md) as an epic-context
      overclaim, not a code defect any one story introduces.
    location: >-
      internal/controlplane/api/workload.go
    severity: low
  - summary: >-
      The AD-3 connection-recycling http.Client construction is duplicated verbatim between
      cmd/frontend/main.go's newDownstreamClient and workloadgen.New, with no shared helper.
    evidence: |-
      Real duplication (Transport.Clone(), MaxIdleConnsPerHost=2, IdleConnTimeout=5s, Timeout
      construction all repeated). Only the 2nd instance of the pattern in this repo; this
      project's established convention (per Epic 2/3 retros) is to defer extraction into a
      shared package until a 3rd consumer justifies it, not extract at 2.
    location: >-
      internal/controlplane/workloadgen/workloadgen.go:79-89
    severity: low
  - summary: >-
      workloadgen.New's http.DefaultTransport.(*http.Transport) type assertion has no ok-check
      and would panic if http.DefaultTransport were ever reassigned to a non-*http.Transport
      value.
    evidence: |-
      Verified not new: cmd/frontend/main.go's newDownstreamClient performs the byte-for-byte
      identical unchecked assertion, predating this story. Not a risk this diff introduces;
      fixing it here alone would leave the pre-existing instance in frontend/main.go unaddressed.
    location: >-
      internal/controlplane/workloadgen/workloadgen.go:80
    severity: low
---

<intent-contract>

## Intent

**Problem:** The control-plane has no way to begin or end generated load against the benchmark — there is no Workload port at all yet, so an operator cannot exercise the topology under controlled traffic.

**Approach:** Add `internal/controlplane/workloadgen` (a rate-limited HTTP load generator targeting `frontend`'s `POST /orders`) and a new `api.NewStartWorkloadHandler`/`NewStopWorkloadHandler`/`NewWorkloadStatusHandler`, registered at `/api/workload/start`, `/api/workload/stop`, `/api/workload/status`, following this repo's existing handler/registration conventions exactly.

## Boundaries & Constraints

**Always:**
- `start()` begins issuing `POST` requests to `frontend`'s `/orders` endpoint (AD-2's Workload-to-frontend binding) at a fixed, undeclared internal rate (Story 5.2 makes this adjustable via `set_rate`; no AC here asserts a specific value).
- `start()` performs no precondition check against Lifecycle/deployment state (AD-23) — if `frontend` doesn't exist or is unreachable, requests simply fail/time out; the generator keeps running regardless.
- `start()` while already running is idempotent — no second generator loop is spun up, no error.
- `stop()` while already stopped is idempotent — no error.
- `get_status()` reports the generator's own real running/stopped state, independent of whether its target exists.
- The generator's own `http.Client` sets `MaxIdleConnsPerHost` low (≤2) and `IdleConnTimeout` short (≤5s), matching every other inter-service client in this repo (AD-3) — never `http.DefaultClient` unmodified.
- Failed/erroring requests to `frontend` are simply not retried or surfaced as a Workload-level error — they show up as zero/low offered rate via Metrics (Epic 4), never as a `start()`/`stop()` failure.

**Never:**
- No `set_rate`/rate-adjustment logic in this story (Story 5.2) — a fixed internal rate is enough to prove start/stop.
- No precondition check against `frontend`'s deployment state before starting (explicitly forbidden by AD-23).
- No derived health/state label beyond the generator's own real running/stopped state.
- No new canonical service-list/lookup — the target is always literally `frontend` (AD-2), never parameterized by `service_id`.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| Start while stopped | `POST /api/workload/start`, generator not running | 200, `{"state":"running"}`; generator begins issuing requests to `frontend` | N/A |
| Start while already running | `POST /api/workload/start`, generator already running | 200, `{"state":"running"}`; no second loop spun up | N/A |
| Stop while running | `POST /api/workload/stop`, generator running | 200, `{"state":"stopped"}`; request generation ceases | N/A |
| Stop while already stopped | `POST /api/workload/stop`, generator not running | 200, `{"state":"stopped"}`; no error | N/A |
| Status query | `GET /api/workload/status` | 200, `{"state":"running"}` or `{"state":"stopped"}` matching real generator state | N/A |
| `frontend` unreachable while running | generator running, `frontend` down/unreachable | Generator keeps running; failed requests are dropped silently, not surfaced | N/A |

</intent-contract>

## Code Map

- `internal/controlplane/workloadgen/workloadgen.go` (new) — `type Generator struct{...}`; `func New(frontendAddr string) *Generator`; `func (g *Generator) Start()`, `Stop()`, `State() State`. Mirrors `frontend/main.go`'s `newDownstreamClient` for the AD-3 connection-recycling client, and `cmd/control-plane/main.go`'s `metricsquery.NewClient`-at-startup pattern for lifetime (constructed once in `runServeWith`, reused across every request).
- `internal/controlplane/api/workload.go` (new) — `NewStartWorkloadHandler`, `NewStopWorkloadHandler`, `NewWorkloadStatusHandler`, each taking a narrow interface (`workloadStarter`/`workloadStopper`/`workloadStater`, the last since renamed to `workloadStatusReporter` in Epic 7) over `*workloadgen.Generator`, mirroring `metrics.go`'s `metricsQuerier` seam so handler tests don't need a real generator/network.
- `cmd/control-plane/main.go`'s `runServeWith` (~line 534-593) — construct `workloadgen.New(*frontendAddr)` alongside `metricsClient`; register the three new routes. Add `--frontend-addr` flag (default `"http://frontend:8080"`), matching `--prometheus-addr`'s pattern exactly.
- Test style reference: `api/metrics_test.go` (interface-seam handler tests), `cmd/frontend/main_test.go` if present (httptest-server-backed client tests) — otherwise `internal/httpserver/httpserver_test.go`.

## Tasks & Acceptance

**Execution:**
- `internal/controlplane/workloadgen/workloadgen.go` -- `Generator` with `Start`/`Stop`/`State`, an internal fixed rate, and an AD-3-compliant client posting to `{frontendAddr}/orders` -- core generator
- `internal/controlplane/workloadgen/workloadgen_test.go` -- table/scenario tests: start begins requests (assert against an `httptest.Server` receiving `POST /orders`), start-while-running is idempotent (only one loop), stop ceases requests, stop-while-stopped is a no-op, `State()` reflects both transitions
- `internal/controlplane/api/workload.go` + `workload_test.go` -- three handlers, covering every I/O Matrix row via fakes (no real generator)
- `cmd/control-plane/main.go` -- `--frontend-addr` flag, `workloadgen.New`, three routes registered
- `cmd/control-plane/main_test.go` -- one real-mux test proving all three routes are reachable and route to the right handler (mirroring the epic-4-retro's Finding C pattern: assert a response shape/state transition only the intended handler could produce, not just a 200)

**Acceptance Criteria:**
- Given the generator is stopped, when `start()` is called, then it transitions to running and begins issuing `POST /orders` requests to `frontend`
- Given the generator is already running, when `start()` is called again, then it stays running with no second request loop spun up
- Given the generator is running, when `stop()` is called, then it transitions to stopped and request generation ceases
- Given the generator is already stopped, when `stop()` is called again, then it stays stopped with no error
- Given any state, when `get_status()` is called, then it reports the generator's real current state, never a derived label

## Spec Change Log

## Review Triage Log

### 2026-09-18 — Review pass
- verdicts: 17 findings — high 0, medium 2, low 5, false 3, maybe-false 0
- findings:
  - `[medium]` `[patch]` `--frontend-addr` is never validated at startup (unlike `--prometheus-addr`, which fails `runServeWith` fast via `metricsquery.NewClient`'s error return); a malformed address only surfaces at the first tick, where `fireRequest`'s `http.NewRequestWithContext` error branch logs unconditionally every tick forever — contradicting the neighboring `client.Do` branch's own "avoid log spam" rationale — and no test exercises this path (blind-hunter, edge-case-hunter, verification-gap main finding, verification-gap other-findings note — 4 independent citations of the same root cause) — action: `workloadgen.New` now validates `frontendAddr` via `url.Parse` and returns an error, propagated through `runServeWith` exactly mirroring `metricsquery.NewClient`'s pattern; added `TestRunServeWith_InvalidFrontendAddrPreventsServe` mirroring `TestRunServeWith_InvalidPrometheusAddrPreventsServe`.
  - `[medium]` `[patch]` `Stop()` closes the tick channel but never synchronizes with `run()`'s actual goroutine exit, so a tick already selected just before `close(stop)` can still spawn one more `fireRequest` after `Stop()` returns; three tests (`workloadgen_test.go:122`, `workloadgen_test.go:148`, `main_test.go:837`) rely on a fixed sleep window as their only margin against this (blind-hunter x2 + edge-case-hunter x3 — 5 independent citations of the same root cause) — action: `Generator` now tracks `run()`'s exit via a `sync.WaitGroup`; `Stop()` waits on it before returning, making the "no more requests after Stop() returns" guarantee actually synchronous instead of sleep-dependent. Existing tests' sleep margins are now a belt-and-braces check, not the only one.
  - `[low]` `[patch]` `fireRequest` bounds the same outbound call twice — `client.Timeout: requestTimeout` on the shared `http.Client` and a redundant `context.WithTimeout(context.Background(), requestTimeout)` per request (blind-hunter) — action: removed the redundant per-request context timeout; `client.Timeout` alone already bounds the full round trip (matches `cmd/frontend/main.go`'s own client, which relies on `Timeout` alone with no per-call context deadline).
  - `[low]` `[patch]` `TestNewStartWorkloadHandler_StartsAndReturnsRunning`'s doc comment claims it "equally proves" the handler-level "start while already running" row, but the test body only calls the handler once — the claim's reasoning (the handler never branches on prior state) is correct, but nothing in the test itself demonstrates it (blind-hunter, corroborated by the intent-alignment auditor's independent observation of the same comment/test mismatch) — action: the test now calls the handler twice and asserts `fake.calls == 2`, so the "handler forwards every call, doesn't dedupe itself" claim is actually exercised, not just argued in prose.
  - `[low]` `[patch]` No test in `workload_test.go` asserts the `Allow` response header on any of the three new 405 paths, though the handlers do set it — `api/metadata_test.go` (`TestNewMetadataHandler_RejectsNonGet`, line 73-74) already establishes asserting `Allow` as this package's convention for a 405 test (blind-hunter, verified against `metadata_test.go`) — action: added the same `Allow` assertion to all three `RejectsNon{Get,Post}` tests in `workload_test.go`.
  - `[low]` `[defer]` `epic-5-context.md` states a blanket "consistent JSON error envelope" requirement that no handler in `internal/controlplane/api` actually implements for its 405 case — including the three new ones, which use plain-text `http.Error` exactly like every existing handler (`metrics.go`, `metadata.go`, `status.go`) (blind-hunter, corroborated by intent-alignment's neutral observation of the same gap) — this is not new: Epic 3's retrospective already diagnosed and settled the identical pattern (Finding G, `epic-3-retro-2026-09-17.md`) as a pre-existing, project-wide convention the epic-context documents overclaim, not a defect any one story introduces. Deferred rather than re-litigated here.
  - `[low]` `[defer]` The AD-3 connection-recycling `http.Client` construction (`Transport.Clone()`, `MaxIdleConnsPerHost = 2`, `IdleConnTimeout = 5s`) is now duplicated verbatim between `cmd/frontend/main.go`'s `newDownstreamClient` and `workloadgen.New` (blind-hunter) — this is only the 2nd instance of the pattern; this project's established convention (Epic 2/3 retros) is to defer extraction until a 3rd consumer justifies a shared package, not extract at 2.
  - `[low]` `[defer]` `workloadgen.New`'s `http.DefaultTransport.(*http.Transport)` type assertion has no `ok`-check, and would panic if `http.DefaultTransport` were ever reassigned to a non-`*http.Transport` value (edge-case-hunter) — verified this is not new: `cmd/frontend/main.go`'s `newDownstreamClient` does the byte-for-byte identical unchecked assertion, predating this story; not a risk this diff introduces.
  - `[false]` `[reject]` Nothing caps concurrent in-flight `fireRequest` goroutines under a slow/hung `frontend` (blind-hunter) — refuted: AD-23 explicitly states "no upper bound is enforced on `rate` — accepting a rate that exceeds a service's capacity is intentional; that is the point of a capacity experiment," quoted verbatim in this spec's own Always section. A concurrency cap would work directly against the intent this story implements.
  - `[false]` `[reject]` The spec's own Tasks & Acceptance line claims `workload.go`/`workload_test.go` cover "every I/O Matrix row via fakes (no real generator)" (edge-case-hunter, `kind: claim`) — refuted: every row is in fact covered by a passing test (confirmed in the Matrix Test Audit during step-03), just not all via a fake in `workload_test.go` specifically — the "frontend unreachable" row is covered by `workloadgen_test.go`'s `TestGenerator_UnreachableFrontendKeepsRunning` against a real `Generator`, which is the correct layer for a generator-internal behavior. The underlying functional claim (all rows tested) holds; only the literal mechanism-per-row wording was imprecise.

## Design Notes

**Response shape.** `start`/`stop`/`status` all render `{"state":"running"|"stopped"}` — the same field name and value vocabulary as Lifecycle's own `StatusResult.State` (`k8sclient/status.go`), so a reader already familiar with that convention doesn't need a second vocabulary for Workload's analogous concept. This is a real, factual operational state (not a derived health judgment), so it doesn't conflict with AD-16/Metrics' own "no derived health label" rule, which governs the Metrics port specifically.

**Fixed internal rate, not configurable yet.** Story 5.2 adds `set_rate`; until then, `Generator` needs *some* rate to drive at when `start()` is called, and no AC in this story observably depends on its exact value (only that requests begin). A conservative default (documented as a named constant in `workloadgen.go`, e.g. 1 request/second) is used and is expected to be replaced/overridden by Story 5.2's `SetRate`, not treated as a permanent tuning decision.

**One request per tick, fired without blocking the ticker.** Each tick spawns its own goroutine for the actual HTTP call (bounded by its own short timeout), so a slow/hung `frontend` response cannot stall the next tick — matching AD-23's "failures simply fail/time out" model rather than accidentally serializing the generator's rate on downstream latency.

## Verification

**Commands:**
- `go test ./internal/controlplane/... ./cmd/control-plane/...` -- expected: all pass
- `go build ./...` -- expected: no compile errors
- `go vet ./...` -- expected: clean
- `gofmt -l .` -- expected: no output
- Manual: `helm upgrade --install`, `curl -X POST /api/workload/start`, confirm `frontend`'s offered rate (`get_metrics("frontend")`) becomes nonzero within a few seconds; `curl -X POST /api/workload/stop`, confirm it returns to zero

## Auto Run Result

Status: done

**Summary of implemented change:** Added the Workload port's `start()`/`stop()`/`get_status()` operations: a rate-limited HTTP load generator (`internal/controlplane/workloadgen`) that POSTs to `frontend`'s `/orders` endpoint at a fixed internal rate, three new control-plane HTTP handlers (`internal/controlplane/api/workload.go`), and their wiring into `runServeWith` (`POST /api/workload/start`, `POST /api/workload/stop`, `GET /api/workload/status`) behind a new `--frontend-addr` flag.

**Files changed:**
- `Benchmark/internal/controlplane/workloadgen/workloadgen.go` (new) — `Generator` with `New` (now address-validating, error-returning), `Start`/`Stop` (now `sync.WaitGroup`-synchronized)/`State`.
- `Benchmark/internal/controlplane/workloadgen/workloadgen_test.go` (new) — all 6 I/O Matrix rows, plus a malformed-address validation test.
- `Benchmark/internal/controlplane/api/workload.go` (new) — three handlers over narrow seams (`workloadStarter`/`workloadStopper`/`workloadStater`, the last since renamed to `workloadStatusReporter` in Epic 7).
- `Benchmark/internal/controlplane/api/workload_test.go` (new) — handler tests for every I/O Matrix row plus 405 rejection, with `Allow`-header assertions.
- `Benchmark/cmd/control-plane/main.go` — `--frontend-addr` flag, `workloadgen.New` (fail-fast on error, mirroring `metricsquery.NewClient`), three routes registered sharing one `Generator`.
- `Benchmark/cmd/control-plane/main_test.go` — a real-mux test proving all three routes reach the real `Generator` and drive genuine traffic to a fake `frontend`, plus a startup-failure test for a malformed `--frontend-addr`.
- `_bmad-output/implementation-artifacts/epic-5-context.md` (new) — compiled Epic 5 planning context.

**Review findings breakdown** (see Review Triage Log above for full detail):
- Patched (5): `--frontend-addr` startup validation (medium); `Stop()` synchronization via `sync.WaitGroup` (medium); removed redundant per-request timeout (low); `TestNewStartWorkloadHandler_StartsAndReturnsRunning` now actually exercises two calls (low); added missing `Allow`-header assertions (low).
- Deferred (3, all low): epic-context's JSON-error-envelope overclaim (pre-existing, traces to Epic 3's already-settled Finding G); AD-3 client-construction duplication with `cmd/frontend/main.go` (2nd instance, project convention defers to 3rd); `http.DefaultTransport` unchecked type assertion (pre-existing, identical to `cmd/frontend/main.go`'s own).
- Rejected as false (2): a concurrency cap on in-flight requests (would contradict AD-23's explicit "no upper bound is intentional"); the spec's own "every row via fakes" wording (all 6 rows are in fact tested, just not all via a fake in `workload_test.go` specifically).

**Follow-up review recommendation: true.** Two medium-severity entries were patched in this pass (frontend-addr startup validation, and `Stop()`'s new `WaitGroup`-based synchronization) — both change concurrency-sensitive code. Named unverified risk: whether the `WaitGroup` `Add`/`Done` pairing holds under rapid, repeated `Start()`/`Stop()` cycling beyond what the current tests exercise (each test start/stops at most twice); this pass's own re-verification (including `-race`) found no issue, but a fresh review pass could specifically stress-test that sequence.

**Verification performed:** `go build ./...` (clean), `go vet ./...` (clean), `gofmt -l .` (no output), `go test ./...` (full repo, all pass), `go test -race` on `workloadgen`/`api`/`k8sclient`/`metricsquery`/`cmd/control-plane` (all pass, no races) — all independently re-run after the patch pass, not just trusted from the implementation subagent's report. Manual live-cluster verification (`helm upgrade --install` + `curl`) was not performed — no cluster available in this environment, consistent with every prior story in this project.

**Residual risks:** No live-cluster manual verification. The three deferred findings remain open (all low severity, none blocking). The named follow-up-review risk above (WaitGroup under rapid Start/Stop cycling) is unverified beyond what `-race` and the existing tests (which start/stop at most twice per test) already cover.
