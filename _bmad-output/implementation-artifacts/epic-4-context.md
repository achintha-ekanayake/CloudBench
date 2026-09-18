# Epic 4 Context: Observe Benchmark Metrics

<!-- Compiled from planning artifacts. Edit freely. Regenerate with compile-epic-context if planning docs change. -->

## Goal

An operator can retrieve per-service latency, error rate, offered rate, served throughput, and resource usage (CPU/memory/replica count) for each of the four domain services. This gives visibility into actual runtime behavior — the measured counterpart to Epic 3's static, declared Metadata — and is a hard prerequisite for later epics: Epic 5's own success criterion is that `set_rate`'s effect is observable through this epic's offered rate, and Epic 6 needs this epic to demonstrate a fault's effect (e.g. a latency or error-rate spike). Because it measures live behavior, this epic requires Epic 2's full four-service topology to already be deployed and receiving traffic — there's nothing to measure otherwise.

## Stories

- Story 4.1: Instrument domain services with RED metrics
- Story 4.2: Read per-service metrics via `list_services()` and `get_metrics()`
- Story 4.3: Read resource usage via `get_resource_usage()`

## Requirements & Constraints

- Offered rate and served throughput must be reported as two distinct counter-derived values — never forced equal — and may coincide only when error rate is exactly zero.
- `get_metrics` must return p50/p95/p99 latency (ms), error rate, offered rate, and served throughput, all computed over the same rolling 10-second window: computed over whatever samples exist if the window isn't full yet, and zero if none exist yet (cold start is served best-effort, not as an error).
- Metrics responses must never include a derived health/state label (HEALTHY/DEGRADED/FAILED) — only declared or measured values. That classification judgment is reserved for a future Evaluator, not this benchmark.
- Only the four domain service names (`frontend`, `catalog`, `checkout`, `orders`) are valid `service_id` values for `get_metrics` and `get_resource_usage`. Any other name — a datastore or the control-plane itself — returns the shared 404 error envelope.
- **Known limitation (retrospective Finding A, `epic-4-retro-2026-09-18.md`):** `orders` has no domain HTTP handler (it only consumes NATS), so it is never wrapped with `metricsmw`, and no RED series for it ever exists. `get_metrics("orders")` is fully reachable (it's still a valid `service_id`) but always returns all six fields `0` — the exact same wire shape `get_metrics` uses for "no traffic yet" on the other three services. This is permanent for `orders`, not transient, and nothing in the response distinguishes the two cases. `get_resource_usage("orders")` is unaffected (CPU/memory/replicas come from client-go/metrics-server, not RED metrics).
- CPU is reported in millicores and memory in MiB, sourced from metrics-server rather than Prometheus (Prometheus carries no CPU/memory/replica data without `kube-state-metrics`, which isn't part of this stack).
- Replica count is reported as two distinct fields — `replicas_desired` and `replicas_ready` — rather than one number, so a crash-looping or not-yet-scheduled pod set is visible instead of masked.
- Failures use the shared error contract: the matching HTTP status code plus a `{"error":{"code":"...","message":"..."}}` JSON body.

## Technical Decisions

- Every domain service imports the shared `metricsmw` HTTP middleware and exposes a `/metrics` Prometheus scrape endpoint using exactly three fixed metric names (no per-service variation): `cloudbench_requests_offered_total` (Counter, incremented at request start), `cloudbench_requests_served_total` (Counter, incremented only on a 2xx/3xx response — never on 4xx/5xx or a client timeout/cancellation), `cloudbench_request_duration_seconds` (**Histogram**, not Summary — required so the control-plane can compute p50/p95/p99 cluster-wide across a service's replicas via PromQL `histogram_quantile`). All three are labeled `service`, `route`. "Offered" is incremented at that service's own inbound edge — per-boundary, not the global Workload drive rate.
- Histogram buckets use the Prometheus client library's defaults (5ms–10s range) — sufficient resolution for the millisecond-scale SLOs declared in Metadata, no custom tuning needed.
- The control-plane's Metrics port reads RED values only from Prometheus (via PromQL), never by calling a domain service directly. `get_resource_usage` is served on a separate path, not through Prometheus.
- `get_resource_usage` is served by the control-plane's `k8sclient` adapter directly via client-go: CPU and memory come from the Kubernetes metrics-server API (`metrics.k8s.io`); replica count comes from the Deployment/ReplicaSet spec/status — none of it via Prometheus.
- Prometheus and metrics-server are both chart prerequisites, bundled into the same Helm release as the rest of the benchmark.
- Only the control-plane binary may call Prometheus's query API or the Kubernetes API. Domain services carry business logic plus passive `metricsmw` instrumentation only — no Metrics-port logic of their own.
- Relevant source layout: `internal/metricsmw` (shared RED middleware, imported by `internal/domain/*`), `internal/controlplane/metricsquery` (Prometheus query adapter), `internal/controlplane/k8sclient` (client-go + metrics-server adapter, shared with Lifecycle's `scale`/`status`).

## Cross-Story Dependencies

- Stories 4.2 and 4.3 both depend on Story 4.1's `metricsmw` instrumentation (and a working metrics-server) being in place and scraped before there's real data to serve.
- This epic as a whole requires Epic 2's full four-service topology to be deployed and receiving traffic — there is nothing to measure without live services under load.
- Epic 5 depends on this epic: `set_rate`'s effect must be observable through `get_metrics`' offered rate, so Epic 5 cannot be demonstrated done until this epic exists.
- Epic 6 depends on this epic to demonstrate a fault's effect (e.g. a latency spike or error-rate increase) via `get_metrics`.
- Epic 3's declared SLO fields use the same units as this epic's measured values (latency in ms, error rate as a 0–1 fraction, CPU in millicores, memory in MiB) so the two are directly comparable — but Metadata itself is static and doesn't depend on this epic to function.
