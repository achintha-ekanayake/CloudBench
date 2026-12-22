---
title: 'Family classification rules'
type: 'feature'
created: '2026-12-22'
status: 'ready-for-dev'
route: 'dispatch'
review_loop_iteration: 0
context: []
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** The numeric boundary that assigns a window to each of the ten declared
families exists nowhere. `vocabulary.py` declares what each family is *scored on* and
refuses to carry a threshold; Story 9.4 declared the seven *admission* criteria and its
frozen Never-list excluded classifying a real window. So every one of the 1,593 candidate
windows Story 9.6 measured reports `family: undecidable`, eight of them under
`no_threshold_declared` and two under `the_vocabulary_declares_no_field`. SPEC.md requires
classification to *precede* admission and admission to be per family, so with no boundary
the admission layer has nothing to dispatch on — and Story 9.11's family-dependent half
and Story 9.12's freeze both wait on it.

**Approach:** A fifth registered declaration, `classification.py` → `classification.json`
plus a generated `CLASSIFICATION.md` under one content hash, declaring all ten family
boundaries as **clause sets** rather than single numbers. Each clause is resolved or
provisional by the same no-defaulting model `criteria.py` already owns, which this tool
imports rather than restates. Seven families' clauses resolve when the capacity ladder and
the delay distribution land; two are the vocabulary's own declared gaps; and the two
sub-clauses that reduce to **neither** record — how far above its own p99 a peak must sit
to be a `burst`, and how strong an autocorrelation makes a window `periodic` — are the
real work and are fitted to a named statistic, never chosen.

## Boundaries & Constraints

**Always:**
- Declare all ten families. A family resolves only when **every** clause of it resolves;
  a family with one provisional clause is `UNDECIDABLE`, not partly admitted.
- Honour each family's `degenerate_when`, already declared in `vocabulary.json`: every
  boundary is two-sided, and a `burst` rule that only excludes busy periods admits
  one-bucket samples, which cannot be followed at any provisioning speed.
- Read every field path from `vocabulary.json`'s `families[].field`; resolve each against a
  committed record and assert it resolves. Import `criteria.threshold`, `criteria.Refusal`
  and `criteria.STATE_PRECEDENCE`; import the family list from `vocabulary.py`.
- Any fitted clause names the record, field, statistic **and** the sub-range it was measured
  over, and is confined to the declared tuning-only sub-range (`worldcup98`, axis `day`,
  provider units 6..19) that Story 9.7 fixed and the fit records bar from the held-out set.
  Fitting against a held-out unit is the leakage Story 9.8 refuses.
- Stay in `make verify`: resolve from the **committed** records only, never from `Datasets/`.
- Every refusal carries a declared key, and the artifact lists them.

**Never:**
- Write a numeric boundary that is not read from a committed record or fitted to a named
  statistic over the declared sub-range. A number with no source fails the gate.
- Re-run the extraction census, rewrite `extraction/*.json` or `EXTRACTION.md`, or move any
  existing content hash.
- Touch `vocabulary.py`'s false ownership sentence or re-stamp the golden vectors — split
  off by decision A below and filed to the ledger.
- Classify a window from anything but its measured content, or accept a family as an
  argument. Declare an admission criterion, cut a window, emit a scenario, or rank anything.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|---|---|---|---|
| All ten declared | committed vocabulary + characterization records | ten families registered, each with its clause set, states and what each awaits | — |
| A fitted clause | the sub-range's 14 committed windows at one width | boundary with its statistic, sub-range and n; resolved at that width | — |
| A width the sub-range cannot carry | `3600s` for `worldcup98` units 6..19 | clause refused at that width, naming the widths it resolves at | `clause_is_not_fitted_at_this_bucket_width` |
| A declared vocabulary gap | `saturation`, `mixed-real` — `field: null` | declared with no clause value, naming what it awaits | — |
| A clause awaiting a record | any of the seven | `provisional`, no value, naming record/field/statistic | — |
| A field path that resolves nowhere | a declared path absent from every record | refused, naming the path and the record searched | `field_resolves_in_no_committed_record` |
| A threshold typed in | a bare number under a non-exempt key | refused, naming the path | `a_boundary_carries_an_unsourced_number` |
| Classifying a committed window | one candidate's `measured` block | the family, or `undecidable` naming which clauses are unresolved | — |
| A window matching two families | measured content satisfying both | reported with both, never silently tie-broken | `a_window_matches_more_than_one_family` |
| Fitting outside the sub-range | a unit outside 6..19 | refused before any value is read | `fitted_outside_the_declared_tuning_sub_range` |
| Artifact edited by hand | `--check` against a changed file | refused | `edited_after_registration` |

## Decisions

**A — Scope (planning gate).** Correcting `vocabulary.py`'s false ownership sentence is
**split off** and filed to the ledger. It is prose whose cost is not: 49 of the 50 files under
`golden/` carry `provenance.vocabulary_content_sha256` inside their hashed body, so moving
`vocabulary.json`'s hash re-stamps all 49, changes each vector's own body hash, and forces the
three hand-transcribed digests in `golden/expected.json` to be re-transcribed by hand. A
re-stamping migration can silently bless a deliberately falsified vector, which this epic has
already recorded once.

**B — Fitting rule.** The two neither-record sub-clauses are fitted to the **tuning sub-range's
own measured distribution** — `worldcup98`, axis `day`, provider units 6..19, from the committed
candidate records. The cut is **derived, never chosen**: the boundary is the smallest value above
the distribution's largest gap. The gap is measured **relatively** for a ratio statistic
(unbounded above, e.g. `peak_over_p99`) and **absolutely** for a bounded one (e.g. an
autocorrelation in `[0, 1]`), read from the statistic's own scale rather than picked per case.
Two guards, both derived from the standing two-sidedness constraint rather than from a chosen
share: a **tie** between two largest gaps is refused rather than broken, and a break at an
**extreme index** — between the single lowest or highest value and all the rest — is refused,
because it separates an outlier rather than a population and a boundary that admits all but one
window discriminates nothing.

*Provenance of the two guards, recorded because it affects how much they can be trusted.* They
were **not** specified in advance. They were introduced during planning on 2026-12-22 **after**
the bare largest-gap rule had been run against the tuning sub-range and seen to put
`periodic`'s cut between one outlier and the other thirteen. They are therefore a
data-dependent addition — researcher degrees of freedom — and the honest statement is that the
rule was adjusted in response to the data it was about to be applied to. Two things bound the
damage and neither removes it: the data examined was **tuning-only** (`worldcup98` units 6..19,
the sub-range permanently barred from the held-out set), so no held-out or selection evidence
informed them; and each guard restates a constraint this component already held independently —
two-sidedness, and refusing to tie-break — rather than introducing a new criterion chosen to
produce a wanted answer. A reader comparing boundaries across stories should know the guards
post-date the first look at the distribution.

**D — Both neither-record sub-clauses stay PROVISIONAL (sensitivity, 2026-12-22).** The fitting
machinery ships and is exercised; neither clause resolves. See Design Notes for the leave-one-out
evidence. `periodic`'s strength is **not** forced to a threshold and the sub-range is **not**
widened to rescue it: widening would leak held-out units, which Story 9.8's statistic-disjointness
rule refuses.

**C — No re-census.** This story declares and classifies; it does not re-run the extraction
census. `classify()` takes one `measured` block and is graded against the committed candidate
records, with coverage reported in `CLASSIFICATION.md`. `extraction/*.json` and `EXTRACTION.md`
are not rewritten and no existing content hash moves, which keeps `make verify` runnable on a
checkout with no archive. The census keeps reporting `undecidable` until Story 9.14 re-emits.

</frozen-after-approval>

## Code Map

- `Benchmark/profiles/criteria.py:221-262` -- `threshold(name, evidence_class, record, field,
  statistic, why, records, trace_scoped)`: the resolved/provisional model with no defaulting
  path, and `:646` `STATE_PRECEDENCE`. Import both; never restate.
- `Benchmark/profiles/vocabulary.py:8-16` -- the ownership sentence that is false and is
  **out of scope** (decision A). `check_no_thresholds` must keep passing: declare nothing here.
- `Benchmark/profiles/vocabulary.json` -- `family_vocabulary.families[]`: `name`, `field`,
  `scored_on`, `degenerate_when`, `extends_shape`, `declared_gap`, `field_resolves_in`. The
  source of the ten names and of every field path. Read only.
- `Benchmark/profiles/extraction/*.json` -- `family_boundary_taxonomy` (the three groups,
  `split_clauses` for `burst`) and `candidates[]`. A measured candidate carries
  `axis_unit.index` in **provider-day** numbering, `measured.peak_shape.peak_over_p99`,
  `measured.periodicity.lags[].autocorrelation` and `coordinates.*`. 1,449 measured of 1,593;
  for `worldcup98` units 6..19 that is **14 windows at `1s` and 14 at `60s`, none at `3600s`**.
  Read only -- do not regenerate.
- `Benchmark/profiles/characterization/*.json` -- whole-trace `series.{width}.peak_shape.
  peak_over_p99` and `series.{width}.periodicity.lags`; both resolve today. Read only.
- `Benchmark/profiles/generate.py` -- `TUNING_SUB_RANGE` (`worldcup98`, `day`, 6..19). Import.
- `Benchmark/profiles/split.py:1-60` -- the registered-declaration pattern to follow:
  `build` → `register` → `render` → `--check`, hash over the artifact minus `registration`.
- `Benchmark/Makefile:186` -- `check-profiles`; append a tenth suite and keep the `python3`
  guard joined with `; \`. The comment's count sentence moves to `ten`.
- `Benchmark/profiles/test_split.py:1380`, `test_generate.py:1678`, `test_compile.py:1197`
  -- three suite-count assertions. The first two derive the word from a table; `test_compile.py`
  hardcodes `9` and `"nine suites"` and must move.
- `Benchmark/profiles/test_profiles.py:23` -- the autoscaler-free sweep's enumeration and the
  constants it is checked against; add `CLASSIFICATION.md` and `classification.json`.
- `Benchmark/profiles/README.md` -- the component contract; add the declaration and what may
  be quoted from it.

## Tasks & Acceptance

**Execution:**
- [ ] `Benchmark/profiles/classification.py` -- declare the ten families as clause sets, with
  the resolved/provisional model imported from `criteria.py` and the family list and field
  paths from `vocabulary.json` -- the one declaration no story owns today.
- [ ] `Benchmark/profiles/classification.py` -- implement decision B's derived cut (largest gap,
  relative for a ratio statistic and absolute for a bounded one, with the tie and extreme-index
  guards) and apply it to both neither-record sub-clauses, confined to the tuning sub-range and
  naming record/field/statistic/sub-range/n -- 9.7's rule, applied to a boundary instead of a
  range. Expect NEITHER clause to resolve: `periodic`'s strength is refused by the extreme-index
  guard at both widths, and `burst`'s magnitude is held provisional on the leave-one-out evidence.
  Report both rather than forcing a threshold or widening the sub-range.
- [ ] `Benchmark/profiles/classification.py` -- a leave-one-out stability check on any clause the
  cut resolves, published beside the fit (margin over the next-largest gap; how many single-window
  deletions move the boundary and how many refuse the fit) -- a boundary nothing has stress-tested
  is a number with a source but no standing.
- [ ] `Benchmark/profiles/classification.py` -- `classify(measured)` returning the family or
  `undecidable` with the unresolved clauses named, plus the multi-match refusal -- SPEC.md
  requires the family to come from measured content and never be accepted as an argument.
- [ ] `Benchmark/profiles/classification.py` -- `register`, `render` and `--check`, plus the
  unsourced-number check -- the component's registered-declaration pattern.
- [ ] `Benchmark/profiles/classification.json`, `CLASSIFICATION.md` -- generated and committed
  under one content hash -- regenerate, never hand-edit.
- [ ] `Benchmark/profiles/test_classification.py` -- the I/O matrix by refusal key with a
  module-level teardown proving none is unraised; every declared field path asserted to resolve
  in a committed record; the fit asserted against hand-computed values over the sub-range and
  **refused** outside it; the width that carries no window refused; `classify` graded on real
  committed `measured` blocks; and the document asserted equal to what the tool re-renders.
- [ ] `Benchmark/Makefile` -- add the tenth suite and move the count sentence -- the gate.
- [ ] `Benchmark/profiles/test_compile.py` -- replace the hardcoded `9`/`"nine suites"` with the
  derivation the other two suites use -- a third stale count is the defect this epic keeps hitting.
- [ ] `Benchmark/profiles/test_profiles.py` -- sweep the two new surfaces -- a term reaching an
  artifact reaches every consumer of the declaration.
- [ ] `Benchmark/profiles/README.md`, `AGENTS.md`, `_bmad-output/.../epic-9-context.md` -- record
  what landed, what stays provisional and what may be quoted.

**Acceptance Criteria:**
- Given the committed records and no `Datasets/`, when `make verify` runs, then it exits 0 and
  `check-profiles` runs ten suites.
- Given `classification.json`, when a reader asks which of the ten are resolved, then the
  artifact and `CLASSIFICATION.md` answer per clause and name what each unresolved one awaits.
- Given a fitted clause, when a reader asks where its number came from, then the artifact names
  the record, field, statistic, sub-range and n — and the suite recomputes it from the committed
  records rather than asserting the figure.
- Given `periodic`'s strength clause, when the fit runs, then it is refused by the extreme-index
  guard at both widths and the artifact says so, naming the guard — and the suite proves the guard
  is what refused it by a synthetic distribution whose break is not extreme and does fit.
- Given `burst`'s magnitude clause, when the fit runs, then the cut is computed, the leave-one-out
  result is published beside it, and the clause is reported `provisional` with that result as the
  reason — a computed cut that is not adopted, stated as such.
- Given the whole artifact, when a reader asks how many of the ten families resolve, then the
  answer is **none**, and the artifact says so plainly rather than leaving it to be counted.
- Given a candidate window from the committed census, when `classify` runs, then it returns a
  family or `undecidable` naming the unresolved clauses, and never a silently tie-broken family.
- Given any declared field path, when the suite runs, then that path is asserted to resolve in a
  committed record rather than merely refused when unknown.

## Implementation Notes

**Landed 2026-12-22.** `classification.py` + `classification.json` +
`CLASSIFICATION.md` under one content hash, `test_classification.py` as the
tenth `check-profiles` suite. `make verify` exits 0.

**The declared result, reproduced from the committed records rather than
copied from this spec.** No family resolves; `resolved_family_count` is 0 and
every family is `UNDECIDABLE`. `periodic.strength` is declined by
`break_at_an_extreme_index` at `1s` and `60s` alike. `burst.magnitude`
computes `15.445783` at `1s` and `4.986423` at `60s` and is **not adopted**,
held provisional on its own leave-one-out evidence. `classify` returns
`undecidable` for all 1,449 committed measured windows.

**Four clauses beyond the spec's 28, found while declaring the sets.**
`characterize.py` measures `|relative change|` (its own statistic docstring,
`characterize.py:309`), so the SIGN of a transition is discarded before any
record is written. Without an explicit clause for it, `step-up` and
`step-down` declare the same clause set and `classify` reports a multi-match
refusal for any window satisfying either -- which reads as a tool defect
rather than the missing measurement it is. The three direction clauses
(`step-up.the_transition_is_upward`, `step-down.the_transition_is_downward`,
`ramp.movement_is_sustained_in_one_direction`) therefore carry a fourth
resolution kind, `unexpressible_from_the_committed_fields`, beside
`awaits_record`, `declared_gap` and `fitted`. A fourth clause
(`idle-to-active.the_quiet_is_not_the_whole_window`) awaits the ladder. 32
clauses in total.

**Ownership is declared and checked, not asserted.** Added at the user's
direction after the first implementation pass, because "the boundary is open"
was recorded ten times over and not once with an addressee.
`who_owes_what_is_missing` places the capacity ladder with **Story 10.8**
(CAL-8, AD-29 step 4) and the per-condition delay distribution with **Story
10.9** (CAL-9, AD-29 step **6**), states that neither is this epic's to
measure, and leaves the signed change statistic **deliberately unassigned** as
its own ledger entry -- it is a two-artifact migration across `characterize.py`
and `vocabulary.py`, not an edit. `check_every_gap_has_an_owner` runs inside
`build` in both directions, so a clause awaiting an unplaced record refuses
and an owner for a gap that closed refuses too.

**One confirmed upstream defect, published rather than corrected.**
`criteria.DELAY_RECORD`'s string says "AD-29 step 7, the timebase". SPEC.md
fixes CAL-9 (the delay distribution) at step 6 and CAL-10 (the timebase) at
step 7, so the string sends a reader to Story 10.10, which does not produce
that record. The string is imported verbatim rather than forked so this
component does not maintain two wordings of one record; correcting it moves
`criteria.json`'s hash, which is the cheap migration (a scenario's hashed body
carries no criteria hash, so it does not cascade into the 49 golden vectors)
and is grouped with the two existing `criteria.py` ledger entries. This
artifact publishes the correct step and owner beside the imported string, and
the suite asserts the string still carries the wrong one -- so the day it is
fixed upstream, this artifact's note is flagged stale instead of both
corrections standing.

**Decision A, partly discharged at the user's direction.** 9.13 still makes no
vocabulary *artifact* edit. The module docstring at `vocabulary.py:9-14` --
which is outside the hashed body -- is corrected to name `classification.py`
as the boundary's owner. `vocabulary.json`'s hash is `2c185c40...` before and
after, `git diff --stat vocabulary.json VOCABULARY.md golden/` is empty, and
no vector was re-stamped. Newly measured while doing it: `vocabulary.py:982`'s
refusal message carries the same phrase and is **not** published into the
artifact, so only ONE of the three sentences -- `vocabulary.py:744`, the
in-body one -- actually owes the 49-vector re-stamp. The ledger previously
implied all three did.

**Decision C holds.** The census was not re-run. Verified against the branch
baseline `9c8c11a` and not against `HEAD`: `git diff --name-status` over the
branch shows `extraction/`, `fits/`, `golden/`, `characterization/`,
`vocabulary.json`, `EXTRACTION.md`, `FITS.md`, `criteria.json`,
`scenario-schema.json`, `split.json` and `CHARACTERIZATION.md`
untouched -- `vocabulary.py` is the one file in this group the branch DOES
modify, by the docstring discharge recorded above, which is why
`vocabulary.json` beside it is not; the four directories' git tree hashes are byte-identical at both
ends. (An earlier check used `git diff HEAD`, which after committing compares
the worktree to this story's own commit and therefore proves nothing about the
baseline.)

## Spec Change Log

## Review Triage Log

**Layer configuration verified before reviewing, as this project's pitfall
list requires.** `_bmad/render/bmad-build/cloudbench-d9cc5f902fe1/18f3459075476d94a0d0/manifest.json`
resolves `customization.workflow.review_layers` to three
(`blind-hunter`, `edge-case-hunter`, `verification-gap`) and
`oneshot_review_layers` to one; the step-04 file in that render carries all
three sections, and the other render's carries one. All three were run.
Story 9.8 shipped a single-layer review on exactly this mistake.

**Two passes.** The first covered the implementation; its findings were
applied. A second pass then ran over the **post-fix delta** -- the applied
fixes plus the ownership registry, which the first pass never saw. The second
pass is what the findings below come from: 16 + 14 + 6 raised, heavily
overlapping, with the top items reproduced independently by two or three
layers.

**Applied. Code defects, each with a reproduction.**

1. **The `admits_when` fix was dead on the production path.** All three
   layers. `fit_clause` called `derived_cut`/`leave_one_out` without the
   argument, so both took the `">="` default and the parameter was reached
   only by the suite -- while `clause_block` published the clause's real
   relation beside it, from which it could silently disagree. Both fitted
   clauses are floors, so every published figure happened to be right.
   Fixed; proved by flipping `burst.magnitude` to `<=` and re-running
   `fit_clause`, which now reports `<=` / 13 where it reported `>=` / 2.
2. **The adopted-cut branch was unbuildable.** Two layers. The branch existed
   to be "coherent on the day a cut is adopted" and published the boundary
   under a width-keyed dict, a path `normalize_path` cannot generalise, so
   the first adoption failed the unsourced-number gate. Fixed by publishing a
   **reference** (`boundary_from_fitted_clause`) rather than a second copy of
   the number: there is now exactly one copy of every boundary, `classify`
   resolves the reference against `fitted_clauses`, and nothing new needs
   exempting. (An earlier attempt added machinery to forgive an exemption
   under an empty container; it was reverted as the wrong shape.)
3. **The declared-bound check resolved against the reducer's output.** Two
   layers. `strongest_tested_autocorrelation` is a `max`, so the bound was
   checked against one lag per window and a violation anywhere else passed
   clean -- a tested autocorrelation of -7.5 hidden behind a larger value was
   accepted. It is reachable: every window today tests exactly one of its
   three declared lags, which is the only reason the negatives were visible
   at all. Fixed to resolve against **every** value a window carries at the
   path.
4. **That check also ran in `main` only**, never in `build`, while the
   artifact said a contradicted bound "fails the build" -- so `classify`, any
   importer and every suite calling `build` resolved no bound. Moved into
   `build`, after the declaration-consistency checks, with its own refusal
   key.
5. **`RECORD_FIELDS` was unguarded in both directions.** Two layers. A record
   placed in `AWAITED_RECORD_OWNERS` but absent from `RECORD_FIELDS` died
   with a bare `KeyError` naming only the record string. Guarded.
6. **`AWAITED_RECORD_OWNERS` had no stale check** while the artifact and
   README both claimed "both directions" -- only the unexpressible half had
   one. Added for both registries.
7. **A negative base boundary inverted the reported direction.** Dividing by
   a negative base published a rise as a fall; reachable, since
   `bounded_correlation`'s lower bound is -1 and 101 committed tested lags
   are negative. Fixed, and folded together with the zero-base branch into
   **one** always-present `change` block with a `kind`, which also fixed the
   second half of this: the absolute branch's number sat at a path no
   exemption could name without being inert on every other run, so that
   branch was unpublishable too.
8. **A duplicate `(axis unit, width)` inside one record inflated the
   distribution**, making the withheld cut look more stable than measured.
   The cross-file `trace_key` guard catches nothing there. Refused.
9. **`classify` named a family whose every clause is `enforced_elsewhere`**
   for any window, silently -- `open_clauses` and `unsatisfied` are both
   empty. `two_sidedness_of` only reported that weakness. Now refused, with
   its own key.
10. **A published refusal was unreachable from the build**: `fit_clause`'s
    `STATISTIC_SCALES[...]` raised `KeyError` before `fit_distribution` could
    raise `the_statistics_scale_is_not_declared`, which the artifact lists in
    its refusal table.
11. **The coverage walk lost the candidate id for the malformed-record case**
    -- the exact case the id was added for -- because it caught only
    `Refusal`.
12. **`two_sidedness` was computed, published and rendered nowhere**, and
    asserted by nothing: the component's most load-bearing self-criticism
    (three of ten families have a role that can never bite) could be deleted
    by a one-token change. Now rendered as its own document section and
    graded.
13. **Three census figures were typed into a prose string** (101 / 1,449 /
    -0.564775), invisible to the unsourced-number check, which walks JSON
    values and never numbers inside strings -- and Story 9.14 re-emits the
    census. Now derived into `negative_tested_lags` and recomputed by the
    suite.
14. **The headline sentence's tail was hardcoded** beside its derived counts
    ("one declined by a guard... one computed"), which is the drift the
    derivation exists to stop. Derived from the judgements.
15. **Two published direction sentences hardcoded `>=`** -- the cut rule's
    "every window at or above it", which is the headline a reader quotes, and
    `what_this_measures`'s "the observations that are above it", published
    beside the freshly renamed `windows_on_the_admitting_side`.
16. Smaller: `"at this width"` took the max across widths; the `limitation`
    sentence read "the `a` and `b` side rests" and claimed "which half is
    missing" when both were; `_covers_a_number` counted a list of labels as
    covering a number; `step-up`'s `why` overstated the overlap with
    `step-down` (its clause set is a strict **subset**, not identical);
    `_default_declaration`'s docstring claimed a cache discipline the suite
    did not have.

**Applied. Test gaps, each with the mutation that survived.** `return []`
in the bound check, `if False` on its unchecked branch, and a loosened
comparison all survived the whole suite -- it had no case at all, only
`run_cli(["--check"])` asserting success on an artifact with no violation.
`min` for `max` in the reducer regenerated a **byte-identical** artifact,
because 0 of 1,449 windows test two lags. `rests_on_a_clause_that_can_bite:
True` deleted every `limitation` and stayed green. Reverting the
`RECORD_FIELDS` fix restored the duplicate-field defect silently. The
owner-story check pulled an id out of `Story 10.N` and tested membership
only, so `Story 10.1` or `10.10` would have passed as the ladder's owner;
it now grades the story's **title** against the record. The suite went 143
-> 170 cases, and all four headline mutations now fail.

**Applied. Two overclaims the review was right to call.** The ownership block
said "every ... is placed with a story" while one `owner_story` field read
"unassigned", and the one test written to catch a fake owner iterated the
awaited records only. Both the artifact and README now say "with a story
where one owns it, and explicitly as UNASSIGNED where none does", and the
unassigned owner is graded -- asserted to name no story id at all.

**Not applied, with reasons.**

- **`criteria.DELAY_RECORD`'s step-7/step-6 misattribution** is published
  beside the imported string rather than corrected, because correcting it
  moves `criteria.json`'s hash. Logged with its owner; the suite asserts the
  imported string still carries the wrong step, so the day it is fixed
  upstream this artifact's note is flagged stale.
- **`normalize_path` does not escape dots in dict keys**, so a key containing
  a literal dot could collide with a nested path. Latent: only string values
  sit at such keys today. Not fixed, because escaping changes every exemption
  path at once and the collision has no current instance.
- **`PROVISIONAL_RESOLUTIONS`/`RESOLVING_RESOLUTIONS`** are read by no code.
  Left in place with a comment; the partition they encode is enforced by
  `clause_block`'s per-branch `resolves` instead, and `test_every_declared_
  resolution_kind_is_used` already catches a resolution added to neither.
- **The three `UNEXPRESSIBLE` clauses publish `admits_when: ">="`** for a
  clause with `reads: None`. Left: a sentinel would be more honest, but the
  value is unread for those clauses and changing it moves the hash for no
  behavioural gain.

**Process note.** A review subagent committed the working tree unasked
(`c2b5de7`), with a `Co-Authored-By` line this project forbids. Nothing was
pushed, the contents were this story's own nine files, and no `.docx` or lock
file was caught up in it -- verified before the commit was amended to strip
the line. Reviewers should not take git actions; flagged here rather than
left for a retro to find.

## Design Notes

**Why clause sets rather than one number per family.** The taxonomy Story 9.6 published already
splits `burst` into a duration clause (a delay percentile) and a magnitude clause (no record at
all). One number per family cannot express that, and collapsing it would either invent the
duration or discard the fitted magnitude. Clause sets also make the two-sidedness
`vocabulary.json` already declares in `degenerate_when` representable: each side is a clause,
and a family with one side unresolved is honestly `UNDECIDABLE`.

**What the sub-range actually offers, measured rather than assumed.** For `worldcup98` units
6..19 the committed candidates give 14 windows at `1s` and 14 at `60s`, and **none at `3600s`** —
so a fitted clause resolves at two widths and is refused at the third, the same
one-width-at-a-time outcome `FITS.md` already records for the generator ranges.

**Decision B's rule was run against the real sub-range before it was frozen, and it fits ONE of
the two sub-clauses, not both.** This is a measured outcome of the chosen rule, not a further
choice, and the implementation must reproduce it rather than assume it:

```
1s   peak_over_p99   1.7500 … 2.5625, 6.0833, 15.4458, 18.3800   largest relative gap 2.5390
                     -> boundary 15.445783   (admits 2 of 14)
60s  peak_over_p99   1.0992 … 1.2584, 4.9864, 5.3903             largest relative gap 3.9624
                     -> boundary 4.986423    (admits 2 of 14)
1s   autocorrelation 0.0031, 0.1097 … 0.5112   largest absolute gap 0.1066 at index 0
60s  autocorrelation 0.0066, 0.3981 … 0.8220   largest absolute gap 0.3915 at index 0
```

`periodic`'s strength clause is **refused at both widths** by the extreme-index guard: at `1s`
and `60s` alike the largest absolute gap sits between the single lowest value and the other
thirteen, so the cut would separate one outlier and call 13 of 14 windows periodic.

**`burst`'s magnitude computes a cut at both widths, and the leave-one-out check says do not adopt
it.** Measured 2026-12-22 by deleting each of the 14 windows in turn and recomputing:

```
1s   boundary 15.445783   largest gap is only 1.07x the next largest
     11/14 deletions reproduce it; dropping unit 16 -> 6.083333 (-60.6%);
     dropping unit 17 or 19 -> fit REFUSED (extreme-index)
60s  boundary  4.986423   largest gap is 3.67x the next largest
     12/14 deletions reproduce it exactly; no deletion MOVES it;
     dropping unit 17 or 19 -> fit REFUSED (extreme-index)
```

At `1s` the cut is unstable on its face: two candidate gaps within 7% of each other, and a single
deletion moves the boundary by 60%. At `60s` the *value* is robust — no deletion moves it — but
its *existence* rests on exactly two windows, units 17 and 19, the only two above the cut;
removing either leaves one window above the gap and the guard refuses. A boundary that exists
only while both of its two supporting observations are present, out of fourteen, is an estimate
with a source but not with standing. Both are therefore held **provisional** under decision D.
The `60s` case is the arguable one and is recorded here with its evidence so it can be revisited
rather than silently re-derived.

**Net effect: this story resolves no boundary.** What it delivers is the ten-family clause
declaration, the fitting and stability machinery, and a measured account of why each clause is
open — seven awaiting the ladder and the delay record, two the vocabulary's declared gaps, and
two computed and declined. That is a smaller numeric result than the epic anticipated and it does
not change what Stories 9.11 and 9.12 wait on, which was already the ladder.

## Verification

**Commands:**
- `cd Benchmark && make verify` -- expected: exit 0, `check-profiles` running ten suites
- `cd Benchmark/profiles && python3 classification.py --check` -- expected: hash recomputes and
  `CLASSIFICATION.md` matches the re-render
- `cd Benchmark/profiles && python3 classification.py --classify extraction/worldcup98.json`
  -- expected: reports per-window families or `undecidable` with unresolved clauses named
- `cd Benchmark && make test-race` -- not required: no Go code changes
