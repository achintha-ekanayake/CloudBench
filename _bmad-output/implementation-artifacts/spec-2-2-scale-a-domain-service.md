---
title: 'Scale a domain service'
type: 'feature'
created: '09-17-2026'
status: 'done'
route: 'dispatch'
review_loop_iteration: 0
context: []
baseline_commit: '59e21d76f3f35f8c03c8fcfa11c2e704199d2d40'
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** Operators can deploy the full four-service topology (Story 2.1) but have no way to change a domain service's replica count for capacity experiments — Lifecycle's `scale(service_id, replicas)` operation doesn't exist yet, and even a manual patch wouldn't survive a later `deploy()` re-run.

**Approach:** Add `scale()` as a new `k8sclient` operation, CLI-only (mirrors `teardown()`'s CLI-only precedent, Story 1.4; HTTP exposure deferred — see Design Notes), that patches the target Deployment's replica count directly via client-go (AD-10), guarded by the same cluster-wide lifecycle lock `install()`/`deploy()`/`teardown()` already use. Fire-and-forget: patches and returns once the API call is accepted, without waiting for pods to converge (matches `teardown()`'s namespace-deletion precedent) — convergence is observable afterward via `status()`/`kubectl`. Also fixes the four domain-service Helm templates so a `scale()` change survives a later `deploy()` instead of being silently reverted.

## Boundaries & Constraints

**Always:**
- `scale()` accepts only the four domain service names (`frontend`, `catalog`, `checkout`, `orders`); any other `service_id` is AD-13's 404.
- `scale()` accepts `0` as a valid replica count (AD-13); only a negative value is AD-13's 400/"unreachable".
- `scale()` acquires `lock.go`'s existing Lease lock via a new `OperationScale` identifier — AD-13's 409 if another lifecycle-mutating call holds it. Held only for the patch call, not for convergence.
- `status()` gains a `StateScaling` case for when the lock is held for `OperationScale`, mirroring `deploying`/`tearing-down` — closes the gap `status.go`'s own comment flags.
- The four domain-service Deployment templates omit `.spec.replicas` (done — see Code Map) so a `scale()` change persists across a later `deploy()`.

**Never:**
- Never route `scale()` through Helm (AD-10): patches the Helm-managed Deployment via client-go directly, never a Helm install/upgrade re-run.
- `scale()` does not block until replicas converge — it returns once the patch is accepted. A stuck scheduling failure isn't a `scale()` error; callers poll `status()`/`get_resource_usage()` afterward.
- Not in scope: HTTP exposure via `serve` — deferred (`deferred-work.md`), CLI-only this story. epics.md's AC doesn't require HTTP.
- Not in scope: extending `status()`'s `componentDeployments` to the full topology — a pre-existing Story 2.1 gap, unrelated to `scale()`.
- Not in scope: Epic 4's `get_resource_usage()` itself — this story only needs `scale()`'s effect to be real.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| Happy path | full topology deployed; `scale("catalog", 3)` | `catalog` Deployment's `.spec.replicas` becomes 3 | N/A |
| Zero replicas | `scale("catalog", 0)` | accepted, not rejected as unreachable | N/A |
| Unknown service | `scale("postgres-catalog", 2)` or `scale("bogus", 2)` | rejected | AD-13 404 `unknown_service` envelope |
| Negative replicas | `scale("catalog", -1)` | rejected | AD-13 400 `invalid_replicas` envelope |
| Concurrent lifecycle op | `scale()` called while `deploy()`/`teardown()`/another `scale()` holds the lock | rejected | AD-13 409 `lifecycle_operation_in_progress` envelope |
| Not yet deployed | `scale("catalog", 2)` before `deploy()` has ever run | rejected (target Deployment doesn't exist) | AD-13 404 envelope |
| Scale survives redeploy | `scale("catalog", 3)`, then `deploy()` runs again | `catalog` stays at 3 replicas, not reverted | N/A |

</frozen-after-approval>

## Code Map

- `Benchmark/deploy/helm/cloudbench-benchmark/templates/{catalog,checkout,orders,frontend}-deployment.yaml` -- **done**: removed hardcoded `replicas: 1`. K8s defaults a new Deployment to 1 replica on create; absent from every rendered revision, Helm's three-way merge never reverts a live `scale()` change on a later `deploy()`. `control-plane-deployment.yaml` left hardcoded (never scaled here).
- `Benchmark/internal/controlplane/k8sclient/lock.go` -- add `OperationScale = "scale"` constant, alongside `OperationDeploy`/`OperationTeardown`
- `Benchmark/internal/controlplane/k8sclient/errors.go` -- add `NewUnknownServiceError` (404), `NewInvalidReplicasError` (400); generalize `NewNotDeployedError`'s hardcoded `"teardown:"` prefix so `scale()` can reuse it
- `Benchmark/internal/controlplane/k8sclient/scale.go` -- new; `Scale`/`ScaleWith` (mirrors `deploy.go`/`teardown.go`'s `X`/`XWith` split): validates `service_id`/`replicas`, acquires the lock, patches the Deployment via client-go
- `Benchmark/internal/controlplane/k8sclient/status.go` -- add `StateScaling`, a `held && operation == OperationScale` case in `StatusWith`'s switch
- `Benchmark/cmd/control-plane/main.go` -- add `lifecycle scale` CLI subcommand (`--service`, `--replicas`, `--kubeconfig`)

## Tasks & Acceptance

**Execution:**
- [x] chart templates above -- remove hardcoded `replicas: 1` -- done during planning; `go build`/`go test ./...` pass
- [x] `lock.go` -- add `OperationScale` constant
- [x] `errors.go` -- add `NewUnknownServiceError`/`NewInvalidReplicasError`, generalize `NewNotDeployedError`
- [x] `scale.go` -- implement `Scale`/`ScaleWith`
- [x] `status.go` -- add `StateScaling` handling
- [x] `main.go` -- add `lifecycle scale` CLI subcommand
- [x] Unit tests: `ScaleWith` (fake clientset), CLI flag parsing, a chart-render regression test asserting `replicas` stays absent from the four manifests

**Acceptance Criteria:**
- Given the full topology is deployed, when the operator calls `scale("catalog", 3)`, then `catalog`'s Deployment spec updates to 3 replicas
- Given the full topology is deployed, calling `scale` on an unknown `service_id` returns AD-13's 404 envelope
- Given the full topology is deployed, `scale(service_id, 0)` is accepted, not rejected as "unreachable"
- Given another lifecycle-mutating call already holds the lock, calling `scale` returns AD-13's 409 envelope

## Implementation Notes

- `patchReplicas` (`scale.go`) uses a JSON merge patch (`types.MergePatchType`) against `AppsV1().Deployments(Namespace).Patch`, not `UpdateScale`'s scale subresource -- simpler, atomic (no separate Get needed), and the Deployment stays Helm-managed since the patch only names `spec.replicas`.
- Validation order in `ScaleWith` mirrors `DeployWith`'s prerequisites-before-lock ordering: unknown-service (404) and negative-replicas (400) are both checked before the lock is even acquired, so a malformed call never touches the Lease. The not-deployed (404) case is only detectable once the patch itself runs (there's no cheap existence check that doesn't also require the lock, unlike `TeardownWith`'s namespace check), so it's checked after the lock is acquired, same as `DeployWith`'s/`TeardownWith`'s own `rel.exists()` calls.
- `runLifecycleScale` (`main.go`) uses `flag.FlagSet.Visit` to distinguish "`--replicas` never passed" from "`--replicas -1` passed" -- the CLI only enforces presence, never negativity, so `ScaleWith`'s own 400 stays the single source of truth for that check (no duplicate/divergent validation).
- `NewNotDeployedError`'s signature changed (`detail string` -> `operation, detail string`) to drop the hardcoded `"teardown:"` prefix per the Code Map; the one existing call site (`teardown.go`) and its test (`errors_test.go`) were updated to pass `"teardown"` explicitly.
- I/O matrix's "scale survives redeploy" row has no `go test`-level covering test beyond `TestLoadEmbeddedChart_DomainServiceDeploymentsOmitReplicas` (verifies the necessary precondition: the rendered manifest never re-specifies `replicas`). The behavior itself — a live Deployment's replica count surviving Helm's actual upgrade merge — is Kubernetes/Helm platform behavior, not logic this codebase implements, so it's covered by the spec's manual check (`kubectl` against a `kind` cluster) instead, consistent with every prior story's precedent for anything requiring a live cluster (deferred-work.md).

## Spec Change Log

## Review Triage Log

- **`int32(*replicas)` narrowing has no range guard** (`main.go`'s `runLifecycleScale`; found by verification-gap + edge-case-hunter) — verdict: **low**. Confirmed: `--replicas` parses as a platform `int` then narrows via a bare `int32()` conversion; an out-of-int32-range value silently wraps instead of erroring. Real but requires a deliberately absurd input. Routed: patch.
- **`status.go`'s `ComponentStatus` doc comment is stale** ("not reachable in Epic 1 (the chart hardcodes `replicas: 1`)... once [scale()] does"; found by verification-gap + blind-hunter, echoed by the spec's own Boundaries phrasing per blind-hunter) — verdict: **low**. Confirmed stale (scale() now exists, frontend's hardcode is removed) — comment-only, no behavioral effect. The companion sub-claim ("no test covers a live-scaled-to-0 component") is **false**: `TestStatusWith_ExistingDeploymentScaledToZeroIsDistinguishableFromMissing` already covers this generically (component-name-agnostic). Routed: patch (comment reword only).
- **`scalableServices` (scale.go) duplicates `componentDeployments` (status.go)** as a second, disagreeing domain-service list; drift risk not logged (found by blind-hunter) — verdict: **low**. Confirmed — an explicit, reasoned Design Notes decision ("no canonical list yet... a later epic can share it"), but the drift risk itself was never recorded anywhere durable. Routed: patch (deferred-work.md entry).
- **CLI error messages for missing `--service`/`--replicas` don't name the valid service set** (found by blind-hunter) — verdict: **low**, symptom of the list-duplication finding above. Routed: patch.
- **`TestScaleWith_LockHeldReturns409AndSkipsPatch` never asserts `Code == "lifecycle_operation_in_progress"`** (found by blind-hunter) — verdict: **low**. Confirmed: `NewLockHeldError` does set that code (`errors.go`), sibling 404/400 tests in the same file assert `Code`, this one only checks `HTTPStatus`. Routed: patch.
- **`cliScaleTimeout`'s comment says "similar to statusTimeout/installTimeout"** but those are 5s and 30s respectively, a 6x spread (found by blind-hunter) — verdict: **low**. True but no named harm to any caller. Routed: patch (wording only).
- **`LockLeaseDuration`'s "keep these three in sync" comment omits `cliScaleTimeout`** as a 4th lock-holder (found by blind-hunter) — verdict: **low**. Confirmed via direct read; not currently a bug (30s << 10m lease), but the enumerated invariant list went stale. Routed: patch.
- **Manual verification only exercises `catalog`'s redeploy-survival**, not `checkout`/`orders`/`frontend` (found by blind-hunter) — verdict: **low**. Confirmed — all four got the identical chart fix and are covered by the automated chart-render test, but only `catalog` gets a live spot-check. Routed: patch (clarify the manual-check note rather than 4x the manual work).
- **deferred-work.md's HTTP-exposure entry undersells urgency**, naming Story 5.3 as a concrete consumer without flagging a possible Epic-5 blocking dependency (found by blind-hunter) — verdict: **false**. epics.md's Story 5.3 AC doesn't specify `scale()` must be HTTP-triggered rather than CLI-invoked by an operator/test-harness step, so the existing "deferred, not blocking" framing isn't misleading.
- **Intent's "convergence is observable afterward via `status()`/`kubectl`" overclaims for `catalog`/`checkout`/`orders`** (found by edge-case-hunter, echoed by blind-hunter) — verdict: **false**. Refuted by (a) the natural "X/Y" reading as "via X or Y" — `kubectl` genuinely works for all four; (b) the very next section, Boundaries, explicitly and correctly discloses `componentDeployments`'s gap two paragraphs later in the same frozen block, so no reader of the full block is misled.
- **Chart-fix migration edge case**: removing hardcoded `replicas: 1` could, depending on Helm's exact three-way-merge mechanics, cause a one-time revert-to-1 on the first `deploy()` that transitions an already-scaled cluster onto this chart (found by edge-case-hunter, low confidence) — verdict: **maybe-false**. Kubernetes' documented behavior for a field removed between chart revisions (a merge-patch unsetting a defaulted field can cause the API server to re-default it) makes this a real general risk in the abstract — but the specific failure requires a cluster already scaled away from 1 *under the pre-fix chart*, which is impossible here since `scale()` (the only way to scale away from 1) ships in this exact same diff as the fix. What would settle it: none of this project's reachable states let that precondition occur. Routed: defer (record the general Kubernetes/Helm gotcha for awareness on any future chart change).

**`bmad-review` pass (post-merge-ready, before push) — adversarial + edge-case-hunter + verification-gap:**

- **`ScaleWith`'s deferred lock-release can mask a successful patch**: if `patchReplicas` succeeds (`err == nil`) but the deferred `releaseLock` call then fails, `err` is overwritten with the release error, so the caller sees `scale()` as failed even though the Deployment was already patched (found by edge-case-hunter) — verdict: **medium**. Confirmed by direct read of `scale.go`'s deferred-release block. Not unique to `scale()`: `DeployWith` (`deploy.go`) and `TeardownWith` (`teardown.go`) share the byte-for-byte identical pattern, predating this story — `scale.go`'s own comment says it deliberately mirrors them. Routed: **defer**, not patch — fixing only `scale()` would make its error-reporting inconsistent with the other two lifecycle-mutating operations for no good reason; the right fix touches all three files together, which is bigger than this story's footprint. Logged to `deferred-work.md`.
- **CLI error messages for missing `--service`/`--replicas` didn't actually name the valid service set**, despite this same Review Triage Log's earlier row recording it as "Routed: patch" (found by adversarial) — verdict: **high** (as a process failure, not a code defect): the fix was decided but never included in the patch batch sent to the implementation agent, so the log claimed completed work that wasn't done. Fixed now (`main.go`'s `--service is required` error).
- Everything else adversarial raised (12 findings total) was either fixed directly (stale/imprecise comments on `ScaleWith`'s doc reference, the `int32` guard's 32-bit-build note, `cliScaleTimeout`'s `AcquireLock`-retry confirmation, the platform-dependent test assertion, a `scalableServices`/`componentDeployments` drift-guard test, the success message's `status()` coverage caveat) or explicitly documented rather than silently accepted (the cluster-wide-lock concurrency limitation, the chart-wide HPA/PDB audit, the `NewNotDeployedError` call-site grep) — see Design Notes and Implementation Notes below for each. verification-gap reported no gaps.

## Design Notes

- `deploy()`/`teardown()` are separate one-shot CLI processes sharing no memory with `serve`, so only `lock.go`'s cluster-side Lease — not AD-10's "in-process lock" text — can coordinate `scale()` against them. Reused here via `OperationScale`.
- No canonical list of the four domain service names exists yet; `scale.go` declares its own local validation list. A later epic can share it if needed.
- HTTP exposure is deferred, not dropped (`deferred-work.md`): epics.md's Story 2.2 AC never requires it. **Correction (2026-09-19, epic-2 retro Finding C):** this was originally written claiming AD-2's "no CLI-only operations" rule was "still-unreconciled" by Story 1.4 (for `teardown()`) — that was false. Story 1.4's own Bootstrap-exception clause explicitly reconciled AD-2 already, and its text at the time kept `scale()` HTTP-exposed, directly contradicting this story shipping it CLI-only. AD-2 has since been amended (2026-09-19) with its own separate `scale()` CLI-only-for-now exception, distinct from `install()`/`deploy()`/`teardown()`'s structural bootstrap exception: `scale()` was never bootstrap-constrained the way those three are, this was purely a scope deferral.
- Fire-and-forget is deliberate, not a shortcut: epics.md's "pod count converges to 3" is satisfied by Verification's manual `kubectl` check, not `scale()`'s return — the same pattern Kubernetes' own HPA uses (patch-and-walk-away; convergence is separately observable).
- **Known limitation (found by `bmad-review`'s adversarial lens):** the lifecycle lock is cluster-wide, not per-service, so `scale()` calls to two *different* services can't run concurrently — one gets AD-13's 409 even though they touch disjoint Deployments. This is expected behavior given the shared Lease design (`OperationInstall`/`OperationDeploy`/`OperationTeardown`/`OperationScale` all serialize on the same `LockName`), not a bug, but a script that scales multiple services back-to-back should expect and retry on a 409 rather than treating it as a failure. A per-service lock key would remove this constraint; filed to `deferred-work.md` as a possible future enhancement, not required by any current epic AC.
- Chart audit (found by `bmad-review`'s adversarial lens): grepped every template in `deploy/helm/cloudbench-benchmark/templates/` for other `replicas`/`minAvailable`/`HorizontalPodAutoscaler`/`PodDisruptionBudget` references before removing the four domain services' hardcoded `replicas: 1` — none exist. The chart has no HPA or PodDisruptionBudget resources at all, and the three StatefulSets (`postgres-catalog`/`postgres-orders`/`redis`/`nats`) and `control-plane` keep their own independent hardcoded `replicas: 1`, unaffected by this change.
- `NewNotDeployedError`'s signature change (found by `bmad-review`'s adversarial lens): confirmed via a repo-wide grep for `NewNotDeployedError(` that exactly two call sites exist (`teardown.go`, `scale.go`), both already updated to the new `(operation, detail)` signature — not merely inferred from `go build` passing.

## Verification

**Commands:**
- `cd Benchmark && go build ./...` -- expected: builds clean
- `cd Benchmark && go test ./...` -- expected: all unit tests pass

**Manual checks (if no CLI):**
- Achintha runs `control-plane lifecycle deploy` against a `kind` cluster (if not already deployed), then `control-plane lifecycle scale --service catalog --replicas 3 [--kubeconfig path]`, confirms via `kubectl get deploy catalog -n cloudbench` that replicas converge to 3, runs `deploy` again and confirms `catalog` is still at 3 (not reverted), then scales back to 1. This spot-check is deliberately catalog-only: `checkout`/`orders`/`frontend` received the identical chart-template edit (Code Map) and the chart-render test (`TestLoadEmbeddedChart_DomainServiceDeploymentsOmitReplicas`) proves all four render identically with `replicas` absent — but that test only proves the *static* rendered manifest, not the live Helm three-way-merge behavior against an already-scaled Deployment for those three specifically. That residual risk is real, not fully closed by catalog's spot-check alone; extending the manual check to all four (or automating it against a `kind` cluster in CI) is tracked in `deferred-work.md`'s pre-existing "no automated integration/e2e test" entry rather than duplicated here.
