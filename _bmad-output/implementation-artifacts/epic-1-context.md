# Epic 1 Context: Minimal Deployable Skeleton

<!-- Compiled from planning artifacts. Edit freely. Regenerate with compile-epic-context if planning docs change. -->

## Goal

An operator needs to be able to install, deploy, and tear down a minimal version of the benchmark — the control-plane binary plus a single domain service (`frontend`) — through the Helm-based lifecycle plumbing, before the full four-service topology is built. This epic proves out that plumbing (namespace/prerequisite setup, Helm release management, status reporting, clean teardown) in isolation, so later epics can extend it to the full topology without re-deriving the lifecycle mechanics. This epic is also the project's scaffold: its first story lays down the Go monorepo source tree.

## Stories

- Story 1.1: Install cluster prerequisites
- Story 1.2: Deploy the minimal benchmark
- Story 1.3: Check benchmark status
- Story 1.4: Tear down the benchmark

## Requirements & Constraints

- Covers Lifecycle's `install()`, `deploy()`, `teardown()`, and `status()` only — `scale()` and the full 4-service topology are out of scope for this epic (Epic 2).
- `install()` must idempotently prepare cluster prerequisites (namespace, secrets, PVCs) without starting any workload; calling it twice must be safe.
- `deploy()` must bring up a running control-plane + `frontend` and be re-callable (an upgrade, not an error) if already deployed.
- `status()` must reflect real, observed component state — never a cached or assumed value — including before any deploy and during in-flight operations.
- `teardown()` must remove the deployed workload and also reverse `install()`'s prerequisites, returning the cluster to its exact pre-`install()` state.
- Lifecycle operations are never aliased to Workload's `start()`/`stop()` — those verbs are reserved for traffic control (a later epic).
- The benchmark must not self-classify health (HEALTHY/DEGRADED/FAILED); Lifecycle/status reporting stays limited to raw observed state.
- Implementation language is Go; target platform is a Kubernetes cluster (local `kind`/`k3d` for now — a larger/cloud cluster is explicitly deferred).
- This is an existence-proof implementation, not the Standard's definition — avoid over- or under-building relative to that scope.

## Technical Decisions

- **Control-plane / data-plane split:** one Go control-plane binary owns all Kubernetes/Helm access; `frontend` carries no control logic.
- **`install()` vs `deploy()` are distinct, not aliases.** `install()` idempotently prepares the cluster directly via client-go (namespace, secrets, PVCs, any chart-assumed prerequisite) and starts no workload. `deploy()` then runs the Helm release install/upgrade. `deploy()` checks that `install()`'s prerequisites exist first; if missing, it returns a 400 error naming `install()` as the fix rather than attempting a partial apply.
- **Concurrency:** the control-plane holds an in-process lock per release; a second lifecycle-mutating call (`deploy`/`scale`/`teardown`) arriving while one is in flight is rejected with a 409.
- **Upgrade safety:** Helm install/upgrade runs with `--atomic`, so a failed `deploy()` auto-rolls-back to the last successful release; `status()` then reports that pre-upgrade state and `deploy()` can simply be retried.
- **Status states:** before any `install()` has run, `status()` reports the same well-formed "not deployed" state as before `deploy()` (no separate pre-install state). While `deploy()`/`teardown()` is in flight, `status()` reports an explicit transitional value (`"deploying"`/`"tearing-down"`), not the pre- or post-operation state.
- **Deploy mechanism:** the control-plane embeds `helm.sh/helm/v4`'s `pkg/action` package (Helm v4, not v3 — v3 is maintenance-only). The chart pins literal Kubernetes Service names (`control-plane`, `frontend`, etc.) with Helm's fullname/release-name prefixing disabled, so control-plane code can use bare names directly.
- **Error envelope:** every failure returns the matching HTTP status code (404 unknown target, 400 invalid/blocked precondition, 409 concurrent-operation conflict) with body `{"error":{"code":"...","message":"..."}}`. No endpoint returns 200 on failure.
- **Images:** each Go binary builds to `cloudbench/<service>:dev` and loads into the cluster via `kind load docker-image` / `k3d image import` — no registry at this stage.
- **Known open gap (flagged, unresolved as of this writing):** the architecture calls for "a single Helm chart" containing the full topology, but Epic 1 only deploys a minimal subset (control-plane + `frontend`). How the chart expresses a minimal-vs-full deploy (e.g. conditional values, or the chart simply growing in Epic 2) is not yet decided — resolve pragmatically for Epic 1 and expect Epic 2 to extend the same chart.
- **Repo scaffold (Story 1.1):** greenfield Go monorepo under `Benchmark/`, with `cmd/control-plane/`, `cmd/frontend/`, `internal/controlplane/api/` (lifecycle handler lives here), `internal/controlplane/k8sclient/` (client-go + Helm v4 adapter), `internal/domain/frontend/`, and `deploy/helm/cloudbench-benchmark/` for the chart. No external scaffolding tool is used.
- **Stack pins relevant here:** Go 1.27.1, Kubernetes (kind/k3d) 1.37.x, `k8s.io/client-go` v0.37.x, `helm.sh/helm/v4` v4.3.0.

## Cross-Story Dependencies

- Story 1.2 (`deploy()`) depends on Story 1.1 (`install()`) having run first; the control-plane enforces this ordering itself (400 if skipped), so the two stories' behavior is coupled.
- Story 1.3 (`status()`) must correctly report the states produced by both 1.1/1.2 (not-deployed, deploying, running) and 1.4 (tearing-down), so it can't be fully validated until deploy and teardown exist.
- Story 1.4 (`teardown()`) reverses both Story 1.2's Helm release and Story 1.1's prerequisites — it depends on both being implemented first.
- This epic is a forward dependency for Epic 2, which extends the same Helm chart and lifecycle plumbing to add `scale()` and the full four-service topology; keep the lifecycle/chart approach here extensible rather than `frontend`-specific where reasonable.
