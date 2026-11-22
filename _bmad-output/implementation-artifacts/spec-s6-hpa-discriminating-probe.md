---
title: 'Section 6 discriminating probe: HPA at warm-up off vs jvm-like'
type: 'feature'
created: '2026-11-22'
status: 'ready-for-dev'
route: 'dispatch'
review_loop_iteration: 0
context: ['{project-root}/paper/OUTLINE.md', '{project-root}/Benchmark/calibration/README.md']
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** Paper 1's §6 claims a consumer's behaviour changes measurably with the
benchmark's *declared* startup dynamics — the one figure (F4) with no measured evidence
behind it, on a 1 Dec deadline. The HPA chart support exists but has never met a cluster,
and nothing drives an arm, records it, or extracts the numbers.

**Approach:** A `Benchmark/probe/` harness, modelled on `calibration/run-calibration.sh`,
running one arm × one repeat: apply a warm-up preset, assert the HPA exists, set the
autoscaler-owned marker, drive one *declared* load profile through `cmd/profile-runner`,
record with `cmd/scaleout-recorder` (no `--scale-to` — the HPA owns `replicas`), write a
provenance `run.json`, reset the episode. A Python tool aggregates ≥3 repeats per arm into
F4's data.

**Decision 1 — the operating point (2026-11-22).** A warm `catalog` pod at the calibrated
200 req/s uses ~22–28 m of its 250 m request (9–11 %), request == limit, so an HPA on CPU has
no operating point there. The probe offers **~400 req/s** at **CPU target 20 %**,
**`minReplicas: 2`**, **`maxReplicas: 3`**: two pods read ≈57 m ≈23 % and fire, three read
≈38 m ≈15 % and settle. Keeps 250 m and the 2→3 regime, so `warmjudge` stays under
`AuthorityMedian`, and `minReplicas: 2` guarantees the two warm reference pods. The presets
are calibrated at 200 req/s, so the dial runs outside its calibrated rate — §8 states that,
and a pilot must show the generator *and the backend* hold 400 req/s before the matrix.

**Decision 2 — what F4 measures (2026-11-22).** Headline: violation of the SLO the
application declares — `files/metadata.yaml` gives `catalog` `latency_p99_ms: 150,
error_rate_max: 0.01` — so the threshold comes from the Metadata interface and §6 stays a
claim about the contract. Beside it: **served-rate shortfall**, seconds where aggregate
served rate is below offered by more than an epsilon, immune to the bucket limitation. Warm
p95 is ~4.75 ms, inside the first default histogram bucket, so latency has signal only while
the dial throttles; state that.

## Boundaries & Constraints

**Always:** the HPA is an *instrument*, not a subject — nothing ranks autoscalers and
`docs/00-locked-definition-v3.md` stays at v3; the autoscaler-owned marker is set for every
run; arms differ **only** by preset file (same profile, rate, HPA settings, probe runway,
image digest; serialised, one node); the dial goes on `catalog` only; ≥2 pods warm before the
first scale so the newcomer is judged under `AuthorityMedian` (Finding 5); `make verify`
green with the new tool's stdlib-`unittest` golden tests wired in beside `check-calibration`.

**Never:** no KEDA, predictive/RL scaler or 27-run matrix (paper 2, Decision B3); no edits to
the shipped presets, `calibration/thresholds/*` or `calibration/runs/`; no control-plane code
reading HPA objects, no new endpoint, no metric renamed (AD-1, AD-4, AD-16), chart HPA stays
off by default; no second warm or SLO verdict rule — `internal/warmjudge` is the only one
(AD-24).

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Behavior |
|---|---|---|
| Arm runs clean | HPA enabled, ≥2 warm pods, profile achieved | samples + events + `run.json`; HPA-driven scale recorded with the newcomer's gap |
| Rate not achieved | achieved < 0.95 × offered after settle | refuse before recording — not a run at that rate |
| <2 warm pods at first scale | one pod warm when the HPA scales | refuse, naming the `AuthorityBaseline` confound |
| HPA absent | `hpa.enabled=false` or no object for `catalog` | refuse before load — the instrument is missing |
| Restart inside the window | restart count rises | refuse as a measurement; keep artifacts as evidence |
| HPA never scales | CPU stayed under target all run | record and flag in `run.json` — a datum, not an error |
| Reset refused | marker left by the previous repeat | clear marker, reset, re-set; die if reset still refuses |

</frozen-after-approval>

## Code Map

- `Benchmark/calibration/run-calibration.sh` -- the model: arg validation, image/probe patch, warm ladder, achieved-rate and restart refusals, `run.json`. Reuse the shape, drop its `kubectl scale`.
- `Benchmark/cmd/scaleout-recorder/main.go:61` -- `--scale-to` optional and documents the HPA case; omit it. `--seed-prewindow-warm true` makes pre-scale pods the reference.
- `Benchmark/cmd/profile-runner/main.go` -- drives a declared profile through the Workload API, dumps configured-vs-achieved per stage.
- `Benchmark/cmd/control-plane/main.go:228` -- `lifecycle autoscaler-owned`, `lifecycle reset` (refused while the marker is set).
- `Benchmark/deploy/helm/.../values.yaml` `autoscaling.hpa` (feature branch) -- bounds and target required, not defaulted; `services: []` while enabled is a render error.
- `Benchmark/deploy/helm/.../presets/{off,jvm-like}.yaml` -- the two arms.
- `Benchmark/internal/warmjudge/warmjudge.go:55` -- `MinWarmPodsForMedian = 2`.
- `Benchmark/calibration/thresholds/go.yaml` -- window 60 s, `warmSustainedFor` 30 s, baseline at 200 req/s per pod. The arm's thresholds file.
- `Benchmark/calibration/check-run.py`, `test_calibration.py` -- admission-rule and golden-test pattern.
- `Benchmark/cmd/scaleout-report/main.go` -- offline HTML timeline; F4's visual starts here.
- `Benchmark/Makefile:101` -- `verify` already includes `check-trace-replay`; add the probe's check the same way.

## Tasks & Acceptance

**Execution:**
- [ ] Merge `development` into `feature/autoscaler-experiment-harness` (1 ahead, 18 behind), then `make verify` -- the branch predates the round-recovery and floor-pinning work every figure rests on.
- [ ] `Benchmark/probe/profiles/discriminating-probe.yaml` -- the one declared profile both arms get: warm ladder, then the ~400 req/s measurement hold, as named stages.
- [ ] `Benchmark/probe/run-probe.sh` -- one arm × one repeat, with every refusal in the matrix.
- [ ] `Benchmark/probe/analyse-probe.py` -- per run: declared-SLO violation time, served-rate shortfall, Ready-to-warmed gap; per arm: the aggregate F4 quotes, naming any excluded repeat.
- [ ] `Benchmark/probe/test_probe.py` -- golden tests over fixtures: one boundary case per refusal, plus an arm where the HPA never scaled.
- [ ] `Benchmark/Makefile` -- add `check-probe` to `verify`.
- [ ] `Benchmark/probe/README.md` -- what a probe run is, the settings it was read under, the refusals, the instrument-not-subject guard.
- [ ] Pilot one cell live, confirming ~400 req/s is actually achieved -- the go/no-go Schedule A never reached.
- [ ] Run the matrix: 2 arms × ≥3 repeats, serialised, episode reset between repeats; then analyse.

**Acceptance Criteria:**
- Given both arms and ≥3 repeats each, when `analyse-probe.py` runs over the matrix, then it reports per-arm declared-SLO violation time, served-rate shortfall and Ready-to-warmed gap with each run's provenance, naming any repeat it excluded and why.
- Given the two arms, when their `run.json` files are compared, then profile, offered rate, HPA settings and image digest are identical, so the gap difference is attributable to the preset alone.
- Given a probe run, when an operator calls `scale()`, then it is refused `409 autoscaler_owned` while the HPA's own writes continue.
- Given the pilot cell, when the measurement stage is held, then achieved ≥ 0.95 × offered with no restarts in the window; otherwise the matrix does not start.
- Given `make verify` from `Benchmark/`, when it runs, then it is green including `check-probe`.

## Implementation Notes

## Spec Change Log

## Review Triage Log

## Design Notes

- **`profile-runner`, not an inline rate ladder:** a declared profile file is the only form of "both arms were offered the same load" that an artifact can carry and a reader can re-run, and it already dumps configured-vs-achieved per stage.
- **HPA `behavior` set explicitly and recorded:** unset, Kubernetes' 300 s scale-down stabilisation silently dominates a short run (`values.yaml` says so). §6 reads the scale-*up* path.
- **Arm duration follows the measurement:** `jvm-like` encodes a 377.1 s climb and `run-calibration.sh` uses 15 m for java scale runs; the `off` arm takes the same wall clock so the arms are not also a duration comparison.

## Verification

**Commands:**
- `cd Benchmark && make verify` -- green, `check-probe` included; `make test-race` -- green.
- `helm template deploy/helm/cloudbench-benchmark -f deploy/helm/cloudbench-benchmark/presets/jvm-like.yaml --set autoscaling.hpa.enabled=true --set 'autoscaling.hpa.services[0]=catalog' --set autoscaling.hpa.maxReplicas=3 --set autoscaling.hpa.targetCPUUtilizationPercentage=20` -- renders one HPA for `catalog`; refuses a null bound or target.
- `python3 -I probe/analyse-probe.py <run-dir>` -- per-run figures, or a named refusal.

**Manual check:** one pilot cell — the HPA scales 2→3, the generator holds ~400 req/s, the newcomer is judged `median-warm-pod`, and the recording outlasts the climb.
