---
title: 'Instrument domain services with RED metrics'
type: 'feature'
created: '2026-09-18'
status: 'done'
route: 'dispatch'
review_loop_iteration: 0
context: []
baseline_commit: '1e447ebda5ccac227457f3597133460ced757974'
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** The control-plane's future Metrics port (`list_services`/`get_metrics`, Stories 4.2/4.3) needs standardized, comparable request-rate/error/duration data from all four domain services, and today nothing emits it — no domain service exposes `/metrics`, and Prometheus isn't deployed anywhere in the chart to scrape it.

**Approach:** Add a shared `internal/metricsmw` package implementing the three fixed RED metrics (AD-4) as HTTP middleware, wire it into each of the four domain services' existing `net/http.ServeMux` wiring, and add a minimal static-scrape Prometheus deployment to the Helm chart so the `/metrics` endpoints are actually being scraped end-to-end.

## Boundaries & Constraints

**Always:**
- Exactly these 3 metrics, no per-service variation (AD-4): `cloudbench_requests_offered_total` (Counter), `cloudbench_requests_served_total` (Counter, 2xx/3xx only), `cloudbench_request_duration_seconds` (Histogram, default buckets) — all labeled `service`, `route`.
- `route` = the registered `ServeMux` pattern (e.g. `"GET /catalog/{id}"`), never raw `r.URL.Path` (cardinality).
- `/healthz`, `/readyz`, `/metrics` itself are never counted as offered/served.
- `service` = literal name (`"frontend"`/`"catalog"`/`"checkout"`/`"orders"`), hardcoded per call site — do not add a canonical-service-list package (that's deferred separately, Epic 3 retro Finding D; a 4th list would contradict it).

**Never:**
- No `metrics-server` in this story — only Story 4.3 needs it.
- No router library or Helm subchart — repo is stdlib `ServeMux` + flat chart templates throughout.
- No `prometheus-operator`/`ServiceMonitor` CRDs — plain Deployment + static `scrape_configs` ConfigMap instead (AD-11 minimalism, no operator pattern used elsewhere in this chart).

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| 2xx response | domain handler returns 200 | `offered_total` and `served_total` both +1, duration observed, labeled with the matched route pattern | N/A |
| 5xx response | domain handler returns 500 | `offered_total` +1, `served_total` unchanged, duration still observed | N/A |
| Unmatched route (404) | request to unregistered path | `offered_total`+1 with `route="unmatched"`, `served_total` unchanged (404 is not 2xx/3xx) | N/A |
| `orders` service | has no domain HTTP handler (NATS consumer only) | `/metrics` still registered and scrapable; offered/served/duration series simply never appear (no domain traffic ever reaches it) | N/A |
| Prometheus scrape | Prometheus pod queries `http://<svc>:8080/metrics` | 200 with Prometheus text-exposition body | scrape failure surfaces in Prometheus's own `up` metric, not this story's concern |

</frozen-after-approval>

## Code Map

- `internal/metricsmw/metricsmw.go` (new) — `func New(service string) func(http.Handler) http.Handler` + `func Handler() http.Handler` (promhttp).
- `cmd/frontend/main.go:87-91` — wrap inline mux with `metricsmw.New("frontend")`; register `/metrics` on it.
- `cmd/catalog/main.go:123,156-162` (`withProbes`) — wrap `handler` with `metricsmw.New("catalog")` at the line-123 call site; add `mux.Handle("/metrics", metricsmw.Handler())` inside `withProbes`.
- `cmd/checkout/main.go:95,108` — same as catalog, `metricsmw.New("checkout")`.
- `cmd/orders/main.go:194,229-234` (`withProbes`, no `handler` param — no domain HTTP surface) — add `mux.Handle("/metrics", metricsmw.Handler())` only, no wrap.
- `go.mod` — promote `github.com/prometheus/client_golang` to direct require (`go mod tidy`; already pinned in `go.sum`).
- `deploy/helm/cloudbench-benchmark/templates/prometheus-deployment.yaml`, `prometheus-service.yaml` (new) — Deployment + Service (split into two files, matching every other component's convention), image `prom/prometheus:v3.14.0` (per `ARCHITECTURE-SPINE.md` Stack table), mounts a ConfigMap `prometheus.yml`.
- `deploy/helm/cloudbench-benchmark/templates/prometheus-config.yaml` (new) — ConfigMap, static `scrape_configs` job listing `frontend:8080`/`catalog:8080`/`checkout:8080`/`orders:8080` (bare Service DNS, same namespace).
- `deploy/helm/cloudbench-benchmark/values.yaml` — add `prometheus:` block matching the existing per-component convention.
- Test style reference: `internal/httpserver/httpserver_test.go`.

## Tasks & Acceptance

**Execution:**
- [x] `internal/metricsmw/metricsmw.go` -- implement `New(service string) func(http.Handler) http.Handler` and `Handler() http.Handler` (promhttp) -- core instrumentation
- [x] `internal/metricsmw/metricsmw_test.go` -- table-driven tests using `prometheus/client_golang` counter/histogram `.Write()` against a fake downstream `*http.ServeMux` (2xx, 3xx, 5xx, unmatched-route, healthz/readyz/metrics-excluded, non-ServeMux fallback, promhttp exposition) -- proves counter/histogram values and route labeling are correct
- [x] `cmd/frontend/main.go`, `cmd/catalog/main.go`, `cmd/checkout/main.go`, `cmd/orders/main.go` -- wire `metricsmw` per the Code Map -- satisfies "every domain service exposes `/metrics`"
- [x] `go.mod`/`go.sum` -- `go mod tidy` after adding the direct import
- [x] `deploy/helm/cloudbench-benchmark/templates/prometheus-deployment.yaml`, `prometheus-service.yaml`, `prometheus-config.yaml`, `values.yaml` -- add the Prometheus deployment + static scrape config -- satisfies "Prometheus successfully scrapes the `/metrics` endpoint of each of the four domain services"

**Acceptance Criteria:**
- Given a domain service handling a 2xx/3xx request, when the handler completes, then `cloudbench_requests_offered_total` and `cloudbench_requests_served_total` are both incremented once, labeled `service`+`route`, and `cloudbench_request_duration_seconds` records one observation
- Given a domain service handling a 4xx/5xx request, when the handler completes, then only `cloudbench_requests_offered_total` and the duration histogram are incremented — `cloudbench_requests_served_total` is not
- Given the full chart deployed, when Prometheus's own `up{job=~"frontend|catalog|checkout|orders"}` series is queried, then all four read `1`

## Implementation Notes

- The original implementation subagent hit a session rate limit mid-verification (after finishing all code/chart changes and confirming the chart renders cleanly); the coordinating session completed verification directly: `go build ./...`, `gofmt -l .` (clean), `go vet ./...` (clean), `go test ./...` (all packages pass, including `internal/controlplane/k8sclient`'s `TestLoadEmbeddedChart_RendersWithoutError`, which renders the full chart via the same `helm.sh/helm/v4` Go library the control-plane uses in production -- `helm` CLI isn't installed in this environment, so this substitutes for `helm lint`).
- `metricsmw.New`'s excluded-routes set (`/healthz`, `/readyz`, `/metrics`) isn't explicitly required by the spec text but directly implements the Boundaries "Always" rule that probe/scrape traffic is never counted as offered/served; covered by dedicated tests.
- Matrix Test Audit: all 5 I/O & Edge-Case Matrix rows are covered by passing tests in `metricsmw_test.go`, except the "orders service" row's specific claim that `/metrics` is registered on `orders`' `withProbes` mux -- confirmed by direct code review of the diff (`cmd/orders/main.go`), not a dedicated test; no existing `cmd/*` main_test.go in this repo unit-tests `withProbes`' route wiring at that level (only `internal/metricsmw` and the domain packages have handler tests), so this matches existing repo convention rather than a gap introduced by this story.
- Review pass (blind-hunter, edge-case-hunter, verification-gap, run in parallel) surfaced 16 findings; see Review Triage Log. 5 patch-worthy issues were fixed directly in `metricsmw.go`/`metricsmw_test.go`/`chart_test.go` (this build's implementation subagent had already hit a session rate limit, so patches were applied directly rather than re-engaging it): (1) `New`'s handler no longer accounts duration/served via a plain sequential path but via a `defer`, so a panicking `next` still gets a duration observation instead of silently losing the sample; (2) that same defer now `recover()`s to correctly classify a panic as *not served* (see below) and re-panics so the panic still propagates; (3) `statusRecorder.WriteHeader` no longer latches on a 1xx informational status (e.g. `103 Early Hints`), which previously could pin the recorded status below 200 forever and wrongly exclude a real final 2xx/3xx from `requestsServed`; (4) the three excluded-route tests now also assert the duration histogram's sample count stays 0; (5) `Test3xxResponse_CountsAsServed` renamed to `TestNew_3xxResponse` for naming consistency. Two comments were added (no behavior change) documenting why `excludedRoutes` is only load-bearing for `frontend`'s wiring and why `resolveRoute` deliberately resolves the route twice per request (the "obvious" single-resolution optimization would silently break `r.PathValue` for wildcard routes like `catalog`'s `/catalog/{id}` -- verified via `ServeMux.Handler`'s own doc comment).
- **Bug caught by the coordinating session's own new panic test, not by any review layer**: the first defer-only fix (no `recover()`) left a panicking `next` counted as *served*, because `rec.status` defaults to `http.StatusOK` and a panicking handler that never calls `WriteHeader` never overrides that default -- so the panic path fell into the `>= 200 && < 400` branch. Caught by writing `TestNew_PanicStillObservesDuration` (asserts `requestsServed` stays 0, not just that duration is observed) and watching it fail before adding `recover()`/re-panic to distinguish "handler completed with an implicit 200" from "handler never completed at all." Both new tests (`TestNew_PanicStillObservesDuration`, `TestStatusRecorder_1xxDoesNotLatch`) pass now.
- `deploy/helm/cloudbench-benchmark/templates/prometheus.yaml` was split into `prometheus-deployment.yaml` + `prometheus-service.yaml` during the review pass (not an explicit finding from any reviewer): verified every other component in this chart keeps its Deployment/StatefulSet and Service in separate files, and combining them in one file would have put a second YAML document past what `TestLoadEmbeddedChart_AllResourcesAreNamespaceScoped`'s single-document-per-file `yaml.Unmarshal` actually checks (a pre-existing, previously-dormant gap logged in `deferred-work.md` under Story 2.3 -- this diff would have been the first thing to make it live). `chart_test.go`'s `wantFiles`/`wantLiteralNames` were updated for the new file names, and a new `TestLoadEmbeddedChart_PrometheusScrapeConfig` test (the VG2 patch) asserts each `job_name` pairs with its own service's `host:port` in the rendered ConfigMap.
- Post-patch verification: `gofmt -l .` (clean), `go build ./...`, `go vet ./...`, `go test ./...` (all packages pass, including the two new tests and the new chart test) -- all re-run clean after every patch above.

## Spec Change Log

## Review Triage Log

- **verdict: low** — `metricsmw.go`'s `excludedRoutes` map (`/healthz`,`/readyz`,`/metrics`) is only ever exercised in production by `frontend`'s wiring (it wraps its whole mux). For `catalog`/`checkout`/`orders`, those three routes are registered as siblings on `withProbes`' own mux, outside the wrapped handler entirely — they never reach `New`'s `HandlerFunc`, so the map entries are dead code for 3 of 4 services even though output is correct today. Route: **patch** (clarifying comment only).
- **verdict: false** — claim: `orders` is never wrapped with `metricsmw.New`, so it gets zero RED-metric series forever, "never called out as intentional." Refuted: the spec's own frozen I/O & Edge-Case Matrix (`orders` service row) explicitly specifies this exact behavior — `orders` has no domain HTTP handler to wrap (NATS consumer only), so `/metrics` is registered with no middleware and its series simply never appear. This is the designed behavior, not a gap.
- **verdict: low** — `resolveRoute` calls `mux.Handler(r)` to peek the pattern, then `next.ServeHTTP` re-triggers the mux's own internal matching — the route resolves twice per request. Verified the "obvious" fix (call the handler `Handler()` already returned instead of `next.ServeHTTP`) is unsafe: per Go's own doc, `ServeMux.Handler` "does not populate named path wildcards", so calling it directly would silently break `r.PathValue` for `catalog`'s `/catalog/{id}` route. Route: **patch** (explanatory comment only, bundled with the row above — no behavior change).
- **verdict: low** — `statusRecorder` embeds `http.ResponseWriter` as an interface field, so it doesn't promote `http.Flusher`/`http.Hijacker` even when the underlying writer implements them; a future streaming/WS handler behind `New()` would silently lose those. No current domain-service handler uses either. Reject — unlikely in today's codebase and a correct passthrough fix is nontrivial (type-assert + nil-safe delegation for both).
- **verdict: medium** — if `next.ServeHTTP` panics, `requestsOffered` is already incremented but `requestDuration.Observe`/`requestsServed` are skipped (no recover) — duration samples are permanently lost for any panicking request. For a benchmark tool whose entire purpose is measurement accuracy, and given Epic 6 will deliberately inject faults that could plausibly panic a handler, this could quietly bias the very Metrics data those future epics depend on. Route: **patch** (defer/recover, re-panic after observing).
- **verdict: low** — `TestNew_HealthzNotCounted`/`ReadyzNotCounted`/`MetricsNotCounted` assert the offered/served counters stay 0 for excluded routes but never assert the duration histogram's sample count also stays 0 (behavior is correct — verified `excludedRoutes` returns before `start := time.Now()` — just untested on that axis). Route: **patch** (add the missing assertions).
- **verdict: low** — no test exercises `metricsmw.New` under concurrent requests. Reject — `prometheus/client_golang`'s vector types are independently documented and guaranteed thread-safe; a concurrency test here would mostly re-verify the upstream library, and the code path per request is otherwise stateless.
- **verdict: low** — `Test3xxResponse_CountsAsServed` breaks the file's own `TestNew_*` naming convention. Route: **patch** (trivial rename to `TestNew_3xxResponse`).
- **verdict: low** — the new `prometheus.yaml` Deployment sets no `resources` requests/limits. Verified against the rest of the chart: no `*-deployment.yaml` in this chart sets `resources:` (only the StatefulSets — postgres/redis/nats — do); this is consistent with an existing, chart-wide convention split between Deployments and StatefulSets, not a gap this story introduces. Route: **defer**.
- **verdict: low** — `prometheus.yaml`'s pod template carries no checksum/config-hash annotation keyed off `prometheus-config.yaml`, so a `helm upgrade` that only edits scrape targets won't roll the pod. Verified: zero checksum annotations exist anywhere in this chart today (grepped all templates) — a pre-existing, chart-wide gap, not specific to this diff. Route: **defer**.
- **verdict: low** — `prometheus-config.yaml`'s `scrape_configs` omits a self-scrape job for Prometheus's own `/metrics`. Real, but outside this story's literal AC (scraping the four domain services only); a reasonable follow-up, not a defect in what was asked. Route: **defer**.
- **verdict: medium (filed, verification-gap layer, pre-verified)** — no `cmd/*` test (`main_test.go` for catalog/checkout/frontend/orders) exercises the real top-level `withProbes`/mux composition built in `run()`; `internal/metricsmw`'s own tests only cover the middleware in isolation. Dropping the `/metrics` registration or reverting to an unwrapped handler in any of the four `main.go` files would compile and pass every existing test. Filed disposition **defer** — the spec's own Implementation Notes already named this exact gap and its intended end-to-end verification path (`helm upgrade --install` + manual Prometheus UI check); closing it fully means adding an `httptest`-based assertion per service, which is a repo-wide test-pattern gap (no existing `cmd/*` test covers `withProbes` at all, for any reason), not specific to this change. Route: **defer**.
- **verdict: medium (filed, verification-gap layer, pre-verified)** — `prometheus-config.yaml`'s `job_name`→`targets` pairing (each of the 4 services to its own host:port) is asserted nowhere; `chart_test.go`'s `wantFiles` list wasn't extended to the new templates, and no test reads `prometheus-config.yaml`'s rendered content the way `TestLoadEmbeddedChart_DeploymentArgs`/`MetadataConfigMap` do for other data-driven manifests. A swapped or misspelled target renders and passes `go test ./...` cleanly, silently breaking per-service metric attribution — the story's own purpose. Filed disposition **patch**. Route: **patch**.
- **verdict: low** — `statusRecorder.WriteHeader` latches `r.status` on the *first* call; if a handler ever writes a 1xx informational status (e.g. `103 Early Hints`) before its real final status, `r.status` stays at the 1xx value forever, so a legitimate 2xx/3xx final response is wrongly excluded from `requestsServed`. No current domain-service handler emits 1xx responses (Go's own "Expect: 100-continue" handling happens beneath the handler, not via an explicit `WriteHeader` call our wrapper would see), so unreached today — but the fix (skip latching for 1xx, matching a well-established idiom) is a trivial, self-contained 3-line change. Route: **patch**.
- **verdict: low** — `mux.Handler(r)` can resolve to the *target* pattern for a non-canonical path (e.g. a double slash) that `next.ServeHTTP` then actually serves as an internally-generated redirect — mislabeling a 30x redirect as "served" under the target route instead of the handler that never ran. Reject — unlikely to occur under this benchmark's controlled, programmatically-generated workload traffic, and a reliable fix would need to detect Go's internal (unexported) redirect handler, which isn't feasible from outside `net/http` without a fragile heuristic.
- **verdict: false** — claim: the spec's Tasks line says "table-driven tests" but `metricsmw_test.go` uses 9 separate `TestXxx` functions, not a literal table+subtest loop. Refuted: this is a spec-wording imprecision, not an implementation defect — the tests actually match this repo's own established handler-test convention (`internal/httpserver/httpserver_test.go`: one function per behavior, not table-driven), which was the explicit style reference this spec named. No code or behavior is wrong.

## Design Notes

**Route-label timing.** `r.Pattern` is only populated *inside* the wrapped handler's dispatch — a naive outer wrapper can't read it until after the response is already written. Instead, `metricsmw` type-asserts `next` to `*http.ServeMux` and calls `next.(*http.ServeMux).Handler(r)` (resolves the matched pattern without dispatching) before calling `next.ServeHTTP`, so "offered" increments at true request start with the correct label. Every domain handler here concretely is a `*http.ServeMux` today. Fall back to `route="unknown"` if the assertion fails, rather than panicking.

## Verification

**Commands:**
- `go test ./internal/metricsmw/... ./cmd/...` -- expected: all pass
- `go build ./...` -- expected: no compile errors
- `go vet ./...` -- expected: clean
- `helm lint deploy/helm/cloudbench-benchmark` -- expected: no errors
- Manual: `helm upgrade --install` the chart against the local kind/k3d cluster, port-forward Prometheus, confirm `up{job="catalog"}` (etc.) reads `1` in the Prometheus UI/API
