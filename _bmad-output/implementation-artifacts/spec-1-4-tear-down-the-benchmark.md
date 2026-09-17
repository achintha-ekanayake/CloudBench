---
title: 'Tear down the benchmark (Story 1.4)'
type: 'feature'
created: '2026-09-16'
status: 'done'
route: 'dispatch'
review_loop_iteration: 0
context: ['{project-root}/_bmad-output/implementation-artifacts/epic-1-context.md']
baseline_commit: 'bd7db797878528c6a5f294cbd40c126dd9027d3a'
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** Once `deploy()` (Story 1.2) has stood up the benchmark, there's no way to cleanly remove it — an operator is stuck manually running `helm uninstall` and `kubectl delete` commands to get back to a clean cluster.

**Approach:** Implement `teardown()`: uninstall the Helm release (control-plane + `frontend` terminate), then delete the `cloudbench` namespace entirely — which cascades to remove `install()`'s placeholder Secret/PVC, Helm's own release-tracking Secrets, and the lifecycle lock Lease in one step, returning the cluster to its exact pre-`install()` state.

**Decision — invocation mode (2026-09-16):** `teardown()` is a CLI subcommand, `control-plane lifecycle teardown [--kubeconfig path]` — CLI-only, like `install()`/`deploy()`, not exposed via `serve`. This reverses the HTTP-exposure part of Story 1.1's original decision text (which named `status()`/`scale()`/`teardown()` as `serve`-handled) specifically for `teardown()`: it must delete the Kubernetes Deployment its own process runs in, and doing that from an HTTP handler running inside that same Deployment means the handler could be killed mid-request before its response or its own follow-up cleanup steps (namespace deletion) complete — the same reason `helm uninstall` itself is always run from an external client, never from inside the release being uninstalled. Running it as an external CLI process (using the operator's local kubeconfig, like `install()`/`deploy()`) sidesteps the problem entirely rather than shipping an HTTP path whose reliability would depend on a pod-termination-grace-period race. `status()`'s `serve`-exposure is unaffected — it's read-only and doesn't delete anything.

**Decision — cleanup mechanism (2026-09-16):** after the Helm uninstall, `teardown()` deletes the `cloudbench` namespace itself (client-go, one call) rather than individually reversing `install()`'s namespace/Secret/PVC creation. Kubernetes' namespace deletion cascades to remove everything inside it — the placeholder Secret/PVC, Helm's own release-storage Secrets, and the lifecycle lock Lease — which is both simpler than three separate deletes and a more literal match for "the cluster's exact pre-`install()` state" (no namespace existed before `install()` either). The namespace `Delete` call is fire-and-forget, matching `install()`'s own pattern of not blocking on eventual-consistency: Kubernetes namespace termination is inherently asynchronous and can take longer than a reasonable CLI timeout, so `teardown()` reports success once the delete request is accepted, not once the namespace has fully finished terminating.

**Decision — not-deployed semantics (amended 2026-09-17, review finding):** `teardown()` returns AD-13's 404 only when the `cloudbench` namespace itself doesn't exist — not when the Helm release doesn't exist. `deploy()` already requires `install()`'s namespace to exist first (AD-10's ordering decision), so namespace-exists is a strictly broader, safe condition that's always true whenever the release exists. Gating on the release alone (the original decision) had a real gap: if `deleteNamespace` failed after a successful `rel.uninstall()`, a retried `teardown()` would find the release already gone and return 404 immediately, permanently orphaning the namespace with no path through the tool to finish cleanup. Gating on the namespace instead makes `teardown()` self-healing across partial failures — a retry always finds the namespace still present, tolerates the release already being gone (skips `uninstall()` rather than erroring), and retries the namespace deletion.

</frozen-after-approval>

## Code Map

- `Benchmark/internal/controlplane/k8sclient/teardown.go` -- new; mirrors `deploy.go`'s structure: verify the release exists (AD-13 404 if not), acquire the lifecycle lock (`OperationTeardown` — the constant already exists from Story 1.3), Helm uninstall, delete the `cloudbench` namespace, release the lock (a no-op if the namespace deletion already removed the Lease)
- `Benchmark/cmd/control-plane/main.go` -- modify; add `lifecycle teardown` CLI subcommand alongside `install`/`deploy`/`status`

## Tasks & Acceptance

**Execution:**
- [x] `Benchmark/internal/controlplane/k8sclient/teardown.go` -- `Teardown`/`TeardownWith` (mirrors `Deploy`/`DeployWith`'s real-vs-testable split): 404 if the namespace doesn't exist (amended gate, see Decision above), acquire lock, Helm uninstall via a small interface (mirrors `deploy.go`'s `releaser`, extended with an `uninstall` method), delete the namespace, release the lock
- [x] `Benchmark/cmd/control-plane/main.go` -- `lifecycle teardown` CLI subcommand, flag parsing/trailing-arg rejection matching `install`/`deploy`/`status`'s existing pattern
- [x] Unit tests for `TeardownWith`'s decision logic (namespace-not-found → 404, lock-already-held → 409, release-already-gone → uninstall skipped, happy path acquires lock/uninstalls/deletes namespace/releases lock) using fakes, no live cluster needed

**Acceptance Criteria:**
- Given the benchmark is deployed, when the operator runs `control-plane lifecycle teardown`, then the Helm release uninstalls, the control-plane/`frontend` pods terminate, and the `cloudbench` namespace (with everything in it) is deleted
- Given nothing is deployed (the `cloudbench` namespace doesn't exist), when `teardown()` is called, then it returns the AD-13 404 envelope rather than crashing
- Given the Helm release was already uninstalled but the namespace deletion previously failed (a partial prior teardown), when `teardown()` is retried, then it tolerates the missing release and completes the namespace deletion rather than returning 404
- Given a lifecycle-mutating operation is already holding the lock, when `teardown()` is attempted, then it returns the AD-13 409 envelope (reusing the existing lock from Stories 1.2/1.3)

## Implementation Notes

- **Critical bug caught and fixed in review:** `newUninstallAction` originally never set `WaitStrategy` — verified directly against Helm v4.3.0's vendored source that this makes every real `Uninstall.Run()` fail immediately with `"wait strategy not set"`, before deleting anything. `control-plane lifecycle teardown` would have been completely broken against any real cluster. Fixed by setting `WaitStrategy = kube.StatusWatcherStrategy` (matching `newInstallAction`/`newUpgradeAction`), with a new `TestNewUninstallAction_SetsExpectedFields` test that fails without the fix.
- **Not-deployed gate amended mid-review** (see the frozen Decision text above, changed 2026-09-17): from release-exists to namespace-exists, so a `teardown()` retried after a partial prior failure (uninstall succeeded, namespace delete didn't) can self-heal instead of permanently 404ing once the release is already gone.
- **`ARCHITECTURE-SPINE.md`'s AD-2 amended** to reconcile its "no CLI-only operations" Rule with the CLI-only pattern already established for `install()`/`deploy()` (Story 1.1/1.2) and now `teardown()` — documentation debt closed, not new scope.
- Live-verified end-to-end against the real `kind` cluster (available in this session): `deploy()` → `status()` reports `running` → `teardown()` → namespace fully terminates → `status()` reports `not-deployed` → a repeat `teardown()` returns the clean 404 rather than erroring. This is the first time this session had a live cluster available *before* code was written (Stories 1.1–1.3 were implemented without one), which is exactly how the `WaitStrategy` bug was ultimately caught and confirmed fixed rather than shipped silently.

## Spec Change Log

## Review Triage Log

- **[blind-hunter]** + **[edge-case-hunter]** (both independently) `newUninstallAction` never sets `WaitStrategy` (only `Timeout`), unlike `deploy.go`'s `newInstallAction`/`newUpgradeAction` which both set it to `kube.StatusWatcherStrategy`. — verdict: **high**. I verified this directly against the vendored Helm v4.3.0 source: `Uninstall.Run()` calls `GetWaiterWithOptions(u.WaitStrategy, ...)`, and `case ""` in `kube.Client.GetWaiterWithOptions` returns `errors.New("wait strategy not set...")`. `control-plane lifecycle teardown` fails immediately against any real cluster, before deleting anything. Invisible in the test suite because every `TeardownWith` test uses `mockReleaser`, never the real `helmRelease.uninstall`.
- **[blind-hunter]** + **[verification-gap]** (pre-verified) No test exists for `newUninstallAction`'s field settings, unlike its `newInstallAction`/`newUpgradeAction` siblings which each have one (`TestNewInstallAction_SetsExpectedFields`, `TestNewUpgradeAction_SetsExpectedFields`) — this gap is exactly what let the row above ship undetected. — verdict: **high**.
- **[blind-hunter]** `main.go`'s CLI success message ("release uninstalled and namespace %q deleted") contradicts the documented fire-and-forget semantics of `deleteNamespace` (and the spec's own Decision) — the namespace is still terminating, not already deleted, when this prints. — verdict: **low**. Confirmed.
- **[blind-hunter]** `main.go`'s package doc comment says the rest of the Standard's interfaces "are each their own later story" (implying eventual `serve` exposure) immediately after carving `teardown()` out as permanently CLI-only — self-contradictory phrasing for a future reader. — verdict: **low**. Confirmed.
- **[blind-hunter]** This spec's CLI-only decision for `teardown()` (and, by extension, the same pattern already used for `install()`/`deploy()` since Story 1.1) directly contradicts `ARCHITECTURE-SPINE.md`'s AD-2 Rule text ("All five interfaces are exposed as HTTP/1.1 JSON endpoints... No gRPC, no CLI-only operations"), which neither this spec nor prior ones ever amended. — verdict: **medium**. Confirmed by reading AD-2 directly. This is accumulated documentation debt from Story 1.1 onward, not a defect introduced by this story alone, but this is the moment to reconcile it since a third CLI-only operation is being added.
- **[edge-case-hunter]** `uninstall(ctx)` receives `ctx` but never checks it before calling Helm's blocking, non-context-aware `Run()` — an already-cancelled/expired context is silently ignored rather than failing fast. — verdict: **low**. Confirmed; the underlying "Helm's Uninstall has no context-aware Run" limitation is unavoidable and already documented, but a cheap early `ctx.Err()` guard is still worth adding.
- **[blind-hunter]** + **[edge-case-hunter]** (both independently) `TeardownWith` checks `rel.exists()` before acquiring the lock (mirroring `DeployWith`'s ordering) — a race window where a concurrent call could remove/recreate the release between the check and the lock, surfacing as a raw wrapped error instead of AD-13's clean 404. — verdict: **high**, grouped with the row below (same root cause and fix).
- **[edge-case-hunter]** If `deleteNamespace` fails *after* `rel.uninstall()` already succeeded, a retried `teardown()` finds the release already gone and returns 404 immediately — the namespace (and everything cascading from it) is permanently orphaned with no path through the tool to finish cleaning it up. — verdict: **high**. Confirmed by reading `TeardownWith`'s structure: the initial `rel.exists()` check is the only gate, and it's release-based, not namespace-based.
- **[blind-hunter]** Spec bookkeeping (Tasks checkboxes, `status:`, Implementation Notes) doesn't yet reflect the complete implementation. — verdict: **false** (rejected). Same as Story 1.3's equivalent finding — this is the normal state mid-review, handled by the present step, not a triage action.

## Design Notes

`status()` already has a `case held && operation == OperationTeardown: return StateTearingDown` in `StatusWith`'s switch (added defensively in Story 1.3, ahead of this story existing) — this story needs no changes to `status.go` at all; `teardown()` just needs to call `AcquireLock` with `OperationTeardown`, and `status()` will correctly report `tearing-down` while it runs.

## Verification

**Commands:**
- `go build ./...` -- expected: the module compiles cleanly
- `go vet ./...` -- expected: clean
- `go test ./...` -- expected: passes, including `teardown.go`'s decision-logic tests

**Manual checks (if no CLI):**
- Requires a live `kind`/`k3d` cluster with the benchmark already deployed (Stories 1.1-1.3) — Achintha should run `control-plane lifecycle teardown`, confirm `kubectl get ns cloudbench` eventually reports the namespace terminating/gone, then confirm `control-plane lifecycle status` reports `not-deployed` and a repeat `teardown()` returns the 404 envelope rather than erroring.
