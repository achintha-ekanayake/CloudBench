---
title: 'Scenario-to-profile compiler with floor accounting'
type: 'feature'
created: '2026-12-22'
status: 'in-review' # draft | ready-for-dev | in-progress | in-review | done
baseline_commit: 'b2dbf863ebf3577bc8b1f80320cbb4fe98e7ad2a'
route: 'dispatch'
review_loop_iteration: 0
context: []
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** A scenario file carries demand in replica-capacity units; `cmd/profile-runner` accepts a `stages:` profile in absolute req/s. Nothing turns one into the other, so no scenario can be replayed — and the generator imposes three measured pacing floors under which a stage fires no requests at all, which a naive conversion would cross silently and publish as a measurement.

**Approach:** A pure-function compiler, `profiles/compile.py`, from one validated scenario file to one `stages:` profile the existing runner accepts unchanged, computing absolute req/s from the scenario's own `anchoring` block and recording per stage which of the three floors it sits below. A measurement-carrying stage below any floor is refused, not warned about. Compilation is a pure function of the scenario file: the same scenario compiles byte-identically.

## Boundaries & Constraints

**Always:**
- Absolute req/s is derived from the scenario file **alone**, via `anchoring.source_counts_per_capacity_unit` — the anchor already carries the capacity ladder's contribution, which is what keeps compilation a pure function. Rate for bucket `i` is `demand.values[i] * numerator / (demand.scale * denominator * target_bucket_seconds)`, computed in integer/rational arithmetic and only then formatted.
- One stage per demand bucket, each lasting `observation_interval_seconds`, in series order.
- The three floors are **reused, not restated**, exactly as `trace-replay/gen-trace.py:142` `floors(rate, duration_seconds, previous_rate=None)` pins them: floor A the per-request interval `1/rate`, floor B the 100 ms wake period, floor C the two composed with the *previous* stage's wake period. Floor C is reported only when neither A nor B fired — the same suppression `warnShortStages` applies, or the two predicates answer different questions.
- **Two distinct hedges, not one.** Floor C is *always* conditional — "may fire no requests" — because whether anything fires depends on where the wake-up lands (`gen-trace.py:153-158`). The *first* stage adds a second, separate hedge: its predecessor's rate is unknowable (`Generator.Start()` does not reset the interval), so the worst case is assumed and said so (`main.go:203`). Do not collapse the two.
- **A zero-demand bucket is refused, and the refusal is a finding about the runner.** `validatePositiveRate` (`main.go:571-593`) rejects `rate <= 0` with no lower bound below it, so the runner cannot express a quiet stage at all. `accept-worldcup98-day10362-on-the-edge.json` carries `demand.values[0] = 0` over ten genuinely zero source counts, so **one of the three accepted vectors is uncompilable** — correctly, not by a bug. Refuse with the compiler's own key and record it as a reported finding for the runner's own spec, exactly as this story's Never clause and CAP-7 both require. A missing observation is never an observed zero, and an observed zero is not a rate the runner can hold.
- **The decimal formatting rule is declared, because byte-identity depends on it** (decided 2026-12-22). The rate is computed as an exact reduced rational, then emitted as the **shortest decimal string that round-trips to the same IEEE-754 double** — Python's `repr`/`float.__repr__` and Go's `strconv.FormatFloat(f, 'g', -1, 64)` agree on this, so two implementations in different languages produce the same bytes. `%g`-style truncation at six significant figures is never used, and no fixed decimal precision is chosen, which would be an invented constant. The emitted rate is therefore the nearest double to the exact rational, not the rational itself; the runner stores `float64` regardless, so nothing downstream carries more precision than this. A rate with no terminating decimal form is **accepted** under this rule rather than refused. (`accept-clarknet-day9375` yields 19.98, 55.98, 75.96, all exact; the rule only becomes visible when an anchor denominator carries a factor other than 2 or 5.)
- **YAML is hand-written, not serialized by a library.** The component carries no third-party runtime dependency and `scenario_schema.py` is stdlib-only; `gen-trace.py:383-400` is the precedent to follow.
- **Every compiled stage is measurement-carrying** (decided 2026-12-22), so a stage below any floor is refused unconditionally. CAP-7 also permits a *labelled control stage* below a floor, but the schema declares no such field and no committed scenario carries one, so that clause has no input: this story leaves it **unexercised and says so** in the README and in its own record, rather than claiming CAP-7 complete. A future control stage needs a declared schema field first, and that is the named prerequisite.
- Input is validated by importing `scenario_schema.validate`; a second validator is never written.
- Refusals raise the component's existing `Refusal`, but with keys from a **new `COMPILER_REFUSAL_KEYS` set defined in `compile.py`**. `scenario_schema.REFUSAL_KEYS` is never extended: `test_scenario_schema.py:146` requires every key in it to appear in `SCHEMA.md`, and `:805-825` requires each to have a golden vector or sit on an exemption list whose length is asserted `== 11`, so adding a compiler key there breaks two passing tests.
- Benchmark-facing surfaces name no autoscaler.

**Never:**
- Change anything under `cmd/`. If the runner cannot carry a compiled scenario, that is a reported finding for another spec.
- Emit a field the runner's `Profile`/`Stage` structs do not declare — it is decoded with `yaml.UnmarshalStrict`, so an unknown key is a hard parse error.
- Commit a scenario file, or create `profiles/scenarios/`. This story commits no corpus.
- Invent a rate, a floor threshold, or a per-pod capacity figure; read the anchor or refuse.
- Synthesize a control stage, or accept one from a second input file. Neither is declared, and inventing a stage the scenario does not carry is what this component's rules forbid most consistently.
- Extend `scenario_schema.REFUSAL_KEYS` (see Always). For the golden manifest there are now **two** workable routes: prefer globbing `golden/accept-*.json` and never naming `golden/expected.json` in `test_compile.py`; but if the manifest really must be read, 9.7 established the precedent of adding the reader to the allow-list in `test_no_tool_in_the_repository_writes_the_manifest` (`test_scenario_schema.py:1363-1366`, where `test_generate.py` now sits alongside the original entries, added by `5f8a207`). What is forbidden is naming it *without* doing one of the two — the `git grep` is against a closed list and will fail the gate.
- `%g`-format a rate, or pick a fixed decimal precision. Use the shortest round-trip form (see Always).
- Read `provisional`/`awaiting` to decide whether to compile. Provisionality gates the *freeze* (9.8), not compilation.
- Modify Story 9.7's `generate.py`, `test_generate.py` or `fits/`. (9.7 merged on 2026-12-22, so these are no longer held by another session — but they remain another story's deliverable, and the only change this story makes near them is registering `generate.py` in `COMMITTED_TOOLS`.)

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| Accepted vector compiles | `golden/accept-worldcup98-day10360-lookup-gap.json`: demand `900` milli-units, anchor 200 counts, 10 s buckets | 12 stages; stage 1 is `rate: 18`, `duration: 10s`; equals the hand-written expected profile byte for byte | N/A |
| Floor A, measurement stage | A 1 s bucket whose derived rate is below 1 req/s | Refused | `measurement_stage_below_the_request_interval_floor`, naming stage index, rate, duration and the interval |
| Floor B, measurement stage | A stage shorter than 100 ms | Refused | `measurement_stage_below_the_wake_period_floor` |
| Floor C, measurement stage | Stage clears A and B but is under `interval + previous wake period` | Refused | `measurement_stage_below_the_composed_floor`, naming the preceding stage's wake period |
| Floor C suppressed | Stage already below A or B | Only the A/B refusal is raised; C is not also reported | N/A |
| First stage, unknown predecessor | Stage 1 clears A and B, under `interval + 100 ms` | Refused, wording the assumption as a "may" | `measurement_stage_below_the_composed_floor` |
| Zero-demand bucket | `golden/accept-worldcup98-day10362-on-the-edge.json`, `demand.values[0] = 0` | Refused — the runner cannot hold a quiet stage, and this is reported as a runner finding, not worked around | `bucket_carries_no_demand`, naming the bucket index and that `rate > 0` is the runner's rule |
| Non-terminating rate | A reduced rate like 50/3 | Accepted, emitted as the shortest round-trip double (`16.666666666666668`) | N/A |
| Unvalidated input | Any file `scenario_schema.validate` refuses | The schema's own refusal propagates unchanged | schema's key, not a compiler key |
| Determinism | Same scenario, two runs | Byte-identical output | N/A |

</frozen-after-approval>

## Code Map

- `Benchmark/cmd/profile-runner/main.go:379-416` -- `Stage`/`NamedStage`/`RampStage`/`Profile`, the output contract. Raw `{rate, duration}` is the only form needed; `duration` is a `time.ParseDuration` string. Decoded at `:487` with `yaml.UnmarshalStrict`. Do not change.
- `Benchmark/cmd/profile-runner/main.go:125-205` -- `warnShortStages` and `generatorWakePeriodFor`: the authoritative floor predicates and the floor-C suppression rule to match. Read only.
- `Benchmark/trace-replay/gen-trace.py:142-193` -- `floors()`, `wake_period()`, `WAKE_PERIOD_SECONDS`, `WAKE_MIN_SECONDS`. Reuse these definitions; the filename is hyphenated, so load it by path rather than by import name.
- `Benchmark/profiles/scenario_schema.py` -- `validate`, `Refusal`, `REFUSAL_KEYS`, `load_json`, `canonical`. Import; never duplicate.
- `Benchmark/profiles/golden/accept-*.json` -- the three accepted vectors, the only valid scenarios in the repository. Their capacity tables are fixtures, so derived rates stay inside the suite and off benchmark-facing surfaces.
- `Benchmark/profiles/test_scenario_schema.py:54` -- `COMMITTED_TOOLS`, and `:1344` `test_no_committed_tool_reads_a_path_under_cmd`, whose message names this compiler as the intended exception. Note `extract.py` is absent from the tuple, so Story 9.6's tool is unswept by that guard.
- `Benchmark/Makefile:check-profiles` -- append the new suite, keeping the `python3` guard joined to the run with `; \`.
- `Benchmark/profiles/README.md` -- the component contract; add the compiler and state that its output is generated and never hand-edited.

## Tasks & Acceptance

**Execution:**
- [x] `Benchmark/profiles/compile.py` -- the compiler: validate via `scenario_schema`, derive per-bucket rates in exact arithmetic, apply the three reused floor predicates, refuse a measurement-carrying stage below any, emit the `stages:` profile -- the story's deliverable.
- [x] `Benchmark/profiles/golden/expected-profile-worldcup98-day10360.yaml` -- hand-written expected output for one accepted vector, committed and generated by nothing -- byte-identity must be pinned against an independent artifact, not against a second call to the same code.
- [x] `Benchmark/profiles/test_compile.py` -- grade the matrix: the arithmetic against hand-computed values, each refusal by key, floor-C suppression, the hand-written expected profile, and that every scenario field path the compiler declares resolves in a committed vector.
- [x] `Benchmark/profiles/test_compile.py` -- assert the emitted key set is a subset of the runner's own json tags, parsed from `main.go` -- `UnmarshalStrict` turns a stray key into a parse failure the suite would otherwise miss.
- [x] `Benchmark/profiles/test_scenario_schema.py` -- add **three** names to `COMMITTED_TOOLS` — `extract.py`, `generate.py` and `compile.py` — and grant **no** `cmd/` exception -- `compile.py` needs no path under `cmd/` (only `test_compile.py` parses `main.go`, and test files are never swept), so the guard stays strictly stronger. Rechecked 2026-12-22 after 9.7 merged: the tuple still lists only the original four, so **both** 9.6's `extract.py` and 9.7's `generate.py` are unswept by this guard. The omission has now recurred twice, which is worth saying in the commit message.
- [x] `Benchmark/profiles/test_profiles.py:788` -- widen the `golden/` autoscaler sweep from `.json` to include the new `.yaml` -- every existing golden sweep filters `.json`, so the expected profile would silently escape the fifteen-surface check.
- [x] `Benchmark/Makefile` -- add `test_compile.py` to `check-profiles` and extend the target's description and skip notice.
- [x] `Benchmark/profiles/README.md` -- document the compiler, the floor accounting, that the compiled profile is generated output, that CAP-7's labelled-control-stage clause is unexercised, and that one of the three accepted vectors is uncompilable because the runner cannot hold a zero rate.
- [x] `_bmad-output/implementation-artifacts/deferred-work.md` -- **already filed 2026-12-22, do not duplicate**: the quiet-stage determination (entry 126) and CAP-7's unexercised control-stage clause (entry 127).

**Acceptance Criteria:**
- Given a committed accepted vector, when compiled twice into separate files, then both equal the hand-written expected profile byte for byte.
- Given the compiled profile for an accepted vector, when `cmd/profile-runner` parses it with `yaml.UnmarshalStrict` in a Go test or via `--help`-level validation, then it is accepted with no unknown-field error.
- Given any scenario whose demand series yields a measurement-carrying stage below a floor, when compiled, then the call refuses with the floor's key and the output file is not written.
- Given `accept-worldcup98-day10362-on-the-edge.json`, when compiled, then it is refused `bucket_carries_no_demand` — and the suite asserts this is the runner's `rate > 0` rule, not a compiler defect, so a later reader cannot mistake it for a bug to fix here.
- Given `make verify` from `Benchmark/`, when run on a checkout with no `Datasets/` archive, then `check-profiles` runs seven suites and passes.
- Given `python3` is absent, when `check-profiles` runs, then it prints the skip notice and exits 0.

## Implementation Notes

**Do these three before writing any code — this spec was approved while Story 9.7 was still in flight (2026-12-22).**

1. **Update the branch.** `feature/scenario-to-profile-compiler` was cut from `development` at `6bff2fb`, which carries only 9.7's *spec freeze* (PR #49), not its implementation. Merge the current `development` in once 9.7 has landed, and resolve against 9.7's files rather than around them.
2. **Schema contract revalidated 2026-12-22, after 9.7 merged — done, with one correction to this spec.** `development` was merged in at `655f181`/`83f37d4` with no conflict, and all seven `check-profiles` suites pass (exit 0, 653 tests). Re-confirmed against the merged tree: `anchoring.source_counts_per_capacity_unit` is still `{numerator, denominator}` (`{200, 1}` in the lookup-gap vector); `accept-worldcup98-day10362-on-the-edge.json` still opens with `demand.values[0] = 0`, so the zero-demand case is live; the `== 11` exemption-length assertion still sits at `test_scenario_schema.py:815`; `vocabulary.json` is **unchanged**.
   **Correction — the stop condition this spec originally stated was wrong.** It said to halt if `scenario-schema.json`'s content hash moved. It *did* move: 9.7 rewrote both the artifact (+34/−3) and `scenario_schema.py` (+246/−3). That is harmless, and the reason is structural: a scenario records `registration.scenario_schema_content_sha256` inside its **`registration`** block, and `registration.hashed_over` is "this file with the `registration` block removed", so the schema hash sits *outside* the hashed body by design — 9.5 placed it there precisely so the schema could be revised without invalidating every vector. The hash that genuinely cannot move is **`provenance.vocabulary_content_sha256`**, which *is* inside the hashed body; if `vocabulary.json` changes, every golden vector refuses `content_hash_mismatch` and that is the human decision. **Use the vocabulary hash as the stop condition, not the schema hash.**
3. **Synchronise `sprint-status.yaml`.** `9-9-scenario-to-profile-compiler-with-floor-accounting` still reads `backlog` and should be `in-progress` when work starts. It was left untouched deliberately: 9.7's session held that file dirty in the main checkout and the `9-7` and `9-9` keys sit two lines apart, so editing it here would have forced a merge conflict over one line of bookkeeping.

## Spec Change Log

**2026-12-22 — implemented. Five corrections to this spec's own text, none of them to the
frozen intent; the approach, the boundaries and the matrix all held.**

1. **The acceptance criterion's suite count was stale.** It reads "`check-profiles` runs
   seven suites and passes". Seven was the count *before* this story; adding `test_compile.py`
   to the target — which the Execution list requires in the same breath — makes it **eight**.
   The gate runs eight suites and passes (705 tests after the two cases correction 5 adds;
   703 as first implemented). Read the criterion as "runs
   every suite the target lists, this story's included".
2. **The Go equivalent of the decimal rule is `'f'`, not `'g'`.** The frozen Always clause
   states the rule correctly — "the shortest decimal string that round-trips to the same
   IEEE-754 double" — and then names `strconv.FormatFloat(f, 'g', -1, 64)` as Go's agreeing
   form. It agrees only below 1e+06: Go's `'g'` at precision −1 switches to exponent form at
   an exponent of 6, while Python's `repr` does not switch until 1e+16, so a rate in between
   makes two implementations that agree about the *digits* disagree about the *bytes*. The
   implemented rule is the frozen one taken literally — the shortest digit sequence, written
   positionally — which is `strconv.FormatFloat(f, 'f', -1, 64)` plus the same trailing `.0`
   trim, and which reproduces both figures the clause itself gives (`18`, not `18.0`; and
   `16.666666666666668`). `test_the_formatter_never_switches_to_exponent_form` pins the
   divergence point. No emitted figure moved; the rule is unchanged, the verb named beside it
   is corrected.
3. **Floor B cannot fire from a validated scenario, and the matrix row is graded on the
   predicate instead.** The I/O matrix asks for "a stage shorter than 100 ms". The schema
   requires `observation_interval_seconds` to be a positive *whole number of seconds*, so
   every compiled stage is at least 1 s and clears the 100 ms wake period ten times over —
   and a sub-second stage would be below floor A first and suppressed anyway. The check is
   kept (`compile_document` is reachable without re-validation, and a later schema revision
   could allow a finer interval) and graded by calling `floor_check` directly at 0.05 s;
   `test_the_wake_period_floor_is_unreachable_from_a_validated_file` asserts the
   unreachability from both sides rather than leaving it implied. Floors A and C are both
   reachable and are driven end to end from a mutated real vector.
4. **The Makefile's suite count collides with Story 9.7's wiring check, and 9.7's files were
   not edited.** `test_generate.py:1662` asserts the Makefile contains the literal string
   `seven suites`; this story's own Never-list forbids modifying that file. The Makefile
   comment therefore states both counts as a dated history line — "eight suites -- seven
   suites until Story 9.9 added the compiler's" — which is true and leaves 9.7's assertion
   passing. Because that assertion will now keep matching whatever the real number becomes,
   the **current** count is graded in `test_compile.py`'s `Wiring` case, against the recipe's
   actual suite list rather than against a number in prose. Whoever adds the ninth suite
   should fix `test_generate.py:1662` to assert the list, not the word.

5. **Floor A's reachability turns on the ANCHOR, not on the interval — and the suite now
   proves it from a validated file.** The Design Notes below said a 1 s resolution "sits on
   floor A for any rate below 1 req/s". True of the predicate, but incomplete about what can
   reach it: the schema pins `reaggregation.target_bucket_seconds` to
   `observation_interval_seconds` (`scenario_schema.py:1595`), so a stage's rate times its
   duration is exactly its bucket's own source count, and floor A fires precisely where the
   *anchoring* floor has eaten a bucket below one count. That needs an anchor whose numerator
   does not divide `scale * denominator`: with `worldcup98`'s 200-count anchor at scale 1000
   nothing is lost and floor A cannot fire for any non-zero bucket, while `clarknet`'s
   300-count anchor floors one count to 3 milli-units and loses a third of it. Added during
   verification: `test_a_validated_scenario_can_reach_the_request_interval_floor` builds that
   breach from the committed clarknet vector, asserts the **schema accepts it**, and then
   asserts the compiler refuses it — the other floor cases mutate a document the validator
   would reject, so none of them showed the floor was reachable from a real file at all.
   Its companion `test_no_profile_is_written_when_a_floor_refuses` drives the same document
   through the compile-render-write order `main()` uses, closing the second half of the
   acceptance criterion ("and the output file is not written"), which until then was driven
   only for the zero-demand refusal. Both were mutation-checked. One consequence worth
   carrying forward: a floor-breaching scenario **file** cannot be placed anywhere but
   `golden/`, because the only capacity table in the repository is a fixture and the schema
   admits a fixture table on a golden path alone — so the CLI cannot be driven onto a floor
   refusal while this story commits no scenario, and the case says so rather than implying
   the CLI was tested.


## Review Triage Log

**Review pass run 2026-12-22 (blind-hunter layer, one layer active). 14 findings + 3 notes;
every claim re-verified against the worktree before a verdict. No `intent_gap` and no
`bad_spec`, so no loopback.**

| # | Verdict | Route | Evidence |
|---|---------|-------|----------|
| 1 | medium | patch | Confirmed by execution: `compile.py` guards `if value == 0`, not `<= 0`, so `demand.values[2] = -38` compiles to `-0.76` req/s and writes a profile. No floor fires because `floors()` makes `1.0/rate` negative. The schema refuses a negative value (`recomputed_series_disagrees_with_the_committed_series`), so it is unreachable through `compile_file` — but `compile_document` documents itself as reachable without re-validation and already re-checks integrality for exactly that reason, so the posture is internally inconsistent and 9.10/9.14 are the named callers. |
| 2 | low | rejected | Confirmed: an empty `demand.values` yields 0 stages and a file ending `stages:`. Rejected on the low rule — the schema refuses an empty series (`missing_required_field`), and the runner itself refuses the output cleanly (`profile has no stages (stages must be a non-empty list)`), so nobody meets it in everyday use; the smallest fix needs a new declared refusal key, which is new public surface plus a README entry and teardown coverage, not a direct correction. |
| 3 | medium | patch | Confirmed by grep: of the seven declared keys only `bucket_carries_no_demand` appears in `README.md`. The sibling tool is held to the opposite standard by `test_scenario_schema.py:153` (`test_the_document_carries_every_refusal_key_the_tool_can_raise`, "A refusal a reader cannot look up is a refusal nobody can act on"), and `test_compile.py` has no equivalent. This is the project's own "computing a value is not publishing it" pitfall. |
| 4 | medium | patch | Confirmed: `python3 -m unittest test_compile.Formatting` exits FAILED — `tearDownModule` compares the declared key set against module-global `RAISED`, so every narrowed run cries wolf and debugging one class is impossible. |
| 5 | medium | patch | Confirmed twice: `-o /nonexistent-dir-xyz/p.yaml` prints a four-frame `FileNotFoundError` traceback because `write_profile` sits outside `main()`'s `try`; and a zero `demand.scale` raises a raw `ZeroDivisionError`, which the caught tuple `(Refusal, OSError, ValueError)` does not cover. Every other failure in this component is one `REFUSED: …` line. |
| 6 | low | patch | Confirmed by executing Go: `strconv.FormatFloat(18.0, 'f', -1, 64)` returns `"18"` — there is no trailing `.0` to trim, so the "plus the same trailing `.0` trim" clause in `compile.py`, `README.md` and the change log misdescribes the cross-language rule. The `'f'`-not-`'g'` point is right (`1234567` → `1.234567e+06` under `'g'`). Kept despite being low because the fix is a deletion, not added complexity. |
| 7 | low | patch | Confirmed: `golden/expected-profile-worldcup98-day10360.yaml` opens "GENERATED … never hand-author" while README, the spec and the suite all call it hand-written and generated by nothing. The banner must stay for byte-identity, so the file cannot carry the correction; the information exists in README's Files table but not at the point of use, where a reader could regenerate it and destroy the independent pin. |
| 8 | medium | patch | Confirmed: `compile.py` reads `observation_interval_seconds` and `reaggregation.target_bucket_seconds` from separate paths and never checks they agree. The schema pins them (`span_interval_and_series_length_disagree`), and that pin is what makes `rate × duration` reduce to the bucket's own source count — the load-bearing step in the floor-A reachability argument now published in README, `compile.py` and this spec. A schema relaxation would silently falsify all three with nothing failing. `ControlStageClauseIsUnexercised` is the pattern to copy. |
| 9 | low | rejected | Real that `test_the_declared_keys_are_the_ones_the_source_raises` is a regex over source text and so blind to a key built from a variable. Rejected on the low rule: no runtime defect was demonstrated, the `tearDownModule` check already covers the forward direction at runtime, and the proposed fix is a `_refuse()` wrapper refactor of every raise site — added complexity, not a direct correction. |
| 10 | low | patch | Confirmed: `README.md` documents the no-`-o` stdout path, `main()` branches on it, and both `run_cli` call sites pass `-o`, so the branch a first-time user hits is ungraded. Fix is one added case. |
| 11 | low | rejected | Real — the Spec Change Log heads "Four corrections" and lists five, ordered 1, 2, 3, 5, 4. Rejected under "reject any finding whose fix is to edit this build's spec". Corrected separately as clerical housekeeping, since the mis-ordering was introduced by this session's own step-03 edit rather than by the implementation. |
| 12 | low | rejected | Real — change-log item 1 says 703 tests, the Verification block says 705, and 40+84+54+101+95+160+119+52 = 705. Item 1 is the pre-amendment figure. Same rejection ground and same housekeeping correction as row 11. |
| 13 | low | rejected | Real — "the nine Python suites across the five check targets" cannot be right: calibration 1 + trace-replay 1 + probe 2 + conformance 1 + profiles 8 = thirteen Python suites, which is also what the thirteen `OK` lines are. Same rejection ground and housekeeping correction. |
| 14 | low | rejected | Real — the Verification block records the `go run ./cmd/profile-runner` check with its `bucket: 0` negative control twice, and the python3-absent skip twice, so a reader cannot tell one run from two. Introduced by this session's own step-03 edit. Same rejection ground and housekeeping correction. |
| 15 | low | rejected | Real — this spec's Execution task calls the golden sweep "the thirteen-surface check" while `test_profiles.py:25` and `AGENTS.md` both say fifteen; fifteen is correct. Rejected as a fix that edits this build's spec; corrected as housekeeping. |
| 16 | low | defer | `AGENTS.md`'s gate bullet opens "five stdlib-`unittest` suites" where it means five make *targets*, immediately before the clause saying check-profiles alone runs eight suites. Deferred because the fix edits an agent-context file. |
| 17 | medium | defer | Real forward marker with no ledger entry: the Makefile now carries both suite counts solely so `test_generate.py:1662`'s literal `seven suites` keeps matching, which means that assertion will silently match any future count. Recorded in prose in three places but, unlike this story's other two carried findings (entries 126 and 127), in no `deferred-work.md` entry — the kind of marker this project's pitfall list says to grep for before closing a story. |

**Patches applied and re-verified 2026-12-22 (`fcd272c`). All eight patch rows fixed; each
re-tested by this session rather than taken from the implementation's report.**

- Row 1 — `value == 0` widened to `value <= 0` under the **same** key, no new public surface.
  Re-tested: `demand.values[2] = -38` now refuses `bucket_carries_no_demand` naming the value;
  zero still refuses. The new case flips the sign back and asserts the same document compiles,
  so it cannot pass vacuously.
- Row 3 — all seven keys now published in `README.md` as a key/when table. Re-tested by
  grepping each key out of the rendered document; a new case mirrors the schema's own
  `test_the_document_carries_every_refusal_key_the_tool_can_raise`.
- Row 4 — the teardown now asserts only on a whole-module run, counted against
  `loadTestsFromModule`. **Mutation-checked, because weakening a coverage check is exactly the
  pitfall this project lists:** with an unreachable key injected, the full run FAILS naming it
  and the narrowed run passes. All four invocation forms verified.
- Row 5 — the write moved inside `main()`'s handled region. Re-tested: a bad `-o` path now
  prints one `REFUSED: [Errno 2] …` line and exits 1, traceback gone. `ZeroDivisionError`
  joined the caught tuple. **Residual, deliberately left:** a zero `demand.scale` still raises
  a raw `ZeroDivisionError` out of `compile_document` called directly. Unreachable through the
  CLI — the schema refuses `scale: 0`, and a hand-edited file is refused `content_hash_mismatch`
  first — and a loud crash on a state never shown reachable is correct behaviour rather than a
  defect, unlike row 1 where the tool silently produced a wrong profile.
- Row 6 — the `.0`-trim clause corrected in `compile.py` and `README.md`: Go reproduces the
  rule with `strconv.FormatFloat(f, 'f', -1, 64)` alone.
- Row 7 — `README.md` now states that the committed expected profile carries the generated
  banner *because the banner is part of the bytes being pinned*, is the one copy the banner
  does not govern, and is maintained by hand.
- Row 8 — `SchemaPropertiesThisCompilerRestsOn` asserts the
  `target_bucket_seconds` ↔ `observation_interval_seconds` pin by refusal key
  (`span_interval_and_series_length_disagree`); the rotting `scenario_schema.py:1595` citation
  is replaced by a pointer to that class.
- Row 10 — the no-`-o` stdout path now has a case. Re-tested: stdout is byte-equal to both the
  `-o` output and the committed expected profile.

**Gate after the patches: `make verify` exit 0, 13 `OK` blocks, `test_compile.py` 52 → 56
(`check-profiles` 705 → 709). Re-run after staging as well as before.**


**Superseded 2026-12-22 — the review risk below is discharged, and the paragraph is kept
dated rather than deleted so the record shows the gap existed and when it closed.** As first
implemented, no formal review pass had been run: the implementation session ended at
`make verify` green and neither `bmad-review` nor `bmad-code-review` was invoked, which this
project's pitfall list says to carry as a named risk. Both passes have since run — a
build-stage pass (14 findings, logged above) and the full four-layer `bmad-code-review` pass
(logged below) — so the risk is closed, not live. Nothing in the diff is concurrent: there are
no goroutines, channels or mutexes, so `make test-race` adds nothing here, and the Go tree is
untouched apart from being *read*.

### Code review pass, 2026-12-22 — `bmad-code-review`, all four layers

Blind Hunter, Edge Case Hunter, Verification Gap and Acceptance Auditor all ran; none was
skipped and none failed. Every claim was re-verified against the worktree by execution before
a verdict — several reviewer claims were sharpened in the process, and one turned out worse
than filed. CAP-7 stays explicitly incomplete and the zero-demand refusal stays a Story 9.14
blocker, on the user's instruction; the Acceptance Auditor independently confirmed both are
correctly held, and no finding proposed otherwise.

| # | Verdict | Route | Evidence |
|---|---------|-------|----------|
| C1 | **high** | patch | Three layers, each confirming by execution. The `value <= 0` guard from the previous round covers `demand.values` only; a non-positive **anchor** term silently compiles to a negative-rate profile that clears every floor and is written under a banner asserting the opposite. Re-verified here on all four factors — `denominator = -1`, `numerator = -200`, `scale = -1000`, `target_bucket_seconds = -10` each yield `['-18','-38','-38']`. No floor fires because `floors()` derives `1.0/rate`, which goes negative with the rate. Reachable on `compile_document`, the entry point this spec names 9.10 and 9.14 as callers of. |
| C2 | **high** | patch | A fractional `observation_interval_seconds` is truncated by `format_duration`'s `%d`. Verified: `10.5` renders `duration: "10s"` and a header reading `12 x 10s` while the floor verdicts were computed at the true 10.5; `0.5` renders `duration: "0s"` for all twelve stages, which `validateProfile` rejects. Silent wrong output, same class as C1 and on the same path. |
| C3 | **high** | patch | `observation_interval_seconds` and `reaggregation.target_bucket_seconds` are read as independent paths and never checked to agree. **Worse than filed:** the reviewers reported the floor-A argument being falsified; re-verified here, interval 10 against target 5 compiles to **double** the rate (`36` where the vector means `18`) at the stated 10 s duration, so the profile offers twice the scenario's demand. Row 8 of the earlier pass closed only the schema half of this. |
| C4 | **high** | patch | `PROFILES_SUITES` in `test_profiles.py` still lists five suites, omitting `test_compile.py`, `test_extract.py` and `test_generate.py`. Verified: `check_make_wiring` returns no error against a recipe with the compiler's line deleted, and the only assertion that the recipe runs it (`Wiring.test_the_gate_runs_this_suite`) lives *inside* the suite that then never runs — so 56 + 160 + 119 tests can go green-and-unrun at `make verify` exit 0. This is the same recurring omission as `COMMITTED_TOOLS`, which this story fixed one list over, and the guard's own comment names the failure mode. |
| C5 | medium | patch | `write_profile` truncates an existing file unchecked. Verified: compiling over `golden/expected-profile-worldcup98-day10360.yaml` rewrote it and reported success. It currently writes identical bytes only because the compiler is correct; a regressed compiler silently replaces the independent pin with its own output. |
| C6 | medium | patch | `README.md:586-588` claims regenerating that pin "is exactly the failure `test_the_compiled_profile_equals_the_hand_written_one` exists to catch". False, and verified so: that case compares the committed file against compiler output, so a regenerated file always matches and the case passes. The project's "self-consistency asserts almost nothing" pitfall, landing on the one artifact whose purpose is independence. Pairs with C5, which is what makes the regeneration possible. |
| C7 | medium | patch | `compile.py:220` still carries the `.0`-trim clause while `README.md:599` now contradicts it correctly. **Triage row 6 of the earlier pass recorded this as corrected in both files; only the README was.** Verified by grep. Recorded here as an error in that log, not only in the code. |
| C8 | medium | patch | `README.md:620` and `compile.py:321` publish the composed-floor band as `[1, 1.111)` with no statement of the predecessor it depends on, while `test_compile.py:442` and this spec pin `[1, 1/0.95)` = `[1, 1.0526)`. The band is `[1, 1/(1−prev_wake))` and moves with the predecessor's rate; `1.111` holds only for the unknown-predecessor first stage, so the published figure is the one the suite's own fixture contradicts. `AGENTS.md` tells readers to consult this README before quoting a figure. |
| C9 | medium | patch | `test_the_emitted_keys_are_a_subset_of_the_runners_json_tags` scrapes `json:"…"` from the whole of `main.go`. Verified: `rate`/`duration` are carried by `Stage` (`:380-381`), `NamedStage` (`:394-395`), `RampStage` (`:406`) and two more structs, so a rename on `Stage` alone — the only struct `Profile.Stages` decodes into — leaves the case green while every compiled profile becomes a hard parse error. |
| C10 | medium | patch | `tearDownModule` returns early on `len(EXECUTED) < declared_here`, and a skipped test never reaches `Case.setUp`, so one future `skipUnless` silently disables the refusal-key coverage check on a full run — the weakening the earlier row 4 was mutation-checked against. |
| C11 | medium | patch | Raw exceptions escape the component's keyed-refusal guarantee on the library path: `numerator = 0` → `ZeroDivisionError`, fractional `target_bucket_seconds` → `TypeError` out of `Fraction`, `values[0] = 10**400` → `OverflowError`, non-list `demand.values` → `TypeError`, and a `SyntaxError` in the floor file escapes `the_floor_definitions_are_not_readable`. All verified. Graded below C1–C3 because each fails loudly rather than publishing a wrong profile. |
| C12 | low | patch | `test_every_stage_of_every_accepted_vector_clears_every_floor` globs the vectors but hardcodes `if name == ON_THE_EDGE: continue`, so a second zero-demand vector errors instead of being handled — defeating the globbing. |
| C13 | low | patch | Nothing reads the emitted header's anchor-formula numbers back against the scenario; verified no such assertion exists. For the pinned vector `scale` is 1000 and `denominator` is 1, so swapping the two is invisible in the committed bytes, and that line is what a reader checks the rates against. |
| C14 | low | patch | The `golden/` sweep filters `(".json", ".yaml")` while its docstring claims the directory is swept so a later file is covered without anyone remembering. A `.yml` or extensionless file still escapes — the exact failure this story had to patch for `.yaml`. Only `.json` and `.yaml` are present today (50 and 1). |
| C15 | low | patch | `test_no_committed_tool_reads_a_path_under_cmd`'s failure message still reads "The compiler is the one place the two representations meet", naming a `cmd/` exception this story deliberately did **not** grant now that `compile.py` is in `COMMITTED_TOOLS` and holds no such path. The comment above the tuple was updated; the message beneath it was not. The project's "update the directing artifact too" pitfall. |
| C16 | medium | defer | No automated check loads a compiled profile through the runner's own `yaml.UnmarshalStrict` + `validateProfile`; verified that no `.go` file references `expected-profile` or `profiles/golden`. The fix is a Go case under `cmd/`, which this story's Never-list forbids. Filed as ledger entry 130 and assigned to Story 9.10. C9's narrowing closes the rename case meanwhile, but still parses no YAML. |
| C17 | medium | defer | A compiled profile carries its `scenario_id` and `content_sha256` only in YAML comments, so no consumer reading it as data can trace it to its scenario, nor to the capacity record behind its anchor. Correct for the runner — strict unmarshalling admits no extra key — but a real gap for 9.10. Ledger entry 131; the sidecar-vs-`metadata`-field choice edits `cmd/` and needs its own spec. |
| C18 | low | rejected | The story's frontmatter read `done` while `sprint-status.yaml` read `review`, and a superseded paragraph asserted no review pass had run beside a table of one. Rejected as fixes that edit the spec under review, then corrected as clerical housekeeping: the frontmatter is back to `in-review` (the review is still in flight), the stale figures in the Verification block are dated, and the superseded paragraph is kept but marked discharged rather than deleted, so the record shows the gap existed and when it closed. |
| C19 | low | rejected | An empty `demand.values` still renders a stage-less `stages:`. Unchanged verdict from the earlier pass: the schema refuses it, the runner refuses the output cleanly, and the fix needs a new declared key. Re-confirmed by the Acceptance Auditor as cosmetic. |

**Patches applied and re-verified 2026-12-22 (`c4c247b`). All fifteen patch rows fixed; every
one re-tested here by execution, not read off the report — the previous round's row 6 is why.**

- C1 — the guard moved onto the **computed rate**, so one check subsumes the demand value and
  all four anchor terms. Re-verified: `denominator = -1`, `numerator = -200`, `scale = -1000`
  and `values[2] = -38` all refuse `bucket_carries_no_demand`; `target = -10` is caught a step
  earlier by the new width pin. The unmutated vector still compiles to `['18','38','38']`, so
  the guard is not refusing everything.
- C2 — a fractional or non-positive interval refuses
  `the_observation_interval_is_not_a_positive_whole_number_of_seconds`. Re-verified at 10.5
  and 0.5, the two cases that previously rendered `"10s"` and `"0s"`.
- C3 — the width pin is enforced: interval 10 against target 5 refuses
  `the_target_bucket_width_is_not_the_observation_interval` instead of compiling to double the
  rate.
- C4 — `PROFILES_SUITES` gains all three missing suites. **Mutation-checked:** against a recipe
  with the compiler's line deleted, `check_make_wiring` now reports "that suite is green and
  unrun", where it previously returned no error at all.
- C5 — `write_profile` refuses an existing path (`the_output_file_already_exists`).
  Re-verified by compiling over the committed pin: refused, and the pin is byte-unchanged.
- C6 — the README now says plainly that **no suite can catch a regenerated pin**, because the
  equality case compares the committed file against compiled output and a regenerated file
  matches by construction; it names the overwrite refusal and commit review as what actually
  protect it.
- C7 — the `.0`-trim clause is gone from `compile.py` (verified by grep: 0 occurrences there,
  the corrected wording only in the README). The implementation confirmed the earlier
  mis-report's cause: a string replace that silently did not match, with an assertion satisfied
  by a sibling edit.
- C8 — the band is published as `[1/D, 1/(D − prev_wake))` in both files, giving `[1, 1.0526)`
  for the suite's 20 req/s fixture and `[1, 1.111)` only for the unknown-predecessor first
  stage. The two files and the suite now agree.
- C9 — the tag scrape is scoped to the `Stage` struct body, with a guard that fails if that
  struct is not found and an assertion that the regex has not run past into `RampStage`.
- C10 — the teardown counts attempts in `Case.run` rather than `setUp`, because `run` is
  entered for a skipped test and `setUp` is not. **Mutation-checked in the combination that was
  missing:** a full run *with a skip present* still fails on an unreachable declared key, while
  a narrowed run stays quiet.
- C11 — every arithmetic failure is now one keyed refusal: `numerator = 0`, a fractional anchor
  term, `10**400` and a non-list or empty series each come back with a key rather than a raw
  `ZeroDivisionError`, `TypeError` or `OverflowError`. A broken floor file carries
  `the_floor_definitions_are_not_readable` like an absent one.
- C12, C13, C14, C15 — the all-vectors floor case catches the refusal instead of hardcoding a
  filename; the header's four anchor numbers are asserted against the scenario position by
  position, with `scale != denominator` asserted first so their order is genuinely tested; the
  `golden/` sweep now reads every file with no suffix filter; and the `cmd/` guard's message no
  longer claims an exception for the compiler.

**Five new refusal keys were added** — the one place this round went beyond "no new public
surface". Each is in `COMPILER_REFUSAL_KEYS`, published in the README's key table (verified by
grep) and raised by some case, which the coverage teardown enforces. Accepted deliberately: the
alternative was overloading `bucket_carries_no_demand` to mean four unrelated things, and this
component's whole design is a closed, published key set.

**Gate after the patches: `make verify` exit 0, 13 `OK` blocks, `test_compile.py` 56 → 63
(`check-profiles` 709 → 716).** The runner parse check was not re-run: the committed profile is
byte-unchanged, so those are the same bytes already verified to decode under
`yaml.UnmarshalStrict`.

**Decisions taken on the review, 2026-12-22 (user).**

- **The five new refusal keys are accepted.** They are the one place this round added public
  surface, and the alternative was overloading `bucket_carries_no_demand` to carry four
  unrelated meanings. Each is in `COMPILER_REFUSAL_KEYS`, published in `README.md`'s key table
  and raised by some case, which the coverage teardown enforces.
- **Both deferrals are accepted, and both are now binding acceptance gates on Story 9.10**
  rather than advisory ledger notes: runner-decoder compatibility must be demonstrated by an
  automated check (entry 130), and a replay artifact must be machine-traceable to the scenario
  it replayed (entry 131). No replay-fidelity result may be accepted until both are met. The
  gates are recorded against Story 9.10 in `epic-9-context.md` as well as in the ledger, so the
  directing artifact carries them and not the ledger alone.
- **CAP-7 remains explicitly incomplete.** Its labelled-control-stage clause is unexercised
  because no schema field declares one, and shipping this compiler does not close it. Entry 127
  stands, `README.md` and `AGENTS.md` both state the clause unexercised, and
  `ControlStageClauseIsUnexercised` fails if a control-stage field ever appears without this
  being revisited. CAP-7 must not be marked done on the strength of this story.

**Process note carried out of this pass:** two of the earlier round's triage rows (6 and, partly, 7–8)
were written from the implementation's report rather than from the file, and row 6 was wrong as a
result — the clause it recorded as corrected in two files was corrected in one. Every row above was
verified by execution or by reading the file. The lesson is the one already in this project's
pitfall list, reached from the other direction: a report that a fix landed is not evidence it landed.

## Design Notes

The conversion is exact integer arithmetic, verified against a committed vector: `accept-worldcup98-day10360-lookup-gap` carries `demand.values[0] = 900` at `scale: 1000` with a 200-count anchor over 10 s buckets, and its own `source_counts` sum to 180 requests in that bucket — so `900 * 200 / (1000 * 1 * 10) = 18` req/s reproduces the raw series exactly. Deriving the rate from the anchor rather than from the raw counts is what makes the compiler a function of the *derived* series, which is the one a synthetic scenario also carries.

**One of the three accepted vectors is uncompilable, and that is the honest result.** `accept-worldcup98-day10362-on-the-edge.json` opens with ten genuinely zero source counts, so bucket 0 is zero demand; `validatePositiveRate` rejects `rate <= 0` outright, with no lower bound beneath it. The runner has no way to express "hold no traffic for one bucket". Compiling it would require inventing a floor rate, which this component forbids, or dropping the bucket, which would silently shorten the window and change what was measured. So it is refused and the gap is reported upward — CAP-7 already says a runner that cannot carry a compiled scenario is a finding for the runner's own spec. Expect roughly a third of real quiet-stretch windows to hit this once a corpus exists; that frequency is itself worth reporting.

Why the floors bite here and not in `trace-replay/`: a 1 s observation resolution makes every stage 1 s, which clears floor B (100 ms) but sits on floor A for any rate below 1 req/s. An anchored-down quiet stretch is therefore exactly where this refuses — the refusal is the story's point, not an edge case.

**Corrected during verification (2026-12-22): which floor a *validated* file can reach.** Because the schema pins the target bucket width to the observation interval, `rate * duration` reduces to the bucket's own source count, so the two reachability questions answer differently. Floor B is unreachable from any validated scenario (the interval is a whole number of seconds; the wake period is 100 ms). Floor A is reachable, but only through an anchor whose numerator does not divide `scale * denominator` — `clarknet`'s 300 against a scale of 1000 floors one source count to 3 milli-units and so to 0.18 req/s over a 5 s stage, where the request interval is 5.56 s. Under `worldcup98`'s 200-count anchor the division is exact, nothing is lost, and no non-zero bucket can breach floor A. So the anchored-down quiet stretch the frozen note points at is real, and it is the *anchoring floor's rounding loss* that puts it below the pacing floor, not the observation resolution on its own.

**Implemented, 2026-12-22. What the implementation found, beyond the spec's own predictions.**

*   **Every prediction in the frozen Design Notes reproduced.** `accept-worldcup98-day10360-lookup-gap`
    compiles to twelve 10 s stages opening at `rate: 18`, and that rate times its duration is
    exactly the 180 requests its own first ten raw 1 s counts sum to — the test ties each
    bucket back to the source series rather than to the compiler.
    `accept-clarknet-day9375-floor-rounding` compiles to `19.98, 55.98, 75.96, 75.96, 112.2,
    159.96, 201, 39.96`, the first three exactly as the spec states.
    `accept-worldcup98-day10362-on-the-edge` is refused `bucket_carries_no_demand`, as
    predicted, and the suite reads `validatePositiveRate`'s `rate <= 0` out of the runner's own
    source so the refusal is grounded rather than asserted.
*   **clarknet is the better arithmetic witness, and the suite uses it as one.** Its buckets
    were floored on the way *into* capacity units, so the compiled rate is strictly below the
    raw count for most buckets — by less than one source count each, never above. A compiler
    that reached past the derived series to the raw counts would score *exact* there, so that
    case is what proves the compiler is a function of the derived series, which is the one a
    synthetic scenario also carries.
*   **The floors were reused with teeth, not merely imported.** `compile.py` loads
    `trace-replay/gen-trace.py` by path and calls `floors()`; the suite injects a stand-in
    module whose verdict differs and asserts the *compiler's* verdict changes with it, so
    "reused" is demonstrated rather than claimed. The suppression case asserts which
    alternative wins: for a stage below floor A the raw composed inequality is True, the
    reported `below_composed_floor` is False, and the key that comes back is floor A's.
*   **The composed floor's reachable band is narrow and now pinned.** At a 1 s interval it
    fires for a rate in `[1, 1/0.95)` against a known 0.05 s predecessor wake period, and the
    suite pins both sides of that band. It is a consequence of the two definitions, not a
    threshold anyone chose.
*   **Seven refusal keys, and the suite proves none of them is decorative.** A module-level
    teardown asserts the set of keys actually raised by the suite equals
    `COMPILER_REFUSAL_KEYS` exactly — verified to have teeth by injecting an unreachable key
    and watching the gate fail. A complementary case parses the source and asserts nothing is
    raised under an *undeclared* key. The two sets are asserted disjoint from
    `scenario_schema.REFUSAL_KEYS`, which is never extended.
*   **The manifest guard is a `git grep`, so it only bites once the file is tracked — and it
    bit.** `test_scenario_schema.py`'s `test_no_tool_in_the_repository_writes_the_manifest`
    runs `git grep -l expected.json -- Benchmark` against a closed allow-list. `make verify`
    was green while `test_compile.py` was untracked and failed on the first run *after* the
    commit, because the suite's docstring explained in prose that it does not read the
    manifest — and naming it is what the check forbids, whatever the sentence says about it.
    Fixed by describing the manifest without naming it. **Process note for later stories in
    this component: run the gate again after staging, not only before.** Any check built on
    `git grep` is blind to an uncommitted file, and this component has two of them.
*   **Two tools were registered into a guard that had silently lost them.** `COMMITTED_TOOLS`
    in `test_scenario_schema.py` listed four names; `extract.py` (9.6) and `generate.py` (9.7)
    had both shipped unswept by the "reads nothing under the runner's directory" check. All
    three are now listed, `compile.py` included, with **no** exception granted — it needs no
    such path, because the floor definitions live in `trace-replay/` and only the *test* file
    parses the runner's source.

## Verification

**Commands:**
- `cd Benchmark && make check-profiles` -- expected: **eight** suites pass (seven before this story added its own -- see the Spec Change Log); with `python3` absent, the skip notice and exit 0.

**Run 2026-12-22, all green. Each line is one check, recorded once; where a check was run
twice -- by the implementation and again independently during task verification -- the line
says so rather than appearing twice.**
- `make verify` -- exit 0, run twice: once as implemented, and again after task verification
  added two cases (`test_compile.py` 50 -> 52, and later 56 after the code-review patches).
  13 `OK` blocks, one per Python suite: the five
  check targets run thirteen suites between them (calibration 1, trace-replay 1, probe 2,
  conformance 1, profiles 8), and `check-profiles` is eight of the thirteen (705 tests at that
  point, 709 after the code-review patches). The
  Go build, vet, gofmt and test run before them and print no `OK` block. Both added cases were
  mutation-checked: dropping the fixture's hash re-stamp makes the schema refuse it and the
  reachability case error, and raising the fixture's demand back above the floor fails both.
- `make check-profiles` with `python3` off `PATH` -- prints the skip notice naming the
  scenario-to-profile compiler, exit 0. Run twice, independently.
- `go run ./cmd/profile-runner --profile profiles/golden/expected-profile-worldcup98-day10360.yaml --control-plane-addr http://127.0.0.1:9`
  -- the compiled profile loads and validates with **no** unknown-field error and **no**
  short-stage warning; the run fails only at the first HTTP call, which is after the
  client-side load/validate loop. Negative control: injecting one stray `bucket: 0` key makes
  the same command fail with `json: unknown field "bucket"`, so the strict-unmarshalling check
  is live rather than vacuous. Nothing under `cmd/` was changed to run this. Run twice,
  independently.
- `python3 -I profiles/compile.py profiles/golden/accept-worldcup98-day10360-lookup-gap.json -o <tmp>`
  twice into separate files -- byte-identical to each other and to
  `profiles/golden/expected-profile-worldcup98-day10360.yaml`.
- The gate was also re-run **after staging**, because two checks in this component are
  `git grep`-based and are blind to an untracked file: the implementation's first green run
  was measured while `test_compile.py` was untracked, and the first run after committing
  failed. Re-run after staging, not only before.

- `cd Benchmark && make verify` -- expected: the full gate green from a cold checkout with no archive.
- `cd Benchmark && python3 profiles/compile.py profiles/golden/accept-worldcup98-day10360-lookup-gap.json -o /tmp/p.yaml && diff /tmp/p.yaml profiles/golden/expected-profile-worldcup98-day10360.yaml` -- expected: no difference.
