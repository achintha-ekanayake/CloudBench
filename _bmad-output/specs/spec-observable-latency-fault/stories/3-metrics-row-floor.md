---
title: 'E1 decides the Metrics row on evidence above a stated floor'
type: 'feature'
created: '2026-12-15'
status: 'done'
route: 'dispatch'
baseline_commit: '6928346'
review_loop_iteration: 0
context:
  - '{project-root}/_bmad-output/specs/spec-observable-latency-fault/SPEC.md'
  - '{project-root}/_bmad-output/specs/spec-observable-latency-fault/stories/2-measure-the-observable-delay.md'
  - '{project-root}/Benchmark/fault-magnitude/README.md'
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** `analyse-e1.py`'s `judge_metrics` decides whether `offered` and `served` are independent counters from a strict inequality over one observation per phase. `offered 49.98 / served 50.01` therefore carries the row exactly as a 2x separation would. E1 also defaults its fault to `cpu-stress`, which Story 2's spec records as unobservable, so the row cannot be carried at all today.

**Approach:** Point E1's fault back at `latency`, take the Metrics observation inside the window containing the injection transition (where the served count is short by the queue the fault forms), repeat that transition enough times to average the noise out, and give `judge_metrics` a floor stated by value that the mean deficit must clear. Below the floor the row stays UNPROVEN.

## Boundaries & Constraints

**Always:**
- `FAULT_TYPE` returns to `latency`, with `--fault-type` kept so `cpu-stress` stays reachable.
- The transition observation's position is justified by the queue the fault forms, never by the verdict it produces.
- The floor is a module constant in `analyse-e1.py`, stated **by value**, with a boundary case either side in `test_e1.py`.
- Below the floor the row is UNPROVEN. That is a correct outcome of this story, not a failure of it.
- `check-conformance` stays green in `make verify`.
- The recorded run needs the cluster in its shipped default state: no HPA, autoscaler-owned marker clear, control-plane rolled so its Metadata copy is not stale, every domain service Running with no restarts.
- `run-e1.sh` keeps judging nothing and `analyse-e1.py` keeps touching no cluster.

**Never:**
- Shortening `SETTLE` to reach the transition window. That knob also moves the baseline the Fault row's p95 ratio is read against; coupling the two rows through one knob was rejected during elicitation.
- Claiming the row proves two independent counters. A windowed deficit is equally consistent with one counter sampled with lag.
- Changing the shipped `faultDaemon.latencyDelay`, the 6x multiplier or the 1ms floor.
- Raising E1's offered rate to buy signal — measured not to work (see Decisions).

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| Mean deficit clears the floor | 5 transition samples averaging above it | Metrics row PASS, carried by the faulted phase | evidence records every cycle, the mean and the floor |
| Mean deficit below the floor | a real but weak separation | row UNPROVEN with the mean and the floor named | not a crash, not a FAIL |
| Deficit is noise of the other sign | mean at or below zero | row UNPROVEN | the "agreement is not evidence" note still applies |
| The fault silences the scrape | offered and served both 0.0 | row UNPROVEN, existing note names the cause | unchanged from today |
| A cycle is missing its transition sample | fewer than 5 recorded | row UNPROVEN naming how many were found | never averages over what is there and calls it 5 |
| `cpu-stress` is selected | `--fault-type cpu-stress` | still runs; row goes UNPROVEN as today | the floor does not change that path |

</frozen-after-approval>

## Decisions

**Five inject/clear cycles at the unchanged 50 req/s, with the transition deficit averaged.** Decided 2026-12-15 against measured data.

**Raising the offered rate was tried and rejected on evidence.** The brief's derivation (`rate x delay / window`) gives a 0.50 req/s signal at E1's 50 req/s with the shipped 100ms, and Story 2's runs show the two counters differing by up to 0.80 req/s with no fault at all. Raising the rate looked like the fix and is not: a run at 150 req/s (`fault-magnitude/runs/20261215T114806Z-catalog-100ms`) put steady-state noise at 0.93 stdev against 0.37 at 50 req/s, moving SNR only from 1.36 to 1.62. The noise is **scrape misalignment**, whose rate-difference contribution is `rate x misalignment / window` — it scales with rate exactly as the signal does, so SNR is about `delay / misalignment` and the offered rate cancels. That run also settles the OOMKill question in passing: at 150 req/s with 100ms, no domain service restarted.

**Averaging works because the noise is zero-mean** (measured -0.009 over 90 steady samples) while the deficit is systematic. Five cycles put the noise on the mean at `0.367 / sqrt(5) = 0.16` req/s.

**The floor sits between the two scales, not on one of them.** The signal scale sets a ceiling the floor must stay under (`50 x 0.1 / 10 = 0.50` req/s); the noise scale sets a level it must stay over. **0.33 req/s** — two noise-sigma on the mean of five — is the value. Stated consequences, from the measured noise: a run with no real separation clears it about 2% of the time, and a run with the full predicted signal clears it about 85% of the time. Both beat today's strict inequality, which a noise-only run clears about half the time.

**Rejected:** a floor at three sigma (0.49 req/s) — it sits on top of the predicted signal, so a true-signal run would pass by coin flip; and twenty cycles, which would separate the two scales properly but makes an E1 run far longer than the evidence is worth.

## Code Map

- `Benchmark/conformance/run-e1.sh:63` -- `FAULT_TYPE` default; `:268-285` -- the fault phase to restructure into cycles.
- `Benchmark/conformance/analyse-e1.py:263-305` -- `judge_metrics`, the strict inequality, and the two notes to keep.
- `Benchmark/conformance/test_e1.py` -- the suite `check-conformance` runs; boundary cases go here.
- `Benchmark/internal/controlplane/metricsquery/metricsquery.go:32-44` -- `window = "10s"`, pinned by `TestWindow_Is10Seconds`; `:245-254` -- the two `rate()` queries the deficit comes from.
- `Benchmark/fault-magnitude/README.md` -- the noise and signal figures this story's floor is derived from.

## Tasks & Acceptance

- [x] `run-e1.sh`: `FAULT_TYPE` back to `latency`, `--fault-type` kept; fault phase becomes five inject/clear cycles, each recording a transition observation inside the window containing the injection.
- [x] `analyse-e1.py`: floor as a by-value module constant with its derivation; `judge_metrics` averages the recorded transition deficits, requires at least five, and leaves the row UNPROVEN below the floor; both notes kept, the bounded-evidence one added.
- [x] `test_e1.py`: a case either side of the floor, plus a too-few-cycles case.
- [x] A recorded E1 run on a default cluster, with its T1.
- [x] Report what T1 shows, including an UNPROVEN Metrics row if that is the outcome.

**Acceptance Criteria:**
- Given a run whose mean transition deficit clears the floor, when analysed, then the Metrics row PASSes and its evidence names every cycle, the mean and the floor.
- Given a run whose mean is below the floor, when analysed, then the row is UNPROVEN and names the mean and the floor.
- Given fewer than five transition samples, when analysed, then the row is UNPROVEN and says how many were found.
- Given `make verify`, when run, then it passes with `check-conformance` green.

## Implementation Notes

**T1 shows five PASS rows and `is_measurement: true`.** Run `conformance/runs/20261215T120027Z-e1`. The Metrics row is carried by a mean transition deficit of **0.520 req/s over five cycles** against the 0.33 floor — between the floor and the 0.50 req/s a real queue is predicted to form, which is the outcome the derivation predicted. The Fault row reads p95 4.75 -> 242.50 -> 4.75 ms with `replicas_ready` at 3 of 3 throughout. CAP-5 closes.

**Three defects found while building this, two of them mine.**

*The T1 Metrics evidence cell rendered empty.* `t1_markdown` still looked for the `pairs` key that `judge_metrics` had stopped writing. Every other row rendered, so the table looked complete — the first judged run shipped a blank cell in the one column CAP-5 asks to be legible. Fixed to carry the mean, the cycle count and the floor, with a test that asserts the cell is non-empty for all three outcomes.

*The log disagreed with the artifact.* `say "transition: $(api GET ...)"` made a *second* API call rather than printing the recorded sample, so the console reported a 0.40 req/s deficit for a cycle the record puts at 0.60. I read the console figures first and reported a mean of 0.48 before checking the record's 0.520. Now sampled once and both recorded and printed.

*A test that asserted a boundary it could not reach.* `test_the_floor_is_exclusive_at_the_value_itself` built five cycles with a 0.33 deficit and asserted UNPROVEN. 0.33 is not representable in binary and the deficit is computed as `offered - served`, so the fixture actually produced 0.3299999999999983 — already below the floor, identical under `<` and `<=`, and killing no mutation. Deleted and replaced with a comment in both files saying why the exact-equality case is not pinned. Found by mutation testing, not by reading.

**A regression the review would have had to catch.** Moving the judge onto the cycle observations made a run whose fault silenced the scrape *pass* the Metrics row: the blank was in the settled `fault_injected` sample, which the new judge no longer reads, while the fixture's cycles still carried healthy deficits. The judge now treats a cycle reading 0.0/0.0 as no channel rather than as a zero deficit, and refuses to let the remaining cycles carry the row.

**A note corrected rather than preserved.** The blank-channel note recommended switching to `cpu-stress`. That advice is false — `cpu-stress` is measured not to move p95 at all — so the note now names the real remedy (a delay small enough to keep pods Ready) and says why the old recommendation is gone. The test that pinned the word `cpu-stress` was changed deliberately, which is recorded here because changing a test to match code is normally the wrong move.

**Mutation testing.** Floor to 0.10 kills 4 subtests, to 0.60 kills 7, `METRICS_MIN_CYCLES` to 1 kills 2. An earlier run of this appeared to show a clean restore failing; that was a stale `__pycache__` of the mutated module, not a result.

## Spec Change Log

- **The floor's derivation changed from the brief's.** `stories.yaml` says to derive it from `rate x delay` over the 10s window. That quantity is the *signal*, and a floor set to it cannot be cleared by it. The floor is derived from the measured noise instead and checked to sit below the signal. Both numbers are stated in the constant's comment.
- **The brief's single transition observation became five.** Driven by measurement, not preference: the deficit at E1's operating point is 0.50 req/s against noise reaching 0.80.
- **Raising the offered rate was proposed, approved, measured and withdrawn.** It was my recommendation and it was wrong: noise is scrape misalignment and scales with rate exactly as the signal does, so SNR moved only 1.36 -> 1.62 for a 3x rate. Recorded because the run that refuted it (`fault-magnitude/runs/20261215T114806Z-catalog-100ms`) is also the one that shows no OOMKill at 150 req/s with 100ms.

## Review Triage Log

Not run as a separate pass — flagged here as this project's pitfall list requires, and it is the second story in a row to skip it. The three defects above were found by mutation testing and by reading output against the artifact; the blank-cell one shipped in a judged run before being caught.

## Design Notes

**Why the cycles are 8s in and 15s apart.** The transition sample has to land inside the 10s window containing the injection but after the qdisc is in effect: all eight `fault-magnitude` runs show p95 still at baseline 5s after inject. 8s is inside the window and past that. The 15s recovery between cycles lets the window flush the faulted requests so each cycle's transition starts from a clean baseline rather than the previous one's tail.

**Why `SETTLE` was not touched.** It also moves the baseline the Fault row's p95 ratio is read against; coupling the two rows through one knob was rejected during elicitation. The cycles are additional, and the settled inject/clear the Fault row reads still runs after them at the full `SETTLE`.

## Verification

**Commands:**
- `cd Benchmark && make verify` -- exits 0, `check-conformance` green (58 tests).
- `python3 -I analyse-e1.py runs/20261215T120027Z-e1` -- five PASS rows, `is_measurement: True`.
- Mutation testing of the two constants and of the `<=` comparison.

**Cluster, left as found:** chart defaults with no `--set` values, no fault active, workload stopped, `catalog` scaled back to 2, every domain service Running at zero restarts, and the port-forward this story started stopped. The domain deployments were rolled once before the run, because `run-e1.sh` correctly refused a stale restart count carried over from a machine resume hours earlier.
