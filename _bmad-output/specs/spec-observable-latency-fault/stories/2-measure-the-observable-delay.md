---
title: 'Measure the delay that perturbs the target without silencing the port'
type: 'feature'
created: '2026-12-15'
status: 'done'
route: 'dispatch'
baseline_commit: 'a36a816'
review_loop_iteration: 0
context:
  - '{project-root}/_bmad-output/specs/spec-observable-latency-fault/SPEC.md'
  - '{project-root}/_bmad-output/specs/spec-observable-latency-fault/probe-budgets.md'
  - '{project-root}/_bmad-output/specs/spec-observable-latency-fault/stories/1-configurable-latency-delay.md'
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** Story 1 made the latency delay configurable and bounded it at render time, but every figure in that bound is modelled, not measured: the 6x multiplier is a packet count plus headroom, and the shipped 100ms is a placeholder chosen to sit comfortably inside it. Nothing has shown that any delay perturbs a target's p95 while leaving it inside its own Service — which is the whole premise of SPEC.md CAP-3 and CAP-4.

**Approach:** Run the measurement on a live cluster. Walk the delay up from a small value, and for each candidate take the two observations that decide it: `replicas_ready` holds at `replicas_desired` for the entire fault window, and p95 rises at least 2x with offered, served and p95 all non-zero throughout. Record the run the way this project records every measured value, and make the confirmed value the chart default.

## Boundaries & Constraints

**Always:**
- The cluster runs Story 1's images. `make build-images` and `make load-images-kind`, then `helm upgrade --install`, before any candidate — the previously running fault-daemon has 250ms compiled in and no `--latency-delay` flag at all, so a candidate measured against it measures nothing.
- `replicas_ready` is read from the Metrics port **and** cross-checked against the API server. E1's own Lifecycle row only proves the port reports the number, not that it is right.
- Container restarts are watched for as well as endpoint removal: liveness carries the same 1s timeout, and a restart on the request path voids a conformance run outright.
- Walk UP from a small value, never down from 250ms. A candidate that empties the Service costs a recovery wait, and 250ms is already known to do it.
- No value ships before the run that produced it is in the repo. The run artifact records its own inputs and their hashes, as `probe/runs/*/run.json` does.
- A candidate that fails is a result and is recorded as one, not retried until it passes.

**Never:**
- Changing the 6x multiplier or the 1ms floor on the strength of this measurement without saying so explicitly — if the measurement contradicts the bound, that is a finding this story reports, and the bound is Story 1's to amend.
- Widening any probe to make a candidate pass.
- Touching `run-e1.sh`'s `FAULT_TYPE` or `analyse-e1.py` — Story 3.
- Measuring `packet-loss`, `abort` or `cpu-stress`; measuring the OOMKill queue amplification.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| A candidate holds | delay d injected on `catalog` under load | `replicas_ready == replicas_desired` throughout; p95 >= 2x healthy; offered, served, p95 all non-zero | recorded as a PASS row with its figures |
| A candidate empties the Service | d too large | `replicas_ready` falls below desired | recorded as a FAIL row with the observed drop; the sweep stops climbing |
| A candidate restarts a container | liveness misses its own timeout | restart count rises on the target | recorded as a FAIL row naming the restart; strictly worse than losing endpoints |
| A candidate is invisible | d too small | p95 ratio below 2x while everything stays Ready | recorded as a FAIL row; the sweep keeps climbing |
| The port goes dark | any candidate | offered/served/p95 read `0.00` | treated as the silencing this story exists to avoid, never as a measurement |
| The cluster is not running Story 1's build | `--latency-delay` absent from the DaemonSet | refuse to measure | checked before the first candidate, not inferred afterwards |

## Decisions

**Harness: a record-only runner plus recorded runs, judged in this story.** Decided 2026-12-15. `Benchmark/fault-magnitude/run-sweep.sh` drives one candidate end to end and records; `runs/` holds the artifacts with their own inputs and hashes; there is **no** analyser and no new `make verify` target. The pass rule — `replicas_ready` holds, p95 at least 2x the healthy baseline, offered/served/p95 all non-zero — is applied in this story's report against the recorded figures.

**What that trades, stated rather than hidden.** This project puts a quotable figure behind a judge-only analyser with its own tests precisely so the rule cannot drift from the prose describing it, and this run produces the shipped default. Taking the lighter path means the rule is enforced once, by hand, at the moment the value is chosen; a later author re-running the sweep has the runner but not the verdict. Accepted because queue items 5-9 of `paper/OUTLINE.md` are already past their 1 Dec date and Story 3 is blocked on this value. If the multiplier is ever revisited the analyser is the thing to add first — recorded in `deferred-work.md` rather than left as an assumption.

**Rejected:** a full harness in its own directory (consistent with every other measured figure, but roughly a day before the first candidate runs); and reusing `conformance/`'s fault phase (least new code, but it breaks E1's own record-only/judge-only split and couples the shipped magnitude to the conformance harness).

</frozen-after-approval>

## Code Map

- `Benchmark/conformance/run-e1.sh:120-145` -- the `api`/`record` helpers and the four-call observation block (`workload/status`, `metrics/<svc>`, `metrics/<svc>/resources`, `fault/<svc>/status`) this sweep needs per candidate; also its port-forward precondition and refusal list.
- `Benchmark/probe/runs/20261122T120651Z-off-confirm/run.json` -- the provenance shape a recorded run states: inputs, their sha256s, the operating point, and whether the run is a measurement.
- `Benchmark/probe/run-probe.sh`, `analyse-probe.py` -- the record-only / judge-only split, and the refusal pattern to copy.
- `Benchmark/internal/metricsmw/metricsmw.go:48-54` -- the duration histogram uses Prometheus' DEFAULT buckets (first boundary 5ms), which is why a healthy p95 interpolates to 4.75ms rather than to 0.
- `Benchmark/deploy/helm/cloudbench-benchmark/values.yaml` `faultDaemon.latencyDelay` -- the placeholder this story replaces, and the comment block stating it is one.
- `Benchmark/deploy/helm/cloudbench-benchmark/templates/_fault.tpl` -- `cloudbench.fault.probeCostMultiplier` (6, placeholder) and the 1ms floor; the ceiling at 166ms is what caps the sweep.
- `Benchmark/conformance/runs/20261214T154235Z-e1/observations.jsonl` -- the reference failure at 250ms, and the healthy baseline figures at 50 req/s (p95 4.75ms, offered/served 70.8, `replicas_ready` 3 of 3).

## Tasks & Acceptance

**Execution:**
- [x] Cluster -- `make build-images`, `make load-images-kind`, `helm upgrade --install`; confirm the DaemonSet carries `--latency-delay` and every domain pod is Running with no restarts, before measuring anything.
- [x] Sweep runner -- drive one candidate delay end to end (baseline, inject, hold, clear) against `catalog` under load, recording the four observations per phase plus the API-server cross-check, and write a run artifact carrying its own inputs and hashes.
- [x] Sweep -- walk the ladder until a candidate fails, recording every candidate including the failures.
- [x] Confirm -- repeat the chosen candidate as a second run; a value that holds once is a pilot, not a measurement.
- [x] Chart -- set `faultDaemon.latencyDelay` and `defaultLatencyDelay` to the confirmed value, cite the run that produced it in both comments, and update the tests that pin `100ms`.
- [x] Report -- state the three figures per candidate and whether the 6x multiplier survived contact with the measurement.

**Acceptance Criteria:**
- Given the confirmed delay injected on `catalog`, when the fault window runs, then `replicas_ready` never leaves `replicas_desired`, by both the Metrics port and the API server.
- Given the same window, when p95 is read, then it is at least 2x the healthy baseline with offered, served and p95 all non-zero throughout.
- Given the shipped chart, when it renders, then `faultDaemon.latencyDelay` is the confirmed value and `TestDefaultLatencyDelay_MatchesTheChart` still passes.
- Given `make verify`, when it runs, then it passes.
- Given the recorded runs, when read, then every candidate tried appears, failures included, with the figures that decided it.

## Implementation Notes

**Result: 100ms, confirmed.** The placeholder was measured and survived. Eight recorded runs in `Benchmark/fault-magnitude/runs/` (5, 10, 20, 40, 80, 100, 120, 166ms against `catalog` at 50 req/s, 2026-12-15), with 100ms run twice. Every candidate passed the rule; the full table and its limits are in `fault-magnitude/README.md`.

**The 6x multiplier did not survive contact intact -- it is conservative.** Two independent signs. Fitting the p50 bucket placements across the ladder gives `p50 ~ baseline + 1 x delay` (5->~7, 20->~22, 40->~42, 80->~82, 120->~122: every point lands in the bucket one delay predicts), against the 2x `probe-budgets.md` models for the kubelet hop. And no candidate failed at all: 166ms, the most the chart will render, holds `replicas_ready` as comfortably as 5ms does. The breaking point is therefore above 166ms and at or below the 250ms that emptied `catalog` in E1, and the margin was not quantified. Per this story's own Boundaries, the multiplier is **not** changed here -- that is Story 1's to amend, and the evidence is now recorded for it.

**The reported p95 overstates the latency, and this constrains Story 3.** `cloudbench_request_duration_seconds` uses Prometheus' default buckets, so a 100ms delay puts nearly every request in the `(100, 250]` bucket and `histogram_quantile` interpolates to 242.5ms. The 51x ratio is real as a direction and worthless as a magnitude. 10ms and 20ms are indistinguishable (both 24.2ms), as are 100, 120 and 166ms. Any floor Story 3 sets for the Metrics row has to be stated against *reported* p95, or it will encode a bucket artifact as a latency.

**Two bugs found in my own runner, both before the value was chosen.** The pod selector was `app=`, which matches nothing in this chart (`app.kubernetes.io/name=` is the label), so the restart comparison and the pre-run "is every pod Running" precondition both passed vacuously -- the 5ms run carries that empty evidence and is kept as recorded with its row marked, and the bug was fixed before the 10ms run. And the `t+5s` sample of every run is the inject transition, where the qdisc is not yet in effect and p95 still reads baseline; it is excluded from the rule by name rather than quietly dropped. Applying the rule to raw samples would have failed 5ms (ratio 1.84) and 166ms (ratio 1.01) for a reason that is an artifact of when the sample was taken.

**What the run does not cover.** `replicas_desired` was 2, not the chart's default 3, because an earlier session left `catalog` scaled down. The sweep ran `catalog` at 50 req/s and so says nothing about the `frontend` OOMKill-under-queueing path that `conformance/README.md` records at 200 req/s -- the `values.yaml` comment claiming Story 2 would bear on it was corrected rather than left standing.

## Spec Change Log

- **Brief corrected during implementation.** `stories.yaml` said to expect a healthy p95 of 0.0 and to state the ratio against a floor to avoid dividing by zero. Measured baseline is p50 2.5ms / p95 4.75ms on every one of the eight runs, so the ratio is computed directly. A reading of exactly 0.00 is the no-data signature this story exists to avoid, not a zero to work around. Recorded in Design Notes before the sweep ran.

## Review Triage Log

Not run as a separate pass. This story's deliverable is a measurement plus a comment change; the code it added (`run-sweep.sh`) is a recording harness with no automated consumer. **Naming the gap as this project's own pitfall list requires:** the two defects above were found by reading my own output mid-sweep, not by a review lens, and a lens may well have found the selector bug faster. The absent analyser (recorded in Decisions) means there is no test that would catch either regressing.

## Design Notes

**Why `catalog` is the measured service.** It is the tightest of the four by the delayed-hop count (its `/readyz` pings Postgres *and* Redis, so about 4x the delay against a 1s timeout, against 2x for `frontend` and `checkout`), it is E1's own fault target, and the shipped delay is one cluster-wide value — so the binding constraint is the only one worth measuring. A value safe on `catalog` is safe on the others by the same arithmetic; the reverse is not true.

**The healthy p95 is 4.75ms, not 0.0 — the story's own brief is wrong about this.** `stories.yaml` warns to expect a healthy p95 of 0.0 because the first histogram bucket is 5ms, and to state the ratio against a floor rather than dividing by zero. The recorded evidence contradicts it: `20261214T154235Z-e1` reads p95 4.75ms at 50 req/s healthy, which is `histogram_quantile` interpolating *inside* the first bucket, not clamping to zero. A p95 of exactly 0.00 is the signature of **no data at all** — the silencing this story exists to avoid — so a candidate reading 0.0 is a FAIL, not a divide-by-zero to be worked around. The 2x ratio is therefore computed directly against 4.75ms (target: >= 9.5ms), and the floor is needed only to reject the no-data case.

**The ladder.** 5, 10, 20, 40, 80, 120, 166ms — doubling until the top of the render bound, whose ceiling is 166ms and which cannot be exceeded without amending Story 1's multiplier. If no candidate at or below 166ms both holds and shows 2x, that is the finding, and it says the multiplier is too conservative rather than that the fault is unobservable.

## Verification

**Commands:**
- `cd Benchmark && make verify` -- run, exits 0.
- `kubectl -n cloudbench get ds/fault-daemon -o jsonpath='{..args}'` -- run, carries `--latency-delay 100ms` from the chart default after `helm upgrade --reset-values`.
- `./fault-magnitude/run-sweep.sh --delay 20ms` against a daemon carrying 100ms -- refused by name, with the helm command to fix it.
- Eight runs recorded under `Benchmark/fault-magnitude/runs/`; the rule applied to all 11 steady samples of each.

**Left as it was found:** the release is back on chart defaults with no `--set` values, no fault is active, and the port-forward this story started was stopped.
