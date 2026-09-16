---
title: 'Install cluster prerequisites (Story 1.1)'
type: 'feature'
created: '2026-09-16'
status: 'done'
route: 'dispatch'
review_loop_iteration: 0
context: ['{project-root}/_bmad-output/implementation-artifacts/epic-1-context.md']
baseline_commit: 'f5f310d0e3116367d344c8a4a069b1ca6785fb6b'
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** The Reference Benchmark's Go monorepo doesn't exist yet, and there's no way for an operator to prepare a target `kind`/`k3d` cluster before `deploy()` (Story 1.2) brings up the control-plane and `frontend`.

**Approach:** Scaffold the Go monorepo (per the architecture spine's Structural Seed) and implement Lifecycle's `install()`: an idempotent, client-go-only step (no Helm, per AD-10) that prepares the cluster and starts no workload.

**Decision — invocation mechanism (2026-09-16):** the `control-plane` binary is dual-mode. A local one-shot CLI subcommand, `control-plane lifecycle install`, talks to the cluster directly via client-go and the operator's local kubeconfig for pre-deploy operations. Once deployed (Story 1.2+), the same binary also runs `control-plane serve` to expose the five HTTP interfaces in-cluster for `status()`/`scale()`/`teardown()`. AD-2's "everything is HTTP" is understood to apply once the control-plane is deployed, not to this bootstrap step.

**Decision — prerequisite scope (2026-09-16):** `install()` creates the `cloudbench` namespace plus a placeholder Secret and PVC, both named `cloudbench-placeholder`, unused until a later story (Epic 2) references them by name. Placeholder Secret holds one key (`placeholder: "unset"`); placeholder PVC requests `1Gi` on the cluster's default StorageClass. Both are expected to be replaced (not extended) once Epic 2 defines real datastore credentials/storage — see Design Notes.

## Boundaries & Constraints

**Always:** `install()` is idempotent — a second call succeeds without error and changes nothing. No workload (control-plane or `frontend`) is started by `install()` alone (AD-10). Cluster access uses client-go's standard kubeconfig loading (`KUBECONFIG` env, then `~/.kube/config`, overridable by flag) — no new config mechanism.

**Never:** Do not implement `deploy()`, `status()`, or `teardown()` (Stories 1.2–1.4). Do not author the Helm chart (Story 1.2's deliverable) — `install()` cannot depend on chart templates that don't exist yet. Do not wire the placeholder Secret/PVC into any running workload — nothing consumes them in this story.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| First install | Cluster has nothing CloudBench-related | Namespace, placeholder Secret, and placeholder PVC created | N/A |
| Repeat install | All three already exist from a prior call | Same success result, no error, no duplicate/mutation | N/A |
| Unreachable cluster | Invalid/missing kubeconfig context | Clear error naming the cause; no partial state left | Non-zero CLI exit, no partially-created resources |

</frozen-after-approval>

## Code Map

- `Benchmark/go.mod` -- new; Go module `cloudbench`, Go 1.27.1, `k8s.io/client-go` v0.37.x (stack pins from ARCHITECTURE-SPINE.md)
- `Benchmark/cmd/control-plane/main.go` -- new; entrypoint dispatching to `lifecycle install` (this story) and a `serve` stub (returns "not yet implemented"; wired up for real in Story 1.2+)
- `Benchmark/internal/controlplane/k8sclient/` -- new package; client-go adapter, this story adds namespace/Secret/PVC ensure logic (AD-10)
- `Benchmark/internal/controlplane/api/` -- create as an empty package placeholder only; later stories (1.2+) add HTTP handlers here per AD-2 — do not build handlers in this story

## Tasks & Acceptance

**Execution:**
- [x] `Benchmark/go.mod` -- initialize the Go module and pin dependencies -- establishes the monorepo scaffold nothing else can start without
- [x] `Benchmark/internal/controlplane/k8sclient/lifecycle.go` -- `EnsureNamespace`, `EnsurePlaceholderSecret`, `EnsurePlaceholderPVC` (each create-or-no-op via client-go, treating `AlreadyExists` as success) -- implements AD-10's idempotent `install()` contract for all three resources
- [x] `Benchmark/cmd/control-plane/main.go` -- `lifecycle install` subcommand calling all three Ensure* functions in sequence; `serve` subcommand stubbed -- gives the operator something to actually run per the dual-mode decision
- [x] Unit test for each `Ensure*` function covering the I/O matrix (first call, repeat call, unreachable cluster via a fake/broken client) -- required per the I/O matrix above

**Acceptance Criteria:**
- Given a target cluster with nothing CloudBench-related on it, when the operator runs `control-plane lifecycle install`, then the `cloudbench` namespace, `cloudbench-placeholder` Secret, and `cloudbench-placeholder` PVC all exist afterward, and no workload pod is running
- Given `install()` has already succeeded once, when it is called again, then it succeeds again with no error and no change to cluster state

## Implementation Notes

- `Benchmark/go.mod` -- module `cloudbench`, `go 1.27.1`, direct dependency `k8s.io/client-go v0.37.0` (resolved by `go mod tidy` against the real module proxy; v0.37.x's only stable tag is v0.37.0). `k8s.io/api` and `k8s.io/apimachinery` come in transitively at the same v0.37.0 line.
- `Benchmark/internal/controlplane/k8sclient/lifecycle.go` -- `EnsureNamespace`, `EnsurePlaceholderSecret`, `EnsurePlaceholderPVC`, each a `Create` call against `kubernetes.Interface` that treats `apierrors.IsAlreadyExists` as success. Secret uses `StringData{"placeholder": "unset"}`; PVC requests `1Gi` with `AccessModes: [ReadWriteOnce]` and `StorageClassName` left nil so the cluster's default StorageClass is used.
- `Benchmark/internal/controlplane/k8sclient/client.go` -- new (not separately called out in the spec's Code Map, but needed to satisfy the "standard kubeconfig loading, no new config mechanism" constraint): `LoadConfig(explicitPath string)` wraps `clientcmd.NewDefaultClientConfigLoadingRules()` (KUBECONFIG env, then `~/.kube/config`) with an optional explicit-path override for a CLI flag, and `NewClient(cfg)` builds the `kubernetes.Interface`.
- `Benchmark/internal/controlplane/api/api.go` -- empty placeholder package per the Code Map; no handlers.
- `Benchmark/cmd/control-plane/main.go` -- manual `os.Args` dispatch (no CLI framework dependency added) to `lifecycle install` (accepts `--kubeconfig`) and `serve` (stub returning a "not yet implemented" error, non-zero exit). `install()` calls the three `Ensure*` functions in sequence via `context.Background()`, stopping at the first error so an unreachable cluster on an early step never attempts the later ones.
- Scaffolded only the directories the Code Map lists (`cmd/control-plane`, `internal/controlplane/k8sclient`, `internal/controlplane/api`) -- deliberately did not create `cmd/frontend`, `internal/domain/frontend`, or `deploy/helm/` even though the architecture spine's full Structural Seed includes them, since they aren't this story's deliverables and the Code Map is explicit about what Story 1.1 creates.
- Tests use `k8s.io/client-go/kubernetes/fake` with a `PrependReactor` on the `"create"` verb to simulate an unreachable/broken cluster (returns a connection-refused-style error) rather than a normal Kubernetes API error, distinguishing that case from `AlreadyExists`. Added `client_test.go` covering `LoadConfig` against a missing kubeconfig path, and a small sequencing test confirming the install steps stop on first failure.

## Spec Change Log

## Review Triage Log

- **[blind-hunter]** `sprint-status.yaml` shows `1-1-install-cluster-prerequisites: in-progress` while the spec is `in-review` with all Tasks checked. — verdict: **medium**. Confirmed mismatch; affects bmad-loop/sprint-planning tooling's view of story state, not just cosmetic.
- **[blind-hunter]** No context deadline/timeout anywhere in the unreachable-cluster path (`context.Background()`, no `rest.Config.Timeout`). — verdict: **medium**. Confirmed: a cluster that black-holes traffic (vs. actively refusing) would hang the CLI indefinitely instead of producing the clear error the I/O matrix requires.
- **[blind-hunter]** `TestInstallSequence_StopsOnFirstFailure` re-implements the 3-step sequence locally rather than calling the real `install()` in `main.go` (package `main`, untestable from `k8sclient`). — verdict: **high**. Confirmed by reading both files; same root cause as the verification-gap finding below.
- **[blind-hunter]** `cmd/control-plane` has no test file at all (`go test ./...` reports "[no test files]"). — verdict: **high**. Confirmed; same root cause as above.
- **[blind-hunter]** `Ensure*` idempotency doesn't verify a pre-existing resource matches what's expected — drift would be silently accepted. — verdict: **false**. The placeholder Secret/PVC are explicitly unused/unconsumed per the spec's Design Notes and Never constraint ("do not wire into any running workload"); drift in an unused resource has no behavioral consequence in this story's scope.
- **[blind-hunter]** Placeholder PVC's nil `StorageClassName` isn't handled if the cluster has no default StorageClass — could stay `Pending` forever while `install()` reports success. — verdict: **low**. Target environment (kind/k3d, AD-11) ships a default StorageClass; the PVC is unconsumed regardless of bind state. Reject: unlikely in everyday use and the fix (bind-status polling, or documentation) is more than a direct correction for an already-unused resource.
- **[blind-hunter]** `go.sum` module paths (`go-openapi/testify/v2`, `swag/jsonutils/fixtures_test`) look anomalous, worth independently verifying. — verdict: **false**. Ran `go mod verify` myself: "all modules verified" — legitimate transitive checksums, not tampering.
- **[blind-hunter]** No `.gitignore` entry anywhere covers Go build artifacts. — verdict: **low**. Confirmed: no root or `Benchmark/.gitignore` ignores compiled binaries. `go build ./...` (this story's own Verification command) doesn't itself drop a stray binary (confirmed empirically), but `go build ./cmd/control-plane` would, and this is the first Go code in the repo — sets precedent. Fix is trivial; kept.
- **[blind-hunter]** Error-message style inconsistency: usage error doesn't quote subcommands, unknown-command error manually escapes quotes instead of `%q`. — verdict: **low**. Confirmed, cosmetic only. Fix is a trivial direct correction; kept.
- **[blind-hunter]** Spec's Verification section lists only `go build`/`go test`, no `go vet`. — verdict: **false** (rejected). Its fix is to edit this build's spec, which is out of scope for a triage action per this workflow's own rule.
- **[edge-case-hunter]** `main.go:68` — `context.Background()`, no deadline. — verdict: **medium**. Same finding as blind-hunter's context-timeout row above, reported independently; same evidence applies.
- **[edge-case-hunter]** `main.go:47-51` — extra positional args after `lifecycle install` flags aren't checked via `fs.NArg()`. — verdict: **low**. Confirmed: trailing garbage arguments are silently accepted. Fix is trivial; kept.
- **[edge-case-hunter]** `client.go:17` — explicit empty `--kubeconfig ""` is indistinguishable from the flag being omitted, silently falling back to default discovery. — verdict: **low**. Reject: deliberately passing an empty override is unlikely in this story's scope (manual local bootstrap, not yet scripted/CI), and distinguishing "explicitly empty" from "unset" needs more than a direct correction.
- **[verification-gap]** `install()`'s stop-on-first-failure sequencing and the CLI dispatch path (`run`/`runLifecycle`/`runServe`) are never exercised by any test — pre-verified with a mutation demonstration (dropping `install()`'s early-return still leaves the existing sequencing test green). — verdict: **high** (filed disposition: patch). Same root cause as the two blind-hunter rows above on this topic.

## Design Notes

The placeholder Secret and PVC created by this story are throwaway: nothing reads or mounts them. When Epic 2 introduces Postgres/Redis and their real credentials/storage needs are known, expect those stories to delete `cloudbench-placeholder` and create the real, purpose-named resources rather than extending this one — a Secret's keys and a PVC's size/storageClass aren't things you grow in place without disruption. Don't design `EnsurePlaceholderSecret`/`EnsurePlaceholderPVC` for reuse by future stories; they exist only to satisfy this story's AC.

## Verification

**Commands:**
- `go build ./...` -- expected: the module compiles cleanly
- `go test ./...` -- expected: passes, including each `Ensure*` function's idempotency and unreachable-cluster cases

**Manual checks (if no CLI):**
- Requires a live `kind`/`k3d` cluster (not available in this session) — Achintha should run `control-plane lifecycle install` twice against a local cluster and confirm `kubectl get ns cloudbench`, `kubectl -n cloudbench get secret cloudbench-placeholder`, and `kubectl -n cloudbench get pvc cloudbench-placeholder` all exist after the first call, with both calls exiting successfully.
