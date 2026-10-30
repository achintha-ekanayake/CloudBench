---
title: 'Trace replay check'
type: 'feature'
created: '2026-10-30'
status: 'in-progress'
route: 'dispatch'
baseline_commit: '602a8ed271b59638b7a100b11a1206fdfb8c00fa'
review_loop_iteration: 0
context:
  - '{project-root}/_bmad-output/specs/spec-autoscaler-readiness/SPEC.md'
  - '{project-root}/_bmad-output/implementation-artifacts/epic-8-context.md'
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** Nobody knows whether `cmd/profile-runner` and `set_rate` can replay a trace of thousands of short stages in real time (SPEC.md CAP-9). The pieces exist and nothing has ever run a long trace end to end -- while two floors are already documented as biting exactly this case (`cmd/profile-runner/main.go:97-126`): a stage shorter than `1/rate` fires nothing, and a stage shorter than the generator's 100ms wake period may never take effect at all, with the artifact still recording it as if it ran at its own rate.

**Approach:** Run the check rather than build a feature. Replay a synthetic trace against a live cluster and report CAP-9's three figures -- stage timing error, how quickly each rate change takes effect, and the achieved-rate series -- then fix only what fails. Build nothing if it holds.

**Decided at planning (2026-10-30), not open:**
- **The check reports; the human judges.** No pass threshold is invented here. The run reports CAP-9's three figures with the conditions each was measured under, and pass or fail is a human call afterwards -- the same handling Story 8.7's figures got, and the only one consistent with "no invented numbers". The story's own deliverable is therefore the recorded measurement, not a verdict.
- **The trace is mixed, with deliberate sub-floor controls.** Stage durations and rates span the plausible range, and some stages sit below each documented floor *on purpose*, as controls. A uniform grid at the floor would test throughput only and leave the floors invisible in the data; this shape is the one that both exercises the reporting rules and shows the floors in the result. Every stage carries its floor status, so no figure from an unreliable stage is ever quoted as sound.
- **Rate-change latency is measured from the per-pod served-rate series, never from `achieved_rate`.** `workloadgen.AchievedRate()` is `firedCount / (now - windowStart)` with `windowStart` reset on every `SetRate`, so it is a cumulative average since the change: noisy at first and converging with stage length, which cannot separate an instant switch from a 90ms one. This epic has already withdrawn one claim to exactly that error (Story 8.7's "cleanest run", a cumulative-average spread that converges with run length). The signal is instead `cmd/scaleout-recorder` run alongside the replay: its sample rows carry the **raw** `request_count` per pod per tick, so consecutive rows difference into a rate at the scrape interval's resolution without trusting the windowed `served_rate`. **No new sampler and no generator change** -- which is what keeps this a check. The figure's resolution is the scrape interval and is stated with it.
- **The generator gets no new code unless the run shows a failure.** That is the story's framing, not a scope reduction: `set_rate`'s accepted range, open-loop pacing (AD-23) and the achieved-rate window's semantics all stay exactly as they are unless the replay proves one of them broken.

## Boundaries & Constraints

**Always:** Open-loop pacing and `set_rate`'s accepted range stay exactly as they are (AD-23). Every figure is measured and none is invented; a threshold that decides pass or fail is derived from the data or declared by the operator, never chosen here. The trace states, per stage, whether it sits below either documented floor, so a figure from an unreliable stage is never quoted as if it were sound.

**Never:** No new tunable. No narrowing of what `set_rate` accepts, and no cap on it. No seeded arrival process (out of scope for this spec). No change to the 10s metrics window (AD-15) or to any metric name, label or unit (AD-4). No second definition of achieved rate -- there is one, in `workloadgen`, and this check reads it rather than restating it.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|---|---|---|---|
| The trace holds | thousands of stages, each at or above both floors | Replays end to end; per-stage timing error, rate-change latency and the achieved-rate series are reported; nothing is built | N/A |
| A stage is below the wake-period floor | stage duration < 100ms | Reported as unreliable rather than quoted: the generator may have run the previous stage's rate while the artifact records this stage's | The run proceeds; the figure is excluded from any pass judgement |
| A stage is below `1/rate` | e.g. 1 req/s held for 500ms | Reported as firing nothing, with its own row distinguishable from a stage that fired and missed | Never counted as a rate the generator failed to reach |
| Timing error accumulates | stage end times drift from the configured schedule | The drift series is reported against elapsed time, so a constant per-stage cost is distinguishable from a compounding one | A shortfall is made visible, not smoothed |
| The replay cannot complete | the control plane refuses or the run is interrupted mid-trace | The stages that did execute are still reported, with the stopping point named | Partial results are valid up to their last stage |

</frozen-after-approval>

## Code Map

- `Benchmark/cmd/profile-runner/main.go` -- the runner under test. `generatorWakePeriod` (`:103`) and `warnShortStages` (`:127`) are the two documented floors and already warn per stage; `stageResult` (`:638`) is the results artifact, and it already carries `configured_rate`, `achieved_rate`, `start_time`, `end_time`, `source_file` and `source_entry` -- so **stage timing error and the achieved-rate series are derivable from what it writes today**, and only the rate-change-latency figure has no source. `runStages` (`:688`) is the execution loop and where a stage's `achieved_rate` is read.
- `Benchmark/internal/controlplane/workloadgen/workloadgen.go` -- `AchievedRate` with `firedCount`/`windowStart`/`windowEnd` (`:154-170`) and the reset inside `Start` (`:258`) and `SetRate`. This is the mechanism the third Open Question turns on; read its doc comment before proposing any measurement of rate-change latency.
- `Benchmark/internal/controlplane/api/workload.go` -- `GET /api/workload/status` (`target_rate`, `achieved_rate`, `state`) and `POST /api/workload/rate`'s pointer-field decode, which distinguishes a missing `rate` from a zero one. The runner drives both; the check must not change either contract.
- `Benchmark/internal/scaleout/sampler.go` -- `NewCluster`, the `Cluster` interface and the pod-proxy scrape, if the third question resolves toward an external per-pod signal. Reuse it; do not write a second sampler (AD-24's reasoning, and Story 8.9's precedent).
- `Benchmark/calibration/check-run.py` -- the served-load rule and its measured 0.5 floor, as the precedent for judging "did the request path actually carry this?" from per-pod series rather than from the generator's self-report (Story 8.7, Finding 24b).
- `_bmad-output/implementation-artifacts/epic-7-retro-2026-10-22.md` -- items 47 and 51 are this story's prehistory: the floors were documented and the runner's hygiene pass landed because of them. Read before claiming anything about the runner is unvalidated.

## Tasks & Acceptance

**Execution:**
- [x] `Benchmark/trace-replay/gen-trace.py` (new) -- emit the mixed trace deterministically as profile YAML plus a manifest recording, per stage, its index, configured rate, configured duration and which floors it sits below. Mirrors `calibration/`'s shape (python tools, a README holding the contract, a `runs/` tree for retained artifacts) because that is the structure this repo already reads.
- [x] `Benchmark/trace-replay/analyse-run.py` (new) -- join the manifest, `cmd/profile-runner`'s results artifact and `cmd/scaleout-recorder`'s sample JSONL into CAP-9's three figures: stage timing error from `start_time`/`end_time` against the configured schedule, the achieved-rate series from the artifact's `achieved_rate`, and rate-change latency from consecutive per-pod `request_count` differences. Quote no figure from a sub-floor stage without saying so.
- [x] `Benchmark/trace-replay/test_trace_replay.py` (new) + a `check-trace-replay` target wired into `make verify` -- stdlib `unittest` golden tests over both tools, the way `make check-calibration` covers `calibration/`'s analysis tools. The tools decide what the run means, so they are the part that must be tested.
- [x] `Benchmark/trace-replay/README.md` (new) -- the contract: how a trace is generated, how a run is taken (the replay and the recorder run concurrently, and why), what each figure means, and the two floors with their consequences.
- [x] One live replay run, with the profile, manifest, results artifact and sample JSONL retained together under `Benchmark/trace-replay/runs/<stamp>/`, the way `calibration/runs/` retains a run.
- [x] Fixes for whatever the run shows to be broken, and nothing else -- scope unknown until it runs, which is the story's framing. If nothing fails, the production tree is untouched.
- [x] Record the outcome where a later story can cite it: the three figures, their conditions and resolution, the floor status of the stages behind them, and `epic-8-context.md`'s CAP-9 line updated to say whether CAP-9 holds.

**Acceptance Criteria:**
- Given the replay completes, when the three figures are reported, then each states the conditions and the resolution it was measured at, and names any sub-floor stage behind it.
- Given a stage below the wake-period floor, when the report quotes it, then it is marked unreliable rather than counted as a rate the generator failed to reach -- and the control stages prove the reporting rule fires.
- Given rate-change latency, then it is derived from per-pod `request_count` differences and never from `achieved_rate`, and the artifact's own `achieved_rate` is reported beside it as the generator's self-report rather than as the measurement.
- Given nothing fails, then `git diff` touches no file under `Benchmark/cmd/` or `Benchmark/internal/`, and the story's deliverable is the recorded run.
- Given something fails, then `set_rate`'s accepted range and open-loop pacing are unchanged (AD-23), and the fix names the figure that exposed it.

## Implementation Notes

Shipped 2026-10-30. `make verify` passes (build, vet, `gofmt -l`, `go test ./...`, `check-calibration`, and the new `check-trace-replay`), and the 44 `trace-replay` golden tests pass. **Provenance worth stating:** the implementation agent stalled on a stream watchdog before filing a report, so everything below was verified from the tree rather than taken from its account -- `make verify`, the Python suite and a re-run of `analyse-run.py` over the retained run, which reproduced the figures.

**What landed.** `Benchmark/trace-replay/` with `gen-trace.py` (deterministic trace plus a per-stage manifest), `analyse-run.py` (the three figures), `run-replay.sh` (replay and recorder concurrently), `test_trace_replay.py`, a README holding the contract, `thresholds-inert.yaml` (a sentinel, since the recorder requires a threshold artifact but the warmed judgement is irrelevant here), and one retained run under `runs/20261030T180710Z-trace-replay`. Production code changed in exactly one place, for the defect below.

**CAP-9's answer, and the one defect.** The trace replays end to end -- 2,000 of 2,000 stages -- and the figures are recorded in `epic-8-context.md` rather than repeated here. The check earned its keep by finding a **third floor**: `SetRate` resets `windowStart` immediately while the pacing loop only notices the new interval on its next wake-up, so the first request of a stage is not due until `1/rate + wakePeriod(previous rate)` and a stage clearing both *documented* floors can still fire nothing. Measured: 100 stages tripped it, 51 reporting `achieved_rate` 0; 3 were in an otherwise-sound band and 2 of those fired nothing. `cmd/profile-runner` now warns, which required mirroring `workloadgen.wakePeriod`'s clamp by value -- the same duplication-by-value the file's existing `generatorWakePeriod` already carries, because this binary is a pure client of the documented HTTP contract and imports no control-plane internals. That duplication is a divergence risk and is called out here rather than hidden.

**Two things checked rather than assumed.**

- **The served-load denominator excludes stages that cannot fire.** `expected_requests` is zero for a sub-`1/rate` stage, so the 336 stages that fire nothing by design never count against the ratio -- which is what makes the retained run's 0.945 a real reading rather than an artifact of the trace's own shape. Had it included them, the figure would have been meaningless.
- **Figure 3's "upper bound" framing is implemented, not just intended.** `all_brackets_open_below` is computed in the summary and the prose arm says "UPPER BOUND, not a point estimate" with the bounds and the 0-to-bound caveat. This was the one point the stalled agent was mid-thought on, and the code already had it.

**Observed, not acted on: the recorder's cadence slipped.** `--interval 250ms` was requested and the median derivable tick gap came out at **0.400s**, which is what sets figure 3's resolution. `analyse-run.py` correctly uses the *observed* gap rather than the configured one, so no figure overstates its precision -- but the slip itself is unexplained and bounds how finely any rate change can ever be timed by this path. Logged to `deferred-work.md`.

**Not done here.** The pass/fail verdict on the three figures, which the frozen decisions deliberately leave to the human: the tool reports and declares no threshold. A second replay would also be needed before any figure is quoted as repeatable -- the retained run is n=1, and this epic's own history (Story 8.7's withdrawn single-rep readings) is the argument for saying so.

## Spec Change Log

## Review Triage Log

## Verification

**Commands:**
- `make verify` (from `Benchmark/`) -- expected: pass. Required even if no production code changes, since the check may add tooling.

**Manual checks (live cluster, after `make build-images` and `make load-images-kind`):**
- The replay runs end to end against a deployed benchmark with the generator driving real traffic, and the retained artifact's stage count matches the trace's.
- Spot-check two stages by hand against the artifact: one comfortably above both floors, one deliberately below the wake period, and confirm the report characterises each as the matrix requires.
