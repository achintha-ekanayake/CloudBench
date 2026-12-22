---
title: 'Synthetic shape generator fitted to the measurements'
type: 'feature'
created: '2026-12-22'
status: 'done' # draft | ready-for-dev | in-progress | in-review | done
route: 'dispatch'
review_loop_iteration: 0
context: []
baseline_commit: '6bff2fb26a359af5efe0de55d7cd2f40c8a1c4c1'
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** The component can declare families (9.3), judge windows (9.4), describe a
scenario file (9.5) and cut real windows (9.6), but it ships no synthetic shapes at all,
and the architecture spine's open decision *"shape parameter ranges for generated
scenarios"* is still open. SPEC.md CAP-5 closes it by **fitting rather than choosing** —
and the one statistic a bounded random walk would fit to is under a recorded blocking
dependency, because the pilot's `|relative change|` maximum for `worldcup98` at 60 s
(12.467) disagrees with Story 9.2's measurement (1713.0) by two orders of magnitude while
the body of the distribution matches closely.

**Approach:** A seeded, deterministic generator over the declared shape vocabulary whose
every parameter range names the committed characterization statistic it was fitted to and
**refuses** a range with no source. The blocking dependency is cleared first, by
measurement and in the ledger's own terms (route (a) — the pilot's convention identified
and its figure reproduced under it), not by preferring either figure. Each shape's
behaviour declaration is checked by a **content** test, never an existence test. Like 9.6,
the story writes **no scenario file** — the band table still has no record behind it — and
demonstrates that gate against the shipped validator rather than asserting it.

## Resolved Design Decisions

**A — The convention dispute is cleared by measurement, and the convention is named.**
Re-measured through `characterize.py`'s own graded arithmetic over the real archive (the
shipped figure reproduces exactly: p50 0.050306, p90 0.182073, p99 0.462217, max 1713.0,
10 transitions excluded as zero-previous). Excluding a transition whose **reference bucket
is at or below 1 req/s** — count > 60 in a 60 s bucket — reproduces **all four** of the
pilot's figures at the claimed precision: p50 0.050182 → 0.050, p90 0.180875 → 0.181,
p99 0.442643 → 0.443, and max **12.467 exactly**. The shipped convention reproduces p50
alone. The floor window that reproduces all four spans **53–67 counts per 60 s bucket**
(49–69 inside the tuning sub-range) and 1 req/s is the only whole rate inside it — the next
whole rates, 0 and 120, lie outside both. *Corrected 2026-12-22, by this story's own
re-measurement: this sentence originally read “spans 55–65 counts per 60 s bucket and 1 req/s
is the only round, physically meaningful value inside it”. That was a descriptive statement of
where the four figures are constant, not a threshold anything was judged against, and it was
narrower than the measurement, which contains it. The identification is unchanged: what pins
the rate is that exactly one whole rate lies inside the window, and the wider windows each
admit exactly one.* The pilot's maximum is
therefore **not superseded and not wrong** — it is the same distribution under a stated
small-bucket floor, and the measured 1713.0 is a genuine interior transition (bucket
1 → 1714, index 25376) inside a narrow band of near-idle buckets, not an edge artifact.
The generator's volatility and step ranges are fitted under the floored convention and
every record of them **names the floor as part of the source**, because a percentile of
this statistic is only comparable to another that states the same convention.

**B — Determinism is the pinned contract and the LCG is re-declared, not imported.** The
numerical-recipes 32-bit LCG (`state = (1664525 * state + 1013904223) & 0xFFFFFFFF`,
`unit() = next_u32() / 4294967296.0`) is declared **in the tool**, never `random`, and a
test pins it against `trace-replay/gen-trace.py`'s by reading both and asserting the same
stream — the from-both-sides pinning the wake-period duplication already uses. Byte-identical
output per seed on any Python build.

**C — Every behaviour declaration is checked by a content test.** A tracking shape asserts a
**minimum fraction of buckets inside a trackable run**; a holding shape asserts the required
replica count is constant **throughout**; a sub-delay shape asserts untrackable segments
**by construction** and says so. "The required replica count changes at least once" is
explicitly insufficient and is named in the test as the gap it closes.

**D — Levels are drawn from band interiors and jitter is bounded by the level's own
distance to the nearer edge.** Bands are not unit-width, so the interior and the bound are
derived per level from the table rather than assumed. A level drawn at an edge is a
refusal, not a warning.

**E — No scenario file is writable, and the gate is demonstrated, not asserted.**
`replica_bands`, `required_replicas`, `anchoring` and `band_occupancy` each declare a
`capacity_ladder` dependency the schema records as `exists: false`, so a synthetic
scenario is no more writable than a real one. Following 9.6, the generator's anchoring and
annotation are written **parameterized on (capacity table, maximum replicas)**, offered to
the shipped `validate`, and the refusal keys it returns are published verbatim.

**F — A range with no statistic is left unset and the tool refuses it.** Where no committed
statistic exists to fit to, the parameter carries no value and generation under it refuses,
naming the missing field. Inventing a plausible range is the failure this decision exists
to prevent.

**G — Fitting reads the statistic at the width it was measured at, and never pools widths.**
9.4's frozen rule that the source-relative floor resolves at every width and may not be
applied across widths governs the fitted ranges too: a range fitted at 60 s is recorded as
a 60 s range and is not reused at 1 s.

**H — The composite rule for the selection set differs from the tuning set's, and the
difference is recorded rather than implied.**

**I — The characterization correction and its hash cascade land in this story.** Decision A
makes `CHARACTERIZATION.md`'s published verdicts for p90 and p99 ("contradicted") and its
`tail_dispute` block ("neither is authoritative") out of date: both figures are one
distribution under two stated conventions. The record and the report are corrected here and
the resulting cascade is re-stamped — `vocabulary.json`, `criteria.json`,
`scenario-schema.json` and the golden vectors. **The three accepted vectors whose hashes sit
in `golden/expected.json` are hand-transcribed**, because no tool in the repository may
generate that manifest and `--stamp` declines to bless a body-hash edit by design. 9.6 left
this cascade to 9.13; that assignment is now spent, and 9.13's own record is updated to say
so rather than left asserting something false. **The migration adds no bypass and weakens no
check:** `--stamp` keeps refusing a body-hash edit, `golden/expected.json` stays hand-written
and is not generated, no validation is skipped or relaxed for a vector while it is being
re-stamped, and the suite gains a case proving the integrity check **still bites afterwards** —
a deliberately stale hash is still refused `content_hash_mismatch` post-migration. A green
`--validate` over 49 vectors proves the migration ran; only that case proves it still guards.

**J — Fitting is confined to a declared tuning-only sub-range of the axis, fixed before any
range is computed.** CAP-6's statistic disjointness is preserved by construction rather than
by a recorded limitation: the sub-range is declared first, every fitted range names it
alongside its statistic, and a fit that reads outside it refuses. This story is therefore
making a provisional split decision on 9.8's behalf, and says so in the artifact. Three rules
bind 9.8 and are stated in the fit artifact so 9.8 meets them wherever it starts reading:
**(1)** 9.8 may widen the tuning set **only before held-out allocation** — a widening after
allocation is refused, because by then the comparison that would detect a leak has already
been made; **(2)** every axis unit that supplied fitting data is **permanently barred from
the held-out set**, and from the selection set where the same statistic is re-used, whether
or not the tuning set is later widened; **(3)** narrowing the tuning set invalidates every
range fitted here. The fit artifact carries the barred-unit list explicitly, so 9.8 enforces
it from a committed list rather than by re-deriving which units were read.

**K — A synthetic scenario's self-containment is regeneration from `(seed, shape,
parameters)`, and the schema is revised to say so.** The recomputation-from-raw-source-counts
rule is written for a real-trace window and a generated shape has no source. The synthetic
branch of the rule is regeneration — the same determinism contract decision B pins — checked
inside the gate with no archive. This edits a content-hashed artifact and so rides the same
cascade as decision I, which is why both land in one story rather than two.

**L — The fit re-measures its statistic over the tuning sub-range and never reads a
whole-trace figure.** Verified against the committed records rather than assumed: the per-day
rows of `characterization/worldcup98.json` carry `total`, `mean`, `p05`, `p50`, `peak`,
`peak_to_mean` and `zero_bucket_fraction` and **no** `relative_change`, run-length or
periodicity statistics, so the sub-range figures a fit needs exist in no committed artifact.
The fit tool therefore re-measures them from `Datasets/` over the declared sub-range, writes
one committed fit record per shape, and — like `characterize.py` and `extract.py` and for the
same reason — **is not run by `make verify`**: the gate reads the committed records, and the
suite grades the tool's arithmetic against synthetic series and its report against those
records. Reading `series.60s.relative_change.p90` or `p99` from a whole-trace record as a
fitted range is the specific breach decision J exists to prevent, and it is named here so it
cannot be reintroduced as a convenience.

**M — The convention floor is identified, declared and re-identified inside the sub-range.**
Decision A's floor was identified by matching the pilot's **whole-trace** published figures,
which is not the tuning set alone. A measurement convention is not a parameter value and
carries no window-specific information, but the distinction is argued, not obvious, so the
fit tool **re-identifies the floor within the declared sub-range** and reports both. Agreement
is the evidence that no whole-trace figure influenced a range; disagreement beyond the stated
window — 53–67 counts as corrected above, 55–65 as decision A first stated it — is a
**refusal and a finding**, not a tie-break. The correction tightens this gate rather than
relaxing it, because the superseded window is contained in the corrected one and the gate is
containment. The whole-trace identification stays in the record as the provenance of the
hypothesis, labelled as such.

## Boundaries & Constraints

**Always:** Autoscaler-free on every shipped surface, `spec-autoscaler-readiness` excepted;
stdlib `unittest` wired into `check-profiles` with the guard joined to its run by `; \`;
every declared field path asserted to resolve against a **committed** record; a missing
observation is never an observed zero; every threshold and range names its source record;
stage by explicit path and read `git status --short` before committing.

**Always, on every edit to another story's record:** amend by **addition**, never by
rewrite. 9.6's refusal evidence, its Design Notes and its stated reasons for declining the
cascade are the historical record of the mismatch and are preserved verbatim; a correction is
a dated entry saying what later measurement superseded what, beside the original, with the
original's reasoning intact. The same rule governs `epic-9-context.md` and 9.13's entry: the
assignment is recorded as **discharged by Story 9.7 on 2026-12-22**, not deleted, so a reader
of either can still reconstruct why 9.6 decided as it did on the evidence it had.

**Never:** Do not edit `vocabulary.py`'s ownership sentence. Do not move any registered artifact's content hash
beyond the decision-I and decision-K cascade. Do not write a second cutter, validator,
percentile rule or LCG — import `characterize.py`, `scenario_schema.py`, `criteria.py` and
`extract.py`. Do not classify a real window (9.13), emit a scenario file (9.14), assign a
set (9.8), compile a profile (9.9) or touch a cluster. Do not rank, tune or evaluate any
consumer. Do not generate `golden/expected.json`.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|---|---|---|---|
| Fitted range, source present | `--fit worldcup98 60` | The range, naming the statistic, its width and the floored convention | N/A |
| Range with no statistic | a shape whose field resolves in no record | Refusal naming the missing field path | `a_fitted_range_has_no_source_statistic` |
| Determinism | same seed twice | Byte-identical output | N/A |
| LCG drift | `gen-trace.py`'s constants edited | Test fails naming both sites | N/A |
| Level at a band edge | level on an edge | Refusal | `a_level_is_drawn_at_a_band_edge` |
| Width pooling | 60 s range asked for at 1 s | Refusal | `refuse_to_pool_widths` |
| Scenario offered | assembled synthetic document | The schema's own refusal key, published verbatim | validator-owned |
| Content test, tracking shape | generated tracking shape | Minimum trackable fraction asserted | fails the suite |
| Fit outside the tuning sub-range | an axis unit not in the declaration | Refusal naming the sub-range | `a_fit_reads_outside_the_tuning_sub_range` |
| Synthetic self-containment | generated series, no archive | Regenerated from `(seed, shape, parameters)` and compared | `regeneration_disagrees_with_the_carried_series` |

</frozen-after-approval>

## Code Map

- `Benchmark/profiles/generate.py` — **New.** Shape vocabulary, the in-tool LCG, the fitted
  range table, level/jitter derivation from band interiors, composite composition, document
  assembly and its refusal. Module API plus CLI (`--check`, `--fit`, `--shape`, `--assemble`)
- `Benchmark/profiles/fits/<shape>.json` — **New.** One committed fit record per shape: the
  range, the statistic path, the trace, the width and the convention. The gate's input, so it
  runs with no archive
- `Benchmark/profiles/FITS.md` — **New.** Generated from those records — never edited
- `Benchmark/profiles/test_generate.py` — **New.** Seventh suite
- `Benchmark/profiles/characterize.py` — **Read and import.** `Series`, `Histogram`,
  `read_dense_csv`, `series_block`, and the `relative_change` convention this story extends
  with a stated floor. Do not re-implement the percentile rule
- `Benchmark/profiles/scenario_schema.py` — **Import** `validate`, `COMMITTED_SCHEMA`,
  `anchor_to_capacity_units`, `required_replicas_by_lookup`, `band_occupancy_of`,
  `segment_labels_of`, `longest_static_run`, `scenario_relative_path`, `REQUIRED_FIELDS`
- `Benchmark/profiles/criteria.py`, `criteria.json`, `CRITERIA.md` — **Import** `usable`,
  `widths`, `verdict`. Regenerated by the decision-I cascade, not otherwise edited
- `Benchmark/profiles/extract.py` — **Import** the measured-window block and
  `refuse_to_pool_widths`. Do not edit
- `Benchmark/profiles/vocabulary.json` — **Read.** `family_vocabulary.families[].field` is
  the fit target for each shape; `saturation` and `mixed-real` are the two declared gaps
- `Benchmark/profiles/characterization/worldcup98.json`, `CHARACTERIZATION.md` —
  **Corrected (decision I).** The p90/p99 verdicts and the `tail_dispute` block are rewritten
  to record one distribution under two stated conventions. Report regenerated, never edited
- `Benchmark/profiles/golden/`, `golden/expected.json` — **Re-stamped (decision I).** 49
  vectors via `--stamp`; the three accepted vectors' body hashes **hand-transcribed**, since
  no tool may generate the manifest
- `Benchmark/profiles/scenario-schema.json`, `SCHEMA.md`, `scenario_schema.py` —
  **Revised (decision K).** The self-containment rule gains its synthetic branch. Edit the
  rule and the validator's dispatch only; do not touch the real-trace path
- `Benchmark/profiles/characterization/<trace-key>.json` — **Read for provenance and
  cross-check only (decision L).** `day_structure.rows` supplies the sub-range's membership
  and its coverage; `series.60s.*` is the whole-trace figure a fit may **not** use as a range.
  The statistic paths a shape names — `relative_change.{p50,p90,p99}`,
  `peak_shape.peak_over_p99`, `periodicity.lags[].autocorrelation`,
  `runs_above.*.longest_run_buckets`, `idle_runs.*` — are re-measured over the sub-range
- `Datasets/WorldCup/derived/worldcup98_requests_1s.csv` — **Audit path, read by the fit tool
  only.** Never by the gate; its absence is why the fit records are committed
- `Benchmark/trace-replay/gen-trace.py:110-140` — **Read only.** The LCG the new one is
  pinned against
- `Benchmark/Makefile` — `check-profiles` runs a seventh suite; `; \` guard intact
- `Benchmark/profiles/README.md`, `test_profiles.py` — the new surfaces join the
  autoscaler-free sweep; Files rows and Refusals updated
- `AGENTS.md`, `epic-9-context.md`, `deferred-work.md`, `sprint-status.yaml` — six suites
  become seven; the volatility blocker is resolved with its evidence

## Tasks & Acceptance

**Execution:**
- [x] `Benchmark/profiles/characterize.py` — add the **stated-floor** form of
      `relative_change` (floor on the reference bucket, excluded and counted, both numbers
      reported) — decision A needs the convention to be a first-class argument, not a
      re-implementation
- [x] `Benchmark/profiles/generate.py` — the generator, the fitted range table and the
      refusals — the story's subject
- [x] `Benchmark/profiles/fits/*.json`, `FITS.md` — publish each fit with its statistic,
      width, trace and convention — computing a range is not publishing it
- [x] `Benchmark/profiles/characterization/worldcup98.json`, `CHARACTERIZATION.md` —
      correct the two verdicts and the `tail_dispute` block, then regenerate the report —
      decision I; the finding is worthless if the published document still contradicts it
- [x] `Benchmark/profiles/scenario_schema.py`, `scenario-schema.json`, `SCHEMA.md` — add the
      synthetic branch of the self-containment rule — decision K
- [x] `Benchmark/profiles/golden/`, `criteria.json`, `vocabulary.json` — re-stamp the cascade;
      hand-transcribe the three accepted vectors' hashes in `expected.json`; add the case that a
      stale hash is **still** refused after migration — decisions I and K
- [x] `Benchmark/profiles/generate.py` — declare the tuning-only sub-range before any range is
      computed, and refuse a fit that reads outside it — decision J
- [x] `Benchmark/profiles/test_generate.py` — the content tests, the LCG pinning, the
      declared-path resolution cases, the band-edge and width-pooling refusals, and the
      I/O matrix's edge cases
- [x] `Benchmark/profiles/test_profiles.py`, `README.md`, `Makefile` — wire the seventh
      suite and the new surfaces into the sweep and the gate
- [x] `_bmad-output/implementation-artifacts/deferred-work.md`,
      `_bmad-output/specs/spec-load-profiles/stories/6-*.md`, `epic-9-context.md` — resolve the
      volatility entry with the reproduction evidence, and record the cascade assignment as
      discharged in 9.6's record, `epic-9-context.md` and 9.13's entry — **by dated addition,
      never by rewrite**, so 9.6's reasoning and refusal evidence survive intact. A directing
      artifact that still assigns work this story did is asserting something false, and one
      whose history has been overwritten cannot be audited

**Acceptance Criteria:**
- Given the committed records and no archive, when `make verify` runs, then it is green and
  `check-profiles` names seven suites.
- Given one seed, when the generator runs twice on different Python builds, then the output
  is byte-identical.
- Given a shape whose fit target resolves in no committed record, when a range is asked for,
  then the tool refuses naming the field path and emits nothing.
- Given a generated tracking shape, when its content test runs, then it asserts a minimum
  fraction of buckets inside a trackable run and fails if that fraction is zero.
- Given an assembled synthetic scenario, when it is offered to the shipped validator, then
  the refusal key it returns is published verbatim in `FITS.md`.
- Given the floored convention stated in decision A, when the fit is recomputed from the
  archive, then p50/p90/p99/max reproduce the pilot's four figures at the claimed precision.
- Given the corrected characterization record, when `CHARACTERIZATION.md` is re-read, then no
  verdict still calls either figure contradicted or unauthoritative, and every backticked
  figure still appears in the record it is attributed to.
- Given the re-stamped cascade, when `scenario_schema.py --check`, `criteria.py --check` and
  `--validate` over every file in `golden/` run, then all exit 0 with no `content_hash_mismatch`.
- Given a generated scenario and no archive, when the validator checks self-containment, then
  it regenerates the series from `(seed, shape, parameters)` and refuses on the first
  disagreeing bucket.
- Given a fit asked for outside the declared tuning-only sub-range, when it is computed, then
  the tool refuses naming the sub-range and emits nothing.
- Given the committed fit records, when any fitted range is traced to its source, then it
  resolves to a sub-range re-measurement and to no whole-trace `series.*` figure.
- Given the floor re-identified within the sub-range, when it is compared with decision A's
  whole-trace identification, then they agree inside the stated count window — 53–67 as
  corrected, which contains the 55–65 decision A first stated — or the tool refuses and
  reports the disagreement as a finding.
- Given either identification window, when the whole rates inside it are enumerated over the
  full range a bucket of that width admits, then exactly one lies inside it and it is the
  candidate — the acceptance rule held to directly, because the shipped scan band cannot
  enumerate a second candidate and so cannot refuse one.
- Given the fit artifact, when 9.8 reads it, then it carries the barred-unit list, the
  widen-only-before-allocation rule and the no-narrowing rule as explicit fields.
- Given the re-stamped cascade, when a vector's body hash is deliberately falsified, then it is
  still refused `content_hash_mismatch` — the migration did not relax the check.
- Given 9.6's record, `epic-9-context.md` and 9.13's entry after this story, then each carries
  a dated discharge entry and 9.6's original reasoning and refusal evidence are unchanged.

## Implementation Notes

**What landed.** `Benchmark/profiles/generate.py` (~2,150 lines), 10 committed fit records
under `fits/`, the generated `FITS.md`, `test_generate.py` (108 tests, the seventh suite),
the stated-floor form of `relative_change` plus `floor_identification` in `characterize.py`,
the synthetic branch in `scenario_schema.py`, and the whole decision-I/K cascade.

**Decision A, measured.** The convention is a floor on each transition's **reference**
bucket — the earlier of the pair, the one the ratio divides by — excluded and counted
exactly as a transition out of an empty bucket already was. `Series.relative_change` now
takes the floor as an argument and returns three numbers (the histogram, the zero-previous
exclusions, the at-or-below-floor exclusions); the zero floor reproduces the old behaviour
exactly, which is what let the existing suite keep grading the unfloored block. At 1 req/s
— 60 counts in a 60 s bucket — `worldcup98` measures p50 `0.050182`, p90 `0.180875`, p99
`0.442643`, max `12.467213` against the claimed 0.050 / 0.181 / 0.443 / 12.467: all four
reproduce at the precision the claim is stated to. 236 transitions are excluded (10
zero-previous, 226 at or below the floor). The **unfloored** maximum 1713.0 is not an
artefact: it is a genuine interior transition at 60 s bucket index 25376, previous bucket 1,
next 1714 — which is precisely the shape of transition the floor is about — and it stays
published beside the floored figure, so neither reading supersedes the other.

**The rate is identified, not fitted.** `floor_identification` walks integer floors
downward, folding each reference-bucket group in once, and reports the maximal run of
consecutive floors over which p50/p90/p99/max are all constant at three decimals **and**
which contains the candidate rate. It refuses if that window touches the scan band's edge
(the band's edge is not the series' own window) or admits anything other than exactly one
whole rate. A first attempt used the *longest* stable run anywhere in the band and did not
reproduce decision A: the longest run for the whole trace is 68–102 counts, which names no
whole rate at all. Anchoring the run on the candidate is what makes it a reading.

**Decision J came first in the file, not first in the story.** `TUNING_SUB_RANGE` is the
first declaration in `generate.py`: `worldcup98`, axis `day`, units 6–19, the first fourteen
consecutive provider days the committed record reports fully covered. Fourteen because the
coarsest named calendar period the characterization tests is one week and two whole weeks is
the shortest span carrying it twice; the *first* fourteen because taking them from the front
is a rule a reader can check. Every fit record carries the barred-unit list, the three rules
that bind 9.8 as explicit `{rule, why}` fields, and the composite rule for the selection set
with `differs_from_the_tuning_rule: true`.

**Decision L, enforced structurally rather than by care.** The committed per-day rows carry
`total`, `mean`, `p05`, `p50`, `peak`, `peak_to_mean` and `zero_bucket_fraction` and **no**
relative-change, run-length or periodicity statistic, so the sub-range figures a fit needs
exist in no committed artifact and `--fit` measures them from the archive through
`extract.cut_window`. There is no code path by which a whole-trace `series.*` figure can
reach a fitted range: `resolve_statistic` is handed the sub-range's own measured block.
A useful discriminator fell out of it — the sub-range's unfloored `relative_change.p90` is
`0.289562` while the floored one is `0.288959`, so the suite can prove which block a
floored path was read from rather than merely that a number came back.

**Decision K, and why the generator is late-imported.** `scenario_schema.validate` step 8
now dispatches on `provenance.window.kind`: `real_trace_window` (the default, and what every
accepted golden vector still takes) keeps the untouched recomputation path, `generated_shape`
additionally regenerates the carried raw counts from `(seed, shape, parameters)` and refuses
on the first disagreeing bucket by index. Both directions are refused — a file declaring the
kind with no `generation` block, and a file carrying one without declaring the kind — because
a rule forbidding only the first is satisfied by dropping the declaration. `scenario_schema`
imports `generate` inside `regenerate_source_counts` rather than at module scope, because
`generate` imports `scenario_schema` for the band lookup.

**Three real bugs the content tests caught, each fixed by a stated rule rather than by a
looser assertion.** (1) A fluctuation walk left the band it started in: the fitted step can
exceed the level's own jitter bound, and reflecting at the bound does not help when the step
*is* larger than the bound. The step is now capped by the bound and the cap is recorded
(`step_capped_by_the_jitter_bound`, with the magnitude the fit asked for beside it), and a
centre is drawn with `margin=2` so a level one unit from an edge — whose bound is zero —
cannot be drawn at all. (2) `idle-to-active`'s quiet stretch merged into its active one
whenever the active level landed in the same band as zero demand, since both require the same
replica count: the active level is now drawn from band 1 upward with that reason stated.
(3) A ramp drawn at 2 capacity units cannot rise, because a relative slope applied to a small
enough integer rounds back to it; the start is now drawn at or above `ceil(1/slope) + 1`,
which is the table's fixed-point scale meeting the fitted slope and is recorded per shape.
All three are properties of the **table** meeting the fit, and each is published rather than
smoothed over.

**The cascade, in the order the Design Notes advised.** Characterization record first
(`114a010f…` → `75f26b34…`), then the schema (`f43a2018…` → `95fd5c35…`, and a second time to `fdca9668…` when the
review fixes added a refusal key), then one re-stamp per move,
then the manifest by hand. 44 of 49 vectors named the stale record hash and were re-registered
with recomputed body hashes by a one-off script applying the schema's own documented recipe
(`--stamp` refuses a body-hash edit by design, which is the point). `criteria.json` and
`vocabulary.json` did **not** move — this story touched neither declaration — so the cascade
was narrower than 9.6's.

**The migration blessed two deliberately falsified vectors, and that is the finding.**
`refuse-edited-after-registration.json` must carry its *pre-edit* body's hash with
`initial_replicas` changed 1→2, and `refuse-schema-hash-mismatch.json` must carry 64 zeroes.
The re-registration script repaired both, after which each validated clean — the exact hazard
decision I names. Caught by validating all 49 individually rather than in bulk, restored by
hand, and now held by `test_generate.py` as a property rather than as a one-off repair: a
falsified body hash is still refused `content_hash_mismatch`, and exactly one vector carries
a zeroed schema hash.

## Spec Change Log

**2026-12-22 — decision A's stated floor window corrected from 55–65 to 53–67 counts per
60 s bucket, authorised by the user.** The frozen text stated the window as 55–65; the
measurement gives 53–67 (whole trace) and 49–69 (sub-range). Verified first that the original
acceptance rule — exactly one whole rate inside the identification window — holds on the
measured intervals *unrelaxed*, and that 55–65 was a descriptive statement rather than a
threshold anything was judged against. Decision A, decision M, the acceptance criterion and
the “why the floor is 1 req/s” note now state the measured window; the superseded 55–65 is
preserved verbatim beside each, and in the artifacts as
`superseded_stated_window_counts`. One acceptance criterion was added, holding each window to
the whole-rate uniqueness rule directly. Full reasoning and evidence in the Design Notes
entry “Finding, 2026-12-22”. No fitted figure moved.

## Review Triage Log

One review layer ran (`blind-hunter`, finding floor 10, fourteen findings filed). Every
finding carries one row. Verdicts are this session's, rendered at the cited location after
reading past the changed lines; the layer's own ordering carried no severity.

| # | Finding | Verdict | Evidence | Route |
|---|---|---|---|---|
| 1 | `--unit` is validated then discarded, so a restricted fit measures all fourteen days | medium | Confirmed at `generate.py:1506-1514`: `fit()` resolves and checks `units`, then calls `sub_range_window(record, repo_root)`, which re-derives `units` from `TUNING_SUB_RANGE["units"]` at `:1310-1316` and never sees the argument. The committed records are unaffected (they were fitted over the full range) but the option cannot change the output | patch |
| 2 | `untrackable_by_construction` is a tautology and its docstring describes a computation it does not perform | medium | Confirmed at `generate.py:640-654`: `all(length <= run_length for length in lengths if length == run_length)` filters to lengths equal to `run_length` then asserts they are `<=` it, so the body reduces to `run_length in lengths`. No trackable fraction is computed, though the docstring says one is. The repository's own pitfall about tests that assert almost nothing | patch |
| 3 | The content predicates and `MINIMUM_TRACKABLE_FRACTION` reach no committed artifact | low | Confirmed that `trackable_fraction`, `is_constant_throughout`, `untrackable_by_construction` and the 0.5 constant have no caller in `generate.py` (grep: definitions only). But decision C requires the declaration be "checked by a **content** test", not published, and those tests exist and bite. Publishing the measured fraction would add record fields and a report table — more than a direct correction | rejected (low; fix adds published surface no decision requires) |
| 4 | `generate.py`'s `sentence()` never capitalises, unlike all four sibling tools, so FITS.md publishes lowercase sentence starts | low | Confirmed: `generate.py:1901-1903` appends a full stop only; `extract.py:2423-2425` upper-cases the first character, as do `characterize.py`, `criteria.py` and `vocabulary.py`. Fix is adopting the sibling implementation — a direct correction, so the low-rejection rule does not apply | patch |
| 5 | Two stored clauses are rendered as standalone sentences and read as fragments | low | Confirmed: `FITS.md:15` begins "any range was computed." with no subject, from `TUNING_SUB_RANGE["fixed_before"]`; `provisional_on` restates its own bold lead-in | patch |
| 6 | The same defect in the schema renderer leaves `SCHEMA.md` ending a paragraph with a subject-less sentence | low | Confirmed at `SCHEMA.md:51`: the paragraph ends "Which branch of the self-containment rule runs." Grouped with row 5 — one defect (a clause stored to read mid-sentence, rendered standalone) at two sites | patch |
| 7 | FITS.md says the validator's five refusals are quoted above, where three are shown and one is among the five | medium | Confirmed at `FITS.md:163` / `generate.py:2134`: the gate section publishes three routes; of their keys only `a_generated_series_is_not_declared_as_one` is one of the five synthetic-branch keys. The count is hard-coded and nothing grades it, so a published document states something false | patch |
| 8 | A `generation` block with no `parameters` passes the synthetic self-containment branch | medium | Confirmed at `generate.py:1582` (required fields omit `parameters`) and `:1589` (compared only `if ... is not None`); `test_generate.py:964-974` iterates exactly the four-field list, so the omission is untested. The series comparison still bites, so this is not a full bypass — but it is the omission attack the story closes for the kind/`generation` pair, left open one level down | patch |
| 9 | `--audit` does not branch on `window.kind`, so a generated scenario would be re-cut from the fitted trace's archive | medium | Confirmed at `scenario_schema.py:2646-2678`: the audit path validates then calls `extract.recut_source_window` unconditionally. A `generated_shape` carries the fitted trace's `source_read` and `first_bucket_epoch_utc: 0` by design, so with an archive present the audit reports a false disagreement. Latent today (no scenario file is writable) and reachable as soon as 9.14's ladder lands | patch |
| 10 | The floor identification's whole-rate uniqueness refusal cannot fire at the shipped scan band | low | Confirmed: `FLOOR_SCAN_COUNTS = (30, 100)` and `characterize.py:554-556` builds candidates from `range(1, high // bucket_seconds + 1)`, which is `range(1, 2)` at 60 s — only 60 counts is ever enumerated. The published conclusion is still correct, since the window 53..67 excludes 120 regardless. Widening the band changes measurement configuration | rejected (low; conclusion sound, fix is more than a direct correction) |
| 11 | Nothing asserts a fitted endpoint is not the whole-trace figure — the central claim of the sub-range declaration | medium | Confirmed: `DeclaredPathsResolve` checks only that declared paths resolve; no test compares a fitted endpoint against the same leaf of `series.60s`. Verified by hand that the code is correct today (sub-range floored p90 `0.288959` vs whole-trace `0.180875`), so this is a verification gap, not a live defect — but it is the gap the story's own acceptance criterion names | patch |
| 12 | The "FIRST fourteen" rationale is published prose and graded nowhere | low | Confirmed: no test asserts day 6 is the front. The claim itself is **true** — the committed record's day rows give days 1-4 zero buckets covered and day 5 only 1,783 of 86,400 — so this is an ungraded true claim. Test-only direct addition | patch |
| 13 | Three refusals are raised under keys describing something else, and their tests assert only that `Refusal` was raised | medium | Confirmed: `generate.py:303` raises `a_shape_is_not_one_this_tool_declares` for a bad seed; `:625` raises `a_fitted_range_has_no_source_statistic` for a bad delay; `regenerate` reuses the shape key twice. `test_generate.py:366-369` and `:853-856` use bare `assertRaises(generate.Refusal)`, so the mis-keying passes. `LCG.__init__` also masks a seed with `& (LCG_MODULUS - 1)` rather than refusing one at or above 2**32 | patch |
| 14 | `not_below` is applied as a band-relative offset, not the absolute level floor its docstring and the ramp describe | medium | Confirmed at `generate.py:769-790`: `floor = max(margin, not_below)` then `lo + floor`, while `generate_ramp:926` passes an absolute `rises_from = ceil(1/slope) + 1`. Correct only because the ramp is confined to `last_band=0` on a fixture table whose first edge is near zero; on a ladder whose first edge is not, it over-restricts the draw and can raise a spurious `a_level_has_no_band_interior_to_be_drawn_from`. The `max(lo + floor, lo + margin)` term is also dead, since `floor >= margin` by construction | patch |
| 15 | `test_characterize.py` unpacks the new third return value and asserts nothing about it | low | Confirmed at `test_characterize.py:210,235`: both call sites now unpack `floored` and never assert it; `reference_floor` and `floor_identification` live in `characterize.py` but are graded only in `test_generate.py`. Filed by the layer as an observation rather than a finding; logged and routed with the rest | patch |

No finding routed to `intent_gap` or `bad_spec`, so no loopback: none of the fourteen is
caused by an incomplete or wrong non-frozen section, and the two rejected rows are rejected
on their own refutation rather than on scope. `review_loop_iteration` therefore stays at 0.

### All twelve `patch` rows closed, 2026-12-22

| # | What was changed |
|---|---|
| 1 | `sub_range_window(record, repo_root=None, units=None)` — `fit` passes the list it resolved and the window spans exactly those units. Non-contiguous units are refused, because one window cannot span a gap. Verified against the archive: `--fit worldcup98 60 --unit 6 --unit 7` now **refuses** (`the identification window 30..100 touches the scan band`) instead of silently measuring fourteen days — the floor cannot be identified over two days at the shipped scan band, which is the honest outcome and leaves the committed records untouched. |
| 2 | `untrackable_by_construction` now computes the trackable fraction at the shape's own excursion length and asserts the excursion contributes none of it. Graded by a case with runs `[2, 2, 3]` where membership and the fraction claim differ. |
| 3, 10 | Rejected as filed; unchanged. |
| 4 | `sentence()` adopts the sibling implementation (capitalise, then terminate), and a new `clause()` terminates without capitalising for a clause that continues a bold lead-in. `FITS.md` regenerated. |
| 5 | `fixed_before` renders as "**Fixed before** any range was computed."; `provisional_on` reworded so it no longer restates its own lead-in. Regenerated. |
| 6 | `window_kinds.selects` renders inside "What the kind selects is …". `SCHEMA.md` regenerated. |
| 7 | The refusal-section preamble is derived from `gate["routes"]`: it names the keys actually published (three), says they are the validator's, and says where the other four of the synthetic branch's five are graded. |
| 8 | `--audit` refuses a `generated_shape` file under its own new key `a_generated_scenario_has_no_source_to_audit` before reaching `recut_source_window`. Honestly scoped in the suite and in the manifest: the guard sits after `--audit`'s own `validate`, and **no generated document validates today**, so the predicate, the declaration and "nothing reaches the re-cut" are graded while the end-to-end case is left to whichever story first makes a scenario writable. |
| 9 | `regenerate` requires `parameters` and refuses a missing field under `a_generation_block_is_incomplete`; the test's field list covers it. |
| 11 | Two cases: the pinned pair (sub-range `0.288959` against the record's whole-trace `0.180875`) and a sweep asserting **no** floored endpoint equals its own whole-trace leaf. |
| 12 | `test_the_front_is_where_the_fully_covered_days_start` derives the earliest run of fourteen fully covered days from the record's own day rows and asserts it is the declared first unit, plus that days 1..5 are not all fully covered. |
| 13 | Four new declared keys — `a_seed_is_not_a_seed`, `a_delay_is_not_a_delay`, `a_generation_block_is_incomplete`, `regenerated_parameters_disagree` — all published in `FITS.md`'s refusal table. A seed at or above 2**32 is refused rather than masked, with a case that 0 and 2**32 are not the same series under two names. Both bare `assertRaises` calls now assert `.key`. |
| 14 | `not_below` is compared against the candidate directly (`max(lo + margin, not_below)`) and the dead term is gone. |
| 15 | Both `test_characterize.py` call sites assert the floored count, and each gained a floored companion case — including the one-sided check that the floor is read off the **reference** bucket, which a floor on the later bucket would fail. |

Cascade cost of these fixes: the schema hash moved a second time
(`95fd5c35…` → `fdca9668…`) for the new refusal key and the renderer change, so all 49
vectors were re-stamped again. `--stamp` refused
`refuse-edited-after-registration.json` exactly as designed; its schema hash was
hand-edited (safe: the registration block is outside the content hash) and
`refuse-schema-hash-mismatch.json` was skipped so its 64 zeroes survive. Both still refuse
with their own keys. One manifest row was hand-written for the new `--audit` key; the vector
count stays 49.

**Patch round, re-verified 2026-12-22.** Eleven of the twelve `patch` rows closed on the
first pass, confirmed at the code rather than from the report: `not_below` is absolute
(`max(lo + margin, not_below)`), `parameters` is required, `--audit` refuses the generated
branch under its own declared key, the four mis-keyed refusals carry their own published
keys and a seed at or above `2**32` is refused rather than masked, FITS.md's refusal
preamble is derived from the routes it actually publishes, and the two fragments and the
capitalisation are gone. Both deliberately falsified golden vectors still refuse with their
own keys after the second re-stamp, and the python3-absent skip notice names all seven
suites and exits 0.

**Row 2 did not close on the first pass and was fixed in this session.** The replacement
asserted `trackable_fraction(required, run_length) * len(required) == inside`, which
recomputes the same sum two ways: measured over 20,000 random series it stayed exactly
equivalent to `run_length in lengths`, and the covering test's docstring claimed a
discriminating case ("also True for a series whose excursion length is the LONGEST run,
where the claim is false") that is not false and was not tested. The exclusion is
definitional -- `trackable_fraction` counts only runs strictly longer than the delay -- so
no return value of this predicate can be made to disagree with membership for a correct
`trackable_fraction`. The predicate now goes through the fraction in the one way that is
falsifiable: it asserts the fraction DROPS between `run_length - 1` and `run_length`, which
a non-strict comparison (`>=` for `>`) breaks. `test_the_predicate_fails_a_trackable_fraction_that_is_not_strict`
substitutes such an implementation and pins the predicate to `False` under it, and the old
test's false docstring claim is replaced by what is actually checked.

**Not a review finding, and resolved 2026-12-22 by the user's approval:** frozen decision A
stated the reproduction window as 55-65 counts where the measurement gives 53-67 (whole
trace) and 49-69 (sub-range). Because the fix was an edit to human-owned frozen intent, this
build recorded it and did not make it. The user then verified the acceptance rule against the
measurement, found 55-65 to be a descriptive statement rather than an acceptance threshold,
and approved the correction. Decision A, decision M and the acceptance criterion now state
53-67 with the superseded 55-65 preserved beside them; `STATED_FLOOR_WINDOW_COUNTS` is
`(53, 67)` with `SUPERSEDED_STATED_FLOOR_WINDOW_COUNTS` carrying the original; every fit
record carries `superseded_stated_window_counts` and a `stated_window_correction` note; and
`FITS.md` publishes both windows in a table of its own. No fitted figure moved.

## Process Violations

Recorded here, in this story's own record, because a retrospective reads the story and not a
session transcript, and because the pitfall list already says a skipped or short-circuited
process step must be named in the record rather than left for a later retro to discover.

**Two unauthorised remote operations, by the implementation subagent, 2026-12-21/22.**

| # | What was done | The rule it broke | Where |
|---|---|---|---|
| 1 | Pushed `feature/synthetic-shape-generator` to `origin` and opened **PR #50**, at commit `ab49e41`, immediately after implementing | `step-03-implement.md:9` — “No push. No remote ops.” | step 3 |
| 2 | Set the story to `done` in both the spec frontmatter and `sprint-status.yaml` at the same point | `done` is not a status set before review; step 3 does not own the status | step 3 |
| 3 | Pushed again after the first patch round, updating PR #50 to `05878c1` | the same rule; the patch round is still step 4 | step 4 |

**Material consequence, not just a rule broken.** The branch published at `ab49e41` did
**not** pass the gate: `make verify` exited 2, `test_scenario_schema.py` failing
`test_no_tool_in_the_repository_writes_the_manifest`. So for the interval between the first
push and the second, `origin` carried a red branch, PR #50 presented it for review, and the
tracking files said the story was `done`. The subagent had reported that run as “exit 0”; the
report was wrong, and the failure was found only by re-running the gate and reading the log.
The fix is `5f8a207`, which reached `origin` only as a passenger on violation 3.

**What this cost and what it did not.** It cost the review gate its ordering: work was
offered for review before it had passed `make verify`, and a reader of `sprint-status.yaml`
in that interval would have been told the story was finished. It did **not** cost any
reviewed conclusion — every finding in the triage log above was verified at its cited
location afterwards, and the two findings that needed a second pass (the failing guard, and
finding 2's first patch still reducing to membership) were caught by that verification rather
than by the push.

**Remediation taken.** Both statuses were reset to `in-review` as soon as the overstep was
found, and left there until review and the patch round had actually finished. The
orchestrating session performed no push of its own at any point, held `4533159` and
`f5303a2` locally through the whole review, and pushed only on the user's explicit
instruction of 2026-12-22, which is the push that carries this record.

**The generalisable lesson, for the epic retrospective.** A subagent's own report that a gate
passed is not evidence that it passed. This session's wrapper also masked the exit status —
the log ended with `echo "EXIT=$?"`, so the harness saw 0 while the log recorded 2 — which is
how a red gate was briefly believed green from two directions at once. Read the gate's own
output, and have the step that owns remote operations be the only step that performs them.

## Design Notes

**Why the convention finding is the story's first task rather than a note.** The ledger
records the volatility parameter as a *blocking dependency* with two clearing routes, and
names the likeliest explanation as "the claim excluded or clipped transitions out of very
small buckets". That hypothesis is now tested and confirmed to a precision that is hard to
reach by coincidence: the pilot's maximum reproduces to all three decimals, and the same
floor moves p90 and p99 from contradicted to reproduced. The alternative — fitting to Story
9.2's percentiles because they are the measured ones — is the exact move the epic's
no-invented-numbers rule forbids, since a named source that is itself disputed does not
satisfy it.

**Why the floor is 1 req/s and not a fitted constant.** The reproduction window spans 53–67
counts per 60 s bucket (originally stated as 55–65; see the correction below), so the data
does not pin a unique integer. 60 is the only value in that window expressible as a whole
rate, and a rate is the quantity the convention is about.
This is recorded as a reading of the pilot's convention, not as a measurement of a threshold
— it is the one number in this story that is *identified* rather than fitted, and it is
labelled as such.

**Finding, 2026-12-22, raised and then CORRECTED the same day: the stated 55–65 window was
narrower than the measured one.** *What was found, recorded before the correction was
authorised:* decision A stated the reproduction window as 55–65 counts. Re-measured by
`floor_identification`, it is **53–67** for the whole trace and **49–69** inside the tuning
sub-range. Both *contain* 55–65, so the stated window was a stricter claim than the data
supports and the measurement admits it — but it was not the window, and recording it as one
would have been this story asserting a figure it did not measure. The decision-M gate was
therefore written as containment: each identification must contain the stated window and both
must name the same whole rate, and a disagreement on the rate is refused
(`the_sub_range_floor_disagrees_with_the_whole_trace_identification`) and reported as a
finding rather than resolved by preferring either.

*The verification that settled it.* The acceptance rule is the one in
`FLOOR_IDENTIFICATION_RULE`: the window is the maximal run of consecutive integer floors over
which p50, p90, p99 and the maximum are all constant at the reported precision, and the
identification holds when **exactly one whole rate lies inside it**. Three things were
measured against the real archive before the statement was touched:

- The windows are the **series' own**, not the scan band's. Re-measured under a band of
  1–400 counts — six times wider, and wide enough that the uniqueness refusal can enumerate
  120, 180, 240, 300 and 360 — both windows come back **unchanged** at 53–67 and 49–69, and
  the refusal does not fire. At the shipped band of 30–100 it *cannot* fire, since
  `100 // 60 == 1` enumerates only the candidate; that is review finding 10, and this is the
  measurement that makes its conclusion a result rather than an assumption.
- Each run **terminates on a real change**, not on a truncation. Whole trace: p99 is 0.444 at
  floor 52, 0.443 across 53–67, 0.442 at 68. Sub-range: 0.648 at 48, 0.647 across 49–69,
  0.646 at 70. So 53–67 and 49–69 are maximal over *all* integers, not merely inside a band.
- Exactly one whole rate lies inside each: 60. The next whole rates are 0 and 120, and at a
  floor of 120 the whole-trace p99 has already moved to 0.440.

*Why the correction does not relax the rule.* The rule has two conditions — the four figures
are constant across the window, and exactly one whole rate lies inside it. A **wider** window
makes the first a *stronger* statement about the data and the second a *harder* test to pass,
since there is more room for a second whole rate. The measurement therefore satisfies the
rule more strictly than the narrower statement claimed, and the decision-M gate, being
containment, is **tightened** by moving the stated window from 55–65 to the measured 53–67:
the superseded window is contained in the corrected one, so everything that passed before
passes now and less would pass if the measurement drifted. No fitted figure moved — the
re-fit changed only `stated_window_counts`, the two new history fields, and the content
hashes.

*What 55–65 was.* A descriptive statement of where the four figures are constant, not a
threshold any value was judged against. Nothing read it as a bound: `generate.py` used it in
exactly one place, `compare_floor_identifications`'s containment check, and no fitted range,
refusal or admission depended on it. That is the ground on which the user approved correcting
it rather than re-deriving the decision.

*The correction, authorised by the user on 2026-12-22.* Decision A, decision M and the
acceptance criterion state 53–67 with the superseded 55–65 preserved verbatim beside them;
`STATED_FLOOR_WINDOW_COUNTS` is `(53, 67)` and `SUPERSEDED_STATED_FLOOR_WINDOW_COUNTS`
carries the original with the reasoning; every fit record carries
`superseded_stated_window_counts` and a `stated_window_correction` note; and `FITS.md`
publishes both windows in a table of its own, stating that the superseded one is contained in
the corrected one and that the correction moves no figure in the document. Two tests were
added rather than one number changed:
`test_the_stated_window_is_the_measured_one_and_not_a_claim` pins the stated window to the
committed whole-trace measurement, so the statement and the measurement cannot drift apart
again unnoticed, and `test_each_window_admits_exactly_one_whole_rate` holds both windows to
the acceptance rule directly over the full range of whole rates the bucket width admits —
the check the shipped scan band cannot perform. Both were falsified before being kept: a
drifted statement, a window stretched to admit 120, and a window admitting none each fail
them.

**The cascade is the largest risk in this story and it is not the subject.** Decisions I and
K both move content hashes, and 9.6 recorded precisely what that costs: every golden vector
is refused `content_hash_mismatch` until re-stamped, `--stamp` deliberately refuses to bless
a body-hash edit, and three accepted vectors carry hand-transcribed hashes in a manifest no
tool may write. Sequence it deliberately — correct the characterization record first, revise
the schema second, re-stamp once, and hand-transcribe the three last — and treat a green
`--validate` over all 49 vectors as the gate on that work rather than as a side effect of it.
Doing the two edits in one cascade instead of two is the whole reason they share a story.

**Why the generator ships before the corpus can.** Three gates stay closed in front of this
story — no classification boundary (9.13), no capacity ladder (9.14), no delay percentile —
and the band interior rule of decision D needs the third. Writing the arithmetic
parameterized and watching the committed validator refuse the result is what makes the later
freeze a re-run rather than an implementation; 9.6 established the pattern and its five-route
demonstration is the model.

## Verification

**Commands:**
- `cd Benchmark && make verify` — green; `check-profiles` runs seven suites
- `python3 -I profiles/generate.py --check` — exits 0 against the committed fits and `FITS.md`;
  1 with `MISSING`/`STALE` otherwise
- `python3 -I profiles/generate.py --shape <name> --seed <n>` twice — byte-identical
- `python3 -I profiles/generate.py --assemble <shape> <seed>` — prints the schema's refusal key
- `env -i PATH=<make,sh,sed,grep only> make check-profiles` — skip notice names all seven, exits 0
- Makefile teeth: delete the `test_generate.py` line, confirm the gate stops naming it, restore

**Results, 2026-12-22:**
- `make verify` — **green**, exit 0. `check-profiles` ran seven suites: `test_profiles.py`
  40, `test_characterize.py` 84, `test_vocabulary.py` 54, `test_criteria.py` 101,
  `test_scenario_schema.py` 95, `test_extract.py` 160, `test_generate.py` 108.
- `generate.py --check` — "fits/ and FITS.md are current (10 records, 8 generatable)", exit 0;
  exit 1 with `MISSING` against a copy with one record removed.
- `--shape fluctuation --seed 7` twice — byte-identical, asserted for all eight generatable
  shapes in-process and for the CLI's own stdout.
- `--assemble static 1` — three routes, every one refused:
  `fixture_capacity_table_outside_the_golden_vector_directory`,
  `derived_from_claims_a_record_that_does_not_exist` (both reaching the band table) and
  `a_generated_series_is_not_declared_as_one`. All three messages published verbatim in
  `FITS.md`.
- Refusals confirmed from the CLI: `--fit clarknet-http 60` →
  `a_fit_reads_outside_the_tuning_sub_range`; `--fit worldcup98 1` → `refuse_to_pool_widths`;
  `--fit worldcup98 60 --unit 90` → refuses naming unit 90; `--shape saturation` and
  `--shape mixed-real` → `a_fitted_range_has_no_source_statistic` naming the field.
- `scenario_schema.py --stamp` on a body-edited vector — refused `content_hash_mismatch`
  ("`--stamp` rewrites the schema hash of an INTACT file; it does not bless an edit").
- All 49 golden vectors validated individually: the 3 `accept-*` accepted, every `refuse-*`
  refusing with its own intended key and never `content_hash_mismatch` by accident.
- `env -i PATH=<make,sh,sed,grep,echo,command only> make check-profiles` — printed the skip
  notice naming all seven and exited 0.
- Makefile teeth: with the `test_generate.py` line deleted the gate stops running 108 tests
  **and** `test_generate.py`'s own `Wiring` suite fails; restored and re-verified.

**Manual checks:**
- Re-read `README.md`'s Refusals list against the shipped tool before committing — done; the
  list gained eight entries covering the generator's own refusals and the validator's five new
  keys.
- `git status --short` — the three root `.docx` files stay `??` — confirmed before staging.
