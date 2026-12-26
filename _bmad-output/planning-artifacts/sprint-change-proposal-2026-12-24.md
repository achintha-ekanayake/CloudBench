# Sprint Change Proposal — Story 10.4, the controlled instability experiment

**Date:** 2026-12-24; revised 2026-12-25 (r2, r3, r4) against researcher review
**Story:** 10.4, the latency baseline at the reference load (`spec-calibration-records`, Epic 10)
**Status:** APPROVED 2026-12-25 as a staged implementation, with boundaries (§9).
Story 10.4a is **implemented and verified** (§8). Everything else awaits separate approval.
**Scope:** the controlled instability experiment, the detection-floor requirement,
and the run-classification defect found by independent review.

**The approved registration requirement is UNCHANGED and is not in scope.**
`sprint-change-proposal-2026-12-23.md:105-107` (approved, committed `b1925a4`)
requires, per runtime, both 29 admissible clean runs with zero joint-gate
failures **and** a verified instability ladder establishing a detection floor,
before any threshold is registered, any baseline measured, or CAP-4 restored.
NOT ESTABLISHED remains a publishable finding that **blocks registration**.

Frozen and untouched by this proposal: all threshold values, the plan hash
`b080e05fda96`, every recorded verdict, and the registration requirements.

---

## 0. Revision history and withdrawn claims

| revision | claim | status |
|---|---|---|
| r1 | "python's response is monotone in the disturbance actually delivered" | **WITHDRAWN** (r2). Reached by ordering runs by the amplitude gate's own statistic — circular. |
| r1 | falling p95 means warm-up; rising means saturation | **WITHDRAWN** (r2). No evidence in this corpus ties direction to mechanism. |
| r2 | control noise floor F: go 0.001911 ms, python 0.005765 ms | **SUPERSEDED** (r3). Computed over *all* control runs including eight that are inadmissible for carrying no run class. Admissible-only: **go 0.000376, python 0.006245**. |
| r2 | python regime B spread 0.043194 ms (n=8) | **SUPERSEDED** (r3). Contaminated by the inadmissible `20261223T034309Z-python-validation-r1`. Admissible-only: **0.002573 ms (n=7)**. |
| r2 | the 25 s injection carries "~1.5 independent observations" | **WITHDRAWN** (r3). That was `n/W`, which assumes window overlap is the only source of dependence. Measured from the controls' own autocorrelation, a 15 s segment carries `n_eff` ≈ **5.35 (go), 4.45 (python)**. The crude figure was too pessimistic, and the correction cuts against my own earlier argument. |
| r2 | python's floor is bracketed in (2.38, 2.96] MME | **DEMOTED** (r3) to an exploratory observation that must not be read as a floor (§2.11, P3). |
| r3 | the twelve historical 95% intervals, and every "no meaningful effect" / equivalence claim resting on them | **WITHDRAWN** (r4). The declared block length `L = 2W = 20 s` exceeds the 15-sample injected segment, so the resampler drew `max(1, 15 // 20) = 1` block starting at `randrange(0, max(1, -4)) = 0` and returned the during segment **unchanged on every replicate**. Only the pre segment varied, so the intervals describe uncertainty in the pre segment alone. No equivalence was ever established. §2.4 is restated without them. |
| r2 | MME uses the clean corpus "within one regime" | **CORRECTED** (r3). That was a retrospective selection of the favourable regime. MME now takes the **larger** spread across regimes (P1). |

---

## 1. Issue summary

Two distinct problems, found at different times.

**Problem A — the instability ladder established a detection floor for no
runtime.** The A arm completed 2026-12-23: 32 of 32 slots, zero harness faults,
17 TRUE POSITIVE / 7 MISSED DETECTION / 5 CORRECT NEGATIVE / 3 FALSE POSITIVE
under the protocol in force. Intervention B was deferred before the arm ran,
its three declared magnitudes having measured 7.90, 6.88 and 6.87 cores —
saturated and non-monotone.

**Problem B — the validation reporter miscounts both arms.** Found by
independent review on 2026-12-25. Instability runs carry both `validation-run`
and `instability-case`; `report_validation.py` tests `validation-run` first, so
injected runs are counted as clean ones. Full impact in §2.1.

Issue type: **failed approach requiring a different solution** (A), plus a
**defect in a shipped tool** (B). Neither is a demonstrated defect in the two
frozen gates.

Java and Node clean-arm failures remain **out of scope** by instruction.
Findings §2.8 and §2.9 concern go and python runs that **passed**, and are in
scope for that reason; their root causes are not.

---

## 2. Findings

### 2.1 DEFECT — the validation reporter counts injected runs as clean runs

**Mechanism.** `report_validation.py:57` tests `"validation-run" in conds`
before `:69` tests `"instability-case" in conds`. Instability runs carry both,
so the `elif` is unreachable for every instability run recorded after the arm's
run-class declaration was added.

**Marker census across the 188 run directories carrying a record:**

| group | `validation-run` | `instability-case` | count | where it lands |
|---|---|---|---|---|
| clean validation runs | yes | no | 61 | clean arm — correct |
| instability runs, pre-fix | no | yes | 11 | ladder — correct, all INADMISSIBLE |
| instability runs, post-fix | **yes** | **yes** | **45** | **clean arm — WRONG** |
| other (tuning, bootstrap, diagnostics) | no | no | 71 | neither — correct |

**Root cause, and why it is instructive.** Amendment A7 made run-class
declaration exclusive, and `accept_run` refuses a run declaring none: the 11
pre-fix instability runs are INADMISSIBLE with *"exactly one run class declared:
none"*. The ladder was therefore changed mid-campaign to declare
`validation-run,instability-case`. That fixed admissibility and simultaneously
broke every consumer filtering on `validation-run` alone. **The fix for one
defect created the other.**

It also violates a frozen declaration rather than exploiting an ambiguity.
`validation_plan.py:283` already states that instability cases *"carry
`instability-case` and are barred from band fitting, **from the validation
statistics** and from every published baseline alike"*. `records.py:1699` lists
`RUN_CLASSES = ("tuning-run", "validation-run", "baseline-run")` —
`instability-case` is deliberately a **marker, not a class**. The reporter
treats a class marker as if it discriminated the arms.

**Impact, measured by recomputing both ways over the runs on disk:**

| runtime | REPORTED (as shipped) | CORRECT (clean runs only) |
|---|---|---|
| go | 37 passing, 4 invalid → "COMPLETE, bound **7.78%**" | **29 passing, 0 invalid** → COMPLETE, bound **9.81%** |
| python | 32 passing, 6 invalid → **"REJECTED by `…182042Z-python-instability-A80-r2` — arm stopped"** | **29 passing, 1 invalid, 0 rejections** → **COMPLETE, bound 9.81%** |
| java | 0 passing, "REJECTED by `…173905Z-java-instability-A80-r2`" | 0 passing, truly rejected by **`20261223T041410Z-java-validation-r1`** |
| node | 1 passing, "REJECTED by `…180011Z-node-instability-A80-r2`" | 0 passing, truly rejected by **`20261223T040717Z-node-validation-r1`** |

Four separate harms:

1. **go's confidence bound was falsely strengthened**, 9.81% → 7.78%, by eight
   injected runs inflating `n` from 29 to 37.
2. **python was falsely reported rejected and its arm stopped**, on an injected
   run, when its clean arm is in fact complete at 29/29 with zero rejections.
3. **java's and node's rejections were mis-attributed** to instability runs.
   This is a *second* defect in the same block: `rejected_by` is assigned rather
   than short-circuited, so the **last** rejection in sort order wins, although
   the plan declares early termination on the **first**.
4. **The ladder report shows 11 of 56 instability runs** — only the pre-fix
   ones, all correctly INADMISSIBLE. The entire counted A arm is invisible to
   it, so the report reads "11 classified run(s)" while 32 counted runs exist.

**Consumer audit — every reader of these markers:**

| consumer | reads | verdict |
|---|---|---|
| `report_validation.py:57,69` | `validation-run`, `instability-case` | **DEFECTIVE** — all four harms above |
| `run-validation-campaign.sh:89` | `validation-run`, no `instability-case` exclusion | **DEFECTIVE, latent.** The resume counter would count injected runs toward the 29 and could stop a runtime's arm on one. It did not bite because the clean arm completed before the instability arm ran; it would bite on any resume from now on. |
| `records.py:1111` (baseline verification) | `baseline-run`, `tuning-run` | unaffected — instability runs carry neither |
| `records.py:1368,1412,1420` (band fitting) | `tuning-run` | unaffected, same reason |
| `records.py:1699` `RUN_CLASSES` | — | **correct**, and is the authority the two defects contradict |
| `validation_plan.py:279-283` | — | **correct**, declares the bar the two defects break |
| `accept_run.judge` | takes one run id; performs no corpus classification | unaffected |

**Consequence for this proposal's own figures:** every number in §2.2-§2.11 was
produced by calling `accept_run.judge` and `records._comparable_series`
per run id, never through `report_validation.py`. The 29/29 counts, the 9.81%
bounds and every gate statistic are therefore **unaffected by this defect** —
they are the figures the corrected reporter will produce. The r3 corrections in
§0 come from a different cause: missing admissibility filtering in my own
analysis scripts, which §2.2 now applies.

### 2.2 The admissible clean corpus, reconciled

Recomputed with `instability-case` excluded and admissibility enforced:

| runtime | admissible | inadmissible | dropped run and reason |
|---|---|---|---|
| go | **29** | 0 | — |
| python | **29** | 1 | `20261223T034309Z-python-validation-r1`, check *"zero restarts"*: `before=2 after=0`; window mean 0.937144 ms |

This matches the independent review's count and split. Every regime statistic,
MME input and derived claim below is recomputed on this corpus only.

### 2.3 What the existing evidence does and does not establish

| claim | status | basis |
|---|---|---|
| **C1 — threshold implementation correctness.** Each gate computes its declared statistic over the declared window and compares it to its frozen threshold correctly. | **ESTABLISHED** | Every gate statistic recomputed from disk. No run fires without exceeding its threshold; none stays silent while exceeding it. |
| **C2 — sensitivity to instability.** A gate fires when a disturbance that would corrupt a baseline reaches the measured quantity. | **NOT ESTABLISHED for any runtime** | Requires independent characterisation of what was delivered; the arm had none (§2.6). |

Ordering python's runs by window range shows only C1: window range **is** the
amplitude gate's statistic, so "it fired exactly when its range exceeded 0.1"
restates the gate's definition. The same applies to the clean arm — **29 runs
with zero joint-gate failures is compatible with a gate that never fires**,
which would earn the identical bound and give zero protection. §2.8 shows this
is not a hypothetical worry in this corpus.

### 2.4 The effect witness: the measured cross-tabulation

Witness specified in P2; `F` and MME derived in P1. **No confidence interval is
quoted.** The r3 intervals were computed with a block length longer than the
segment they resampled and are withdrawn (§0); the comparison that survives
needs no bootstrap.

**The surviving reference is a size-matched sham comparison — DESCRIPTIVE, not
a test.** `F(R)` is the 95th percentile of |HL| over sham injections slid across
that runtime's admissible controls, on segments of exactly the same sizes as the
real ones (100 pre, 15 during).

r3 called exceeding `F(R)` "a one-sided test at ~5%". **That claim is withdrawn
(r4).** The 172 sham values per runtime come from 86 overlapping placements
across **two** control runs, so they are heavily dependent and the between-run
component rests on one degree of freedom; and no coverage check has confirmed
that a threshold at this quantile rejects ~5% of undisturbed segments. The
figures stand as measurements; the stated error rate does not. `F(R)` orders a
run's shift against what undisturbed runs of that runtime exhibited, and nothing
more. Restoring a test claim is O1's work and needs more than two controls.

**Regime membership is published with every row (added 2026-12-26), as §2.8
requires.** It was missing, and what it shows is a fourth objection to `F`
larger than the dependence one above.

| run | window-mean p95 | regime verdict | σ̂ from level A | HL (ms) | /F (descriptive) | /MME (is it meaningful?) | gate |
|---|---|---|---|---|---|---|---|
| python control0-r1 | 0.900071 | INTERMEDIATE | +6.8 | — | — | — | — |
| python control0-r2 | 0.901536 | INTERMEDIATE | +7.1 | — | — | — | — |
| python A40-r1 | 0.914082 | INTERMEDIATE | +9.8 | −0.041786 | 6.69 | 2.384 | **silent** |
| python A20-r2 | 0.854225 | UNSEEN | −3.2 | −0.051917 | 8.31 | 2.962 | FIRED |
| python A40-r2 | 0.848322 | UNSEEN | −4.5 | −0.097793 | 15.66 | 5.580 | FIRED |
| python A80-r1 | 0.847509 | UNSEEN | −4.7 | −0.186183 | 29.81 | 10.624 | FIRED |
| python A80-r2 | 0.831272 | UNSEEN | −8.2 | −0.205089 | 32.84 | 11.703 | FIRED |
| python A20-r1 | 0.908232 | INTERMEDIATE | +8.6 | −0.004692 | **0.75** | 0.268 | **FIRED** |

> **Not one python run in this arm is regime A** — and the two groups sit on
> **opposite sides of it**. The controls that define `F(python)` are 6.8σ and
> 7.1σ **above** level A; four of the six injected runs are 3.2σ–8.2σ **below**
> it. The null and the runs it judges differ in baseline level by ~0.05 ms,
> which is **half the entire A-to-B separation**.
>
> Since python's fluctuation scale is strongly level-dependent (regime A
> spread 0.0175 against regime B's 0.0026 — 6.8×), a null estimated at one
> level is not the null of another. **`F(python)` is therefore not a
> like-for-like reference for these runs**, independently of the dependence,
> the two-run base and the missing coverage check already recorded. This is
> measured, not inferred.
>
> go's arm is less affected but not clean: `154702Z` is INTERMEDIATE at 5.8σ
> while `155356Z` is regime A at 2.6σ, so one of the two controls behind
> `F(go)` is itself off-regime. Both exceed regime A's observed *maximum*
> (0.242422) in raw value; only one exceeds the 3σ̂ tolerance.
>
> **Consequence:** every ratio in the `/F` column should be treated as **not
> interpretable** until a like-for-level control set exists. That is 10.4c's
> work and is added to its brief.
>
> **The descriptive ordering that survives §7.1 — *"go delivered nothing
> comparable to python's shifts"* — rests on the MME column, which is
> independent of `F`, and it has been recomputed rather than restated.**
> MME is the larger regime range per runtime: **MME_go = 0.001930**,
> **MME_python = 0.017525**. All twelve `/MME` ratios reproduce to three
> decimals from `|HL| ÷ MME`. The ordering is unambiguous:
>
> | | max `/MME` | reading |
> |---|---|---|
> | go | **0.976** (A80-r1) | **every** go injection delivered *less* than one minimum meaningful effect |
> | python | **11.703** (A80-r2) | reaches twelve times it |
>
> A 12× gap between the two runtimes' largest delivered effects, with go's
> maximum still below the threshold of meaningfulness. That conclusion needs
> no `F` and no control set, and it is unaffected by everything above.
| go A40-r1 | −0.000187 | 0.50 | 0.097 | silent |
| go A20-r2 | −0.000341 | 0.91 | 0.177 | silent |
| go A20-r1 | −0.000458 | 1.22 | 0.237 | silent |
| go A40-r2 | −0.000471 | 1.25 | 0.244 | silent |
| go A80-r2 | −0.001737 | 4.62 | 0.900 | silent |
| go A80-r1 | −0.001884 | 5.01 | 0.976 | silent |

Three readings, with the claims the evidence supports and no more:

1. **go produced zero verified disturbances.** Not one of six reached MME. Two
   runs (A80) sit ~5× above the sham reference, so *something* moved —
   but at 0.90 and 0.98 of MME it is smaller than the run-to-run variation of
   the published figure, so it could not corrupt a baseline. **No claim is made
   that go's p95 was unaffected**; the claim is only that no disturbance large
   enough to matter was delivered, so these six runs carry no information about
   gate sensitivity in either direction. Establishing *absence* of an effect
   needs an equivalence test, and the data cannot currently support one (O1).
2. **python's gate response is discordant in both directions.** The 2.384× MME
   disturbance (6.69× the sham reference) was met with silence; the 0.268× run,
   which does not even reach that reference at 0.75×, fired.
3. **Detectable and meaningful are different questions**, and separating them is
   what `F` and `S` are for. go A80 is detectable and not meaningful; python
   A20-r1 is neither, yet fired.

### 2.5 DESIGN DEFECT 1 — the magnitude axis does not control the delivered effect

Intervention A grades **offered req/s**; the gates consume **p95**. The transfer
function is runtime-specific and, within one runtime, not reproducible:

- python's two A20 repeats delivered **0.268× and 2.962× MME** — an 11-fold
  difference at the same declared magnitude, straddling the threshold.
- **Adjacent rungs are inverted**: A40-r1 delivered 2.384× while A20-r2
  delivered 2.962×. The declared ladder is not monotone in what it delivers.
- go's entire declared ladder, up to a verified +79.97 req/s (+40%), stayed
  below 1× MME throughout.

A ladder whose rungs are not separated in the quantity reaching the detector
cannot grade a detector, however carefully its verdicts are recorded.

### 2.6 DESIGN DEFECT 2 — the witness proves delivery, not disturbance

A's witness reads served rate; B's reads competitor CPU. Both prove the
**actuator** acted. Neither shows a disturbance reached the measured quantity.
So "applied, nothing happened" and "p95 moved, the gate missed it" — opposite
findings — were recorded identically.

`validation-plan.json` already declares the verdict covering the first case,
INEFFECTIVE INTERVENTION, and it could not fire: its condition is
`intervention_verified = false`, and the actuator witness verified true.

The plan's requirement that the witness be *"INDEPENDENT of p95, so the
verification does not read the statistic under test"* was implemented as
independence from the **observable**. It should have been independence from the
**statistic under test**. Reading p95 through a functional neither gate computes
is not circular; verifying by a gate's verdict would be. **This is a change to
an approved requirement and is recorded as post-observation amendment A10
(P8), not presented as the original intent.**

### 2.7 DESIGN DEFECT 3 — the injection is too short, and defect 4 — B was never graded

Every instability run used `bootstrap.yaml`: 1 s cadence, **10 s** trailing
observation window, 4 m duration, injection 160-185 s.

Measured consequences (§P5 for the statistics):

- Consecutive p95 readings share 9/10 of their traffic; residual
  autocorrelation persists past one window (go: lag-1 +0.93, lag-10 +0.10,
  lag-20 +0.01; python: +0.85, −0.09, −0.12, and **−0.30 at lag 30**).
- The 15-sample injected segment carries `n_eff` ≈ 5.35 (go) and 4.45 (python)
  by the controls' own autocorrelation. Workable but thin, and for python
  `n_eff` grows strongly sub-linearly: 6.20 at 50 s, 16.99 at 100 s.
- A step in true latency appears as a ramp over 10 s, attenuating a
  per-transition statistic by roughly 1/10 of the step.

This is uniform across runtimes and so is **not** an explanation of the
go/python difference. It is a precision limit, and it sets a hard requirement
on segment length (P2).

**Scope condition to publish with any floor:** the gates were frozen, the clean
arm run and the instability arm run **all at the 10 s bootstrap window**. The
per-runtime artifacts declare 30 s (python), 60 s (go), 105 s (node), 150 s
(java). A floor established here is conditional on the 10 s window.

**Defect 4 — intervention B's axis saturated before it was checked.** B's
magnitudes are replica counts of a single-threaded busy loop with **no CPU
request or limit**, delivering 7.90 / 6.88 / 6.87 cores: the node's available
CPU fair-shared, not a property of the competitor. Its monotonicity in its own
witness was never measured before the arm was scheduled.

### 2.8 FINDING — the measured quantity shifts between regimes, and the mechanism cannot be established from existing evidence

Mean selected-window p95 over the **admissible** clean runs, split at the
largest consecutive gap in campaign order (a changepoint, not a value cut):

| runtime | regime A | regime B | ratio |
|---|---|---|---|
| go | n=22, median 0.242262 ms, spread 0.000302 (0.125%) | n=7, median 0.470469 ms, spread 0.001930 (0.410%) | **1.94×** |
| python | n=22, median 0.868962 ms, spread 0.017525 (2.017%) | n=7, median 0.979196 ms, spread 0.002573 (0.263%) | 1.13× |

Both runtimes step within one shared 6.9-minute window on 2026-12-23 --
(09:03:47, 09:10:41) UTC, the intersection of their two brackets; an earlier
draft named 09:17, which is go's later bracketing run and not a shared
instant -- with identical image
digest and CPU limit. No recorded environment field distinguishes the regimes;
load average at the step (1.35) sits inside the range seen throughout. **The
state reverted before the instability arm**: go's 11:06 and 11:13 controls sit
at 0.470, its 15:47 controls and all six counted interventions at 0.242. So it
is intermittent and uncontrolled, not a one-way change.

The two go levels **straddle the 0.25 ms histogram bucket boundary**
(`metricsmw` boundary 0.00025 s): 0.2423 ms in (0.1, 0.25], 0.4705 ms in
(0.25, 0.5]. python's levels both sit inside (0.5, 1.0] and its shift is 13%
rather than 94%. That is *consistent with* one modest underlying change
amplified for go by proximity to a bucket edge — the Story 10.1 defect class
that `metricsmw.go:51` still claims is resolved.

**The mechanism cannot be confirmed from the evidence on disk.** The recorder
reads each scrape's cumulative bucket counts, computes p95 from two scrapes
(`recorder.go:537`) and **discards the counts**: neither
`scaleout-samples-*.jsonl` nor `scaleout-events-*.jsonl` carries any bucket or
histogram field, and nothing else persists them. The bucket-edge hypothesis is
therefore **untestable against the existing corpus**, and confirming or refuting
it requires new instrumentation. This is why §3 makes it a prerequisite
investigation with its own diagnostic requirements (I2), not a side note.

Two consequences bear on this proposal regardless of mechanism:

- **This is the concrete form of the concern about clean-arm evidence.** 29 go
  runs were accepted with zero joint-gate failures across a 94% shift in the
  published statistic. Both gates are within-run; neither can see between-run
  non-stationarity. Clean-arm acceptance is demonstrably not protection — by
  measurement, not argument.
- **MME must not be computed from a selected regime.** P1 now takes the larger
  spread across regimes. Regimes are neither pooled nor chosen.

### 2.9 FINDING — only downward disturbances were ever delivered

Every delivered effect in §2.4 is **negative**: where the intervention reached
p95 at all, latency *fell*; across all 24 interventions, 20 moved p95 down. No
mechanism is asserted. Two consequences:

- Any floor the arm could have established would be a floor for **downward**
  level shifts only.
- go's counted runs sit ~3% below the 0.25 ms bucket edge, so a downward shift
  moves away from the edge and stays inside one bucket, while an upward shift
  past ~3% would cross it. Whatever go's true sensitivity, the arm explored the
  direction in which its *reported* statistic responds least.

Direction matters for designing the **experiment**; it is not an argument for a
signed gate.

### 2.10 NOT a defect — the unsigned gate

The unsigned gate is **appropriate**, on a mechanism-free argument: for baseline
validity the question is whether the selected window is a trustworthy estimate
of one steady state, and a window whose level moves is not a single regime
**whichever way it moved**. A single figure drawn from it describes neither end.
That is sufficient and needs no claim about causes.

Direction is **recorded diagnostically** on every run, so a reader can see which
way a refusal came from, and must not become a condition for refusing. Measured
drift over the clean-arm accepted windows, diagnostic only: go net drift −0.66%
to +1.57%, monotone fraction 0.46-0.56; python −2.48% to +3.18%, 0.45-0.56.

### 2.11 What instability should mean, and what the floor is today

**Proposed definition:** the selected window is unstable if it is not a single
stationary regime — if a statistic computed over it does not describe one steady
state. Three distinguishable failure modes:

1. **Level shift / regime change** — addressed by the amplitude gate, and by the
   band gate at the step itself.
2. **Trend / drift** — **unguarded**; diagnostic only per amendment A2.
3. **Excess dispersion** — addressed by the amplitude gate.

The two registered gates address (1) and (3) *by construction*; whether they do
so *sensitively* is C2, still open. §2.8 adds a fourth mode — between-run
non-stationarity — which no within-run gate of any design can see. None is
closed here; adding a gate would change a frozen scheme mid-campaign (P7).

**The floor today, stated per P3 and not beyond it:**

- **go: NOT ESTABLISHED, with no verified lower bound.** No intervention
  produced a verified disturbance, so there is nothing a bound could rest on.
  Reported separately as an observation: the largest *observed* effect was
  0.976× MME (A80-r1), which is itself not a verified disturbance.
- **python: NOT ESTABLISHED.** Five verified disturbances exist, but the rungs
  are inverted (§2.5), each delivered level has a single observation, and one
  verified disturbance went undetected. The ordering 0.268 fired / 2.384 silent
  / 2.962, 5.580, 10.624, 11.703 fired is published as the **response curve**
  and is **an exploratory observation only**. It must not be read, cited or
  recorded as a floor or as a bracket on one.

---

## 3. Prerequisite investigations, and what each blocks

| id | investigation | blocks | why |
|---|---|---|---|
| **I1** | Correct the run-class classification defect and audit its consumers (§2.1, P9) | **implementation** | No report of either arm can be trusted until this is fixed, so no later work can be verified. Smallest and first. |
| **I2** | The between-run regime shift (§2.8): persist per-scrape histogram bucket counts, re-measure, determine whether the measurement is trustworthy and how regimes are identified **prospectively** | **campaign execution** | A ladder run across an unidentified regime change cannot be interpreted: a rung's delivered effect and the regime shift are confounded. The mechanism is untestable on existing evidence. |
| **I3** | Ratify the statistical design: MME estimator, segment lengths, block length, equivalence rule, retry limits, rung assignment (P1, P2, P5) | **campaign execution** | These are pre-registration decisions; fixing them after seeing results is the retrofit the design exists to refuse. |
| **I4** | Per-runtime calibration sweep with published rung-separation evidence (P1) | **campaign execution** | Without it the ladder is ungraded, which is how B was scheduled and how python's rungs inverted. |
| **I5** | Java and Node specificity: control failures (node 1 of 2, java 2 of 2) and clean-arm rejection at run 1 | **registration, for those two runtimes only** | Under the frozen criterion *every negative control passes both gates*, no floor is establishable for them regardless of ladder design. Routed to the separate investigation by instruction. |

**Registration** is blocked by the detection ladder's result itself, after I1-I4,
and additionally by I5 for java and node.

**I2's required diagnostics, since existing evidence cannot settle it:**

1. Persist each scrape's cumulative bucket counts to the sample series, or at
   minimum the counts at the two boundaries bracketing p95, so the interpolation
   can be reconstructed offline. Cardinality cost is nil — these are already
   read in memory and discarded.
2. Record the interpolation inputs alongside the output p95: which bucket the
   quantile fell in, and the fraction across it.
3. Capture host state at a resolution that can resolve a regime: PSI
   `/proc/pressure/cpu` `some avg10`, CPU frequency/thermal state, and
   cgroup throttling counters (`nr_throttled`, `throttled_time`) for the pod's
   own cgroup. Load average at 1-minute resolution demonstrably did not
   distinguish the regimes.
4. A repeated A/B probe: alternate short recordings until at least three
   regime transitions are captured with the above instrumentation, to test
   whether the transition is in the service, the host, or the measurement.
5. Pre-declare a **prospective** regime identifier — a rule evaluated on each
   run's own recorded state, before its gate verdict — so runs can be assigned
   to a regime without looking at the p95 they produced. If no such rule can be
   found, that is itself the finding: the measurement is not trustworthy enough
   to establish a floor, and that goes back to the researcher.

Regimes are **not pooled** and **no regime is selected retrospectively**. Until
I2 reports, MME takes the larger across regimes (P1) and every claim is
published with its regime membership.

---

## 4. Proposed correction

### P1 — One magnitude axis, used by both calibration and validation

**The axis is the delivered p95 level shift measured by P2's effect witness,
in units of that runtime's minimum meaningful effect.** It serves calibration
targets, the response curve and the floor definition, so P1 and P3 cannot
disagree. It is not either gate's statistic.

Its justification is independent of the frozen thresholds: it is disturbance
size relative to the variation the measurement already carries — a property of
the measurement, not of any threshold.

**Minimum meaningful effect, per runtime R:**

> MME(R) = max( F(R), S(R) )
>
> - **F(R)** — the 95th percentile of |HL shift| over sham injections slid
>   across R's **admissible** negative controls. The within-run floor: below it,
>   a shift is indistinguishable from the wobble an undisturbed run shows.
> - **S(R)** — the **largest** full range of mean selected-window p95 across R's
>   admissible clean runs **within any single regime**. The between-run floor:
>   below it, a shift is smaller than the run-to-run variation of the published
>   figure and could not change a published baseline even if every gate ignored
>   it.

**Why the maximum, and why these two terms.** A non-firing gate can only fairly
be called a miss if the disturbance exceeded both ordinary within-run wobble and
ordinary between-run variation; the binding constraint is whichever is larger.
Taking the **largest** regime spread for S, rather than the regime with more
runs, removes the retrospective selection r2 carried. Both terms are measured
from runs that already exist and neither reads a threshold. S is computed over
*admissible* runs irrespective of gate verdict, so it is not conditioned on
having passed the gates under test.

**Estimator justification.** The range is used rather than a standard deviation
because *n* per regime is 7-22, the quantity is a bounded positive latency, and
the operative question is "how far apart can two clean runs of this runtime be",
which the range answers directly and a dispersion estimate answers only through
a distributional assumption. The range is upward-biased in *n*, which is the
conservative direction: a larger MME makes a missed detection harder to claim,
so the estimator errs against the gate's defender. **Limitation to publish:** a
range is not comparable across regimes of different *n* (22 vs 7 here), so the
figure is reported with its *n* and the smaller regime's spread is treated as a
lower bound on that regime's true spread.

**Measured values, admissible evidence only:**

| runtime | F(R) | S(R) | MME(R) | binding term |
|---|---|---|---|---|
| go | 0.000376 ms | 0.001930 ms (regime B, n=7) | **0.001930 ms** (0.797% of 0.242262) | S, between-run |
| python | 0.006245 ms | 0.017525 ms (regime A, n=22) | **0.017525 ms** (2.017% of 0.868962) | S, between-run |

MME is provisional pending I2: if I2 shows the regime shift is a measurement
artifact rather than a change in the service, S(R) is measuring the artifact and
must be re-derived.

**Calibration and validation stay strictly separate.** A per-runtime calibration
sweep finds the actuator setting delivering each target. Its runs carry their own
declared run class — `calibration-run`, added to `RUN_CLASSES` so A7's
exclusivity covers it and P9's corrected consumers exclude it — in their own
directory, barred from the detection corpus, the clean corpus and every published
baseline. No calibration run contributes to a response curve, a floor or an MME.

**Targets:** three rungs at nominally 1×, 3× and 9× MME, spanning an order of
magnitude with one rung near the threshold.

**Rung assignment and separation, pre-declared.** A rung is assigned by its
**calibrated nominal target**, fixed before any detection run. Each detection
run's measured delivered effect is recorded. Rung separation is verified in the
calibration sweep: if adjacent rungs' delivered-effect intervals overlap, the
ladder is **refused as ungraded** and re-calibrated before any detection run.

**If delivered effects still overlap during validation** — as python's did —
the pre-declared handling is: the ladder is reported as **rungs not separated**,
the floor is **NOT ESTABLISHED by rung**, and the response curve is published on
measured effect as an **exploratory** result. Runs are **not** re-binned by
measured effect to rescue monotonicity; post hoc re-binning is retrospective
selection and is refused.

**Retry limits, pre-declared.** Maximum 2 retries per slot; retries are
permitted only for INADMISSIBLE, CONFOUNDED, UNREADABLE and INEFFECTIVE
INTERVENTION, never for a scientifically usable verdict. A rung exhausting its
retries with all attempts ineffective is reported **ineffective at that rung**,
and the floor is NOT ESTABLISHED at or below it. Fail-fast after 3 consecutive
harness errors stays as implemented.

### P2 — The effect witness, specified

**Statistic.** For pre-injection values `a_1..a_m` and fully-injected values
`b_1..b_n`:

> `HL = median { b_j − a_i : 1 ≤ i ≤ m, 1 ≤ j ≤ n }`

the Hodges-Lehmann shift estimate — the median of all `m × n` pairwise
differences. Distribution-free, no normality assumption, robust to the heavy
right tail a p95 series carries, and consistent for a location shift under a
pure-shift alternative. Reported signed.

**Why it is independent of the gates.** Neither gate computes it. The band gate
reads maximum relative change between *consecutive* samples; the amplitude gate
reads `(max − min)/mean` over the window. A two-segment median shift is a
different functional and can disagree with both in both directions: a slow ramp
gives a large shift and a small per-transition change; a single spike gives a
large range and no shift. It reads p95, the *observable*, not the *statistic
under test* (§2.6, amendment A10).

**Segments.** With observation window `W`, injection `[t0, t1]`, warm-up end
`t_warm`:

- **pre** = `t_warm + W ≤ t < t0`
- **during** = `t0 + W ≤ t ≤ t1` — the `+W` is a settle lag, not a tuning
  constant: before it a reading mixes injected and pre-injection traffic
- **post** = `t > t1 + W`, recorded for the recovery diagnostic, not used in the
  shift

Samples carrying the `-1` no-observation sentinel are excluded **and counted**.
(Omitting this filter put java's control floor at 1.587 ms instead of 5.127 ms
and made three first-session python runs read as a zero shift.)

**Segment length — derived from measured dependence, not asserted.** The r2
draft required "5 non-overlapping windows"; **non-overlap does not establish
independence**, and the controls show why: residual autocorrelation persists
past `W` (go lag-10 +0.10, lag-20 +0.01; python lag-10 −0.09, lag-20 −0.12,
lag-30 −0.30). The requirement is therefore stated on the **measured effective
sample size**

> `n_eff = n / (1 + 2 Σ_k ρ_k)`, Bartlett-truncated at `k ≤ n/4`,
> with `ρ_k` estimated from that runtime's own admissible controls

and both segments must reach **`n_eff ≥ 20`**. Measured: go reaches it by ~50 s,
python needs ~120 s (`n_eff` 4.45 at 15 s, 6.20 at 50 s, 16.99 at 100 s). A
common **130 s injection** with a ≥120 s pre-segment covers both and replaces
the present 25 s. The `n_eff` of every segment is published with its estimate;
no claim of independence is made, only a measured effective size.

**Uncertainty — unresolved, and flagged as such (O1).** The r3 draft specified
a moving-block bootstrap at `L = 2W`. On the historical segments that was
degenerate: `L` exceeded the 15-sample during segment, so the segment was
returned unchanged on every replicate and only the pre segment varied. Those
intervals are withdrawn and no equivalence claim rests on them. Prospectively,
P2's longer segments (≥120 s, `n_eff ≥ 20`) admit a block bootstrap with
`L` well inside the segment, but **the estimator, its block length and its
coverage must be justified and checked before any claim rests on it** — see O1.
Until then the sham null of §2.4 is the only uncertainty statement made, and it
supports detection claims, not equivalence claims.

**Three outcomes, kept distinct.** For MME `m` and interval `[lo, hi]`:

| outcome | condition | meaning |
|---|---|---|
| **verified disturbance** | actuator verified **and** `lo·hi > 0` **and** `|HL| ≥ m` | a disturbance that could corrupt a baseline reached the measured quantity; a silent gate here is a genuine missed detection |
| **no meaningful effect** | an equivalence test, once O1 settles one, places the effect wholly inside ±`m` | the data *exclude* a meaningful effect. **Not currently reachable** — no validated equivalence procedure exists for these segments. |
| **inconclusive / undetected** | neither | the data neither establish nor exclude a meaningful effect; carries no information about the gate |

Only the first licenses a statement about gate sensitivity. The second and third
are both **INEFFECTIVE INTERVENTION** for scheduling purposes — retained,
retried in position within P1's limits, never counted as a missed detection —
but they are reported distinctly, because "we showed there was no effect" and
"we could not tell" are different scientific statements. **Every historical run
currently falls in the third category or the first**; the second is defined here
and is not yet claimed for any run.

### P3 — A detection floor, defined to survive non-monotonicity

For runtime R let the rungs be `d_1 < ... < d_k` on P1's axis. The detection
floor is:

> the smallest `d_i` such that for every `d_j ≥ d_i`, **every** repeat was a
> **verified disturbance** and fired at least one gate.

Monotone closure, so a non-monotone response is well defined: if `d_1` fires,
`d_2` does not and `d_3` does, the floor is `d_3`. The full response curve —
delivered effect, interval, `n_eff`, outcome category, gate verdict, per run —
is published beside the floor, so non-monotonicity stays visible. The floor is
reported as the **interval** between the largest non-firing rung and the
smallest all-firing rung; finite magnitudes cannot localise it further.

**When no floor exists:**

- If some verified disturbances exist but no `d_i` satisfies the condition, the
  floor is **NOT ESTABLISHED**, and the largest **verified** delivered effect is
  published as a lower bound.
- **If no intervention produced a verified disturbance, the floor is NOT
  ESTABLISHED with no verified lower bound.** There is nothing for a bound to
  rest on. The maximum *observed* effect is reported **separately and
  explicitly as an observation**, never as a bound: it is an effect the
  experiment could not verify, and presenting it as a bound would assert
  precisely what the evidence failed to establish.

Applied today: **go — NOT ESTABLISHED, no verified lower bound**, maximum
observed effect 0.976× MME reported separately as an observation the experiment
could not verify. **python — NOT ESTABLISHED**;
its response curve is published as an exploratory observation and is not a
bracket on a floor (§2.11).

### P4 — Capability and reliability are different claims

**Three repeats per rung demonstrate detection capability, not detection
reliability.** With 3 of 3 firing, the exact one-sided 95% lower bound on the
firing probability is `0.05^(1/3) = 36.8%` — consistent with a gate that fires
barely more than a third of the time. Every published floor carries the bound.

Bounding reliability at ≥90% with 95% confidence needs **29 consecutive firings
at one rung**: `1 − 0.05^(1/29) = 9.81%`, the same arithmetic the clean arm uses.

Capability is established by the ladder; reliability by **independent
confirmation at the identified floor rung**, run as a separate campaign after
the floor is identified, so the runs confirming reliability are not the runs
that chose the rung.

### P5 — Negative controls, both intervention types, and the refusal rules

**The negative controls and their refusal rules are retained unchanged.** The
frozen criterion stands: *every negative control passes both gates*. Neither
weakened nor excepted.

- **Repeat count** rises to match the ladder, and controls are **interleaved**
  with it rather than batched, so a regime change like §2.8's cannot land
  entirely on one arm.
- **A control that fires is retained as a specificity finding and blocks
  acceptance for that runtime.** It is **not** re-run until it passes: repeats
  are fixed in advance, and re-running a failed control until it passes is
  selection. go and python controls both pass (2 of 2 each); node (1 of 2) and
  java (2 of 2) already fail, so no floor is establishable for them under the
  frozen criterion regardless of ladder design → **I5**.

**Both intervention types are carried, neither dropped.**

- **A — offered-load step.** Mechanism retained: a step in offered demand
  produces a level shift inside the window, which is failure mode (1), so A is
  appropriate *in kind*. Recalibrated per P1 with magnitudes extended well past
  +40% — go's whole tested range delivered under 1× MME, so **the achievable
  range is not exhausted** and extending it is the correct next step.
- **B — CPU contention.** Reinstated, with three fixes before any detection run:
  an explicit CPU request and limit on the competitor so its magnitude is
  controlled rather than a fair-share residual; PSI `/proc/pressure/cpu`
  `some avg10` as the actuator witness, since a 1-minute load average cannot
  resolve a sub-minute injection; and magnitudes **below** saturation, verified
  monotone and separated in the witness before scheduling. B is held until its
  sweep passes and is reported as held, not as complete.
- The two types are **not pooled**. A gate may have different sensitivity to
  each mechanism, so a floor is established and reported **per intervention
  type**.

### P6 — No verdict is reclassified

Under P2, go's six MISSED DETECTION verdicts would classify as INEFFECTIVE
INTERVENTION, and python's A20-r1 and A40-r1 would change too. **None is
relabelled.** The recorded verdicts stand as produced under the protocol in
force; every reinterpretation in §2 is recorded beside them with the witness and
threshold that produced it, as analysis rather than as a corrected verdict.
Re-deciding verdicts after seeing them is the post-observation retrofit this
design exists to refuse, and it applies to a reclassification that flatters the
result exactly as much as to a threshold widening.

### P7 — Named open limitations

Recorded in the artifacts as named gaps with owners, not closed here:

1. **Trend / drift is unguarded** (§2.11 mode 2). Diagnostic only per A2.
2. **Between-run non-stationarity is invisible to both gates** (§2.8); no
   within-run gate of any design can see it. → I2.
3. **Every floor is conditional on the 10 s bootstrap observation window**
   (§2.7) and does not transfer to a 30-150 s per-runtime window.
4. **Any floor from intervention A as run so far is a floor for downward level
   shifts** (§2.9); upward disturbance is untested.
5. **MME rests on S(R), which is provisional pending I2** (P1).
6. **Raw histogram bucket counts are not persisted** (§2.8), so no
   interpolation question can be settled retrospectively. → I2.

### P8 — Post-observation amendments to record

All post-observation, recorded as such beside A1-A9:

- **A10 — the independence requirement is re-scoped** from "independent of p95"
  to "independent of the statistic under test" (§2.6). *This is a change to an
  approved requirement, flagged explicitly as instructed.* It widens what a
  witness may read while narrowing what it may depend on; the original wording
  would have forbidden the only witness that can tell an ineffective
  intervention from a missed detection.
- **A11 — the magnitude axis** moves from offered req/s to delivered effect in
  MME units, with `calibration-run` added as a run class (P1).
- **A12 — the detection floor** is defined by monotone closure over verified
  disturbances; NOT ESTABLISHED carries a verified lower bound only when a
  verified disturbance exists (P3).
- **A13 — segment length** is set by measured `n_eff ≥ 20` and the injection by
  `W + segment`, replacing the fixed 25 s (P2).
- **A14 — capability and reliability** are separated, with the 36.8% bound
  published beside any three-repeat floor (P4).
- **A15 — intervention B** is reinstated with an explicit CPU limit, a PSI
  witness and sub-saturation magnitudes, held until its sweep passes (P5).
- **A16 — run-class classification** is corrected: `instability-case` is a
  marker, and every corpus consumer must exclude it before counting a clean run
  (P9).

### P9 — The classification correction, with regression tests

**Before/after, `report_validation.py:57-69`:**

```
OLD:
        if "validation-run" in conds:
            ...clean-arm counting...
        elif "instability-case" in conds:
            ...ladder...

NEW:
        # `instability-case` is a MARKER, not a run class (records.RUN_CLASSES),
        # and an instability run declares `validation-run` as its class so that
        # A7's exclusivity check passes. Test the marker FIRST: testing the
        # class first counted 45 injected runs as clean ones, inflating go's
        # bound from 9.81% to 7.78% and reporting python's completed arm as
        # rejected by an injected run.
        if "instability-case" in conds:
            ...ladder...
        elif "validation-run" in conds:
            ...clean-arm counting...
```

**Before/after, the rejection record in the same block:**

```
OLD:  clean[rt]["rejected_by"] = run_id        # last rejection in sort order wins

NEW:  if clean[rt]["rejected_by"] is None:     # the plan declares early
          clean[rt]["rejected_by"] = run_id    # termination on the FIRST
```

**Before/after, `run-validation-campaign.sh:89`:**

```
OLD:    if "validation-run" not in conds:
            continue

NEW:    if "validation-run" not in conds or "instability-case" in conds:
            continue      # same defect as the reporter's, latent only because
                          # the clean arm completed before the ladder ran
```

**Before/after, `records.py:1699`:**

```
OLD:  RUN_CLASSES = ("tuning-run", "validation-run", "baseline-run")
NEW:  RUN_CLASSES = ("tuning-run", "validation-run", "baseline-run", "calibration-run")
```

**Regression tests, each required to fail against the current code:**

1. A synthetic run carrying both markers is counted in the ladder and **not** in
   the clean arm. (Fails now.)
2. go's clean count is exactly 29 and its bound exactly 9.81%; python's is 29
   and its state COMPLETE, not REJECTED. (Fails now: 37/7.78% and REJECTED.)
3. `rejected_by`, where set, names a run whose id contains `-validation-` and
   never `-instability-`. (Fails now for java and node.)
4. The first rejection wins: two synthetic rejections in sort order, and the
   earlier is reported. (Fails now.)
5. The campaign driver's resume counter excludes both-marker runs, proved by
   injecting one and asserting the count does not move. (Fails now.)
6. `"instability-case" not in records.RUN_CLASSES`, pinning marker-vs-class so
   a future story cannot "fix" the asymmetry by promoting the marker.
7. Every consumer that filters a corpus on a run class is enumerated in the test
   and asserted to exclude `instability-case` — the structural check, so a new
   consumer added later fails the suite rather than silently repeating this bug.

**No recorded verdict, run directory or threshold changes.** The correction
changes how runs are *counted*, not what any run *is*.

---

## 5. Campaign budget, recalculated

Per-run wall time rises with P2's 130 s injection: recording 4 m → 6 m, giving
**~9 min per run** including the 2 m 45 s warm-up ladder and teardown. Scope is
**go and python**; java and node are blocked on I5 and are costed separately.

| component | runs | basis | hours |
|---|---|---|---|
| I2 regime diagnostic | 24 | repeated A/B probe, 2 runtimes, until ≥3 transitions captured | 3.6 |
| Calibration sweep, type A | 20 | 5 settings × 2 repeats × 2 runtimes | 3.0 |
| Calibration sweep, type B | 20 | as above, after B's monotonicity sweep | 3.0 |
| B monotonicity sweep | 10 | 5 magnitudes × 2 repeats, witness-only, 1 runtime | 1.5 |
| Detection ladder, type A | 18 | 3 rungs × 3 repeats × 2 runtimes | 2.7 |
| Detection ladder, type B | 18 | as above | 2.7 |
| Interleaved controls, capability | 12 | 3 per runtime per type | 1.8 |
| **Capability subtotal** | **122** | | **18.3** |
| Reliability at the floor rung | 58 | 29 × 2 runtimes, binding type only | 8.7 |
| Reliability controls | 58 | 29 × 2 runtimes, matched specificity bound | 8.7 |
| **Option B total** | **238** | | **35.7 h** |

Notes the figure depends on:

- **Reliability is costed for the binding intervention type only** — the type
  yielding the lower floor, which is the claim a baseline rests on. Confirming
  both types costs a further 116 runs (**+17.4 h**, total 53.1 h).
- Retries are not in the table. At the A arm's observed rate (zero retries in 32
  slots) they add nothing; at the clean arm's rate (2 in 60) they add ~2%.
- If I2 finds the measurement untrustworthy, the ladder does not run at all and
  this budget is void.
- java and node, if I5 clears them, roughly double the capability subtotal
  (+122 runs, +18.3 h) and the reliability stage (+116 runs, +17.4 h).

**Recommendation: option B at 35.7 h**, run as five unattended overnight
sessions under the existing supervisor, *after* I1-I4 report. The researcher's
stated preference for option B is preserved; the cost is 3× the r2 estimate,
which omitted intervention B, the diagnostic runs, the matched reliability
controls and the longer runs P2 requires.

---

## 6. Impact on Story 10.4 and dependent stories

**Story 10.4 — acceptance criteria, before and after.** The measurement phase
(story file, "What the measurement phase must do") gains prerequisites. No
existing criterion is removed or weakened.

```
OLD (step 2, in force): a declared tuning run per runtime, fixed before the
    measurements, from which the steadiness band is fitted, then barred from
    every published baseline.

NEW: unchanged, AND before any band may be registered:
  AC-1  the run-class classification defect is corrected with regression tests,
        and both arms' counts are reproduced from the corrected reporter (I1)
  AC-2  the regime investigation reports, with a prospective regime identifier
        or an explicit finding that the measurement is not trustworthy (I2)
  AC-3  the statistical design is ratified and pre-registered before any
        calibration run (I3)
  AC-4  a calibration sweep publishes rung-separation evidence per runtime and
        per intervention type, and the ladder is refused if rungs overlap (I4)
  AC-5  the detection ladder reports, per runtime and per intervention type,
        either a floor with its capability bound, or NOT ESTABLISHED
  AC-6  29 admissible clean runs with zero joint-gate failures per runtime,
        recomputed under AC-1 (unchanged requirement, corrected measurement)
```

**Dependent stories.** Unchanged in content, delayed in sequence: 10.5 (SLO
threshold, AD-25) behind 10.4; 10.8 (capacity ladder) behind 10.5; Story 9.14
and its five dependants behind 10.8. No dependent story's scope changes.

**Artifacts changed:** `report_validation.py`, `run-validation-campaign.sh`,
`records.py` (`RUN_CLASSES` only), `classify_instability.py`,
`run-instability-ladder.sh`, `validation-plan.json` (`instability_arm` block and
amendments A10-A16), `test_validation_plan.py`. **`records.json` and every
`thresholds/*.yaml` are untouched.**

**Backlog sequencing — proposed story split, so each gate is independently
verifiable:**

| id | story | depends on | owner |
|---|---|---|---|
| 10.4a | correct run-class classification and audit consumers (I1, P9) | — | Developer |
| 10.4b | persist histogram bucket counts and run the regime diagnostic (I2) | 10.4a | Developer → Researcher decision |
| 10.4c | implement the effect witness and the floor definition (P2, P3) | 10.4a, I3 ratified | Developer |
| 10.4d | calibration sweep and rung-separation evidence (I4, P1) | 10.4b, 10.4c | Developer |
| 10.4e | detection ladder execution and reporting (P4, P5) | 10.4d | Developer |
| 10.4 | register, measure baselines, restore CAP-4 | 10.4e | Researcher approval, then Developer |
| (sep.) | java and node specificity (I5) | — | separate investigation |

10.4a is deliberately first and small: nothing downstream can be verified while
the reporter miscounts.

---

## 7. Handoff

**Scope: Moderate — Product Owner / Developer coordination.** It reorganises the
backlog (one story becomes five plus a separate investigation) without changing
any requirement, architecture decision or threshold.

**Product Owner:** accept the 10.4a-10.4e split and its sequencing into
`sprint-status.yaml`; keep 10.5, 10.8 and 9.14 blocked and record the reason as
the ladder, not the baseline.

**Developer:** implement 10.4a first with its seven regression tests, each proved
to fail against current code; then 10.4b-10.4e in order. `make verify` green at
every step. Register nothing.

**Researcher (decision points, in order):** ratify the statistical design (I3)
before 10.4c; receive I2's report and decide whether the measurement is
trustworthy enough to proceed; approve the recalculated budget; and, only after
10.4e reports, decide on registration.

**Success criteria, unchanged from the approved proposal and now measurable:**
per runtime, 29 admissible clean runs with zero joint-gate failures **and** a
detection floor established per P3 — or explicitly reported as NOT ESTABLISHED,
which is a publishable finding that **blocks registration** for that runtime. If
the achievable disturbance range is exhausted, that evidence returns for a
separate researcher decision on the requirement itself; it is never silently
relaxed.

**Still blocked, and staying blocked:** band registration, baseline measurement
and CAP-4's episode reset, for every runtime.

---

## 8. Story 10.4a — implemented and verified, 2026-12-25

Approved for immediate implementation. Delivered as specified.

**What changed.** One shared classifier in `records.py`, used by both consumers:
`RUN_MARKERS = ("instability-case",)` and `run_markers()` beside the existing
`RUN_CLASSES`/`run_classes()`, plus `run_corpus(rec)` returning one of
`clean / instability / tuning / baseline / unclassed / other`. **It tests the
marker before the class.** `report_validation.py` and
`run-validation-campaign.sh`'s resume counter both call it; neither carries its
own condition test any more. Both now keep the **first** rejection rather than
letting the last in sort order win.

**Run classes are untouched.** `calibration-run` was drafted into `RUN_CLASSES`
and then **removed before commit**: it belongs to 10.4d and would have
pre-committed to a statistical design that is not approved. 10.4a changes how
runs are *counted*, never what any run *is*.

**Attempts distinguished from counted runs.** The reporter now prints retained
attempts, counted runs and a per-runtime verdict tally, and exposes
`instability_retained` / `instability_counted` in `--json`. *Counted* means the
verdict is in `classify_instability.USABLE_VERDICTS`.

**Verification evidence.**

Corrected reporter output, reproducing the historical counts:

| runtime | before | after |
|---|---|---|
| go | 37 passing, bound **7.78%** | **29 passing, 0 invalid, bound 9.81%** |
| python | **REJECTED** by `…182042Z-python-instability-A80-r2` | **COMPLETE, 29 passing, 1 invalid, bound 9.81%** |
| java | "rejected by `…173905Z-java-instability-A80-r2`" | rejected by `20261223T041410Z-java-validation-r1` |
| node | 1 passing, "rejected by `…180011Z-node-instability-A80-r2`" | 0 passing, rejected by `20261223T040717Z-node-validation-r1` |
| ladder | "11 classified run(s)" | **56 attempts retained, 32 counted** |

Per-runtime verdict tally from the corrected reporter — go 2 CORRECT NEGATIVE +
6 MISSED DETECTION, java 2 FALSE POSITIVE + 6 TRUE POSITIVE, node 1 CN + 1 FP +
6 TP, python 2 CN + 1 MD + 5 TP — totals **17 TP / 7 MD / 5 CN / 3 FP**, which
reproduces the independently derived A-arm result exactly. The resume counter
agrees with the reporter run for run, asserted rather than inspected.

**Regression demonstration**, nine new cases in `test_validation_plan.py`
(66 → 75), run against `HEAD` in three stages:

| reverted | result |
|---|---|
| corrected implementation | 9 passed |
| `report_validation.py` → HEAD | **5 failed**: historical counts, first rejection, retained-vs-counted, resume agreement, the structural no-own-classifier check |
| + `run-validation-campaign.sh` → HEAD | same 5 failed |
| + `records.py` → HEAD | **5 failed + 3 errored** (the marker/class vocabulary cases: the API does not exist) |

Eight of the nine fail against the original code. The ninth
(`test_first_rejection_wins_over_a_later_one`) is a pure-logic case on synthetic
input that passes either way by design — it documents the defect's shape, and is
reported here as documentation rather than counted as a demonstration.

`test_no_consumer_classifies_a_corpus_on_its_own` is the structural guard: it
scans every `.py` and `.sh` in `calibration/` and fails if any file but
`records.py` tests a class marker against a run's conditions, so a consumer
added later fails the suite instead of quietly repeating this defect.

**Gate:** `make verify` **exit 0**. `test_validation_plan.py` 75 OK,
`test_records.py` 126 OK, every other suite unchanged and green.
`collect()` is cached once per class because it re-judges the whole corpus; the
two in-flight cases deliberately still call it live against a temp `RUNS`.

**Frozen artifacts unchanged, verified after the work:** plan hash
`b080e05fda96`; `records.json`, `validation-plan.json` and all five
`thresholds/*.yaml` show no diff; band and amplitude both `resolved: false`;
every `p95LatencyMsValid: false`. No run directory, recorded verdict or
threshold value was touched.

---

## 9. Outstanding issues, to resolve BEFORE statistical ratification or campaign execution

Each blocks 10.4c onward. None is resolved here.

### O1 — Justify the uncertainty estimator, and withdraw what it cannot support

**Done, in part:** the twelve historical intervals and every equivalence claim
resting on them are **withdrawn** (§0, §2.4). The block length exceeded the
segment, so the during segment was never resampled.

**Also withdrawn (r4):** the description of the sham comparison as a calibrated
~5% test. Dependence, a two-run control base and absent coverage evidence are
each sufficient to withhold it; see the 10.4b protocol §7.1.

**Still owed, before any equivalence or test claim is made again:**

1. A justified estimator for the *prospective* segments, with its block length
   derived from the measured decorrelation of that runtime's own controls and
   **a coverage check** — a simulation on control data with a known injected
   shift, confirming the nominal 95% interval covers at ~95%. An interval whose
   coverage is unverified is not evidence.
   **RESOLVED 2026-12-27 for `go` and NOT for `python`**, by
   `Benchmark/calibration/estimator.py` and its committed campaign under
   `calibration/interval-coverage/`. The original text above is preserved as
   written; what follows is the outcome, not an edit to the requirement.

   **A first attempt at this answer, recorded 2026-12-26, was superseded and
   its records deleted.** It walked overlapping windows of the two
   instability controls and called each window a trial. At a 140-sample
   during segment a 240-sample run admits exactly ONE distinct placement, so
   200 "trials" were one comparison repeated and the exact binomial bound
   printed beside it described a sample size that did not exist. The tool
   recorded `placements_wrapped: true` and nothing refused on it. It
   concluded the estimator was *conservative* at during lengths 60, 100 and
   140 for *both* runtimes; none of that survived independent replication,
   and no figure from it may be quoted.

   The estimator this item anticipated — a plain moving-block bootstrap — was
   **rejected on measurement**: it under-covered at every during-segment
   length tested (0.000–0.780 against a nominal 0.95), non-monotonically,
   because the dominant uncertainty in a delivered effect is *between-window
   drift* and a within-placement resample cannot see any of it. That drift is
   **flat in segment length**, so no affordable segment fixes it.

   What is validated instead is a **drift-aware** variant convolving the
   measured between-window term, graded over **29 independent clean runs per
   runtime** with one non-overlapping placement each, so a trial is a run.
   The derivation set and the graded set share no run.

   **A validated length means four measured criteria, not one**: calibrated
   coverage at every magnitude including zero; a false-separation rate whose
   exact *upper* bound is within a declared ceiling; detection power at one
   rung gap above its *lower*-bound floor; and an interval **narrower than
   the rung gap**. The fourth is the one coverage cannot see, and it is the
   one that fails.

   | runtime | validated during lengths | binding failure |
   |---|---|---|
   | `go` | 60, 100, 140 | none |
   | `python` | **none** | width 2.45–5.83 MME against a 2 MME rung gap |

   For `python` the procedure cannot tell adjacent rungs apart at any length,
   and **longer segments make it worse**: width grows 1.5 → 6.9 MME and power
   at one rung gap falls 0.79 → 0.00 between a 60- and a 140-sample during
   segment, because a long pre-against-during contrast spans more of the
   run's own slow drift. That is a question about the **ladder's rung
   spacing**, not about the estimator.

   `rungs.rung_separation` now requires both `during_samples` **and**
   `runtime`, each with no default, and derives its registry per runtime from
   `estimator.json`. `ADMITTED` is reachable for `go`; separation stays
   `UNDECIDABLE` because no sweep has produced intervals.

   Three consequences for the items below. **O1.2 is not unblocked** — an
   equivalence bound needs a width at a stated precision, and for `python`
   the width exceeds the ladder's own rung gap. **Coverage is contained, not
   confirmed**: with 19 graded runs the exact lower bound on a perfect 1.0 is
   0.824, so no result this corpus can produce confirms ≥95% one-sidedly;
   about 72 perfect trials would. **O2 item 1 is answered against extending
   the duration**: at the median measured τ, A13's `n_eff ≥ 20` needs ~175–178
   during samples against the 140 a 4-minute run admits — and reaching for it
   would lengthen exactly the contrast that destroys `python`'s detection
   power. Satisfying A13 would damage the inference A13 exists to protect.

2. An explicit **equivalence procedure** (two one-sided tests, or an interval
   wholly inside ±MME under a validated estimator) before "no meaningful effect"
   is claimed for any run. Until then that category is defined and unused.
3. A statement of what the historical arm can and cannot support. It supports
   detection against a size-matched sham null; it does not support any claim
   that a disturbance was *absent*.

### O2 — Reconcile the 6-minute protocol with the 4-minute admissibility requirement

P2's 130 s injection needs a ~6 m recording. `accept_run` carries the check
*"duration is the registered bootstrap 4m"*, and **all 58 clean runs, all 32
counted instability runs and both frozen thresholds were established at 4 m**.
Changing the duration therefore collides with three things at once, and the
proposal does not currently say which gives way. To resolve, with evidence:

1. Whether the 4 m duration is itself a **binding condition of the ratified
   reference load** or an admissibility convention. If binding, the injection
   must fit inside 4 m and `n_eff ≥ 20` is unreachable for python — the design
   changes, not the duration.
2. Whether the frozen thresholds transfer across durations. Both are computed
   over the *selected window*, which is 40% of the run; at 6 m that window is
   144 s rather than 96 s, so the number of transitions and the range's exposure
   both change. **A threshold fitted at one window length is not obviously valid
   at another**, and establishing that it is cannot be done by assertion.
3. **Whether the clean arm needs re-running at 6 m.** Current assessment, for
   the researcher to accept or reject: *yes, if the detection ladder runs at
   6 m*, because a floor measured at one duration and a clean arm accepted at
   another are not evidence about the same gate. The cheaper alternative is to
   hold the ladder at 4 m and accept a smaller `n_eff`, trading precision for
   comparability. **This is a researcher decision and is not taken here.**
4. Either way the thresholds stay frozen; the question is which evidence they
   are frozen *for*.

### O3 — Justify which intervention type is binding for reliability

The budget confirms reliability at one type only. The proposal asserted that the
type with the lower floor is "the claim a baseline rests on". **That needs
justifying or dropping**, and on inspection it is weaker than stated:

- Confirming reliability at A's floor establishes **nothing** about B's. The two
  disturb by different mechanisms, and a gate's firing probability at a given
  delivered effect may differ between them — which is precisely why §P5 refuses
  to pool them.
- What it does establish: that *some* mechanism reliably fires the gate at that
  effect size. That is a weaker claim than "the gate reliably catches
  instability", and must be published as the weaker claim.
- The case for one type is cost, not science: 8.7 h versus 17.4 h.

Three options for the researcher: confirm **both** (+17.4 h, the only option
that licenses a per-type reliability claim); confirm the **lower floor only**
and publish the higher-floor type as capability-only; or confirm the **higher
floor only**, on the argument that it is the harder case. No recommendation is
offered until O2 fixes the per-run cost.

### O4 — Give the regime investigation a budget and an inconclusive outcome

I2 as drafted says "until ≥3 transitions captured", which is unbounded — the
regime is intermittent and uncontrolled, so it may not transition on demand.

- **Maximum budget: 24 runs** (3.6 h at the current 9 min/run), fixed in advance.
- **Stopping rule:** stop at 3 captured transitions, or at 24 runs, whichever
  first.
- **Explicit inconclusive outcome:** if fewer than 3 transitions are captured
  within 24 runs, I2 reports **REGIME MECHANISM NOT ESTABLISHED**, publishes
  what was captured, and returns to the researcher with two options — extend the
  budget, or proceed with a declared limitation that regime membership cannot be
  determined prospectively. It does **not** silently extend, and it does **not**
  proceed as though the mechanism were known.
- The bucket-count instrumentation is worth landing regardless: it is nearly
  free, and without it no future transition can be diagnosed either.

---

## 10. Approval boundaries, as recorded 2026-12-25

**Approved:** the 10.4a-10.4e backlog structure, and immediate implementation of
10.4a (delivered, §8).

**Subject to separate researcher approval, each still withheld:** the
statistical design (P1, P2, P3, and O1-O3); the 10.4b diagnostic campaign (and
O4); the 35.7-hour experiment budget; threshold registration; baseline
measurement; CAP-4 restoration.

**Unconditional, and honoured:** every existing run, verdict and frozen
threshold is preserved; the registration requirement is not weakened; NOT
ESTABLISHED remains a publishable finding that blocks registration.
