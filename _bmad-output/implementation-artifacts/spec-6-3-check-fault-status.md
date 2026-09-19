---
title: 'Check fault status'
type: 'feature'
created: '2026-09-19'
status: 'done'
baseline_commit: '3c0d4f200bec0490668842ea3c544bda469e9895'
route: 'dispatch'
review_loop_iteration: 0
context: []
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** Stories 6.1/6.2 let an operator `inject(target, fault_type)` and `clear(target)`, but there is no way to ask what fault, if any, is currently active on a target — the caller must already know, or infer it indirectly from `get_metrics`.

**Approach:** Add `status(target)`, wired the same way as `inject`/`clear` (`GET /api/fault/{target}/status` → `faultinject.Status`/`StatusWith`, mirroring `Clear`/`ClearWith`'s exact seam shape). Reports the recorded `fault_type`, with `PodNames` scoped to only those recorded pods that still currently exist — never mutates `activeFaults`, never calls fault-daemon or pod-exec.

## Boundaries & Constraints

**Always:**
- `Status(ctx, kubeconfigPath string, getMetadata func() (k8sclient.Metadata, bool), target string) (FaultStatus, error)` / `StatusWith(ctx, client kubernetes.Interface, metadata k8sclient.Metadata, target string) (FaultStatus, error)` — mirrors `Clear`/`ClearWith`'s exact seam shape. `FaultStatus{FaultType string; PodNames []string}`.
- Target validation reuses `isDomainServiceTarget` (404 `unknown_fault_target`), same as `inject`/`clear`, checked before `activeFaults` is consulted.
- `PodNames` is always a non-nil, initialized slice (`make([]string, 0, ...)`, never a bare `var podNames []string`) — mirrors `domainServiceNames`'s own documented reason (`metrics.go`): `encoding/json` renders a nil slice as `null`, not `[]`, which would contradict this spec's own `pod_names:[]` response convention for both the no-active-fault case and the "fault active, zero surviving pods" case.
- No active fault recorded for `target` → `FaultStatus{}` (empty `FaultType`, empty non-nil `PodNames`), `nil` error — not an error (matches `clear()`'s own no-op-success convention).
- When a fault is active, read the `activeFaults[target]` snapshot once under the existing `mu` and release it before any pod `Get` call (mirrors `ClearWith`'s read-then-release pattern) — `status()` must never hold the lock during cluster calls.
- Each recorded pod name is then `Get`'d; a `NotFound` pod is silently excluded from the returned `PodNames` (never an error) — reuses `ClearWith`'s identical per-pod NotFound-is-skip convention (AD-18). A genuine (non-`NotFound`) `Get` error is collected and the loop continues over the remaining recorded pods (mirrors `ClearWith`'s own continue-and-accumulate-then-fail shape, `faultinject.go`'s `ClearWith` loop) rather than short-circuiting on the first failure.
- If any pod `Get` failed genuinely, `Status`/`StatusWith` returns `k8sclient.NewFaultApplicationError` (502) after attempting every recorded pod — reuse the existing generic fault-application error rather than adding a new error code.
- `GET /api/fault/{target}/status` is a new route registered in `cmd/control-plane/main.go`, mirroring `GET /api/metrics/{service}/resources`'s nested-under-target 3-segment pattern (distinct shape from the existing `/api/fault/inject`/`/api/fault/clear` literal POST routes, no collision).
- Response JSON: `{"target":"catalog","fault_type":"latency","pod_names":["catalog-abc"]}` when active; `{"target":"catalog","fault_type":"","pod_names":[]}` when not — an empty `fault_type` alone signals "nothing active" (epics.md's own AC wording), no separate boolean.

**Never:**
- Never mutate `activeFaults`, call fault-daemon, or exec into any pod — `status()` is read-only end to end.
- Never require a `fault_type` parameter — `status(target)` reports whatever is currently recorded, if anything.
- Never treat a recorded-but-now-nonexistent pod as an error — silently excluded, same as `clear()`.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|---|---|---|---|
| No active fault | `status("catalog")`, nothing recorded | 200, `fault_type:""`, `pod_names:[]` | N/A |
| Fault active | `status("catalog")`, `latency` active on 2 pods | 200, `fault_type:"latency"`, both pod names | N/A |
| Recorded pod gone | 1 of 2 recorded pods scaled down since injection | 200, `pod_names` has only the surviving pod | N/A |
| Fault active, all recorded pods gone | `cpu-stress` active, both recorded pods scaled down since injection | 200, `fault_type:"cpu-stress"`, `pod_names:[]` (not `null`) | N/A |
| Unknown/non-domain target | `status("unknown-svc")` | 404 `unknown_fault_target` | AD-13 envelope |
| Pod Get transient error | `Get` fails non-`NotFound` on one of two recorded pods | Remaining pod still checked; 502 `fault_application_failed` | AD-13 envelope |

</frozen-after-approval>

## Code Map

- `Benchmark/internal/controlplane/faultinject/faultinject.go` (extend) — add `FaultStatus` struct, `Status`/`StatusWith`, mirroring `Clear`/`ClearWith`'s doc-comment and control-flow pattern exactly. Reuse `isDomainServiceTarget`, the existing `activeFaults`/`mu`, `k8sclient.NewFaultApplicationError`. No new package-level state, no exec/daemon seam. Also update this file's own top-of-file package doc comment, which currently states "status() is a later story's scope (spec-6-1's Never section)" — false once this story ships (mirrors spec-6-2's own fix of `/revert`'s stale "never exposed as clear()'s mechanism" doc comment).
- `Benchmark/internal/controlplane/api/fault.go` (extend) — add `faultStatuser interface { Status(ctx, target string) (faultinject.FaultStatus, error) }` (imports `faultinject` purely to reuse `FaultStatus` as the interface's return type, mirroring `metricsQuerier`'s own precedent of returning `metricsquery.Metrics` directly rather than duplicating a local shape — this precedent covers the *type reuse* only, not the response encoding below) and `NewStatusFaultHandler(getMetadata, statuser)`. GET-only preamble mirrors `resolveDomainService`'s shape (method check, metadata-ready gate, `r.PathValue("target")`) but reuses `isDomainService` (metrics.go's existing helper, already generic) for the boolean check and `k8sclient.NewUnknownFaultTargetError` for the 404 (not the metrics error). The handler encodes a local `statusFaultResponse{Target, FaultType, PodNames}` wrapper struct built from the returned `FaultStatus` plus the request's own target — mirroring `clearFaultResponse`'s shape (`fault.go`), not `NewGetMetricsHandler`'s direct-encode (which has no echoed-target field at all).
- `Benchmark/cmd/control-plane/main.go` (extend, near existing inject/clear wiring) — add a `faultStatuserFunc` adapter (mirrors `faultClearerFunc`) and register `GET /api/fault/{target}/status`, wired identically to inject/clear (empty `kubeconfigPath`, fresh client per request via `faultinject.Status`).
- `Benchmark/internal/controlplane/faultinject/faultinject_test.go` (extend) — `TestStatusWith_*` covering the I/O Matrix, reusing this file's existing fixtures/fakes.
- `Benchmark/internal/controlplane/api/fault_test.go` (extend) — `fakeFaultStatuser` + `TestNewStatusFaultHandler_*` mirroring the existing inject/clear handler tests.
- `Benchmark/cmd/control-plane/main_test.go` (extend) — one real-mux test proving `/api/fault/{target}/status` reaches the real wiring, mirroring the existing inject/clear route tests. Note: this file is already flagged (open action item, epic-5-retro-2026-09-18.md item 37) as a split candidate; not addressed by this story — out of scope, tracked separately.

## Tasks & Acceptance

**Execution:**
- [x] `Benchmark/internal/controlplane/faultinject/faultinject.go` + test -- `Status`/`StatusWith` -- read-only status logic covering every I/O Matrix row via fakes
- [x] `Benchmark/internal/controlplane/api/fault.go` + test -- `NewStatusFaultHandler`
- [x] `Benchmark/cmd/control-plane/main.go` -- register `GET /api/fault/{target}/status`, wire dependencies
- [x] `Benchmark/cmd/control-plane/main_test.go` -- real-mux test for the new route

**Acceptance Criteria:**
- Given a fault is active on `catalog` (from `inject`), when `status("catalog")` is called, then the active `fault_type` is reported, scoped to currently-existing pods from the recorded set
- Given a target with no active fault, when `status` is called, then it succeeds with an empty/clear result, not an error

## Implementation Notes

## Spec Change Log

## Review Triage Log

### 2026-09-19 — Review pass (blind-hunter, edge-case-hunter, verification-gap)
- verdicts: 11 entries (8 blind-hunter + 3 edge-case-hunter + 1 verification-gap "other finding", 1 merged as shared-root-cause) — medium 1, low 7, false 3, high 0, maybe-false 0
- findings:
  - `[medium]` `[defer]` `GET /api/fault//status` (empty target segment) is silently redirected by `net/http.ServeMux`'s own path-cleaning to `/api/fault/status`, which then 404s entirely outside the handler — callers get a bare 404 instead of the AD-13 `unknown_fault_target` JSON envelope every other bad target gets (edge-case-hunter, verified empirically via a standalone `ServeMux` test reproducing the redirect). Real, but a systemic `net/http.ServeMux` path-cleaning behavior already present for every nested `{param}/literal` route in this codebase — `/api/metrics/{service}/resources` (Story 4.3) has the identical exposure for an empty `service` segment — pre-existing since Epic 4, not unique to or caused by this story.
  - `[low]` `[defer]` No real-mux test proves any `/api/fault/*` route rejects a non-GET/non-POST method at the actual `runServeWith` mux, only at the handler-fake level (blind-hunter, verified: confirmed neither the pre-existing inject nor clear route's own real-mux tests send a wrong-method request either). Pre-existing gap across the whole fault-route family, not introduced or made worse by this story specifically.
  - `[low]` `[defer]` `StatusWith`'s per-pod loop never checks `ctx.Err()`/distinguishes a canceled or client-disconnected request from a genuine cluster `Get` failure, so a disconnect mid-loop is reported as the same 502 `fault_application_failed` (edge-case-hunter, verified: no ctx-cancellation check anywhere in the loop). Matches `ClearWith`'s own identical, already-shipped pattern (Story 6.2) exactly — pre-existing, not introduced by this story.
  - `[low]` `[patch]` `faultinject.go`'s package doc comment splices in a new sentence about Story 6.3 without rewrapping the following unchanged lines, leaving a ~78-column line immediately followed by a ~37-column line before returning to ~76 columns (blind-hunter, verified: confirmed the exact uneven wrap by direct read). Trivial rewrap.
  - `[low]` `[patch]` `main.go`'s new comment above the status route registration claims "`net/http.ServeMux` dispatches on method+segment-shape, so no collision," but no `/api/fault/*` `mux.Handle` pattern carries a method prefix — method rejection happens by hand inside each handler, including the new one (blind-hunter, verified: confirmed no method-prefixed patterns anywhere in `main.go`'s fault/metrics routes). The "no collision" conclusion is true but for path/segment shape alone, not method+shape; reword to avoid misleading a future reader.
  - `[low]` `[patch]` `sprint-status.yaml`'s own documented Story Status enum distinguishes `review` ("Implementation complete, ready for review") from `in-progress`, but with this spec now `in-review` and every Execution task checked, the tracker still reads `6-3-check-fault-status: in-progress` (blind-hunter, verified against the tracker's own header comment). Update the value and `last_updated`.
  - `[low]` `[patch]` The new real-mux test's doc comment (`TestRunServeWith_FaultStatusRouteReachesRealFaultinjectWiring`, `main_test.go`) states status() "never touches the cluster at all," but `Status()` unconditionally calls `k8sclient.LoadConfig`/`NewClient` before `StatusWith`'s own no-active-fault short-circuit — those read the local kubeconfig/service-account files and construct a client object before any short-circuit (verification-gap, verified: traced `Status()`'s call order). Not a functional defect (no network call happens), but overclaims; reword to something accurate (e.g. "never makes a Kubernetes API network call"), mirroring this codebase's own existing precise phrasing for `LoadConfig` elsewhere ("a local, non-network read").
  - `[low]` `[reject]` `NewStatusFaultHandler` re-serializes `result.PodNames` unnormalized, unlike its own adjacent defensive handling of a different dependency-contract violation (the non-`*LifecycleError` unwrap immediately above it) — a `faultStatuser` implementation other than today's that returned nil `PodNames` would silently render `"pod_names":null` (blind-hunter + edge-case-hunter, independently converged; verified: today's one production implementation and every existing test always supply non-nil `PodNames`, and `StatusWith` itself is already directly tested against this exact regression at its own layer — `TestStatusWith_NoActiveFaultReturnsEmptyNonNilResult`, `TestStatusWith_AllRecordedPodsGoneReturnsFaultTypeWithEmptyNonNilPodNames`). Rejected: no live occurrence path exists today (only one implementation exists, and it's independently guarded), and the fix — adding a nil-check guard in the handler — is more than a direct correction.
  - `[false]` `[reject]` Spec's frozen I/O & Edge-Case Matrix omits rows for the generic 405 (non-GET) and 503 (metadata-not-ready) gates, even though tests cover them (blind-hunter) — refuted: `spec-6-1-inject-a-fault.md`'s and `spec-6-2-clear-a-fault.md`'s own frozen matrices identically omit these two universal, every-handler gates (verified by reading both files) — this story's matrix follows the same established convention, not a new gap.
  - `[false]` `[reject]` `StatusWith` discards already-confirmed pod names on its 502 failure path instead of returning them alongside the error (blind-hunter) — refuted: `ClearWith`'s own identical failure path also discards its accumulated per-pod state and returns only the bare error envelope; no error response anywhere in this codebase carries partial-success data (AD-13's envelope is code+message only) — `StatusWith` matches established, universal precedent.
  - `[false]` `[reject]` `api.isDomainService` and `faultinject.isDomainServiceTarget` are duplicated logic, and this story adds a third call site instead of consolidating them (blind-hunter) — refuted: `isDomainServiceTarget`'s own doc comment already documents this as a deliberate, necessary duplication (avoids an import cycle: `api` depends on `k8sclient` and `faultinject`, and `api`'s own copy is unexported) — pre-existing, intentional, and unchanged by this diff.

## Design Notes

**Why no boolean "active" field.** `epics.md`'s own AC phrases the empty case as "empty/clear result," and `clear()`'s response convention already uses an empty value (`FaultType: ""`) rather than a separate flag for "nothing recorded" — `status()` follows the identical convention rather than introducing a new shape.

## Verification

**Commands:**
- `go test ./internal/controlplane/faultinject/... ./internal/controlplane/api/... ./cmd/control-plane/...` -- expected: all pass
- `go build ./...` -- expected: no compile errors
- `go vet ./...` -- expected: clean
- `gofmt -l .` -- expected: no output
- `go test -race` on the touched packages -- expected: pass, no races (shared `activeFaults` map)
