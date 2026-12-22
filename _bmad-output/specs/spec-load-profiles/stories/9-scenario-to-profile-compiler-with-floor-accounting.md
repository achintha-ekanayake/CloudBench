---
title: 'Scenario-to-profile compiler with floor accounting'
type: 'feature'
created: '2026-12-22'
status: 'ready-for-dev' # draft | ready-for-dev | in-progress | in-review | done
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
- [ ] `Benchmark/profiles/compile.py` -- the compiler: validate via `scenario_schema`, derive per-bucket rates in exact arithmetic, apply the three reused floor predicates, refuse a measurement-carrying stage below any, emit the `stages:` profile -- the story's deliverable.
- [ ] `Benchmark/profiles/golden/expected-profile-worldcup98-day10360.yaml` -- hand-written expected output for one accepted vector, committed and generated by nothing -- byte-identity must be pinned against an independent artifact, not against a second call to the same code.
- [ ] `Benchmark/profiles/test_compile.py` -- grade the matrix: the arithmetic against hand-computed values, each refusal by key, floor-C suppression, the hand-written expected profile, and that every scenario field path the compiler declares resolves in a committed vector.
- [ ] `Benchmark/profiles/test_compile.py` -- assert the emitted key set is a subset of the runner's own json tags, parsed from `main.go` -- `UnmarshalStrict` turns a stray key into a parse failure the suite would otherwise miss.
- [ ] `Benchmark/profiles/test_scenario_schema.py` -- add **three** names to `COMMITTED_TOOLS` — `extract.py`, `generate.py` and `compile.py` — and grant **no** `cmd/` exception -- `compile.py` needs no path under `cmd/` (only `test_compile.py` parses `main.go`, and test files are never swept), so the guard stays strictly stronger. Rechecked 2026-12-22 after 9.7 merged: the tuple still lists only the original four, so **both** 9.6's `extract.py` and 9.7's `generate.py` are unswept by this guard. The omission has now recurred twice, which is worth saying in the commit message.
- [ ] `Benchmark/profiles/test_profiles.py:788` -- widen the `golden/` autoscaler sweep from `.json` to include the new `.yaml` -- every existing golden sweep filters `.json`, so the expected profile would silently escape the thirteen-surface check.
- [ ] `Benchmark/Makefile` -- add `test_compile.py` to `check-profiles` and extend the target's description and skip notice.
- [ ] `Benchmark/profiles/README.md` -- document the compiler, the floor accounting, that the compiled profile is generated output, that CAP-7's labelled-control-stage clause is unexercised, and that one of the three accepted vectors is uncompilable because the runner cannot hold a zero rate.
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

## Review Triage Log

## Design Notes

The conversion is exact integer arithmetic, verified against a committed vector: `accept-worldcup98-day10360-lookup-gap` carries `demand.values[0] = 900` at `scale: 1000` with a 200-count anchor over 10 s buckets, and its own `source_counts` sum to 180 requests in that bucket — so `900 * 200 / (1000 * 1 * 10) = 18` req/s reproduces the raw series exactly. Deriving the rate from the anchor rather than from the raw counts is what makes the compiler a function of the *derived* series, which is the one a synthetic scenario also carries.

**One of the three accepted vectors is uncompilable, and that is the honest result.** `accept-worldcup98-day10362-on-the-edge.json` opens with ten genuinely zero source counts, so bucket 0 is zero demand; `validatePositiveRate` rejects `rate <= 0` outright, with no lower bound beneath it. The runner has no way to express "hold no traffic for one bucket". Compiling it would require inventing a floor rate, which this component forbids, or dropping the bucket, which would silently shorten the window and change what was measured. So it is refused and the gap is reported upward — CAP-7 already says a runner that cannot carry a compiled scenario is a finding for the runner's own spec. Expect roughly a third of real quiet-stretch windows to hit this once a corpus exists; that frequency is itself worth reporting.

Why the floors bite here and not in `trace-replay/`: a 1 s observation resolution makes every stage 1 s, which clears floor B (100 ms) but sits on floor A for any rate below 1 req/s. An anchored-down quiet stretch is therefore exactly where this refuses — the refusal is the story's point, not an edge case.

## Verification

**Commands:**
- `cd Benchmark && make check-profiles` -- expected: seven suites pass; with `python3` absent, the skip notice and exit 0.
- `cd Benchmark && make verify` -- expected: the full gate green from a cold checkout with no archive.
- `cd Benchmark && python3 profiles/compile.py profiles/golden/accept-worldcup98-day10360-lookup-gap.json -o /tmp/p.yaml && diff /tmp/p.yaml profiles/golden/expected-profile-worldcup98-day10360.yaml` -- expected: no difference.
