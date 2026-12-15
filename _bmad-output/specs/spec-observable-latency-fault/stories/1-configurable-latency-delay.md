---
title: 'Configurable latency delay, held at render time against the probe budget'
type: 'feature'
created: '2026-12-15'
status: 'done'
route: 'dispatch'
baseline_commit: '84e4f5f6d99bb818ce4d982710d04822768a160e'
review_loop_iteration: 0
context:
  - '{project-root}/_bmad-output/specs/spec-observable-latency-fault/SPEC.md'
  - '{project-root}/_bmad-output/specs/spec-observable-latency-fault/probe-budgets.md'
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** AD-14 specifies `latency` as a *configurable* delay, but `cmd/fault-daemon/main.go:76` compiles one magnitude in (`latencyDelay = "250ms"`) and nothing holds it against the probe that decides whether a faulted pod keeps serving. E1 run `20261214T154235Z-e1` is the cost: `replicas_ready` 0 of 3, `offered_rate` and `served_throughput` both `0.00`, T1's Metrics row UNPROVEN and the whole run `is_measurement: false`.

**Approach:** Make the delay a chart value feeding a fault-daemon flag, and add a render-time guard that refuses a delay whose per-probe cost would breach a faultable service's own probe timeout — the chart fails rather than the cluster. The delay's shipped *value* is Story 2's output; this story lands a documented placeholder.

## Boundaries & Constraints

**Always:**
- The guard is a NEW named template. It MUST NOT reuse `cloudbench.warmup.probeBudget`: that computes a startup deadline (`initialDelay + (failureThreshold-1) × period`, 12s for catalog), a different quantity from the per-probe timeout a steady-state fault is bounded by. Read `probe-budgets.md` first.
- Bound against readiness AND liveness per service, tighter wins — a delayed `/healthz` restarts the container, and E1 refuses any run showing a restart on the request path.
- Compute per service even though every budget is 1s today, so a future configurable `timeoutSeconds` stays a one-line edit.
- Never widen a probe to buy fault room. `values.yaml` states that rule for the startup burn; it binds identically here.
- No value ships before the run that produced it is recorded. The placeholder is labelled as such in `values.yaml`, the template and this spec.
- AD-13's `inject` request schema and the daemon's `applyRequest` wire (`container_id` + `fault_type`) are unchanged.

**Never:**
- Per-injection fault magnitude; a magnitude for `packet-loss` or `abort`; any change to `cpu-stress`.
- Picking the shipped delay — Story 2 measures it. Touching `run-e1.sh`'s `FAULT_TYPE` or `analyse-e1.py`'s floor — Story 3.
- Making `timeoutSeconds` configurable, or widening `probes:` beyond its closed three-key set.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| Shipped default renders | `faultDaemon.latencyDelay` unset | DaemonSet carries `--latency-delay 100ms`; every faultable service passes (600ms modelled against a 1s timeout) | N/A |
| Breaching delay | `latencyDelay=250ms` (the value measurement already refuted) | Render fails | `fail` names the service, the probe that bound it, the delay, the per-probe cost it implies, the timeout it breaches, and the file holding the guard |
| The bound's boundary | `latencyDelay=166ms`, then `167ms` | 166ms renders (996ms); 167ms fails (1002ms) | Message quotes the arithmetic that rejected it |
| A faultable service the guard cannot read | `orders.probes` overridden away, a scalar, or missing a probe | Render fails by name | Message names the service and the block, rather than rendering empty probe fields the API server rejects later |
| Malformed delay | `latencyDelay: 250` / `"fast"` / `-10ms` | Render fails by name | Message says what spelling is accepted and why |
| Daemon given a bad flag directly | `--latency-delay garbage` | Process exits before serving | Startup error, never a `tc` call with an unparseable argument |

## Decisions

**The per-probe cost multiplier is 6×, one figure for all four services, and it is a placeholder.** Decided 2026-12-15. `probe-budgets.md` counts 2 delayed packets on the kubelet↔pod path and calls `2 × d` a floor; it is only a floor because a readiness handler's own egress round trips also pay the delay. Delayed hops per service, counted from code: frontend `2d` (static `/healthz`, no `/readyz`), checkout `2d` (NATS status is an in-memory read), orders `3d` (Postgres), catalog `4d` (Postgres *and* Redis, `cmd/catalog/main.go:238`). 6× sits above catalog's counted 4 with headroom for a cold pool re-dial or queueing, and it over-rejects for frontend and checkout — the safe direction. It MUST refuse 250ms, the one delay measurement has already refuted (`20261214T154235Z-e1`: 4 × 250ms lands exactly on catalog's 1s timeout, and all 3 pods left the Service). Rejected: 4× (admits the boundary the measured run crossed, no margin); per-service 2/2/3/4 (four figures a chart cannot verify, three unmeasured, silently invalidated by a change to any readiness handler); a chart value (a safety bound an operator can dial away).

**The multiplier is a stated constant in the guard, not a value.** Its figure, its derivation and its placeholder status are written where the guard is, and Story 2 replaces it with the measured one.

**The placeholder delay is 100ms.** Agent's call, recorded: a 600ms modelled cost against a 1s timeout, and ~21× the 4.75ms healthy p95 the measured run records, so it is visible in the channel the fault exists to perturb. It is a placeholder and labelled one everywhere it appears — Story 2 measures what ships.

</frozen-after-approval>

## Code Map

- `Benchmark/cmd/fault-daemon/main.go:76` -- `latencyDelay` const to remove; `run()` (line 117) holds the `flag.NewFlagSet` block to add `--latency-delay` to, and `checkRequiredHostTools` is the precedent for a fail-fast startup check.
- `Benchmark/cmd/fault-daemon/faultexec.go:58` -- `applyFault`'s `faultLatency` case, the only reader of the const. `faultActionFunc` (`handlers.go:39`) is `func(ctx, pid, faultType) error` — keep that seam; supply the delay by constructing the function in `run()`, not by widening the wire.
- `Benchmark/cmd/fault-daemon/{faultexec,main}_test.go` -- existing call sites of `applyFault`; `packetLossPercent` and the abort path stay untouched.
- `Benchmark/internal/controlplane/faultinject/faultinject.go:77-84` -- comment asserting the magnitude is fixed and daemon-owned; the second half stays true, the first does not.
- `deploy/helm/cloudbench-benchmark/templates/_warmup.tpl` -- the idioms to mirror: `cloudbench.warmup.probeInt` (per-field type/whole/min checks), `cloudbench.warmup.seconds` (duration→seconds; its messages are warm-up specific), `validateBurn` (tighter-of-two selection and the shape of a refusal message). Do not call `probeBudget`.
- `deploy/helm/cloudbench-benchmark/templates/fault-daemon-daemonset.yaml` -- existing `args` block (`--addr`, `--cri-socket`); renders unconditionally, so it is where the guard fires once per render.
- `deploy/helm/cloudbench-benchmark/templates/orders-deployment.yaml:68-88` -- readiness 2/5/(default 3) and liveness 125/10/3 as literals, with the comments explaining the 125s; these move to values.
- `deploy/helm/cloudbench-benchmark/values.yaml:656` -- `faultDaemon` block; `:155-200` -- the "Probe timings" prose the orders block joins; `:393` -- frontend's `probes:` as the shape to copy.
- `Benchmark/internal/controlplane/k8sclient/hpa_chart_test.go:1-25` -- the stated precedent for putting new chart coverage in its own file; `chart_test.go` holds the shared helpers (`renderChart`, `renderChartWithValues`, `renderChartExpectingError`, `probeTimings`, `probeBlockValues`) and is at 3,552 lines, flagged for splitting.
- `Benchmark/conformance/run-e1.sh:56` -- comment calling the delay fixed; becomes false.
- Faultable services = the four domain services (`faultinject.isDomainServiceTarget`, mirroring `scale.go:23`'s `scalableServices`). `control-plane` is not one.

## Tasks & Acceptance

**Execution:**
- [x] `Benchmark/cmd/fault-daemon/main.go` -- add `--latency-delay`, validate it with `time.ParseDuration` before serving, drop the const, and construct the apply function with the delay bound in -- a `tc` invocation must never receive an unparsed argument.
- [x] `Benchmark/cmd/fault-daemon/faultexec.go` -- take the delay as a parameter (constructor returning `faultActionFunc`), leaving `packetLossPercent` and abort alone.
- [x] `Benchmark/cmd/fault-daemon/{faultexec,main}_test.go` -- update call sites; cover the configured delay reaching the `tc` argv, and the startup refusal of a malformed flag.
- [x] `deploy/helm/cloudbench-benchmark/templates/_fault.tpl` -- NEW: the faultable-service list, the per-probe timeout and the 6x multiplier (each stated by value, with its derivation and why it is not read from the chart), the delay parser, and the guard. Every message names this file.
- [x] `deploy/helm/cloudbench-benchmark/templates/fault-daemon-daemonset.yaml` -- render `--latency-delay` from values and include the guard.
- [x] `deploy/helm/cloudbench-benchmark/templates/orders-deployment.yaml` + `values.yaml` -- move orders' probe timings into a `probes:` block, preserving the comments' rationale, and add `faultDaemon.latencyDelay` with its placeholder status stated.
- [x] `Benchmark/internal/controlplane/k8sclient/fault_chart_test.go` -- NEW: the matrix above, both directions, plus a row proving the bound is computed (tighten a probe field alone) and that orders' probes render from values.
- [x] `Benchmark/internal/controlplane/faultinject/faultinject.go`, `Benchmark/conformance/run-e1.sh` -- correct the comments that call the magnitude fixed; leave the two dated records in `analyse-e1.py` and `test_e1.py` as history.

**Acceptance Criteria:**
- Given the shipped values, when the chart renders, then the DaemonSet carries `--latency-delay 100ms` and no guard fires.
- Given `latencyDelay` set to 250ms (1.5s modelled against a 1s timeout), when the chart renders, then it fails naming the service, its bounding probe and the arithmetic — the value measurement already refuted cannot reach a cluster.
- Given a delay at the bound's boundary, when the chart renders, then 166ms passes and 167ms is refused — the bound is the stated arithmetic, pinned either side rather than quoted in a comment.
- Given `orders.probes` overridden away or malformed, when the chart renders, then it fails naming the service and the block — the guard's per-service iteration never silently skips a faultable service.
- Given orders' `probes:` block, when the chart renders, then its readiness and liveness timings are unchanged except for `failureThreshold` becoming explicit on readiness.
- Given `make verify`, when it runs, then it passes with no unformatted file.

## Implementation Notes

**Three template files, not one.** `_fault.tpl` holds the guard; `_duration.tpl` and `_probes.tpl` hold two primitives extracted from `_warmup.tpl` so there is one definition of what `250ms` means and one definition of how a probe field is checked. Each extraction left `cloudbench.warmup.seconds` / `cloudbench.warmup.probeInt` as a thin wrapper supplying its own explanatory clause, so no call site in `_warmup.tpl` and no pinned message changed; the warm-up tests pass untouched. The second extraction was not in the plan and was added once the gap below surfaced.

**The gap that forced `_probes.tpl`.** The guard validated each `probes` block's shape but not its three integer fields, which for `frontend`/`catalog`/`checkout` the warm-up guard already checks — and for `orders` nothing did. `orders.probes.readiness.periodSeconds: "five"` would have rendered an empty probe the API server rejects, with no named failure: exactly the asymmetry the story's own instruction to move orders' literals exists to prevent. The guard now reads every field it renders, for all four services.

**The include's position is load-bearing.** Placed at the end of `fault-daemon-daemonset.yaml`'s comment block, `{{- include ... -}}` stripped the newline before `apiVersion: apps/v1` and joined it to the preceding comment line — `helm template` reported success while rendering a DaemonSet with **no `apiVersion` at all**. Moved to the top of the file, above its comment block, which is the position `catalog-deployment.yaml` already uses for the same reason. Nothing in the test suite would have caught this; `helm template | grep apiVersion` did.

**Zero is refused, in both halves.** `tc ... netem delay 0ms` is a legal no-op qdisc, so a zero delay applies cleanly: `inject()` succeeds, `get_fault_status` reports the fault active, and a conformance run records a fault window in which nothing was perturbed. Agreement everywhere and an untouched request path is worse than any error, so the chart refuses it (one message) and `cmd/fault-daemon` refuses it too (a cluster-wide DaemonSet crash loop, hence the chart check first).

**One existing expectation changed, and one existing test loosened.** `TestLoadEmbeddedChart_FaultDaemonSecurityPosture` pinned the DaemonSet's exact argv and now expects `--latency-delay 100ms`. `TestLoadEmbeddedChart_ProbeBlockFailures` asserted that a malformed `probes` block names `templates/_warmup.tpl`; two guards now read those blocks and whichever template Helm renders first reports the failure, so it asserts a named failure from *either* guard file via a new `namesAGuardFile` helper. The property it was written for — a named failure rather than a raw nil-pointer naming an expression — is unchanged, and the duplication is deliberate: a bound must not depend on another guard having run.

**`applyFault` kept as a parameterised function behind `newApplyFault`.** The constructor binds the delay so `faultActionFunc`'s signature and the `container_id` + `fault_type` wire are untouched; the inner function takes the delay as a parameter so the dispatch is testable without the closure. `/revert` needs no delay — `tc qdisc del dev eth0 root` removes whatever is there.

**Verified.** `make verify` exits 0 (31 Go packages plus the three Python suites). `go test -race` on the three touched packages passes. The bound was exercised live through `helm template` at 1ms/100ms/150ms/166ms (render) and 167ms/250ms/2s/0ms/0s and five malformed spellings (refuse), and `orders`' rendered probes differ from `HEAD`'s only by an explicit `failureThreshold: 3` on readiness.

**Review pass 1 (11 patches applied, 1 deferred, 1 rejected).** The findings worth carrying forward:

- **Two documents this change made false, neither in the Code Map.** `conformance/README.md` — which AGENTS.md directs readers to before quoting T1 — still described the magnitude as a compiled-in constant and explained the probe cost as SYN + SYN-ACK + request + response, which this story's own egress-only analysis contradicts. Corrected, with the four-packet account named as wrong and the real 4x mechanism (catalog's `/readyz` pinging Postgres and Redis) stated. `values.yaml`'s "Probe timings" header asserted that only three services carry a `probes:` block and that orders' probes are untouched "because no guard reads them". Rewritten around the two guards and the two quantities they bound.
- **The unplanned extraction had no test.** Deleting all three `cloudbench.probe.int` includes left the whole `k8sclient` package green, because every field-level probe case in `chart_test.go` mutates `catalog`, which the warm-up guard already covers. Five orders rows added; the same mutation now fails four subtests.
- **The accepted value set was wider than `tc` can read.** `1000ns` and `500µs` are valid Go durations that iproute2's `get_time` rejects, and they rendered into argv — failing per request, as a 500 from one pod, inside a measured fault window. Both halves now accept `ms` or `s` only, which also floors the value at 1ms without inventing a threshold: against the measured 4.75ms healthy p95, a sub-millisecond delay is as undetectable as the zero this guard already refuses.
- **The tie-break named the wrong service.** With all four timeouts equal, a strict `<` always landed on `frontend` — whose static `/healthz` the same message then explains the multiplier over-states. It now tie-breaks toward `catalog`, the service the multiplier was sized for; a genuinely tighter timeout elsewhere still wins outright.
- **`100ms` lived in four places with nothing tying them.** `TestDefaultLatencyDelay_MatchesTheChart` reads the chart value and asserts it equals `defaultLatencyDelay` and passes the daemon's own check, so Story 2's single measured value cannot be half-edited.
- Also: the daemon logs the configured delay at startup (nothing else recorded it); `cloudbench.duration.seconds` gained the `kindIs "invalid"` branch its sibling had, so a deleted key is no longer reported as a quoting error; `_fault.tpl`'s header no longer calls `probe-budgets.md` the full derivation of a multiplier it does not derive; `values.yaml` now states what the bound does **not** cover, naming the measured `frontend` OOMKills inside a 250ms window; and the packet-loss test asserts its call count before indexing.

Rejected on verification: that the two new primitives should validate their own `reason` argument. No caller omits it and no reachable path was shown — a future caller's mistake is not a present defect, and the fix adds guards for a state nobody demonstrated.

**Not done here, by scope.** The shipped delay is a placeholder (Story 2 measures it); `run-e1.sh`'s `FAULT_TYPE` and `analyse-e1.py`'s floor are Story 3's. `probe-budgets.md`'s cost table still models only the kubelet-to-pod path, so its `2 x d` understates every service whose `/readyz` pings a dependency — it is a spec companion, so extending it with the delayed-hop table is the human's call, not this story's.

## Spec Change Log

- **2026-12-15 — the "guard is computed, not typed" matrix row was unsatisfiable, and was amended at the human's direction.** The row asked a tightened probe field in values to turn a passing delay into a failing one. It cannot: the bound is `delay x multiplier` against a probe's `timeoutSeconds`, which no template renders and which `cloudbench.warmup.probeBudget` actively rejects as an unknown key; none of the three keys the `probes:` block does carry affects a per-probe timeout (`probe-budgets.md`: they "decide only how fast the pod leaves once probes are already failing, not whether they fail"). The row therefore contradicted the spec's own frozen Constraint accepting the typed 1s default. Replaced by two rows that are true and testable: the bound pinned either side of its boundary (166ms/167ms), and a faultable service whose `probes` block the guard cannot read failing by name. Rejected, with reasons recorded: rendering `timeoutSeconds` as a fourth key (would make the row literally true and the per-service structure real, at the price of reversing the frozen Never clause on widening the three-key set); and bounding the delay against `initialDelay + (failureThreshold-1) x period` as well (that is the startup-deadline quantity both the spec and `probe-budgets.md` forbid reusing here). **KEEP on any re-derivation:** the guard must not acquire a second bound, and `timeoutSeconds` stays unrendered until someone makes it configurable deliberately.

## Review Triage Log
| 14 | **Found reviewing the patches themselves, not by the review layer:** the spelling rule's own comment claimed it "puts a FLOOR under it at 1ms", which is false -- `0.5ms` and `0.001ms` are legal ms spellings and rendered in both halves | medium | Confirmed by render and by running the daemon. A delay an order of magnitude under the measured 4.75ms healthy p95 perturbs nothing while every component reports a fault active -- the same shape of lie the zero check exists to refuse. Fixed as its OWN check in both halves, ordered after the spelling rule so a value `tc` cannot read is reported as that rather than as a magnitude problem, with rows either side of the 1ms boundary | patch |
| 15 | The `500us` refusal opened with "is not a spelling tc can read", which is false -- `us` is a spelling `tc` reads | low | Confirmed. Message now states that `us` is refused because this chart orders durations in ms and s and anything `us` can express is below the floor. Direct correction, so not rejected on the low rule | patch |

Pass 2 (self-review of the 11 patches, which pass 1 never saw). Two findings, both mine, both patched.

Pass 1 (blind-hunter, 13 findings). Verdicts rendered after verifying each claim at its cited location; no `intent_gap` or `bad_spec`, so no loopback.

| # | Finding | Verdict | Evidence | Route |
|---|---|---|---|---|
| 1 | `conformance/README.md:50-58` still states the fixed 250ms and cites the deleted constant, and explains the mechanism as SYN + SYN-ACK + request + response | medium | Confirmed verbatim at those lines. AGENTS.md directs readers there before quoting T1, and `_fault.tpl`'s own egress-only analysis contradicts the four-packet account. The Code Map named `run-e1.sh` and missed this | patch |
| 2 | `values.yaml`'s "Probe timings" header asserts only three services carry `probes:`, that the checks run per *dialled* service, and that orders' probes are untouched because "no guard reads them" | medium | All three confirmed false as of this diff. The new `orders.probes` comment points back at a header contradicting it — AGENTS.md's own named pitfall | patch |
| 3 | The `_probes.tpl` extraction has no test: every field-level probe case mutates `catalog`, which the warm-up guard already covers | medium | Confirmed. `fault_chart_test.go`'s only field mutation is the valid-override case (130/11/4); the reviewer deleted all three `cloudbench.probe.int` includes and the whole package still passed. The named gap that justified the extraction is untested | patch |
| 4 | The accepted unit set is wider than `tc` parses: `1ns` and `500µs` render into argv, and iproute2's `get_time` accepts only s/ms/us spellings | medium | Confirmed by render: both reach `--latency-delay`. Would fail per-request as a 500 from one pod inside a measured fault window — the exact outcome `validateLatencyDelay`'s comment claims to prevent | patch |
| 5 | No lower bound, only a zero check: `1ns`, `1us`, `900us` pass both halves and are as undetectable against the 4.75ms healthy p95 as zero is | low | Confirmed by render. The zero check's own argument does not stop at zero. Graded low because nobody reaches it in everyday use, and folded into #4 rather than given an invented threshold: narrowing units to ms/s makes 1ms the floor with no extra branch | patch (with #4) |
| 6 | `$boundBy` selection always lands on `frontend` — the outcome its own comment says the loop exists to avoid | medium | Confirmed at 167ms, 250ms and 2s: every message reads "carried by frontend's readiness probe", and the same message then explains the multiplier over-states frontend's static `/healthz`. `$threshold` is dug from frontend for the same reason | patch |
| 7a | The configured magnitude is logged nowhere: `run()` logs the listen address only | medium | Confirmed. A one-line startup log is in scope and trivial | patch |
| 7b | The E1 run record carries no fault magnitude, so Story 2's recorded run cannot state which delay produced it | medium | Confirmed: `/apply`'s wire and `get_fault_status` carry `fault_type` only, and `run-e1.sh` records no magnitude. The frozen Never reserves `run-e1.sh` for Story 3 | defer |
| 8 | `100ms` lives in four places, and nothing checks the daemon's own default against the chart's bound | medium | Confirmed: `defaultLatencyDelay` appears only in a test that accepts it as a usable duration. Raising it to 300ms passes `make verify` while a hand-run daemon applies it | patch |
| 9 | `_fault.tpl`'s header calls `probe-budgets.md` "the full derivation" while this story's own notes record that it models only the kubelet-to-pod path | medium | Confirmed against both files. An author sent there to check the 6x arithmetic finds a 2x table | patch |
| 10 | `values.yaml`'s new "the bound is a render failure rather than a cluster outage" paragraph does not say what the bound fails to cover — notably the OOMKill queue amplification this repo has already measured | medium | Confirmed: `conformance/README.md` records `frontend` OOMKilled four times inside the 250ms window. Story 2 is told to walk the delay up and inherits only this bound | patch |
| 11 | `TestApplyFault_PacketLossIsUnchangedByTheDelay` indexes `(*calls)[0]` with no length assertion, unlike both siblings | low | Confirmed. A dispatch regression panics the binary instead of printing the test's own message. Direct correction, so not rejected on the low rule | patch |
| 12 | `cloudbench.duration.seconds` lacks the `kindIs "invalid"` branch its sibling primitive has | medium | Confirmed with `--set faultDaemon=null`: "= `<nil>` is a invalid, not a duration string. Write it quoted..." — ungrammatical, and it tells an operator who deleted the block to fix the quoting of a value that is not there | patch |
| 13 | Neither new primitive validates `reason`, so a future caller omitting it prints `%!s(<nil>)` | low | Rejected. No caller omits it, and the reviewer showed no reachable path — a future caller's mistake is not a present defect. The fix adds guards for a state not demonstrated | rejected |


## Design Notes

**Does orders' `probes:` block join the warm-up guard's render-time key checks?** No — and it must not. `cloudbench.warmup.validateProbes` is included from each *dialled* service's Deployment, and every failure it raises explains itself in terms of the startup CPU burn (AD-26); pointed at `orders`, which carries no dial and never will (`cloudbench.warmup.services` excludes it deliberately), each message would assert something false. The new guard owns the strict key checks for every service *it* reads, so all four faultable services get them, from the template whose own bound depends on them. `cloudbench.warmup.probeInt`'s per-field checks are the reusable part; its message text is not.

**Shared duration arithmetic.** Two definitions of what `250ms` means is the drift this chart's own conventions forbid, but `cloudbench.warmup.seconds`'s refusals talk about time axes and startup burns. Extract the parser to a neutral `cloudbench.duration.seconds` taking the caller's explanatory clause, leaving `cloudbench.warmup.seconds` a thin wrapper so no existing call site or pinned message changes (`chart_test.go` pins only `"not a duration string"`).

**Why the guard fires from the DaemonSet.** The delay is one cluster-wide value, so the guard must run exactly once per render, from the template that carries it — not per service, which would fire it four times and attribute the failure to whichever Deployment rendered last.

## Verification

**Commands:**
- `cd Benchmark && make verify` -- expected: build, vet, gofmt and all Go tests pass, Python suites pass or print the no-python3 notice. Never `go test -short`.
- `cd Benchmark && go test ./internal/controlplane/k8sclient/ -run Fault -v` -- expected: the new render matrix passes, both directions.
- `helm template deploy/helm/cloudbench-benchmark --set faultDaemon.latencyDelay=250ms` -- expected: fails, naming the service, its probe and the arithmetic. At `=166ms` it renders; at `=167ms` it does not.

**Manual checks (if no CLI):**
- `helm template` with shipped values: the DaemonSet's `args` carry `--latency-delay`, and orders' rendered probes differ from `git show HEAD:...orders-deployment.yaml` only by an explicit `failureThreshold: 3` on readiness.
