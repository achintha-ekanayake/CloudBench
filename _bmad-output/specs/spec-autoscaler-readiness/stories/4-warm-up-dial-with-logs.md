---
title: 'Warm-up dial with logs'
type: 'feature'
created: '2026-10-22'
status: 'draft'
route: 'dispatch'
baseline_commit: '0d515ec1969ae838328c23c808b00be3f7a791fe'
review_loop_iteration: 0
context:
  - '{project-root}/_bmad-output/specs/spec-autoscaler-readiness/SPEC.md'
  - '{project-root}/_bmad-output/implementation-artifacts/epic-8-context.md'
  - '{project-root}/_bmad-output/planning-artifacts/architecture/architecture-CloudBench-2026-09-15/ARCHITECTURE-SPINE.md'
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** The domain services reach full speed the instant they start, so there is no scale-out delay to measure or forecast (SPEC.md CAP-2). Nothing in a domain service tracks time since its own start, and none has any notion of serving capacity, so a fresh pod is indistinguishable from a warm one the moment it passes readiness.

**Approach:** Give `frontend`, `catalog` and `checkout` an off-by-default warm-up dial, configured through Helm: a startup delay, then a table of points — seconds since start and/or requests handled against a capacity fraction — that the service interpolates and applies as **extra CPU cost per request (the mandatory primary knob, AD-25)**, plus an optional startup CPU burn and an optional extra request-time cost for cold-start costs that are waiting rather than working. Extra CPU is what lowers served rate while raising CPU use, so served-rate-per-CPU falls; a request-time cost alone raises it and would make a cold pod read as warm, so it may never be the only knob imposing cost. Each stage change is logged as structured JSON using the shared four-stage vocabulary (AD-24): `pending`, `starting`, `ready-warming`, `warm` — not a second set of phase names. Because readiness is never gated on warm-up, a dialled pod is Ready from its first instant, so the dial's whole life sits inside `ready-warming` and it emits one transition to `warm`; the startup delay, the ramp and each table point crossed are sub-detail carried beside the stage and the capacity factor, never stages of their own. That transition is a **declared marker only** — measurement is the sole authority on whether a pod is warm (AD-24), and the report overlays the dial's claim against the measured curve rather than trusting it.

## Boundaries & Constraints

**Always:** With the dial off, the chart renders byte-for-byte today's manifests (no ConfigMap, no volume, no arg, no annotation) and the request path is today's code path — the middleware is not installed at all. AD-4 metric names, labels and counter semantics, AD-15 units and the 10s window, and every interface response shape stay unchanged; the dial changes only how long a service takes and how much CPU it uses. The ramp is a table of points the dial interpolates, never a formula. Readiness is never gated on warm-up: a warming pod passes `/healthz` and `/readyz` as it does today, and no warm-up setting may be able to starve those probes into killing the pod. Every value comes from Helm config — no tuning figure is hard-coded or invented. A configuration whose per-request CPU table has no point below `1` is **rejected**, at render time by the guard template and again at load time by the strict loader: such a table is a legal no-op that would satisfy “CPU is the primary knob” while leaving served-rate-per-CPU rising (AD-25). The time axis is mandatory whenever the request-count axis is configured, since the request axis advances only while traffic arrives and so cannot by itself guarantee the pod converges to warm; the request axis may only lower the factor below what the time axis has reached (AD-25). Probe and scrape routes (`/healthz`, `/readyz`, `/metrics`) never pass through the dial. The dial sits inside `metricsmw`, so its cost is measured. Run `go build`, `go vet`, `gofmt -l .` and `go test ./...` from `Benchmark/`, plus `go test -race` on the new package and the three `cmd` packages.

**Never:** No preset or default ramp values — presets are Story 7's, after measurement. No dial on `orders`: it has no inbound HTTP domain route (only `/healthz`, `/readyz`, `/metrics`), so a request-driven dial would never run; record that in the directing artifacts rather than wiring a no-op. The dial never changes a status code — it never rejects, sheds or queues-to-failure, so `error_rate` is not a warm-up signal. No new environment variable (env vars in this repo carry secrets only). No edit to the Standard, the Locked Definition, `metricsquery`, the Prometheus config, or `metadata.yaml`. Do not fix the unrelated open Epic 7 retro items living in these files (`cmd/frontend/main.go`'s stale 5s connection-lifetime text, `cmd/catalog/main.go`'s forward-pointing Story 2.2 marker).

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| Default render | no overrides | no `warmup-config` ConfigMap; the three Deployments' args, volumes and annotations are exactly today's | N/A |
| Dial enabled | `catalog.warmup.enabled=true` with a time ramp | ConfigMap gains a `catalog.yaml` key; catalog's Deployment gains the volume, mount, `--warmup-config` arg and `checksum/warmup-config`; `frontend`/`checkout` untouched | N/A |
| Request while warming | factor `f` from the table, EWMA inner-handler time `s` | request costs an extra `(1/f - 1) * s` of CPU before the inner handler runs; status and body unchanged | N/A |
| Ramp complete | since-start past the last point | factor is 1, no burn, dial short-circuits on one atomic read | N/A |
| First request ever | no EWMA sample yet | no burn; the sample is recorded for the next request | N/A |
| Client gives up mid-burn | request context cancelled | burn stops promptly; the handler returns as it would today | N/A |
| Both axes configured | a time table and a request table | factor is the lower of the two; a pod is only as warm as its less-advanced axis | N/A |
| Startup delay | `startupDelay: 10s` | for the first 10s the factor is held at the table's first point, then the ramp's clock starts | N/A |
| Capacity out of range | a point with `capacity: 0` or `1.5` | render fails naming the guard file | Helm `fail`, no release |
| Table not increasing | points out of order, or fewer than 2 | render fails naming the guard file | Helm `fail`, no release |
| Table never reaches warm | last point `capacity: 0.8` | render fails: the pod must converge to warm | Helm `fail`, no release |
| Startup burn outruns the probe budget | `startupCPUBurn` at or past the **tighter of that service's liveness and readiness** budgets, each computed as `initialDelaySeconds + (failureThreshold − 1) × periodSeconds` and converted from CPU-seconds to wall clock by the rendered CPU limit (4× at 250m) | render fails naming the guard file and which probe bound governs | Helm `fail`, no release |
| CPU table is a legal no-op | per-request CPU table with every point `1`, plus a request-time ramp | render fails: the primary knob must impose real cost (AD-25) | Helm `fail`, no release |
| Request-time knob configured alone | a request-time ramp with no per-request CPU cost | render fails: alone it raises served-rate-per-CPU and reads a cold pod as warm | Helm `fail`, no release |
| Request axis without a time axis | `rampByRequests` set, `rampByTime` absent | render fails: convergence to warm is guaranteed by the time axis only | Helm `fail`, no release |
| Bad config file in the pod | unknown key, or a value the guards cannot see | the service exits before serving, naming the offending field | fail-fast at startup |

</frozen-after-approval>

## Code Map

- `Benchmark/internal/warmup/` -- **new package**, neutral like `internal/{metricsmw,httpserver,httpclient}` so data-plane binaries use it without importing control-plane code (AD-1). Holds the config structs, the strict loader, `Validate()`, the table interpolation, the middleware, the phase logger and the CPU burn.
- `Benchmark/internal/controlplane/k8sclient/metadata.go` -- `LoadMetadata` (~:91) and `Validate` (~:138) are the pattern to copy for the loader: `sigs.k8s.io/yaml` with **json** struct tags, `UnmarshalStrict` so a misspelled key is rejected, load and validate split, first-violation-wins errors naming the offender. Do not change this file.
- `Benchmark/cmd/profile-runner/main.go` -- `expandRamp` (~:420) and its interpolation line (~:463) are the only interpolation in the repo, but it is a two-endpoint segment in `package main` and not importable. Reuse the lessons per segment, not the code: pin each endpoint exactly rather than letting float error decide, and reject a table of fewer than 2 points.
- `Benchmark/internal/metricsmw/metricsmw.go` -- `New` (~:64) is the measurement boundary the dial must sit **inside**; `excludedRoutes` (~:31) names the routes the dial must also never see. Do not change this file.
- `Benchmark/cmd/frontend/main.go` -- `run` builds the mux inline (~:88-94) with `metricsmw.New("frontend")` wrapping the whole mux. Factor the mux construction into a testable `newMux(...)` and wrap only the `POST /orders` handler with the dial, so probes bypass it while `metricsmw` still measures it.
- `Benchmark/cmd/catalog/main.go`, `Benchmark/cmd/checkout/main.go` -- `withProbes(metricsmw.New(svc)(handler), ...)` (~:124 / ~:96) is the seam: wrap `handler` with the dial inside `metricsmw`. `withProbes`' own mux already keeps probes outside. Add the `--warmup-config` flag to each `run`'s `FlagSet`.
- `Benchmark/cmd/orders/main.go` -- read only, to confirm `withProbes` (~:230) registers no domain route. Leave untouched; add no marker comment.
- `Benchmark/deploy/helm/cloudbench-benchmark/values.yaml` -- add a `warmup:` block under `frontend:`, `catalog:` and `checkout:` only. The `prometheus:` block is the house style for a commented, operator-facing knob.
- `Benchmark/deploy/helm/cloudbench-benchmark/templates/_warmup.tpl` -- **new**, the chart's first named-template file. All render-time guards live here in one place, called by the ConfigMap and the three Deployments, so three near-identical guard copies do not drift. `templates/prometheus-config.yaml` (~:33-70) is the precedent for the guard style, including naming the file holding the guard in every message because Helm attributes a `fail` to whichever template was rendering.
- `Benchmark/deploy/helm/cloudbench-benchmark/templates/warmup-configmap.yaml` -- **new**, rendered only when some service is enabled; one key per enabled service. `metadata-configmap.yaml` is the shape to copy.
- `.../templates/{frontend,catalog,checkout}-deployment.yaml` -- add the volume, mount, `--warmup-config` arg and `checksum/warmup-config` annotation, each guarded on that service's own `warmup.enabled`. `prometheus-deployment.yaml` is the precedent for the checksum annotation; without it a config-only `helm upgrade` never rolls the pod.
- `Benchmark/internal/controlplane/k8sclient/chart_test.go` -- `renderChartWithValues` (~:32) and `renderChartExpectingError` (~:70) are the helpers; `TestLoadEmbeddedChart_DeploymentArgs` (~:244) pins exact arg lists per Deployment and must still pass unchanged on defaults; `..._PrometheusAllowlistCoversMetricsquery` (~:1615) is the pattern for asserting a chart value against the Go code that reads it.
- `Benchmark/internal/controlplane/workloadgen/workloadgen.go` -- `maxInFlightRequests` (~:74) is a `var` not a `const` solely so tests can lower it: the repo's convention for a test-overridable knob. No fake-clock seam exists anywhere in the module, so the dial introduces the first one.
- `_bmad-output/specs/spec-autoscaler-readiness/SPEC.md` (CAP-2) and `.../stories.yaml` (story 4) -- both say "the domain services"; record the `orders` exclusion and its reason in each.

## Tasks & Acceptance

**Execution:**
- [ ] `internal/warmup/warmup.go` -- config structs (json tags), `Load` + `Validate`, table interpolation with both axes, the `now func() time.Time` seam, phase state and the JSON phase logger, the context-aware CPU burn, and `New` returning the middleware -- one package so the three binaries share one dial and Story 5 can read its phase vocabulary.
- [ ] `cmd/frontend/main.go` -- factor the mux into `newMux(...)`, add `--warmup-config`, wrap only `POST /orders` -- frontend's `metricsmw` wraps the whole mux, so this is the only placement that measures the dial without dialing the probes.
- [ ] `cmd/catalog/main.go`, `cmd/checkout/main.go` -- add `--warmup-config` and wrap the domain handler inside `metricsmw.New(svc)` -- same boundary, via the existing `withProbes` seam.
- [ ] `values.yaml` -- `warmup:` under the three services, off, with no ramp points and a comment saying presets come from Story 7 -- one visible, overridable place, and nothing invented.
- [ ] `templates/_warmup.tpl` -- the guards for the I/O matrix's five render-failure rows, each message naming `templates/_warmup.tpl` -- every wrong value here is otherwise silent until a pod has already rolled.
- [ ] `templates/warmup-configmap.yaml` and the three Deployment templates -- ConfigMap keyed per enabled service (`<service>.yaml`), each pod mounting only its own key via `items` at `/etc/cloudbench/warmup/warmup.yaml` so `--warmup-config` is the same literal everywhere; volume, mount, arg and `checksum/warmup-config` all guarded on that service's own `warmup.enabled` -- a table has no flag precedent in this chart, and without the checksum a config-only upgrade never takes effect.
- [ ] `internal/warmup/warmup_test.go` -- cover the matrix's behavioural rows against the injected clock: endpoints pinned exactly, mid-segment values, before-first and after-last, the both-axes minimum, the startup-delay hold, no burn on the first request, burn interrupted by context cancellation, the short-circuit once warm, strict-YAML and `Validate` rejections naming the offender, and the phase-transition log lines as JSON -- plus a concurrent stress case under `-race`.
- [ ] `cmd/{frontend,catalog,checkout}/main_test.go` -- one wiring test each: with a dial configured at a low factor, a domain request is slowed while `/healthz`, `/readyz` and `/metrics` are not -- a swapped wrapping order is otherwise invisible.
- [ ] `chart_test.go` -- the matrix's two render rows and five failure rows; a test unmarshalling the rendered ConfigMap into `warmup.Config` with `UnmarshalStrict` and running `Validate` -- the one assertion that stops the chart and the Go reader drifting apart; and a test that the startup-burn guard's bound equals the liveness budget the same template renders.
- [ ] Live check on a kind cluster -- with the dial on for `catalog`, confirm a fresh pod passes readiness, serves measurably below a warm pod and converges, and that the phase lines appear as JSON; record the result (or the skip) in Implementation Notes.
- [ ] `SPEC.md` CAP-2 and `stories.yaml` story 4 -- record the `orders` exclusion and its reason -- stop the directing artifacts asserting something this story deliberately does not do.

**Acceptance Criteria:**
- Given no overrides, when the chart is rendered and the full suite runs, then every manifest matches today's and no existing test needed changing to accommodate the dial.
- Given the dial enabled on `catalog` with a ramp ending at capacity 1, when a fresh pod starts under fixed load on a live cluster, then it is Ready while serving measurably less than a warm pod with higher p95 latency, both converging once the ramp elapses, and its stdout carries one JSON line per phase change naming pod, phase and capacity factor.

## Implementation Notes

## Spec Change Log

- **2026-10-26 (architecture run, spine amendment):** reconciled against new CB AD-24, AD-25 and AD-26.
  - Mechanism is no longer open for proposal: extra CPU per request is mandatory and primary, with the startup
    CPU burn and a new optional request-time knob alongside it. A request-time ramp may never be the only knob
    imposing cost, and a per-request CPU table with no point below 1 is rejected as a legal no-op -- checked at
    render time and again at load time.
  - Phase names `delay`/`ramp`/`warm` are withdrawn in favour of the single four-stage vocabulary shared with
    DRAKE AD-9 (`pending`, `starting`, `ready-warming`, `warm`), logged in a field named `stage`. The dial lives
    entirely inside `ready-warming` and emits one transition to `warm`; its delay/ramp/point-crossings are
    sub-detail beside the stage. That `warm` is a declared marker -- measurement is the sole authority.
  - **Probe-budget correction (this story had it wrong):** the budget is
    `initialDelaySeconds + (failureThreshold - 1) * periodSeconds`, not `+ failureThreshold * periodSeconds`,
    matching `catalog-deployment.yaml`'s own "65s + 2*10s = 85s" comment. Real budgets are frontend liveness 25s
    but readiness **12s** (the governing bound), catalog/checkout 85s -- not the single 35s figure drafted from
    frontend's probe alone. The guard takes the tighter of liveness and readiness, per service, and converts the
    burn from CPU-seconds to wall clock via the rendered CPU limit (4x at 250m).
  - The chart must render `failureThreshold` explicitly on every probe a guard reads; neither frontend probe
    renders it today, so "computed from the chart" was otherwise unachievable.
  - Convergence is guaranteed by the time axis only, so it is mandatory whenever `rampByRequests` is used.
  - `orders` exclusion recorded in SPEC.md CAP-2 and stories.yaml, as this story's task list required.

## Review Triage Log

## Design Notes

**Why extra CPU cost, and not a sleep or an admission cap.** CAP-2 only asks that a cold pod "serve measurably less"; the mechanism was chosen from what the *downstream* stories measure. Story 5 judges "warmed" on p95 latency **and served-rate-per-CPU** against the median warm pod, and DRAKE AD-9 detects a warming pod by its per-pod served rate. Of the three candidates the SPEC lists:

- A per-request *sleep* raises latency but uses no CPU, so served-rate-per-CPU would rise, not fall — Story 5's warmed test would read a cold pod as warm. Worse, under open-loop pacing (AD-23) a slower pod that is not saturated still completes requests at the offered rate, so the served rate would not drop at all.
- A *concurrency or admission cap* lowers the served rate but lowers CPU with it, so served-rate-per-CPU is roughly unchanged — again invisible to Story 5 — and it needs a warm-capacity figure this story has no measurement for.
- Extra *CPU cost per request* moves both signals the right way at once, and makes a cold pod look busy to the CPU-based HPA baseline Story 2 exists to enable. It is also the faithful analogue of a cold JVM, which burns more CPU per request rather than idling.

**How the factor becomes cost without an invented constant.** The dial keeps an EWMA of the inner handler's own duration `s` (its own burn excluded), and burns `(1/f - 1) * s` of CPU before calling the handler — so at `f = 0.5` a request costs about twice its warm cost, and at `f = 1` nothing. `s` is the pod's own measurement, so no capacity figure is configured. The multiplier is bounded by the table itself, since the guards require every `capacity` in `(0, 1]`; no separate cap is invented. The burn goes *before* the handler so the client sees the latency, not just `metricsmw`.

Under a CPU limit (Story 2 sets 250m) a cold pod will hit that limit and be throttled sooner than a warm one. That is the capacity reduction, not a defect — but it means the mapping from `f` to achieved throughput is not exactly linear. This story does not assert that mapping; Story 7 calibrates and overlays it within a tolerance a pilot sets.

**The startup burn can kill its own pod, and that is a known pattern here.** AGENTS.md says to cross-reference a previous retro when a new startup pattern resembles one it flagged, and this is that case twice over: Epic 2's Finding A and Epic 3's Finding A were both a startup step racing the liveness probe into a kubelet restart. A one-goroutine CPU burn is worse than it looks, because the pod's CPU *limit* (250m under Story 2) throttles every thread in the pod, `/healthz` and `/readyz` included — so a burn longer than the probe budget turns a warm-up setting into a crash loop with no error anywhere near the cause. **The budget is per service, per probe, and not what an earlier draft of this story said.** The kubelet records Failure on the `failureThreshold`-th consecutive failure, so the deadline is `initialDelaySeconds + (failureThreshold − 1) × periodSeconds`, not `+ failureThreshold × periodSeconds`; `catalog-deployment.yaml`'s own comment agrees (“65s + 2*10s = 85s of runway”). Measured from the chart: `frontend` liveness is `initialDelaySeconds: 5` / `periodSeconds: 10` (25s) but its **readiness** is `initialDelaySeconds: 2` / `periodSeconds: 5` (**12s, the governing bound** — a warming pod that fails readiness leaves the Service endpoints and stops receiving the traffic the measurement needs); `catalog` and `checkout` are `initialDelaySeconds: 65` with `failureThreshold: 3` (85s). Neither `frontend` probe renders `failureThreshold`, so the chart must render that field explicitly on every probe a guard reads rather than let an author supply Kubernetes' default from memory. And the configured burn is in CPU-seconds, which the CPU limit converts to wall clock before any probe sees it — at 250m, 1 CPU-second costs about 4s — so the guard compares the budget against burn ÷ the rendered CPU limit (AD-26). `_warmup.tpl` therefore bounds `startupCPUBurn` against that budget computed from the probe fields the same chart renders, rather than against a figure typed into the guard, and a chart test pins the two together. The same reasoning is why the per-request burn is bounded by the table's own minimum capacity and never by a constant.

**Shape of the ramp.** A table, interpolated at read time:

```yaml
warmup:
  enabled: true
  startupDelay: 5s
  rampByTime:                 # seconds since start -> capacity fraction
    - {at: 0s,  capacity: 0.25}
    - {at: 20s, capacity: 0.6}
    - {at: 45s, capacity: 1.0}
```

The last point must be `1.0`, so "converges to warm" is a guarantee and not a configuration mistake. Before the first point the first value holds; `startupDelay` holds it for longer before the ramp's clock starts. `rampByRequests` has the same shape with an integer `at`, and when both are given the factor is the lower — a pod is only as warm as its less-advanced axis, which is the conservative reading of "time and/or request count".

**Stage changes, not per-request logs.** An interpolated factor changes continuously, so logging every change would mean a line per request. Stage changes are logged instead, in AD-24's shared vocabulary: the pod is `ready-warming` from its first instant (readiness is never gated on warm-up) and emits one transition to `warm`. Each line is JSON with `ts` (RFC3339 UTC), `service`, `pod`, `stage` — spelled exactly `ready-warming` / `warm` — and `capacity_factor`, with the dial's own sub-detail (entering the startup delay, entering the ramp, crossing each table point) carried in its own field rather than as a second stage enum, and the `warm` line marked as a declared rather than measured judgement. Story 8.5's parser and this logger therefore agree on one field name and one spelling. The pod name comes from `os.Hostname()`, which is the pod name under Kubernetes, rather than a new environment variable. These are the only JSON log lines in a service that otherwise uses `log.Printf`; that is deliberate, since the architecture's own convention is structured JSON and this is the first log a tool parses.

**Testability.** The module has no fake-clock seam anywhere, and real-time tests of a 45s ramp would be unusable, so the dial carries an unexported `now func() time.Time` defaulting to `time.Now`. The burn's wall-clock floor can be asserted directly; that it is CPU and not sleep is proven by the mechanism, not by a timing assertion that would be flaky under load.

## Verification

**Commands:**
- `cd Benchmark && go build ./... && go vet ./... && gofmt -l . && go test ./...` -- expected: all pass, `gofmt -l` prints nothing.
- `cd Benchmark && go test -race ./internal/warmup/... ./cmd/frontend/... ./cmd/catalog/... ./cmd/checkout/...` -- expected: pass, no race reported.

**Manual checks (if no CLI):**
- No `helm` CLI exists on this machine; the chart is only ever rendered through the embedded Helm SDK, so the guards are exercised by `renderChartExpectingError` rather than by `helm template`.
- On a kind cluster: `make build-images && make load-images-kind`, `lifecycle deploy` with `catalog.warmup.enabled=true`, then watch `kubectl logs` for the JSON phase lines and compare `get_metrics("catalog")` against a warm pod while the ramp runs. No live cluster is available in every session; record if skipped.
