# Draft amendment to A13 — effective sample size

**Status: DRAFT. Nothing here is registered.** `validation-plan.json` still
carries A13 as written and `records.json` carries no value for any criterion
proposed below. This document is the evidence and the wording a decision
would rest on; the decision is the researcher's.

Prepared 2026-12-27, Epic 10 (`spec-calibration-records`), under approval to
*develop and evaluate* the amendment.

---

## 1. Why replacing the requirement is even on the table

A13 requires `n_eff >= 20` on the during segment. `n_eff` is a **proxy**: it
stands in for "this interval can be trusted". Epic 10's campaign measured the
thing it proxies for — coverage, false-separation rate, detection power and
width — and the proxy and its target point in different directions.

- **The requirement is unreachable at the registered protocol.** Integrated
  autocorrelation time over 29 clean runs per runtime has a median of 8.7
  (`go`) and 8.9 (`python`) and a maximum of 31.2 and 49.4. At the median,
  `n_eff >= 20` needs roughly 175–178 during samples; a 4-minute run admits
  140. At the maximum it needs 600–990.
- **Pursuing it damages what it protects.** On the earlier measurement,
  `python`'s interval width grew and its detection power at one rung gap fell
  to zero as the during segment lengthened, because a longer
  pre-against-during contrast spans more of the run's own slow drift. That
  particular measurement has since been **withdrawn** (§6), but the mechanism
  it revealed is not in dispute and nothing has been measured that reverses
  it.
- **`n_eff` is also an upper bound, not an estimate.** The initial-positive-
  sequence truncation understates τ, so every `n_eff` reported is optimistic.
  A requirement unmet at an upper bound is unmet.

A requirement that cannot be met at any feasible duration, and whose pursuit
degrades the quantities it exists to guarantee, is **dominated** by measuring
those quantities directly. That — not "the corpus cannot reach 20" — is the
argument. The corpus's limits are a budget question and appear in §7.

## 2. The protocol this amendment assumes

- **Run length: 4 minutes, retained.** Every committed baseline, threshold,
  probe figure and conformance row was measured at it. Changing it
  invalidates all of them at once (§8) and buys an inference that measures
  worse.
- **Pre segment: 100 samples. During segment: 60 samples.** 60 is the
  shortest length at which anything was decidable in the leaky campaign, and
  the shortest at which the pooled estimator produced a usable interval in
  the independent one. A shorter segment refuses outright: at 15 and 30
  samples the block is longer than the segment it resamples.
- **Interval estimator: the drift-aware moving-block bootstrap.** The plain
  moving-block bootstrap is **rejected on evidence** and must not be
  readmitted: it under-covered at every length because the dominant
  uncertainty is between-window drift that a within-placement resample cannot
  see.

## 3. The repeat-selection rule

> The smallest number of runs per rung at which that runtime meets all four
> criteria on **the pooled estimator's own measured evidence**, with the
> **bound** read rather than the point estimate.

Three things it settles deliberately.

- **It is per runtime.** `go` and `python` need not take the same number, and
  a shared count would either waste `go`'s runs or under-run `python`. One
  rule, applied separately, is not four rules.
- **It reads the pooled estimator's own evidence.** Averaging `k` draws makes
  a *different* estimator. Single-run coverage does not transfer to it, so
  the pooled campaign measures coverage, false separation, power and width
  for the pooled estimator directly.
- **It reads the bound, not the point estimate.** A `k` that merely lifts a
  point estimate to 1.000 has not met the criterion.

## 4. The four criteria proposed in place of `n_eff >= 20`

| # | Criterion | Read as |
|---|---|---|
| 1 | Coverage calibrated at every magnitude **including zero** | the exact interval on the coverage count **contains** 0.95 |
| 2 | False-separation rate within its ceiling | exact **upper** bound ≤ ceiling |
| 3 | Detection power at one rung gap above its floor | exact **lower** bound ≥ floor |
| 4 | Interval **narrower than the rung gap** | median width < gap, in MME units |

**Confidence convention, declared:** two-sided Clopper–Pearson at 95%, with
one end read per criterion. Reading one end of a two-sided 95% interval is a
one-sided statement at 97.5%, so every bound is **conservative** as a
one-sided claim, never the reverse. The earlier report described one-sided
bounds while the implementation computed two-sided ones; they are now the
same thing, stated.

**Criterion 4 is the one coverage cannot see**, and it is why coverage alone
is not a sufficient replacement: an interval can cover perfectly and still be
too wide to tell adjacent rungs apart. That is a question about the ladder's
spacing as much as about the estimator, and §8 records it as open.

### The levels are NOT proposed for registration here

`FALSE_SEPARATION_CEILING = 0.25` and `DETECTION_POWER_FLOOR = 0.70` are
**measurement-design levels**, not justified acceptance criteria, and this
draft does not ask for them. They are weak by the standards of a published
benchmark: a 25% false-separation ceiling admits a procedure that wrongly
separates one rung pair in four. Stricter levels and their costs are in §7;
the choice is a researcher decision, and the honest statement is that
**conventional levels are not affordable at this scale**, not that 0.25 is
defensible.

## 5. Acceptance and refusal conditions

**A during-segment length is validated for a runtime when,** on evidence
where the derivation and evaluation sets share no run:

1. every coverage cell at every magnitude in the grid contains 0.95; **and**
2. the false-separation upper bound is within the ceiling at every magnitude
   tested; **and**
3. the detection-power lower bound is at or above the floor at one rung gap;
   **and**
4. the median interval width is strictly below the rung gap.

**It is refused when** any of the four fails, and **UNDECIDABLE** — never
admitted — when any cannot be measured. Specifically:

- fewer than the declared floor of disjoint pairs or groups → the rate is an
  observation, not a rate, and the length is **not** validated;
- a block longer than the segment it resamples, or fewer than four blocks →
  refused at the estimator, before any criterion;
- an absent runtime argument → resolves to the **intersection** across
  runtimes, never to yes;
- a runtime that validates nothing → cannot inherit another's validation
  through a shared estimator name.

**`n_eff` is retained as a reported diagnostic.** It is published per runtime
with τ and with what the requirement would cost in samples. It no longer
gates. Removing it would discard the only summary of how much independent
information a segment carries, which is exactly the quantity a reader needs
to judge whether the four criteria were measured on enough data.

## 6. Post-observation design decisions, recorded

Honesty about which parts of this design did **not** predate the evidence.

| Decision | Predates the evidence? | Note |
|---|---|---|
| 4-minute protocol | yes | registered long before |
| Drift-aware variant | **no** | adopted after the plain bootstrap under-covered |
| Two cut guards on the magnitude grid | **no** | added after the first look |
| Corpus split thirds, not halves | **no** | changed after a half-split starved a fold that produced *no* figure at all — it cannot have selected among outcomes |
| Block-length base = `max(τ)` | yes | **kept unchanged**; `median` is reported as a non-adopted sensitivity probe, because changing it after seeing that `max` gave wide intervals would be post-observation tuning |
| 60-sample during segment | **no** | chosen as the shortest decidable length |
| The four criteria themselves | **no** | formulated after `n_eff` proved unreachable |

**Two results are withdrawn, not merely dated.**

- The claim that the estimator was *conservative* and validated at during
  60/100/140 for **both** runtimes rested on **pseudo-replication**: the
  campaign walked overlapping windows of two instability controls and called
  each window a trial, where a 240-sample run admits exactly one distinct
  placement at 140.
- The claim that `go` met all four criteria rested on a **derivation/
  evaluation leak**: the block length came from τ over all 29 runs, the drift
  sample from every run, and the pairs from those same runs. With the leak
  closed, 19 graded runs leave **9 disjoint pairs against a declared floor of
  10**, so no separation rate can be bounded and **no runtime validates**.

The second is the more important for this amendment: it means the four
criteria are currently **unmeasurable at this corpus size**, for either
runtime. That is a statement about the corpus, not about the estimator or the
runtimes, and §7 is what resolves it.

## 7. What confirmation costs

**Sizing must be against every criterion at once.** An earlier figure of 11
groups came from the power floor alone; at 11 groups the false-separation
upper bound is **0.2849**, above a 0.25 ceiling. The false-separation ceiling
**binds at every level pair considered** — the power floor never binds.

Groups required, by level and by how many adverse outcomes the campaign
absorbs:

| Levels | tolerate 0 | tolerate 1 | tolerate 2 |
|---|---|---|---|
| ceiling 0.25 / floor 0.70 (as proposed) | 13 | 20 | 27 |
| ceiling 0.20 / floor 0.80 | 17 | 26 | 34 |
| ceiling 0.10 / floor 0.80 | 36 | 54 | 70 |
| **ceiling 0.05 / floor 0.80 (conventional α)** | **72** | **110** | **142** |

Sizing for a perfect result is sizing for the best case: at 13 groups a
single power miss gives a lower bound of 0.6397, under the floor. **The
recommended sizing absorbs one adverse outcome.**

Run cost per runtime, at 5 minutes per run (4-minute run plus teardown), with
a fixed 10-run derivation set:

| | k = 1 (a group is 2 runs) | k = 2 (4 runs) |
|---|---|---|
| Minimum (tolerate 0, 13 groups) | 36 runs ≈ 3.0 h | 62 runs ≈ 5.2 h |
| **Recommended (tolerate 1, 20 groups)** | **50 runs ≈ 4.2 h** | **90 runs ≈ 7.5 h** |
| Contingency (tolerate 2, 27 groups) | 64 runs ≈ 5.3 h | 118 runs ≈ 9.8 h |

**Escalation reuses runs.** `k = 1` evaluation runs regroup as `k = 2` groups,
so a runtime that fails at `k = 1` costs the *difference*, not a fresh
campaign. Run `k = 1` first for every runtime and escalate only where the
rule demands it.

**Yield.** 58 of 88 validation-class runs on disk are admissible — a **66%
yield**, so multiply attempted runs by **1.52**.

**Exploratory versus confirmatory.** The 29 existing clean runs per runtime
**cannot count as confirmation** of a design selected using them. They chose
the drift-aware variant, the thirds split, the 60-sample segment and the four
criteria. They are exploratory, and the confirmation campaign is new runs.

### Budget

Assuming the recommended sizing, `k = 1` first, 66% yield, plus 15 minutes of
cluster setup per session and the two instability controls per runtime:

| Scope | Attempted runs | Cluster hours |
|---|---|---|
| **Minimum** — `go` + `python` confirmation at `k = 1` | 2 × 50 × 1.52 ≈ 152 | **≈ 13 h** |
| **Recommended** — the above, plus escalation to `k = 2` where the rule demands it | ≈ 152 + 122 ≈ 274 | **≈ 23 h** |
| **Contingency** — recommended, plus `java` and `node` brought to parity | ≈ 274 + 152 ≈ 426 | **≈ 36 h** |

`java` and `node` have **no magnitude axis at all** — `S(R)` needs two
admissible clean runs in one regime and they have none — so they need their
own clean-run corpus before any of this applies to them. They are in the
contingency line, not the minimum.

At conventional α = 0.05 the recommended line becomes roughly **110 groups**
per runtime, about 670 attempted runs and **≈ 56 h** for two runtimes alone.
That is the real price of a publishable false-positive rate at this effect
size, and it is the number the level decision should be taken against.

## 8. Impact on existing records, hashes and stories

**Nothing is re-stamped by this draft.** If the amendment is adopted:

- `validation-plan.json` — A13's text changes and its **hash moves** a third
  time. The two superseded hashes and what each applied to are already
  preserved in `superseded_registrations`; a third entry joins them.
- `records.json` — gains the four criteria and the repeat-selection rule
  **only if** levels are chosen. Its hash moves. **No threshold in it changes
  today**, and the steadiness band stays provisional, so
  `p95LatencyMsValid: true` remains unreachable and **CAP-4's episode reset
  stays refused for every runtime** regardless of this amendment.
- `estimator.json` / `ESTIMATOR.md` — regenerated; already carry the
  withdrawn campaigns and the current `O1.1 NOT RESOLVED`.
- `rungs.json` / `RUNGS.md` — the registry is derived from `estimator.json`
  and is **empty again**; `AC-4` stays UNMET and acceptance stays BLOCKED.
- `thresholds/*.yaml` — **untouched.** Every `p95LatencyMsValid` stays
  `false`.
- **Story 10.4e** inherits the open question the width criterion exposed:
  whether the ladder's 2 MME rung spacing is wide enough for `python`, or
  whether the ladder should be respaced. That is a ladder-design decision and
  is **not** closed here.
- **Stories 10.7 and 10.8** are unaffected: the replica ceiling and the
  capacity ladder depend on the load path, not on this requirement.
- **Epic 9's Story 9.14** remains blocked on the capacity ladder (10.8) and
  is unaffected either way.

## 9. Independent confirmation plan

1. **Freeze this design before any confirmation run.** The criteria, the
   levels, the segment length and the repeat rule are fixed in
   `records.json` with `fixed_before` evidence, as the steady-state selection
   rule was.
2. **Reserve a derivation set of 10 runs per runtime**, declared and barred
   from every evaluation group — the bar enforced in code, as the tuning-run
   bar already is.
3. **Run the confirmation campaign on new runs**, `k = 1` first, escalating
   per the rule. The existing 29 runs per runtime are exploratory and are
   **excluded from the confirmation set**.
4. **Pre-declare the stopping rule.** The campaign runs to its sized group
   count; it does not stop early on a good interim result, which would
   reintroduce selection on outcome.
5. **Report the outcome whichever way it falls**, including a runtime that
   fails, and publish the exact bounds rather than the point estimates.
6. **Re-run `--strengthen` and regenerate** so every figure in `ESTIMATOR.md`
   is derived from the committed records, as it now is.

## 10. Remaining limitations

- **Coverage can be contained but never confirmed at this scale.** With 19
  graded runs the exact lower bound on a perfect 1.0 is 0.824. "Calibrated"
  means the interval *contains* 0.95, never that it exceeds it; about 72
  perfect trials would be needed. This is a limit of the corpus, not of the
  procedure, and it does not go away under any option.
- **The four criteria are currently unmeasurable** on independent evidence at
  this corpus size, for both runtimes. §7 is the only route out.
- **MME remains PROVISIONAL** for every runtime (Story 10.4b NOT
  ESTABLISHED), so every figure in MME units inherits that provisionality.
  Validating the estimator does not resolve it.
- **The levels are unjustified.** §4 says so plainly rather than defending
  them.
- **`java` and `node` have no axis**, so none of this has been evaluated for
  them at all.
