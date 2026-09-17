---
title: 'Deploy the full four-service topology (Story 2.1)'
type: 'feature'
created: '2026-09-17'
status: 'done'
route: 'dispatch'
review_loop_iteration: 0
context: ['{project-root}/_bmad-output/implementation-artifacts/epic-2-context.md']
baseline_commit: 'd9dcd79d5197badb35a914c5fa572a466d29c3cf'
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** Epic 1's `deploy()` only ever brings up the control-plane + `frontend` skeleton. There's no catalog, checkout, orders, or their datastores — none of the Standard's Architecture Profile dependency types (cache, database, async messaging) are actually exercisable yet.

**Approach:** Extend the same Helm chart (per Story 1.2's already-decided "grow in place, no flags" chart-structure decision) with `catalog`/`checkout`/`orders` and their datastores (2× Postgres, Redis, NATS with JetStream), give each service enough real logic to make every dependency edge live (`frontend`→`catalog`/`checkout` sync HTTP, `catalog`↔Redis cache, `checkout`→NATS→`orders` async, `catalog`/`orders` own-Postgres), and retune the deploy timeouts for a much larger topology.

**Decision — service structure (2026-09-17):** each new service's business logic lives in `internal/domain/<service>/` (HTTP handlers, cache/DB/NATS logic — testable against fakes, no live cluster needed), with `cmd/<service>/main.go` as a thin wiring entrypoint (flags, real client construction, call into the domain package). This is a deliberate change from Story 1.2's `frontend` (kept trivial, logic inline in `main.go`) now that real, non-trivial logic exists to separate out.

**Decision — minimal business semantics (2026-09-17):** `catalog`/`checkout`/`orders` implement the thinnest logic that makes every required dependency edge real and observable — not a realistic e-commerce domain. `catalog` serves one GET endpoint (Redis-then-Postgres read-through); `checkout` serves one POST endpoint that publishes an order-placed event; `orders` consumes it and inserts one row. `frontend` gains one endpoint that calls `catalog` (GET) then `checkout` (POST) in sequence, using AD-3's connection-recycling client settings. Exact schemas/payloads are an implementation-time detail (Code Map), not fixed here.

**Decision — timeout retuning (2026-09-17):** with 6 more components (2 databases, a cache, a message queue, 3 services) needing to schedule/pull images/bind PVCs, Epic 1's timeouts are too tight. `helmWaitTimeout` (deploy.go): 3m → 6m. `LockLeaseDuration` (lock.go): 5m → 10m (must stay above `helmWaitTimeout` with margin). `cliDeployTimeout` (main.go): 6m → 12m (must stay above `LockLeaseDuration` with margin). All three cross-reference comments are updated to match, preserving the existing safety-margin chain.

**Decision — datastore templates (2026-09-17):** Postgres/Redis/NATS get minimal custom Deployment/StatefulSet + Service + PVC templates we write ourselves, using the exact image versions ARCHITECTURE-SPINE.md's Stack table already pins (`postgres:18.6`, `redis:8.10`, `nats:2.14.6` with `--jetstream` + a file-backed store on a PVC) — no external Helm chart dependency, matching this project's existing self-templated pattern from Epic 1 and avoiding a mismatch with the Stack table's own version pins.

</frozen-after-approval>

## Code Map

- `Benchmark/deploy/helm/cloudbench-benchmark/values.yaml` -- extend with `catalog`/`checkout`/`orders`/`postgresCatalog`/`postgresOrders`/`redis`/`nats` sections (images pinned to the Stack table's versions, ports, PVC sizes)
- `Benchmark/deploy/helm/cloudbench-benchmark/templates/{catalog,checkout,orders}-{deployment,service}.yaml` -- new; literal Service names (AD-20), health probes matching Epic 1's pattern
- `Benchmark/deploy/helm/cloudbench-benchmark/templates/postgres-{catalog,orders}-{statefulset,service}.yaml` -- new; one Postgres instance per owning service (AD-8), each with its own PVC
- `Benchmark/deploy/helm/cloudbench-benchmark/templates/{redis,nats}-{statefulset,service}.yaml` -- new; NATS configured with JetStream enabled and a file-backed store on a PVC (AD-19)
- `Benchmark/internal/domain/catalog/` -- new; HTTP handler, Redis-then-Postgres read-through logic
- `Benchmark/internal/domain/checkout/` -- new; HTTP handler, NATS JetStream publish (subject `cloudbench.checkout.order-placed`)
- `Benchmark/internal/domain/orders/` -- new; durable JetStream consumer (queue group `orders-workers`), idempotent Postgres insert (ack only after successful write)
- `Benchmark/cmd/{catalog,checkout,orders}/main.go` -- new; thin entrypoints wiring real Redis/Postgres/NATS clients into the domain packages, reusing `internal/httpserver` for the HTTP-serving ones
- `Benchmark/cmd/frontend/main.go` -- modify; add an endpoint calling `catalog` then `checkout`, with a connection-recycling `http.Client` per AD-3
- `Benchmark/internal/controlplane/k8sclient/lock.go`, `deploy.go`, `Benchmark/cmd/control-plane/main.go` -- modify; retune `LockLeaseDuration`/`helmWaitTimeout`/`cliDeployTimeout` per the Decision above
- `Benchmark/Dockerfile`'s existing `ARG SERVICE` pattern needs no change; `Benchmark/Makefile`'s `SERVICES` list gains `catalog checkout orders`
- `Benchmark/go.mod` -- add `github.com/redis/go-redis/v9`, `github.com/jackc/pgx/v5`, `github.com/nats-io/nats.go` (versions per the Stack table)

## Tasks & Acceptance

**Execution:**
- [x] Chart: author Deployment/StatefulSet/Service/PVC templates for `catalog`/`checkout`/`orders` and their datastores, extend `values.yaml`
- [x] `internal/domain/catalog` + `cmd/catalog`: GET endpoint, Redis-then-Postgres read-through, cache populated on miss
- [x] `internal/domain/checkout` + `cmd/checkout`: POST endpoint publishing to NATS JetStream
- [x] `internal/domain/orders` + `cmd/orders`: durable JetStream consumer, idempotent Postgres insert (dedupe on order ID), ack after successful write
- [x] `cmd/frontend`: add the `catalog`-then-`checkout` calling endpoint with AD-3's connection settings
- [x] Retune `LockLeaseDuration`/`helmWaitTimeout`/`cliDeployTimeout` per the Decision, keeping all cross-reference comments consistent
- [x] `Makefile`: add `catalog`/`checkout`/`orders` to `SERVICES`
- [x] Unit tests for each new domain package's logic (cache hit/miss, publish, consume-and-insert, idempotency) using fakes — no live cluster/database/broker needed

**Acceptance Criteria:**
- Given `install()` has completed and only the Epic 1 skeleton exists, when `deploy()` is called, then `catalog`/`checkout`/`orders`, both Postgres instances, Redis, and NATS all reach Ready
- Given the full topology is deployed, `frontend` can successfully call `catalog` and `checkout` over HTTP
- Given the full topology is deployed, `checkout` publishes to `cloudbench.checkout.order-placed`, and `orders` (via the `orders-workers` queue group) consumes and persists it to its own Postgres instance
- Given the full topology is deployed, `catalog` reads through Redis before falling back to its own Postgres instance

## Implementation Notes

- **Startup-ordering bug caught and fixed via live verification:** `catalog`/`checkout`/`orders` originally connected to their datastore (Redis/Postgres/NATS) once, on startup, and returned a fatal error on the first failed attempt. Against the real `kind` cluster available in this session, all three crash-looped 3-4 times before their StatefulSet-backed dependency (Postgres/NATS still pulling its image or initializing) became reachable — Kubernetes has no ordering guarantee between a Deployment's pods and a StatefulSet's pods started by the same Helm install. It happened to succeed within `helmWaitTimeout`'s budget by luck of `CrashLoopBackOff` restart timing, which is not a reliable guarantee. Originally fixed with a `retryUntilReady` helper duplicated in each of `cmd/catalog`/`cmd/checkout`/`cmd/orders`; **the review round extracted this into a new shared `internal/startup` package** (`startup.Retry`), also fixing a design flaw the review caught: each retry step now gets its own fresh budget instead of racing all steps against one shared context (so one slow dependency can no longer starve a later step's fair share of the startup window).
- **Review round (2026-09-17):** 14 findings from the three-layer review were fixed, including two significant ones — `/healthz` on `catalog`/`checkout`/`orders` always reported healthy regardless of real dependency reachability (now split into a real dependency-pinging `/readyz` for readiness, `/healthz` kept as a simple liveness check); and Postgres credentials were plaintext in `values.yaml` and container argv (now in Kubernetes `Secret`s, injected via `secretKeyRef`, with the DSN assembled from a `POSTGRES_PASSWORD` env var that never appears in argv). Also fixed: the JetStream `streamName` and `"widget-1"` product id were each independently duplicated across files (now single shared constants), `frontend`'s downstream URL building had no escaping on the untrusted `productID` (now `url.PathEscape`d), no request/response body size limits existed (added), `catalog`'s schema/seed didn't tolerate a concurrent-creation race that Story 2.2's scale() will make reachable (now tolerated), `orders`' shutdown could race an in-flight write (now waits on in-flight callbacks via a `WaitGroup`), and adapter error-mapping logic gained unit test coverage. Two findings were deferred rather than fixed (logged in `deferred-work.md`): `frontend`'s downstream ports aren't wired through the chart's container args (works today only because the hardcoded defaults coincide with the chart's configured ports), and the project-wide lack of automated integration/e2e testing. **Re-verified live after all fixes**: rebuilt and reloaded all 5 images, redeployed, confirmed all 9 pods `1/1 Running` with 0 restarts, placed two orders end-to-end through `frontend`→`catalog`→`checkout`→NATS→`orders`→Postgres (both rows landed correctly), and confirmed via `kubectl get pod -o yaml` that no plaintext password appears anywhere in the pod spec/argv.
- **Live end-to-end verification performed** against a real `kind` cluster available in this session (not just the fake-backed unit tests / chart-rendering tests): built and loaded all 5 service images, ran `install()` → `deploy()`, confirmed all 9 pods (`control-plane`, `frontend`, `catalog`, `checkout`, `orders`, `postgres-catalog`, `postgres-orders`, `redis`, `nats`) reached `1/1 Running`, then exercised every dependency edge from Design Notes/Acceptance Criteria directly: `catalog`'s first `GET /catalog/widget-1` returned `X-Cache: miss` and populated Redis (confirmed via `redis-cli GET`), a second call returned `X-Cache: hit`; `frontend`'s `POST /orders` called `catalog` then `checkout` in sequence and returned both responses; the resulting order-placed event was consumed by `orders` and landed as a row in `postgres-orders` with a matching order id. Ran `teardown()` afterward, confirmed the `cloudbench` namespace fully terminated, returning the cluster to its clean pre-`install()` state.
- **Chart-rendering unit tests extended** (`internal/controlplane/k8sclient/chart_test.go`, not listed in the Code Map but a natural extension of Story 1.2/1.4's existing pattern there) to cover the new templates: all 18 expected files render, literal Service names hold (AD-20), each new Deployment's container args match its flags (including the `redis`/`postgres-catalog`/`postgres-orders`/`nats` literal DNS names baked into their defaults), each datastore StatefulSet pins the Stack table's exact image version and provisions its own PVC via `volumeClaimTemplates`, and NATS's args enable JetStream with a file-backed store (AD-19). One implementation snag: `findRenderedFile` matches by filename suffix, so `"catalog-service.yaml"`/`"orders-service.yaml"` initially matched their own `postgres-catalog-service.yaml`/`postgres-orders-service.yaml` counterparts too — fixed by anchoring the four ambiguous suffixes with a leading `/`.
- **`cliTeardownTimeout` invariant — fixed in the review round.** The spec's frozen Decision text named exactly three constants to retune, leaving `cliTeardownTimeout` at 6m even though its own doc comment requires it to stay above `LockLeaseDuration` (now 10m) with margin. The review judged this a zero-risk, unambiguous one-line fix (not a design trade-off) and bumped it to 12m rather than carrying a known-broken invariant forward to Story 2.3.
- Exact request/response payload shapes for `catalog`/`checkout`/`orders`, per the Design Notes' explicit latitude: `catalog` seeds and serves one hardcoded product (`widget-1`); `checkout` generates a random hex order id per request and accepts an optional `{"product_id": "..."}` body; `orders`' event payload mirrors `checkout`'s JSON shape by field name only (no shared Go type between the two domain packages, so each stays independently testable); `frontend`'s new endpoint is `POST /orders`, defaulting to `widget-1` when no `product_id` query param is given.

## Spec Change Log

## Review Triage Log

- **[blind-hunter]** + **[edge-case-hunter]** + **[verification-gap]** (pre-verified, filed disposition: defer) `cliTeardownTimeout` (6m) no longer sits above the newly-raised `LockLeaseDuration` (10m), violating the documented invariant — already self-flagged in-code and in this spec as deferred to Story 2.3. — verdict: **medium**. I'm overriding the filed "defer" disposition: the fix is a genuinely trivial, zero-risk one-line bump (no design trade-off, unlike Story 1.4's gate-semantics change) — no reason to carry a known-broken invariant forward when fixing it costs nothing.
- **[blind-hunter]** `retryUntilReady` is copy-pasted verbatim into `cmd/catalog`, `cmd/checkout`, `cmd/orders` with no shared package. — verdict: **medium**.
- **[edge-case-hunter]** The three services' shared-context retry budget lets one slow dependency starve later steps of their fair share of the 60s startup window. — verdict: **medium**. Grouped with the row above — the same extraction should fix both.
- **[blind-hunter]** + **[verification-gap]** (pre-verified, disposition: patch) JetStream `streamName` is an independent string literal in both `cmd/checkout` and `cmd/orders`, with nothing but a comment keeping them in sync — a future one-sided edit silently and permanently drops every order with no error anywhere. — verdict: **high**. Confirmed; `internal/domain/checkout` already exports `SubjectOrderPlaced` for exactly this reason.
- **[blind-hunter]** Postgres credentials are plaintext in `values.yaml`, interpolated directly into a container arg (visible via `kubectl get pod -o yaml`, `ps`, shell history) rather than injected via a Kubernetes `Secret`. — verdict: **medium**.
- **[blind-hunter]** + **[edge-case-hunter]** `frontend`'s downstream URL building uses raw string concatenation with no `url.PathEscape` on the untrusted `productID` query parameter. — verdict: **medium**. Confirmed.
- **[blind-hunter]** `/healthz` on `catalog`/`checkout`/`orders` is the unchanged Epic-1 static handler — always reports healthy regardless of whether Redis/Postgres/NATS is actually reachable, so a pod with a dead dependency stays in the Service's endpoints and keeps 500ing. — verdict: **high**. This is the one finding I'd weight most heavily — it defeats the actual purpose of the probes now that real dependencies exist.
- **[blind-hunter]** `checkout`'s JSON decode errors are silently discarded (`_ = json.NewDecoder(...).Decode(...)`), no log line. — verdict: **low**.
- **[blind-hunter]** + **[edge-case-hunter]** (both independently) No request/response body size limits on `frontend`'s new endpoint or `checkout`'s handler (`io.ReadAll`/`json.Decode` with no `http.MaxBytesReader`/`io.LimitReader`). — verdict: **low**. Real but low actual risk on a local-only benchmark tool; cheap standard-practice fix.
- **[blind-hunter]** `catalog`'s `ensureSchema`/`seed` run unconditionally on every pod startup with no guard — harmless at `replicas: 1` (today), but Story 2.2 (scale, the very next story) will make concurrent `CREATE TABLE IF NOT EXISTS` races reachable. — verdict: **low**. Not reachable yet; cheap to guard now rather than let it become a landmine.
- **[blind-hunter]** No unit tests for the `cmd/{catalog,checkout,orders}` adapter types' error-mapping logic (`pgx.ErrNoRows`→`ErrProductNotFound`, `redis.Nil`→`ErrCacheMiss`, etc.) — only the `internal/domain/*` packages got fake-backed tests. — verdict: **medium**. Same category of gap that caught Story 1.4's real showstopper bug (untested real-SDK-touching code).
- **[blind-hunter]** `"widget-1"` (default/seeded product id) is duplicated as an independent literal in `cmd/frontend` and `cmd/catalog` (and their tests). — verdict: **low**.
- **[blind-hunter]** No automated integration/e2e test exists — only unit tests, chart-render assertions, and manual verification. — verdict: **low** (rejected as a patch, filed to `deferred-work.md` instead). This is a pre-existing pattern across every story since Story 1.1, not a regression introduced here — worth real investment (kind/k3d in CI) but not a per-story fix.
- **[verification-gap]** (pre-verified, disposition: defer) `frontend`'s new `--catalog-addr`/`--checkout-addr` flags aren't wired into the chart's container args, unlike every sibling service this story adds — works today only because the hardcoded defaults happen to match `.Values.catalog.port`/`.Values.checkout.port`. — verdict: **medium** (filed disposition accepted: defer). A future isolated port change in `values.yaml` would silently break `frontend` with the whole test suite green — real, but not triggered today and not this story's stated acceptance criteria. Filed to `deferred-work.md`.
- **[edge-case-hunter]** `orders`' `consumer.Consume` callback runs detached from the shutdown context — an in-flight Postgres write during SIGTERM can race a closing pool/connection. — verdict: **medium**. Self-healing (JetStream redelivers, the write is idempotent) but worth a clean fix.
- **[edge-case-hunter]** `orders.HandleMessage` only validates `OrderID` is non-empty, not `ProductID`/`PlacedAt` — a malformed event with those blank would be silently persisted. — verdict: **low**.
- **[edge-case-hunter]** `chart_test.go`'s NATS StatefulSet assertion indexes `Containers[0]` with no length check first, unlike the equivalent loop elsewhere — would panic with an unreadable message rather than a clean assertion failure if ever triggered. — verdict: **low**.

## Design Notes

Exact request/response payloads and table schemas for `catalog`/`checkout`/`orders` are intentionally left to implementation — they only need to be internally consistent and exercise the required dependency edges (cache-then-db, publish/consume, own-database), not model a realistic domain.

## Verification

**Commands:**
- `go build ./...` -- expected: the module compiles cleanly
- `go vet ./...` -- expected: clean
- `go test ./...` -- expected: passes, including the new domain packages' fake-backed tests

**Manual checks (if no CLI):**
- Requires a live `kind`/`k3d` cluster with images built and loaded for all 5 Go services (`make build-images load-images-kind` after extending `SERVICES`) — Achintha should run `install()` then `deploy()`, confirm all pods reach Ready (`kubectl -n cloudbench get pods`), then exercise the topology: call `frontend`'s new endpoint and confirm a row appears in the `orders` Postgres instance, and confirm `catalog`'s response is served from Redis on a second call.
