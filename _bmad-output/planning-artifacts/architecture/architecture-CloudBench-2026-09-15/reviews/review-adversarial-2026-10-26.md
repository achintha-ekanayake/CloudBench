---
review: adversarial
target: ARCHITECTURE-SPINE.md (CloudBench Reference Benchmark) — the 2026-10-26 changes
scope: >
  AD-24 (pod warm-up stages), AD-25 (warm-up cost model), AD-26 (probe-derived
  startup-burn guard), AD-3's new connection-creation rate-limit bullet,
  AD-23's new generator-wide in-flight bound. Units one level down: Epic 8's
  ten stories (SPEC-autoscaler-readiness), with Story 8.4 (`stories/4-warm-up-dial-with-logs.md`)
  as the drafted unit these ADs govern.
lens: >
  Attack the spine as an adversary: construct two units one level down that each
  obey every AD to the letter yet still build incompatibly — clashing shared-data
  shapes, two owners of one entity, conflicting state-mutation paths. Every pair
  found is a hole to close with a new or tightened AD.
date: 2026-10-26
---

# Adversarial Review — 2026-10-26 warm-up and bounds ADs

## Verdict

The five 2026-10-26 changes fix the *right* things in principle — one stage
vocabulary, measurement as authority, a cost model that moves both signals,
probe-derived guards, process-wide bounds — but every one of them names an
**authority or an invariant without naming the single artifact, formula,
enforcement point or base case that makes it checkable**. Eleven of the
seventeen findings below are pairs of fully compliant Epic 8 stories that
produce incompatible builds, and five of those produce a build that *runs and
reports numbers* while the numbers are wrong or a wait never terminates:

- **F1/F3/F4** make "warm" undecidable at exactly the moments CAP-4 and CAP-8
  need it (no warm pod exists; the judgement has two implementation homes; the
  judgement needs traffic the reset is forbidden to generate).
- **F2** is live right now: the drafted Story 8.4 logs `phase: delay|ramp|warm`,
  which is a second stage vocabulary of the precise kind AD-24 exists to
  prevent — and SPEC CAP-2, the spine's own Consistency Conventions row, and
  AD-24 each name that field differently.
- **F5/F6** let an author satisfy AD-25 to the letter and still ship a dial that
  reads as warm to AD-24's judgement (all-`1.0` CPU table plus a real time knob),
  or a dial that provably never converges (request axis that never ends) —
  defeating AD-25's two stated guarantees.
- **F7** is a factual defect, not only a divergence: AD-26's formula
  (`initialDelaySeconds + failureThreshold × periodSeconds`) over-grants by one
  period relative to kubelet behaviour, disagrees with `catalog-deployment.yaml`'s
  own comment (85s vs 95s) for the same probe, and `frontend` renders **no**
  `failureThreshold` at all — so "that service's own rendered liveness-probe
  fields" yields 5s for one author and 35s for another, a 7× spread on a guard
  whose whole job is preventing a crash loop.
- **F9/F11** state invariants the chosen mechanisms cannot enforce (a client-side
  dial cap cannot bound dials *arriving* at a pod once the client is replicated;
  a shared in-flight bound contradicts the documented reason the current code
  allocates per generation).

This gate should not pass without closing at least F1–F11. F1–F4 and F11 are
cheap to close (one new AD plus wording); F5–F9 need the AD text itself changed,
because the letter as written is satisfiable by a build that fails the AD's own
stated purpose.

---

## Findings

### F1 — "The median warm pod" is self-referential and has no base case (critical)

**AD basis:** AD-24 (`ready-warming` vs `warm` decided "against the median warm
pod"); SPEC CAP-3 success; SPEC Constraints ("judged by comparison with the
median warm pod").

**Scenario.** Story 8.5 (the delay tool) and Story 8.9 (episode reset) both need
the judgement. Each hits the case where the warm set is empty — scale from 0, a
fresh `deploy()`, an episode reset, or Story 8.7's calibration run which measures
**a single pod of one runtime** (CAP-3: "The same tool measures a single pod of
any runtime"). All three are first-class, expected states, not corners.

- Author A reads AD-24 literally: no warm pod, no baseline, so no pod can be
  judged `warm`. Pods stay `ready-warming` indefinitely. Story 8.9's reset wait
  never terminates; Story 8.7's single-pod calibration can never record a warmed
  timestamp — the instrument cannot measure the thing it exists to measure.
- Author B bootstraps: the best-performing pod in the set becomes the baseline.
  Then *some* pod is warm by construction at t=0, every scale-out reports a
  Ready-to-warmed gap near zero, and CAP-4's "two consecutive resets leave the
  same observable state" passes trivially and vacuously.
- Author C bootstraps from a previously recorded baseline (last episode, or a
  calibration file). Now the judgement silently depends on a figure from another
  chart version, another CPU limit (Story 8.2) or another runtime.

All three obey AD-24: it names the comparator, never the base case. The three
give different Ready-to-warmed gaps for identical pod behaviour, and A gives a
hang while B gives a false pass.

**Fix.** New AD (see AD-27 below): define the baseline as an explicit, named,
recorded artifact with a stated empty-set rule — the only defensible one being
*the baseline is supplied, not discovered*: a warm reference measured in a prior,
recorded run (which the no-invented-numbers constraint already demands for every
other figure), with the live median used only to *refresh* it when ≥1 pod is
already judged warm. State explicitly that a single-pod run is baseline-supplied,
and that an unsatisfiable judgement is an error with a named cause, never a wait.

---

### F2 — Two stage vocabularies already exist, in three artifacts, under three field names (critical)

**AD basis:** AD-24 ("There is one stage vocabulary ... No component introduces a
fifth stage"); Consistency Conventions row ("a pod's warm-up stage transitions
(AD-24) are logged this way, carrying the stage, the capacity factor and the pod
name"); SPEC CAP-2 success ("naming pod, phase and the current capacity factor").

**Scenario.** This is not hypothetical — it is the state of the drafted unit:

| Artifact | Field | Values |
| --- | --- | --- |
| AD-24 | *stage* | `pending`, `starting`, `ready-warming`, `warm` |
| Spine Conventions | `stage` | (as AD-24) |
| SPEC CAP-2 | `phase` | unspecified |
| Story 8.4 Design Notes | `phase` | `delay`, `ramp`, *crossing each table point*, `warm` |

Story 8.4 (drafted 2026-10-22, four days before AD-24) ships a JSON log with
`phase` ∈ {`delay`, `ramp`, `warm`} — a *second* stage vocabulary, with `warm`
colliding in spelling and `delay`/`ramp` being the "sub-detail" AD-24 says must
be carried *alongside* the stage. Story 8.5 then parses whichever actually ships.

- Author A (Story 8.4 as drafted) emits `{"phase":"ramp","capacity_factor":0.6}`.
- Author B (Story 8.5, reading AD-24) parses `stage` ∈ the four-value enum and
  treats an unknown value as a parse error, or worse, as absent — so the dialled
  run's declared markers vanish from the overlay and CAP-8's "overlays the dial's
  curve on the measured curve" compares a measured curve against nothing.

Compounding, nothing fixes the **enum spelling**: `ready-warming` (spine prose),
`ready_warming` (this repo's JSON convention — `capacity_factor` is snake_case),
or `readyWarming`. Nor does anything fix whether a *declared* marker shares the
event/stage namespace with a *measured* one in CAP-3's JSONL: Author A writes
`event: warmed` with `source: declared`; Author B writes a distinct
`event: warm_declared`. A consumer filtering on `event == "warmed"` then sees
either both or neither.

**Fix.** Tighten AD-24 to pin the serialized contract, not only the concept: one
field name (`stage`), the exact literal spellings, a separate required field for
the sub-detail (`detail`: `delay` | `ramp` | `warm`) and capacity factor, and an
explicit `source` field with exactly two values (`measured`, `declared`) in one
event namespace. Then correct SPEC CAP-2 and Story 8.4's Design Notes to it
before 8.4 is implemented — per AGENTS.md's own pitfall about updating the
directing artifact, not just the story.

---

### F3 — The "sole authority" has no single implementation home, and the repo has precedent for that going wrong (critical)

**AD basis:** AD-24 ("**Measurement is the sole authority**"); Capability map
(CAP-3 → "the scale-out delay tool"; CAP-4 → "`internal/controlplane/k8sclient`
+ the reset path").

**Scenario.** AD-24 names measurement as *the* authority but the capability map
puts its two consumers in two different binaries:

- Author A (Story 8.5) implements the judgement inside the delay tool. Following
  this repo's own pattern for operator tools (`cmd/profile-runner`), it lands in
  `package main` — **not importable**. Story 8.4's own Code Map already flags
  exactly this trap for `expandRamp`: "the only interpolation in the repo, but it
  is a two-endpoint segment in `package main` and not importable".
- Author B (Story 8.9) needs the judgement at runtime in `k8sclient` to implement
  the reset's warm wait. Unable to import A's code, B reimplements it: a second
  threshold set, a second window length, a second median rule, a second
  tie-break for even-sized pod sets.

Both obey AD-24 — neither is "the dial deciding". But the architecture now has
two implementations of its single authority, and they drift on first contact
(F1's base case, F13's time origin, the window length). Nothing in the spine
forbids this, and the capability map arguably *invites* it.

**Fix.** AD-27: the warmed judgement lives in exactly one neutral, importable
package (sibling of `internal/metricsmw`/`httpclient`/`warmup`, e.g.
`internal/warmstate`), consumed by the delay tool, the reset path and the overlay.
No consumer may reimplement it; no consumer may apply its own thresholds.

---

### F4 — Reset-to-warm is a deadlock by composition: warm needs traffic, and the reset may not generate it (critical)

**AD basis:** AD-24 (warm is decided from "the pod's own p95 latency and
served-rate-per-CPU"); SPEC CAP-4 success ("A reset requested while a run is
active is refused"); AD-23 (`start()` idempotent, no precondition check);
AD-15 (10s rolling window).

**Scenario.** A pod with no inbound traffic has no p95 and no served rate: over
AD-4's window its histogram and counters are empty, and AD-4's own cold-start
bullet says the metrics path then "reports zero values". A zero served rate and
an undefined p95 cannot be compared against a median. So the reset's warm wait
requires load — but CAP-4 refuses to run while a run is active, so by
construction there is no load.

- Author A has the reset drive its own warming load: it calls Workload `start()`
  at some rate. That rate is a tuning figure with no measurement behind it (the
  epic's "no invented numbers" constraint forbids it); and AD-23 makes `start()`
  idempotent, so if a generator *is* running at the operator's rate the reset's
  start silently does nothing — and its matching `stop()` afterwards kills the
  operator's run. Two owners of one piece of state (the generator's
  running/target-rate state): the reset path and the Workload port.
- Author B refuses to generate load and waits for warm. The wait never
  terminates on an idle application, so CAP-4's "reports N ready and warmed
  replicas" is unreachable in the common case.
- Author C declares warm from elapsed time since Ready (a timer), which is
  precisely the dial-as-authority AD-24 forbids — but is the only choice that
  terminates without traffic.

**Fix.** Decide and record it in AD-27: either the reset owns a *named, measured*
warm-up probe load (recorded like any other measurement, with the generator state
it is permitted to mutate and restore stated explicitly), or "warmed" in the
reset's sense is redefined as *warm-under-the-reset's-own-declared-load*, with the
load as part of the episode record. Also state what "a run is active" means
relative to the reset's own traffic, since Story 8.8's flag is what detects it.

---

### F5 — AD-25's both-axes rule falsifies AD-25's own convergence guarantee, and makes a signal AD-24 rejects into the driver (critical)

**AD basis:** AD-25 ("the last point necessarily `1` so convergence to warm is a
guarantee rather than a configuration mistake"; "Where both axes are configured
the factor is the lower of the two"); AD-3 (per-connection balancing ⇒ uneven
per-pod traffic); SPEC Constraints ("Per-pod rate alone is not a warmed signal
(CB AD-3)").

**Scenario, part 1 — convergence is not a guarantee.** With both axes configured,
`factor = min(time_factor, request_factor)`. The time axis always ends: wall clock
advances unconditionally. The request axis ends only if the pod receives the
configured number of requests. A pod that receives few or no requests — a fresh
replica behind AD-3's connection pinning, a replica added right at a traffic
trough, or any pod during the idle interval F4 describes — sits at an early
request point forever, so the minimum is pinned below 1 and the pod **never
declares warm**, no matter how long it lives. AD-25's stated reason for the
last-point rule is therefore false for exactly the configuration AD-25 explicitly
blesses. Downstream, F4's reset wait and CAP-8's overlay both hang or mis-align.

- Author A clamps: once the time axis completes, the pod is warm regardless of the
  request axis. This satisfies "convergence is a guarantee" and violates "a pod is
  only as warm as its less-advanced axis".
- Author B holds the minimum forever. This satisfies the min rule and violates the
  convergence guarantee.

Both quote AD-25 at each other. There is no third reading.

**Scenario, part 2 — the rejected signal is the driver.** SPEC's own constraint
forbids per-pod *rate* as a warmed signal *because* AD-3's connection balancing
decides how traffic splits. AD-25 then makes per-pod *request count* the driver of
warm-up itself. So two replicas of the same service, started in the same second,
under the same offered load, warm at measurably different times purely because of
how connections landed — and F1's median is computed over that population. The
architecture declares the quantity unfit to *read* and mandates it to *write*.

**Fix.** Tighten AD-25: state the terminal rule explicitly (recommended: the time
axis is authoritative for *termination* — once every configured axis's own last
point is reached **or** the time axis completes, the factor is 1; the min rule
governs only the interior), and add a sentence acknowledging that a
request-count axis makes warm-up traffic-dependent and therefore per-replica
unequal under AD-3, with the consequence for F1's baseline stated rather than
discovered.

---

### F6 — "May never be the only knob" is a presence check, and presence is satisfiable by a no-op (critical)

**AD basis:** AD-25 ("An optional **extra request-time** knob ... MUST NOT be the
only knob configured: alone it raises served-rate-per-CPU and would make a cold
pod read as warm").

**Scenario.** Two independent weaknesses, both exploitable while fully compliant.

1. **No enforcement point is named.** AD-26 mandates render time for
   CPU-consuming settings; AD-25 mandates nothing. Author A puts the check in
   `_warmup.tpl` (render time, can see both sub-blocks). Author B puts it in
   `internal/warmup`'s `Validate()` (load time, sees the rendered file). If only A
   exists, the Go loader accepts a file with a time knob alone (and Story 8.6's
   ported runtimes, Story 8.7's calibration rigs and any hand-mounted ConfigMap
   are not rendered by this chart). If only B exists, the failure surfaces as a
   crash-looping pod after `helm upgrade` instead of a refused render — the exact
   failure mode AD-26 was written to prevent for its own guard.
2. **An all-`1.0` CPU table is a legal no-op.** Every point in `(0, 1]`, last
   point `1`, at least two points, non-decreasing: `[{at: 0s, capacity: 1.0},
   {at: 1s, capacity: 1.0}]` passes every guard AD-25 and Story 8.4 state, and
   imposes zero CPU cost (`(1/f − 1) · s = 0`). Pair it with a real request-time
   table and the letter of AD-25 is satisfied — two knobs configured, CPU
   "primary" — while the effect is time-only: served rate falls, CPU does not
   rise, served-rate-per-CPU **rises**, and AD-24's judgement plus DRAKE AD-9
   both read the cold pod as warm. That is verbatim the outcome AD-25's
   *Prevents* clause exists to stop.

**Fix.** Tighten AD-25 to constrain *effect*, not presence: whenever a
request-time knob is configured, the CPU table's minimum capacity MUST be
strictly below 1 (and, ideally, the request-time knob's maximum extra wait MUST
not exceed the CPU knob's extra cost at the same point, so CPU remains "primary"
in a checkable sense). Name the enforcement point as *both* — a render-time guard
in the named template and a re-assertion in `Validate()` — with the chart test
that already unmarshals the rendered ConfigMap into `warmup.Config` covering the
pair.

---

### F7 — AD-26's bound is not readable at render time, its formula over-grants by one period, and two artifacts disagree about the same probe (critical)

**AD basis:** AD-26 ("bounded at render time against **that service's own rendered
liveness-probe fields** — `initialDelaySeconds` plus `failureThreshold` ×
`periodSeconds` — and never against a shared constant or a figure typed into the
guard ... the bound is computed from the chart, not asserted").

Four independent defects, verified against the chart:

1. **`frontend` renders no `failureThreshold` at all.**
   `templates/frontend-deployment.yaml:50-55` renders only
   `initialDelaySeconds: 5` and `periodSeconds: 10`. AD-26's own prose computes
   "~35s" for `frontend` using "the default `failureThreshold: 3`" — a value that
   is *not* a rendered field of that service. Author A reads only rendered fields
   and computes `5 + 0 × 10 = 5s`. Author B supplies Kubernetes' default 3 and
   computes 35s — which is "a figure typed into the guard", the thing AD-26
   forbids. A 7× spread on the one guard that stands between a warm-up setting
   and a crash loop.
2. **Two formulas, two numbers, same probe.** AD-26 gives
   `initialDelay + failureThreshold × period` ⇒ `65 + 3 × 10 = 95s` for `catalog`.
   `templates/catalog-deployment.yaml`'s own comment computes
   "65s + 2*10s = 85s of runway". Kubelet agrees with the comment, not the AD:
   the first probe runs at `initialDelaySeconds`, the *n*-th failure lands at
   `initialDelay + (n−1) × period`, so restart occurs at
   `initialDelay + (failureThreshold − 1) × period`. **AD-26's formula
   over-grants by one full period** — it authorises a burn that provably trips
   the probe. An author who follows the chart comment and an author who follows
   AD-26 differ by 10s of real margin, and the AD's number is the unsafe one.
3. **`timeoutSeconds` is unaccounted.** Neither `frontend` nor `catalog` renders
   it (default 1s). Under the CPU starvation AD-26 is explicitly about, each
   attempt consumes its full timeout before counting as a failure, which shifts
   the real deadline. Author A ignores it; Author B subtracts
   `failureThreshold × timeoutSeconds`. Another silent spread.
4. **Helm cannot actually derive this.** Probe fields are literals inside each
   Deployment template and appear nowhere in `values.yaml` (verified: no
   `Probe`/`initialDelay`/`failureThreshold`/`timeoutSeconds` keys). A named
   template in `_warmup.tpl` cannot read another template's *rendered output*; it
   can read only `.Values` or a shared helper. So "computed from the chart, not
   asserted" is unachievable as written — and Story 8.4's own task list quietly
   admits it ("a test that the startup-burn guard's bound equals the liveness
   budget **the same template renders**": an assertion plus a test, not a
   derivation). A later story that makes probes Helm-valued (this epic's house
   style) silently breaks whichever literal the guard copied, and the test is the
   only thing that catches it.

**Fix.** Tighten AD-26: (a) correct the formula to
`initialDelaySeconds + (failureThreshold − 1) × periodSeconds`, minus a stated
allowance for `timeoutSeconds`; (b) require that every dialled service's probe
fields — including `failureThreshold` and `timeoutSeconds`, explicitly rendered
rather than left to the API default — be defined in exactly one place
(`.Values.<service>.livenessProbe` or one named template) that **both** the probe
and the guard read, which is what makes "derived, not asserted" true; (c) keep
the chart test, but as a regression net over a real derivation.

---

### F8 — AD-26 bounds liveness only; readiness and the CPU limit are the actual constraints (critical)

**AD basis:** AD-26 (liveness fields only); AD-24 ("readiness is never gated on
warm-up, so a dialled pod is Ready from its first instant"); Story 8.2 / CAP-6
(CPU limits, 250m default); Story 8.4 ("no warm-up setting may be able to starve
those probes into killing the pod").

**Scenario 1 — readiness.** `frontend`'s readinessProbe is `/healthz` at
`initialDelaySeconds: 2`, `periodSeconds: 5`, `failureThreshold` defaulted
(`frontend-deployment.yaml:44-49`) — a budget of ~12s, *far tighter* than the
liveness budget AD-26 bounds against, and `catalog`/`checkout` are tighter still
(`initialDelaySeconds: 2`, `periodSeconds: 5`). A startup CPU burn legal under
AD-26's liveness bound (35s, or 95s for `catalog`) therefore starves
readiness long before it threatens liveness: the pod flaps out of the Service's
endpoints. Consequences: AD-24's claim that "the dial's entire life sits inside
`ready-warming`" is false (the dial's life straddles `starting`), and CAP-3's
measured Ready timestamp becomes a function of the dial — the instrument's
baseline is moved by the thing it measures. Author A bounds against liveness only
(AD-26's letter); Author B bounds against the tighter of the two probes. Both
compliant; only B works.

**Scenario 2 — the burn's unit against the CPU limit.** AD-26 bounds a *setting*
against a *wall-clock* budget, but under a 250m limit the pod gets 0.25 CPU-seconds
per wall-clock second and the limit throttles every thread in the pod (AD-26 says
so itself). Author A implements `startupCPUBurn: 10s` as "spin for 10s of wall
clock" — the render-time bound is honest. Author B implements it as "burn 10
CPU-seconds of work" — which takes **40s** of wall clock at 250m, blowing a
render-time check that passed. AD-26 bounds the number without fixing its unit or
relating it to `resources.limits.cpu`, which another story (8.2) owns.

**Scenario 3 — the per-request burn is unbounded in aggregate.** AD-26 binds "any
warm-up setting that can consume CPU **before or during serving**", which covers
the per-request burn — but a per-request burn cannot be bounded at render time
against a time budget, because its aggregate depends on request rate. Story 8.4's
Design Notes claim it is "bounded by the table's own minimum capacity"; since
AD-25 permits any capacity in `(0, 1]`, `capacity: 0.001` means ~999× CPU per
request, which pins the pod at any non-trivial load and starves `/healthz` into a
restart — while every render-time guard passes. Author A bounds only
`startupCPUBurn` (the story's reading); Author B refuses to render a table whose
minimum capacity implies more than the probe budget at the chart's configured
load (a load figure that does not exist anywhere in the chart). Neither is wrong
under AD-26.

**Fix.** Tighten AD-26: bound against the **tighter of the rendered liveness and
readiness budgets**; fix the burn's unit as wall-clock and require the guard to
relate it to the service's rendered `resources.limits.cpu` (or require the burn
to be expressed as CPU-seconds and divided by the rendered limit); and state
explicitly that the per-request cost is bounded by a **floor on the table's
minimum capacity** (a rendered value, e.g. derived from the limit), since it
cannot be bounded by a probe budget. Also record, per AGENTS.md, that this is the
*third* instance of the startup-step-versus-probe race — AD-26 already says so
for liveness; readiness is the new face of it.

---

### F9 — AD-3's new cap is client-side, but its invariant is per-destination-pod, and the client's replica count is deliberately unknowable (critical)

**AD basis:** AD-3's new bullet ("Every client this Rule binds MUST enforce a cap
on the rate at which it opens new connections as a limit of its own ... The cap
therefore MUST hold at R=1: **total** new connections per second stays at or
below the measured **per-pod** sustainable dial rate this AD already records
(~470/s)"); AD-6 (`frontend` → `catalog`/`checkout`); CAP-6 / AD-10 (`replicas`
stays omitted so an autoscaler owns it).

**Scenario.** The quantity the invariant is about is *dials per second arriving at
one destination pod*. That equals `(number of client pods × each client's cap) /
R`. AD-3 binds two clients:

- The workload generator: one process, so a per-client cap does bound the total.
  Fine.
- `frontend`'s downstream client: `frontend` is itself scaled by the autoscaler
  under test. Three `frontend` replicas each honouring a 470/s cap deliver 1410/s
  of dials to a single `catalog` pod at R=1 — triple the figure AD-3 declares as
  the ceiling. The cap is honoured by every client and the invariant is violated
  by the system.

To render a correct per-client cap you would need the client's own replica count,
which this epic deliberately removes from the chart (`replicas` omitted so the
autoscaler owns it) — so the figure cannot be computed at render time at all.
Author A caps per `http.Client` (470/s per `frontend` pod, invariant broken under
scale-out). Author B caps per destination host (470/s to `catalog` *and* 470/s to
`checkout` from each pod — doubly broken). Author C divides by a configured
expected replica count (an invented number, and wrong the moment the autoscaler
acts — which is the entire point of the run).

**Secondary divergence, same bullet:** "the operative figure carried in config,
never a constant typed into the client". `frontend` is a data-plane binary whose
only config today is `--addr`; `internal/httpclient` currently exposes
`DefaultConnLifetime` / `DefaultMaxIdleConnsPerHost` as package constants. Author
A wires a control-plane flag for the generator and leaves `frontend` on a package
default (a typed-in constant — forbidden); Author B grows a chart value and a
`frontend` flag. Either way the two ends of the same high-rate path can carry
different caps, because no story owns `frontend`'s side.

**Fix.** Tighten AD-3's new bullet to state (a) the cap's scope explicitly —
per-process and per-destination-service, both named; (b) that the invariant is
*per destination pod* and therefore only enforceable client-side for a
single-replica client, with the replicated-client case stated as a known,
recorded limitation rather than an invariant the mechanism cannot keep; (c) one
owner and one config path for the figure, covering `frontend` as well as the
generator, with its measurement provenance recorded (the ~470/s figure's
environment — kind, one node, which pod — since AD-11 makes it environment-specific).

---

### F10 — AD-3 never says what happens *at* the cap, and each compliant choice corrupts a different measurement (high)

**AD basis:** AD-3's new bullet (enforce a cap) and its "Consequence" paragraph;
AD-23's 2026-10-25 bullet (achieved rate ≈ `maxInFlightRequests` / latency);
`httpclient.go`'s `DefaultIdleConnTimeout` comment ("which is the bound the
sustained-load test asserts").

**Scenario.** Three compliant implementations of "a cap":

- **Block.** A dial waits for the limiter. Requests queue behind dials, latency
  rises, the in-flight semaphore fills, `achieved_rate` collapses — and AD-23's
  target-vs-achieved split, built precisely so a caller can tell "the target is
  slow" from "the generator is the bottleneck", now attributes a *client-side*
  limiter to the target. The split's whole diagnostic value is inverted.
- **Fail.** The dial is rejected and the request errors. Error rate rises, which
  contaminates AD-4's `requests_served_total` semantics and CAP-1's
  summed-rate-vs-achieved-rate comparison.
- **Let ages drift.** The limiter simply slows pool turnover, which is what AD-3's
  own "Consequence" paragraph describes (~2.1s turnover instead of 1s). This
  silently breaks the existing sustained-load assertion that a request starts on a
  connection no older than `lifetime + IdleConnTimeout` (2s) — and an author who
  "fixes" that test to 2.1s has weakened an AD-3 assertion with no amendment.

Worse, the arithmetic makes the third option partly mandatory and nobody noticed:
a pool of 1000 connections each younger than 1s requires 1000 dials/s. Capped at
470/s with a 1s lifetime, the maximum sustainable count of *within-lifetime*
connections is ~470 — so under saturation either ages drift (option 3) or the
generator's effective concurrency falls from 1000 to ~470, **halving AD-23's
documented achieved-rate ceiling**. Neither AD-3's new bullet nor AD-23's
amendment mentions the other, though one changes the other's headline number.

**Fix.** AD-3's new bullet must name the behaviour at the cap (recommended:
age-drift only — never block, never fail — because blocking and failing both
corrupt measurements this benchmark exists to produce), restate the achieved
turnover window as a measured figure, and cross-reference AD-23 for the ceiling
change. AD-23 should carry the reciprocal pointer.

---

### F11 — AD-23's generator-wide bound contradicts the documented reason the current code allocates per generation (critical)

**AD basis:** AD-23's new bullet ("The bound MUST be one limit shared across every
`start()`/`stop()` generation for the life of the process"); AD-23's Rule
(`start()` idempotent; the pacer **drops** rather than queues);
`workloadgen.go:260-273` (Start's doc comment) and `Stop`'s doc comment.

**Scenario.** The code says, in writing, why it does the opposite:

> "Reusing a single `g.inFlight` channel across generations would let a fresh
> `Start()` inherit a partially (or fully) occupied semaphore from the
> just-stopped generation."

`Stop()` waits only for `run()` to exit, never for outstanding `fireRequest`
goroutines, so a hung target's in-flight requests hold slots for up to
`requestTimeout` (5s) after `Stop()` returns. Three compliant implementations:

- **One long-lived channel.** A `start()` within 5s of a `stop()` against a slow
  target finds the semaphore full. `run()` fires zero requests;
  `get_status` reports `"running"` with the configured `target_rate` and an
  `achieved_rate` of 0 — indistinguishable from "the target is down", and it
  self-heals after ~5s, so it is intermittent and will be debugged as a target
  problem. Additionally, drops in the new generation are now caused by the *old*
  generation's requests, so `achieved_rate` is cross-generation contaminated —
  defeating AD-23's own reason for splitting target from achieved.
- **A process-wide counter reset on `Start()`.** Satisfies "one limit shared for
  the life of the process" in letter, reinstates the N× accumulation the bullet
  exists to close (retro item 57).
- **Drain on `Stop()`.** `Stop()` now blocks up to `requestTimeout`. That changes
  `Stop()`'s documented semantics and its idempotency timing, and any path that
  calls it under AD-10's per-release in-process lock (teardown, and F4's reset)
  holds that lock for 5s, during which a second lifecycle call gets a 409.

All three obey the new bullet. One is a silent zero-throughput run, one is the
original hole, one is a lock-holding stall.

**Secondary:** `MaxIdleConnsPerHost` is sized from `inFlightCap`
(`workloadgen.go:182,209`) and AD-3's new cap is derived from pool turnover
(F10). Making the bound process-wide while the client stays per-generator (or
vice versa) desynchronises three coupled figures across two ADs.

**Fix.** Tighten AD-23's new bullet to state the acquisition semantics for a new
generation explicitly: that a `start()` finding the shared bound occupied by a
previous generation's in-flight requests **drops** (consistent with the pacer's
existing drop-not-queue rule) and that this is **reported** — a distinct
`get_status` field or log, so a zero achieved rate is attributable to the
generator's own residual load rather than the target. Also state that drops are
attributed to the generation whose pacer issued them, and cross-reference AD-3
for the pool-sizing coupling.

---

### F12 — AD-25's EWMA has no stated scope or parameters, which reintroduces the exact variation AD-25 prevents (high)

**AD basis:** AD-25 ("derived from the pod's own measurement (an EWMA of the inner
handler's duration, excluding the dial's own burn)"; *Prevents*: "per-service
variation in what a capacity factor means, which would make one preset
uncomparable with another").

**Scenario.** `catalog` serves a Redis hit and a Postgres miss through the same
dialled handler (AD-7: Redis is checked before Postgres on every read), with
order-of-magnitude different durations.

- Author A keeps one EWMA per service. The burn applied to a 1ms cache hit is
  computed from a mean inflated by 20ms misses, so the *same* table produces a
  different effective capacity curve for a cache-warm pod than for a cache-cold
  one — and the curve depends on the load mix, which Story 8.7 holds constant only
  across runtimes, not across cache states.
- Author B keeps one EWMA per route. Now `frontend` (one dialled route) and
  `catalog` (several) have structurally different dials, and a preset calibrated
  on one is not transferable — precisely AD-25's stated *Prevents*.

Unspecified alongside it: the EWMA's smoothing factor, its own warm-up (how many
samples before the burn applies — Story 8.4 says none on the first request, but
not on the second through hundredth), and whether the sample is wall-clock or CPU
time. All of these move the measured curve, so CAP-8's overlay tolerance ends up
absorbing an implementation artifact rather than a measurement.

A feedback loop is also unaddressed: `s` includes the handler's *genuinely* cold
behaviour (cold connection pool, cold cache), so the dial amplifies real
cold-start non-linearly early on — the dial's declared curve and the measured
curve then diverge most exactly where CAP-8 validates them.

**Fix.** Tighten AD-25 to pin the EWMA's scope (recommended: one per dialled
service, explicitly, since a preset is a per-service artifact), its smoothing
factor and minimum-sample behaviour as rendered config values, and the clock it
samples. State the cold-`s` amplification as a known property so CAP-8's tolerance
is set with it in view.

---

### F13 — The dial's curve and the measured curve have no shared origin on either axis (high)

**AD basis:** AD-25 ("seconds since start and/or requests handled"); SPEC CAP-3
("Per-second rows carry both seconds since start and request count"); CAP-8 ("the
CAP-3 report overlays the dial's curve on the measured curve").

**Scenario.** An overlay requires both curves on the same axes. Neither axis has a
defined origin.

- **Time.** The dial's clock starts at *process* start (`internal/warmup` reads its
  own `time.Now()`); the tool's `t=0` can reasonably be the pod's `creationTimestamp`,
  the container's `startedAt`, or the Ready transition. AD-24 reads `pending` and
  `starting` from the Kubernetes API, so the tool naturally anchors on the API while
  the dial anchors on itself. An in-place container restart (AD-18 already notes
  these happen and are not reconciled) resets the dial's clock without changing the
  pod's creation timestamp — the overlay then shows a pod warming *before* it
  started, or warming twice.
- **Requests.** The dial counts requests entering the dialled handler — for
  `frontend` that is `POST /orders` **only**, per Story 8.4. The tool counts the
  pod's `cloudbench_requests_offered_total`, which is every route `metricsmw` sees.
  Two different numbers labelled "request count" on the same x-axis; the gap grows
  the moment a service gains a second domain route.

Author A overlays on API-derived time and Prometheus-derived counts; Author B
overlays on dial-logged time and dial-logged counts. Both are reasonable, both
obey every AD, and the two overlays disagree about whether the dial matches the
measurement — which is CAP-8's acceptance criterion.

**Fix.** AD-27 (or an AD-24 tightening): fix one origin for each axis and require
both producers to emit it. Recommended: time origin = the container's `startedAt`
from the Kubernetes API, which the dial can be told (it already reads
`os.Hostname()`; it must not *infer* the origin), and request count = the pod's
`requests_offered_total` delta since that origin, with the dial logging the same
counter basis rather than its own private count.

---

### F14 — Where a named preset expands is unowned between Stories 8.4 and 8.7 (medium-high)

**AD basis:** AD-25 ("Every value comes from Helm configuration"; "no preset ships
before the runs that produced it are recorded (CAP-8)"); Consistency Conventions
(config = flags plus mounted YAML rendered by the chart).

**Scenario.** CAP-8 ships named presets (`off`, `go-like`, `node-like`, `jvm-like`).
Story 8.4 ships the mechanism with "no preset or default ramp values". Nothing says
where a preset *name* becomes a table.

- Author A (chart): presets are values aliases or chart files; `warmup.preset:
  jvm-like` expands in `_warmup.tpl`. Compliant with "every value comes from Helm
  configuration".
- Author B (Go): presets are built-in tables in `internal/warmup`. Also defensible
  (the dial is the thing that knows the shape) — and it puts tuning figures inside
  the binary, which AD-25's own sentence and this epic's no-invented-numbers
  constraint both forbid.

Compounding: "the runs that produced it are recorded" names no format, so the
provenance record and the overlay's input can be two different schemas, and the
overlay cannot assert that the preset it drew came from the runs it cites.

**Fix.** State in AD-25 that preset expansion happens in exactly one place (the
chart), that a preset is a rendered table like any other, and that each preset
carries a machine-readable provenance record in the same schema CAP-3's report
reads.

---

### F15 — `checksum/warmup-config` can roll pods an autoscaler owns, mid-run (medium)

**AD basis:** AD-25 ("With the dial off ... the rendered manifests are byte-for-byte
today's"); Story 8.4 (checksum annotation, "without it a config-only `helm upgrade`
never rolls the pod"); CAP-5 (the autoscaler-owned flag guards `Lifecycle.scale`).

**Scenario.** Enabling the dial for `catalog` changes the shared `warmup-config`
ConfigMap. Author A puts `checksum/warmup-config` on all three Deployments whenever
the ConfigMap exists (simpler, and still "byte-for-byte today's" when the dial is
globally off — AD-25's letter). Author B guards each annotation on that service's own
`warmup.enabled` (Story 8.4's reading). Under A, turning on `catalog`'s dial rolls
`frontend`'s and `checkout`'s pods too — during a run, destroying the warm baseline
CAP-4 just established and resetting pod ages the CAP-3 report is measuring.
Story 8.8's flag does not catch this: it guards `scale`, not a chart-driven rollout.

**Fix.** State the per-service guard explicitly in AD-25 (or AD-26, with the other
render-time rules): a service's manifest changes only when that service's own
warm-up config changes. Consider noting that a chart upgrade during a run is itself
a replica-mutating event the autoscaler-owned flag does not cover.

---

### F16 — AD-24 binds a repository CloudBench may not import and cannot govern (medium)

**AD basis:** AD-24 ("**Binds:** ... every consumer of a pod's warm-up state,
including DRAKE"; "one stage vocabulary, shared with DRAKE AD-9"); SPEC Non-goals
("the benchmark never imports DRAKE"); SPEC Constraints ("Per-pod rate alone is
not a warmed signal (CB AD-3)").

**Scenario.** AD-24 declares a shared vocabulary with an external consumer, with no
shared artifact to carry it — no schema file, no versioned JSON contract, only prose
in two repositories. Two consequences:

1. DRAKE AD-9 detects a warming pod by **per-pod served rate**, which this SPEC's own
   constraint rejects as a warmed signal because of AD-3. So the two "owners" of the
   pod-stage entity disagree on the detection mechanism while AD-24 asserts they share
   a vocabulary defined "by meaning only, never by detection mechanism". Meaning-only
   sharing is exactly what lets the two diverge in practice while both claim compliance.
2. F2's spelling problem crosses the repo boundary, where no test can catch it.

**Fix.** Either narrow AD-24's *Binds* to CloudBench's own consumers and state that
DRAKE consumes the serialized contract (naming the file that defines it, owned here),
or keep DRAKE in *Binds* and add that contract as a versioned artifact in this repo.
Also record, as a known divergence, that DRAKE AD-9's detection signal is one this
SPEC rejects.

---

### F17 — AD-16 versus CAP-4: the reset must report a derived state on an interface response (medium)

**AD basis:** AD-16 ("Metadata and Metrics responses carry only declared or measured
values, never a derived state label. No component computes or exposes a health
classification"); AD-24 ("no component derives a health classification from a stage");
SPEC CAP-4 success ("the application reports N ready and **warmed** replicas").

**Scenario.** `warm` is a judgement derived from measurements against configurable
thresholds — structurally the same kind of object AD-16 keeps out of responses, even
though AD-24 insists it is a stage and not a health label. Author A (AD-16 reading)
keeps the judgement in the tool's output and logs only, so the reset reports replica
counts and the operator must run the tool to confirm warmth — CAP-4's criterion is
then unreadable from the reset. Author B returns `warmed: N` on the reset's response,
which is a derived label on a control-plane response. Nothing in the spine
distinguishes the two.

**Fix.** Add an explicit carve-out: a *stage* (AD-24's four values) may appear on the
reset/episode response and in the tool's output, carrying the thresholds that produced
it; a *health classification* may not, anywhere. Say it in AD-16, not only AD-24, since
AD-16 is where an implementer looks.

---

## Proposed AD changes

| # | Action | Closes |
| --- | --- | --- |
| 1 | **New AD-27 — Warmed judgement: one implementation, one baseline, one threshold artifact.** The judgement lives in exactly one neutral importable package consumed by the delay tool, the reset path and the overlay. The warm baseline is a supplied, recorded reference (live median only refreshes it); an empty warm set is a named error, never an indefinite wait. Thresholds and window are one named artifact, recorded in every output that reports a stage. Fixes the time and request-count origins for both curves. | F1, F3, F13 (and the base case under F4) |
| 2 | **Tighten AD-24 — serialized stage contract.** One field name (`stage`), exact literal spellings, required `detail` + `capacity_factor` + `source` (`measured`/`declared`) in one event namespace. Reconcile SPEC CAP-2's "phase" and Story 8.4's `phase` vocabulary to it before 8.4 is implemented. Narrow *Binds* re DRAKE, or add the contract as a versioned artifact here. | F2, F16 |
| 3 | **Tighten AD-25 — termination, effect-based knob rule, EWMA, presets.** State the terminal rule (time axis completes ⇒ factor 1) separately from the interior min rule; require the CPU table's minimum capacity < 1 whenever a request-time knob is configured, enforced at **both** render and load time; pin the EWMA's scope, smoothing factor, minimum samples and clock as rendered values; put preset expansion in the chart only, with machine-readable provenance; acknowledge per-replica warm-up inequality under AD-3. | F5, F6, F12, F14 |
| 4 | **Tighten AD-26 — correct the formula and the fields it reads.** Budget = `initialDelaySeconds + (failureThreshold − 1) × periodSeconds`, less a stated `timeoutSeconds` allowance; bound against the **tighter of liveness and readiness**; require every dialled service's probe fields (including `failureThreshold` and `timeoutSeconds`) to be explicitly rendered from one place both the probe and the guard read; fix the burn's unit as wall-clock and relate it to the rendered CPU limit; bound the per-request cost by a rendered floor on the table's minimum capacity. | F7, F8 |
| 5 | **Tighten AD-3's new bullet — scope, behaviour at the cap, one owner.** Cap is per-process and per-destination-service, both stated; the per-destination-pod invariant is recorded as unenforceable for a replicated client rather than claimed; behaviour at the cap is age-drift only (never block, never fail); one config path covering `frontend` as well as the generator; the ~470/s figure carries its measurement provenance; cross-reference AD-23's ceiling. | F9, F10 |
| 6 | **Tighten AD-23's new bullet — acquisition semantics across generations.** A `start()` that finds the shared bound held by a prior generation's in-flight requests **drops** (consistent with the pacer) and that condition is reported distinctly, so a zero achieved rate is attributable; drops are attributed to the issuing generation; pool sizing's coupling to AD-3 is named. | F11 |
| 7 | **Tighten AD-25/AD-26 — per-service manifest blast radius.** A service's rendered manifest changes only when that service's own warm-up config changes; note that a chart upgrade during a run mutates pods the autoscaler-owned flag does not guard. | F15 |
| 8 | **Amend AD-16 — stage carve-out.** A stage may appear on a response with the thresholds that produced it; a health classification may not, anywhere. | F17 |

## Cross-references worth recording

- AGENTS.md pitfall ("when a new startup/request/concurrency pattern structurally
  resembles something a previous epic's retrospective already flagged, cross-reference
  that retro explicitly"): F8 is the **third** face of the startup-step-versus-probe
  race (Epic 2 Finding A, Epic 3 Finding A) — AD-26 already cites both for liveness;
  readiness and the CPU limit are the new faces and are not yet cited.
- AGENTS.md pitfall ("when a directing artifact tells a later story to cover something,
  and that story correctly determines it's not required, update the directing artifact
  too"): F2 is the inverse — AD-24 landed *after* Story 8.4 was drafted, so the story's
  `phase` vocabulary now contradicts the AD that governs it. The story, SPEC CAP-2 and
  `stories.yaml` all need the correction, not just one of them.
- Story 8.4's own Code Map flags `expandRamp` as "the only interpolation in the repo,
  but ... in `package main` and not importable". F3 is the same mistake about to be
  repeated with something far more load-bearing than interpolation.
