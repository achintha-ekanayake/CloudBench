---
story_id: '4d'
spec: spec-calibration-records
title: Calibration sweep and rung separation evidence
type: 'feature'
created: '2026-12-26'
status: 'done'
route: 'dispatch'
baseline_commit: 'f028631b5aa13313f1ad233f5904e61bc71c0dbd'
review_loop_iteration: 0
context: []
---

# Story 10.4d — Calibration sweep and rung separation evidence

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** The magnitude axis a detection ladder is graded on does not exist. Rung
magnitudes live only as offered-req/s literals in shell (`run-instability-ladder.sh:56-57`,
`A_MAGNITUDES="20 40 80"`), no function converts a delivered effect into MME units
although `WITNESS.md:17` declares that axis implemented, `calibration-run` is in no
`RUN_CLASSES` tuple, and the `regime-diagnostic` marker that bars 24 Phase 2a runs from
every clean statistic exists only as a code constant — `records.json`, `RECORDS.md` and
`validation-plan.json` carry zero occurrences of it, so a reader of the registered plan
concludes only instability cases are barred.

**Approach:** Ship the declarations, not the sweep. Add `calibration-run` as a fourth run
class through every consumer that would silently miss it, register the marker bar, declare
the rung targets at nominally 1x/3x/9x MME with assignment by calibrated nominal target and
the adjacent-overlap refusal, and implement the MME-unit magnitude axis as a called
function. All of it graded on a checkout with no cluster.

## Decisions (human, 2026-12-26)

- **D1 — The full spec is kept** over the 1,600-token proposal; the context-rot risk is
  accepted knowingly.
- **D2 — The bar is declared in `validation_plan.py` only**, and that hash change is
  authorised. `records.json` stays untouched. The superseded hash `b080e05fda96` **and what
  it applied to** (10.4b's Phase 2a campaign) are preserved in the artifact, so every
  document citing it stays resolvable rather than silently orphaned.
- **D3 — Record A11, A16, and A10's *implemented* scope only.** Each is verified against the
  code before it is written down. A12–A15 are recorded as **explicitly pending** wherever
  implementation or methodological ratification is incomplete. Proposed work is never
  recorded as completed.
- **D4 — The adjacent-rung overlap refusal is declared and implemented against synthetic
  intervals.** The real HL interval estimator is deferred as a **named prerequisite of the
  live sweep**. With no estimator available, rung separation is **`UNDECIDABLE` and
  acceptance is blocked** — never `ADMITTED` by default. No estimator is adopted whose
  dependence assumptions have not been validated.

## Boundaries & Constraints

**Always:**
- Every rung figure inherits MME's `provisional` and `provisional_reason` fields verbatim
  (`witness.py:234`). A rung is published as provisional for the same reason MME is.
- Import, never restate. The class tuple, the markers, the corpus map and the MME terms have
  exactly one definition each; a second copy is the defect this story is fixing.
- The axis reads no threshold. `test_witness.py:341`'s source-text ban extends to any new
  module.
- A new refusal key is declared in the owning module's `REFUSAL_KEYS` and raised by some
  case — both directions are asserted by the suites' `tearDownModule`.
- Regenerate `RECORDS.md`, `VALIDATION-PLAN.md` and `WITNESS.md` from their tools; never
  edit them.

**Never:**
- No live runs, no sweep, no response curve, no floor value. Deferred by user decision
  2026-12-26 (ledger entry 142) until measurement trustworthiness is established via Phase
  2b or another justified investigation. **AC-4 is therefore unmet and this story does not
  close 10.4d** — say so in the artifact rather than reading a green `make verify` as
  completion.
- Do not finalise MME, re-derive S(R), or resolve the regime question.
- Do not move the pinned historical counts (`test_validation_plan.py:944-951`:
  `LADDER_RETAINED=56`, `LADDER_COUNTED=32`) or any threshold file.
- Do not record an amendment whose work has not shipped (D3), and do not let an absent
  estimator read as a separated rung (D4).

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|---|---|---|---|
| Fourth class routes | run declares `calibration-run` | `run_corpus` → `CORPUS_CALIBRATION` | — |
| Marker beats class | `calibration-run,regime-diagnostic` | diagnostic corpus — marker tested first | — |
| Two classes | `calibration-run,validation-run` | refused | `a_run_declares_more_than_one_class` |
| Axis in MME units | HL shift + runtime | shift ÷ MME, carrying `provisional` | — |
| Adjacent rungs overlap | two rung intervals that intersect | ladder refused as ungraded | new refusal key |
| No estimator available | rung pair, no interval method | `UNDECIDABLE`, acceptance blocked | never `ADMITTED` |
| Rung from provisional MME | any rung target | value **with** provisional reason attached | — |
| Go reads fourth class | conditions with `calibration-run` | Go and Python agree on the class list | cross-language test fails |
| Superseded hash cited | a document quoting `b080e05fda96` | resolves to the preserved record of what it covered | — |

</frozen-after-approval>

## Code Map

- `calibration/records.py:1701` `RUN_CLASSES`; `:1725` `RUN_MARKERS` (already holds
  `regime-diagnostic`, with a load-bearing comment at `:1703-1724`); `:1728/1734/1757`
  `run_classes`/`run_markers`/`run_corpus`; `:1748-1754` corpus constants.
- **The two sites that KeyError on a fourth class, verified:** `records.py:1779-1781`, the
  terminal `{class: corpus}` dict — needs `CORPUS_CALIBRATION`; and `:1974-1976`
  `_corpus_index`'s explicit 7-corpus tuple, which raises at `:1991`.
- **Raw-conditions bypasses of `run_corpus`:** `records.py:1112` (baseline-pair discovery)
  and `:1369` (`discover_tuning_runs`).
- `calibration/validation_plan.py:277` `separation_of_run_classes()` — hardcoded 3-element
  `classes` list, second copy of the tuple; `:295` `post_observation_amendments()` (A1–A9);
  `:380` `build()`; `:391` registers; `:470-472` renders. Hash today: `b080e05fda96`.
- `calibration/witness.py:108` `hl_shift` (the witness), `:234` `mme(runtime)` → carries
  `MME`, `provisional`, `provisional_reason`. **Nothing divides the two: the axis has no
  function** despite `WITNESS.md:17`. `:54-55` `PRE_SAMPLES=100`, `DURING_SAMPLES=15` —
  relevant to A13's `n_eff ≥ 20`, which is therefore *not* implemented (D3).
- `internal/warmjudge/evidence.go:73` — hardcoded Go mirror of the tuple, doc comment at
  `:62-65`, pinned by `evidence_test.go:500-504`. **No test holds it to Python's tuple**,
  unlike the histogram boundaries' `HistogramBucketsAgreeAcrossEveryRuntime`.
- `test_validation_plan.py:1068` `test_no_consumer_classifies_a_corpus_on_its_own` — scans
  consumers for the literal `validation-run`; a fourth class needs an analogous rule.
- Reuse: `regime.py:324` `separates(groups, field)` is an existing numeric range
  non-overlap primitive. `criteria.py`'s `INVALID > REFUSED > UNDECIDABLE > ADMITTED`
  precedence is the house vocabulary D4's state joins. Do not change
  `report_validation.py:63-80` (its no-else fallthrough is already correct once `run_corpus`
  stops raising).

## Tasks & Acceptance

**Execution:**
- [x] `calibration/records.py` -- add `CORPUS_CALIBRATION` and `calibration-run`; fix the
      terminal map and `_corpus_index`'s tuple; audit `:1112` and `:1369` -- these two sites
      raise rather than mis-route, so they fail loudly but they do fail.
- [x] `calibration/validation_plan.py` -- import the class tuple and markers from `records`
      instead of restating them; state the `regime-diagnostic` bar; preserve the superseded
      hash and its scope per D2; declare the sweep in `campaign_size` as explicitly not run.
- [x] `calibration/validation_plan.py` -- amendments per D3: add A11 and A16, add A10 at its
      implemented scope, and record A12–A15 as pending with what each still awaits. Verify
      each against the code first -- A13 is contradicted by `DURING_SAMPLES=15`.
- [x] `calibration/witness.py` (or a new `rungs.py`) -- implement the MME-unit axis as a
      called function; declare the three rung targets, assignment by calibrated nominal
      target, and the retry limits. *(Axis in `witness.py`, beside the two terms it divides;
      the rung declarations in a new `rungs.py` that calls it.)*
- [x] same module -- the adjacent-overlap refusal plus D4's `UNDECIDABLE` state: an absent
      estimator blocks acceptance and is never `ADMITTED`.
- [x] `internal/warmjudge/evidence.go` -- add the fourth class and update the doc comment.
- [x] `calibration/test_records.py`, `test_validation_plan.py`, `test_witness.py` -- grade
      the matrix; add the cross-language agreement test; extend `:1068`'s consumer scan.
      *(Plus a new `test_rungs.py` for the new module.)*
- [x] `Benchmark/Makefile` -- wire any new suite into `check-calibration`, guard joined
      with `; \`. *(`test_rungs.py` as a suite and `rungs.py` as a regenerate-or-refuse
      gate; the guard was not touched.)*
- [x] `calibration/WITNESS.md` -- correct the `magnitude axis | implemented` row, which
      overstates what shipped, and the `calibration-run | blocked, by choice` row.
- [x] `AGENTS.md` -- add the witness/rung entry; `witness.py` is the only declaration tool
      with no entry (zero mentions today).

**Acceptance Criteria:**
- Given a synthetic run declaring `calibration-run`, when any consumer counts runs, then it
  reaches neither the clean arm, the band fit, nor a published baseline — asserted per
  consumer, not once centrally.
- Given the fourth class exists in Python, when the Go enumeration still lists three, then a
  suite fails naming both sites.
- Given a rung target is read, when it is published, then MME's provisional reason travels
  with it, and a case where the reason is dropped fails.
- Given no interval estimator is available, when rung separation is evaluated, then the
  result is `UNDECIDABLE` and acceptance is blocked; a case asserting `ADMITTED` on an
  absent estimator fails.
- Given an amendment is recorded, when its claim is checked against the code, then it is
  true of the implementation; a case recording A13 as implemented fails.
- Given this story's artifact is read, when AC-4 is looked up, then it is reported unmet
  with the sweep's named prerequisite, and no figure claims a separated rung.

## Implementation Notes

**AC-4 is UNMET and this story does not close 10.4d.** No calibration sweep was
run, no live run of any kind was taken, and nothing on the magnitude axis has
been measured. `rungs.json` / `RUNGS.md` report that in those words, with the
sweep's named prerequisites (O1's validated interval estimator *with* a coverage
check; the user's 2026-12-26 deferral, ledger entry 142; I2; I3; O2), and
`validation-plan.json`'s `campaign_size.calibration_sweep` carries
`status: "NOT RUN"` with the same statement. A green gate says the declarations
are consistent and enforced; it says nothing about a sweep that was never run.

**What shipped, by task.**

- **The fourth run class.** `records.RUN_CLASSES` carries `calibration-run` and
  `CORPUS_CALIBRATION` routes it. Both sites that `KeyError`d on a fourth class
  are fixed: `run_corpus`'s terminal map and `_corpus_index`'s corpus tuple. The
  two raw-conditions bypasses were **audited, not rewritten** — `derive_baseline`
  requires `baseline-run` positively and `discover_tuning_runs` requires
  `tuning-run` positively, so a calibration run is excluded structurally and the
  worst it can do is leave a set SHORT, which is an explicit refusal rather than
  a silent inclusion. Both sites now carry that audit as a comment, and
  `test_records.py`'s `TheFourthRunClassReachesNoStatistic` grades it **per
  consumer** (router, corpus index, band fit, baseline pair), with the
  reporter's branch graded in `test_validation_plan.py` by driving
  `report_validation.collect()` over a planted corpus.
- **Cross-language agreement.** `TheGoAndPythonRunClassListsAgree` parses the
  list out of `internal/warmjudge/evidence.go` and compares it to
  `records.RUN_CLASSES`, failing with both file paths named, and holds the Go
  doc comment to naming every class.
- **The magnitude axis.** `witness.magnitude_in_mme_units` is the one
  implementation; `rungs.delivered_magnitude` calls it and defines no arithmetic
  of its own, proved by injecting a stand-in whose answer differs. The axis is
  unsigned (P3's condition is `|HL| >= MME`) with the signed ratio and direction
  published beside it. `test_witness.py`'s source-text ban is extended to
  `rungs.py`.
- **The rungs.** `rungs.py` registers `rungs.json` plus a generated `RUNGS.md`
  under one content hash, in `make verify` via `check-calibration` as both a
  suite (`test_rungs.py`) and a regenerate-or-refuse gate. Targets at nominally
  1x/3x/9x MME, each carrying MME's `provisional_reason` **verbatim**; a case
  where the reason is dropped fails. `java` and `node` record their refusal KEY
  rather than a target or a zero: S(R) needs two admissible clean runs inside one
  regime and neither has them.
- **Assignment and retries.** `assign_rung` refuses a `measured_effect`
  outright — including when a nominal target is passed beside it — so post hoc
  re-binning is unrepresentable rather than merely documented. The retry verdict
  vocabularies are `classify_instability`'s, imported (asserted by identity). The
  limit of 2 per slot is **declared and not enforced** by
  `run-instability-ladder.sh`, whose fail-fast counts 3 *consecutive* failed
  attempts and nothing per slot; the artifact says so and a case asserts the
  driver carries no per-slot counter.
- **Separation (D4).** New refusal `adjacent_rungs_deliver_overlapping_effects`,
  computed by **calling** `regime.separates` per adjacent pair (proved called by
  a stand-in, not restated). With no estimator the state is `UNDECIDABLE` and
  acceptance is BLOCKED; `VALIDATED_INTERVAL_ESTIMATORS` is empty, so `ADMITTED`
  is unreachable and an unvalidated estimator is refused **before** any interval
  is read — proved with intervals that would otherwise refuse on overlap. The
  success path ships and is exercised against a stand-in registry, so it is a
  path rather than a promise.
- **Amendments (D3).** A10 `IMPLEMENTED IN PART` with its unshipped half named,
  A11 and A16 `IMPLEMENTED`, A12–A15 `PENDING` each saying what it awaits. A13's
  state is asserted against `witness.DURING_SAMPLES == 15`, so recording it as
  implemented fails.
- **The marker bar (D2).** `MARKER_BARS` is indexed over `records.RUN_MARKERS`,
  so a marker with no bar raises rather than being silently omitted from the
  registered plan. `records.json` is **untouched** (its hash is unchanged at
  `5aaa0e1dbf0f`); `validation-plan.json`'s hash moved `b080e05fda96` →
  `8606fc2f5097`, and both superseded hashes with what each applied to are
  preserved in `superseded_registrations` — 141 runs carry `plan-b080e05fda96`
  (60 clean-arm, 56 instability, 25 diagnostic of which 24 are scheduled Phase 2a
  attempts), recomputed from the committed runs by a case. No threshold moved,
  asserted against the recomputed bands rather than against the claim.

**Three things changed that the spec did not list, each for a stated reason.**

1. `test_records.py`'s `test_the_main_guard_is_the_last_statement_in_this_file`
   used `src.index('if __name__ == "__main__":')`, whose first match is the
   literal on that very line — so it treated every class written below that case
   as "after the guard". It passed only while that was the last class in the
   file, and failed on this story's first new class naming the wrong defect.
   Changed to `rindex`.
2. `WITNESS.md`'s header claimed to be "Generated by `witness.py`" while nothing
   generated it: `report()` printed a shorter summary and wrote no file. **This
   was first resolved the wrong way** — the header was changed to say
   hand-written, which made the document honest but left the Execution item
   "regenerate `RECORDS.md`, `VALIDATION-PLAN.md` and `WITNESS.md` from their
   tools" unmet. Corrected on review: `witness.py` now has `render()` and
   `--write`, the bare invocation is the regenerate-or-refuse gate alongside the
   other three, and every figure in the measured-values table is read from
   `within_run_floor`/`between_run_floor`/`mme` at render time. All four
   documents are now generated; none was edited by hand. **No `witness.json`**
   and no content hash — the requirement was a reproducible document, and a
   registered artifact would be a second thing to keep in step.
3. `diagnostic-protocol-10-4b-regime-investigation.md` §3.8 handed the
   `regime-diagnostic` registration gap to this story as an open item. It is
   marked CLOSED there, per this project's rule that a directing artifact
   asserting something false must be corrected with the work.

**Two risks, recorded rather than engineered around.**

- `rungs.json`'s targets are multiples of a **measured** MME, so any change to
  the clean or instability corpus moves its content hash and `check-calibration`
  fails until it is regenerated. The coupling is deliberate and stated in the
  artifact — a rung target that outlived the MME it was derived from is a target
  in no units — but it is the same coupling `validation-plan.json` has through
  its fitted bands, so whichever story next adds a run must regenerate both.
- `check-calibration` is now materially slower: `test_rungs.py` measures MME over
  the whole corpus, as `test_witness.py` already did. `AGENTS.md`'s "well under a
  minute" claim for `make verify` was **already** stale before this story and is
  not corrected here.

## Spec Change Log


Blind-hunter layer, 2026-12-26. 16 findings filed, every one verified at its cited
location — most by executing the shipped code. No `intent_gap` and no `bad_spec`,
so no loopback.

| # | finding | verdict | evidence | route |
|---|---|---|---|---|
| 1 | `rungs.json`'s `registration` block is `records.json`'s provenance prose | **medium** | Reproduced: `rungs.json`'s `why_one_hash` reads *"the reference load and the selection rule register together"* and `fixed_before` *"…the tuning-run bar all predate Story 10.4's measurements"*. Neither is in `rungs.json`, and `fixed_before` contradicts the same file's `regenerate_when` ("multiples of a MEASURED MME"). `records.register` (`records.py:984`) hardcodes both. The block is outside `content_sha256` (`hashed_over`), so correcting it is hash-neutral. | patch |
| 2 | unordered interval reads `UNDECIDABLE`, not the declared `INVALID` | **medium** | Reproduced: `rung_separation([(5.0,1.0),…])` → `UNDECIDABLE`; `separation_state(…)` → `UNDECIDABLE`, though `REFUSAL_STATES` maps `an_interval_is_not_ordered` to `INVALID` and the artifact publishes `INVALID > REFUSED > UNDECIDABLE > ADMITTED`. The estimator branch precedes `adjacent_overlaps`, so the ordering check is unreachable through both public entry points; the only case calls `adjacent_overlaps` directly. | patch |
| 3 | unknown verdict raised under `a_usable_verdict_may_not_be_retried` | **medium** | Reproduced: `may_retry("NOT A VERDICT", 1)` → that key, detail *"neither a declared result nor a declared failed attempt"*. A caller matching on `exc.key` cannot tell "re-running is fishing" from "outside both vocabularies"; `test_rungs.py` pins the conflation, so `tearDownModule`'s completeness check cannot see it. | patch |
| 4 | `acceptance()` raises an interval-count key for a malformed state | **low** | Reproduced: `acceptance({"state":"WOBBLE"})` → `a_separation_verdict_needs_one_interval_per_rung` with a detail about precedence. Same root cause as #3; the partial-ladder case already satisfies the key-completeness check, so the branch is unexercised. | patch |
| 5 | `rung_targets`' round-trip check is a comment, not a check | **medium** | Reproduced at `MME=0.1`: the 3x rung publishes `target_mme_units: 3.0000000000000004`. The comment claims a target that "does not read back as its own multiple… must surface here", and nothing compares `axis["magnitude_mme_units"]` to `mult`. `test_the_targets_are_one_three_and_nine_times_mme` uses `assertAlmostEqual`, so it cannot see it either. | patch |
| 6 | no declaration carries AC-4's per-intervention-type dimension | **low** | Real: `declared_rungs()` keys on runtime only and nothing refuses a verdict pooled across intervention A and B, while `calibration_sweep()` sizes the arm per type. Not reachable today — `VALIDATED_INTERVAL_ESTIMATORS` is empty, so no pooled verdict can reach `ADMITTED` before O1 resolves — and deferred-work entry 142 already names "the per-runtime, per-intervention-type sweep" as the owner. | defer |
| 7 | `calibration_sweep()` hardcodes `runtimes_with_an_axis = 2` | **medium** | Verified: a literal with a comment, sitting beside `the_rung_values_are_not_here`, which warns that "a count agrees with any three numbers at all". Nothing ties it to the runtimes `rungs.json` declares targets for (`['go','python']` today); a third runtime gaining an in-regime clean run leaves the plan sizing 12 runs. Same root cause as #12a. | patch |
| 8 | `RUNGS.md` omits the refusal surface the story is about | **medium** | Verified by grep on the committed files: `adjacent_rungs_deliver_overlapping_effects` — the headline refusal — appears twice in `rungs.json` and **zero** times in `RUNGS.md`; likewise `an_interval_is_not_ordered`, `refusal_states`, `overlap_refusal_key`, `an_undeclared_multiple_is_refused`, `declared_in`. This is the repo's own recorded pitfall: "read X out of the committed artifact **and** its rendered document". | patch |
| 9 | `render()` hardcodes the ladder table header and rows | **low** | Verified at `rungs.py:690`: the literal `| rung 1 (1x) | rung 2 (3x) | rung 3 (9x) |` and `ts[0..2]`, one line below a sentence generated from `nominal_multiples`. `NOMINAL_MULTIPLES = (1.0, 2.0, 4.0)` still satisfies the `LADDER_MAGNITUDES` count assertion and renders a document that misstates every rung. | patch |
| 10 | `declared_rungs()` attaches one fixed explanation to any refusal | **medium** | Verified: the `except (witness.Refusal, records.Refusal)` arm writes a hardcoded `detail` about "no second admissible clean run" regardless of `exc.key`, so `the_series_is_too_short_for_one_placement` or any `records` refusal would be published in a registered artifact under an explanation that is not its own. `render()` compounds it by printing `refused[0]`'s detail for every refused runtime. | patch |
| 11 | `magnitude_in_mme_units` never checks `measured` belongs to `runtime` | **medium** | Reproduced: `magnitude_in_mme_units(0.05, "go", witness.mme("python"))` returns `runtime: "go"` with `MME_ms` 0.01752523807087747 — python's, 9x go's 0.001930112134476747 — a publishable record of a go effect scaled by another runtime's axis, while the docstring promises "it is not an override". The parameter exists precisely so a multi-rung sweep measures once per runtime, which is the call site that would mismatch. Sub-point confirmed: `not m["MME"] > 0` also catches negative and NaN while key and detail both say "zero". | patch |
| 12a | hand-typed 56/32 in `MARKER_BARS` beside constants that mean them | **medium** | Verified at `validation_plan.py:283`: the string types "56 attempts are retained… 32 of them carry a usable verdict" while `LADDER_RETAINED`/`LADDER_COUNTED` are module constants that two existing cases recompute, and the neighbouring `regime-diagnostic` bar's 25 *is* recomputed by a new case. The repo's recorded "hand-written seven undercounted" pitfall. Same root cause as #7. | patch |
| 12b | "58 clean runs" and "60 clean-arm runs" sit unreconciled, unlabelled | **low** | Both correct, neither labelled: `records.admissible_runs(CORPUS_CLEAN)` gives 29 go + 29 python + 1 node + 1 java = 60, and 58 is the two arms with a magnitude axis. "58" is quoted verbatim from `sprint-change-proposal-2026-12-24.md:1076`, which predates this story, so the figure is inherited rather than invented — but a reader cannot tell 58 from a stale 60. Fix is a direct clarification of the population. | patch |
| 13 | "ledger entry 142" is a positional citation | **low** | Verified: `deferred-work.md` carries exactly 142 `- source_spec:` blocks and no explicit ids, so the number resolves only by counting and any earlier insertion renumbers it. Mitigated in the artifacts themselves, which all cite "user decision 2026-12-26 (ledger entry 142)" — date plus story already resolves it without the number. Numbering 142 existing entries is a ledger-format change beyond this story. Rejected on the low rule: unlikely to be met in everyday use and the fix is more than a direct correction. (The entry being unstaged is a staging matter, handled in this run, not a defect in the change.) | rejected |
| 14a | `AGENTS.md` still claims `make verify` "takes well under a minute" | **medium** | True and verified — `check-calibration` alone measured 47.6 s for `test_rungs.py` and the whole gate ran minutes — and the story's own notes concede the claim is stale and uncorrected. The fix edits an agent-context file. | defer |
| 14b | three overlapping Epic 10 bullets now in `AGENTS.md` | **low** | True: the new bullet joins two pre-existing bullets that already restate each other. Fix edits an agent-context file. | defer |
| 14c | `sprint-status.yaml` says `in-progress` while the spec says `in-review` | **false** | Not a defect: that is this workflow's normal intermediate state. Step 3 sets `in-progress`, step 4 sets the spec to `in-review`, and step 5 syncs the tracker. | rejected |
| N1 | `test_the_scan_covers_every_declared_class` asserts nothing per class | **medium** | Verified: `_conds_tests_naming` returns a list and raises nothing, so `for cls in RUN_CLASSES: self._conds_tests_naming(cls)` only proves the helper does not crash. The one real assertion is the literal `len(records.RUN_CLASSES) == 4` — the hardcoded-count pattern `AGENTS.md` records as removed from `test_compile.py` and `test_split.py`, reintroduced here. | patch |
| N2 | the Go doc-comment check scans too wide to grade what it claims | **low** | Verified: the slice is everything before `func runClassesFromConditions`, and the class names it finds are at `evidence.go:62`, the `RunClasses` **field** comment. The function's own doc comment could name no class and the case would still pass. | patch |

## Verification

**Commands:**
- `cd Benchmark && make verify` -- expected: green, including `check-calibration`'s suites
  plus bare `records.py` and `validation_plan.py` (the regenerate-or-refuse gates) and
  `--verify-baseline` over every threshold file.
- `cd Benchmark && go test ./internal/warmjudge/...` -- expected: pass with the fourth class.
- `git grep -niE '"tuning-run"|.tuning-run.' -- Benchmark/ | grep -v records.py` -- expected:
  every remaining hit is an emitter or rendered text, no second class list.

**Results, 2026-12-26.**

- `go test ./internal/warmjudge/...` — **pass**, with the fourth class.
- `make build vet fmt-check check-calibration check-trace-replay check-probe
  check-conformance check-profiles` — **exit 0**, 6m32s. `check-calibration` runs
  eight suites plus the three regenerate-or-refuse gates (`records.py`,
  `validation_plan.py`, `rungs.py`) and `--verify-baseline` over every threshold
  file. Suite counts after this story: `test_records.py` 137, `test_witness.py`
  47, `test_rungs.py` 41, `test_validation_plan.py` 112.
- `make verify` as a whole **does not pass**, and not because of this story:
  `go test ./...` fails one pre-existing, environment-dependent case,
  `cmd/control-plane`'s `TestRunServeWith_FaultInjectRouteReachesRealFaultinjectWiring`
  (`main_fault_test.go:74: status = 200, want 502 (no live cluster/kubeconfig in
  this test environment)`). It expects **no** reachable cluster and this machine
  has one. Confirmed failing identically in a clean worktree at the baseline
  commit `f028631`, so it predates this work; `cmd/control-plane` does depend on
  `internal/warmjudge`, which is why that was checked rather than assumed. Not
  fixed here — it is outside this story's scope and is an environment
  assumption in that test, not a defect this change introduced.
- `git grep` — the remaining hits are `evidence.go`'s pinned Go mirror, prose
  comments, rendered text in `RECORDS.md` / `VALIDATION-PLAN.md` /
  `records.json` / `validation-plan.json`, the two audited raw-conditions
  bypasses inside `records.py` itself, and test fixtures. **No second class
  list.** The campaign shells no longer appear at all: they emit
  `validation-run`, never `tuning-run`.
- Content hashes: `records.json` unchanged at `5aaa0e1dbf0f`;
  `validation-plan.json` `b080e05fda96` → `8606fc2f5097` (authorised by D2, no
  threshold moved, both superseded hashes preserved); `rungs.json` new at
  `972310e7edc3`.

### Review-fix pass, 2026-12-26

Fourteen review findings, each fixed with the smallest change that does the
job. Nothing in the Never-list moved: `records.json` is still `5aaa0e1dbf0f`,
no threshold file was touched, no live run was taken, and AC-4 is still UNMET.

1. **Provenance prose belonged to another artifact.** `records.register`
   hardcoded `why_one_hash` and `fixed_before`, so `validation-plan.json` and
   `rungs.json` both published sentences about the reference load and the
   selection rule, and a `fixed_before` that `rungs.json`'s own
   `regenerate_when` contradicts. They are now `records.WHY_ONE_HASH` /
   `records.FIXED_BEFORE` defaults with two optional parameters; the plan and
   the rungs each pass their own through `registered_plan()` /
   `registered_rungs()`. **Hash-neutral** — the block sits outside
   `content_sha256` — and asserted in all three suites, including that a
   caller's sentences *win*.
2. **Interval order is validated before the estimator branch.**
   `check_intervals_are_ordered` was split out of `adjacent_overlaps`, which
   the `estimator is None` path returns before reaching — so an unordered
   interval answered `UNDECIDABLE` on the only path a caller can currently
   take, while `REFUSAL_STATES` maps it to `INVALID`. Graded through
   `separation_state` at `estimator=None`, with the ordered-interval call as
   the discriminating half.
3. **`a_verdict_is_in_neither_declared_vocabulary`** is a new declared key:
   `may_retry` raised the usable-verdict key for a verdict in neither
   vocabulary, and the two call for opposite responses.
4. **`a_separation_state_is_not_in_the_declared_precedence`** is a new
   declared key, with a case: `acceptance({"state": "WOBBLE"})` raised a key
   about the shape of the question.
5. **The withdrawn claim.** `rung_targets`' comment said a target that does
   not read back as its own multiple "must surface here" and nothing
   compared them. The only mismatch this code can produce is floating-point
   rounding (at `MME=0.1` the 3x rung reads back `3.0000000000000004`), and
   refusing on it would refuse a correct target — so the claim is withdrawn
   rather than implemented, and a case asserts the **exact** read-back, which
   a field copying `nominal_multiple` fails.
6. **The sweep's runtime list** is now names, not a bare `2`, with
   `test_rungs.py` holding it to the runtimes `rungs.json` declares targets
   for (`validation_plan` cannot import `rungs`).
7. **Both marker-bar counts are derived.** `declared_corpus_census` reads
   them from the runs' own conditions in ~30 ms (no judging). The
   usable-verdict tally is **not restated** — deriving it needs a verdict per
   run — and the bar names `report_validation.py` instead; a case asserts the
   duplicate literal is gone and that the census agrees with this suite's
   pinned `LADDER_RETAINED`.
8. **58 vs 60.** Both artifacts now say which population they count: 58 is the
   two **completed** clean arms (29 go + 29 python), 60 is all four runtimes
   including the node and java arms that stopped at their first joint-gate
   failure.
9. **`RUNGS.md` renders the refusals.** A new `refusals` block and table carry
   every declared key, its gloss and the separation state it produces;
   `overlap_refusal_key`, `an_undeclared_multiple_is_refused` and
   `run_class.declared_in` are rendered too, and all are asserted out of the
   committed document. A `REFUSAL_GLOSSES` import guard means a key added
   without a gloss fails at import.
10. **The rung table is generated** from the targets, header included; the
    case re-renders under `NOMINAL_MULTIPLES = (1.0, 2.0, 4.0)` and asserts
    the header moved.
11. **Each refused runtime carries its own `detail`** (`exc.detail`, not a
    stock sentence), and `render` prints each one's own rather than
    `refused[0]`'s.
12. **`magnitude_in_mme_units` refuses a runtime mismatch**
    (`a_measured_mme_is_for_another_runtime`), and the non-positive guard is
    renamed `an_mme_is_not_a_positive_number` with a detail naming all three
    modes it catches — zero, negative (which inverts the axis) and NaN.
13. **`test_the_scan_covers_every_declared_class`** asserted nothing: it
    discarded the helper's result and pinned `len(RUN_CLASSES) == 4`. Every
    class now has its own case with the result asserted, and the count is
    derived by reading this suite's own `_conds_tests_naming` calls back out
    of the file.
14. **The Go comment scan** now extracts exactly the contiguous `//` block
    above its target: the old case scanned everything before
    `func runClassesFromConditions` and matched names in the `RunClasses`
    *field* comment, so the function's own comment could have named nothing.
    Split into two cases, one per comment, each asserting it did not capture
    the other.

**Verification of this pass** (from `Benchmark/calibration/`, nothing wider):
`test_records.py` 141 OK, `test_rungs.py` 51 OK, `test_witness.py` 48 OK,
`test_validation_plan.py` 120 OK, plus `test_regime.py` 112 OK because
`validation-plan.json` moved. All four regenerate-or-refuse gates report
current: `records.json` `5aaa0e1dbf0f` (unmoved), `validation-plan.json`
`8606fc2f5097`, `rungs.json` `972310e7edc3`. No Go source changed in this
pass.

### WITNESS.md made reproducible, 2026-12-26

The review reversed the judgement call recorded in Implementation Note 2 above,
and it was right to: the Execution item asked for `WITNESS.md` to be
regenerated from its tool, and relabelling the header "hand-written" made the
document honest without satisfying that.

- `witness.py` gained `render()` — the whole document from the module's own
  measured values and declarations — plus `measured_values()`, `_fill()` (one
  paragraph wrapped deterministically at 79 columns, `break_on_hyphens=False`
  so `check-calibration` is not split inside its own backticks), `_and_list()`
  and `_spell()`. Every figure in the measured-values table, and every figure
  in the prose around it, comes from `within_run_floor` / `between_run_floor` /
  `mme` at render time: the two floors, the MME, the binding term, the binding
  reading, the regime, the *n*, the S/F ratios, the control count, the
  placement counts, the comparable-sample count and the degrees of freedom.
  Which runtimes have no axis is read from the clean corpus, not typed.
- Declared rather than measured, with comments saying so: `STATUS_ROWS` (the
  10.4c table — statements about what shipped), `PROPOSAL_F` /
  `PROPOSAL_PLACEMENTS*` (what the proposal says, which is the whole point of
  the discrepancy section), `REGIME_B_ATTEMPTS` / `CANDIDATE_PREDICTOR_FIELDS`
  (Story 10.4b citations; this module reads no diagnostic run) and
  `RETIRED_MARGIN_CLAIM`.
- The bare invocation is now the gate, exactly as `rungs.py`'s is: it compares
  the committed document against `render()` and exits 1 naming `--write`. The
  human summary is on `--summary`. `report()`'s `out=sys.stdout` default was
  made lazy — bound at import, it escaped `redirect_stdout`, which is how the
  summary leaked past a test harness.
- `Benchmark/Makefile` runs `python3 witness.py` beside the other three bare
  gates, inside the same `; \` guard.
- `test_witness.py` grades the generator rather than agreeing with it: the
  committed document equals `render()` byte for byte; a falsified document is
  refused with exit 1 naming `--write` **and prints no ok line**; the
  unfalsified path exits 0 (so the refusal cannot be unconditional); the
  summary is still reachable; **no table figure is typed into the renderer**,
  proved by injecting a stand-in `mme` whose figures differ and asserting the
  rendered table moved with it; and no `witness.json`, `ARTIFACT` path or
  content hash exists. `test_the_document_does_not_claim_to_be_generated` was
  *inverted*, not weakened — the fact it asserted is what the correction
  reverses. Every pre-existing figure-level case is untouched and still
  passing.
- Content preserved: the four prose sections, both tables, all nine 10.4c
  status rows including the magnitude axis as *declared at 10.4c, implemented
  at 10.4d* and `calibration-run` as *added at 10.4d*, the retired margin claim
  quoted exactly once inside its own retraction, every PROVISIONAL statement
  and both **AC-4 is UNMET** statements.
- `AGENTS.md`: the "hand-written, no generator" claim corrected, and the
  `check-calibration` gate count moved from three to four — the second is a
  direct consequence of the Makefile change and would otherwise have been left
  asserting something false.

Verified: `python3 test_witness.py` 54 OK, `python3 witness.py` ok,
`python3 test_rungs.py` 51 OK, `python3 rungs.py` ok (hash `972310e7edc3`,
unmoved), plus the gate driven by hand on a falsified document (exit 1) and on
the restored one (exit 0).
