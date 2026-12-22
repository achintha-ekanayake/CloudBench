---
title: 'Split assignment with leakage refusals'
type: 'feature'
created: '2026-12-22'
status: 'done'
route: 'dispatch'
review_loop_iteration: 2
context: []
baseline_commit: '7189339b1010fccd8b05088f907b7bc63cea0e04'
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** CAP-6's tuning, selection and held-out sets do not exist and nothing
enforces the leakage rules that make a held-out result something other than a fit
statistic. Story 9.3 *declared* the split axis and said outright that "the checker
that refuses a violating window pair belongs with the tools that produce the pairs";
Story 9.6 built that checker for **one pair** (`extract.check_axis_pair`); Story 9.7
went further and made a **provisional split decision on this story's behalf** —
confining every fit to `worldcup98` day 6..19 and carrying three rules plus a barred-unit
list in all ten fit records, explicitly `provisional_on: Story 9.8`. Nothing assigns a
scenario to a set, nothing enforces statistic disjointness against that barred list,
nothing compares series *across* sets, and nothing freezes a set by content hash.

**Approach:** One module, `split.py`, that **declares** CAP-6's four disjointness rules
plus the near-duplicate rule as a registered, content-hashed artifact (`split.json` and a
generated `SPLIT.md`), and **assigns and freezes** against them — reusing
`extract.check_axis_pair`, `extract.could_supply_both_halves`,
`generate.TUNING_SUB_RANGE` and `scenario_schema.derive_dependencies` rather than
restating any of them. (This line first named `generate.barred_units`, which does not
exist: the barred list is read from the committed fit records' own
`barred_from_the_held_out_set` by `barred_units_from_fits`, deliberately, so the answer
does not depend on re-running a fit.) The refusals
are the deliverable. The freeze is **structurally impossible today** because every
scenario anyone can write is `provisional: true`, and that is demonstrated against the
shipped validator on real routes, the way Stories 9.6, 9.7 and 9.9 demonstrated their
gates, rather than asserted in prose.

## Boundaries & Constraints

**Always:**
- **Reuse, never restate.** Import the pair checker, the both-halves derivation, the
  barred-unit list and the provisionality derivation from the modules that own them. A
  second copy of any of them is a defect, not a convenience.
- **Provisionality is derived from content, never read from `awaiting`.** Story 9.5 closed
  that hole deliberately; a freeze that reads the carried list to decide whether a scenario
  is final reopens it. Call `scenario_schema.derive_dependencies` and compare.
- **Every rule is two-sided.** A rule that only refuses sets that are too *similar* drives
  the corpus to sets that share no structure and are therefore not comparable. Each rule
  states what stops it arriving at the other end.
- **No invented numbers.** A threshold with no source is carried as *provisional*, naming
  the record and statistic it awaits and carrying no value, exactly as `criteria.py` does.
  A numeric similarity threshold written into this tool fails the gate.
- **Naming a statistic is not justifying one.** Where a threshold awaits a statistic, the
  artifact states the **relationship** between the metric and that statistic — why that
  statistic bounds that metric — and the relationship is established *before* the threshold
  may ever be resolved. A row that names a source without that relationship is unfinished,
  not provisional.
- **Evidence used to establish any such relationship is tuning-only.** It comes from the
  declared tuning sub-range (`worldcup98`, `day`, units 6..19) and from nowhere else; the
  barred units stay barred, and no held-out or selection window's own figures are read.
- **An entity axis carries no temporal claim.** `alibaba-microservices-v2021`'s axis is the
  entity and `vocabulary.json` says temporal disjointness is "not claimed" for it. Record
  that as a stated limitation; refusing the source would drop the only second source the
  held-out set's source disjointness has.
- **The held-out set is requested explicitly by name** and is never reachable by default,
  by iteration order, or by an "all sets" flag.
- Benchmark-facing surfaces never name an autoscaler; `split.py`, `split.json` and
  `SPLIT.md` join `test_profiles.py`'s sweep.
- Python house pattern: stdlib `unittest`, wired into `check-profiles`, skip guard joined
  with `; \`.

**Never:**
- Write any file under `profiles/scenarios/`. No scenario is writable by anyone until the
  capacity ladder lands (Epic 10, Story 10.8) and Story 9.14 emits one.
- Measure, choose or default the capacity ladder, a delay percentile, or the timebase.
- Move any content hash. This story adds no schema field and no vocabulary field, so the
  49 golden vectors and `golden/expected.json` are **not** re-stamped. `expected.json` is
  hand-written and no tool may generate it.
- Edit `vocabulary.py`'s false ownership sentence — ring-fenced to Story 9.13 because
  `provenance.vocabulary_content_sha256` sits inside the hashed body.
- Classify a window, cut a window, judge a window against the admission criteria, or rank
  anything. Classification is 9.13's and admission was 9.4's.
- Touch a cluster, or `cmd/`.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|---|---|---|---|
| Declaration registers | `--check` | `split.json` hash recomputes; `SPLIT.md` equals what the tool re-renders | refuse `edited_after_registration` |
| Two windows, one source, adjacent units | worldcup98 day 10360 + day 10362, guard band 2 | refused: separation 2 is not **more than** 2 | `guard_band_violated` (from `extract`) |
| Two windows, one source, admissible pair | day 10360 + day 10363 | admitted, separation recorded | N/A |
| Same axis unit in two sets | day 10360 twice | refused before any band comparison | `windows_share_an_axis_unit` |
| Entity-axis pair | two Alibaba entities | admitted **with** the stated limitation attached | no temporal claim made |
| Held-out window in the barred list | a `worldcup98` day in 6..19 | refused, naming the fit record that read it | `held_out_unit_supplied_fitting_data` |
| Tuning set widened after allocation | held-out already allocated | refused | `tuning_widened_after_held_out_allocation` |
| Tuning set narrowed | fewer units than the fits read | refused: every fitted range loses its source | `narrowing_invalidates_every_fitted_range` |
| Identical series in two sets | byte-equal demand series | refused with no threshold needed | `exact_duplicate_across_sets` |
| Near-duplicate series | distinct but similar | **UNDECIDABLE** — threshold provisional, no value; the metric and its declared relationship are reported | never silently admitted |
| Similarity metric declared with no relationship | a row naming a statistic only | refused — unfinished, not provisional | `relationship_to_the_calibration_statistic_is_not_declared` |
| Freeze a provisional scenario | any of the three accepted vectors | refused | `freeze_refuses_a_provisional_scenario` |
| Freeze with no corpus | `profiles/scenarios/` absent | refused, naming the ladder and Story 9.14 | `no_corpus_to_freeze` |
| Set mixes observation intervals | 5 s clarknet + 10 s worldcup | refused via `scenario_schema.refuse_to_pool` | `incomparable_observation_intervals` |
| Held-out requested by default | `--freeze` with no `--held-out` | the held-out set is not produced | named explicitly or not at all |

## Decisions

**A — The tool's subject today (user decision, 2026-12-22).** Declare, assign **and**
freeze. The three committed accepted golden vectors are its only real scenarios and are
graded as such, alongside synthetic fixtures; **no scenario file is written**, because none
is writable until the capacity ladder lands (Epic 10, Story 10.8) and Story 9.14 emits one.
The deliverable therefore includes a *demonstrated* "nothing is freezable" result, proved
against the shipped validator rather than asserted — the shape 9.6, 9.7 and 9.9 each used
for their own gate. Rejected: declaration-only, which leaves CAP-6's enforcement unowned and
9.7's three carried rules enforced by nothing; and deferring to 9.14, which leaves 9.7's
provisional split decision unratified.

**B — The near-duplicate threshold (user decision, 2026-12-22).** It stays **provisional**
and carries no value. Four things follow, and all four bind:
1. The similarity **metric** is chosen and declared by this story. It is defined without any
   threshold and computed only from quantities a scenario already carries.
2. The artifact declares a **justified relationship** between that metric and the
   calibration statistic that would resolve its threshold — *why* that statistic bounds that
   metric. Naming a statistic is not justifying one, and a row that names a source without
   the relationship is refused as unfinished rather than accepted as provisional.
3. The relationship is **established before the threshold may be resolved**, never after, and
   any evidence used to establish it is **tuning-only**: the declared sub-range
   (`worldcup98`, `day`, units 6..19) and nothing else.
4. Until it resolves, the unresolved threshold **blocks Story 9.12's freeze**, recorded
   where 9.12 will read it — not left as a note in this story's record.

</frozen-after-approval>

## Code Map

- `Benchmark/profiles/split.py` — **New.** The four disjointness rules, the near-duplicate
  rule, assignment, the freeze and its refusals. Module API plus CLI
  (`--check`, `--assign`, `--freeze`, `--held-out`, `--render`)
- `Benchmark/profiles/split.json`, `SPLIT.md` — **New.** Registered under one content hash;
  the document is generated from the artifact and never edited
- `Benchmark/profiles/test_split.py` — **New.** The **ninth** suite
- `Benchmark/profiles/extract.py` — **Import, do not edit.** `check_axis_pair` (lines
  1436–1478: refuses `windows_share_an_axis_unit`, then `guard_band_violated` when
  `separation <= bands`; returns the entity limitation verbatim for a non-temporal axis),
  `could_supply_both_halves` (609–647), `is_temporal_axis`, `minimum_guard_bands`
- `Benchmark/profiles/generate.py` — **Import, do not edit.** `barred_units()` (284) and
  `TUNING_SUB_RANGE` (174–249), whose `rules_that_bind_the_split_story` are the three rules
  this story must enforce, and whose `composite_rule_for_the_selection_set` states why the
  selection set does not follow the tuning rule
- `Benchmark/profiles/scenario_schema.py` — **Import, do not edit.**
  `derive_dependencies` (1881), `check_carried_dependencies` (1903), `refuse_to_pool`
  (1974), `scenario_relative_path` (1987), `NAMING_CONVENTION` (515–534, whose
  `set_directories` is `("tuning", "selection", "held-out")`), `validate`
- `Benchmark/profiles/vocabulary.json` — **Read.** `split_axis.per_trace` (7 rows:
  worldcup98/clarknet-http/wikipedia-pageviews `day`, azure-functions-2019 `day_file`,
  alibaba-microservices-v2021 `entity`, two `none`), `guard_band`,
  `minimum_guard_bands_for_a_temporal_axis` = 2, `entity_axis_limitation`, `enforcement`
- `Benchmark/profiles/criteria.py` — **Read for the pattern only.** The provisional-threshold
  model with no defaulting path, and the `INVALID > REFUSED > UNDECIDABLE > ADMITTED`
  precedence this story's states must match
- `Benchmark/profiles/golden/accept-*.json` — **Read.** The only three real scenarios:
  clarknet day 9375 at 5 s, worldcup98 day 10360 and 10362 at 10 s, **all three
  `provisional: true` awaiting `capacity_ladder` and `delay_distribution`**. Note the pair
  10360/10362 is a ready-made guard-band violation and the two sources carry different
  intervals
- `Benchmark/profiles/fits/*.json` — **Read.** Every record carries
  `barred_from_the_held_out_set`; the freeze reads it from the committed list rather than
  re-deriving which units were read
- `Benchmark/Makefile` — `check-profiles` gains a ninth suite; the comment's dated
  "seven suites until Story 9.9" clause is **dropped** (inherited chore, ledger 128)
- `Benchmark/profiles/test_generate.py:1662` — **Inherited chore.** Replace the
  `assertIn("seven suites", makefile)` assertion with one that reads the recipe's actual
  suite list. Assigned to whichever story adds the ninth suite; this is it
- `Benchmark/profiles/test_compile.py:1194-1207` — **Must be updated with the count.**
  Asserts `8 == len(suites)` and `"eight suites" in makefile`; both become nine/`nine suites`
- `Benchmark/profiles/test_profiles.py` — `PROFILES_SUITES` (458–461) gains `test_split.py`;
  the new surfaces join the autoscaler-free sweep
- `Benchmark/profiles/README.md` — the Files table, the Refusals section and a new section
  on the split and what may be quoted from a frozen set
- `_bmad-output/implementation-artifacts/deferred-work.md` — close ledger 128; **correct**
  the Alibaba per-entity-floor entry, which names "Story 9.8 or whichever story first judges
  an Alibaba window" — this story judges no window, so it is not 9.8's; **file** the
  near-duplicate threshold as a blocker on Story 9.12
- `_bmad-output/specs/spec-load-profiles/stories.yaml` (id `12`), `epics.md`
  ("Story 9.12") — record 9.12's additional blocker. Both currently say 9.12 waits on the
  capacity ladder, a G3 percentile and the timebase only
- `AGENTS.md`, `epic-9-context.md`, `sprint-status.yaml` — eight suites become nine; 9.8's
  inherited chore is discharged

## Tasks & Acceptance

**Execution:**
- [x] `Benchmark/profiles/split.py` — declare the four CAP-6 rules plus the near-duplicate
  rule, each naming the artifact field it is read from and the rule's other side — because a
  rule whose source is not named is the failure this component exists to refuse
- [x] `Benchmark/profiles/split.py` — implement assignment over a caller-supplied scenario
  list, delegating the pair check to `extract.check_axis_pair` and the interval check to
  `scenario_schema.refuse_to_pool`, so no rule is implemented twice
- [x] `Benchmark/profiles/split.py` — enforce 9.7's three carried rules from the committed
  `barred_from_the_held_out_set` list, not by re-deriving which units a fit read
- [x] `Benchmark/profiles/split.py` — declare the similarity metric threshold-free over
  quantities a scenario already carries, and beside it the **justified relationship** to the
  calibration statistic that would resolve its threshold, with the threshold left unset —
  because naming a source without the relationship is the "named but disputed" failure this
  epic already records as insufficient
- [x] `Benchmark/profiles/split.py` — implement the freeze: derive provisionality per
  scenario, refuse any provisional one, and refuse an absent corpus naming the capacity
  ladder and Story 9.14 rather than reporting an empty success
- [x] `Benchmark/profiles/split.py` — register `split.json` and render `SPLIT.md` from it
- [x] `Benchmark/profiles/test_split.py` — the ninth suite, covering every row of the I/O
  matrix by refusal key, plus: every declared field path asserted to resolve in a committed
  upstream artifact; the pair checker proved **called** rather than restated by injecting a
  stand-in whose verdict differs; the barred list proved to be read from the fit records by a
  case where the committed list and a re-derivation disagree; and the freeze's provisional
  refusal read out of the three real accepted vectors
- [x] `Benchmark/Makefile` — add the ninth suite; drop the dated clause from the comment
- [x] `Benchmark/profiles/test_generate.py` — replace the `seven suites` assertion with one
  reading the recipe's suite list (ledger 128)
- [x] `Benchmark/profiles/test_compile.py` — bump the Wiring count to nine
- [x] `Benchmark/profiles/test_profiles.py` — add `test_split.py` to `PROFILES_SUITES` and
  the new surfaces to the autoscaler sweep
- [x] `Benchmark/profiles/README.md` — Files, Refusals, and what may be quoted from a set
- [x] `_bmad-output/implementation-artifacts/deferred-work.md` — close 128; correct the
  Alibaba entry's ownership claim; **file the unresolved near-duplicate threshold as a
  blocker on Story 9.12**, naming the metric, the awaited statistic and the declared
  relationship, so 9.12 reads it from the ledger and not from this story's record
- [x] `_bmad-output/specs/spec-load-profiles/stories.yaml`, `epics.md` — record on Story 12
  that its freeze is additionally blocked by the unresolved near-duplicate threshold, so the
  directing artifacts carry it rather than asserting 9.12 waits only on the three calibration
  records
- [x] `AGENTS.md`, `epic-9-context.md`, `sprint-status.yaml` — nine suites; chore discharged;
  9.12's additional blocker recorded

**Acceptance Criteria:**
- Given the committed `split.json`, when `--check` runs, then its hash recomputes and
  `SPLIT.md` equals what the tool re-renders from it.
- Given a numeric similarity threshold written into `split.py`, when the suite runs, then it
  fails — the no-invented-numbers rule is enforced by the gate and not by review.
- Given the committed `split.json`, when the near-duplicate row is read, then it carries the
  metric, the awaited statistic **and** the justified relationship between them, carries no
  value, and a row stripped of its relationship is refused as unfinished — asserted by
  reading the committed artifact and `SPLIT.md`, not by calling a function.
- Given Story 9.12's entry in `deferred-work.md`, `stories.yaml` and `epics.md`, when they
  are read, then each records that 9.12's freeze is blocked by the unresolved near-duplicate
  threshold in addition to the three calibration records.
- Given the three committed accepted golden vectors, when a freeze is attempted, then every
  one is refused as provisional and **no** set is frozen, with the refusal read out of the
  real files rather than a fixture.
- Given `profiles/scenarios/` does not exist, when a freeze is attempted, then the tool
  refuses naming the capacity ladder and Story 9.14 — an empty corpus is never an empty
  success.
- Given a request that does not name the held-out set, when assignment or freeze runs, then
  the held-out set is not produced by any code path.
- Given `make verify` from `Benchmark/`, when it runs, then it passes with nine suites under
  `check-profiles`.

## Implementation Notes

**Implemented 2026-12-22, and re-measured after the review pass. `make verify` passes,
exit 0; `check-profiles` runs nine suites. `test_split.py` contributes 117 tests, zero
skips. The earlier figures in this section (792 tests, 76 of them, 1,335 and 818 lines)
were written before the review and were stale by the time the story closed; a later story
grading a count against them would have failed for the wrong reason.**

**Shipped.** `split.py` (1826 lines), `split.json` + the generated `SPLIT.md` registered
under one hash, `test_split.py` (1418 lines). Imported and not restated:
`extract.check_axis_pair`, `extract.could_supply_both_halves`,
`extract.minimum_guard_bands`, the committed fit records' `barred_from_the_held_out_set`,
`scenario_schema.derive_dependencies`, `scenario_schema.refuse_to_pool`,
`scenario_schema.NAMING_CONVENTION`, `criteria.STATE_PRECEDENCE`.

**Finding, and it was a defect in this story's own first pass.** The barred-unit list is in
the vocabulary's **provider-day** numbering (units 6..19 of 92, read from the committed
record) while a scenario's `provenance.split_axis.unit_index` is the schema's UTC
`epoch // 86400` (10360, 10362). Both call the axis form `day`. The first implementation
compared `unit in barred` directly — a refusal that **structurally could not fire**, which
is this project's recorded number-one pitfall, and it would have shipped with three
documents asserting the rule was enforced. Caught by smoke-testing against the real vectors
before the suite was written. The fix derives the mismatch rather than hardcoding it:
`units_are_commensurable` reads `units_available` from the registered axis row, and a
provider-day index lies in `[0, units_available)` while a UTC day number does not. The rule
now has three outcomes and the suite grades all three — `ENFORCED` for a commensurable clear
unit, `held_out_unit_supplied_fitting_data` for a commensurable barred one, and
`statistic_disjointness_is_undecidable_the_numberings_differ` for the committed vectors — so
a future fix that reconciles the numbering turns the third into one of the first two rather
than silently passing. This is a **third** consequence of the one registered day-boundary
mismatch Story 9.14 carries, alongside the straddle refusal and the invalidated unit
indices. Filed to the ledger.

**Decision B, as built.** The metric is `band_occupancy_distance`: half the L1 distance
between two scenarios' band-occupancy distributions, in `[0, 1]`, computed only from
`band_occupancy.buckets_by_required_replicas` and `total_buckets`, both already carried.
Chosen because occupancy is a *distribution over replica counts* rather than a time series,
so it compares across windows of different lengths and sources at different observation
intervals — comparing raw series would make two windows differ merely for carrying
different numbers of buckets. The declared relationship: the smallest occupancy difference
any consumer can **act** on is one replica transition sustained for one actuation, which as
a fraction of a window is the delay percentile over the observation interval over the
window's bucket count. It is **analytic, not fitted**, so establishing it read no scenario of
any set — stronger than the tuning-only rule required, and stated in the artifact so a later
reader does not hunt for fitting evidence that never existed. `check_relationship_is_declared`
refuses a row lacking the relationship, lacking any of the three `awaits_*` fields, or
carrying a value, as **unfinished** rather than provisional.

**What is not complete, deliberately.** CAP-6's freeze. It ships and is exercised and it
refuses every scenario that exists, because provisionality is derived from content and the
discriminability block is mandatory. There is no `profiles/scenarios/` directory and a test
asserts there is none. CAP-6 may not be reported complete on this merge — the artifact says
so under `freeze.cap_6_is_not_complete_on_this_story` and `test_split.py` reads it out of
both the artifact and the rendered document.

**Inherited chores, both discharged.** `test_generate.py`'s `seven suites` assertion now
parses the recipe's actual suite list, checks each named file exists, and derives the
expected word from the count; `test_compile.py`'s Wiring count moved to nine; the Makefile
comment's dated "seven suites until Story 9.9" clause is gone. The count is now graded in
three places and in none of them against a bare word.

**Ledger.** Closed entry 128. Corrected the Alibaba per-entity-floor entry's ownership — it
is **not** 9.8's, which judges no window against the criteria — leaving it unowned. Filed
three new entries: the 9.12 freeze blocker, the numbering mismatch, and one covering three
groups of now-stale sentences inside content-hashed artifacts that this story's frozen
Never-list forbade it from correcting (`generate.py` and the ten fit records' "9.8 has not
run", `criteria.py:341`'s misassignment, and the extraction records' "the
split-assignment story's output"). The cost of each was measured rather than assumed: a
scenario's hashed body carries no criteria hash, so that one would not cascade into the
golden vectors, while re-stamping the fit records needs the 31 GB archive.

**Not done, and why.** No content hash was moved: this story adds no schema or vocabulary
field, so the 49 golden vectors and the hand-written manifest are untouched.
`vocabulary.py`'s false ownership sentence stays ring-fenced to Story 9.13.

## Spec Change Log

## Review Triage Log

One review pass (`blind-hunter`, context-free, over the 15-file diff with this spec
excluded as the claims file) returned **17 findings** plus four smaller items. Every one
was reproduced or refuted against the code before being accepted; **19 were patched**, one
was refuted on its premise and patched anyway because the premise being wrong was itself
invisible in the output, and one was rejected with a reason. Nothing was merged or dropped.

| # | Finding | Verdict | Evidence | Disposition |
|---|---|---|---|---|
| F1 | `README.md` still said `check-profiles` "runs all eight suites" — the one surface the three new wiring cases do *not* grade | CONFIRMED | `grep -c "all eight suites" README.md` → 1 after the Makefile said nine | Patched to nine. Not covered by a new assertion: `test_the_readme_documents_the_split` grades the split section, and a count assertion here would be a fourth copy of the number |
| F2 | `band_occupancy_distance` could exceed its published `[0, 1]` bound when the per-band counts did not sum to `total_buckets` | CONFIRMED | two fixtures whose counts summed to 3× their stated total measured **3.0** | Counts-sum check added under `a_scenario_carries_no_band_occupancy`; `test_the_declared_bound_cannot_be_exceeded` pins it |
| F3 | An empty `buckets_by_required_replicas` block returned `{}` silently instead of being refused | CONFIRMED | a scenario with no occupancy at all measured **0.5** against a real vector and was reported UNDECIDABLE | Refused. The case is now a three-way `subTest` covering zero total, empty counts and a sum mismatch |
| F4 | `is_exact_duplicate` called two documents with *no* demand block identical | CONFIRMED | two bare documents raised `exact_duplicate_across_sets` | Absence is no longer evidence; `test_absence_of_a_demand_series_is_not_a_duplicate` asserts both the predicate and the UNDECIDABLE result |
| F5 | `extract.Refusal` escaped `check_pair` under a key this module does not declare | CONFIRMED | an unregistered `trace_key` raised `extract.Refusal` straight through | `reraising_extract_refusals()` re-raises under this module's key, quoting the original; `an_imported_check_refused` added to `REFUSAL_KEYS` and graded |
| F6 | `scenario_schema.Refusal` and `json.JSONDecodeError` left `main()` as tracebacks where every other tool here prints `REFUSED:` and exits 1 | CONFIRMED | `load_vocabulary` raises `missing_required_field`, uncaught | `main()`'s `except` tuple widened to every exception type the imported modules raise, plus `OSError` |
| F7 | `source_disjointness` ignored the tuning set | CONFIRMED, premise partly wrong | reproduced `STATED LIMITATION`; but CAP-6 *scopes* the rule to selection↔held-out, so excluding tuning is correct | The behaviour was right and unstated, which is the actual defect. The result now carries a `scope` field saying which sets it reads and which rule covers tuning; two cases assert it |
| F8 | `ENFORCED` was reported for an empty held-out set — a pass the rule cannot have checked | CONFIRMED | `check_statistic_disjointness([], ...)` → `ENFORCED` | New `ENFORCED_VACUOUSLY` state plus a `scenarios_checked` count; the freeze's own "an empty set is not a frozen set" principle, applied to this rule |
| F9 | Only one trace was ever checked for statistic disjointness, and the others were passed over in silence | CONFIRMED | a `clarknet-http` scenario in held-out produced a clean `ENFORCED` | The result now carries `traces_not_checked`; a scenario of an unbarred source reports `ENFORCED_VACUOUSLY` and names the trace |
| F10 | `edited_after_registration` was declared with a meaning no code path raised | CONFIRMED | no call site matched the published meaning | `verify_registration` now raises it for a missing block and a missing `content_sha256`; two `Registration` cases cover both |
| F11 | The same key was overloaded across three unrelated corpus-integrity conditions and one real leak | CONFIRMED | all four raised `held_out_unit_supplied_fitting_data`, so the matrix could not tell a leak from an unreadable `fits/` directory | New `the_barred_list_cannot_be_read` key for the three integrity failures; the leak keeps the original key alone |
| F12 | The no-invented-threshold check was bypassable: a number nested under an exempt key was skipped with its whole subtree | CONFIRMED — **defeated an acceptance criterion** | `similarity_metric.units.secret_threshold = 0.07` → `check_no_similarity_threshold` returned `[]` | The exemption now covers the scalar only, never the subtree. Graded in **both** directions: a nested threshold fails, and an exempt scalar count still passes |
| F13 | `SPLIT.md` rendered the CAP-6 incompleteness sentence under a `capitalize()`-derived label "Cap 6", so `grep CAP-6` missed the one sentence three other artifacts say must not be lost | CONFIRMED | `grep -n "CAP-6" SPLIT.md` did not reach that line | Labels in the freeze block are written out rather than derived from the key; `test_the_incompleteness_statement_is_greppable_as_cap_6` pins it |
| F14 | The rendered axis table dropped `answer`, `units_available` and `units_needed`, so a null both-halves verdict read like a positive one | CONFIRMED | the table carried prose only | Three columns added with a `cell()` helper that renders `None` as `—`; the case asserts a null answer exists in the artifact *and* that the column exists, so it cannot pass vacuously |
| F15 | `sprint-status.yaml`'s `last_updated` moved **backwards**, `12-22-2026 14:05` → `12-22-2026 12:50` | CONFIRMED | the concurrent session's value was later than mine | Set to `12-22-2026 14:39`, the real clock at the time of the fix |
| F16 | This spec was untracked, and the ledger cited a path not in the repository | FALSE in the end state | the file is staged and committed with the story | Not a code change. Kept as a staging reminder; `git status --short` was read before the commit |
| F17 | `epics.md`'s "Stories 9.1-9.11 need none of AD-29's missing calibration records and can run now" was left stale while the clause next to it was corrected — and Story 9.8 is the story that showed it false | CONFIRMED | 9.6, 9.7 and 9.8 all run and none of them finishes | Rewritten to separate *running* from *finishing*, naming all three |
| S1 | `assign()` was declared, documented, graded here and reachable from **no command line** | CONFIRMED | `grep add_argument split.py` showed no path to it | `--assign` added: it runs every rule over the corpus on disk and reports without freezing. Six `CommandLine` cases, including that it refuses an entirely empty corpus and cannot reach the held-out set unasked. This was the repository's own third pitfall ("computing a value is not publishing it") reproduced inside the story that cites it |
| S2 | `freeze()` and `load_corpus()` carried two copies of the absent-corpus refusal message | CONFIRMED | two string literals to keep in step | Extracted to `require_corpus_root()` |
| S3 | `scenario_schema.refuse_to_pool` indexes `observation_interval_seconds` directly, so a file without one left `assign()` as a `KeyError` | CONFIRMED | reproduced | Pre-checked in `assign()` under `a_scenario_carries_no_observation_interval`, graded |
| S4 | The number-word table in `test_generate.py` stops at eleven | **REJECTED** | deliberate, and it fails loudly with the word it could not spell rather than silently | A table that spans every integer would be a different kind of guess. The twelfth suite's author will see the message and add one word |

**One finding of mine, found before the review and not by it, is recorded here because it is
the most serious of the set.** `check_statistic_disjointness` compared `unit in barred`
directly, and the two numberings are not the same: the barred list is in **provider-day**
numbering (`6..19`, from `generate.TUNING_SUB_RANGE`) while a scenario's
`provenance.split_axis.unit_index` is the schema's UTC `epoch // 86400` (`10360`, `10362`).
Provider day 6 begins at epoch 893973600, which is UTC day 10346. Both call the axis form
`day`. The membership test could therefore never match, and the rule would have reported a
pass it had not performed — this repository's recorded pitfall number one, in the story that
cites it. Fixed by `units_are_commensurable()`, which derives the mismatch from the
registered axis row's `units_available` rather than hard-coding either numbering, and by a
third state: `statistic_disjointness_is_undecidable_the_numberings_differ`. All three
directions are graded, and the mismatch is filed to the ledger as Story 9.14's to close.

### Second pass — the two mandatory layers that were skipped

**The skip itself is the first finding, and it is mine.** This project's pitfall list says a
skipped review pass must be flagged as a named risk in the story's own record. The dispatch
route configures **three** review layers (`blind-hunter`, `edge-case-hunter`,
`verification-gap`); the first pass ran only `blind-hunter`, because the step file I followed
was a second render of the same workflow carrying the one-shot route's single layer. I did not
check the layer list against `manifest.json`, and reported the story as reviewed. The two
outstanding layers were run on 2026-12-22 at the user's direction, before merge. They returned
**24 and 7 findings**; **23 were real**, and they include two that defeat an acceptance
criterion and one that made the freeze's only positive output unobserved. A single-layer review
is not this workflow's review, and the figures below are what the missing two found.

| # | Finding | Layer | Verdict | Evidence | Disposition |
|---|---|---|---|---|---|
| R1 | A negative bucket count can sum to the stated total and still break the published `[0, 1]` bound | edge-case | CONFIRMED | `{"1": -5, "2": 15}` over 10 buckets measured **1.5** against a real vector | A count must be a cardinality: negative, fractional and boolean counts refused. Graded by the pair that broke it |
| R2 | `total_buckets: True` was accepted as a denominator of 1 — `bool` is a subclass of `int` | edge-case | CONFIRMED | reproduced `{1: 1.0}` | Refused explicitly |
| R3 | Two scenarios whose `demand.values` are both `[]` were called an identical series | edge-case | CONFIRMED | `is_exact_duplicate` returned `True` | `[] == []` is the same absence of evidence as `None == None`, one level down. Refused |
| R4 | **`scale` was compared but no test varied it** | verification-gap | CONFIRMED (pre-verified) | dropping the scale term left all nine suites green; `grep -n scale test_split.py` returned nothing | The series is fixed-point, so 1900@1000 and 1900@100 are different demand. Case added that varies scale alone |
| R5 | An **empty** `barred_from_the_held_out_set` in a fit record was accepted, making the rule unfireable while reporting ENFORCED; `min()` on it then raised | edge-case | CONFIRMED | `barred_units_from_fits({"a": {...: []}})` returned `[]` | Refused `the_barred_list_cannot_be_read`. Every fit read some window, so an empty list is an unwritten record |
| R6 | `extract.Refusal` escaped `units_are_commensurable` under a key this module does not declare | edge-case | CONFIRMED | an unregistered trace raised the bare imported type | Wrapped in `reraising_extract_refusals()` |
| R7 | A scenario with no `provenance.trace_key` made `sorted()` raise a TypeError, and before that `None` counted as a **second source** | edge-case | CONFIRMED | reproduced the TypeError | `require_trace_keys` refuses first: an unknown source is not a second source |
| R8 | **No resolved branch existed**: a threshold carrying a value still reported UNDECIDABLE "because it carries no value" | edge-case | CONFIRMED | `state: "resolved", value: 0.1` → `UNDECIDABLE` | Resolved branch written and graded, with the boundary on the refusal side and a new key `near_duplicate_across_sets`. Resolving the threshold is now a data change, not a code change |
| R9 | A corpus file whose top-level value is not an object produced an `AttributeError` traceback where the code promises `REFUSED:` | edge-case | CONFIRMED | reproduced from the CLI | Refused in `load_corpus`; `main`'s except tuple widened to the four exception types a malformed file reaches arithmetic through |
| R10 | **The no-invented-threshold check was still bypassable** — exemption by bare key *name* at any depth | edge-case | CONFIRMED — **defeats an acceptance criterion, second time** | `near_duplicate_threshold.units = 0.05` → `[]` | Exemptions are now keyed by **full path** with `[]` for any index. The first pass fixed the subtree half of this hole; this is the other half |
| R11 | `entities` was exempt and **no value in the artifact sits under it** — a dead escape hatch in the one mechanism that stops a threshold being typed in | verification-gap | CONFIRMED (pre-verified) | removing each key in turn, `entities` alone produced no error | Removed, and `check_no_similarity_threshold` now refuses any exemption that covers nothing |
| R12 | **A frozen set's hash depended on `os.listdir` order** | edge-case | CONFIRMED | the payload was unsorted | Sorted. Renaming a scenario file would have moved a frozen hash without changing one member, making a cited hash read as falsified |
| R13 | **The freeze's success path — its content hash — was observed by no assertion** | verification-gap | CONFIRMED (pre-verified) | replacing it with `sha256(b"")` and `members: 0` left all nine suites OK; every `Freeze` case ends in a refusal | Four cases added: the hash over the members' own content hashes, changed by a swapped member, unchanged by file order, and a non-object member refused |
| R14 | `if same is not True` folded **two different undecidables** into one key, so an unreadable axis row was reported as Story 9.14's registered mismatch | verification-gap | CONFIRMED (pre-verified) | changing it to `is False` left all nine suites green, and an entity-axis source at unit 999 then reported a clean `ENFORCED`; three traces in `vocabulary.json` carry `units_available: null` | Split into `statistic_disjointness_numbering_cannot_be_identified`. A broken input must not hide behind a known gap |
| R15 | `check_tuning_change`'s `fitted_units=None` default silently disabled the narrowing refusal | verification-gap | CONFIRMED (pre-verified) | changing the default to `proposed_units` left the whole gate green | Default removed. The units a fit *read* are a committed fact and there is no safe guess for them |
| R16 | `--assign` and `--freeze` together ran the report and **silently skipped the freeze** | edge-case | CONFIRMED | reproduced | Refused as two commands |
| R17 | `test_profiles.py`'s docstring still said "Fifteen surfaces" after two stories added surfaces | verification-gap | CONFIRMED (pre-verified) | the list it iterates holds more | **Not** fixed by writing "seventeen": "surface" has no defined unit here — a directory of records counts once, a doc/artifact pair twice — so any total is guessable and the last two were wrong. The bare count is **removed** from the docstring and from `AGENTS.md`; a case now asserts the enumeration is complete against the module's own constants and that no bare total comes back |
| R18 | The suite-count assertions use `assertIn` over the whole Makefile, so a second stale count sentence elsewhere would pass | verification-gap | CONFIRMED (pre-verified) | nothing stale today | Tightened in `test_split.py` to check **every** number-word count sentence in the file. "the Python suites" on the `verify` target is a description, not a count, and is excluded by name |
| R19 | `check_tuning_change` is reachable from no command line — its two refusal keys are enforced only by the suite calling it | both layers | CONFIRMED | `grep -rn tuning_change --include=*.py .` reaches only `split.py` and `test_split.py` | **Filed, not fixed.** Unlike `--assign`, this rule has no corpus-shaped input: it compares a *proposed* tuning range against the previous one, which means a command that takes two ranges and a flag. Inventing that CLI with no caller is worse than recording the gap. Ledger entry added, owned by Story 9.12, which is the first story that can change a tuning range |
| R20 | Two keyless scenarios in one pair were treated as one source | edge-case | PARTLY FALSE | `check_pair` already refused them, under `an_imported_check_refused` | The refusal was right and its key was generic. Now caught by `require_trace_keys` under `a_scenario_carries_no_split_axis`, which names the actual problem |
| R21 | Implementation Notes stated 792 tests, 76 of them, and 1,335 / 818 lines | edge-case | CONFIRMED | actual: 834 in `check-profiles`, 117 in this suite, 1,826 / 1,418 lines | Corrected, with the stale figures named so a later story grading against them sees why they moved |
| R22 | The Intent names `generate.barred_units` as reused — **no such function exists** | edge-case | CONFIRMED | the barred list is read from the committed fit records by `barred_units_from_fits` | Corrected, with the reason the records are read rather than a fit re-run |
| R23 | `check_no_similarity_threshold` walks the built artifact and cannot see a literal used in a comparison but never serialized | edge-case | CONFIRMED, by design | the check is over the *artifact*, which is what consumers read | **Scope stated rather than widened.** A code-level literal scan would flag every loop bound in the file. The threshold's absence is additionally held by `check_relationship_is_declared`, which refuses a provisional row carrying any value |
| R24 | The number-word tables stop at twelve / twenty | both layers | REJECTED, again | each fails loudly naming the number it could not spell | A table spanning every integer is a different guess. Unchanged from the first pass's reasoning |

## Design Notes

**Why this story is implementable before 9.14, and what it cannot do.** Story 9.9 landed
ahead of 9.14 because its input is *a validated scenario* and the three accepted golden
vectors are three of those. The same holds here with one difference worth stating: 9.9
needed one scenario, and a split needs *a set of them*. Three vectors across two sources
are enough to exercise every rule — the two `worldcup98` days are a guard-band violation,
the `clarknet-http` vector gives source disjointness, and the 5 s/10 s interval split
gives the pooling refusal — but they are **golden vectors, not a corpus**, and no figure
about the real corpus may be quoted from them.

**The freeze is impossible today and that is the finding, not a failure.** Every scenario
anyone can write carries `provisional: true` awaiting `capacity_ladder` and
`delay_distribution`, because `scenario_schema` derives provisionality from content and the
discriminability block is mandatory. So CAP-6's "each set is frozen by content hash" cannot
complete on this story, and the story should say so in the artifact the way 9.9 said CAP-7
was incomplete, rather than reporting a green freeze over an empty corpus.

**The guard band is strictly greater than the minimum.** `check_axis_pair` refuses when
`separation <= bands`, so with `minimum_guard_bands_for_a_temporal_axis: 2` the first
admissible pair is `i` and `i+3`. That is why `could_supply_both_halves` computes
`needed = bands + 2`. Do not paraphrase this as "at least two days apart"; days 10360 and
10362 are two apart and are refused.

**Why the near-duplicate rule needs a relationship and not just a source.** This epic
already carries the worked example: Story 9.2 named a measured statistic for the volatility
parameter and that was *not* enough, because the measurement disagreed with the figure it
was meant to check and could not explain the disagreement — the epic's own constraint reads
"a named source that is itself disputed does not satisfy the no-invented-numbers rule."
Story 9.7 discharged it by identifying the pilot's *convention* and showing all four figures
reproduce under it. Decision B applies the same bar one step earlier: a similarity metric
whose threshold merely points at a statistic has not shown that the statistic bounds the
metric at all. So the relationship is declared first, the threshold stays unset, and
resolving it later is a measurement rather than a choice. Two consequences follow — only the
exact-duplicate rule bites today, and Story 9.12 cannot freeze while the row is unresolved,
which is why the blocker is filed where 9.12 will read it.

**Alibaba is recorded, not enforced, and not refused.** Its 43,200 s span is shorter than
two guard bands of one diurnal period, so no temporal axis exists for it at all — the
arithmetic rules one out. Its entity axis gives disjointness on the entity and on nothing
else. Refusing the source would remove the only second source source-disjointness has, so
the rule attaches `entity_axis_limitation` verbatim and claims nothing more.

## Verification

**Commands:**
- `cd Benchmark && make verify` — expected: passes, with `check-profiles` running nine suites
- `cd Benchmark/profiles && python3 split.py --check` — expected: hash recomputes, `SPLIT.md`
  matches the re-render
- `cd Benchmark/profiles && python3 split.py --freeze held-out --held-out` — expected:
  **refuses**, naming the capacity ladder and Story 9.14; exit non-zero
- `cd Benchmark/profiles && python3 split.py --freeze held-out` — expected: **refuses**
  `held_out_not_requested_by_name`; exit non-zero
- `cd Benchmark/profiles && python3 split.py --assign` — expected: **refuses**
  `no_corpus_to_freeze`; exit non-zero
- `cd Benchmark && make test-race` — not required: no Go code changes

**Result, 2026-12-22.** `make verify` exits **0**. `check-profiles` runs nine suites for
**807** tests, `test_split.py` contributing **91** with no skips. Every CLI refusal above
reproduced at exit 1 with the key quoted. The library paths were additionally exercised by
hand against a three-set corpus written into the scratchpad from the accepted vectors:
`--assign --held-out` reported `ENFORCED_VACUOUSLY` for statistic disjointness (held-out
held a `clarknet-http` window, which no fit record bars), `STATED LIMITATION` for source
disjointness, `NOT APPLICABLE` for the cross-source axis pair and `UNDECIDABLE` at distance
`0.375` for the near-duplicate rule; placing both committed WorldCup vectors in one set
refused `guard_band_violated`, naming the two-unit separation against a band that is
strictly greater than two. No scenario file was written, and none is writable.
