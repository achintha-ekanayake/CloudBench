---
title: 'Warm-up dial with logs'
type: 'feature'
created: '2026-10-22'
status: 'ready-for-dev'
route: 'dispatch'
baseline_commit: 'ebffe5c2a24b25595b810e7842e67271dc709496'
review_loop_iteration: 0
context:
  - '{project-root}/_bmad-output/specs/spec-autoscaler-readiness/SPEC.md'
  - '{project-root}/_bmad-output/implementation-artifacts/epic-8-context.md'
  - '{project-root}/_bmad-output/planning-artifacts/architecture/architecture-CloudBench-2026-09-15/ARCHITECTURE-SPINE.md'
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** The domain services reach full speed the instant they start, so there is no scale-out delay to measure or forecast (SPEC.md CAP-2). Nothing in a domain service tracks time since its own start, and none has any notion of serving capacity, so a fresh pod is indistinguishable from a warm one the moment it passes readiness.

**Approach:** Give `frontend`, `catalog` and `checkout` an off-by-default warm-up dial, configured through Helm. **Each cost knob carries its own ramp** — a table of points, seconds since start and/or requests handled against a capacity fraction, interpolated at read time. The **per-request CPU cost is mandatory** (AD-25): it is the only mechanism that lowers served rate while raising CPU use, so served-rate-per-CPU falls, which is what both AD-24's measured judgement and DRAKE AD-9 read. An **optional request-time cost** carries its own independent ramp, for cold-start costs that are waiting rather than working — a cold cache filling at its own pace, not the JIT's. It may never be the only knob imposing cost, because alone it raises served-rate-per-CPU and would make a cold pod read as warm. Each stage change is logged as structured JSON in the shared four-stage vocabulary (AD-24): `pending`, `starting`, `ready-warming`, `warm` — never a second set of phase names. Because readiness is never gated on warm-up, a dialled pod is Ready from its first instant, so the dial's whole life sits inside `ready-warming` and it emits one transition to `warm`; the startup delay, each ramp and each table point crossed are sub-detail carried beside the stage and the capacity factors, never stages of their own. **With per-knob ramps the declared `warm` is the latest of them** — the pod declares `warm` only once every configured ramp has reached capacity 1, the conservative reading that matches "a pod is only as warm as its less-advanced axis". That transition is a **declared marker only**: measurement is the sole authority on whether a pod is warm (AD-24), and the report overlays the dial's claim against the measured curve rather than trusting it.

## Boundaries & Constraints

**Always:** With the dial off, the chart renders byte-for-byte today's manifests (no ConfigMap, no volume, no arg, no annotation) and the request path is today's code path — the middleware is not installed at all. AD-4 metric names, labels and counter semantics, AD-15 units and the 10s window, and every interface response shape stay unchanged; the dial changes only how long a service takes and how much CPU it uses. Every ramp is a table of points the dial interpolates, never a formula. Readiness is never gated on warm-up: a warming pod passes `/healthz` and `/readyz` as it does today. Every value comes from Helm config — no tuning figure is hard-coded or invented. A per-request CPU table with no point below `1` is **rejected**, at render time by the guard template and again at load time by the strict loader: it is a legal no-op that would satisfy "CPU is the primary knob" while leaving served-rate-per-CPU rising (AD-25). Within any one ramp, the time axis is mandatory whenever that ramp's request-count axis is configured, since the request axis advances only while traffic arrives and so cannot alone guarantee convergence; the request axis may only lower that ramp's factor below what its time axis has reached (AD-25). Probe and scrape routes (`/healthz`, `/readyz`, `/metrics`) never pass through the dial. The dial sits inside `metricsmw`, so its cost is measured. Run `go build`, `go vet`, `gofmt -l .` and `go test ./...` from `Benchmark/`, plus `go test -race` on the new package and the three `cmd` packages.

**Never:** No preset or default ramp values — presets are Story 7's, after measurement. **No startup CPU burn**: split out at step-02's token gate into its own story, together with AD-26's probe-budget guard and the move of the chart's probe timings into `values.yaml` that such a guard requires; see `deferred-work.md`, where both of its settled decisions are recorded. No dial on `orders`: it has no inbound HTTP domain route (only `/healthz`, `/readyz`, `/metrics`) and never calls `metricsmw.New` at all, so a request-driven dial would never run; record that in the directing artifacts rather than wiring a no-op. The dial never changes a status code — it never rejects, sheds or queues-to-failure, so `error_rate` is not a warm-up signal. No new environment variable (env vars in this repo carry secrets only). No edit to the Standard, the Locked Definition, `metricsquery`, the Prometheus config, or `metadata.yaml`. Do not fix the unrelated open Epic 7 retro items living in these files (`cmd/frontend/main.go`'s stale 5s connection-lifetime text, `cmd/catalog/main.go`'s forward-pointing Story 2.2 marker).

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| Default render | no overrides | no `warmup-config` ConfigMap; the three Deployments' args, volumes and annotations are exactly today's | N/A |
| Dial enabled | `catalog.warmup.enabled=true` with a CPU time ramp | ConfigMap gains a `catalog.yaml` key; catalog's Deployment gains the volume, mount, `--warmup-config` arg and `checksum/warmup-config`; `frontend`/`checkout` untouched | N/A |
| Request while warming | CPU factor `f`, EWMA inner-handler time `s` | request costs an extra `(1/f - 1) * s` of CPU before the inner handler runs; status and body unchanged | N/A |
| Request-time ramp active | request-time factor `g` from its own table | the configured wait is applied in addition to the CPU cost, derived from `g` alone — never from the CPU factor | N/A |
| All ramps complete | every configured ramp past its last point | both factors are 1, no added cost, dial short-circuits on one atomic read, `warm` logged once | N/A |
| One ramp still warming | CPU ramp at 1, request-time ramp at 0.6 | not yet `warm`; the declared transition waits for the latest ramp | N/A |
| First request ever | no EWMA sample yet | no CPU burn; the sample is recorded for the next request | N/A |
| Client gives up mid-cost | request context cancelled | the burn and any wait stop promptly; the handler returns as it would today | N/A |
| Both axes in one ramp | that ramp has a time table and a request table | that ramp's factor is the lower of the two | N/A |
| Startup delay | `startupDelay: 10s` | for the first 10s every ramp holds at its first point, then the ramps' clock starts | N/A |
| Capacity out of range | a point with `capacity: 0` or `1.5` | render fails naming the guard file | Helm `fail`, no release |
| Table not increasing | points out of order, or fewer than 2 | render fails naming the guard file | Helm `fail`, no release |
| Ramp never reaches warm | a ramp whose last point is `capacity: 0.8` | render fails: every ramp must converge to warm | Helm `fail`, no release |
| CPU table is a legal no-op | per-request CPU table with every point `1`, plus a real request-time ramp | render fails: the primary knob must impose real cost (AD-25) | Helm `fail`, no release |
| Request-time knob alone | a request-time ramp with no per-request CPU ramp | render fails: alone it raises served-rate-per-CPU and reads a cold pod as warm | Helm `fail`, no release |
| Request axis without time axis | a ramp with `rampByRequests` and no `rampByTime` | render fails: convergence is guaranteed by the time axis only | Helm `fail`, no release |
| Bad config file in the pod | unknown key, or a value the guards cannot see | the service exits before serving, naming the offending field | fail-fast at startup |

</frozen-after-approval>

## Code Map

- `Benchmark/internal/warmup/` -- **new package**, neutral like `internal/{metricsmw,httpserver,httpclient}` so data-plane binaries use it without importing control-plane code (AD-1). Holds the config structs, the strict loader, `Validate()`, per-ramp interpolation, the middleware, the stage logger and the CPU burn.
- `Benchmark/cmd/profile-runner/main.go` -- **the module's only strict-YAML precedent.** `loadProfile` (:402) is the one place `yaml.UnmarshalStrict` appears anywhere in the module (:413, `sigs.k8s.io/yaml`), rationale at :409-412 (a misspelled `step` for `steps` must be rejected, not ignored); `validateProfile` (:426) is the separate field-level pass naming the first offender as `"stage %d: ..."`, with helpers `validatePositiveRate` (:516) and `parsePositiveDuration` (:523) that take a `field` name. Copy this split and reuse these helpers' shape.
- `Benchmark/internal/controlplane/k8sclient/metadata.go` -- precedent for the **load/validate split and first-violation-wins errors** only. **It is NOT strict:** `LoadMetadata` (:91) uses plain `yaml.Unmarshal` (:103), so unknown keys pass silently; an earlier draft of this Code Map wrongly named it as the `UnmarshalStrict` pattern. `Validate` (:138) is the shape for ordered rules naming the offender. Do not change this file.
- `Benchmark/cmd/profile-runner/main.go` -- `expandRamp` (:543) is the module's only interpolation: linear at :580, **last point pinned exactly** to the endpoint at :581-586 (float error must not decide it), integer-division remainder absorbed by the final sub-stage (:573-577), step count validated `>= 2` and `<= 10000` (:555-565). Not importable (`package main`) -- reuse the lessons per segment, not the code.
- `Benchmark/internal/metricsmw/metricsmw.go` -- `New(service string) func(http.Handler) http.Handler` (:64) is the measurement boundary the dial sits **inside**. `excludedRoutes` (:31-35) keys off the **resolved ServeMux pattern**, not the raw path (`resolveRoute`, :127-137). Nuance at :24-30, load-bearing here: **only `frontend` routes probe paths through `New`**; for `catalog`/`checkout` the probes are siblings on `withProbes`' outer mux and never reach it. Do not change this file.
- `Benchmark/cmd/frontend/main.go` -- **no `withProbes` and no `/readyz`.** One flat mux at :89-92 (`/healthz`, `/metrics`, `POST /orders`) wrapped whole by `metricsmw.New("frontend")` at :94, so its chart readiness probe targets `/healthz`. Factor the mux into a testable `newMux(...)` and wrap **only** `POST /orders`, so probes bypass the dial while `metricsmw` still measures it.
- `Benchmark/cmd/catalog/main.go` -- handler at :117, served as `withProbes(metricsmw.New("catalog")(handler), ...)` at :124; `withProbes` at :157-163 registers `/healthz`, `/readyz`, `/metrics` and `"/"` -> the wrapped handler. Wrap the dial around `handler` **inside** `metricsmw.New`. Domain route `GET /catalog/{id}` (`internal/domain/catalog/catalog.go:68-70`).
- `Benchmark/cmd/checkout/main.go` -- identical shape: handler :89, `withProbes(metricsmw.New("checkout")(handler), nc)` :96, `withProbes` :109-115. Domain route `POST /checkout` (`internal/domain/checkout/checkout.go:80-82`).
- `Benchmark/cmd/orders/main.go` -- read only, to confirm the exclusion: `withProbes(pg, nc)` (:230-235) **takes no handler argument**, registers no `"/"` catch-all, and `orders` never calls `metricsmw.New`; its domain work arrives over NATS (:170). Leave untouched; add no marker comment.
- **Flag convention:** no `flag.Bool`, `flag.Duration` or `flag.Float64` exists anywhere in the module -- every `cmd` uses `flag.NewFlagSet(name, flag.ContinueOnError)` with **string flags only**. So `--warmup-config <path>` fits, and enablement follows from the flag being set rather than from a new boolean.
- **No clock seam, no EWMA, no CPU-burn helper exists** (all three confirmed absent module-wide). The dial introduces the module's first injectable clock and its first EWMA; CPU stress today is delegated to `stress-ng` in an ephemeral container (`internal/controlplane/faultinject/faultinject.go:1083-1084`), never burned in-process. The dial deliberately busy-loops, which runs against this module's own comments treating spinning as a thing to avoid (`workloadgen.go:496`, `:507`, `:652-654`) -- say so where the burn is implemented. Model context-respecting waits on `internal/startup/retry.go:33-49` (select on `ctx.Done()`).
- `Benchmark/deploy/helm/.../values.yaml` -- per-service blocks (`frontend:` 11-22, `catalog:` 24-35, `checkout:` 37-48) hold **only** `image`, `port` and `resources` today. Add `warmup:` to these three only. The `prometheus:` block (116-200) is the house style for an operator-facing knob: a block preamble, then a multi-paragraph comment above each knob covering what it is, why that type, the bound and **which template enforces it by name**, the downstream consumer, the failure mode, and the test that pins it.
- `.../templates/_warmup.tpl` -- **new, and the chart's first named template**: confirmed zero `_*.tpl` files and zero `define` blocks across 47 template files. All guards live here so near-identical copies cannot drift. `templates/prometheus-config.yaml` is the precedent: a `$cfgFile` variable holding the file's own name (:32), all guards at the top **before `apiVersion:`** (:68), every message prefixed `%s: ` with `$cfgFile` first, because Helm attributes a `fail` to whichever template was rendering (rationale :23-31).
- `.../templates/warmup-configmap.yaml` -- **new.** `metadata-configmap.yaml` is the right shape for the **ConfigMap resource** (single data key, `app.kubernetes.io/name` label only, no `part-of`) but **not for mounting** -- it is never mounted; the control-plane reads it over the Kubernetes API. The mount pattern is `prometheus-deployment.yaml:78-80` (volumeMount) plus `:93-96` (volume).
- `.../templates/{frontend,catalog,checkout}-deployment.yaml` -- add volume, mount, `--warmup-config` arg and a `checksum/warmup-config` annotation, each guarded on that service's own `warmup.enabled`. `prometheus-deployment.yaml:42` is the chart's **only** checksum annotation, rationale at :34-41 (config read once at startup, no reloader, so a config-only `helm upgrade` is a silent no-op without it); pinned by `chart_test.go:1688`.
- `Benchmark/internal/controlplane/k8sclient/chart_test.go` -- `renderChartWithValues` (:32) and `renderChartExpectingError` (:70, whose `mutate` is **required**, not nil-checked; a `fail` surfaces from `engine.Render`, not `ToRenderValues` -- :84-85). `TestLoadEmbeddedChart_DeploymentArgs` (:244) pins exact arg slices on pure defaults **and asserts exactly one container per Deployment** (:274-276), so no new default arg and no second container. Guard-test precedent to mirror: :1428, :1509, :1552 (table-driven, assert message content).
- **Test conventions:** `withProbes` is **untested everywhere** (zero hits across all `_test.go`), and the domain-service `cmd` tests never exercise mux wiring -- they test handlers in isolation via `httptest.NewRequest`/`NewRecorder` with per-file hand-rolled fakes. Only `cmd/control-plane` tests a real mux, through the `runServeWith(...)` seam (`main.go:601`) against a real listener. `internal/metricsmw/metricsmw_test.go:16` (`newFakeMux`) is the model for a ServeMux stand-in, and `:143`/`:167`/`:185` for asserting a route is excluded.
- `ARCHITECTURE-SPINE.md` AD-26 -- **currently names the wrong budget for two services**, presenting `catalog` and `checkout` as governed by their 85s liveness when their readiness probe matches `frontend`'s, making the real bound ~12s for all three. Correct its figures here; the guard that consumes them is deferred.

## Tasks & Acceptance

**Execution:**
- [ ] `internal/warmup/warmup.go` -- config structs (json tags), `Load` + `Validate` split after `profile-runner`'s pattern, per-ramp interpolation with both axes, the `now func() time.Time` seam (the module's first), the EWMA of inner-handler duration, the context-aware CPU burn, the request-time wait, stage state and the JSON stage logger, and `New` returning the middleware -- one package so the three binaries share one dial and Story 5 can read its stage vocabulary (AD-24).
- [ ] `cmd/frontend/main.go` -- factor the mux into `newMux(...)`, add `--warmup-config`, wrap only `POST /orders` -- frontend's `metricsmw` wraps the whole mux, so this is the only placement that measures the dial without dialling the probes.
- [ ] `cmd/catalog/main.go`, `cmd/checkout/main.go` -- add `--warmup-config` and wrap the domain handler inside `metricsmw.New(svc)` -- same boundary, via the existing `withProbes` seam.
- [ ] `values.yaml` -- `warmup:` under the three services, off, with the per-knob ramp shape and no points, and a comment saying presets come from Story 7 -- one visible, overridable place, and nothing invented.
- [ ] `templates/_warmup.tpl` -- the guards for the matrix's six render-failure rows, each message prefixed with a `$cfgFile` variable naming `templates/_warmup.tpl`, all placed before any `apiVersion:` -- every wrong value here is otherwise silent until a pod has already rolled.
- [ ] `templates/warmup-configmap.yaml` and the three Deployment templates -- ConfigMap keyed per enabled service (`<service>.yaml`), each pod mounting only its own key via `items` at `/etc/cloudbench/warmup/warmup.yaml` so `--warmup-config` is the same literal everywhere; volume, mount, arg and `checksum/warmup-config` all guarded on that service's own `warmup.enabled` -- without the checksum a config-only upgrade never takes effect.
- [ ] `internal/warmup/warmup_test.go` -- cover the matrix's behavioural rows against the injected clock: endpoints pinned exactly, mid-segment values, before-first and after-last, the both-axes minimum within one ramp, independent per-knob factors, `warm` waiting for the latest ramp, the startup-delay hold, no burn on the first request, cost interrupted by context cancellation, the short-circuit once warm, strict-YAML and `Validate` rejections naming the offender, and the stage log lines as JSON -- plus a concurrent stress case under `-race`.
- [ ] `cmd/{frontend,catalog,checkout}/main_test.go` -- one wiring test each: with a dial at a low factor, a domain request is slowed while `/healthz`, `/readyz` and `/metrics` are not -- a swapped wrapping order is otherwise invisible, and `withProbes` has no test at all today.
- [ ] `chart_test.go` -- the matrix's two render rows and six failure rows, plus a test unmarshalling the rendered ConfigMap into `warmup.Config` with `UnmarshalStrict` and running `Validate` -- the one assertion that stops the chart and the Go reader drifting apart.
- [ ] Live check on a kind cluster -- with the dial on for `catalog`, confirm a fresh pod passes readiness, serves measurably below a warm pod and converges, and that the stage lines appear as JSON naming `stage` and `capacity_factor`; record the result (or the skip) in Implementation Notes.
- [ ] `ARCHITECTURE-SPINE.md` AD-26 -- correct its per-service budget figures to the ~12s readiness bound its own tighter-of-two rule selects -- stop the directing artifact asserting a budget 73s looser than the real one.

**Acceptance Criteria:**
- Given no overrides, when the chart is rendered and the full suite runs, then every manifest matches today's and no existing test needed changing to accommodate the dial.
- Given the dial enabled on `catalog` with a CPU ramp ending at capacity 1, when a fresh pod starts under fixed load on a live cluster, then it is Ready while serving measurably less than a warm pod with higher p95 latency, both converging once the ramp elapses, and its stdout carries one JSON line per stage change naming pod, `stage` from AD-24's four-stage vocabulary, and `capacity_factor`.

## Implementation Notes

## Spec Change Log

- **2026-10-26 (architecture run, spine amendment):** reconciled against new CB AD-24, AD-25 and AD-26.
  - Mechanism is no longer open for proposal: extra CPU per request is mandatory and primary. A request-time ramp may never be the only knob imposing cost, and a per-request CPU table with no point below 1 is rejected as a legal no-op -- checked at render time and again at load time.
  - Phase names `delay`/`ramp`/`warm` are withdrawn in favour of the single four-stage vocabulary shared with DRAKE AD-9 (`pending`, `starting`, `ready-warming`, `warm`), logged in a field named `stage`. The dial lives entirely inside `ready-warming` and emits one transition to `warm`; its delay/ramp/point-crossings are sub-detail beside the stage. That `warm` is a declared marker -- measurement is the sole authority.
  - **Probe-budget correction (this story had it wrong):** the budget is `initialDelaySeconds + (failureThreshold - 1) * periodSeconds`, matching `catalog-deployment.yaml`'s own "65s + 2*10s = 85s" comment.
  - Convergence is guaranteed by the time axis only, so it is mandatory whenever a request axis is used.
  - `orders` exclusion recorded in SPEC.md CAP-2 and stories.yaml.
- **2026-10-26 (step-02 planning):** investigation corrected three Code Map facts that would have misdirected implementation, and the human renegotiated the frozen Intent at the scope and Open-Questions gates.
  - **KEEP, do not re-derive:** the strict-YAML precedent is `cmd/profile-runner/main.go:413`, *not* `metadata.go`, which uses plain `yaml.Unmarshal` and ignores unknown keys. `frontend` has no `withProbes` and no `/readyz`. `metadata-configmap.yaml` is never mounted, so the mount pattern comes from `prometheus-deployment.yaml`. `withProbes` has no test anywhere, and no `cmd` test exercises mux wiring.
  - **Scope gate:** the spec reached ~8,000 tokens against the 1,600 ceiling. The human chose to split the **startup CPU burn** into its own story, carrying with it AD-26's probe-budget guard and the `values.yaml` probe-timing move the guard requires. Logged in `deferred-work.md` with both of its settled decisions, so neither is re-litigated there. The per-request dial ships and is useful without it.
  - **Decision (Open Question 1):** each cost knob carries **its own ramp**, not one shared factor -- a cold cache and a cold JIT are separate clocks. Consequence accepted: Story 7 calibrates and overlays one curve per knob. New rule this forced: the declared `warm` is the **latest** of the configured ramps.
  - **Decision (Open Question 3, carried to the deferred story):** the ~3 CPU-second startup-burn ceiling is accepted rather than widening the probe budget.
  - **Correction applied here:** the readiness budget is ~12s for **all three** dialled services, not just `frontend` -- `catalog` and `checkout` render the same `initialDelaySeconds: 2` / `periodSeconds: 5` readiness probe. AD-26 still states their 85s liveness as governing, and a task in this story fixes it.

## Review Triage Log

## Design Notes

**Why extra CPU cost, and not a sleep or an admission cap.** CAP-2 only asks that a cold pod "serve measurably less"; the mechanism was chosen from what the *downstream* stories measure. Story 5 judges warmed on p95 latency **and served-rate-per-CPU** against the median warm pod; DRAKE AD-9 detects a warming pod by its bare per-pod served rate. Of the three candidates the SPEC lists:

- A per-request *sleep* raises latency but uses no CPU, so served-rate-per-CPU would rise, not fall -- the warmed test would read a cold pod as warm. Under open-loop pacing (AD-23) a slower pod that is not saturated still completes requests at the offered rate, so the served rate would not drop at all. This is exactly why the request-time knob exists but may never stand alone.
- A *concurrency or admission cap* lowers the served rate but lowers CPU with it, so served-rate-per-CPU is roughly unchanged -- again invisible -- and it needs a warm-capacity figure this story has no measurement for.
- Extra *CPU cost per request* moves both signals the right way at once, and makes a cold pod look busy to the CPU-based HPA baseline Story 2 exists to enable. It is the faithful analogue of a cold JVM, which burns more CPU per request rather than idling.

**How the CPU factor becomes cost without an invented constant.** The dial keeps an EWMA of the inner handler's own duration `s` (its own burn excluded) and burns `(1/f - 1) * s` of CPU before calling the handler -- at `f = 0.5` a request costs about twice its warm cost, at `f = 1` nothing. `s` is the pod's own measurement, so no capacity figure is configured, and the multiplier is bounded by the table itself since every `capacity` is in `(0, 1]`. The cost goes *before* the handler so the client sees the latency, not just `metricsmw`.

Under a CPU limit (Story 2 sets 250m) a cold pod hits that limit and is throttled sooner than a warm one. That is the capacity reduction, not a defect -- but it means the mapping from `f` to achieved throughput is not exactly linear. This story does not assert that mapping; Story 7 calibrates and overlays it within a tolerance a pilot sets.

**Shape of the config.** One ramp per knob, each interpolated at read time:

```yaml
warmup:
  enabled: true
  startupDelay: 5s
  cpu:                          # mandatory; needs a point below 1
    rampByTime:                 # seconds since start -> capacity fraction
      - {at: 0s,  capacity: 0.25}
      - {at: 45s, capacity: 1.0}
  requestTime:                  # optional, its own clock
    rampByTime:
      - {at: 0s,  capacity: 0.5}
      - {at: 20s, capacity: 1.0}
```

Every ramp's last point must be `1.0`, so convergence is a guarantee and not a configuration mistake. Before a ramp's first point its first value holds; `startupDelay` holds every ramp there for longer before the clock starts. `rampByRequests` has the same shape with an integer `at`, and within one ramp the factor is the lower of its two axes. Across ramps the factors are independent, and `warm` waits for the last one.

**Stage changes, not per-request logs.** An interpolated factor changes continuously, so logging every change would mean a line per request. Stage changes are logged instead, in AD-24's vocabulary: the pod is `ready-warming` from its first instant and emits one transition to `warm`. Each line is JSON with `ts` (RFC3339 UTC), `service`, `pod`, `stage` -- spelled exactly `ready-warming` / `warm` -- and the capacity factors, with the dial's own sub-detail (entering the startup delay, each ramp, each point crossed) in its own field rather than as a second stage enum, and the `warm` line marked declared rather than measured. Story 8.5's parser and this logger therefore agree on one field name and one spelling. The pod name comes from `os.Hostname()`, which is the pod name under Kubernetes, rather than a new environment variable. These are the only JSON log lines in a service that otherwise uses `log.Printf`; that is deliberate, since the architecture's convention is structured JSON and this is the first log a tool parses.

**Testability.** The module has no fake-clock seam anywhere and real-time tests of a 45s ramp would be unusable, so the dial carries an unexported `now func() time.Time` defaulting to `time.Now`. The burn's wall-clock floor can be asserted directly; that it is CPU and not sleep is proven by the mechanism, not by a timing assertion that would be flaky under load.

## Verification

**Commands:**
- `cd Benchmark && go build ./... && go vet ./... && gofmt -l . && go test ./...` -- expected: all pass, `gofmt -l` prints nothing.
- `cd Benchmark && go test -race ./internal/warmup/... ./cmd/frontend/... ./cmd/catalog/... ./cmd/checkout/...` -- expected: pass, no race reported.

**Manual checks (if no CLI):**
- No `helm` CLI exists on this machine; the chart is only ever rendered through the embedded Helm SDK, so the guards are exercised by `renderChartExpectingError` rather than by `helm template`.
- On a kind cluster: `make build-images && make load-images-kind`, `lifecycle deploy` with `catalog.warmup.enabled=true`, then watch `kubectl logs` for the JSON stage lines and compare `get_metrics("catalog")` against a warm pod while the ramp runs. No live cluster is available in every session; record if skipped.
