# Epic 2 Context: Full Four-Service Topology

<!-- Compiled from planning artifacts. Edit freely. Regenerate with compile-epic-context if planning docs change. -->

## Goal

An operator can deploy, scale, and tear down the complete benchmark topology — all four domain services (`frontend`, `catalog`, `checkout`, `orders`), both Postgres instances, Redis, and NATS — as a single Helm release, with each dependency edge (sync HTTP, cache, database, async messaging) actually live and exercisable. This epic completes Lifecycle's `scale` operation and the full topology, building on Epic 1's minimal skeleton (control-plane + `frontend` only).

## Stories

- Story 2.1: Deploy the full four-service topology
- Story 2.2: Scale a domain service
- Story 2.3: Tear down the full topology

## Requirements & Constraints

- Go implementation on Kubernetes; Lifecycle operations must be named `deploy`/`scale`/`teardown` — never `start`/`stop` (reserved for Workload).
- `scale`'s effect must be observable via `get_resource_usage` (Epic 4) — this is the operation's own success criterion.
- `scale` accepts only the four domain service names (`frontend`, `catalog`, `checkout`, `orders`); unknown `service_id` → 404. `0` replicas is a valid, accepted count (simulates a hard-down dependency), not rejected as "unreachable."
- A lifecycle-mutating call (`deploy`/`scale`/`teardown`) arriving while another is already in flight → 409, via an in-process per-release lock.
- `checkout` → `orders` delivery must be at-least-once and `orders`' write idempotent (keyed on order ID) — redelivery after a crash-before-ack must never create a duplicate row.
- `catalog` must read through Redis before falling back to its own Postgres instance; each of `catalog`/`orders` owns its own Postgres — no cross-service DB access.
- Teardown must remove all domain pods, both Postgres instances, Redis, NATS, and their PVCs; a second `teardown()` call → 404, not a crash.
- Failures use the standard envelope: matching HTTP status + `{"error":{"code":...,"message":...}}`.

## Technical Decisions

- **Deploy mechanism (Helm v4):** control-plane embeds `helm.sh/helm/v4` `pkg/action` to install/upgrade/uninstall one chart containing control-plane, all four domain services, both Postgres instances, Redis, NATS, Prometheus, and metrics-server. `scale` goes through client-go against the same Helm-managed Deployment object — never a separate untracked patch path. `deploy()` re-runs use `--atomic`, auto-rolling back a failed upgrade to the last successful release.
- **CLI vs HTTP exposure:** `deploy()` and `teardown()` are CLI-only (they bootstrap or tear down the very process that would serve HTTP), never exposed via the running control-plane's HTTP server. `status()` is read-only/safely-reinvocable and remains HTTP-exposed via `serve`. `scale()` is likewise safely-reinvocable in principle, but Story 2.2 shipped it CLI-only anyway — a scope deferral (AD-2's own "`scale()` CLI-only-for-now" exception, added 2026-09-19 per epic-2 retro Finding C), not the same bootstrap-structural exception as `deploy()`/`teardown()`. HTTP exposure for `scale()` remains real, prioritizable future work (`deferred-work.md`).
- **Chart naming:** Kubernetes Service names are literal and un-prefixed — `frontend`, `catalog`, `checkout`, `orders`, `control-plane`, `postgres-catalog`, `postgres-orders`, `redis`, `nats` (Helm's default fullname prefixing disabled). `service_id`/`target` values are always these exact names.
- **NATS contract:** `checkout` publishes to subject `cloudbench.checkout.order-placed`. JetStream enabled; `orders` consumes via a durable JetStream consumer in queue-group mode (`orders-workers`) — never plain fan-out/core-NATS — so scaling `orders` shares the queue rather than duplicate-processing. `orders` acks only after its Postgres write succeeds (`ON CONFLICT DO NOTHING` on order ID).
- **Connection lifecycle:** every high-rate inter-service HTTP client (e.g. `frontend`→`catalog`/`checkout`) must bound each connection's lifetime (≤5s) and set `IdleConnTimeout` short (≤1s here), with an idle pool sized to concurrency, so ClusterIP load balancing picks up pods after a `scale()` change (AD-3, amended 2026-09-22: the old `MaxIdleConnsPerHost` ≤2 rule forced a dial per request and exhausted ephemeral ports under load); this is symmetric for scale-down (terminated-pod connections are replaced within lifetime + `IdleConnTimeout`).
- **Target environment:** chart defaults target a local `kind`/`k3d` cluster; images are tagged `cloudbench/<service>:dev` and loaded via `kind load docker-image`/`k3d image import` — no registry.
- **Control-plane/data-plane split:** only the control-plane calls the Kubernetes API/Helm; domain services carry business logic plus passive metrics instrumentation only, no lifecycle logic of their own.

## Cross-Story Dependencies

- Depends on Epic 1's skeleton (control-plane binary, `install()`/`deploy()`/`status()`/`teardown()` plumbing, and the base Helm chart) already existing — this epic extends rather than replaces it.
- Epic 4 (Metrics) needs this epic's full topology deployed and live to have real per-service data to report; Epic 4's `get_resource_usage` is how Story 2.2's `scale()` effect gets verified end to end.
- Unresolved planning gap (flagged, not yet decided): whether Epic 1's minimal chart and this epic's full chart are one chart toggled by values, or two charts — relevant to how Story 2.1 extends Story 1.2's chart without breaking the Epic 1 skeleton's install/deploy/teardown contract.
