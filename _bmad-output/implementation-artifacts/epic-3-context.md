# Epic 3 Context: Declare and Discover Benchmark Metadata

<!-- Compiled from planning artifacts. Edit freely. Regenerate with compile-epic-context if planning docs change. -->

## Goal

An operator can retrieve the benchmark's declared service list, dependency topology, SLOs, and resource requirements — a static declaration that describes what the benchmark *claims* to be, independent of whether it's currently running. This gives an operator (and, eventually, the future Evaluator) a ground truth to compare measured behavior (Epic 4's Metrics) against. Because it's purely static, this epic can be built and verified without a live cluster running the full topology, though the Metadata ConfigMap ships via the same Helm chart as the runtime components.

## Stories

- Story 3.1: Author and ship the Metadata declaration
- Story 3.2: Retrieve Metadata via the control-plane
- Story 3.3: Reject malformed Metadata at startup

## Requirements & Constraints

- The declared topology must reference only services that exist in the declared service list — this must be checkable as a literal, single-pass validation.
- Declared SLO fields (latency, error rate) and resource fields (CPU, memory) must use the same units and format as Metrics' measured values, so the two are directly comparable: latency in ms, error rate as a 0–1 fraction, CPU in millicores, memory in MiB.
- The Metadata endpoint must never compute, derive, or expose a health/state classification (HEALTHY/DEGRADED/FAILED) — it only ever echoes the static declaration exactly as authored. That judgment is reserved for a future Evaluator, not this benchmark.
- Failures must use the shared error contract (matching HTTP status code plus a `{"error":{"code":"...","message":"..."}}` JSON body) for the failure modes this epic actually introduces (e.g. Story 3.3's Metadata-load/validate startup failures). Epic 3 retro Finding G: this bullet previously read as a blanket requirement covering every failure response any Epic 3 handler returns, including HTTP-method rejections (405) — but `api/metadata.go`'s 405 response is plain text via `http.Error`, matching `api/status.go`'s pre-existing 405 pattern from Story 1.3, not this envelope. That plain-text 405 shape pre-dates Epic 3 project-wide; it was never Epic 3's gap to close, and this bullet is corrected rather than retrofitting AD-13 envelopes onto already-shipped 405 handlers.

## Technical Decisions

- Metadata is authored as a static YAML file in-repo, shipped as a Kubernetes ConfigMap by the Helm chart, and read exactly once by the control-plane at startup — no live CRD or watch-loop.
- Schema: one flat `services` list holding every node — the four domain services (`frontend`, `catalog`, `checkout`, `orders`), each declaring `slo` (`latency_p99_ms`, `error_rate_max`) and `resources` (`cpu_millicores`, `memory_mib`); and the four datastores (`postgres-catalog`, `postgres-orders`, `redis`, `nats`), each marked `kind: datastore` with no `slo`/`resources`. One flat `dependencies` list holds every edge as `{from, to, kind}`, where `kind` is one of `sync`, `async`, `db`, `cache`.
- Startup validation (fail-fast, not a silent partial serve) checks: every domain service entry has both `slo` and `resources`; no two `services` entries share a name; every `dependencies.to`/`from` resolves to a declared service name; the `sync`/`async` subgraph of `dependencies` is acyclic. Any violation must prevent the control-plane from starting, with a clear error — never serve an invalid declaration.
- Kubernetes Service/resource names referenced anywhere are the literal, non-Helm-prefixed names (`frontend`, `catalog`, `checkout`, `orders`, `postgres-catalog`, `postgres-orders`, `redis`, `nats`) — no `chart.fullname` templating on these.
- Configuration for the control-plane comes only from environment variables plus this static Metadata YAML — no other config source.
- Deferred (explicitly out of scope): live/CRD-based Metadata updates without a redeploy — revisit only if a future use case needs Metadata to change without redeploying.

## Cross-Story Dependencies

- Story 3.2 (retrieval) and Story 3.3 (startup validation) both depend on Story 3.1's YAML schema and ConfigMap existing first.
- The ConfigMap is packaged via the same Helm chart used by Epic 1/2, so it shares chart structure with those epics, but this epic's functionality does not require Epics 1–2's runtime services to be deployed or receiving traffic.
- Story 3.1's shipped `metadata.yaml` carries a leading `#`-comment header (naming AD-12) that ships verbatim into the ConfigMap's value. Story 3.2/3.3's YAML parser must tolerate (or strip) leading comments when reading this ConfigMap's content at runtime — a strict/comment-intolerant parser would fail on this exact file.
- Epic 3 retro Finding B: Story 3.3's fail-fast validation was expected here to also cover what Story 3.1's chart-render test deliberately left unchecked -- whether a dependency edge's `kind` (sync/async/db/cache) is consistent with its endpoints' node types (e.g. a `db`/`cache` edge should terminate at a datastore, not a domain service), and whether an explicit `kind: ""` on a service entry counts as malformed input -- but Story 3.3 shipped without it (see `Metadata.Validate` in `k8sclient/metadata.go`, which validates edge referential integrity and kind-enum membership but not kind-vs-node-type consistency). This is a deliberate descope, not an oversight: node-type cross-validation is deferred work, tracked in `deferred-work.md`, not a gap to close silently in a later story's diff.
