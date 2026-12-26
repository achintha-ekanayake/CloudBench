# Diagnostic Protocol — Story 10.4b, the between-run regime investigation

**Date:** 2026-12-25
**Status:** Phase 1 **IMPLEMENTED and corrected** (`8fd6e01`, `a9e0611`).
Phase 2a **APPROVED and EXECUTING** from 2026-12-25 16:12 UTC (`9ebb338`).
Phase 2b, registration, baseline measurement and CAP-4 remain gated.
**Parent:** `sprint-change-proposal-2026-12-24.md` §2.8 (finding), §3 I2, §9 O4
**Blocks:** 10.4c onward, and therefore the detection ladder and registration

This protocol answers one question and refuses to answer others:

> **Is the measured quantity trustworthy enough to establish a detection floor,
> and can a run's regime be identified prospectively — from state recorded
> before its gate verdict — rather than inferred from the p95 it produced?**

It establishes no threshold, registers nothing, measures no baseline and
produces no floor.

---

## 1. What is already known, and what cannot be learned without new measurement

**The finding.** Mean selected-window p95 over the admissible clean runs is
bimodal, in both runtimes, stepping within one shared window on 2026-12-23,
with identical image digest, CPU limit and offered rate:

| runtime | regime A | regime B | ratio |
|---|---|---|---|
| go | n=22, median 0.242262 ms, spread 0.000302 | n=7, median 0.470469 ms, spread 0.001930 | **1.94×** |
| python | n=22, median 0.868962 ms, spread 0.017525 | n=7, median 0.979196 ms, spread 0.002573 | 1.13× |

**When, exactly.** Earlier drafts named *09:17 UTC*. That is **wrong and is
withdrawn**: it is go's *later* bracketing run, not an instant both runtimes
share. From the committed runs the brackets are

| runtime | last A | first B | bracket |
|---|---|---|---|
| go | `090347Z` | `091734Z` | (09:03:47, 09:17:34) |
| python | `085654Z` | `091041Z` | (08:56:54, 09:10:41) |

If one event moved both, it lies in the **intersection, (09:03:47, 09:10:41) —
a 6.9-minute window that excludes 09:17.** The corrected claim is *stronger*
than the one it replaces, which is why it is worth getting right.

The state **reverted** before the instability arm: go's 11:06 and 11:13 controls
sit in regime B, its 15:47 controls and all six counted interventions in regime
A. So it is intermittent, and its observed period is **hours**.

**Phase 0 — already performed, at no cost, on the 59 clean runs carrying an
environment capture.** The recorder writes eight fields: `conntrack`, `loadavg`,
`nproc`, `plan_hash`, `port_range`, `run_id`, `session`, `time_wait`. **None
identifies the regime.** `nproc`, `plan_hash`, `port_range` and `session` are
constant or administrative; `conntrack` and `time_wait` do not vary with it; and
`loadavg` **cannot separate the regimes in either runtime** — regime B's
one-minute load lies strictly *inside* regime A's range:

| runtime | regime A loadavg₁ | regime B loadavg₁ | separable? |
|---|---|---|---|
| go | n=22, [0.51, 1.80] | n=7, [1.31, 1.66] | **no** — B is contained in A |
| python | n=22, [0.44, 3.86] | n=7, **[1.09, 2.40]** | **no** — B is contained in A |

**Corrected on review.** The first pass reported python's regime B as n=8,
[0.73, 2.40]. It filtered to the clean corpus but **not to admissibility**, so
it included `20261223T034309Z-python-validation-r1` — two restarts before
recording — whose load average was the 0.73. Reconciled against the 58
admissible go/python clean runs (29 + 29), regime B is **n=7, [1.09, 2.40]**.
go is unaffected. **The containment conclusion is unchanged**, and the
correction makes it slightly stronger: B's range is narrower than first
reported and still lies wholly inside A's. That run has now contaminated three
separate analyses in this story; every figure here is admissibility-filtered.

(An earlier set-disjointness test appeared to show `loadavg` separating the
regimes. That was an artifact of comparing continuous values as strings, where
disjointness is near-automatic and means nothing. The numeric test above is the
one that counts.)

**The mechanism cannot be tested against existing evidence.** The recorder reads
each scrape's cumulative histogram bucket counts, computes p95 from two scrapes
(`internal/scaleout/recorder.go:537`) and **discards the counts**. Neither
`scaleout-samples-*.jsonl` nor `scaleout-events-*.jsonl` carries any bucket or
histogram field, and nothing else persists them. The leading hypothesis — that
go's 94% step is one modest underlying change amplified by proximity to the
0.25 ms bucket boundary, the Story 10.1 defect class `metricsmw.go:51` still
claims is resolved — is therefore **untestable retrospectively**.

Hence this protocol. Phase 0 having failed is what makes new instrumentation
necessary rather than merely desirable.

### 1.1 Regime identification is not mechanism identification

Three distinct claims, and this protocol must not let one pass for another:

| claim | what it needs | status |
|---|---|---|
| **Candidate predictor** — a field that separates the historical regimes | one retrospective dataset | cheap, and worth nothing on its own |
| **Reliable regime identifier** — a field that predicts regime membership on runs it was not derived from | **independent prospective validation**: the rule is fixed, then tested on later runs | required before any ladder run uses it |
| **Causal mechanism** — the field explains *why* p95 moved | an intervention, or a mechanism argument closed by independent evidence | not promised by this protocol |

A field found to separate `n=29` historical runs is a **candidate predictor**,
nothing more. With eight recorded fields and two regimes, something separating
them by chance is unsurprising — the first Phase 0 pass produced exactly that
false positive, finding `loadavg` "separates" on a set-disjointness test that is
near-automatic for continuous values.

**Therefore:** any candidate found in Phase 2's captured transitions is frozen
as a written rule and **validated on a disjoint set of later runs** before it is
used. A candidate that is not prospectively validated is published as a
candidate and the regime is treated as unidentifiable. This splits Phase 2 into
2a (discovery) and 2b (prospective validation) — see §3.

---

## 1.2 What the first recorded counts already settle

Phase 1's instrumentation was exercised on a live go run
(`20261225T160146Z-go-validation-r100`, admissible, both gates passed,
window-mean p95 **0.242378 ms**, classified **regime A** at 0.000116 from the
declared level). Its persisted counts answer the question the historical
corpus could not.

**go's step requires a real distributional change.** Every figure below is
over the **233 windows of that run whose 10-second window was full**
(`total ≥ 1500`; the run holds 240 traces, the 7 excluded are warm-up
partials). Min–max and median, not percentiles — see the correction note.

| quantity | measured (median) | range |
|---|---|---|
| requests completing ≤ 0.25 ms | **99.750%** | 99.333% – 99.950% |
| mass inside the crossing bucket (0.1, 0.25] ms | **93.95%** | 90.10% – 96.50% |
| interpolation fraction across it | **0.949187** | — |
| **requests that must cross 0.25 ms to move the reported p95 one bucket** | **4.750 pp** | 4.333 – 4.950 pp |

The reported p95 leaves regime A only when the cumulative count at 0.25 ms
falls below the 95% target, so that last row is the mass that has to move.

**Why this is not circular.** An earlier draft argued that the run's
interpolation fraction "falls inside the historical regime-A range, so the
shape is closely comparable". That is a tautology: the fraction is
`(p95 − 0.1)/0.15`, a deterministic function of the recorded p95, so "the
fraction matches" is only "the p95 matches" — the regime-A classification
restated. **Withdrawn.** The argument that does work runs from the counts:

- The recorded value fixes φ = 0.949187, which **forces** cum(0.1 ms) ≥
  0.016006 — any less and cum(0.25 ms) would have to exceed 1.
- Measured cum(0.1 ms) is 0.0578 (median), comfortably above that floor.
- The required crossing is therefore **4.750 pp of an arithmetic maximum of
  5.000 pp — 95% of the largest value the quantity can take.** A degenerate
  shape would sit near zero. This one is as far from degenerate as the
  boundary set permits.

**What is measured, stated precisely.** The quantity that moved is **the tail
mass at 0.25 ms**, not "p95 latency". Over these 233 windows the reported p95
correlates **−0.891** with cum(0.25 ms) at an empirical slope of **−0.1603** ms
per unit fraction (analytic ∂V/∂f₂ = −0.1580), and the component that fraction
predicts is **89.1% of the within-run SD** — equivalently **79.4% of the
variance** (r² = 0.794). *An earlier draft said "89% of the variance", which
conflated the two; 89% is the SD share.* go's reported p95 is, to first order,
a rescaling of the fraction of requests exceeding 0.25 ms. The **true** p95 remains bounded only by its bucket:
regime A's lies in (0.1, 0.25] ms and regime B's in (0.25, 0.5], so

> **the true p95 ratio is bounded only to (1.0, 5.0)** against a reported
> 1.9420×.

So the correct claim is *"a real change in the tail mass at 0.25 ms occurred"*
— not *"the p95 doubled"* and not *"the measurement is trustworthy"* without
qualification. The detection floor and the effect witness inherit this: they
are expressed in reported-p95 units, and MME_go = 0.001930 ms corresponds to a
movement of **1.27 pp** of that tail mass.

**This supersedes the earlier reading, and the earlier reading was not wrong —
it was answering a different question.** From the recorded p95 *alone*, as the
historical corpus holds it, inverting the interpolation is underdetermined and
the step places **no positive** lower bound on the real change: the infimum is
zero. Two corrections to how that was put. The infimum is **approached, never
attained** — at exactly zero movement the reported p95 cannot change at all,
since it is a deterministic function of the counts. And the degenerate family
is not "nearly all mass just below the boundary" but the opposite shape: 95%
of the mass **at or below 0.1 ms**, with the crossing bucket nearly empty.

The upper end was never in doubt either — cum ≤ 1 caps the required crossing
at 5.00 pp whatever the counts are. So what Phase 1 bought is the **lower**
end: the interval narrowed from (0, 5.00] pp to ≈ 4.75 pp, not from nothing.

Limits on this inference, stated rather than buried:

- It rests on **one** live run, and representativeness — not sampling error —
  is the binding uncertainty. Sampling error is negligible: the probability
  that a window of 1,799 draws at the measured rate shows a count below the
  95% target is **≈ 6 × 10⁻⁸³** (recomputed; an earlier draft quoted
  2.5 × 10⁻⁸⁷, four orders out — the conclusion is unchanged). What the run
  cannot establish is that the 22
  historical regime-A runs had this shape; their counts were never persisted
  and never can be.
- The exact interval of §7.4 is exact **in the binomial model**, which assumes
  the ~1,800 requests in a window are independent. They are not: §2.7 measured
  serial dependence, and this run itself recorded CPU frequency moving
  2.17↔3.78 GHz and `nr_throttled = 3`, both of which move consecutive
  requests together. A design effect of 10 would widen the interval 3.2× to
  ±0.8 pp — the 4.75 pp margin survives, but "exact" is a model statement.
- The old draft's second limit — that regime B's distribution is unmeasured —
  **does not actually bind.** Regime B *requires* cum(0.25 ms) < 95% whatever
  its shape, and regime A *measures* it at 99.75%, so the ≥ 4.75 pp drop
  follows by subtraction without any assumption about B.
- A matching fraction constrains the *relationship* between the counts at 0.1
  and 0.25 ms, not their absolute values, and the historical counts were never
  persisted. Phase 2a's runs test this across 24 attempts.
- It bounds the change **leaving regime A**. Regime B's shape is still
  unmeasured, so nothing here bounds the return transition.

**python is only partly resolvable by this instrument — and the earlier
"cannot be resolved" was too strong.** Its two levels sit *inside* (0.5, 1.0]
ms, the interpolation moving 0.738 → 0.958 across one bucket, so the
instrument cannot localise movement *within* that bucket. But the boundary set
does place a checkable constraint on one side. Because the reported value
fixes the interpolation fraction φ, cum(1 ms) ≤ 0.95/φ:

| | φ | bound on cum(1 ms) | implication |
|---|---|---|---|
| regime **A** | 0.737924 | ≤ 1.287 | **vacuous** — compatible with no mass above 1 ms |
| regime **B** | 0.958392 | ≤ 0.991244 | **≥ 0.876% of requests must exceed 1.0 ms** |

So regime B carries a real, falsifiable distributional claim at the 1 ms
boundary, and the now-persisted counts at 0.5 / 1 / 2.5 ms **measure** the
regime-A side directly. Whether the mass above 1.0 ms moved is therefore
answerable from Phase 2a's own data.

The earlier recommendation that **an out-of-band latency sample is required**
is accordingly **not established**, and neither is the claim that no
instrument on these boundaries can distinguish a real 13% change from
anything else. What remains true: localising the change *inside* (0.5, 1.0] ms
needs either §2.1's option 1 (finer boundaries, an AD-4 change that moves the
boundary hash) or option 2 (an out-of-band sampler). Deciding whether that
localisation is needed should wait for Phase 2a's measured 1 ms counts.

---

## 2. Phase 1 — instrumentation — DELIVERED

Implemented in `8fd6e01`. Verification evidence in §8.

| # | delivered | where |
|---|---|---|
| 1 | `QuantileTrace` records the window's differenced bucket counts, keyed in whole microseconds (the form `metricsmw.BucketBoundariesSHA256` hashes) | `internal/scaleout/sampler.go` |
| 2 | the interpolation's own inputs — total, target, both bounds, both counts, the fraction across the bucket, and which branch produced the figure | same |
| 3 | a **5-second timestamped environment series** per run: PSI cpu/io `total` counters and `some avg10`, the measured pod's cgroup `nr_periods` / `nr_throttled` / `throttled_usec` / `usage_usec`, CPU frequency, thermal state | `calibration/run-calibration.sh` → `environment-series.jsonl` |
| 4 | `p95_trace` is `omitempty`, so every existing sample file still reads, with `nil` rather than a zero | `internal/scaleout/jsonl.go` |

Item 3 replaces the before/after pair the r1 draft proposed: **a snapshot pair
cannot establish coincidence with a 10-second event**, and the counters are
monotonic so a per-tick delta is exact where `avg10` is already smoothed over
twice the sampling interval.

### 2.1 What the bucket counts can and cannot settle

**Acknowledged explicitly, and asserted in the suite** rather than only written
down: the counts are **cumulative**. They record how many observations fell
below each boundary and nothing about where inside a bucket they fell, so:

- they **can** settle "the mass crossed the 0.25 ms boundary" versus "the
  interpolation moved while the mass did not" — which is the go hypothesis;
- they **cannot** establish that the latency distribution is unchanged when all
  the movement is **inside one bucket** — which is python's case, whose two
  levels (0.869 and 0.979 ms) both sit in (0.5, 1.0].

`TestCumulativeCountsCannotRecoverTheWithinBucketShape` pins this: two
populations sharing every boundary count produce an identical trace.

**Is a higher-resolution diagnostic necessary?** For go, no — the hypothesis is
about boundary crossing and the counts address it directly. **For python, yes.**
Its shift is entirely within one bucket, so no instrument built on these
boundaries can distinguish a real 13% latency change from anything else. Two
options, neither approved and both deferred to the Phase 2 outcome:

1. **A temporary finer histogram** for the diagnostic runs only — extra
   boundaries bracketing each runtime's observed p95. This is an AD-4 change
   needing an architecture note and a cardinality check against Story 8.3's
   limits, and it changes the boundary hash, which invalidates every baseline
   binding. **Not** to be done casually.
2. **An out-of-band latency sample** — per-request timings from the load
   generator, independent of the service's histogram entirely. Cheaper, no
   AD-4 change, no hash movement, and it is a genuinely independent instrument
   rather than a finer version of the same one. **Preferred, if a finer
   diagnostic proves necessary.**

Recommendation: run Phase 2 with the shipped resolution first. If go's
transition resolves to boundary crossing, the mechanism is established for the
case that matters most and python may not need option 2 at all.

---

## 3. Phase 2 — the measurement campaign

**Condition.** Unchanged: 200 req/s to one pod, `mode=bootstrap`, **4 m
recording** (O2 — preserved for comparability), go and python, all four binding
conditions honoured. Only the instruments change.

**Run class.** `calibration-run`, added to `RUN_CLASSES` so A7's exclusivity
covers it and every corrected consumer excludes these runs from the clean
corpus, the ladder and every published baseline.

### 3.1 Pre-declared regime classification

Fixed before any Phase 2a run. The accurate statement of what is
pre-declared is `regime.py`'s own: *no value here was chosen after seeing a
Phase 2a run.* An earlier draft said "no boundary is chosen after seeing the
data", which is **false as written** — the levels, both spreads and the
multiplier were all derived from the historical corpus, and the split was
taken at the largest consecutive gap, which minimises within-group spread and
maximises separation **by selection**. Both spreads are therefore biased low.

**Reference levels**, from the admissible clean corpus:

| runtime | level A | level B | midpoint |
|---|---|---|---|
| go | 0.242262 ms | 0.470469 ms | **0.356366 ms** |
| python | 0.868962 ms | 0.979196 ms | **0.924079 ms** |

**Classification of a run's window-mean p95 `m`:**

- **A** if `|m − A| ≤ 3σ̂_A` ; **B** if `|m − B| ≤ 3σ̂_B`, where
  **σ̂ = observed range ÷ d₂(n)** (Hartley), d₂(22) = 3.819 and d₂(7) = 2.704.
- **AMBIGUOUS** if it satisfies **both** — genuinely undecidable.
- **INTERMEDIATE** if it satisfies neither while lying **between** the levels:
  a distinct third level.
- **UNSEEN** if it lies outside the span entirely.

| | go | python |
|---|---|---|
| σ̂_A | 7.91e-5 | 0.004589 |
| σ̂_B | 7.14e-4 | 0.000952 |
| tolerance A | ±0.000237 | ±0.013767 |
| tolerance B | ±0.002141 | ±0.002855 |

> **AMENDMENT, 2026-12-26 — post-observation, against pre-existing evidence.**
> The first form of this rule multiplied the observed **range**:
> `|m − A| ≤ 3 × spread_A`. A range is n-dependent as a scale estimate, so
> `3 × range` is **11.5σ at n=22 and 8.1σ at n=7** — enormous, and asymmetric
> for no stated reason. For python the A interval reached **±0.052575, i.e.
> 47.7% of the entire A-to-B separation**, and it classified two **admissible
> sham controls** (`20261223T153324Z` at 0.900071 and `20261223T154013Z` at
> 0.901536) as **regime A**, though they sit 1.35 regime-A widths above
> regime A's observed maximum at a level found in **no clean run**. That
> directly falsified this section's own promise that a third level is reported
> rather than absorbed, and the story's acceptance criterion with it.
>
> The amendment was made after seeing those **2026-12-23** runs, which
> pre-date Phase 2a; no Phase 2a run informed it. It **leaves the historical
> 22/7 split of both runtimes exactly unchanged** — a test pins that — so no
> published figure moves and no registered threshold or frozen hash is
> touched. It is a reporting change.
>
> Under the amended rule python's **entire** instability arm classifies as
> not-regime-A (4 INTERMEDIATE, 4 UNSEEN), which bears directly on §7.1.

**Every non-regime verdict carries its distance to the nearest level in σ̂.**
A bare INTERMEDIATE cannot distinguish a marginal excursion from a genuine
third level: a run 6σ above level A and a run at the midpoint both earn it,
and they are very different findings.

**Ambiguous, intermediate and unseen runs are retained, reported, and counted
toward the budget, and are NOT forced into A or B.** Such a run is a finding in
its own right: it would mean the quantity has more than two levels, and a
two-level model chosen in advance would have hidden it.

**A known consequence for the budget.** A transition with a non-regime endpoint
is *recorded but not counted*. go's A tolerance (±0.000237) is of the same
order as the within-run measurement noise (SD 0.000240), so a genuine regime-A
run can land outside it; two Phase 2a attempts already have (6.5σ and 4.0σ from
their nearest levels). The campaign may therefore exhaust 24 attempts without
counting three transitions **even while the measurement is moving**. That
pushes toward NOT ESTABLISHED, which is a legitimate outcome — but it must be
read as *the counting rule was conservative*, not as *the host was quiet*.

### 3.2 Transition counting

- A **transition** is a change of classified regime between **temporally
  consecutive runs of the same runtime**.
- A transition to or from AMBIGUOUS or UNSEEN is recorded but **does not count**
  toward the stopping rule: the rule exists to collect clean A↔B evidence.
- **A host transition is counted once.** Both runtimes stepped within one
  shared window on 2026-12-23, and they are plausibly the same underlying
  event. Transitions in go and python whose bracketing runs overlap in time are
  **one** transition. Counting two would halve the real budget and inflate the
  evidence.
- Because runs alternate between runtimes, a transition is bracketed to within
  one hour. That bracket is published with it.

**Three limitations of this rule, stated because they bias it downward.**

1. **The merge window is up to 88 minutes at this schedule.** Under 30-minute
   alternation a go bracket is [t, t+60] and the next python bracket
   [t+30, t+90], so *adjacent brackets always overlap*. A go event at t+1 and
   a python event at t+89 merge as "one host event". The criterion is right
   for genuine co-occurrence but has little discrimination here; under the
   historical 14.5-minute spacing the window was ~29 minutes.
2. **It counts within runtime while merging across it.** §3.2 merges the two
   runtimes *because* they observe one host state, yet counts transitions only
   between consecutive runs of the *same* runtime — a 60-minute bracket, when
   the merged alternating sequence would give 30. Both halves cannot be held
   as written. Counting on the merged sequence is the consistent choice and is
   **not** adopted mid-campaign, because the rule was pre-declared; it is
   recorded here as the correction a successor should make.
3. **A non-regime endpoint can split one event into two.** A transition
   through INTERMEDIATE is recorded-not-counted; the runtime's next *counted*
   transition then carries a non-overlapping bracket and reads as a second host
   event.

**The counter cannot see the revert.** Run on the clean corpus the tool reports
*2 recorded, 1 counted host event* — the A→B step only. The **B→A revert**,
which is the whole basis for calling the phenomenon intermittent, lives in
instability-arm runs that `CORPUS_CLEAN` excludes (go `110659Z`/`111349Z` at
0.4706/0.4702 = B; `154702Z`/`155356Z` at 0.2427/0.2425 = A). Harmless for
Phase 2a, where every run is in the diagnostic corpus — but the base rate used
to size the budget is **not** the base rate the counter measures, and §3.3's
arithmetic uses the former.

### 3.3 Schedule, budget and stopping rule (O4)

- **One run every 30 minutes over 12 hours, alternating go and python: 24 runs
  maximum.** Spread rather than back-to-back because the observed transition
  period is *hours*; 24 consecutive runs would span 3.6 h and could plausibly
  capture nothing.
- **Stop** at 3 counted transitions, or 24 runs, whichever first.
- Not extendable without a further researcher decision.

**The probability of reaching the stopping rule is about one in three, and
that estimate rests on one degree of freedom.** Published here rather than
left implicit, because it determines how the outcome should be read:

| | value |
|---|---|
| historical span | 04:00:28 → 15:47:02 on 2026-12-23 = **11.78 h** |
| counted transitions in it | **2** (one complete A→B→A excursion) |
| point estimate | λ = **0.170 /h** → E[N] in 12 h = **2.04** |
| **P(N ≥ 3)** | **0.334** |
| exact 95% CI on λ from k=2 | [0.0206, 0.6135] /h |
| ⇒ E[N] in 12 h | [0.25, 7.36] |
| ⇒ **P(N ≥ 3)** | **[0.002, 0.977]** |
| excursion model (3 events needs ≥2 excursions) | P = **0.271** |

So **NOT ESTABLISHED is the more likely single outcome**, and the available
evidence does not pin the budget's adequacy to within three orders of
magnitude. This is the same one-degree-of-freedom objection §7.1 raises
against the control base, and it is accepted here in the same words rather
than waved past: a rate estimated from **one excursion** cannot size a
campaign, and 24 runs is a *bounded attempt*, not a powered design.

**The schedule is also 4.3× sparser per runtime than the campaign that found
the phenomenon** — 60 minutes between same-runtime runs against the historical
14.5. Spreading is still right (§3.3's reasoning holds), but any excursion
shorter than 60 minutes can be missed by a runtime and shorter than 30 by
both, and the dwell distribution is bounded only by the single observed
episode ([1.95 h, 6.5 h]).

### 3.3a The per-run sampler does not cover the gap a transition falls in

Phase 1's `environment-series.jsonl` is started at the recording and killed at
its end, so it covers **4 minutes of every 30 — 13.4%** — and the uncovered 26
minutes is *exactly* the inter-run interval in which a bracketed transition
must have occurred. Measured: 49 rows spanning 242 s on each Phase 1 run.

Two consequences, both of which read as capability the protocol does not have:

- §3.2's *"the series is what narrows the bracket further"* — it cannot narrow
  a bracket across an interval it never observes.
- §3.4 step 3's *"is the transition coincident with a host event in the 5 s
  series"* — unanswerable by construction for a between-run event. It would be
  answerable only if the event happened to fall inside a recording, p ≈ 0.13.

**Closed, for the remainder of Phase 2a, by a second sampler.**
`calibration/monitor-host.sh` runs **continuously** at 5 s, outside any run,
writing `calibration/host-series/`. It samples host PSI, load, CPU frequency
and thermal zone, plus the co-tenant's cgroup CPU, memory and throttling
(§3.5). It is a separate process and **does not modify the running campaign**.

**Monitoring began 2026-12-25T19:39:00Z**, after attempt 6. Attempts 1–6
therefore carry **no** continuous series and no co-tenant measurement; the gap
is recorded in `host-series/*.meta.json` and **nothing is imputed into it**.

**A second route, now implemented, recovers the gap retrospectively for every
attempt including 1–6.** The PSI counters are **monotonic since boot**, so
differencing the last row of run *i* against the first row of run *i+1* gives
the **gap-average rate** across the unobserved interval, from the per-run
series already written. `regime.gap_rates()` does this and `regime.py`'s report
publishes it as an INTER-RUN GAPS block. Instantaneous levels (`cpu_khz`,
`thermal_mc`) are **deliberately excluded** — a mean of two endpoints is not a
gap average for a quantity that is not a counter — and a counter that went
backwards (a reboot) is omitted rather than reported as a negative rate.

**A first candidate was published here and is now WITHDRAWN by its own
method.** On the first four gaps, PSI-IO looked 2.1–3.2× higher across the gap
bracketing go's one excursion than across the quiet ones. With seven go gaps
and five python gaps the pattern is gone:

| | PSI-IO across gaps WITH a regime change | across gaps WITHOUT one | separated? |
|---|---|---|---|
| go | 7923, 2718, 3766, 3760 | 2453, 3831, 3174 | **no** — overlapping |
| python | 1214, 1282 | 1790, 1930, 2278 | **no** — and the *opposite* direction |

The original 7923 /s came from the shortest gap in the set (801 s against
~3360 s), where dividing a counter by a short span is noisiest, and that gap
also contained a restarted attempt — both confounds flagged when it was
published. **This is the 61% family-wise false-positive rate of §3.3 appearing
exactly as predicted**, and it is the reason the figure was published as a
candidate with its chance rate attached rather than as a mechanism. The method
worked; the candidate did not survive.

### 3.5a The co-tenant stopped mid-campaign — a confound and a natural experiment

**`drake-teastore-control-plane` exited at 2026-12-25T19:40:02.5Z**, between
attempts 7 and 8. Recorded from `docker inspect`: exit code **130** (SIGINT),
`OOMKilled: false`, `RestartCount: 0`, restart policy `on-failure`, and the
container's own log ends in an orderly systemd shutdown (`Reached target
halt.target`, `Halting system`). It did not restart.

**It was not stopped by this story's work.** Researcher direction was explicit
— do not stop or modify unrelated projects — and nothing run here can signal a
container: `monitor-host.sh` reads `/proc` and `/sys` and calls only
`docker ps` and `docker inspect`, all read-only. The monitor did start 62
seconds before the exit, and that coincidence is recorded rather than
dismissed; but no read-only operation sends SIGINT, and the clean systemd halt
is the signature of a deliberate stop from outside this session.

**Which attempts are affected — the boundary is clean.**

| attempts | co-tenant | ratified isolation condition |
|---|---|---|
| 1–7 (`161909Z` … `191909Z`) | **present** | **violated** |
| 8–24 (`194909Z` onward) | **absent** | **met** |

No attempt straddles the stop; it fell in the inter-run gap. So Phase 2a
**changed host conditions mid-campaign**, and any comparison across attempt 7/8
carries that confound. It is also a **natural experiment** on exactly the
condition that violated the requirement — the two halves are directly
comparable on everything else, and 7 against 17 attempts is a real contrast.
Whether the step at that boundary moves the measured p95 is answerable from the
campaign's own data and is part of the Phase 2a analysis.

**The co-tenant measurement that exists is of its shutdown, not its steady
state.** Continuous monitoring began 19:39:00Z and the container exited 62 s
later, so the co-tenant is measured in **13 samples spanning 60 seconds** — and
during them it was already shutting down:

| | value |
|---|---|
| CPU over the window | 0.2411 cores (consistent with the 0.216 since-boot average) |
| memory | **4.88 GiB → 1.69 GiB** — a shutdown in progress |
| `throttled_usec` | 0 → 157,083 |

**No attempt has a co-tenant measurement**, because attempt 7 ended at
~19:26:44, before monitoring began. The 13 samples sit in the gap. Nothing is
imputed into attempts 1–7, per researcher direction; they carry the co-tenant
as a **declared, unmeasured** condition.

**A bug this exposed, now fixed.** `monitor-host.sh` resolved each cgroup once
at startup, so when the co-tenant vanished all three of its fields went null
and would have stayed null even if it returned. The path is now re-resolved
when a read fails, and — the case the first fix missed — on a slow timer while
the list is empty, since with no co-tenant the read loop never runs and could
never trigger re-resolution. The lookup itself was verified end to end against
a live container's cgroup (`/sys/fs/cgroup/system.slice/docker-<id>.scope`,
`usage_usec` and `memory.current` both readable), so the nulls were the
co-tenant stopping and not a defect in the lookup.

**Host isolation remains a prerequisite for any future authoritative
calibration measurement**, and Phase 2a cannot certify compliance for attempts
1–7 whatever it finds.

### 3.4 Phase 2a discovery, Phase 2b prospective validation

**2a — discovery.** For each counted transition:

1. Did the **mass** move, or only the **interpolation**? From the persisted
   counts: compare the boundary counts across the transition. If the counts are
   materially unchanged and only `Fraction` moved, the step is an interpolation
   artifact (see §2.1 for what this cannot settle for python).
2. Does any Phase 1 field separate the regimes **numerically, with no overlap**?
   Tested per field, with the overlap check stated — not by set disjointness,
   which is how the first Phase 0 pass produced a false positive.
3. Is the transition coincident with a host event in the 5 s series — a PSI
   excursion, a throttling burst, a frequency or thermal step?

**2b — prospective validation.** Any candidate from 2a is written down as a
fixed rule **before** 2b and tested on a **disjoint** set of later runs. Only a
candidate that predicts regime membership on runs it was not derived from is
reported as a **regime identifier**. Sample size for 2b is set by the
transitions 2a captures and is proposed to the researcher then, not guessed now.

## 3.5 A measured violation of the ratified conditions

The ratification requires **a single node with nothing else scheduled**. It is
not met. **Whether it was also running when the historical corpus was taken
is NOT established** — an earlier draft asserted it was. The container was
created on 2026-10-19 and restarts with the host, which makes it *plausible*,
but no per-run record of its state exists for 2026-12-23 and the claim is
withdrawn pending evidence. Continuous co-tenant monitoring begins
**2026-12-25T19:39:00Z** (`calibration/host-series/`), so attempts before that
timestamp carry **no** co-tenant measurement; absent is absent and nothing is
imputed. Host isolation is recorded as a **prerequisite for any future
authoritative calibration measurement**, and Phase 2a is a diagnostic
investigation under shared-host conditions that **cannot certify compliance
with the ratified isolation requirement**.

A second kind cluster, `drake-teastore-control-plane`, created 2026-10-19 and
restarted by Docker on every host boot, runs a TeaStore deployment on the same
16-core host. Measured 2026-12-25:

| | value |
|---|---|
| average CPU since boot | **0.216 cores** (CloudBench's own node: 0.191) |
| instantaneous draw | 15–22% of one core |
| **CPU limit** | **8 cores** |
| memory | 4.17 GiB of a 12 GiB cap |

At idle this is ~1.4% of the machine and a minor confound against a pod capped
at 250m. The exposure is the **limit**, not the average: a co-tenant that may
take half the machine sits beside a measured pod entitled to a quarter of one
core.

**It cannot itself explain the regime shift.** A continuously present
co-tenant does not produce a sharp step between two runs 14 minutes apart that
then reverts. A *change in its activity* could, which is why the Phase 1
series samples PSI, throttling and frequency throughout every run, and why the
campaign records the co-tenant's draw at its start.

**It was not stopped.** It belongs to separate work, stopping it would change
the host conditions away from those the historical corpus was taken under, and
destroying another project's running state is not this story's call. The
condition violation is recorded as a **known limitation of every figure in
Epic 10 measured on this host**, and is a researcher decision, not a defect to
engineer around.

## 3.6 Three defects in the Phase 1 instrumentation, found and fixed

Each was confirmed against the code and each has a regression test that fails
without its fix (`a9e0611`).

| defect | failure | why it mattered here |
|---|---|---|
| **Infinite bucket bound** | `UpperBoundS` carried `+Inf`; `encoding/json` refuses it and `WriteSample` propagates the error | **the whole recording aborted** for any window whose p95 reached the top bucket — precisely the latency excursions this campaign exists to capture. This is the `+Inf` edge case the epic-8 retrospective already flagged for `sampler.go` |
| **Displaced cleanup trap** | a second `trap … EXIT` replaces the first in bash, so the sampler's trap removed the workload stop | an abnormal exit left **200 req/s running into the next run**, contaminating it |
| **PSI serialisation** | `${x:+…}` expands to the empty string, not `null` | on a host without `/proc/pressure`, every line read `"psi_cpu_some_avg10":,` — **the entire series lost**, silently |

A fourth, in the analysis rather than the instrument: `collect()` read only the
clean corpus and the selector cache was keyed on the runs path alone, so the
stopping rule could neither see the campaign's own runs nor notice new ones.
Both were found by exercising the campaign before launching it.

## 3.7 An independent review, and what it changed

An adversarial review of the Phase 1 work was run before the campaign and
found defects in both the code and, more importantly, **in the tests that were
said to cover it**. Confirmed and fixed:

| finding | what was wrong |
|---|---|
| `separates()` false positive | it compared the first two groups in sort order, so once an AMBIGUOUS run existed it compared **A against AMBIGUOUS** and reported two *fully overlapping* regimes as separated — the exact false positive the function exists to prevent, and it would have fired as soon as the classifier did its job |
| candidates computed, never published | `separates()` and `environment_series()` had no caller in `report()`. The 5-second series Phase 1 was built to collect **had no analysis path into the report at all** — the repository's own "computing a value is not publishing it" pitfall |
| `report()` read only the clean corpus | the campaign's final report would have printed the 58 historical runs and **not one of its own 24** |
| non-finite values beyond the bounds | `finiteBound` covered the bound fields, but `Value` is computed *from* a bound, so a NaN boundary still produced a NaN p95 that aborted the encode. Now a single exit guard covers every return path |
| `Fraction` published as `0` | only the interpolated branch computes one; the others published a zero indistinguishable from a measured zero. Now a pointer, like the bounds |
| the sampler was an undeclared condition | it runs on the measured host for the whole recording, yet a sampled run declared the **same condition set** as the 32 runs recorded before it — and `records.py` compares condition sets, so the two populations compared as identical when they are not. Runs now declare `env-sampler-5s`, and a test asserts no committed run already carries it |
| the sampler's pod query was unfiltered | `items[0]` rather than the image-and-phase filter every other `kubectl` read here uses. Right after a rollout it could resolve a Terminating pod and silently null the whole `pod_*` series |
| runs in flight read as unreadable | so running the diagnostic mid-campaign understated its own attempt count |

**Three of my own tests asserted nothing**, which matters more than the code
defects because each was cited as evidence:

- `TestCumulativeCountsCannotRecoverTheWithinBucketShape` compared one
  expression **with itself**. The Phase 1 commit message claimed the
  limitation was "asserted rather than only documented". It was not. It now
  is: two raw populations differing only *within* (0.1, 0.25] ms produce an
  identical trace (0.246907 ms) over true p95s of **0.102 ms and 0.249 ms** —
  a 2.4× real difference the counts cannot see.
- `TestTheTraceDoesNotChangeTheFigure` asserted `f(x) == f(x)`, since the
  wrapper *is* the trace's value. Replaced by a golden window with an
  independently computed expected figure.
- `test_brackets_that_do_not_overlap_are_separate_events` used a
  single-runtime fixture, so it short-circuited on the runtime check and
  **never reached the bracket comparison it was named for**. The cross-runtime
  overlapping and non-overlapping cases are now both covered.

Also recorded rather than fixed: two of the four `Method` constants
(`bucket-upper`, and the loop fall-through) are **unreachable** from any
exposition — the loop runs only when the span is positive, so interpolation
always wins. They are kept as defence and the suite now says so instead of
pretending to cover them.

### 3.8 A registration gap this story cannot close

**CLOSED 2026-12-26 by Story 10.4d**, exactly as this section hands it over.
`validation_plan.py`'s `separation_of_run_classes` now registers a bar per
marker, indexed over `records.RUN_MARKERS` so a marker with no bar raises
rather than being omitted, and `regime-diagnostic`'s entry names what it bars
(band fitting, the validation statistics, every published baseline) and how
many runs it bars — 25 in the diagnostic corpus, of which 24 are the
campaign's scheduled attempts. The plan's hash moved `b080e05fda96` →
`8606fc2f5097` with no threshold touched, and both superseded hashes and what
each applied to are preserved in `validation-plan.json`'s
`superseded_registrations`, so this section's citation of `b080e05fda96` still
resolves. The original finding follows.

`regime-diagnostic` is **not** in any registered declaration.
`validation_plan.py`'s `separation_of_run_classes` (hash `b080e05fda96`) still
names only `instability-case` as barred from the clean statistics, the band fit
and every published baseline. The bar that keeps 24 Phase 2a runs out of those
places lives only in `records.py`'s marker tuple.

This is inconsistent with the epic's declare → register → generate pattern, and
it is deliberate: adding the marker to the registered plan **moves the plan
hash**, which is frozen for the duration of this story. A reader of the
registered plan today concludes only instability cases are barred. Closing it
means re-registering the plan, which is a researcher decision, not a defect to
fix quietly — **carried as an open item for 10.4d**, which already has to add
the `calibration-run` class and will have to move that hash anyway.

## 3.9 Is a Phase 2a run comparable to the level it is judged against?

**A claim first published in this section on 2026-12-26 is WITHDRAWN the same
day, by a check that should have come first.** It is recorded rather than
quietly removed, because the error is instructive and is this repository's own
documented pitfall.

**The withdrawn claim.** That Phase 2a's run-to-run spread was elevated
**2.56×** (go) and **5.65×** (python) over the historical corpus, with this
story's own 5-second sampler as the leading candidate cause.

**Why it was wrong.** It compared a **selected** group to an **unselected**
one. The historical figure is the spread of regime A's 22 runs — a group
chosen by splitting the corpus at its largest gap, which minimises within-group
spread *by construction*, as §3.1 already records. The Phase 2a figure was the
spread of **every** attempt, off-regime runs included. A mixture of levels is
wider than one level; that extra width is **the signal the campaign is looking
for**, not noise added to it. The ratio was an artifact of the comparison.

**Like for like, restricting both sides to regime A:**

| | historical σ̂ (n=22) | Phase 2a regime A σ̂ | ratio | offset |
|---|---|---|---|---|
| go | 0.000079 | 0.000081 (n=6) | **1.02×** | +0.75 σ̂ |
| python | 0.004589 | n=2 — **not reportable** | — | — |

**go's spread is indistinguishable from the historical corpus's.** The
instrumentation hypothesis is **not supported** for go, and python's
like-for-like group is two runs, which is no estimate of a spread at all — the
relative SD of a range-based estimate is ~0.76 at n=2 against ~0.19 at n=22, so
the "3.00×" that group yields is noise with a number on it. `dispersion_check`
now refuses to report a ratio below n=4, and the mixture figure is printed
beside it marked **NOT comparable**.

**A second, independent check agrees.** Within-run SD over the declared steady
window is barely moved — go **1.12×** (median 0.000194 → 0.000218), python
**1.38×** (0.008506 → 0.011748). A per-tick perturbation from the sampler
would raise this roughly in proportion to any between-run effect. It does not.

**What survives, and it is the narrower point.**

- The two groups are genuinely **not condition-identical**: against the
  committed records, **11 runs declare `env-sampler-5s` and all 11 are Phase
  2a's; none of the 189 historical runs declares it.** The confound is real and
  perfectly aligned with the campaign, so it cannot be *measured* here —
  it simply has no observed effect in the data above.
- Therefore an off-regime verdict is still **reported rather than
  interpreted**: `declared_outcome()` carries `off_regime_is_confounded` and
  does not claim the two-level model has failed. But the reason is now "the
  condition differs and its effect is unmeasured", not "the spread is inflated".
- **The tolerance is sound.** It rejects **0 of the 22** historical regime-A
  runs in both runtimes, so the off-regime rate is not a threshold artifact.
  That check was right and is unchanged.
- O3's **clean-arm re-baseline** (5 runs × 2 runtimes under post-sampler
  conditions) remains the experiment that would close the confound properly.

**The lesson, recorded for later stories.** §3.1 states plainly that both
historical spreads are biased low because the split was taken at the largest
gap. This section then compared against those very spreads without accounting
for it. Writing a caveat down is not the same as applying it. The guard now in
place is a test that compares the two sides **after** restricting both to the
same regime, and would have failed on the original figures.

## 3.10 One observation at the co-tenant boundary, reported with its chance rate

> **SUPERSEDED by §4a.3 — kept as the record of what was published mid-campaign
> and why it did not survive.** This snapshot was taken at attempt 13 of 24.
> On the full set python's separation **breaks** (present max 0.880134 exceeds
> absent min 0.874427) and both runtimes overlap. The go row below is also
> contaminated: its n=5 includes the smoke test, which is not a scheduled
> attempt — corrected, go's present half is n=4, median 0.242281. Quote §4a.3,
> not this table.

python's three post-exit attempts sit **entirely above** its three pre-exit
attempts, with no overlap:

| | n | median | range | verdicts |
|---|---|---|---|---|
| python, co-tenant **present** | 3 | 0.864606 | [0.850416, 0.880134] | A=2, UNSEEN=1 |
| python, co-tenant **absent** | 3 | 0.908390 | [0.888025, 0.910692] | INTERMEDIATE=3 |
| go, co-tenant **present** | 5 | 0.242299 | [0.242229, 0.242777] | A=4, INTERMEDIATE=1 |
| go, co-tenant **absent** | 3 | 0.242434 | [0.242344, 0.242620] | A=2, INTERMEDIATE=1 |

**Every reason to distrust it, stated first.**

- The **chance of complete separation** of two exchangeable groups of three is
  exactly `2·3!·3!/6!` = **0.10**. One pattern in ten arises with no effect.
- The boundary is **post-hoc** (§3.5a) — chosen by an event, not by design.
- **go does not replicate it**: its halves overlap.
- The halves differ in **elapsed time** as well as in condition, and §3.3
  cannot rule out ordinary host drift over four hours.
- The direction is **counterintuitive**: removing a competing tenant is
  associated with *worse* latency, not better.

**Why it is recorded anyway.** It is the only comparison in this campaign where
a pre-declared classification and an externally-caused condition change line up
on the same boundary, and python's post-exit runs land at ~0.908 — close to
where the 2026-12-23 sham controls sat (0.900/0.902, §7.1), which is a level
the clean corpus never visits. Two independent routes arriving at the same
off-regime level is worth a prospective test.

**It is not evidence for the co-tenant as a mechanism**, and no test statistic
is quoted. `condition_summary` reports the separation and its exact chance rate
together, so the figure cannot be quoted without it.

## 4. Outcomes — all are publishable, and two block the ladder

| outcome | condition | consequence |
|---|---|---|
| **IDENTIFIER VALIDATED** | ≥3 counted transitions, a candidate separates them numerically, **and** 2b confirms it prospectively on disjoint runs | the rule is pre-registered; the ladder may proceed with every run carrying its regime; MME is re-derived per regime |
| **CANDIDATE ONLY** | a field separates the historical transitions but 2b does not confirm it, or 2b cannot be sized | published as a candidate; the regime is treated as **unidentifiable**; returns to the researcher under O4's terms |
| **MEASUREMENT UNTRUSTWORTHY** | the counts show p95 moved while the mass did not | **the ladder does not run.** The published p95 is not measuring what a floor would be about; returns as a Story 10.1 question |
| **MAGNITUDE UNINTERPRETABLE** *(added 2026-12-26)* | the counts show the mass **did** move, so the figure is not an artifact — but the true quantile is bounded only by its bucket, so the figure's **magnitude** cannot be read | the ladder may run on the figure as an **indicator**, but no floor, MME or effect size may be quoted in latency units without stating the bucket bound. The witness must be defined on the tail mass, not on the reported p95 |
| **NOT ESTABLISHED** | fewer than 3 counted transitions in 24 runs | report what was captured, publish the limitation, return to the researcher: extend the budget, or proceed with a declared limitation that regime membership cannot be determined prospectively. **No silent extension, no proceeding as though the mechanism were known.** |

**Why the fifth row was needed.** The original four had no slot for the case
§1.2 actually measured. MEASUREMENT UNTRUSTWORTHY is defined as *"p95 moved
while the mass did not"* — the artifact case. What the counts show is the
reverse: the mass **did** move, by at least 4.75 pp, so the figure is not an
artifact; yet go's true p95 ratio remains bounded only to **(1.0, 5.0)**
against a reported 1.942×, because cumulative counts cannot locate a value
inside its bucket. The figure is a sound *indicator* of a real change whose
*size* it cannot report. Neither "trustworthy" nor "untrustworthy" states
that, and on the current evidence **MAGNITUDE UNINTERPRETABLE is the row go
falls in.**

An INTERMEDIATE or UNSEEN regime (§3.1) is reported under whichever outcome
obtains and additionally flags the two-level model as inadequate.

**IDENTIFIER VALIDATED is unreachable from Phase 2a alone**, by construction:
it requires 2b's prospective confirmation, which is separately gated. The most
Phase 2a can return is CANDIDATE ONLY. `regime.declared_outcome()` derives
which row obtains from the data rather than leaving it to prose.

## 4a. Phase 2a result — executed 2026-12-25T16:19Z to 2026-12-26T03:53Z

24 attempts, 24 clean exits, 0 skipped, 0 without a run directory
(`campaign-ledger.json`). With the smoke test and the two aborted starts, 27
run directories are committed; every attempt is preserved.

**The analysed set is the 24 SCHEDULED attempts — 12 go, 12 python.** The
smoke test `20261225T160146Z-go-validation-r100` declares
`regime-diagnostic`, so it is in the diagnostic *corpus*, but it is not a
scheduled attempt and is excluded. Membership is decided by what a run
declares — the `phase-2a` token **and** an `attempt-N` — not by a run-id
blacklist, so any future off-schedule run is excluded structurally. Note
`phase-2a-smoke` *contains* `phase-2a`, so the tokens are compared whole;
a substring test admits the very run the rule exists to exclude.

**The derived outcome is `NOT ESTABLISHED`** — 0 counted host events against
the 3 the pre-declared stopping rule requires. The label is derived by
`regime.declared_outcome`, not asserted.

### 4a.1 The substantive finding: regime B was never reached

| runtime | A | INTERMEDIATE | UNSEEN | **B** |
|---|---|---|---|---|
| go | 9 | 3 | 0 | **0** |
| python | 5 | 6 | 1 | **0** |

(12 scheduled attempts per runtime.)

Not one run in either runtime reached regime B in 12 hours. **Nine**
transitions were recorded; none is a counted host event. The historical A→B
shift — the whole object of the investigation — did not recur once.

### 4a.1a The stopping rule never evaluated — found in review, after the fact

The driver's stopping-rule snippet unpacked **three** values from
`regime.transitions`, which returns **two**, inside `try/except: print(0)`
and `2>/dev/null || echo 0`. Every evaluation during the campaign raised
`ValueError`, printed `0`, and logged `counted host transitions so far: 0`
as though it were a reading. **The rule could not fire for all 24 attempts**,
and `campaign-ledger.json`'s `counted_transitions_after: 0` on every row is
that masked crash, not a measurement.

**The outcome is unaffected and is not being defended here.** The published
count comes from the independent final analysis, which computes a genuine
zero because regime B was never reached — now pinned by
`ThePublishedCampaignFiguresArePinned` against the committed records. What
was lost is the *option* to stop early: the budget was "24 attempts **or** 3
counted transitions" and only the first was ever operative. Had three
transitions occurred, the campaign would have run to 24 regardless.

This is exactly the imputation the rest of the story forbids — `monitor-host.sh`
carries "Absent sources are null, never 0" — and it shipped in the same story.
The masks are removed, a failed evaluation now **aborts** the campaign, and
the test executes the snippet rather than pattern-matching it, because the
defect was an arity mismatch that no pattern match would have seen.

### 4a.2 The predictor search returns nothing, structurally

All **18** candidate fields report `needs both A and B`. Not one is
*evidence against* a predictor: with no B-classified run, no field can be
tested at all. **Phase 2a cannot answer the prospective-identifier question
even in principle**, which is a finding about this design rather than about
the host. Any later story that reads "0 separating fields" as a negative
result has misread it.

### 4a.3 Two claims this campaign killed

**The co-tenant separation did not survive.** At 3 vs 6 runs python's two
halves were completely separated (medians 0.864606 present, 0.908390
absent). At the full 3 vs 9 they **overlap** — present reaches 0.880134,
absent starts at 0.874427. It was published as provisional with an exact
chance of 0.10; at 3 vs 9 that chance is 0.0091, and the separation still
failed to hold. Both runtimes now overlap. Nothing survives here.

On the corrected 24-attempt set go's present half is n=4 (median 0.242281,
range [0.242229, 0.242777]) and its absent half n=8 (median 0.242418, range
[0.242278, 0.242813]); python's halves are unchanged at 3 and 9.

**The instrumentation is not inflating the spread**, confirming §3.9's
withdrawal from the other direction. Like for like within regime A:

| runtime | historical σ̂ (n=22) | Phase 2a σ̂ | ratio |
|---|---|---|---|
| go | 0.000079 | 0.000072 (n=9) | **0.91×** |
| python | 0.004589 | 0.006676 (n=5) | **1.45×** |

Offsets are +1.04σ (go) and +1.19σ (python). The mixture figures (0.000179,
0.021021) are
reported as **NOT comparable** by `dispersion_check` and must not be quoted
against a historical σ̂: the historical group is selected within one regime,
so a mixture's extra width is the signal, not added noise.

### 4a.4 What this does and does not license

It does **not** establish that the host is stable, that the two-level model
is wrong, or that the earlier regimes were artefacts. Ten runs sit off both
declared levels, and `env-sampler-5s` is declared by every Phase 2a run and
no historical one, so that confound cannot be separated from this campaign.
The off-regime verdicts are **reported, not interpreted**.

It does establish that **a 24-attempt, 12-hour campaign at 30-minute spacing
is not a design that captures this phenomenon.** Three counted events were
needed and zero arrived. §3.3's budget model put P(N≥3) at 0.334 with an
exact 95% CI of [0.002, 0.977] — the observed zero sits comfortably inside
it, so the budget was never likely to suffice and the result is consistent
with the model rather than a surprise. A longer or differently-triggered
campaign is Phase 2b's problem, and Phase 2b remains separately gated.

## 5. Acceptance criteria for Story 10.4b

1. **Phase 1 (done):** `make verify` green; the persisted interpolation inputs
   recompute the recorded p95; older sample files still read; the within-bucket
   limitation asserted in the suite. §8.
2. Phase 2 runs to its stopping rule within 24 runs, every attempt retained.
3. Classification, transition counting and the budget are applied **as
   pre-declared in §3**, with ambiguous and unseen runs reported, not coerced.
4. A regime identifier is reported as such **only** after 2b validates it on
   disjoint runs; otherwise it is a candidate.
5. The report states one of §4's outcomes explicitly, with its evidence.
6. No threshold registered, no baseline measured, no verdict changed, CAP-4
   still refused. Regimes neither pooled nor retrospectively selected.

## 6. What this protocol deliberately does not do

- It does not fix the histogram resolution. §2.1 names two options if a finer
  diagnostic proves necessary; both are deferred and option 1 is an AD-4 change
  that moves the boundary hash.
- It does not touch java or node (I5).
- It does not settle O1, O2 or O3. §7 records their current direction.
- It does not establish a **causal mechanism** (§1.1) — only whether the
  measurement is trustworthy and whether a regime can be identified
  prospectively.

## 7. Researcher direction on the outstanding decisions, as recorded

| id | direction | effect here |
|---|---|---|
| **O1** | open, pending a validated uncertainty procedure | **OPEN.** A candidate procedure is implemented and its *arithmetic* is cross-checked (§7.4); the **coverage check O1 asks for has not been done**. The sham comparison stays **descriptive** and the 5% test claim stays withdrawn (§7.1) |
| **O2** | prefer preserving the 4-minute protocol for comparability; investigate adequate precision without changing it; if 6 minutes becomes necessary, require equivalent clean-arm revalidation | **RESOLVED FOR CLASSIFICATION — 4 minutes is kept, §7.2.** No revalidation is triggered. Precision for the *effect witness* is 10.4c's and stays open |
| **O3** | prefer independent reliability confirmation for **both** intervention types if the claim covers both; recalculate costs before approval | **COSTED — §7.3.** 120 runs, 15.2 h back to back. Approval still withheld |
| **O4** | 24-run maximum and 12-hour schedule acceptable in principle; execution withheld pending this review | adopted verbatim in §3.3 |

### 7.1 The sham comparison is descriptive, not a calibrated test

The r3 proposal called `F(R)` — the 95th percentile of |HL| over sham injections
across a runtime's controls — a "calibrated one-sided test at ~5%". **That claim
is withdrawn.** Three reasons, none yet addressed:

1. **Dependence.** The sham values come from 86 overlapping window placements
   per control run. They are heavily dependent, so the 95th percentile of 172
   values is not the 95th percentile of 172 independent draws, and its sampling
   error is far larger than the count suggests.
2. **Control sample size.** It rests on **two** admissible control runs per
   runtime. A null distribution estimated from two runs cannot carry a 5%
   tail claim however many placements are slid across them, because the
   between-run component — the one that matters, given §1's regime finding — is
   estimated from a single degree of freedom.
3. **No empirical coverage check.** Nothing has verified that a threshold at
   this quantile actually rejects ~5% of undisturbed segments. Until a coverage
   simulation on control data says so, the rate is nominal, not measured.

**What survives:** `|HL|` compared to `F(R)` remains a useful **descriptive**
ordering — it says a run's shift is large or small relative to what undisturbed
runs of that runtime exhibited. It supports statements like "go delivered
nothing comparable to python's", and it does **not** support a stated error
rate. Every figure in the r3 cross-tab stands as a measurement; only the word
"test" and the "~5%" are withdrawn. Restoring either needs (1)-(3) addressed,
which is O1's work and needs more than two control runs.
**A fourth objection, larger than the first, added 2026-12-26.** The two
admissible python controls behind `F(python) = 0.006245` are
`20261223T153324Z` (0.900071) and `20261223T154013Z` (0.901536) — the pair
from §3.1's amendment. They sit at a level found in **no clean run**, 1.35
regime-A widths above regime A's observed maximum, and under the amended rule
they classify **INTERMEDIATE, not regime A**. Both go controls exceed regime
A's observed *maximum* (0.242422) in raw value, but only `154702Z` (0.242721)
exceeds the 3σ̂ tolerance — `155356Z` (0.242465) classifies as regime A at
2.6σ. Stated precisely because the two claims are not the same.

**Measured and stronger than first written:** not one python run in the
instability arm is regime A, and the two groups sit on **opposite sides** of
it — the controls 6.8σ and 7.1σ above level A, four of the six injected runs
3.2σ–8.2σ below. The null and the runs it judges differ in baseline level by
~0.05 ms, **half the entire A-to-B separation**. The full table with regime
membership is now in the proposal's §2.4.

So the sham null is estimated on runs at a level that does not occur in the
population it is used to judge. Since python's fluctuation scale is strongly
level-dependent (regime A spread 0.0175 against regime B's 0.0026, a 6.8×
difference), **a null estimated at one level is not the null of the other**,
and this is plausibly a larger problem than the dependence that reason 1
names. It is also a **direct contradiction with §2.8**, which promises that
every claim is published with its regime membership: §2.4's cross-tab
publishes no regime column for any of the twelve runs or for the controls.
Adding that column is owed before any of these figures is quoted again.

### 7.2 O2 — four minutes is enough, measured

The question was whether adequate precision is reachable without extending the
recording. It is, by a wide margin, for the quantity this protocol decides.

Measured on `20261225T160146Z-go-validation-r100`, a 4-minute run:

| | value |
|---|---|
| selected window | 96 samples |
| within-run SD of the window p95 | **0.000240 ms** |
| classification tolerance (3 × regime A spread) | 0.000906 ms |
| regime separation (go) | **0.228207 ms** |
| **separation ÷ within-run SD** | **≈ 950×** |
| observed distance from the declared level | 0.000116 ms |

**Two caveats, both material.** The 96 samples come from a 10-second trailing
window sampled every second, so they overlap roughly tenfold and the SD above
is *not* an independent-sample SD — it understates the true sampling error.
That does not threaten the conclusion: the separation would have to be
overstated by **two orders of magnitude** for 4 minutes to be inadequate here.

A sentence comparing the between-run spread to the within-run SD as "1.3×" has
been **withdrawn** — it set a range over 22 runs against a sample SD within one
run, which are not comparable scales. Put on one scale they are *equal*
(7.91e-5 against 8.05e-5); see §7.4's closing note, which draws the opposite
conclusion for anything finer than classification.

**Scope — and the heading overstates it.** "Four minutes is enough" is true
**for regime classification**, which is the only question this section answers,
and there the separation is 950× the within-run SD (or 756× its between-run
range — two different ratios, both appearing in earlier drafts unlabelled).
It says nothing about precision for the **effect witness**, whose effects are
far smaller; that is 10.4c's question and remains open. O1 is marked *costed
and reasoned* rather than *resolved* for that reason.
Because 4 minutes is kept, the clean-arm revalidation the researcher attached
to a 6-minute protocol is **not** triggered.

### 7.3 O3 — both intervention types, costed

Per-run wall clock is **455 s (7.6 min)**, measured from this campaign rather
than estimated: 4 m recording, a 50/100/150 req/s ladder at 45 s a rung, 30 s
settle, and setup.

| component | runs | hours | basis |
|---|---|---|---|
| 10.4d calibration sweep | 30 | 3.8 | 5 magnitudes × 3 repeats × 2 runtimes |
| 10.4e ladder, intervention A | 24 | 3.0 | 4 rungs × 3 repeats × 2 runtimes |
| 10.4e ladder, intervention B | 24 | 3.0 | 4 rungs × 3 repeats × 2 runtimes |
| negative controls, type A | 6 | 0.8 | 3 shams × 2 runtimes |
| negative controls, type B | 6 | 0.8 | 3 shams × 2 runtimes |
| reliability confirmation, A | 10 | 1.3 | 5 repeats at the floor × 2 runtimes |
| reliability confirmation, B | 10 | 1.3 | 5 repeats at the floor × 2 runtimes |
| **clean-arm re-baseline** | 10 | 1.3 | 5 × 2 runtimes under post-sampler conditions |
| **total** | **120** | **15.2** | back to back; **35.2 h** at 10 min between runs |

**The notable result: covering both intervention types *with* independent
reliability confirmation costs about what the r3 plan costed for one type
without it** (35.7 h). Preserving the 4-minute protocol under O2 is what pays
for the extra arms — a 6-minute recording would have added roughly 50% to every
row.

The **clean-arm re-baseline is a new line item** and follows from §3.7: the
environment sampler is now a declared condition, so post-sampler runs are not
condition-identical to the 32 recorded before it, and a ladder judged against
the old clean arm would be comparing across a condition change. Ten runs is the
minimum that gives each runtime a 5-run comparison.

Java and node are excluded throughout (I5). Including them would roughly double
every row and is not costed here.

**Approval is still withheld.** This is the recalculation O3 asked for, not a
request to proceed.

### 7.4 O1 — a candidate uncertainty procedure that does not resample

O1 waited on a *validated* procedure. Here is one, with the validation.

**The problem with the withdrawn intervals** was not the block length alone: it
was that the quantity being bootstrapped — a shift in the interpolated p95 —
sits downstream of a nonlinear amplification, and the only samples available
were 15 heavily dependent windows.

**The replacement changes the quantity.** The reported p95 is a deterministic
function of the window's bucket counts, so what actually moves a regime is the
**fraction of requests at or below a boundary**. That is a count out of the
window's own requests, and a count has an exact interval:

- `regime.exact_interval(k, n)` — Clopper–Pearson, computed in log space
  because `n ≈ 2000` per window overflows the direct sum.
- **Cross-checked against the project's own published figures.** At zero
  events the validation report publishes a one-sided 95% bound
  `1 − α^(1/n)` = **9.814%** for n=29 and **7.777%** for n=37. The
  implementation reproduces both to nine decimal places — **called at
  `alpha=0.10`**, because a one-sided 95% upper bound is the upper limit of a
  two-sided 90% interval. At the function's default `alpha=0.05` the two-sided
  upper limits are 11.944% and 9.489% instead; the doubling is not a
  discrepancy but it must be stated, or a reader checking at the default finds
  a mismatch.
- **This is an arithmetic cross-check, not the validation O1 asks for.** Two
  implementations agreeing confirms neither is miscoded; it says nothing about
  **coverage**. O1 requires a simulation on control data with a known injected
  shift, confirming a nominal 95% interval covers at ~95%. That has **not**
  been run, and it is precisely what would expose the binomial-independence
  assumption flagged in §1.2. Calling the cross-check "validation" would
  reintroduce the substitution O1 exists to prevent.
- **No block length, no replicates, no RNG.** A test asserts the source
  contains no resampling parameter, because a parameter that cannot be set is a
  parameter that cannot be set wrongly.

**Applied to the measured window:**

| | value |
|---|---|
| requests ≤ 0.25 ms | 1795 of 1799 |
| p̂ | 0.99778 |
| exact 95% interval | [0.99432, 0.99939], width **0.00508** |
| must cross to move the figure one bucket | **4.78%** |
| across 233 steady windows | 4.33% – 4.95% |

**The required crossing is ~9× the interval width**, so §1.2's conclusion — that
go's step requires a real distributional change — survives the sampling error by
close to an order of magnitude. That is the first quantitative uncertainty
statement in this story that rests on something other than a withdrawn method.

**What it does not cover, and why O1 is not closed.** The interval is *within
one window*. Windows overlap roughly tenfold at a 10-second window sampled
every second, so this says nothing about the **run-to-run** term — which, given
§1's regime finding, is the term that matters most. That half is still
estimated from between-run spread over 22 and 7 runs, and it is still the
weaker evidence. **O1 stays open** on two counts — no coverage check, and no run-to-run term.
What has changed is that the within-window half now has an interval at all,
computed by a method with no tunable parameter, so 10.4c's effect witness can
be defined on a quantity that admits one.

**A correction that points the other way.** §7.2 compares a *range over 22
runs* to a *sample SD within one run* and reports them as "1.3×". On
comparable scales they are equal: σ̂_between = 0.000302/3.819 = **7.91e-5**,
and the standard error of the window mean, with the overlap taken into account
(**n_eff = 8.3** of the selected window's 93 samples, from a measured ACF of
0.928 / 0.846 / 0.762 / 0.671 / 0.568 at lags 1–5), is **8.44e-5**. *Both
recomputed here; an earlier draft quoted n_eff ≈ 8.9 and 8.05e-5 from the
review. The conclusion is unchanged — they remain equal.* Within-run sampling error
and between-run variation contribute about **equally** to a run-level figure —
so for anything finer than regime classification, lengthening the run is *not*
negligible, and doubling to 8 minutes would tighten the run-level SD by ~14%.
That is the comparison 10.4c needs, and it is a materially different
conclusion from the one the "1.3×" sentence conveys.


---

## 8. Phase 1 verification evidence

**Offline p95 reconstruction** — `TestTheFigureIsRecomputableFromWhatIsRecorded`
recomputes the quantile from the persisted fields alone
(`lower + (upper − lower) · (target − lower_count)/(upper_count − lower_count)`)
and requires agreement with the recorded value to 1e-12, and the recorded
`Fraction` to agree with the recomputed one.

**No figure changed** — `TestTheTraceDoesNotChangeTheFigure` runs the wrapper
and the trace over four windows, including one straddling the 0.25 ms edge and
one with tail mass, and requires identical values. Every committed p95 came from
that wrapper.

**Backward compatibility** — `TestAnOlderSampleFileStillReads` unmarshals a
pre-Phase-1 row and requires the figure to survive and the trace to be `nil`,
not a zero value. `TestTheTraceIsOmittedRatherThanWrittenEmpty` requires a
traceless row not to gain a `p95_trace` key.

**The limitation is asserted** —
`TestCumulativeCountsCannotRecoverTheWithinBucketShape`.

**Other cases** — counts are the window's own differenced distribution, not
since-birth; keys are whole microseconds with no `.`, `e` or `E`; an empty
window and a counter reset both report −1 with method `none`, never 0.

**The environment sampler** — five Python cases, including one that **runs the
real sampler function** against the live host and parses what it writes. That
case is why the sampler is correct: the first version emitted
`"psi_cpu_some_avg10":avg10=0.14`, which is not JSON, and only running it
revealed that. A live sample:

```
{"t":0,"ts":"2026-12-25T13:38:37Z","loadavg1":0.59,"psi_cpu_some_avg10":0.00,
 "psi_cpu_some_total":142933730,"psi_io_some_total":12551384,
 "cpu_khz":2170657,"thermal_mc":53000,"pod_nr_periods":14718,
 "pod_nr_throttled":3,"pod_throttled_usec":59777,"pod_usage_usec":15254156,
 "pod_cgroup":"…/kubelet-kubepods-pod0f1d6f91_….slice"}
```

Two things worth noting from the probe: the pod's cgroup shows **non-zero
throttling** (`nr_throttled` 3) at a 250m limit, and CPU frequency moved between
2.17 and 3.78 GHz across consecutive ticks. Both are plausible contributors to a
latency regime change and neither was observable before. **This is an
observation from an instrumentation probe, not evidence of a mechanism** — it is
what Phase 2 exists to test.

**Regression demonstration against `HEAD`:** reverting the Go instrumentation
fails the package build (the new cases reference types that do not exist);
reverting the sampler fails all five environment cases (3 failures, 2 errors).

**Gate:** `make verify` **exit 0**. `test_validation_plan.py` 75 → **80 OK**,
`test_records.py` 126 OK, `internal/scaleout` OK, every other suite green.

**Frozen state after the work:** plan hash `b080e05fda96`; `records.json`,
`validation-plan.json` and all five `thresholds/*.yaml` unchanged; band and
amplitude `resolved: false`; `RUN_CLASSES` still the original three
(`calibration-run` arrives with Phase 2, not before); no run directory or
recorded verdict touched.
