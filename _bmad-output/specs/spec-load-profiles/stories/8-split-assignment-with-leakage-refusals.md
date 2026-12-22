---
title: 'Split assignment with leakage refusals'
type: 'feature'
created: '2026-12-22'
status: 'ready-for-dev' # draft | ready-for-dev | in-progress | in-review | done
baseline_commit: '7189339b1010fccd8b05088f907b7bc63cea0e04'
route: 'dispatch'
review_loop_iteration: 0
context: []
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** Nothing assigns a window to the tuning, selection or held-out set, so the four leakage properties CAP-6 names — temporal, event-structure, statistic and source disjointness — are declared in `vocabulary.json` and enforced nowhere. Story 9.7 fitted every shape parameter over fourteen WorldCup days and recorded them as permanently barred from the held-out set, but no tool reads that bar; a held-out figure reported today would be a fit statistic wearing another name.

**Approach:** A split-assignment tool, `profiles/split.py`, that assigns *axis units* to the three sets and refuses any assignment breaking a declared disjointness rule, registering `split.json` plus a generated `SPLIT.md` under one content hash — the declaration-plus-refusing-tool shape `vocabulary.py` and `criteria.py` already hold. The axis-pair rule is **reused** from `extract.check_axis_pair`, not restated; the barred units are **read** from the committed fit records, not re-derived.

## Boundaries & Constraints

**Always:**
- **This story writes no frozen set, and that is its scoped outcome, not a shortfall.** Story 9.14 is blocked on AD-29 step 4 (the capacity ladder), so `profiles/scenarios/` holds nothing and no scenario file is writable by anyone. The tool therefore assigns over Story 9.6's committed candidate records — whose unit is the axis unit, which is also the unit the barred list is expressed in — and **demonstrates** the scenario-file path refusing an empty corpus against the shipped validator, exactly as 9.6 and 9.7 demonstrated the band-table wall. The freeze stays Story 9.12's.
- **The three rules 9.7 bound this story to are enforced from the committed list, by key:** the tuning set may be WIDENED only before held-out allocation; every unit that supplied fitting data is PERMANENTLY barred from the held-out set, and from the selection set wherever the same statistic is re-used; NARROWING the tuning set invalidates every fitted range. Read them from `fits/*.json` `tuning_sub_range.rules_that_bind_the_split_story`, and read the barred units from `barred_from_the_held_out_set`. Re-deriving which units were read is the failure the carried list exists to prevent.
- **The axis-pair checker is imported, never rewritten.** `extract.check_axis_pair(vocabulary, axis_row, unit_a, unit_b)` already encodes the guard band, the `windows_share_an_axis_unit` refusal and the entity-axis exemption. It takes the **vocabulary's** axis row (key `axis`), *not* the extraction record's axis block (key `form`) — pass `extract.axis_row(vocabulary, trace_key)`.
- **Alibaba's temporal disjointness is recorded as a stated limitation, never enforced.** `vocabulary.json`'s `split_axis.entity_axis_limitation` is the binding text; the entity axis makes two windows disjoint on the entity and on no other. Refusing the source instead would drop the only second source the held-out set's source disjointness has.
- **Source disjointness holds where more than one source qualifies, and degrades to a stated limitation where it does not.** Which sources qualify is read from the committed records, not assumed.
- **Statistic disjointness is the one to test adversarially.** `criteria.json`'s `ranking.normalisation_rule` already names the breach: pool-relative normalisation "becomes a statistic-disjointness breach the moment a held-out window joins the pool". Assert that declared bounds, not pool bounds, decide a held-out window's coordinates.
- **Provisionality is derived, never read from the carried list.** A set containing a scenario whose derived unresolved-record set is non-empty cannot be frozen. `scenario-schema.json`'s `provisionality.a_later_tool_must_not_read_the_carried_list` is the binding rule; use `scenario_schema.derive_dependencies`.
- **The held-out set is requested explicitly by name and is never produced by default** (CAP-6).
- **The near-duplicate threshold is declared PROVISIONAL, not fitted and not invented** (decided 2026-12-22). No committed record states how near two series may be across sets, so the declaration follows `criteria.py`'s threshold model: it names the record, the field and the statistic it awaits, carries **no value**, and every cross-set near-duplicate comparison therefore resolves `UNDECIDABLE` — the same state six of the seven registered criteria already carry. The comparison is declared over the **series**, not over seeds or content hashes, because two draws from different seeds and two windows from different days can both be statistically near-identical while their bytes differ; that declaration stands even though nothing resolves it yet. A numeric threshold written into this tool fails the gate, exactly as it does in `vocabulary.py`. Fitting it to the tuning sub-range was considered and rejected: it would spend more of the one barred sub-range and add a fitted figure Story 9.12's freeze would have to re-derive.
- **This story judges no window, so the Alibaba per-entity floor obligation is re-pointed to Story 9.14, to be discharged BEFORE it admits any Alibaba window** (decided 2026-12-22). `deferred-work.md` currently assigns the per-entity re-resolution of `minimum_traffic_source_relative` to "Story 9.8 or whichever story first judges an Alibaba window". Assignment is not admission: this tool places units in sets and applies no traffic floor. Amend the entry to name **Story 9.14 specifically, as a precondition of emission**, not as an option shared with 9.12 — 9.14 is the first story that admits an Alibaba window, so letting the obligation drift to 9.12 would mean a window was admitted against the all-entity aggregate and only re-checked at the freeze, which is the wrong order. The amended entry must say the re-resolution blocks emission. Doing the re-resolution here was rejected because it would add a dependency on the 31 GB archive to a story that otherwise runs on a bare checkout, which is the property keeping `check-profiles` runnable in the gate.
- **Axis-level disjointness is what this story enforces; series-level near-duplicate detection is a different check with a different owner, and the two are never conflated** (decided 2026-12-22). *Axis-level* — shared unit, guard band, entity-axis exemption, barred units — is decidable today from the committed records alone, because an axis unit is an identifier and the records carry it. *Series-level* — two windows or two synthetic draws that are statistically near-identical despite different units, seeds and bytes — requires the demand series of actual scenario files, which do not exist and are not writable. `split.json` must therefore carry the two as **separate, separately-stated** rules: the axis-level one `ENFORCED`, the series-level one `UNDECIDABLE`, each naming what it decides from. A single merged "near-duplicate" rule reporting one state would let the enforced half vouch for the unowned half.
- **The series-level check is assigned to Story 9.12, and the final freeze is refused while it is UNDECIDABLE.** 9.12 is the only story that necessarily holds all three sets at once, which is what a cross-set series comparison needs, and it is already scoped as a reclassification-reselection-revalidation pass over real scenarios. `split.py` declares the gate — `a_set_cannot_be_frozen_while_the_series_level_duplicate_check_is_undecidable` — so the block is enforceable from this story's registered artifact rather than resting on 9.12 remembering it. Record the assignment in `deferred-work.md` **and** in `epic-9-context.md`, per the epic's rule that a directing artifact must carry a forward assignment rather than a ledger alone.
- **An unrecognised axis form fails closed.** `extract.check_axis_pair` branches `if not is_temporal_axis(form)` and `is_temporal_axis` returns true only for `day` and `day_file`, so **any** other string — a typo, a future form, `none` — takes the non-temporal branch, is admitted with no guard band, and is labelled with `entity_axis_limitation`, which for an unknown form is a false claim. `split.py` must resolve the form against the vocabulary's closed set (`day`, `day_file`, `entity`, `none`) **before** delegating, and refuse an unrecognised one with its own key. Do not fix this inside `extract.py`: it is Story 9.6's registered deliverable and no entry assigns it here. File the fail-open as its own `deferred-work.md` entry naming `extract.py:1452` so the wrap is recorded as a guard and not mistaken for a repair.
- **Story 9.9 merged on 2026-12-22 and this spec is reconciled against it**, not against the base it was drafted on. Four consequences: `check-profiles` already runs **eight** suites, so `test_split.py` is the **ninth**; `COMMITTED_TOOLS` already carries seven names including `compile.py`, so add only `split.py`; `test_profiles.py`'s golden sweep is **already unfiltered** — 9.9 widened it to every file with no suffix filter, so no widening task remains; and the autoscaler surface count stands at **fifteen**, going to **seventeen** with `SPLIT.md` and `split.json`.
- **This story owns deferred-work entry 128**, which assigns it to whoever adds the ninth suite. `test_generate.py:1662` asserts the Makefile contains the literal string `seven suites`; Story 9.9 kept that true by making the Makefile comment carry both counts, so the assertion now matches whatever the number becomes and the ninth suite would land with its wiring check already toothless. Fix it as the entry directs: make the assertion read the recipe's **actual suite list** rather than a word in prose, then drop the dated history clause from `Benchmark/Makefile:186`. Editing `test_generate.py` — Story 9.7's deliverable — is authorised **only** by this explicit assignment; nothing else in that file may change.
- Refusals raise a `Refusal` with keys from this tool's own set. Never extend `scenario_schema.REFUSAL_KEYS` or `extract.REFUSAL_KEYS` — both are held to symmetry tests against their own documents.
- Follow the registration house pattern: `SCHEMA_VERSION`, `ARTIFACT`, `DOCUMENT`, `GENERATED_BANNER`, one content hash over the artifact with the `registration` block removed. `SPLIT.md` is generated — regenerate it, never edit it.
- Benchmark-facing surfaces name no autoscaler.
- **The concurrency hazard is gone: 9.9 has merged.** The branch was updated to `development` before this spec was reconciled, so the six formerly-shared regions are now ordinary edits against a settled base.

**Never:**
- Edit `vocabulary.json`, `criteria.json` or `scenario-schema.json`, or any committed record under `characterization/`, `extraction/` or `fits/`. All are content-hashed and registered; a change there is a human decision.
- Write a scenario file, or create `profiles/scenarios/`. This story commits no corpus.
- Invent a near-duplicate threshold, a guard-band width or a diversity bound. Read a record or declare the threshold provisional.
- Re-derive which axis units supplied fitting data, or widen the tuning set.
- Freeze anything. No set hash is registered as final by this story.
- Re-run `extract.py` or `generate.py`, or regenerate `EXTRACTION.md` / `FITS.md`.
- Modify `extract.py`, `generate.py` or `compile.py`. The **one** authorised exception in `test_generate.py` is the `seven suites` assertion that entry 128 assigns here; everything else in that file stays as Story 9.7 left it.
- Claim a series-level duplicate check, or let the axis-level rule report a state on its behalf.
- Report CAP-6 as complete. This story enforces the axis-level half and declares the rest; the freeze is 9.12's and is blocked.
- Touch the main checkout or the sibling `scenario-to-profile-compiler` worktree.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| Barred unit into held-out | `worldcup98` unit 12, which `fits/*.json` bars | Refused | `unit_is_barred_from_the_held_out_set`, naming the fit record it is barred by |
| Guard band violated | Two `worldcup98` units 2 apart, minimum is "more than 2" | Refused by the imported checker | `guard_band_violated`, raised by `extract.check_axis_pair` |
| Admissible temporal pair | `worldcup98` units `i` and `i+3` | Admitted, separation recorded | N/A |
| Same unit, two sets | One unit assigned to tuning and to held-out | Refused | `windows_share_an_axis_unit` |
| Entity axis | Two distinct `alibaba-microservices-v2021` entities | Admitted, carrying the stated limitation; **no temporal claim** | N/A |
| Held-out not named | A run that does not request held-out by name | No held-out set produced | N/A |
| Widen after allocation | Tuning widened once a held-out set exists | Refused | `tuning_set_widened_after_held_out_allocation` |
| Narrow the tuning set | Any unit removed from the fitted sub-range | Refused | `narrowing_the_tuning_set_invalidates_every_fitted_range` |
| Freeze a provisional member | A set whose derived unresolved-record set is non-empty | Refused | `a_provisional_scenario_cannot_be_frozen` |
| Empty corpus | `profiles/scenarios/` absent, freeze requested | Refused, demonstrating the gate | `no_scenario_file_exists_to_assign` |
| Source disjointness unavailable | Only one source qualifies | Stated limitation recorded, not refused | N/A |
| Unrecognised axis form | An axis row carrying a form outside `day`/`day_file`/`entity`/`none` | Refused **before** `check_axis_pair` is called — never admitted as non-temporal | `axis_form_is_not_in_the_declared_closed_set`, naming the form and the four declared ones |
| Axis form `none` | A source whose registered form is `none` | Refused; no window is drawn on it at all | `source_has_no_declared_split_axis` |
| Series-level duplicate asked for | Two scenarios offered for series comparison | Returns `UNDECIDABLE` naming the awaited record and Story 9.12 as owner — never a pass | N/A |
| Freeze while undecidable | A freeze requested with the series-level check unresolved | Refused | `a_set_cannot_be_frozen_while_the_series_level_duplicate_check_is_undecidable` |

</frozen-after-approval>

## Code Map

- `Benchmark/profiles/extract.py:1436` -- `check_axis_pair(vocabulary, axis, unit_a, unit_b)`: the guard band, the shared-unit refusal and the entity exemption. Its own comment hands enforcement to this story. **Import it.** Also `axis_row()` (`:586`), `minimum_guard_bands()` (`:601`), `is_temporal_axis()` (`:605`), `load_vocabulary()`, `load_records()`. Do not modify this file. **`:1452` is the fail-open:** `if not is_temporal_axis(form)` admits every form that is not `day`/`day_file` with no guard band and attaches `entity_axis_limitation` to it. Guard the form upstream in `split.py`; file the underlying weakness to the ledger.
- `Benchmark/profiles/fits/*.json` -- `barred_from_the_held_out_set` (units 6..19 of `worldcup98`) and `tuning_sub_range.rules_that_bind_the_split_story` (the three rules, by `rule`/`why` pair). Read, never re-derive. Eight of ten records are `generatable`; `saturation` and `mixed-real` are declared gaps.
- `Benchmark/profiles/extraction/*.json` -- `candidates[]` with `axis_unit.{form,index,label}`, `verdict`, `window.first_bucket`; and the `axis` block carrying `temporal_disjointness`, `units_available` and `could_supply_a_tuning_and_a_held_out_unit`. 184 candidates for `worldcup98`, 1,303 entities for Alibaba. **Note the key mismatch:** this block uses `form`, the vocabulary row uses `axis`.
- `Benchmark/profiles/vocabulary.json` -- `split_axis.per_trace` (the four axis rows), `entity_axis_limitation`, `guard_band`, `minimum_guard_bands_for_a_temporal_axis`, `diurnal_period_seconds`. Read-only, content-hashed.
- `Benchmark/profiles/criteria.json` -- `ranking.normalisation_rule` (the statistic-disjointness breach, quoted above) and `ranking.diversity_is_a_property_of_the_set`. Read-only.
- `Benchmark/profiles/criteria.py:221` -- `threshold(...)` and `THRESHOLD_STATES` (`resolved` / `provisional` / `lower_bound_only`): the provisional-threshold model the near-duplicate declaration follows, per the frozen decision.
- `Benchmark/profiles/scenario_schema.py` -- `Refusal`, `canonical`, `sha256_of`, `load_json`, `derive_dependencies` (`:1881`), `validate`. Import; never write a second validator.
- `Benchmark/profiles/criteria.py:42-62` / `vocabulary.py` -- the registration house pattern: `SCHEMA_VERSION`, `ARTIFACT`, `DOCUMENT`, `GENERATED_BANNER`, hash over the artifact minus `registration`.
- `Benchmark/Makefile` `check-profiles` -- eight suites today; append the ninth, keeping the `python3` guard joined with `; \`. **`:186`** carries the dated dual-count clause ("eight suites -- seven suites until Story 9.9 added...") that entry 128 says to drop once the assertion reads the list.
- `Benchmark/profiles/test_generate.py:1655-1664` -- `Wiring.test_the_makefile_runs_this_suite`, asserting the literal `"seven suites"`. Entry 128's assigned fix: assert the recipe's actual suite list instead. This is the only authorised edit to this file.
- `Benchmark/profiles/test_profiles.py:25-34` -- the autoscaler surface docstring, "Fifteen surfaces", and the list that must gain `SPLIT.md` and `split.json` (→ seventeen). The `golden/` sweep at `:795` is **already unfiltered** — 9.9 widened it to every file; leave it alone.
- `Benchmark/profiles/test_scenario_schema.py:65-66` -- `COMMITTED_TOOLS`, now seven names through `compile.py`. Add `split.py` only.
- `Benchmark/profiles/compile.py` -- Story 9.9's merged tool and the nearest precedent for a tool defining its **own** refusal-key set rather than extending the schema's. Read for the pattern; do not modify.

## Tasks & Acceptance

**Execution:**
- [ ] `Benchmark/profiles/split.py` -- the declaration and the assignment tool: the four disjointness rules, the three rules read from the fit records, the barred-unit enforcement, the held-out-by-name rule, and the registration of `split.json` + `SPLIT.md` under one hash -- the story's deliverable.
- [ ] `Benchmark/profiles/split.json` + `Benchmark/profiles/SPLIT.md` -- the registered artifact and its generated document, committed.
- [ ] `Benchmark/profiles/test_split.py` -- grade the matrix: every refusal by key; the admitted **and** refused axis pairs with the first admissible separation pinned; the entity case asserted to carry no temporal claim; that every declared field path resolves in a committed fit and extraction record; that the barred list is read rather than re-derived (assert a case where re-deriving would differ); the statistic-disjointness adversarial case; the no-numeric-threshold check over the near-duplicate declaration, as `test_vocabulary.py` holds `vocabulary.py`; and `SPLIT.md` equal to what the tool re-renders, plus one figure tied back to its source record.
- [ ] `Benchmark/Makefile` -- add `test_split.py` as the **ninth** suite, extending the description and skip notice, and drop the dated dual-count clause at `:186` once the assertion below reads the list -- entry 128's second half.
- [ ] `Benchmark/profiles/test_generate.py` -- replace the literal `"seven suites"` assertion at `:1662` with one that reads the recipe's actual suite list -- entry 128's first half, and the only authorised edit to Story 9.7's file.
- [ ] `Benchmark/profiles/README.md` -- document the split, its refusals, the stated limitations, and that no set is frozen here.
- [ ] `Benchmark/profiles/test_profiles.py` -- add `SPLIT.md` and `split.json` to the autoscaler-free surface list and change the stated count from fifteen to seventeen. The `golden/` sweep is already unfiltered; leave it.
- [ ] `Benchmark/profiles/test_scenario_schema.py` -- add `split.py` to `COMMITTED_TOOLS`.
- [ ] `_bmad-output/implementation-artifacts/deferred-work.md` -- three edits: amend the Alibaba per-entity floor entry to name **Story 9.14 as a precondition of emission** and drop Story 9.8; mark entry 128 resolved by this story; append one new entry for `extract.py:1452`'s unrecognised-axis-form fail-open and one assigning the **series-level** duplicate check to Story 9.12.
- [ ] `_bmad-output/implementation-artifacts/epic-9-context.md` -- record under Cross-Story Dependencies that 9.8 enforces axis-level disjointness only, that the series-level check is Story 9.12's, and that the Alibaba floor blocks 9.14's emission -- the directing artifact must carry a forward assignment, not the ledger alone.
- [ ] `_bmad-output/implementation-artifacts/sprint-status.yaml` -- set `9-8-...` to `in-progress`, then `review`. Edit only that line.

**Acceptance Criteria:**
- Given `fits/burst.json` bars units 6..19, when unit 12 is assigned to held-out, then the call refuses naming the fit record, and the suite asserts the bar came from the committed list rather than from a re-derivation.
- Given a temporal axis with a minimum of 2 guard bands, when units `i` and `i+3` are offered, then they are admitted and `i`/`i+2` are refused — the first admissible separation is pinned, not merely exercised.
- Given two distinct Alibaba entities, when paired, then the result is admitted **and** carries `entity_axis_limitation` verbatim, and the suite asserts no temporal-disjointness claim is made.
- Given a run that does not name the held-out set, when it completes, then no held-out set exists in the output.
- Given `make verify` from `Benchmark/` on a checkout with no `Datasets/` archive, when run, then `check-profiles` runs nine suites and passes.
- Given the near-duplicate declaration, when read out of the committed `split.json` **and** the rendered `SPLIT.md`, then it names the record, field and statistic it awaits, carries no value, and reports `UNDECIDABLE`; and a numeric threshold introduced anywhere in the declaration fails the suite.
- Given `deferred-work.md`'s Alibaba per-entity floor entry, when read after this story, then it names Story 9.14 as the owner and states the re-resolution blocks emission, and no longer offers Story 9.8 or 9.12 as alternatives.
- Given an axis row carrying a form outside the vocabulary's closed set, when a pair is checked, then `split.py` refuses before `extract.check_axis_pair` is reached -- asserted by a case that would otherwise be admitted with no guard band, so the test fails if the guard is removed.
- Given `split.json` and `SPLIT.md`, when the two disjointness rules are read out of each, then the axis-level rule reports `ENFORCED` and the series-level rule reports `UNDECIDABLE` naming Story 9.12, as two separate rules -- a single merged rule fails the suite.
- Given a freeze requested while the series-level check is `UNDECIDABLE`, when run, then it is refused by key.
- Given `Benchmark/Makefile`, when `test_generate.py` runs, then its wiring case asserts the recipe's actual suite list and passes with nine suites, and the dated dual-count clause is gone from `:186`.
- Given `python3` is absent, when `check-profiles` runs, then it prints the skip notice and exits 0.

## Implementation Notes

## Spec Change Log

## Review Triage Log

## Design Notes

**Why axis units and not scenario files.** The barred list 9.7 committed is expressed in axis units (`worldcup98` 6..19), and the candidate records are keyed the same way. Assigning units is therefore the operation the committed evidence actually supports today, and it is the same operation 9.12 re-runs once scenarios exist — a scenario inherits its set from the unit it was cut from, which is why the schema makes the set a property of the path. Building the tool over units now means 9.14 files survivors into directories the split already decided, rather than the split being invented after the files exist.

**Why the two duplicate rules are stated separately.** An axis unit is an identifier the committed records already carry, so axis-level disjointness is decidable on a bare checkout today. A series comparison needs the demand series of real scenario files, which 9.14 cannot yet write. Merging the two into one "near-duplicate" rule would let the half that is enforced report a state on behalf of the half that is not — the precise shape of the failure this epic has already hit twice, where a declared path resolved in no record and a refusal for the unknown case was mistaken for a test of the known one. Two rules, two states, two owners.

**Why the empty-corpus refusal is demonstrated rather than asserted.** Stories 9.6 and 9.7 both hit a wall they could not pass and both proved it against the shipped validator rather than claiming it in prose. The same discipline applies here: `no_scenario_file_exists_to_assign` is raised by running the real path, so when 9.14 lands the gate becomes a re-run and not a rewrite.

## Verification

**Commands:**
- `cd Benchmark && make check-profiles` -- expected: nine suites pass; with `python3` absent, the skip notice and exit 0.
- `cd Benchmark && make verify` -- expected: the full gate green from a cold checkout with no archive.
- `cd Benchmark/profiles && python3 split.py --render && git diff --exit-code SPLIT.md split.json` -- expected: no difference; the document and artifact are generated, not edited.
