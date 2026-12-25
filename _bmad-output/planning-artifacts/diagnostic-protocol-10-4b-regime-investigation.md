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
bimodal, in both runtimes, stepping at the same instant (2026-12-23 09:17 UTC)
with identical image digest, CPU limit and offered rate:

| runtime | regime A | regime B | ratio |
|---|---|---|---|
| go | n=22, median 0.242262 ms, spread 0.000302 | n=7, median 0.470469 ms, spread 0.001930 | **1.94×** |
| python | n=22, median 0.868962 ms, spread 0.017525 | n=7, median 0.979196 ms, spread 0.002573 | 1.13× |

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

**The measurement is trustworthy for go.** In regime A:

| quantity | measured |
|---|---|
| requests completing ≤ 0.25 ms | **99.75%** |
| mass inside the crossing bucket (0.1, 0.25] ms | **93.7%** |
| interpolation fraction across it | **0.9492** (historical regime A: 0.9475–0.9495) |
| **requests that must cross 0.25 ms to move the reported p95 one bucket** | **4.33%–5.39%** (p5–p95 over 217 windows) |

The reported p95 leaves regime A only when the cumulative count at 0.25 ms
falls below the 95% target — that is, when at least **4.75 percentage points**
of the distribution move from ≤ 0.25 ms to above it. **go's 1.94× step is
therefore a real distributional change, not an interpolation artifact.**

**This supersedes the earlier reading, and the earlier reading was not wrong —
it was answering a different question.** From the recorded p95 *alone*, as the
historical corpus holds it, inverting the interpolation is underdetermined and
the step places **no** lower bound on the real change: the infimum is zero,
reachable by a degenerate count distribution with nearly all mass just below
the boundary. The measured distribution is not degenerate, so with the counts
persisted the bound is real and is ~4.75%. **That gap between "no bound" and
"4.75%" is exactly what Phase 1 bought.**

Two limits on this inference, stated rather than buried:

- It rests on **one** live run. Its interpolation fraction falls inside the
  historical regime-A range, so the shape is closely comparable — but a
  matching fraction constrains the *relationship* between the counts at 0.1
  and 0.25 ms, not their absolute values, and the historical counts were never
  persisted. Phase 2a's runs test this across 24 attempts.
- It bounds the change **leaving regime A**. Regime B's shape is still
  unmeasured, so nothing here bounds the return transition.

**python remains unresolved and cannot be resolved by this instrument.** Its
two levels sit *inside* (0.5, 1.0] ms, the interpolation moving 0.718 → 0.957
across one bucket. §2.1's assessment stands: an out-of-band latency sample is
required, and more runs at this resolution will not substitute for it.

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

Fixed before any run; no boundary is chosen after seeing the data.

**Reference levels**, from the admissible clean corpus:

| runtime | level A | level B | midpoint |
|---|---|---|---|
| go | 0.242262 ms | 0.470469 ms | **0.356366 ms** |
| python | 0.868962 ms | 0.979196 ms | **0.924079 ms** |

**Classification of a run's window-mean p95 `m`:**

- **A** if `|m − A| ≤ 3 × spread_A` ; **B** if `|m − B| ≤ 3 × spread_B`, using
  each regime's own observed spread (go 0.000302 / 0.001930; python 0.017525 /
  0.002573).
- **AMBIGUOUS** if it satisfies both, or neither while lying between them.
- **UNSEEN** if it lies outside both intervals and outside the interval between
  them — a third level, not a noisy A or B.

**Ambiguous and unseen runs are retained, reported, and counted toward the
budget, and are NOT forced into A or B.** An UNSEEN run is a finding in its own
right: it would mean the quantity has more than two levels, and a two-level
model chosen in advance would have hidden it.

### 3.2 Transition counting

- A **transition** is a change of classified regime between **temporally
  consecutive runs of the same runtime**.
- A transition to or from AMBIGUOUS or UNSEEN is recorded but **does not count**
  toward the stopping rule: the rule exists to collect clean A↔B evidence.
- **A host transition is counted once.** Both runtimes stepped at the same
  instant on 2026-12-23, and they are the same underlying event. Transitions in
  go and python whose bracketing runs overlap in time are **one** transition.
  Counting two would halve the real budget and inflate the evidence.
- Because runs alternate between runtimes, a transition is bracketed to within
  one hour. That bracket is published with it; the series in
  `environment-series.jsonl` is what narrows it further.

### 3.3 Schedule, budget and stopping rule (O4)

- **One run every 30 minutes over 12 hours, alternating go and python: 24 runs
  maximum.** Spread rather than back-to-back because the observed transition
  period is *hours*; 24 consecutive runs would span 3.6 h and could plausibly
  capture nothing.
- **Stop** at 3 counted transitions, or 24 runs, whichever first.
- Not extendable without a further researcher decision.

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
not met, and was not met when the historical corpus was taken.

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

## 4. Outcomes — all are publishable, and two block the ladder

| outcome | condition | consequence |
|---|---|---|
| **IDENTIFIER VALIDATED** | ≥3 counted transitions, a candidate separates them numerically, **and** 2b confirms it prospectively on disjoint runs | the rule is pre-registered; the ladder may proceed with every run carrying its regime; MME is re-derived per regime |
| **CANDIDATE ONLY** | a field separates the historical transitions but 2b does not confirm it, or 2b cannot be sized | published as a candidate; the regime is treated as **unidentifiable**; returns to the researcher under O4's terms |
| **MEASUREMENT UNTRUSTWORTHY** | the counts show p95 moved while the mass did not | **the ladder does not run.** The published p95 is not measuring what a floor would be about; returns as a Story 10.1 question |
| **NOT ESTABLISHED** | fewer than 3 counted transitions in 24 runs | report what was captured, publish the limitation, return to the researcher: extend the budget, or proceed with a declared limitation that regime membership cannot be determined prospectively. **No silent extension, no proceeding as though the mechanism were known.** |

An UNSEEN regime (§3.1) is reported under whichever outcome obtains and
additionally flags the two-level model as inadequate.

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
| **O1** | open, pending a validated uncertainty procedure | **a candidate procedure is now implemented and validated — §7.4.** The sham comparison stays **descriptive** and the 5% test claim stays withdrawn (§7.1) |
| **O2** | prefer preserving the 4-minute protocol for comparability; investigate adequate precision without changing it; if 6 minutes becomes necessary, require equivalent clean-arm revalidation | **RESOLVED — 4 minutes is kept, §7.2.** No revalidation is triggered |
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
overstated by **two orders of magnitude** for 4 minutes to be inadequate here,
and the independent between-run spread (0.000302 ms over 22 runs) is itself
only 1.3× the within-run figure.

**Scope.** This resolves precision for **regime classification**, which is a
750-fold separation. It says nothing about precision for the **effect witness**,
whose effects are far smaller; that is 10.4c's question and remains open.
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
- **Validated against the project's own published figures.** At zero events the
  validation report publishes `1 − α^(1/n)` = **9.814%** for n=29 and
  **7.777%** for n=37. The independent implementation reproduces both to nine
  decimal places. Two implementations agreeing on committed numbers is the
  check the withdrawn bootstrap never had.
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
weaker evidence. **O1 stays open**; what has changed is that the within-window
half is now exact and validated rather than absent, and the effect witness in
10.4c can be defined on a quantity that has an interval at all.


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
