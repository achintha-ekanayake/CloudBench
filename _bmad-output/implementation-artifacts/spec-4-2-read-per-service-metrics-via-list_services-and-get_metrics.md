---
title: 'Read per-service metrics via list_services() and get_metrics()'
type: 'feature'
created: '2026-09-18'
status: 'done'
route: 'dispatch'
review_loop_iteration: 0
context: []
baseline_commit: '0b002076e01a710386663002417ffaf1a34feb40'
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** Story 4.1 made every domain service emit RED metrics to Prometheus, but nothing in the control-plane exposes them to an operator — there's no `list_services()`/`get_metrics()` yet.

**Approach:** Add `internal/controlplane/metricsquery` (a Prometheus HTTP-API query adapter) and a new `api.NewMetricsHandler`, registered at `/api/metrics/services` (list) and `/api/metrics/{service}` (get), following this repo's existing handler/registration conventions exactly. `list_services()` reads the already-loaded Metadata (no Prometheus round-trip); `get_metrics()` issues one PromQL instant query per metric against Prometheus.

## Boundaries & Constraints

**Always:**
- `list_services()` = `Metadata.Services` entries with `Kind == ""` (domain) — never queries Prometheus.
- `get_metrics(id)` 404s any non-domain `id` (unknown, `Kind == "datastore"`, or control-plane, which has no `Services[]` entry at all) — one "not found" check, no special-casing.
- All 6 values come from one 10s PromQL range (`[10s]`), aggregated across `route`/replicas — per-service, not per-route.
- Units match Metadata's declared SLO fields: latency ms, error rate 0–1 fraction, rates req/sec.
- No derived health/state label (AD-16).
- `NaN` (histogram_quantile/ratio on an empty window) maps to `0` before JSON encoding.

**Never:**
- Never force `served_throughput == offered_rate` — independent queries, coincide only at 0 error rate.
- Never add a canonical service-list package — reuse `Metadata.Services` (Epic 3 retro Finding D stays deferred).
- Never call a domain service directly for metrics — Prometheus only (AD-1/AD-4).

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| List services | `GET /api/metrics/services` | 200, `{"services":["frontend","catalog","checkout","orders"]}` (declared order) | N/A |
| Get metrics, service has traffic | `GET /api/metrics/catalog`, Prometheus has samples in the last 10s | 200, all 6 fields populated from real query results | N/A |
| Get metrics, no traffic yet | same, but zero samples in the 10s window | 200, all 6 fields `0` (not `NaN`, not an error) | N/A |
| Unknown service_id | `GET /api/metrics/bogus` | AD-13 404, `code: "unknown_metrics_target"` | N/A |
| Datastore target | `GET /api/metrics/postgres-catalog` | AD-13 404 (same as unknown) | N/A |
| Control-plane target | `GET /api/metrics/control-plane` | AD-13 404 (same path — control-plane is never a `Services[]` entry) | N/A |
| Prometheus unreachable | Prometheus query fails/times out | 502/503 with an AD-13 envelope (new `code`) | Distinct from the 404 "not a domain service" case |

</frozen-after-approval>

## Code Map

- `internal/controlplane/metricsquery/metricsquery.go` (new) — `NewClient(addr string) (*Client, error)` wraps `github.com/prometheus/client_golang/api` + `.../api/prometheus/v1`; `func (c *Client) Metrics(ctx, service string) (Metrics, error)` runs the 4 queries below, returns a plain struct (no Prometheus types leak into `api`).
- PromQL (service filter; `by (le)`/bare `sum` drop `route` and any replica-pod labels):
  - p50/p95/p99: `histogram_quantile(0.50, sum by (le) (rate(cloudbench_request_duration_seconds_bucket{service="<id>"}[10s]))) * 1000` (×1000 = s→ms; repeat at 0.95/0.99).
  - offered rate: `sum(rate(cloudbench_requests_offered_total{service="<id>"}[10s]))`.
  - served throughput: `sum(rate(cloudbench_requests_served_total{service="<id>"}[10s]))`.
  - error rate: `clamp_min(1 - (sum(rate(cloudbench_requests_served_total{service="<id>"}[10s])) / sum(rate(cloudbench_requests_offered_total{service="<id>"}[10s]))), 0)` (floored at 0: offered counts at request start and served at completion, so draining in-flight requests can push served above offered and the bare ratio negative).
  - `v1API.Query(ctx, promql, time.Now())` per query (instant query, range-vector arg); result is a `model.Vector` — take `[0].Value` if `len == 1`, else/NaN → `0`.
- `internal/controlplane/api/metrics.go` (new) — two single-purpose handlers, `NewListServicesHandler(getMetadata)`/`NewGetMetricsHandler(getMetadata, metricsClient)`, following `api/metadata.go`/`status.go`'s `NewXHandler`/`newXHandler(..., injectableFn)` seam (no existing precedent for one capability/two endpoints — matches their one-handler-one-endpoint shape).
- `internal/controlplane/k8sclient/errors.go` — add `NewUnknownMetricsTargetError(serviceID string)` (404, `unknown_metrics_target`) and `NewMetricsQueryError(detail string)` (502, `metrics_query_failed`) — new constructors; don't touch `NewUnknownServiceError` (message text pinned by Story 2.2's tests).
- `api/status.go`'s `writeLifecycleError` (private to package `api`) — call directly from the new handlers, unchanged.
- `cmd/control-plane/main.go`'s `runServeWith` (~line 501-521) — construct `metricsquery.NewClient(*prometheusAddr)` alongside `getMetadata`; register `/api/metrics/services` and `/api/metrics/{service}`. Add `--prometheus-addr` flag (default `"http://prometheus:9090"`), same pattern as `frontend`'s `--catalog-addr`.
- `deploy/helm/cloudbench-benchmark/templates/prometheus-config.yaml` — `global.scrape_interval`: `15s` → `5s`. Required: `rate()`/`histogram_quantile` need ≥2 samples per queried range; at 15s a 10s window almost never has 2, so this AC couldn't pass as Story 4.1 shipped it.
- Test style reference: `api/status_test.go`/`metadata_test.go` (injected-closure fakes, one func per behavior, `httptest`+`json.Decoder`).

## Tasks & Acceptance

**Execution:**
- [x] `internal/controlplane/metricsquery/metricsquery.go` -- Prometheus query client + the 4 PromQL queries + NaN→0 mapping -- core data path
- [x] `internal/controlplane/metricsquery/metricsquery_test.go` -- test NaN→0 mapping and single-sample extraction against a fake `v1.API` (interface, not the real HTTP client)
- [x] `internal/controlplane/k8sclient/errors.go` -- `NewUnknownMetricsTargetError`, `NewMetricsQueryError`
- [x] `internal/controlplane/api/metrics.go` + `metrics_test.go` -- `NewListServicesHandler`, `NewGetMetricsHandler`, covering every I/O Matrix row
- [x] `cmd/control-plane/main.go` -- `--prometheus-addr` flag, `metricsquery.NewClient`, both routes registered
- [x] `deploy/helm/cloudbench-benchmark/templates/prometheus-config.yaml` -- `scrape_interval: 5s`
- [x] `internal/controlplane/k8sclient/chart_test.go` -- update `TestLoadEmbeddedChart_PrometheusScrapeConfig` (or add an assertion) pinning `scrape_interval: 5s`, so a regression back to 15s is caught

**Acceptance Criteria:**
- Given the full topology deployed and receiving traffic, when `list_services()` is called, then all 4 domain service names are returned and no datastore/control-plane name appears
- Given a domain service with real traffic in the last 10s, when `get_metrics(service)` is called, then all 6 fields are non-error numeric values, `offered_rate` and `served_throughput` are independently computed (not forced equal)
- Given a domain service with no traffic yet, when `get_metrics(service)` is called, then all 6 fields are `0`, not an error and not `NaN`/`null`
- Given an unknown, datastore, or control-plane `service_id`, when `get_metrics(service_id)` is called, then the AD-13 404 envelope is returned with `code: "unknown_metrics_target"`

## Implementation Notes

- `Metrics` JSON field names (`p50_ms`/`p95_ms`/`p99_ms`/`error_rate`/`offered_rate`/`served_throughput`) aren't dictated verbatim anywhere in the spec or `docs/01-standard.md` §3.2 (which only names the four concepts in prose); chosen to mirror Metadata's own snake_case-with-unit convention (`latency_p99_ms`, `error_rate_max`).
- Review pass (blind-hunter, edge-case-hunter, verification-gap, run in parallel) surfaced 13 findings; see Review Triage Log. 8 patch-worthy issues were fixed by re-engaging the implementation subagent (it had completed cleanly this time, unlike Story 4.1's, so no rate-limit workaround was needed): (1) `control-plane-deployment.yaml` now actually passes `--prometheus-addr` (previously the flag existed but was never wired into the chart, so the real binary always used its hardcoded default — verified against `catalog-deployment.yaml`'s correct templating precedent); (2) `Client.Metrics` now bounds all 6 sequential queries with one shared 5s timeout; (3) `scalarQuery`'s NaN guard now also catches `Inf` (`errorRateQuery`'s `served/offered` can produce `+Inf`/`-Inf` on a zero-offered/nonzero-served window, which previously reached `encoding/json` after `w.WriteHeader(200)` was already sent, truncating the response — a real, traced correctness bug, not theoretical); (4) a new `TestWindow_Is10Seconds` pins `metricsquery`'s own window constant (only the chart's `scrape_interval` side was pinned before); (5) a tautological assertion in `api/metrics_test.go` was deleted (it restated its own fixture rather than testing anything — the real "never force equal" invariant was already properly covered in `metricsquery_test.go`); (6)+(7) two new `cmd/control-plane/main_test.go` tests exercise the real mux end-to-end — one proving the literal `/api/metrics/services` route really does win over the wildcard `/api/metrics/{service}` (previously asserted only in a comment, never tested), one proving a malformed `--prometheus-addr` fails fast and closes the listener before `Serve` starts; (8) a comment documents the accepted, deliberate limitation that a domain service literally named `"services"` would be unreachable through this endpoint. Fixing (1) required also updating `TestLoadEmbeddedChart_DeploymentArgs`'s pinned expected args for `control-plane-deployment.yaml` (a knock-on change, not itself a review finding).
- Post-patch verification (independently re-run, not just trusted from the subagent's report): `gofmt -l .` (clean), `go build ./...`, `go vet ./...`, `go test ./... -count=1` (all packages pass, uncached) — plus direct code review of every patched file against the diff and manual execution of the two new `cmd/control-plane` tests.
- `runServeWith` (`cmd/control-plane/main.go`) gained a third parameter, `prometheusAddr string`, to thread `--prometheus-addr` through to `metricsquery.NewClient`. `metricsquery.NewClient` makes no network call (only parses the address and configures an HTTP round tripper), so it's built synchronously up front, unlike `loadMetadata`'s async/fail-fast startup gate -- a malformed address closes the listener and returns before `Serve` starts, mirroring the existing metadata-failure shutdown path structurally but without needing the same concurrency machinery. This changed 3 existing call sites in `cmd/control-plane/main_test.go` (all fakes, passing a placeholder address) to keep them compiling; no assertions in those tests changed.
- `NewGetMetricsHandler`'s 404 check (`isDomainService`) and `NewListServicesHandler`'s filter (`domainServiceNames`) both key off `ServiceEntry.Kind == ""` directly against the already-loaded `Metadata` -- no new service-list type or registry (Epic 3 retro Finding D stays deferred, per the spec's Never section).
- Added a fake-backed `TestNewClient_BuildsWithoutNetworkCall` (not explicitly requested by Tasks) documenting that `NewClient` succeeding says nothing about Prometheus being reachable -- guards against a future change accidentally adding eager connectivity checking there, which would break `runServeWith`'s synchronous, no-network-call construction assumption above.

## Spec Change Log

## Review Triage Log

- **verdict: medium** — `control-plane-deployment.yaml`'s `args` never passes `--prometheus-addr` at all, so the real deployed binary always falls back to its Go-code default (`http://prometheus:9090`). Verified this deviates from the chart's own established convention: `catalog-deployment.yaml` *does* template its downstream addresses (`"redis:{{ .Values.redis.port }}"`, `"{{ .Values.postgresCatalog.port }}"`). It happens to work today because the default coincidentally matches `values.yaml`'s current `prometheus.port`, but nothing connects them — changing `.Values.prometheus.port` would silently break `get_metrics` with no template-time signal. The spec's own Code Map cited "`frontend`'s `--catalog-addr`" as the precedent, but that's actually a *different*, already-known-broken exemplar (`deferred-work.md`'s Story 2.1 entry: `frontend`'s flags aren't wired into chart args either) — the spec pointed at the wrong precedent. Route: **patch** (add the missing arg, following `catalog`'s correct templating pattern).
- **verdict: medium** — `Client.Metrics` issues 6 sequential Prometheus HTTP calls with no timeout of its own; `api/status.go`'s analogous handler defines `statusTimeout = 5*time.Second` for its own external call, a pattern this story's comments claim to mirror but don't actually apply here. A slow-but-reachable Prometheus can hang a `get_metrics` request indefinitely. Route: **patch** (wrap the query context with a timeout, matching `status.go`'s existing constant-based pattern).
- **verdict: medium (filed, verification-gap layer, pre-verified)** — no test exercises the real `net/http.ServeMux` built in `runServeWith` for the literal-vs-wildcard precedence the code's own comment asserts (`/api/metrics/services` must always beat `/api/metrics/{service}`); all handler tests call `ServeHTTP` directly, bypassing the mux, and the one mux-level test (`TestRunServeWith_ServesLoadedMetadata`) only requests `/api/metadata`. I independently verified the precedence claim is correct today (wrote and ran a standalone Go program reproducing the exact registration), but nothing in the repo would catch a future regression (e.g. a typo'd literal path). Route: **patch**.
- **verdict: medium (filed, verification-gap layer, pre-verified)** — `runServeWith`'s new fail-fast branch on a malformed `--prometheus-addr` (closes `ln`, returns before `Serve` starts) is documented in its own doc comment but exercised by no test — all three `TestRunServeWith_*` tests pass a valid address. A regression here (e.g. a dropped `ln.Close()`, or serving anyway after logging) would ship undetected. Route: **patch**.
- **verdict: low** — `Client.Metrics`' 6 queries run strictly sequentially (6x a single Prometheus round-trip per `get_metrics` call). Reject — negligible at this benchmark's actual scale (an operator occasionally polling 4 low-traffic demo services, not a high-QPS dashboard), and a correct concurrent version (errgroup, or manually fanning out/joining 6 goroutines) is more than a direct correction.
- **verdict: low** — `TestNewGetMetricsHandler_ReturnsRealValues`'s extra assertion (`if got.OfferedRate == got.ServedThroughput && got.ErrorRate != 0`) can never fail: `want` hardcodes `OfferedRate: 100, ServedThroughput: 98` as distinct values, and the line above already asserts `got == want`, so the "independent computation" check just restates the fixture. Verified the actual invariant *is* properly tested, just at the correct layer instead: `metricsquery_test.go`'s `TestClient_Metrics_ExtractsSingleSampleValues` dispatches distinct fake values per query (by matching on PromQL substrings) and confirms they land in distinct, unmixed fields — real coverage of "never force equal," just not where this misleading assertion implies. Route: **patch** (delete the tautological check from `api/metrics_test.go`).
- **verdict: low** — `NewUnknownMetricsTargetError`/`NewMetricsQueryError` were added to `internal/controlplane/k8sclient/errors.go`, a package about Kubernetes-client concerns — `NewMetricsQueryError` in particular (a Prometheus query failure) has nothing to do with Kubernetes at all, the first non-k8s-domain error type added there. Caused by this story's own spec (the Code Map explicitly directed reuse of the existing `LifecycleError`/`writeLifecycleError` machinery in place, to avoid touching Story 2.2's pinned error-message tests) — a real, if narrow, packaging concern, not a functional defect, and fixing it properly (extracting the shared AD-13 envelope into its own neutral package) would mean touching every existing caller across `scale.go`/`deploy.go`/`teardown.go`/`status.go`/`metadata.go`, well beyond this story's footprint. Route: **defer**.
- **verdict: false** — claim: unmatched sub-paths under `/api/metrics/` (e.g. `/api/metrics/foo/bar`, or `/api/metrics/` itself) fall through to `net/http`'s generic plain-text 404 instead of an AD-13 JSON envelope. Refuted: this is standard, universal `ServeMux` behavior for *any* URL that matches no registered pattern at all (e.g. `GET /banana` 404s the same way today) — identical to how `/api/metadata/anything` already behaved before this story, for the same underlying reason. AD-13's envelope governs error responses *from within* a matched capability's handler (an invalid resource id passed to a real endpoint), not "this URL doesn't exist," which no route in this control-plane has ever JSON-enveloped.
- **verdict: low** — `metricsquery`'s own `window = "10s"` constant has no test pinning its value, while the chart's `scrape_interval: 5s` *is* pinned (`chart_test.go`) specifically because of this coupling — an asymmetric safety net: a future edit shrinking `window` without touching `scrape_interval` wouldn't be caught by anything, even though the reverse (raising `scrape_interval`) already would be. Route: **patch** (add one constant-pinning test documenting the >2x relationship).
- **verdict: false** — claim (raised as an observation, not a defect): the reviewed diff excludes `sprint-status.yaml` and the spec file itself. Refuted as not-applicable: this is a deliberate scoping choice for what these review lenses see, consistent with how Story 4.1's review was staged — process/tracking artifacts aren't code under review.
- **verdict: low** — if a future domain service were ever literally named `"services"`, its metrics would become permanently unreachable (`/api/metrics/services` always resolves to `list_services()` first, per `ServeMux`'s literal-beats-wildcard precedence, confirmed above). Reject — `Metadata`'s service list is a small, fixed, human-curated declaration (today: `frontend`/`catalog`/`checkout`/`orders`), not arbitrary/external input, making this collision extremely unlikely in this project's actual scope; a real fix (reserving the name at `Metadata.Validate()`, or redesigning the route scheme) is more than a direct correction. A one-line clarifying comment is cheap and bundled into the patch pass below.
- **verdict: medium** — `errorRateQuery`'s `1 - (served/offered)` can produce `+Inf`/`-Inf` (not `NaN`) under IEEE-754 division-by-zero semantics when `offered` reads exactly 0 with a nonzero `served` in the same window (plausible at sparse-traffic window/rate-extrapolation boundaries) — `scalarQuery`'s `math.IsNaN(f)` guard doesn't catch `Inf`. Traced the consequence: the handler already calls `w.WriteHeader(http.StatusOK)` *before* `json.NewEncoder(w).Encode(metrics)`, and `encoding/json` errors on `±Inf`, so this produces a committed 200 status with a truncated/empty body — a real, verified correctness bug, not theoretical. Route: **patch** (`math.IsNaN(f) || math.IsInf(f, 0)`).
- **verdict: false** — claim: the spec's Approach prose says "a new `api.NewMetricsHandler`" but the code defines two handlers, `NewListServicesHandler`/`NewGetMetricsHandler`. Refuted: the spec's own Code Map (the authoritative, technical section) already specified exactly these two handlers; the Approach paragraph's phrasing was loose summarizing prose, not a technical claim the implementation deviated from. Spec-wording imprecision only, no code impact.

## Design Notes

**Why `scrape_interval: 5s`, not smaller/larger.** Prometheus's `rate()`/`histogram_quantile` need at least 2 samples inside the queried range to compute anything (fewer yields no data, mapped to `0` here). A 10s window needs an interval comfortably under half of that; 5s guarantees ~2 samples in the worst case and ~3 typically, without scraping so aggressively it meaningfully loads 4 low-traffic demo services. This corrects a gap in Story 4.1's own chart config, discovered only once this story's 10s-window requirement was worked through against it — Story 4.1 had no reason to know this constraint at the time.

**NaN handling belongs in `metricsquery`, not `api`.** `histogram_quantile`/the error-rate ratio both produce Prometheus's `NaN` on an empty range — Go's `math.IsNaN` check right after each `model.Vector` extraction, before the value ever reaches the `api` package or `encoding/json`. Keeps the AC's "zero if none" rule in one place instead of repeated per-caller.

## Verification

**Commands:**
- `go test ./internal/controlplane/...` -- expected: all pass
- `go build ./...` -- expected: no compile errors
- `go vet ./...` -- expected: clean
- Manual: `helm upgrade --install`, drive traffic through `frontend`, `curl` `/api/metrics/catalog` and confirm p50/p95/p99/error_rate/offered_rate/served_throughput move as traffic starts/stops
