---
title: 'Window admission criteria and the diversity score'
type: 'feature'
created: '2026-12-20'
status: 'done' # draft | ready-for-dev | in-progress | in-review | done
route: 'dispatch'
review_loop_iteration: 0
baseline_commit: '22380b7'
context: ['_bmad-output/implementation-artifacts/epic-9-context.md']
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** Story 9.6 cuts windows and Story 9.8 freezes sets, and neither has anything to decide *which* windows may be offered. CAP-2 requires one registered artifact carrying AD-27's four window criteria with numeric thresholds, the minimum-traffic floor, the trackability floor, and the diversity score's terms and weights — each threshold naming the measurement it came from, with a sourceless threshold **rejected by the reading tool rather than flagged**. Story 9.3 declared which record field each family's behaviour is read from; this story attaches the threshold to that field, and does not get to choose both.

The hard part is not writing thresholds down. It is that **most of the thresholds CAP-2 names have no measurement to come from yet.** The capacity ladder, the SLO threshold and the timebase are another effort's work and do not exist; G3 exists as two point gaps under two warm-up presets, not as a per-condition distribution with percentiles. A criterion like "the excursion lasts at least the delay" cannot be given a number today without inventing one, and inventing one is the failure this whole spec is built to avoid.

**Approach:** Three separated layers, and a threshold that may be **provisional without being absent**.

A threshold is either **resolved** — its value is read from a named field of a committed record that exists — or **provisional** — it names the record, the field and the statistic it *will* be read from, and carries no value at all. A provisional threshold is a complete, checkable declaration of where a number comes from, minus the number. Any criterion resting on one yields `UNDECIDABLE`: not a pass, not a failure, and never a default. A window whose family has any undecidable criterion is **not admitted**; it is *provisionally* admitted, which Story 9.6 marks `provisional: true` and Story 9.8's freeze refuses. Final admission is therefore impossible until the prerequisite records land, by construction rather than by discipline.

The three layers are separate because they answer different questions, fail for different reasons, and have different dependencies:

1. **Validity** — is this window a well-formed measurement at all? Family-independent and calibration-independent, so it is never provisional.
2. **Admission** — does it satisfy the criteria of the family its measured content puts it in? Per-family, two-sided, and the layer where provisionality lives.
3. **Diversity ranking** — among windows that are *finally* admitted, which to prefer? A score, never a gate.

</frozen-after-approval>

## Boundaries & Constraints

**Must hold (carried forward, not re-decided):**

- **Family-specific admission criteria.** No criterion is corpus-wide. A window is classified first, then tested only against its family's criteria. A window refused by one family is **re-offered to the others**; one refused by all is counted and reported, never silently dropped. The trackability floor is a gate applied **before** ranking, not a term inside the score.
- **Algorithm independence.** No threshold, floor or score term exists because a class of consumer performs badly. Every avoided regime states a reason holding for *any* consumer — "a window that cannot saturate the replica ceiling fails an AD-27 criterion", "a window 99% quiet spends scarce wall-clock measuring nothing" — and never "learning is unstable there". This artifact is graded against that: a justification naming a consumer class is a rejected justification.
- **A missing observation is never an observed zero.** Validity refuses a window spanning a coverage gap rather than reading the gap as zero demand. This bites hardest on the minimum-traffic floor and on `idle-to-active`, where a filled gap is indistinguishable from the family's own subject.
- **Story 9.3's split guarantees.** Thresholds derive from calibration records or the tuning set alone, **never from a held-out window's own statistics** — statistic disjointness is a property this artifact can break and no later tool can repair. Validity requires a window to lie inside one unit of its source's declared axis, so an admitted window is always cuttable without crossing the axis. Alibaba's non-claim of temporal disjointness is carried, not re-litigated.
- **The provisioning delay is a distribution, not a constant**, read by a named percentile from one calibration record, with scale-up and scale-down separate. Never restated as a literal. Demand predictability is recorded as a characteristic and deliberately **not** folded into trackability.
- **Every rule is two-sided.** Flat-and-idle and faster-than-provisionable are both degenerate. Each criterion declares the behaviour at *both* ends that it refuses, and the suite requires it.
- Benchmark-facing surfaces never name an autoscaler; the score reads no autoscaler output of any kind. Python stdlib only, `check-profiles`, `; \` guard.

**Never (this story):**

- Cut a window, classify a real window, emit a scenario, assign a split, contact a cluster, or judge anything about any consumer.
- Measure the capacity ladder, a delay percentile, the SLO threshold or the timebase. This epic *consumes* those records.
- Invent, estimate, interpolate or default any value a missing record would supply — including "a conservative placeholder".
- Re-derive the family vocabulary or the split axis. Read `vocabulary.json`.

## I/O & Edge-Case Matrix

| Input | Expected |
|---|---|
| A threshold naming a record field that resolves | `resolved`, carrying the value and its provenance |
| A threshold naming a record, field and statistic that do not exist yet | `provisional`, carrying no value — a complete declaration minus the number |
| A threshold carrying a bare value and **no** source | **Refused at load.** CAP-2: rejected by the reading tool, not flagged |
| A threshold naming a field that resolves to an empty list or an all-`tested: false` row set | Refused — Story 9.3's `usable()` rule, not merely "key present" |
| A criterion whose threshold is provisional | `UNDECIDABLE` — never pass, never fail, never defaulted |
| A family with any undecidable criterion | Provisional admission only; final admission refused with the missing record named |
| A family whose criteria are all resolved and satisfied | `ADMITTED` — eligible for ranking |
| A window spanning a coverage gap | `INVALID` at the validity layer, before any family is considered |
| A window straddling two units of its source's declared axis | `INVALID` — it could not be cut without breaking 9.3's guarantee |
| A window whose peak is below the generator's **proven lower bound** | Criterion 3 `resolved` in the satisfiable direction only |
| A window whose peak is above that lower bound | `UNDECIDABLE` — a lower bound cannot refuse, only admit |
| A criterion declaring only one degenerate end | **Refused at load** — two-sidedness is structural |
| A justification naming a consumer class | Refused — algorithm independence is graded, not trusted |
| Ranking attempted over a provisionally admitted window | **Declared, not refused here** — this tool ranks coordinates and never sees an admission state. Listed in the artifact's `obligations_on_the_consumer` for Story 9.6 |
| A score term that is itself a gate (can refuse a window) | Refused at load — a term must draw on `measurement` evidence, declare bounds and declare its reduction; a term needing capacity or delay is a gate in disguise |
| A threshold derived from a held-out window's statistics | **Declared, not refused here** — the one resolved threshold *is* drawn trace-wide, which `statistic_disjointness_limitation` states, with the re-resolution obligation placed on 9.6 and 9.8 |
| The artifact edited by hand after registration | Both hashes reported, as Story 9.3 |

## Decisions

Settled before drafting, with the reasoning that settled them:

1. **Provisional is a first-class state, not a TODO.** The alternative — omit calibration-dependent criteria until the records exist — would ship an artifact that *looks* complete and silently admits windows on a subset of AD-27's criteria. Declaring the criterion with its source and withholding only the number makes the incompleteness machine-readable and makes final admission structurally impossible rather than merely discouraged.
2. **Three-valued admission, not two.** `UNDECIDABLE` is distinct from `REFUSED`. Collapsing them would discard windows that may well qualify once the records land, and would make the eventual freeze pass look like a re-run rather than the reclassification SPEC.md says it is.
3. **A lower-bound source resolves in one direction only.** The generator's capacity exists as CAP-7/CAP-8 *lower-bound* throughput assertions, not as a measured ceiling. A window peaking below the proven floor satisfies criterion 3 on evidence; one peaking above it is undecidable. Asymmetric resolution is more honest than treating the floor as a ceiling, and it lets a useful share of windows clear criterion 3 today.
4. **Classification can itself be undecidable, and then admission is not attempted.** `fluctuation` and `idle-to-active` are defined relative to the delay distribution. Where classification depends on a provisional threshold the window carries `family: undecidable` and is counted in that bucket — it is not defaulted into `mixed-real`, which would quietly reshape the corpus.
5. **Thresholds attach to the field Story 9.3 already named.** Per the epic's cross-story binding, this story does not get to choose both the field and the threshold.

## Resolved Design Decisions

Decided by the human on 2026-12-20 and frozen. Each carries the constraint it came with.

**A. Diversity weights — equal by default, and diversity is a property of the selected *set*.**
Weights are judgment-set, so the no-source rule is narrowed in the artifact to apply to **thresholds** and not to weights, with that narrowing stated rather than implied. Weights **start equal** and a non-equal configuration requires a documented design justification recorded beside it. Three further requirements, all structural:
- **Normalisation.** Every score term is normalised before combination, against **declared per-term bounds sourced from the characterization records** — never against the candidate pool. A pool-relative normalisation would make one window's coordinates depend on which other windows were offered, which is both non-deterministic across runs and a statistic-disjointness breach the moment a held-out window joins the pool.
- **Deterministic tie-breaking.** Equal scores resolve lexicographically by `(trace_key, first_bucket)`. No randomness, no insertion-order dependence.
- **Weight sensitivity analysis.** The artifact reports whether the selected set changes under perturbed weights, so a selection that is an artifact of the weighting is visible rather than asserted stable.

And the correction that reshapes the design: **diversity measures differences between selected scenarios, not individual interestingness.** A per-window scalar ranked descending maximises interestingness and will happily select five near-identical windows. Selection is therefore **set-level**: a window's value is its *marginal contribution* to the behaviour space already covered, chosen greedily over normalised coordinates with the deterministic tie-break. "Diversity score" names a property of a set, and the artifact says so.

**B. Both floors, with family-specific applicability and no substitution.**
The **source-relative** floor (demand against the window's own source distribution) and the **capacity-relative** floor (demand as a fraction of what one pod serves) are declared as two separate criteria. Which applies is **per family**, and **neither may substitute for the other**: where a family declares both, a resolved source-relative result does not satisfy the capacity-relative criterion, which stays `UNDECIDABLE` until the ladder lands. The suite grades the non-substitution directly — it is the exact shape of error that would let a self-referential floor pass as a physical one.

**C. The two G3 gaps are a diagnostic and nothing more.**
Sensitivity analysis over 6.30 s and 384.36 s is permitted and is labelled a **diagnostic**: it shows how trackability *would* move across a plausible span. The two figures **do not establish an actuation-delay distribution and do not establish calibrated bounds**. Final trackability admission stays `UNDECIDABLE` regardless of what the diagnostic shows, and the artifact states that a diagnostic is not a measurement in the field a reader meets it in, not only in prose elsewhere.

**D. The saturation gap persists, and criterion 4's applicability is narrowed.**
AD-27's fourth criterion — at least one bucket saturates the maximum replicas — is definable only against the capacity ladder. It is declared `provisional` and **scoped to the families for which saturation is the declared question**; it is explicitly *not* applied to families whose behaviour does not involve the replica ceiling, so it does not make every family undecidable by proxy. `saturation` remains a declared gap, carried forward from Story 9.3 and not narrowed by this story.

**E. Admission-state precedence is explicit, and a refusal outranks an undecidable.**
States are ordered `INVALID > REFUSED > UNDECIDABLE > ADMITTED`. A window that definitively fails any resolved criterion is `REFUSED`, and an undecidable criterion **cannot** lift it back to provisional admission — otherwise a window that genuinely fails on measured evidence would be held open pending a record that cannot change the failure. Evaluation does not short-circuit: every criterion is evaluated and reported, so the record shows both the refusal and what remains undecided, while the *verdict* takes the precedence order.

**F. Generator throughput evidence and application capacity evidence are separate records.**
CAP-7/CAP-8's lower-bound throughput assertions are evidence about **the load generator** — whether the harness can emit a rate. The per-pod capacity ladder is evidence about **the application under test** — what one pod serves. They are not interchangeable and the artifact keeps them in separate evidence classes, each criterion naming which class it draws on. Criterion 3 draws on generator evidence only; the capacity-relative floor and criterion 4 draw on application evidence only, which does not exist yet. Conflating them is how a harness limit would silently become a claim about the application.

## Code Map

| Path | Change |
|---|---|
| `Benchmark/profiles/criteria.py` | **New.** Declares the criteria, floors and score; resolves each threshold against the committed records; registers `criteria.json` + generated `CRITERIA.md` under one content hash |
| `Benchmark/profiles/criteria.json` | **New.** The registered artifact |
| `Benchmark/profiles/CRITERIA.md` | **New.** Generated — never edited |
| `Benchmark/profiles/test_criteria.py` | **New.** stdlib `unittest`: every refusal, the three-valued logic, two-sidedness, the no-consumer-justification check, hash recomputation |
| `Benchmark/Makefile` | `check-profiles` runs a fourth suite; `; \` guard intact |
| `Benchmark/profiles/README.md` | New section; Files table row |
| `AGENTS.md` | `check-profiles` description to four suites, and the `Benchmark/profiles/` entry to name the third declaration |
| `_bmad-output/.../sprint-status.yaml` | 9-4 to `review` |
| `_bmad-output/.../epic-9-context.md` | the four consequences 9.4 binds on the stories it blocks |
| `_bmad-output/.../deferred-work.md` | correct the ClarkNet entry, which told this story to settle a role it cannot |
| `.gitignore` | a `.~lock.*#` rule |

## Tasks & Acceptance

- [x] Declare the four AD-27 criteria, each scoped to the families it governs, each naming its source record field and each stating the behaviour it refuses at **both** ends.
- [x] Implement the resolved/provisional threshold model with no defaulting path, and the three-valued criterion result.
- [x] Implement the validity layer: coverage-gap refusal, axis-unit containment, resolution alignment — family- and calibration-independent.
- [x] Implement per-family admission with re-offering, and the discarded-by-every-family count.
- [x] Declare the diversity score's terms with equal starting weights, record-sourced normalisation bounds, deterministic tie-breaking and the weight sensitivity report; refuse any term that can refuse a window.
- [x] Implement set-level selection: marginal contribution over normalised coordinates, not a descending per-window ranking.
- [x] Declare both minimum-traffic floors with per-family applicability, and grade that neither substitutes for the other.
- [x] Declare the trackability floor provisional, with the two-gap sensitivity run labelled a diagnostic in the field itself.
- [x] Implement the admission-state precedence, with a resolved refusal outranking an undecidable and no short-circuit evaluation.
- [x] Keep generator and application evidence in separate classes; grade that no criterion draws on the wrong one.
- [x] Register both halves under one content hash; generate `CRITERIA.md`.
- [x] Grade algorithm independence: a justification naming a consumer class fails the suite.
- [x] Wire the fourth suite into `check-profiles`; update README and AGENTS.md.

**Acceptance Criteria:**

- Given a checkout with no archive and no derived series, when `make verify` runs, then it passes — this tool's input is the committed records, as Story 9.3's is.
- Given the artifact, when a reader picks any threshold, then it is either resolved with a record field that exists, or provisional with the record, field and statistic it awaits — and no threshold carries a value without a source.
- Given a family with any provisional criterion, when admission is evaluated, then the result is provisional admission naming the missing record, and **no path produces final admission**.
- Given the score, when ranking is attempted over a provisionally admitted window, then it is refused.
- Given any criterion, when its declaration is read, then it names a degenerate behaviour at both ends, and the suite fails if one is missing.
- Given any justification in the artifact, when it is searched for a consumer class, then there are no hits.
- Given a window failing a resolved criterion and also carrying an undecidable one, when its verdict is taken, then it is `REFUSED` — the undecidable never lifts it to provisional admission.
- Given a family declaring both minimum-traffic floors, when the source-relative one resolves and passes, then the capacity-relative one is still `UNDECIDABLE` and the family is not finally admitted.
- Given the selected set, when any two members are compared, then selection maximised their difference rather than their individual scores, and the weight sensitivity report states whether the set survives perturbation.
- Given each criterion, when its evidence class is read, then generator evidence and application evidence are never interchanged.

## Implementation Notes

Implemented 2026-12-20 on `feature/window-admission-criteria` off `22380b7`.
`make verify` green, now **nine** suites; `check-profiles` runs four
(37 + 84 + 54 + 73).

**The headline is what the artifact cannot yet decide.** Of the seven
criteria declared, exactly **one** resolves — the source-relative traffic
floor. Three of AD-27's four, the capacity-relative floor and the whole
trackability gate are provisional, and the generator-capacity criterion
resolves in one direction only. So the artifact is complete and the corpus it
governs cannot be finally admitted today by any path. That is the design
working, not a shortfall: the alternative was a number nobody measured.

**And the one criterion that resolves gates nothing on one trace.**
`clarknet-http`'s p05 at 1 s is **0**, so a source-relative floor drawn from
its own distribution admits every window of it. This was not anticipated when
Decision B was taken; it emerged from resolving the threshold against real
records. It is reported in the artifact as `non_binding_for` with the reason,
rather than left for a reader to notice that a floor of zero is not a floor.
It is also the sharpest possible argument for Decision B's non-substitution
rule: the floor that resolves is self-referential, and the one that would
actually bound amplitude is the one that does not exist.

**Three refusals did real work.**

1. *A provisional threshold carrying a value.* The check walks the built
   artifact rather than the source, so it would catch a value arriving by any
   route — including one rendered in from a record. Nothing in this story's
   own code tripped it, which is why the suite asserts it fires on a
   constructed case rather than trusting the clean run.
2. *A criterion declaring one degenerate end.* This is structural, not
   editorial: the high end of `minimum_traffic_source_relative` is genuinely
   "nothing at this end", and writing that out forced the admission that its
   high end is bounded by *other* criteria — which is itself the reason it may
   not substitute for them. A one-sided rule would have hidden that.
3. *An application criterion drawing on generator evidence.* Decision F's
   check. The temptation it guards against is concrete: CAP-7/CAP-8's
   throughput floors are the only capacity-shaped numbers that exist, and
   using them for the capacity-relative floor would have resolved it today at
   the cost of claiming a harness limit was an application property.

**The G3 diagnostic disclaims itself in its own field.** Putting
"a diagnostic, not a measurement" in prose elsewhere in the document would
leave the two figures quotable without it. The disclaimer is a sibling of the
figures inside the threshold block, so anything reading the artifact reaches
it with them, and `test_the_diagnostic_disclaims_itself_in_its_own_field`
holds it there.

**Set-level selection needed a discriminating test, not a plausible one.**
The suite constructs three near-identical high-scoring windows and one distant
outlier, asserts the outlier is selected, **and separately asserts that a
descending per-window ranking would not have selected it**. Without the second
case the first could pass under an implementation that happened to order
things favourably, and the property under test — that the objective is over
pairs rather than windows — would be unverified.

**Criterion 4 is scoped to `saturation` alone,** so a ladder nobody has built
does not make every family undecidable through a criterion most families'
behaviour never involves. `saturation` stays the declared gap 9.3 recorded;
this story does not narrow it, and the suite asserts the gap is still carried.

**One directing artifact corrected.** `deferred-work.md` told this story to
settle ClarkNet's role. It cannot: 9.4 declares criteria and 9.6 applies them.
The entry now says so, and carries the two findings that move the question to
9.6-after-the-ladder rather than leaving it pointed here.

## Spec Change Log

| Change | Why |
|---|---|
| Initial draft, 2026-12-20 | Drafted after Stories 9.2 and 9.3 merged to `development` (`22380b7`). Four design decisions left open for the human rather than settled by me. |
| Review pass, 2026-12-20 | Eighteen findings, all eighteen real. Four changed the artifact's substance: a score term read a path resolving in **zero** records, the ranking layer scored a missing term as zero, tie-breaking ran in two opposite directions, and the "non-binding floor" finding was substantially a bucket-width artifact rather than the self-referential weakness it was reported as. Three things the frozen decisions required were written but never published (the sensitivity report, the per-term bounds, the delay record's reason). |
| Open decisions resolved and frozen, 2026-12-20 | A(i), B(iii) and D approved with added constraints; C permitted strictly as a diagnostic. Two further requirements arrived with them and reshaped the design: diversity is a property of the selected **set**, not a per-window ranking (A), and generator throughput evidence is kept separate from application capacity evidence (F). Admission-state precedence added explicitly (E). |

## Review Triage Log

Blind-hunter pass, 2026-12-20. **Eighteen findings, all eighteen verified
real**, all patched. No loopback; `review_loop_iteration` stays 0. The suite
went 73 to 94 — most findings were things the suite could not reach, which is
the more useful half of this review.

| # | Finding | Verdict | Evidence | Route |
|---|---|---|---|---|
| C1 | `git add -A` committed a live LibreOffice lock file and two of the user's `.docx` documents | high | `git log --diff-filter=A` attributes all three to `8d7263c`, this story's own commit. The lock file names the user and host and exists only while a document is open. None appear in the Code Map | patch: all three `git rm --cached` (kept on disk, untouched), a `.~lock.*#` rule added to `.gitignore`. Whether the two `.docx` belong in the repo is the user's call and is surfaced, not decided |
| C2 | A score term read a field path resolving in **zero** records | high | `relative_change_spread` read `relative_change.p90`; the field is `series.{width}.relative_change.p90`. The other four carried the prefix. `test_vocabulary.py` has a field-resolution check and this suite had none, so nothing looked | patch: path corrected, and `ScoreTermsResolve` added — every term's field must resolve in a committed record, plus cases for bounds, reduction and evidence class. A second term (`demand_band_occupancy`) was then caught by the new test reading `runs_above.above_p90.buckets`, which is `buckets_inside_runs_fraction` |
| C3 | Two terms named non-scalar subtrees with no reduction declared | medium | `runs_above` is a dict of three bands; `periodicity.lags` is a list whose rows may say `tested: false`. Neither is normalisable, so Story 9.6 could not implement them | patch: `reduces_to` declared per term and required by the checker. `periodicity_strength` reduces to the highest autocorrelation among **tested** rows, so it cannot read a recorded refusal as a value |
| C4 | Story 9.3's `usable()` rule was in this story's own matrix and unimplemented | medium | `dig()` checked `is not None` only, so an empty list or an all-untested row set resolved | patch: `usable()` and `widths()` restated here (deliberately not imported — the two tools stay independently runnable) and applied at every resolution point |
| C5 | `NORMALISATION_RULE` asserted per-term bounds the artifact did not carry | medium | No term had a bounds field and `normalise()` was called only by the suite, so the published rule was inapplicable by any reader | patch: `bounds` declared per term with its source, and a term without them now fails the gate |
| C6 | The weight sensitivity analysis frozen Decision A requires was written and never published | high | `weight_sensitivity()` existed; `build()` never called it, so neither artifact nor document carried a sensitivity statement. A function only the suite calls does not satisfy "the artifact reports" | patch: `sensitivity_report()` computes it over a declared probe lattice and publishes it, labelled as not being about real windows. **It reports `selected_set_is_stable: false`** — the rule is weight-sensitive, which is the finding the requirement existed to surface. The hardcoded "25%" in a parameterised function was fixed too |
| C7 | `lower_bound_only` was an undeclared third state carrying a stale refusal string | medium | The threshold was built through `threshold()` and mutated, keeping `no_value_because: "…read from CAP-7 and CAP-8…, which does not exist"` two fields from `holds_today` saying they do exist | patch: `THRESHOLD_STATES` declared, the stale key dropped, replaced by `why_no_single_value` ("the evidence is a bound rather than a measurement") |
| C8 | The document dropped the five most consequential fields | high | `resolves_how`, `must_not_be_read_as`, `not_resolved_for`, `non_binding_*` and `width_rule` existed only in JSON — so the Decision F warning and the two traces the floor cannot resolve for were invisible to a human reader | patch: all five rendered, with a case naming each and what its absence hid |
| C9 | Tie-breaking ran in two opposite directions | medium | The seed's `max(..., key=(distance, k))` breaks toward the **last** key; the loop toward the **first**. Probed: `[('z',1), ('a',1)]`. `test_ties_break_lexicographically` asserted only that two calls agree, so it passed on the disagreement | patch: one helper for both, first-key-wins, and the test now asserts **which** key wins |
| C10 | The ranking layer scored a missing term as zero | high | `distance()` intersected the key sets, so `distance({x:.9,y:.9},{x:.9})` returned **0.0** — two windows differing on `y` judged identical. A missing observation read as an observed zero, in the one artifact that declares that rule, three layers from where it declares it | patch: differing term sets are refused, with the message naming why zero would be wrong |
| C11 | The one resolved threshold is drawn over the whole trace, held-out half included | medium | A trace-wide p05 encodes values from windows that may later be held out — the breach this artifact can commit and no later tool can repair. The artifact said nothing | patch: `statistic_disjointness_limitation` states it, notes it is not yet *committed* (no window cut, no set assigned), and places the re-resolution obligation on 9.6 and 9.8 |
| C12 | The "non-binding floor" finding was substantially a width artifact | high | ClarkNet's p05 is `0` at 1 s and **`54` at 60 s**. I reported it as the self-referential weakness of a source-relative floor, and `deferred-work.md` was rewritten to rest on that reading | patch: the floor resolves at **every** width, applying one across widths is forbidden by `width_rule`, `non_binding_at` is keyed by (trace, width), and the prose separates the two causes. The claim was corrected in `deferred-work.md`, `epic-9-context.md` and `README.md`, and a case asserts no source is zero at every width |
| C13 | `--records` was accepted and ignored | low | `main()` parsed it; `load_records()` took no argument | patch: wired through; verified refusing a bad path |
| C14 | Three matrix rows and two ticked tasks had no implementation | medium | "Ranking over a provisional window → Refused" and "a held-out-derived threshold → Refused" were prose; re-offering and the discard count are declarations | patch: `obligations_on_the_consumer` lists the four rules this tool **cannot** enforce and names 9.6/9.8 as enforcers; the matrix rows now say "declared, not refused here"; one row became a genuine load-time refusal via the term checker |
| C15 | Score terms' evidence classes were ungraded, and one overstated its field | medium | `check_evidence_classes` walked criteria only. `band_occupancy` claimed "required-replica band structure" while reading demand-percentile bands — replica bands need the ladder | patch: terms graded too; term renamed `demand_band_occupancy` with a `measures_note` saying which bands, and a case asserting no term claims replica bands |
| C16 | An undefined published field, and a self-contradicting refusal message | low | `families_with_no_criterion_of_their_own` was `[]` on an undefined meaning; `criterion()` refused an empty scope with "No criterion in this artifact is corpus-wide" while three criteria scope to all ten families, and a test asserted that wording | patch: split into two defined fields, message reworded, test asserts the new wording **and** that the old one is gone |
| C17 | The diagnostic's provenance and the delay record's reason never reached the artifact | medium | `DELAY_RECORD["why_not"]` — the clearest statement of why nothing resolves — was set in code and never emitted; the two gaps were unciteable from the artifact alone, and rendered `6.3` rather than `6.30` | patch: `DELAY_RECORD` published, `measured_in` names `probe/` and its README, and the figures render at two decimals |
| C18 | Stale counts, inverted section order, and style drift in the docs | low | README said "three suites" under a four-row table; the **third** declaration was documented before the second; the four new Files rows split the vocabulary group and used capitals where every other row is lowercase; AGENTS.md's "Where things are" entry still stopped at Story 9.3; `CRITERIA.md` never stated the vocabulary hash its own Design Notes argue matters | patch: all six corrected, including moving the section and regrouping the rows |

**Smaller items, all patched:** the `record` parameter shadowed inside its own
loop (renamed), `int(n[:-1])` raising `ValueError` instead of `Refusal` on a
malformed width, nothing recomputing the **committed** artifact's own hash
(added — every other hash case ran on a freshly built object), and
`sprint-status.yaml` left at `in-progress` while the story read `in-review`.
The Code Map omitted three files the diff edits; now listed.

**Net effect.** Four findings changed what the artifact means rather than how
it reads: a term that measured nothing (C2), a layer that read absence as zero
(C10), a selection rule that broke ties two ways (C9), and a headline finding
I had attributed to the wrong cause (C12). Three more were requirements of the
frozen decisions that were implemented and never published (C5, C6, C17) —
the gap between writing a function and the artifact carrying its result. One
was mine and nothing to do with this story's logic (C1).


## Design Notes

**Why provisionality lives only in layer 2.** Validity asks whether a window is
a well-formed measurement, which is true or false whatever records exist; a
coverage gap is a gap before anyone has measured a pod. Putting a
calibration-dependent rule in layer 1 would make the cheapest, most frequently
applied gate wait on the most expensive missing record, and `check_validity_is_
never_provisional` refuses one structurally rather than relying on whoever adds
the next rule to notice.

**Why precedence is declared worst-first and evaluation is not
short-circuited.** These pull in opposite directions and both matter. The
verdict must take the worst state, so a resolved refusal is never softened by
an undecidable alongside it — otherwise a window that failed on measured
evidence would be held open pending a record that cannot change the failure.
But the *record* must show everything, so a reader sees both the refusal and
what remains undecided; short-circuiting would make a refused window look
fully decided when half its criteria were never evaluated. Taking the worst
verdict over a complete evaluation gets both.

**Why normalisation bounds are declared rather than pool-relative.** The
obvious implementation normalises each term against the candidate pool's own
min and max. That makes a window's coordinates depend on which other windows
were offered — non-deterministic across runs, and the moment a held-out window
joins the pool it is a statistic-disjointness breach, because every other
window's position now encodes something about it. Declared bounds mean adding
or removing a candidate cannot move another candidate's position, which is the
property the split guarantees need.

**Why the exemptions are by exact phrase.** `forecast` had to be a graded term
— a corpus shaped around what forecasters do well is exactly the dependence
algorithm independence forbids — but "no forecast makes a pod boot faster" is a
*physical* claim and the stated reason predictability is excluded from
trackability. Exempting the phrase keeps the word graded everywhere else, and
the suite asserts both halves: the phrase passes, the bare word still fails.
`predictability` is spared by the pattern itself rather than by exemption,
since it names a measured property the artifact is required to report.

**Why `criteria.json` records the vocabulary's hash.** The criteria are read
against a specific vocabulary. Without the hash a consumer could pair these
criteria with a later vocabulary whose families had moved, and nothing would
object. With it, that pairing is detectable by anyone holding both files.

**What this artifact deliberately does not do.** It applies no criterion to any
real window, classifies nothing, and ranks nothing real — `select_diverse` is
exercised only against synthetic coordinates. Story 9.6 owns application, as
`enforcement` says in the artifact rather than only here, so a later reader
learns the boundary from the file they are holding.

## Verification

**Commands, as run on 2026-12-20:**
- `cd Benchmark && make verify` — green, **nine** suites. Under
  `check-profiles`: `Ran 37`, `Ran 84`, `Ran 54`, `Ran 73`.
- `python3 -I profiles/criteria.py` — writes both files and prints the hash;
  a second run diffs **byte-identical** against the first.
- `python3 -I profiles/criteria.py --check` — exits 0 against the committed
  pair; exits 1 with `MISSING` on an absent artifact. The suite calls both.
- `env -i PATH=<make,sh,sed,grep only> make check-profiles` — prints the skip
  notice naming all four suites, exits 0. The first attempt at this probe
  removed `make` from `PATH` as well and proved nothing; redone with a
  directory of symlinks.
- Makefile teeth: deleting `python3 test_criteria.py || rc=1; \` fails
  `test_profiles.py` with two cases naming the suite. **The first attempt
  passed**, because the edit adding `test_criteria.py` to `PROFILES_SUITES`
  had aborted on an unrelated assertion earlier in the same script and never
  written. Caught, fixed, re-verified failing then passing.
- `grep -rniE '<forbidden terms>' profiles/criteria.{py,json} CRITERIA.md` —
  no hits. `test_profiles.py`'s wording check now covers eight surfaces, the
  two new artifacts included.
- `git check-ignore -v` on all four new paths — exit 1, none ignored.
- `git grep -niE 'whoever implements|story 9\.4'` — one live marker found and
  corrected in `deferred-work.md` (it told this story to settle ClarkNet's
  role, which belongs to 9.6).

**Checks against the matrix, each by a case that ran:**
- Resolved, provisional, sourceless, unresolvable-field, wrong-evidence-class
  and non-trace-scoped thresholds — six refusals, each its own case.
- A provisional threshold carrying a value, and one naming no record.
- All four precedence orderings, an undeclared state, and an empty verdict.
- Both floors declared separately, drawing on different evidence classes;
  collapsing them to one class is refused; dropping one is refused.
- Generator evidence confined to the generator criterion; bending trackability
  onto it is refused; the lower bound admits but never refuses.
- Set-level selection reaches the outlier **and** a per-window ranking is shown
  not to; determinism under reordering; lexicographic ties; refusing to top a
  set up to a target count.
- Normalisation: zero-width band, inverted bounds, clamping at both ends.
- The canonical rejected justification is caught; a physical one passes; the
  exempt phrase passes while the bare word still fails; description fields are
  not graded as justifications.
- Hash: recomputes, content-not-serialization, moves on any change, reports
  both on an edited artifact, refuses a missing key, and records the
  vocabulary hash it was built against.

**Manual checks:**
- Read `CRITERIA.md` end to end for sentence capitalisation after reusing the
  `sentence()` helper rather than `str.capitalize()`.
- Confirmed the threshold states by hand against the artifact: one resolved,
  five provisional, one lower-bound-only.
