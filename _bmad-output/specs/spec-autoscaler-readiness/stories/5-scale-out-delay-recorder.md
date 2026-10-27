---
title: 'G3 scale-out delay recorder'
type: 'feature'
created: '2026-10-27'
status: 'done'
route: 'dispatch'
baseline_commit: '2cf802ba94db4c601ca80a40f3d21700a2c903c3'
review_loop_iteration: 0
context:
  - '{project-root}/_bmad-output/specs/spec-autoscaler-readiness/SPEC.md'
  - '{project-root}/_bmad-output/implementation-artifacts/epic-8-context.md'
  - '{project-root}/_bmad-output/planning-artifacts/architecture/architecture-CloudBench-2026-09-15/ARCHITECTURE-SPINE.md'
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** Nothing records when a new pod becomes usable capacity (SPEC.md CAP-3). Story 8.4 gave pods a dial that makes them start slow and a *declared* `warm` marker, but AD-24 makes measurement the sole authority on warm and nothing measures it; Story 8.1 gave per-pod rates but no per-pod latency or CPU and no event timeline. So scale-out delay cannot be measured, and Stories 8.7 and 8.9 have no instrument to build on.

**Approach:** A new operator CLI records, per pod, when it was created, scheduled, had containers started, became Ready and became **warmed**, writing one JSONL row per pod per event plus a raw per-pod sample series, under operator-declared condition names. The warmed judgement lives in its own importable package — **one implementation**, shared with Story 8.9 (CAP-4), reading one threshold artifact — judging a pod on its own p95 latency and served-rate-per-CPU against the median warm pod, falling back to a **supplied warm baseline** whenever fewer than two pods are warm, and latching `warm` for the pod's lifetime.

**Decided at planning (2026-10-27), not open:**
- **Samples come from a direct per-pod scrape** through the apiserver pod-proxy (`pods/<pod>:<port>/proxy/metrics`), parsed with `expfmt`. Prometheus and metrics-server are **not** in this path: the allowlist drops `process_cpu_seconds_total`, Prometheus scrapes at 5s and metrics-server resolves at ~15s, so neither reaches CAP-3's per-second rows nor CPU fine enough for served-rate-per-CPU to move during a short ramp. A direct scrape also works against one pod of any runtime with no Prometheus at all — what Story 8.7's calibration needs.
- **Observe by default; `--scale-to` may drive the scale** for calibration runs only. Being refused while the autoscaler-owned flag is set (Story 8.8, shipped 2026-10-27 as 409 `autoscaler_owned`) is expected and documented, not a defect.
- **The HTML report is not in this story** — split at the scope gate into its own `deferred-work.md` entry. This story ends at the JSONL files.

## Boundaries & Constraints

**Always:** Pod events use AD-24's four-stage vocabulary (`pending`, `starting`, `ready-warming`, `warm`) in a field named `stage`, read from `internal/warmup`'s exported constants rather than re-spelled, with `pending` and `starting` from the Kubernetes API. Every row carries `source` — `measured` here, against the dial's `declared` — so the two can never be confused. `warm` is **latched** per pod: once measured warm, a noisy sample can never un-warm it. Thresholds (epsilon, window) and the warm baseline have **no defaults** and come only from the threshold artifact; the tool refuses to run without one and ships no measured values (Story 8.7 supplies those). The raw series is written before any judgement is applied and carries both seconds since start and request count, so any threshold re-applies offline from the file alone. The judgement is importable from `internal/` through the same entry point Story 8.9 will call — never duplicated. The tool works against a **single pod of any runtime**: it depends on the `cloudbench_*` names and `process_cpu_seconds_total`, never on a service having more than one pod.

**Never:** No node provisioning measurement (pod-level only). No change to any metric name, label or unit (AD-4, AD-15), no health label on any response (AD-16) — this story only reads. No new control-plane endpoint: a CLI, like `cmd/profile-runner`. No HTML, charting or report rendering. No watch or informer. No invented tuning figure. The dial's declared `warm` is never substituted for the measurement — only recorded beside it.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| Scale-out recorded | Service at N pods under fixed load, scaled to N+k | One event row per pod per stage with condition names, plus the sample series; new pods reach `warm`, `source: measured` | N/A |
| Single-pod calibration | One pod of a ported runtime, no other warm pod | Judgement uses the supplied baseline; the record names which authority it used | N/A |
| No baseline, <2 warm pods | Artifact omits the baseline | Refuse before recording starts, naming the missing field | Exit non-zero, no partial JSONL |
| Artifact missing/malformed | Absent file, unknown key, absent epsilon/window | Reject at load, naming the first offending field | Exit non-zero before any cluster call |
| Pod unscrapable | A pod's proxy scrape fails or times out mid-run | Sample recorded as missing, run continues; a pod cannot be judged warm from a gap | Row carries the error; exit zero |
| Noisy sample after warm | A warmed pod's p95 degrades under load | Stays `warm`; the sample is still written to the raw series | N/A |
| Pod never warms | Duration elapses with a pod still `ready-warming` | Recorded as `ready-warming` at exit with the reason | Exit zero — a finding, not a tool failure |
| `--scale-to` under the autoscaler-owned flag | Autoscaler-owned flag set | Scale refused; the run stops at its baseline tick and no measurement proceeds | Exit non-zero, naming the refusal |

</frozen-after-approval>

## Code Map

- `internal/warmup/warmup.go` -- `StagePending`/`StageStarting`/`StageReadyWarming`/`StageWarm`, `SourceDeclared` (`:96-112`) are **exported for this story**; read the spellings, never re-declare. `stageLine` (`:894`) is unexported, so a parser needs its own struct with the same JSON tags (`ts`, `service`, `pod`, `stage`, `source`, `capacity_factor`, `detail`). Don't change.
- `internal/metricsmw/metricsmw.go` -- `promauto` into the default registry served by `promhttp.Handler()` (`:103`), so every pod's `/metrics` carries `process_cpu_seconds_total` beside `cloudbench_requests_served_total` and `cloudbench_request_duration_seconds_bucket`. Those three are the whole sample source. Don't change.
- `internal/controlplane/k8sclient/client.go` -- `LoadConfig` (`:16`) / `NewClient` (`:33`) is the kubeconfig seam; `lifecycle.go:17` has `Namespace = "cloudbench"`. Scrape via the same clientset (`CoreV1().Pods(ns).ProxyGet`) — no second HTTP client, no new dependency.
- `internal/controlplane/k8sclient/resourceusage.go` -- reuse `resourceUsageLabelSelector` (`:43`, `app.kubernetes.io/name=<service>`) for pod discovery. Do **not** reuse `GetResourceUsageWith` (`:69`): it sums across pods and reads metrics-server, both wrong here.
- **Pod event times are retroactive, so polling suffices** -- and is required: the module has **no watch or informer anywhere** (zero hits). `metadata.creationTimestamp`=created, `conditions[PodScheduled].lastTransitionTime`=scheduled, `containerStatuses[].state.running.startedAt`=started, `conditions[Ready].lastTransitionTime`=Ready. No existing file reads any of these. **All four are 1-second granularity** (`metav1.Time` → RFC3339 seconds) — state that in the record rather than implying precision the API cannot give.
- `cmd/profile-runner/main.go` -- the precedent for this tool's shape: `run(args) error`, `flag.NewFlagSet(name, flag.ContinueOnError)`, **string flags only** (`:149-180`; no `flag.Bool`/`Duration`/`Float64` exists module-wide), `fs.NArg() > 0` rejection, `signal.NotifyContext` before slow work (`:184`), validate-everything-client-side-before-any-call (`:190-200`). `loadProfile` (`:402`) is the module's **only** `yaml.UnmarshalStrict` user (`:413`), with `validateProfile` (`:426`) a separate pass naming the first offender and helpers `validatePositiveRate` (`:516`)/`parsePositiveDuration` (`:523`) taking a `field` name — copy this split for the threshold artifact. `writeResultsArtifact` (`:669`) **no-ops on an empty result**; `defaultResultsPath` (`:271`) is the UTC-timestamped filename pattern.
- `internal/controlplane/k8sclient/scale.go` -- `Scale` (`:36`)/`ScaleWith` (`:65`) is what `--scale-to` calls; it takes the lifecycle lock and already returns the AD-13 409 envelope that Story 8.8 went on to reuse as `autoscaler_owned`.
- `go.mod` -- `prometheus/common` is already **direct**, so `expfmt` adds no module requirement.
- `Makefile` -- `verify` (`:50`) = `build vet fmt-check test`; `test` (`:68`) never passes `-short`; `test-race` (`:75`) exists. The ticker-driven sampler is the `-race` case AGENTS.md names.

## Tasks & Acceptance

**Execution:**
- [x] `internal/warmjudge/warmjudge.go` -- **new**: threshold-artifact structs, strict `Load` + separate `Validate` per `profile-runner`'s split, and the one judgement entry point (p95 and served-rate-per-CPU vs the median warm pod, supplied-baseline fallback below two warm pods, per-pod latch). In `internal/` and free of CLI concerns because Story 8.9 calls this same entry point — AD-24's "exactly one implementation" is structural.
- [x] `internal/scaleout/sampler.go` -- **new**: pod-proxy scrape + `expfmt` parse, yielding per-pod served count, histogram buckets and `process_cpu_seconds_total` per tick, behind an interface so the recorder is testable without a cluster.
- [x] `internal/scaleout/recorder.go` -- **new**: poll pods for the four event times, sample on a ticker through that interface, feed each sample to `warmjudge`, emit rows through an injected writer. Injected clock; the recorder must not know where samples came from.
- [x] `internal/scaleout/jsonl.go` -- **new**: the two row types and their writers, one JSON object per line, flushed as the run proceeds so an interrupted run still leaves a readable file. Stage spellings from `internal/warmup`; `source` is `measured`.
- [x] `cmd/scaleout-recorder/main.go` -- **new binary**: `run(args) error`, string flags only — `--thresholds` (required), `--service`, `--conditions` (recorded verbatim into every row), `--duration`, `--output-dir`, optional `--scale-to` — all validated before any cluster call, `signal.NotifyContext` first.
- [x] `internal/warmjudge/warmjudge_test.go` -- the matrix's judgement rows against a fake clock: median-of-warm-pods, sub-two-pod fallback, missing baseline rejected, the latch holding through a degraded sample, strict load/validate rejections naming the first offender.
- [x] `internal/scaleout/recorder_test.go` -- event rows from fabricated pod states (1-second-granularity timestamps, an unscrapable pod, a pod that never warms), the sample rows' seconds-since-start and request count, and a concurrent sampling case under `-race`.
- [x] Live check on a kind cluster -- with the dial on for `catalog`, scale it under fixed load; confirm the measured Ready-to-warmed gap tracks the configured ramp and the dial's declared `warm` lands beside the measured one. Record the result (or the skip) in Implementation Notes.

**Acceptance Criteria:**
- Given a service under fixed load scaled from N to N+k with a valid threshold artifact, when a run completes, then the event file holds one row per pod per stage carrying the operator's condition names and AD-24's exact stage spellings, and the sample file alone suffices to re-derive every warmed verdict offline at a different epsilon.
- Given the dial enabled with a known ramp, when the run records a fresh pod, then the measured Ready-to-warmed gap moves with that ramp and the dial's `declared` marker appears beside the `measured` verdict without replacing it.

## Implementation Notes

**Two files the Code Map did not anticipate.** `internal/scaleout/declared.go` reads the dial's own stage lines from pod logs, and `cmd/scaleout-recorder/main_test.go` covers the CLI's validation ordering. The first exists because acceptance criterion 2 requires the dial's declared marker beside the measured verdict, and nothing in the task list owned reading it; the Code Map had listed `stageLine`'s JSON tags precisely so a parser could be written against them, but no task said to write one. Caught by grepping for forward-pointing markers before closing the story (the AGENTS.md pitfall), which surfaced `warmup.go:708` naming Story 8.5 as the consumer that defines the parser-facing field set.

**Settled as that consumer, and the directing artifact updated.** The six fields `stageLine` already carries (`ts`, `service`, `pod`, `stage`, `source`, `capacity_factor`) are everything this recorder needs. The structured sub-detail `deferred-work.md` proposed (startup delay, per-knob ramp bounds, points crossed) is **not** needed here: this story records the declared transition as a point in time, while overlaying the dial's *configured curve* is Story 8.7's, which supplies that curve. The ledger entry was amended rather than left asserting 8.5 would settle it; its second half (a `warm` line can lag its ramp when traffic stops short of convergence, with no convergence value in the line to correct it) stays open and is now load-bearing, since this story does record that line at the dial's own timestamp.

**AD-24's open item is closed, and not the way it assumed.** The spine said per-pod served-rate-per-CPU had no data path and named `resourceusage.go`'s summing as the obstacle. `resourceusage.go` is deliberately untouched: metrics-server resolves at ~15s, far too coarse for served-rate-per-CPU to move during a short ramp. The path is a direct per-pod scrape through the apiserver's pod-proxy, reading `process_cpu_seconds_total` from client_golang's default process collector, which `promhttp.Handler()` already serves. Prometheus cannot supply it at all — the chart's allowlist keeps only the three `cloudbench_*` series. Per-pod p95 also needed a new path, because `metricsquery.quantileQuery` sums by `(le)` and drops the pod label by construction.

**Two defects the tests caught before a cluster could.**
- `&expfmt.TextParser{}` panics. `TextParser.scheme` defaults to `model.UnsetValidation` and `expfmt` panics with "Invalid name validation scheme requested: unset" on the first metric name it reads, so every live scrape would have crashed the tool. The constructor `expfmt.NewTextParser(model.UTF8Validation)` is required; the zero value compiles and is wrong.
- The baseline tick wrote no sample row. The row was only written once a verdict existed, so a pod's first readable tick — the left edge of every window — was dropped, and the raw series could not be re-judged offline from its own start. Every tick now writes its raw counters with the API-derived stage as the default, which is what "written before any judgement is applied" has to mean.

**One test expectation was wrong, not the code.** A p95 over a window whose 100 observations all land in the (5ms, 10ms] bucket is 9.75ms, not 10ms: `histogram_quantile` interpolates rank 95 of 100 linearly across the bucket. The code matched Prometheus; the fixture did not.

**Live check on the kind cluster: RUN, passed (2026-10-27, cluster `kind-cloudbench`, `catalog`).** Three runs, with the generator at 300 req/s offered.
- **Per-pod rate cross-validates.** The recorder read 300.08 req/s served for the single catalog pod against the generator's self-reported 299.76 achieved — the independent confirmation Story 8.1's per-pod path otherwise lacks. CPU came out at 0.08 cores, p95 at 4.75ms, served-rate-per-CPU ~3751.
- **Undialled scale-out (1→2 via `--scale-to`).** The fresh pod's own timeline: created −0.95s, scheduled −0.95s, containers-started +0.05s, Ready +2.05s, measured warm +4.01s. The established pod was recorded separately and correctly.
- **Dialled scale-out (1→2, `cpu.rampByTime [{0s, 0.1}, {30s, 1.0}]`).** The fresh pod declared `ready-warming` at +0.67s and declared `warm` at +30.67s — exactly the configured 30s ramp — and both declared rows were recorded beside the measured ones, distinguished by `source` alone, with neither replacing the other.
- **The measured gap tracks the ramp, proven offline from the sample file alone.** In the live run the measured warm fired at +11.01s, well before the declared +30.67s, because the run's threshold artifact carried a deliberately provisional baseline (50ms / 200 rate-per-CPU) far looser than a real warm pod. Re-judging *the recorded sample file* through `internal/warmjudge` at a realistic baseline (5ms / 3700, ε 0.25) moved the fresh pod's measured warm to **+27.00s** against the configured 30s ramp, while the established pod stayed at +1.00s. That is acceptance criterion 2 satisfied, and it simultaneously demonstrates the offline re-derivation AC 1 requires: nothing but the sample file was used. It is also the clearest argument for why no baseline ships with this tool — the same recording yields +11s or +27s depending entirely on figures that must come from a measured run (Story 8.7).
- **Pre-existing pods report negative `seconds_since_start`.** Correct and intended: a pod created before the run began has a negative run-relative position, and for a scale-out's new pods the figure is positive. The one-second truncation of `creationTimestamp` can also place a pod created *during* the run's first second slightly before t0, which is exactly what `timestamp_resolution_seconds: 1` exists to disclose.
- **A fidelity gap the live run exposed.** The dial writes RFC3339 with nanoseconds (`2026-10-27T02:56:23.11673098Z`); the declared-line tests had only ever used whole seconds. `declaredAt` handles both, and there are now tests pinning the nanosecond form and its placement on the run clock.
- **Cluster restored.** The warm-up ConfigMap was deleted, the Deployment's volume, mount and `--warmup-config` arg removed, and `catalog` is back at 1 replica on its original arg list and pod-template hash, with the generator stopped. One self-inflicted detour on the way: the first cleanup patch removed arg indices by position and deleted `--postgres-user cloudbench` instead of the warmup flag, crash-looping the pod until the full arg list was restored by replacement rather than by index.
- **Build tooling:** `make load-images-kind` cannot reach this cluster (`kind load` with no `--name` targets a cluster called `kind`; this one is `cloudbench`). Worked around by hand and logged in `deferred-work.md` rather than fixed here.

**Review round (append-only, after the blind-hunter pass).** Fourteen findings, two rejected, the rest patched — see the Review Triage Log for every verdict and its evidence. Two were reproduced by test before being fixed and are the ones worth carrying forward: the warmed judgement let an **idle latched-warm pod drag the median to zero**, so a cold pod was judged warm against a reference rate of 0 (one admission rule, `comparable`, is now applied in both places that must agree), and `Run` **panicked on a non-positive `Interval`** — AGENTS.md's named ticker pitfall, reachable by any caller but the CLI, which Story 8.9 will be. The patches also renamed two events: a pod that never warms is now `never-warmed` rather than a `warmed` row with a `ready-warming` stage, and the dial's declared `ready-warming` line is `dial-started` rather than being filed under `ready` beside the pod's unrelated Ready condition. Both renames postdate the live-run figures recorded above, which used the old names; the measurements themselves are unaffected.

**One finding rejected with a correction to this record rather than to the code.** The task list above promises "a concurrent sampling case under `-race`" and that box is checked. The recorder samples **sequentially** — one goroutine, one pod at a time — so there is no concurrent sampling to exercise; the task's wording described something the design deliberately does not do. What the suite actually covers under `-race` is the concurrency that exists: `Run`'s `select` over its ticker and `ctx.Done()`, driven by four goroutines racing `cancel()`, plus a mid-tick cancellation path. Stated here rather than quietly left as a checked box that overstates what was delivered.

**A live regression run after the patches** (same cluster, generator at 250 req/s) confirmed the patched binary still reads real exposition: 250.007 req/s measured against the generator's 249.87 achieved, p95 4.75ms, all five events present and no spurious rows. That mattered because the patch made `parseScrape` require all three metric names, which could have rejected the real histogram family had its name been wrong.

**Verification run.** From `Benchmark/`: `make verify` passes (`go build ./...`, `go vet ./...`, `gofmt -l .` silent, `go test ./...`), and `go test -race ./internal/scaleout/... ./internal/warmjudge/... ./cmd/scaleout-recorder/...` passes with no race reported. `go vet` initially flagged a `lostcancel` in the cancellation test, which was fixed rather than suppressed. No existing test needed changing: this story only adds packages and reads from the existing ones.

## Spec Change Log

- **2026-10-27 (step-02 planning):** three gate decisions, recorded in the frozen Intent above and not to be re-litigated. **KEEP, do not re-derive:** `values.yaml:504-507`'s allowlist keeps only the three `cloudbench_*` series, so Prometheus never ingests `process_cpu_seconds_total`; `metricsquery.quantileQuery` (`:235`) is per-service by construction (sums by `(le)`, drops the pod label); `resourceusage.go` sums CPU across pods; `promhttp.Handler()` serves the default registry so `process_cpu_seconds_total` is already on every pod; `prometheus/common` is already a direct dependency. The scope gate split off the **HTML report** (full spec ~4,000 tokens against the 1,600 ceiling — the same gate that split 8.11 out of 8.4), logged in `deferred-work.md` with its settled constraints, including that its dial-overlay view belongs to Story 8.7 per CAP-3 and `epic-8-context.md`.


- **2026-10-27 (implementation, human-approved amendment to the frozen I/O Matrix):** the `--scale-to`-under-8.8's-flag row said "Scale refused with the existing 409 envelope; the run does not start" and "Exit non-zero, naming the flag". Both halves were reworded with the human's approval at the matrix audit, for two reasons implementation settled. First, the recorder deliberately takes one **baseline tick before** calling `Scale`, because scaling first loses the new pod's `created` and `scheduled` events -- the measurement's whole subject -- so a refusal necessarily arrives after that tick rather than before the run begins. Second, Story 8.8 did not exist yet, so neither its flag nor its 409 envelope could be asserted here (it shipped on 2026-10-27; the fixtures in `internal/scaleout/recorder_test.go` were updated then to carry the real `autoscaler_owned` envelope in place of a placeholder `conflict` code, which is the only change that landed against this story afterwards); the row now names the behaviour this story actually owns (the refusal propagates, the run stops, the exit is non-zero and names it), which `TestRecorder_RefusedScaleEndsTheRun` covers. **Rejected alternatives, recorded so they are not revisited:** deleting the output files on that path (discards a tick an operator may want to inspect) and scaling before recording starts (satisfies the old wording literally but defeats the measurement).

## Review Triage Log

One layer ran (blind-hunter); it filed 14 findings against a 151 kB diff. Every finding has a row. Verdicts are this session's, after verifying each claim at its cited location; the reviewer assigned none.

| # | Finding | Verdict | Evidence | Route |
|---|---|---|---|---|
| 1 | Never-warmed pod written as `event: "warmed"`, distinguished only by stage and prose | `medium` | Confirmed in `finish()`. A consumer filtering `event=="warmed" && source=="measured"` -- the obvious query, and Story 8.12's -- counts never-warmed pods as warmed. `TestRecorder_PodThatNeverWarmsIsRecordedAtExit` had pinned the mislabelled shape. | patch (grouped with 6) |
| 2 | That exit row carries no authority or reference figures | `low` | Confirmed. Not rejected as low despite the sample file holding the figures: a developer meets this on every run with an un-warmed pod, which is the headline output, so the first rejection condition fails. | patch |
| 3 | `reference()` lets an idle latched-warm pod poison the median | `high` | **Reproduced by test before fixing.** `isWarm` refused `ServedRatePerCPU <= 0` but `reference()` applied no such filter, so two idle warm pods pulled the median rate to 0 and a cold pod at rate-per-CPU 50 was judged `warm` against reference rate 0. Silently understates the Ready-to-warmed gap -- the one number this story produces. | patch |
| 4 | `Recorder` never validates `Interval`/`Window`; ticker panics | `medium` | **Reproduced by test:** `Run` with `Interval: 0` panicked with "non-positive interval for NewTicker". Only the CLI stood between that and a panic, and Story 8.9 constructs this machinery from its own path. A zero `Window` fails silently instead -- no verdict ever finds an in-window predecessor. Exactly AGENTS.md's named "ticker panic on an unguarded duration" pitfall. | patch |
| 5 | Cancellation arriving during `Tick` loses the whole close-out | `medium` | Confirmed by reading: cancellation only reached the bottom `select`, so a mid-tick interrupt returned an error from `Tick` and `finish()` never ran -- contradicting `Run`'s own doc. `fakeCluster.Pods` ignored its context, which is why no test caught it. | patch |
| 6 | Declared non-warm lines collapsed onto `EventReady`; a second is dropped | `medium` | Confirmed, and visible in this story's own live output: the dial's `ready-warming` line was filed as `event: "ready"` alongside the pod's Ready condition at a different instant, inviting a comparison between unrelated moments. | patch (grouped with 1) |
| 7 | `DeclaredLine.Capacity` parsed, asserted in a test, then dropped at the row boundary | `medium` | Confirmed: `EventRow` had no field for it. It is the only machine-readable number on the dial's lines, `declared.go`'s own doc claimed the six fields were all that was needed, and Story 8.12's capacity-curve view is the named consumer -- dropping it would have meant re-recording every run. | patch |
| 8 | `Logs` passes empty `PodLogOptions`: fails on multi-container pods, unbounded read, error swallowed | `medium` | Confirmed. The apiserver requires a container name once a pod has more than one container, while `podState`'s own logic already reasons about sidecars; today's single-container catalog is why the live run worked. No `TailLines` meant pulling a whole log to find two lines, and `recordDeclaredMarkers` swallowed the failure with a bare `continue`. | patch |
| 9 | Cumulative counters differenced with no reset guard | `medium` | Confirmed by reading `derive`. A container restart mid-run yields negative `served_rate`/`cpu_cores` written into the artifact and a non-monotonic bucket walk. Not hypothetical -- this story's own cleanup crash-looped the pod. | patch |
| 10 | Missing `process_cpu_seconds_total` parses as zero CPU, making every pod permanently ready-warming with no stated cause | `medium` | Confirmed: only `cloudbench_requests_served_total` was absence-checked. Precisely the failure Story 8.6's ported runtimes would hit, against a story whose Always clause promises it "works against a single pod of any runtime". The duplicate lookup noted in the same finding shares this root cause. | patch |
| 11 | Sentinel convention inconsistent and undocumented; `omitempty` drops a legitimate `0.0` reference | `medium` | Confirmed: `P95LatencyMs` used `-1` while the three other derived fields were left at `0`, making a measured zero indistinguishable from an underivable value in the one file whose whole purpose is offline re-derivation. | patch |
| 12 | `history`/`emitted` never pruned; `finish()` invents never-warmed rows for deleted pods | `medium` | Confirmed. Beyond the leak, a scale-down mid-run produced a false never-warmed finding for a pod nobody was waiting on, and no event recorded the disappearance at all. | patch |
| 13a/b | `--scale-to` re-loads the kubeconfig and builds a second clientset; the production hook is exercised by no test | `medium` | Confirmed: `k8sclient.Scale` takes a path, contradicting `NewCluster`'s "exactly once" comment, and every test injected its own `AfterFirstTick` so the real closure ran nowhere. | patch |
| 13c | Task list promised "a concurrent sampling case under `-race`"; only a cancellation race exists | `low` | Claim is accurate. The recorder samples sequentially by design, so there is no concurrent sampling to test -- the task's wording described something the design does not do. Rejected per the rule against findings whose fix is to edit this build's spec; recorded in Implementation Notes instead so the `[x]` is not left overstating what was delivered. | rejected (noted) |
| 13d | `--interval`/`--kubeconfig` appear in no story artifact | `low` | Confirmed; folded into 14d's documentation fix rather than tracked separately. | patch (grouped with 14d) |
| 14a | `sprint-status.yaml` says `in-progress` while the spec says `in-review` | `false` | The divergence is the workflow's own design: step-03 syncs `in-progress`, the spec moves to `in-review` for the review pass, and completion reconciles both. Nothing is left inconsistent at rest, so the bad outcome does not occur. | rejected |
| 14b | The ledger entry for the HTML report double-tracks what the same diff schedules as Story 8.12, with no cross-reference | `low` | Confirmed, and a real process hazard: `bmad-loop-sweep` triages open ledger entries and would bundle it again as if unscheduled. | patch |
| 14c | That entry scopes "the five views" including the overlay, while `epics.md`/`stories.yaml` give 8.12 four and place the overlay with 8.7 | `medium` | Confirmed -- two artifacts written in this same diff disagreeing about what 8.12 owns, which is the exact pitfall AGENTS.md names about directing artifacts. | patch |
| 14d | New binary and its required threshold schema documented nowhere user-facing | `medium` | Confirmed: `cmd/profile-runner`, the precedent this tool consciously copies, appears in `README.md`, `ARCHITECTURE.md` and `docs/06-concept-map.md`; the YAML an operator must hand-write existed only in Go doc comments and a frozen story spec. Not deferred as out of scope: the intent does not exclude documenting the thing it asks for. | patch |

**Routing outcome.** No `intent_gap` and no `bad_spec` entries, so no loopback; `review_loop_iteration` stays 0. Two findings rejected (14a on its refutation, 13c as a spec-edit fix, noted instead). Everything else was patched in place, with regression tests added for findings 1, 2, 3, 4, 5, 9, 10, 12, 13a/b and the multi-container log path. `make verify` and `-race` pass after the patches, and a live regression run against the kind cluster confirmed the patched binary still reads real exposition correctly (250.007 req/s measured against the generator's 249.87 achieved).

## Design Notes

**Why the judgement is its own package.** CAP-3 and CAP-4 both need it, and SPEC.md makes "exactly one implementation shared with CAP-4 reading one threshold artifact" a requirement. A judgement in `cmd/` would force Story 8.9 to shell out or copy the rule — and a copied warmed rule is the defect this spec can least afford, since both copies would look right while disagreeing at the margin. `internal/warmjudge` is also the natural home for the artifact's schema, so thresholds and the code applying them cannot drift.

**Why polling beats a watch.** All four event times live *on the pod object* with their own `lastTransitionTime`, so a late poll still reads the correct historical instant and loses no event. A watch would add the module's first informer, its resync and reconnect handling, and a dropped-event failure mode, to recover timestamps the object already carries. Polling's cost is resolution on *when the tool noticed*, which no row reports.

**Why `warm` latches.** Served-rate-per-CPU and p95 both move with offered load, so a warmed pod under a spike can transiently read worse than the median. Without the latch the timeline would show pods oscillating, and the Ready-to-warmed gap — the number this story exists to produce — would depend on which sample landed last.

**Shape of the threshold artifact** (values illustrative; no preset ships here):

```yaml
window: 10s                 # how much of the series each verdict reads
latencyEpsilon: 0.15        # fraction above the warm p95 still counted warm
ratePerCPUEpsilon: 0.15     # fraction below the warm rate-per-CPU still counted warm
warmBaseline:               # mandatory: governs whenever <2 pods are warm
  p95LatencyMs: 12.0
  servedRatePerCPU: 40.0
  recordedFrom: "run-2026-10-27-catalog-go"
```

## Verification

**Commands:**
- `cd Benchmark && make verify` -- expected: all pass, `gofmt -l` prints nothing.
- `cd Benchmark && go test -race ./internal/scaleout/... ./internal/warmjudge/...` -- expected: pass, no race.

**Manual checks (if no CLI):**
- On a kind cluster: `make build-images && make load-images-kind`, deploy with `catalog.warmup.enabled=true`, start load, run the recorder, scale `catalog`, read the two JSONL files. No live cluster is available in every session; record if skipped.
