---
title: 'Calibration runs, presets and dial overlay'
type: 'feature'
created: '2026-10-27'
status: 'in-progress'
route: 'dispatch'
baseline_commit: '017f0a5609a9b1a20d61f139a10a98090a8bc182'
review_loop_iteration: 0
context:
  - '{project-root}/_bmad-output/specs/spec-autoscaler-readiness/SPEC.md'
  - '{project-root}/_bmad-output/implementation-artifacts/epic-8-context.md'
  - '{project-root}/Benchmark/calibration/README.md'
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** The warm-up dial (8.4/8.11) ships with no preset and `values.yaml` says so explicitly: a preset is a table of **measured** points, and nothing has been measured. CAP-8 forbids shipping an invented figure, so the dial is unusable as an experiment knob, Story 8.12's overlay view has no configured curve to draw, and the four runtimes of Story 8.6 have never been run under load.

**Approach:** A scripted, repeatable calibration procedure that measures each of the four `catalog` runtimes with the Story 8.5 recorder under identical load, image-cache and node conditions; a pilot whose observed spread sets the repeat count; and `off`, `go-like`, `node-like` and `jvm-like` presets derived from those runs, each naming the runs that produced it. The dial's configured curve is then compared against the measured curve for its runtime within a tolerance the pilot sets, as a machine-readable artifact Story 8.12 renders.

**Decided at planning (2026-10-27), not open:**
- **Each runtime gets its own warm baseline, bootstrapped first.** `warmjudge` makes `warmBaseline` mandatory with no default, and single-pod calibration never has two warm pods, so the median authority never applies (`AuthorityBaseline`). The first step of every runtime's calibration is a bootstrap run: one pod, calibration load, held until p95 and served-rate-per-CPU flatten; the steady figures become that runtime's baseline and the run id goes in `recordedFrom`.
- **All four runtimes keep the chart's 250m CPU / 256Mi.** Identical conditions outrank runtime comfort, a JVM slow to warm at 250m is exactly what `jvm-like` is meant to capture, and 8.6 proved all three ports reach Ready with 0 restarts there. Every preset's provenance records the limit it was measured at, because a preset calibrated at 250m describes only 250m.
- **Runs are serialised, one runtime at a time**, on the single-node `cloudbench` kind cluster with nothing else scheduled; the node image stays pinned (AD-11/AD-21, DRAKE AD-31). Image-cache state is pre-warmed by loading all four images before the first run, and `--conditions` records it verbatim.
- **The dial-on run needs no `helm` binary and ships no new tooling:** the chart is rendered through the embedded Helm SDK and `kubectl apply`-ed, as Story 8.4's live check already did, from a throwaway program kept outside the repo. Lifecycle `deploy()` cannot carry values (`k8sclient/deploy.go:88`).
- **The overlay ships as data, not a picture (human decision, 2026-10-27).** One comparison artifact per runtime -- configured against measured capacity at each point, the deviation, and a pass/fail against the pilot's tolerance. All rendering stays Story 8.12's, which already owns that view; a throwaway plot may be generated for the done-checkpoint review but is not committed.
- **Presets ship as one Helm values file each (human decision, 2026-10-27)**, `deploy/helm/cloudbench-benchmark/presets/<name>.yaml`, applied with `helm -f`. No `warmupPresets` map and no new template logic: each file is exactly the dial schema `_warmup.tpl` already validates, so there is one way to configure the dial and one place the guards apply.
- **Measurement is staged (human decision, 2026-10-27):** the bootstrap runs and the pilot come first and stop at a reported spread; the repeat count and the full matrix follow from that spread, never from a number chosen in advance.
- **Load is driven through the Workload API** (`/api/workload/start`, `/rate`, `/stop`, `/status`) over a port-forward, at one fixed rate for every run, chosen in the pilot as the highest rate all four runtimes sustain without saturating the slowest.

## Boundaries & Constraints

**Always:** Every number that ships is measured and names the run that produced it — run id, runtime, image digest, CPU limit, offered rate, conditions, UTC timestamps. The raw JSONL from every run is kept, so a threshold change re-applies offline. `internal/warmjudge` stays the only warmed judgement; this story reads its verdicts and never re-derives one. Each preset obeys the dial's own schema and would pass `templates/_warmup.tpl`'s render-time guards and `internal/warmup`'s strict loader unchanged: at least two points per axis, `capacity` in (0, 1], strictly increasing `at`, non-decreasing `capacity`, a last point of exactly 1, and a real `cpu` ramp with at least one point below 1. A `requestTime` ramp ships only where the measurement shows waiting rather than working.

**Never:** No change to the dial's mechanism, schema or guards, to `internal/warmjudge`, to `internal/scaleout`, or to the four ported runtimes. No new metric, no second stage vocabulary, no HTML or charting (Story 8.12's). No preset shipped from a run a human has not reviewed, and no figure carried over from a run whose artifacts were discarded. No change to the chart's defaults: the dial stays off, and every preset is opt-in.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|---|---|---|---|
| Bootstrap run | One pod of runtime R, calibration load, no baseline yet | Steady p95 and served-rate-per-CPU recorded as R's `warmBaseline` with `recordedFrom` naming the run | Figures still drifting at the end → run longer, never average the drift |
| Pilot | A small number of repeats of one scale-out on each runtime | An observed spread per runtime, and from it the repeat count and the overlay tolerance, both recorded | Spread too wide to set a count → report it and stop, do not pick a number |
| Calibration run | Runtime R at its chosen repeat count, fixed rate, serialised | Per-run events + samples JSONL under a run id, and R's measured capacity-against-time curve | A run whose conditions drifted (co-scheduled work, cold image) is discarded and re-run, not kept |
| Preset derivation | R's accepted runs | A dial values file whose ramp points are measured, carrying provenance | A curve that cannot be expressed in the dial's schema is reported, not rounded into one |
| Overlay check | A preset plus the measured curve for its runtime | A comparison artifact per runtime: configured vs measured capacity at each point, deviation, and a pass/fail against the pilot's tolerance | Outside tolerance → recorded as a fail with the deviation; the preset does not ship |
| Dial-on validation | The Go service with its own preset on, one scale-out | The measured Ready-to-warmed gap tracks the configured ramp, and the dial's declared `warm` is overlaid as a marker, never substituted | Declared and measured disagree → the measurement wins and the disagreement is recorded |

</frozen-after-approval>

## Code Map

- `Benchmark/cmd/scaleout-recorder/main.go` -- the instrument, and the only thing that touches the cluster during a run. Flags (`:55-62`): `--thresholds` (required, no defaults anywhere), `--service`, `--duration`, `--interval` (default in `defaultInterval`), `--conditions` (comma-separated, recorded verbatim into every row -- this is where image-cache and node state are declared, since the tool cannot read them), `--output-dir`, `--scale-to` (scales after the pre-scale baseline is recorded), `--kubeconfig`. Do not extend it.
- `Benchmark/internal/warmjudge/warmjudge.go` -- `Thresholds{Window, LatencyEpsilon, RatePerCPUEpsilon, WarmBaseline}` (`:66`), every field mandatory, `UnmarshalStrict` (`:77`), `Baseline{P95LatencyMs, ServedRatePerCPU, RecordedFrom}` (`:55`). `minWarmPodsForMedian = 2` (`:48`) with `AuthorityBaseline`/`AuthorityMedian` (`:37`) is why each runtime needs its own bootstrapped baseline. `warm` latches for the pod's lifetime.
- `Benchmark/internal/scaleout/jsonl.go` -- the two artifacts to read. `SampleRow` (`:100`) carries `seconds_since_start`, `request_count`, `cpu_seconds`, `served_rate`, `cpu_cores`, `served_rate_per_cpu`, `p95_latency_ms`, `stage`, `source`, `conditions`; `EventRow` (`:53`) carries the five pod events plus `authority`, the reference figures and `capacity_factor`. The capacity curve is derived from these; nothing re-judges warm.
- `Benchmark/deploy/helm/cloudbench-benchmark/values.yaml` -- the dial schema a preset must satisfy, documented in the "Warm-up dial" header: `enabled`, `startupDelay`, `startupBurn` (CPU-seconds, ~3 CPU-second ceiling at 250m), `cpu.rampByTime` / `rampByRequests`, `requestTime.*`. `catalog.resources` is 250m/256Mi, `catalog.probes.*` are the fields AD-26's guard reads.
- `Benchmark/deploy/helm/cloudbench-benchmark/templates/_warmup.tpl` -- the render-time guards every preset must pass; a preset that fails one is not shippable. Read the rejection list before writing a ramp.
- `Benchmark/cmd/control-plane/main.go:673-679` -- `/api/workload/start`, `/stop`, `/status`, `/rate`: the load path. The generator targets `frontend`, which calls `catalog` (`cmd/frontend/main.go:215`). Each `set_rate` resets the achieved-rate window (AD-23).
- `Benchmark/cmd/profile-runner/main.go` -- an alternative driver if a run needs staged rates: `--control-plane-addr`, a YAML profile, `--output` results dump. A single fixed rate needs only the Workload API.
- `Benchmark/calibration/README.md` -- the four images, the `--set catalog.image.repository=...` deploy line, the dial-off rule, and the deliberate divergences; `conformance.sh` is the pre-flight check for a runtime before it is measured.
- `Benchmark/internal/controlplane/k8sclient/deploy.go:88` -- `values: map[string]any{}` is hardcoded, so neither the image override nor `warmup.enabled` can go through Lifecycle; calibration is operator-side.
- `_bmad-output/implementation-artifacts/deferred-work.md` -- the `kind load --name` item is **resolved** (2026-10-27); `make load-images-kind` and `make load-calibration-images-kind` now work against the `cloudbench` cluster, which every run depends on.

## Tasks & Acceptance

**Execution:**
- [x] `Benchmark/calibration/run-calibration.sh` -- one scripted run: select the runtime image, wait for rollout, drive the fixed rate through the Workload API, invoke the recorder with the runtime's thresholds and conditions, scale, and write everything under a run id -- so a repeat is a re-run of one command and not a remembered sequence of steps.
- [~] `Benchmark/calibration/thresholds/<runtime>.yaml` -- each runtime's threshold artifact, its `warmBaseline` filled from that runtime's bootstrap run and `recordedFrom` naming it.
- [x] `deploy/helm/cloudbench-benchmark/presets/` -- the configurable surface, landed ahead of the measurements (human decision, 2026-10-27): `off.yaml` (the one preset that needs no measurement) plus `README.md` carrying the schema, the full rejection list, the authoring example as an **uncopyable code block rather than an applicable file**, the provenance a measured preset must carry, and the pilot's JVM constraint. The three measured presets are deliberately absent files rather than estimates.
- [ ] **Stage 1 -- bootstrap:** one run per runtime, single pod under the calibration load, held until p95 and served-rate-per-CPU flatten; the steady figures become that runtime's `warmBaseline`. The recorder demands a thresholds file before it will run at all, so a bootstrap uses an explicitly-unreachable baseline whose verdicts are meaningless by construction and whose raw series is the output.
- [ ] **Stage 2 -- pilot:** a small number of scale-out repeats per runtime; report the observed spread, and derive the repeat count and the overlay tolerance from it. Stop here and hand the spread to the human rather than picking a count.
- [ ] **Stage 3 -- matrix:** the runs at the agreed repeat count, serialised, conditions recorded.
- [ ] `Benchmark/calibration/runs/<run-id>/` -- the retained raw artifacts per run (events and samples JSONL, the conditions, the image digest, the offered rate, the CPU limit).
- [ ] preset files for `off`, `go-like`, `node-like`, `jvm-like` -- measured ramp points only, each carrying the run ids behind it, each passing `_warmup.tpl`'s guards and `internal/warmup`'s loader.
- [ ] overlay/tolerance artifact per runtime -- configured against measured capacity at each point, with the deviation and a verdict against the pilot's tolerance.
- [ ] dial-on validation run on the Go service with `go-like` -- confirm the measured Ready-to-warmed gap tracks the configured ramp and record where the declared `warm` marker falls against it.
- [ ] `Benchmark/calibration/README.md` + `epic-8-context.md` -- the procedure, the presets' provenance and the 250m caveat, so Story 8.9 and 8.12 inherit them.

**Acceptance Criteria:**
- Given a runtime's accepted runs, when a preset is derived from them, then every ramp point is traceable to a recorded figure and the preset names its runs, its CPU limit and its offered rate.
- Given a preset applied to its own runtime with the dial on, when a scale-out is recorded, then the measured Ready-to-warmed gap tracks the configured ramp within the pilot's tolerance, and the dial's declared `warm` is reported as a marker beside the measured verdict, never instead of it.
- Given any preset file, when the chart renders with it, then `_warmup.tpl`'s guards and `internal/warmup`'s strict loader both accept it, and the chart's own defaults are unchanged (dial still off).
- Given the retained artifacts, when the warmed thresholds are changed and re-applied offline, then the verdicts recompute from the raw series with no new cluster run.
- Given `make verify` from `Benchmark/`, when run after this story, then it passes unchanged.

## Implementation Notes

**Stage 0 -- rate selection (pilot, 2026-10-27). Four findings, three of them blocking.**

*The run script's first version set the rate before starting the generator, which silently does nothing.* `set_rate` is rejected with `workload_not_running` while the generator is stopped (`api/workload.go`), so the first rate ladder came back with four identical rungs, all at the previous session's 250 req/s, and looked like four runtimes with identical capacity. `run-calibration.sh` now starts first, asserts the `set_rate` response carries a rate, and then refuses the run if the generator did not reach 95% of the requested rate after the settle period -- a run at an unmet rate is not a run at that rate, and a preset derived from it would name a load that never happened.

*At 250 req/s every runtime's latency falls inside the histogram's first bucket, so p95 carries no signal.* `metricsmw` uses client_golang's default boundaries, whose first is 5ms; with every observation below it, `histogram_quantile` interpolates and every runtime reports exactly p50 2.5ms / p95 4.75ms / p99 4.95ms. Those four identical figures are an artifact of the bucket, not a measurement. This matters beyond rate selection: `warmjudge` judges on p95 **and** served-rate-per-CPU, so at a rate this low the latency half of the judgement is dead and warm detection rests on rate-per-CPU alone. Finer buckets would be an AD-4 change to `internal/metricsmw` and are out of this story's reach.

*Measured capacity at the chart's 250m limit, one pod unless noted:*

| runtime | 250 req/s | 350 req/s | 450 req/s |
|---|---|---|---|
| Go | clean, all latencies in the first bucket | -- | -- |
| Python | clean, first bucket | **clean: p50 4.5ms, p95 9.8ms, p99 72ms, 0 errors -- the lowest rate with a real latency signal** | collapse: 82% errors, served 59.8/s, p95 2088ms |
| Java | warm: fine. 2 warm pods served 200 req/s at p95 21.6ms, 0.1% errors | cold pod cannot reach Ready | -- |

*The blocking finding: a cold JVM cannot start under the calibration load at 250m.* With the chart's own probe timings, a JVM pod started while 350 req/s flowed was killed by its liveness probe -- `/healthz` exceeded the kubelet's default 1s `timeoutSeconds` while the JVM was still JIT-compiling, so the kubelet logged `context deadline exceeded` and then `failed liveness probe, will be restarted`, and the pod never joined the Service's endpoints. Prometheus was innocent: `up{job="catalog"}` was 1 for both pods and the `cloudbench_*` series were present with the right labels; the counters simply showed ~200 requests where 350 req/s should have produced ~24,000, because the pod was never serving. In a quiet cluster the same image reaches Ready in **51s with 0 restarts** ("Started CatalogApplication in 24.4 seconds"), and widening the liveness runway (`initialDelaySeconds` 180, `failureThreshold` 6 -- both reachable through the values Story 8.11 moved into `values.yaml`) stopped the restarts and let a second pod reach Ready in **52s under 350 req/s**. This is the fourth appearance of the startup-step-versus-liveness-probe race this project has hit (epic-2 Finding A, epic-3 Finding A, AD-26's own guard) -- and the first where the cause is a real runtime being genuinely too slow rather than a chart timing being stale. Note that `timeoutSeconds`, the field actually being exceeded, is deliberately unreachable in the chart's closed three-key probe block.

*Consequence:* the frozen decision "all four runtimes keep the chart's 250m CPU / 256Mi" cannot hold as written -- the rate that gives Python a latency signal (350) is above what a cold JVM survives, and the rate a cold JVM survives (~100-200) puts Go, Node and Python back inside the dead first bucket. Raised to the human with the measurements above rather than resolved here, since it decides what every preset means.

**Stage A -- the configurable surface landed (2026-10-27).** Per the human decision to ship the authoring surface before the measurements, this story has landed `presets/off.yaml`, `presets/README.md`, `calibration/run-calibration.sh`, `calibration/thresholds/bootstrap.yaml` and `calibration/thresholds/README.md`. Verified with throwaway in-package tests, since neither check can live in the repo without touching packages this story must not change (both deleted after running):

- **`off.yaml` changes nothing**, which is its whole claim: rendered against the embedded chart it produced **45 of 46 manifests byte-identical** to a default render. The one difference, `fault-daemon-token-secret.yaml`, turned out to be unstable **across two default renders too** -- it carries a per-render generated token -- so it is render nondeterminism and not an effect of the preset. Worth knowing for any future byte-identical chart assertion: that manifest has to be excluded.
- **`bootstrap.yaml` loads, validates and is genuinely inert**: a plainly healthy pod (p95 4.75ms, 250 served-rate-per-CPU) is judged `ready-warming` under authority `supplied-baseline`, never `warm`.
- The first draft of the chart check replaced whole top-level values keys and blew up on AD-26's probe guard (`frontend.probes is not set`). That was the test, not the preset: Helm coalesces values files recursively, so `-f off.yaml` merges `frontend.warmup` without disturbing `frontend.probes`. The corrected check deep-merges, which is what produced the byte-identical result above.

*Still open, and why this story is not done:* no bootstrap or calibration run has been recorded, so `go-like`, `node-like` and `jvm-like` do not exist and CAP-8 is unmet. The rate decision the pilot surfaced is still the human's (per-runtime rates against one shared low rate against a raised CPU limit), and the measurement stages below are untouched.

*Cluster state:* restored to the chart's own configuration after the pilot -- `cloudbench/catalog:dev`, 1 replica, liveness `initialDelaySeconds` 65 / `failureThreshold` 3, readiness `failureThreshold` 3. No bootstrap or calibration run has been recorded yet; `runs/` is empty by design.

## Spec Change Log

## Review Triage Log

## Design Notes

**Why a bootstrap run is a separate step, not a default.** `warmjudge` refuses to invent a baseline, and CAP-8 refuses to invent a preset. Those two rules together mean the first measurement of any runtime cannot be a calibration run — it has nothing to compare against. The bootstrap run is the only run whose output is a *baseline* rather than a curve, and keeping it separate is what stops a cold pod's own figures from becoming the reference it is later judged against.

**Why the dial is validated against the runtime it was derived from.** The overlay's question is "does the dial reproduce the delay this runtime actually has", so `go-like` is checked against Go and `jvm-like` against the JVM. Checking a preset against a different runtime measures nothing but the difference between two runtimes.

## Verification

**Commands:**
- `cd Benchmark && make verify` -- expected: unchanged pass (this story adds no Go code).
- `calibration/conformance.sh <image>` for each runtime before its first run -- expected: the counts Story 8.6 recorded, so a measurement never runs against a runtime that has drifted.
- Render the chart with each preset file -- expected: accepted by `_warmup.tpl`'s guards and `internal/warmup`'s loader; the no-preset render is byte-identical to today's.

**Manual checks:**
- Every run's artifacts exist under its run id with conditions, image digest, offered rate and CPU limit recorded.
- **Human review of the measured curves before any preset is relied on** (this story's done-checkpoint): the curves are plausible per runtime, the spread justifies the repeat count, and the JVM's curve is distinguishable from Python's.
