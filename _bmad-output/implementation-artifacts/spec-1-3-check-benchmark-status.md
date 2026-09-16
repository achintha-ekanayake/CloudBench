---
title: 'Check benchmark status (Story 1.3)'
type: 'feature'
created: '2026-09-16'
status: 'done'
route: 'dispatch'
review_loop_iteration: 0
context: ['{project-root}/_bmad-output/implementation-artifacts/epic-1-context.md']
baseline_commit: '9d37f7aa7f2f245b83b79b8e6b757eee2eebb242'
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** There's no way for an operator to check whether the benchmark is actually running — `install()`/`deploy()` (Stories 1.1/1.2) only ever report their own immediate outcome, never ongoing state, and there's no way to distinguish "not deployed yet" from "deploying right now" from "running."

**Approach:** Implement `status()` as a read-only, purely-observational query over cluster state: whether the Helm release exists, whether the lifecycle lock is currently held (and by which operation), and each component's real Kubernetes readiness. No new signaling between processes is needed — everything `status()` reports is already visible via the API server.

**Decision — dual-mode invocation (2026-09-16):** like `install()`/`deploy()`, `status()` is available as a CLI subcommand (`control-plane lifecycle status [--kubeconfig path]`) so it works even when nothing is deployed yet — there being no running `serve` to ask in that state is the same bootstrapping constraint Story 1.1 identified for `install()`. It is *also* exposed by `serve` (its first real Standard-interface handler, alongside the existing health endpoint) once the control-plane is deployed, per AD-2. Both paths call the same underlying read-only status logic.

**Decision — per-component granularity (2026-09-16):** the response reports each component's (control-plane, frontend) real Kubernetes Deployment readiness (ready replicas vs. desired) individually, not just one aggregate string — the AC's own wording ("each deployed component's real running state") asks for this, and it avoids inventing a derived health judgment AD-16 forbids. The aggregate top-level state (`not-deployed`/`deploying`/`running`/`tearing-down`) is `not-deployed` only when the Helm release doesn't exist at all; once it exists, the aggregate is `running` even if a component isn't ready yet — the per-component breakdown carries that detail, not a fifth aggregate enum.

**Decision — lock operation detection (2026-09-16):** `AcquireLock` (`lock.go`) gains an explicit `operation` parameter (`"install"`/`"deploy"`/`"teardown"`), stored as its own Lease annotation separate from `holderIdentity`. `status()` reads that annotation directly to report `"deploying"` (and, once Story 1.4 exists, `"tearing-down"`). This matches `holderIdentity`'s existing doc comment, which already states it is diagnostic-only and not meant to be relied on for lock semantics — repurposing it for operation detection would contradict that. `install()`'s and `deploy()`'s existing `AcquireLock` call sites (and their tests) are updated to pass their operation name.

</frozen-after-approval>

## Code Map

- `Benchmark/internal/controlplane/k8sclient/lock.go` -- modify (see Decision above); `AcquireLock` gains an explicit operation identifier
- `Benchmark/internal/controlplane/k8sclient/status.go` -- new; read-only status computation: Helm release existence (reuses `helmRelease.exists`-style check), lock state + held operation, per-component (control-plane, frontend) Deployment readiness via client-go
- `Benchmark/internal/controlplane/k8sclient/deploy.go` -- modify; `DeployWith`'s `AcquireLock` call passes its operation identifier per the Decision above
- `Benchmark/cmd/control-plane/main.go` -- modify; `installWith`'s `AcquireLock` call passes its operation identifier; add `lifecycle status` CLI subcommand printing a plain-text summary
- `Benchmark/internal/controlplane/api/status.go` -- new; `serve`'s first real Standard-interface HTTP handler (`GET /api/lifecycle/status`, JSON body), alongside the existing health endpoint — replaces Story 1.1/1.2's "empty placeholder" note in `api.go`

## Tasks & Acceptance

**Execution:**
- [x] `Benchmark/internal/controlplane/k8sclient/lock.go` -- extend `AcquireLock`'s signature with an operation identifier stored as a Lease annotation; update its doc comments
- [x] `Benchmark/internal/controlplane/k8sclient/deploy.go`, `Benchmark/cmd/control-plane/main.go` (`installWith`) -- update both existing `AcquireLock` call sites to pass their operation name -- keeps 1.1/1.2's lock usage consistent with the new signature
- [x] `Benchmark/internal/controlplane/k8sclient/status.go` -- read-only status function: release-exists check, lock-held + operation check, per-component Deployment readiness -- implements `status()`'s core logic once, shared by CLI and HTTP
- [x] `Benchmark/cmd/control-plane/main.go` -- `lifecycle status` CLI subcommand -- lets `status()` work even when nothing is deployed (no `serve` running yet to ask)
- [x] `Benchmark/internal/controlplane/api/status.go` + wire into `runServe` -- `GET /api/lifecycle/status` HTTP handler using the same status function -- fulfills AD-2 for this interface once deployed
- [x] Unit tests for `status.go`'s state derivation (not-deployed, deploying via a seeded held lock, running with mixed component readiness) using fakes -- no live cluster needed, matches Stories 1.1/1.2's pattern

**Acceptance Criteria:**
- Given the benchmark has been deployed, when the operator queries `status()` (CLI or HTTP), then the response reflects each component's real observed readiness, not a cached assumption
- Given `status()` is queried before any `install()` has ever run, then it returns the well-formed `not-deployed` state, not an error
- Given a `deploy()` is currently holding the lifecycle lock, when `status()` is queried, then it reports `deploying` rather than `not-deployed` or `running`

## Implementation Notes

- Live-verified end-to-end against a real `kind` cluster (available in this session): `lifecycle status` reports `not-deployed` before any deploy, `deploying` (lock held, operation `deploy`) while a `deploy()` is in flight, and `running` with both components `ready=true (1/1)` afterward; the HTTP path (`serve` + `GET /api/lifecycle/status`) returns the identical JSON view. All 9 review findings from this story's own review pass were fixed and re-verified (see Review Triage Log): `AcquireLock`'s annotation-merge fix, `NewLifecycleStatusHandler` simplified to a plain handler (no more dead inner-mux routing, no duplicated path string), `statusTimeout` reduced to 5s with a documented margin below `serveShutdownTimeout`, `lifecycle status` CLI dispatch test coverage added, the HTTP handler's success path made testable via an injectable `statusFunc` seam, `ComponentStatus.Exists` added to disambiguate "scaled to 0" from "doesn't exist" ahead of Epic 2's `scale()`, and `currentLock` now defaults an empty operation annotation to `"unknown"` at the source rather than per-consumer.

## Spec Change Log

## Review Triage Log

- **[blind-hunter]** `run()`'s top-level no-args usage message still lists only `lifecycle install`/`lifecycle deploy`/`serve`, omitting `lifecycle status` — `runLifecycle`'s own usage string was correctly updated but the top-level one wasn't. — verdict: **low**. Confirmed at `main.go:64` vs `main.go:79`.
- **[blind-hunter]** `AcquireLock`'s expired-lease takeover path (`lock.go:109`) replaces the Lease's entire `Annotations` map instead of merging into it. — verdict: **medium**. Confirmed. Any future annotation on this Lease (debugging metadata, another tool) would be silently wiped on every takeover.
- **[edge-case-hunter]** Same finding, independently reported. — verdict: **medium**. Grouped with the row above.
- **[blind-hunter]** `/api/lifecycle/status` is a duplicated magic string with no shared constant (`main.go`'s `mux.Handle` call and `status.go`'s `mux.HandleFunc` call). — verdict: **low**. Confirmed. Grouped with the next row — fixing that finding's redesign eliminates this duplication as a side effect.
- **[blind-hunter]** `NewLifecycleStatusHandler` returns a full `http.ServeMux` capable of its own path-matching/404, but as wired into `runServe`'s outer mux, only the single exact path is ever forwarded to it — the inner mux's 404 branch is unreachable in production, a redundant routing layer. — verdict: **low**. Confirmed by reading both files.
- **[blind-hunter]** `statusTimeout` is declared as an independent, identical constant in two files (`main.go`, `api/status.go`), tied together only by a doc comment, not enforced. — verdict: **low** on its own; grouped with the edge-case-hunter's timing finding below since both concern the same constant.
- **[edge-case-hunter]** An in-flight `/api/lifecycle/status` request nearing the full `statusTimeout` (10s) just as SIGTERM triggers `serve`'s `serveShutdownTimeout` (also 10s) could have its response truncated by `Shutdown`'s own deadline. — verdict: **medium**. Confirmed both constants are exactly 10s with no margin between them — the same class of undocumented-timeout-coupling bug already fixed once in Story 1.2's review (`LockLeaseDuration`/`helmWaitTimeout`/`cliDeployTimeout`).
- **[blind-hunter]** + **[verification-gap]** (pre-verified) No test exercises the new `lifecycle status` CLI dispatch/flag-parsing path (`runLifecycle(["status",...])`, `runLifecycleStatus`'s trailing-arg rejection) — `install`/`deploy` both got this coverage when added, `status` didn't. — verdict: **medium**. Confirmed via grep: no test calls `runLifecycle` or `run` with `"status"`, and no test calls `runLifecycleStatus` directly.
- **[blind-hunter]** `handleLifecycleStatus`'s success path (calling the real `k8sclient.Status`, encoding the 200 JSON body) is entirely untested — it calls `Status` directly rather than the injectable `StatusWith`, so there's no seam for a fake-backed happy-path test. — verdict: **medium**. Confirmed; `status_test.go` only covers method-rejection and error-envelope paths.
- **[verification-gap]** `serve`'s `/api/lifecycle/status` mux registration is never exercised end-to-end through `runServe` (only the handler in isolation, and only `runServe`'s flag-parsing/listen-failure paths). — verdict: **medium** (filed disposition: **defer**). This mirrors a pre-existing pattern from Story 1.2 (the `/healthz` route was never end-to-end tested through `runServe` either) — closing it here would mean introducing a new testing pattern beyond this story's scope rather than extending an established one. Deferred, not fixed now.
- **[blind-hunter]** `spec-1-3-check-benchmark-status.md`'s Tasks & Acceptance checkboxes are all still unchecked, and Implementation Notes/Spec Change Log are empty, despite the code being complete. — verdict: **false** (rejected). Its fix is editing this build's own spec/tracking artifact, out of scope for a triage action per this workflow's rule — handled by the normal Tasks & Acceptance Verification step instead.
- **[blind-hunter]** `componentStatuses`' `Ready: ready >= desired` makes a Deployment intentionally scaled to 0 replicas (`0/0`, `Ready=true`) numerically indistinguishable from one that doesn't exist yet (`0/0`, `Ready=false`) except by the boolean itself. — verdict: **medium**. Confirmed. Not reachable today (this story's chart hardcodes `replicas: 1`), but Epic 2's `scale()` was already decided to accept 0 as valid (correct-course Decision 3) — this function is being authored now and will hit this ambiguity as soon as that lands.
- **[blind-hunter]** CLI `status()` printer renders `"lock: held (operation: )"` — an awkward blank — when `LockHeld` is true but `LockOperation` is empty (the documented case of a Lease not created by `AcquireLock`). — verdict: **low**. Confirmed at `main.go:256`. Grouped with the two rows below (same root cause: empty `LockOperation` isn't defaulted anywhere).
- **[edge-case-hunter]** Same CLI finding, independently reported. — verdict: **low**. Grouped with the row above.
- **[edge-case-hunter]** The JSON API has the same gap from the other side: `lockOperation`'s `omitempty` means the field is silently absent from the response body when held-but-unknown, rather than an explicit `"unknown"` value. — verdict: **low**. Confirmed. `lockHeld` (no `omitempty`) already lets a careful client distinguish held-vs-not regardless, so this is a minor ergonomics gap, not a functional ambiguity — grouped with the two rows above; fixing it at the source (default the operation string, not per-consumer) fixes all three at once.
- **[blind-hunter]** The frozen spec's lock-operation-detection decision doesn't address what happens when a future operation (e.g. `scale()`) holds the lock without its own case in `StatusWith`'s switch — it silently falls through to the generic `exists()`-based derivation, with no comment flagging this as a trap for the next story. — verdict: **low**. Confirmed; `install()`'s equivalent fallthrough is deliberate and commented, but nothing warns a future author adding a new operation to also add a case here.

## Design Notes

`status()` never calls the health endpoints over HTTP to determine component readiness — it reads each Deployment's `.status.readyReplicas`/`.status.replicas` directly via client-go, the same Kubernetes-native signal Epic 4's `get_resource_usage` will later use (AD-17). This avoids adding an HTTP-probing dependency for state Kubernetes already tracks, and keeps `status()` answerable even if a component's own HTTP server were somehow unreachable but its pod is otherwise healthy.

## Verification

**Commands:**
- `go build ./...` -- expected: the module compiles cleanly
- `go vet ./...` -- expected: clean
- `go test ./...` -- expected: passes, including `status.go`'s state-derivation tests and the updated `AcquireLock` call-site tests

**Manual checks (if no CLI):**
- Requires a live `kind`/`k3d` cluster (same as Stories 1.1/1.2) — Achintha should run `control-plane lifecycle status` before `install()`, confirm `not-deployed`; run it again after `deploy()` completes, confirm `running` with both components ready; and (if timing allows) run it while a `deploy()` is in flight in another terminal, confirming `deploying`.
