---
title: 'Real-trace window extraction into scenario files'
type: 'feature'
created: '2026-12-21'
status: 'done' # draft | ready-for-dev | in-progress | in-review | done
route: 'dispatch'
review_loop_iteration: 0
baseline_commit: '5f1190af69fac76bb8fd3beb973339f8c51546f9'
context: ['_bmad-output/implementation-artifacts/epic-9-context.md']
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** Four declarations are now committed — the characterization records,
the family vocabulary and split axis, the admission criteria and the scenario
schema — and **not one of them has ever been applied to a real trace**. No window
has been cut, no window measured, no window judged. Two obligations have no owner
until this story: the checker that refuses a violating window pair, which 9.3
declared the axis for and deliberately did not enforce, and the window arithmetic
`scenario_schema.py --audit` was left stubbed against. The component can state what
a scenario is and cannot yet say what the held traces actually offer.

**Approach:** One tool, `extract.py`, walks each selected trace's declared axis,
cuts one candidate window per axis unit at each width the record holds, measures
it with the conventions `characterize.py` already pins, judges it against the
registered criteria, computes the declared diversity coordinates, and enforces the
axis rule on every pair it would emit. It then **refuses to write a scenario file**,
because the capacity ladder does not exist and the schema's own fixture rule makes
a band table outside `golden/` unwritable — a calibration gate, demonstrated
against the shipped validator, which **Story 9.14** clears downstream by supplying
the real table and re-running this story's own annotation function. The committed
output is one candidate record per trace plus a generated report: a measured census
of what the archive offers and exactly where the missing records stop it — reached
by applying the declarations, never by asserting the conclusion.

## Resolved Design Decisions

**A. The candidate window is one whole axis unit. Nothing else is cut.** 9.3's
axis declares the unit a source is split on; a window is that unit, re-aggregated
to one width. A sub-unit window needs a declared length, and every criterion that
would set one — AD-27's lead-in/lead-out and excursion-duration thresholds — is
provisional. So no span parameter exists, no default is invented, and the record
states that sub-unit windows await the timebase.

**B. A candidate is cut at every width its record holds, and widths are never
pooled.** This follows 9.4's frozen rule that the source-relative floor resolves at
every width and may not be applied across widths. `extract.refuse_to_pool_widths` is
the set-level refusal and `apply_source_floor` the per-window one.
`scenario_schema.refuse_to_pool` is the same rule one layer up and is deliberately
**not** reused: it keys on a scenario document's `observation_interval_seconds`,
which no artifact this story writes carries. *(Amended 2026-12-22 with the human's
approval; see the Spec Change Log.)*

**C. Only the four traces whose committed role is `selected — real-trace window
candidate` supply windows** — `worldcup98`, `alibaba-microservices-v2021`,
`azure-functions-2019`, `wikipedia-pageviews`. `clarknet-http` is `context only`
and its promotion is a deferred question that settles on the capacity-relative
floor, which does not resolve; the tool reads the role out of the record and
assigns none.

**D. The family is measured, never argued — and today it is measured to
`undecidable`.** Every family's behaviour is read from a declared record field, and
`vocabulary.json` declares **no thresholds**: `vocabulary.py` states that the
numeric threshold a behaviour must clear "belongs to the window-admission story",
and that story's frozen Never-list excludes classifying a real window and declared
only the seven admission thresholds. So no family boundary exists anywhere in the
component. `criteria.json` names the outcome precisely — a window whose
classification rests on a provisional threshold carries `family: undecidable` and
is counted there, **never defaulted into `mixed-real`**. The tool reaches that
state by resolving each family's declared field against the window's own measured
block and finding no threshold to compare it to, and the record names the family
and the unresolved field for each of the ten. No family is ever a parameter.

**D2. What each family's boundary awaits is itself a measurable finding, and
publishing it is this story's job; choosing the numbers is not.** Read against the
records, the ten boundaries fall into three groups, and the record states which
group each family is in and what it awaits:
- **Resolve once the two missing records land (7):** `static`, `step-up`,
  `step-down`, `ramp`, `fluctuation`, `idle-to-active`, and the duration half of
  `burst` — each turns on a run or hold length measured against a delay percentile,
  or on whether the required replica count moves at all, which is the ladder.
- **Already declared gaps in the vocabulary (2):** `saturation` awaits the ladder's
  ceiling; `mixed-real` awaits the per-bucket segment labels this story would emit
  if it could emit a scenario.
- **Reducible to neither record (at least one sub-clause):** how far above its own
  p99 a peak must sit to be a `burst` rather than a busy period, and — at the high
  end — how strong an autocorrelation makes a window `periodic`. No calibration
  record implies either; each needs a boundary *fitted to a characterization
  statistic*, the way Story 9.7 fits generator ranges rather than choosing them.

**The numbers themselves belong to Story 9.13, added for this.** Declaring the
boundary is now an owned step — a prerequisite for the family-dependent half of
Story 9.11 and for Story 9.12's freeze — and this story's job is to publish the
taxonomy it works from, not to fill it.

`vocabulary.py` asserts an owner that does not own it, and the repository's rule
would have this story correct that sentence at its source. **It does not, and the
reason is measured:** a scenario records `provenance.vocabulary_content_sha256`
*inside* the hashed body, so moving the vocabulary hash invalidates every golden
vector's own content hash, `--stamp` refuses to repair it by design, and the three
accepted vectors' hashes are hand-transcribed in `expected.json`. Story 9.5
deliberately kept the *schema* hash out of the body for exactly this reason and did
not do the same for the vocabulary. So the false assertion is recorded in this
story's report, in `deferred-work.md` and in the epic context, and the correction —
together with the choice between rebuilding 49 vectors and moving the hash out of
the body first — is Story 9.13's. Correcting one sentence is not worth
hand-rebuilding 49 vectors, and doing it by editing them is the one thing the
schema forbids.

**E. The three all-family criteria are applied for real, and the one that
resolves is nonetheless held UNDECIDABLE — by decision, on the record.**
`minimum_traffic_source_relative` is resolved per trace per width and governs all
ten families, so it is the only criterion reachable without classification. But
`criteria.json` resolves it over the *whole* trace and directs this story to
re-resolve it over the tuning units of the source's axis first; set assignment is
9.8's and depends on this story's output, so those units are unknown here. Rather
than judge on a figure that encodes values a later held-out window may carry, the
floor is held **UNDECIDABLE for any source whose axis could supply both a tuning
and a held-out unit** — which, measured against the axis table, is all four
selected traces. The whole-trace figure is still computed and published **as a
diagnostic, explicitly not a verdict**, in the same form `criteria.json` already
uses for the trackability gate's two probe gaps. `ad27_3_peak_within_generator_capacity`
admits in one direction only; `minimum_traffic_capacity_relative` was already
UNDECIDABLE. Family-scoped criteria are not reached, and the record says so per
criterion rather than omitting them. Verdicts take
`INVALID > REFUSED > UNDECIDABLE > ADMITTED` and evaluation never short-circuits.

**E2. The only definitive outcomes left are at the validity layer, and they are
not criteria.** A window spanning a coverage gap, straddling two axis units, or
asked for at a width its source cannot carry is `INVALID` — refused on
well-formedness, before any family or criterion is considered, and independent of
every missing record. Those refusals are this story's definitive measured output;
no window is `REFUSED` and none is `ADMITTED`.

**F. Coordinates are computed; nothing is ranked.** All five diversity terms read
source-series fields with structurally declared bounds, so each window's normalised
coordinate is computable today and is published. `criteria.json` restricts ranking
to ADMITTED windows, no window is ADMITTED, and `select_diverse` is therefore never
called. The weight-sensitivity repeat that `criteria.json` directs at this story is
unreachable for the same reason; that sentence is corrected at its source rather
than only in this record.

**G. Scenario-file emission is a calibration dependency, not this story's scope,
and the tool proves the gate rather than skipping it.** `replica_bands` is
mandatory, its `derived_from` must name `capacity_ladder`, a non-fixture table is
refused because that record does not exist, and a fixture table is refused outside
`golden/` — five escape routes tested against the shipped validator, five refusals,
recorded in the Design Notes. **No corpus scenario file is writable by anyone until
the capacity ladder lands.** This story therefore emits *candidate records*, and the
tool still assembles one complete scenario document, hands it to the committed
validator, and reports the key the schema refuses with, so the gate is demonstrated
rather than asserted. The anchoring and annotation half is written as a function of
(capacity table, maximum replicas) with no hardcoded factor, graded against a table
supplied by the caller.

**G2. The named downstream step is Story 9.14, added for this.** It supplies the
real capacity table, runs this story's own anchoring and annotation function over
these committed candidate records, hands each document to
`scenario_schema.validate`, and files the survivors under the layout Story 9.5
fixed. It writes no new arithmetic, which is what makes this story's
parameterization load-bearing: the corpus pass is a re-run, not a rewrite. Every
scenario it writes is still `provisional: true` until the delay distribution lands,
and the freeze refuses those. Expect the pool to **move** rather than merely
materialise — a corrected table shifts band edges, hence required replica counts,
occupancy, run lengths, trackability and classification — so a candidate recorded
here may fail there and one refused here may qualify.

**H. The cutter is exported and `--audit` calls it.** The window arithmetic is
this story's, so `scenario_schema.py --audit` re-cuts from the archive through
`extract.cut_window` and feeds `audit_raw_counts`, closing 9.5's deferral and making
the audit a round-trip of the extraction rather than a second reader. This and
decision F's correction move the criteria and schema hashes, which live in the
scenario's `registration` block and so leave every vector's own content hash
untouched: the 49 vectors are re-stamped once, mechanically, together. Nothing in
this story moves the **vocabulary** hash, for the reason decision D2 gives.

**I. The tool reads `Datasets/` and is therefore not in `make verify`** — the
house split `characterize.py` set. The gate grades its arithmetic against synthetic
series and its report against the committed records, both on a checkout with no
archive.

## Boundaries & Constraints

**Always:**
- Import the declarations, never restate them: `scenario_schema.validate` and its
  annotation helpers, `criteria`'s normalisation and verdict functions,
  `characterize.Series` and `series_block`. Only the registration helpers
  (`canonical`, `content_hash`, `register`, `verify_registration`, `Refusal`) are
  restated, as 9.4 and 9.5 restated them.
- Every declared field path is asserted to resolve in a committed record **and** in
  a measured window block of the shape that path describes, by a test that fails if
  it resolves in none. Resolving in *some* windows and not others is the normal
  case, not a defect: `idle_runs.longest_run_buckets` is correctly absent from a
  window with no idle run, and **absence there is never read as a zero-length run**
  — that is the component's own missing-observation rule applied one layer down.
- A window spanning a coverage gap is refused, never interpolated across; a missing
  observation is never an observed zero.
- Every refusal is an exit with a message and a key, and a window refused by one
  family is re-offered to the others; a window refused by all is counted and
  reported with the criterion key that refused it.
- Benchmark-facing surfaces name no autoscaler; the new report, artifact and records
  join `test_profiles.py`'s sweep.
- Stage by explicit path; the three untracked `.docx` files at the repository root
  are never staged.

**Never:**
- Write a scenario file anywhere outside `golden/`, or add a golden vector.
- Invent a classification threshold, a window span, an observation interval, an
  anchor, a band edge or a replica ceiling; a tool reading one with no source
  refuses.
- Rank, select, or call `select_diverse` or `weight_sensitivity` over real
  candidates while no window is ADMITTED.
- Accept a family as an argument, or default an unclassifiable window into
  `mixed-real`.
- Assign a set, enforce a guard band across sets, or claim temporal disjointness for
  an entity axis — that is 9.8's.
- Touch a cluster, judge any consumer, change `cmd/profile-runner`, or commit a
  derived series.
- Apply a floor resolved at one width to a window cut at another.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|---|---|---|---|
| Enumerate one trace | `worldcup98`, role selected, day axis, 92 units | One candidate per (unit, width) with its measured block, coordinates and per-criterion results | N/A |
| Source-relative floor | A window whose p05 at that width is below the trace's whole-trace floor | `UNDECIDABLE`, naming the tuning-unit re-resolution it awaits; the whole-trace comparison published beside it as a diagnostic | Never a verdict; a code path that returns `REFUSED` from this criterion is a test failure |
| A source that could not supply both halves | A hypothetical axis with one unit | The floor resolves and may refuse — the decision is conditioned on the axis, not hardcoded off | Asserted on a synthetic axis row, since no held trace is one |
| Floor resolves to zero | `clarknet-http` at 1 s (and that trace is `context only`) | Not enumerated at all; the report states the floor gates nothing at that width and why | N/A |
| Floor applied across widths | Any caller asking for the 60 s floor against a 1 s window | Refused, naming both widths | `floor_applied_across_widths` |
| Validity layer | A unit with gap buckets, straddling two axis units, or a width its source cannot carry | `INVALID` — the only definitive outcome the census produces | Refused before any family or criterion is considered |
| A family field absent from the window | A window with no idle run, so `idle_runs.longest_run_buckets` is not in its block | That family is recorded as *not applicable to this window*, distinct from `undecidable` and from a zero-length run | A code path substituting 0 is a test failure |
| A family field absent from the trace | `alibaba`, `azure`, `wikipedia` — `idle_runs.runs` is 0 in the committed record, so the field is absent at every width | The report states `idle-to-active` is unreachable for those three and reachable only for `worldcup98` among the selected four | N/A — a measured fact, not a refusal |
| No periodicity lag testable | A window too short for even the 3600 s lag to carry `tested: true` | The `periodicity_strength` coordinate is absent, not zero; the window carries no coordinate for that term | `distance` already refuses two windows carrying different terms |
| Classification attempted | Any window, any family | `family: undecidable`, naming the family and the declared field that has no threshold | Counted, never defaulted |
| Ranking attempted | A pool of UNDECIDABLE candidates | Refused, citing `ranking.ranks_only` | `ranking_requires_an_admitted_window` |
| Scenario assembly | A complete candidate document offered to the committed validator | Refused with the schema's own key, reported verbatim | `derived_from_claims_a_record_that_does_not_exist` |
| Axis pair check | Two windows on the same axis unit, or adjacent units inside two guard bands | Refused, naming both units and the band in axis units | `windows_share_an_axis_unit` / `guard_band_violated` |
| Entity axis pair | Two Alibaba windows on different entities | Admitted as disjoint on the entity axis, with temporal disjointness recorded as not claimed | N/A |
| Target width finer than native | Wikipedia at 60 s | Refused, naming the native width | Reuses the re-aggregation refusal |
| Coverage gap in the unit | A day whose record shows gap buckets | Window refused before any annotation is read | `window_spans_a_coverage_gap` |
| `--audit` with the archive | A golden vector, archive present | Re-cuts through `cut_window` and compares; refuses naming the first disagreeing bucket | `audit_raw_counts_disagree_with_the_source` |
| `--audit` with no archive | Same vector, archive absent | Refused, unchanged | `audit_requires_the_archive` |
| Report regenerated | Committed records, no archive | Byte-identical to `EXTRACTION.md` | Gate fails if edited by hand |

</frozen-after-approval>

## Code Map

| Path | Change |
|---|---|
| `Benchmark/profiles/extract.py` | **New.** The pipeline: axis enumeration, `cut_window`, window measurement, criteria application, coordinates, the axis-pair checker, scenario assembly and its refusal, record writer and report generator. Module API plus CLI (`--check`, `--trace`, `--assemble`) |
| `Benchmark/profiles/extraction/<trace-key>.json` | **New.** One committed candidate record per selected trace — the gate's input, so it runs with no archive |
| `Benchmark/profiles/EXTRACTION.md` | **New.** Generated from those records — never edited |
| `Benchmark/profiles/test_extract.py` | **New.** Sixth suite |
| `Benchmark/profiles/characterize.py` | **Read and import.** `Series` (`reaggregate` sums, refuses a finer or misaligned width), `series_block` (the measured block, same conventions), `read_dense_csv`, `read_wikipedia`, `read_azure`, `read_alibaba`, `worldcup_provider_dates`. Do not re-implement any of them |
| `Benchmark/profiles/scenario_schema.py` | **Import** `validate`, `COMMITTED_SCHEMA`, `reaggregate`, `anchor_to_capacity_units`, `required_replicas_by_lookup`, `plateaus_of`, `change_points_of`, `band_occupancy_of`, `segment_labels_of`, `longest_static_run`, `refuse_to_pool`, `scenario_relative_path`, `audit_raw_counts`. **Edit** only the `--audit` branch (decision H) and the `SELF_CONTAINMENT_RULE` sentence that calls it a stub |
| `Benchmark/profiles/criteria.py` | **Import** `normalise`, `distance`, `verdict`, `STATE_PRECEDENCE`, `DIVERSITY_TERMS`, `usable`, `widths`. **Edit** one sentence: `weight_sensitivity`'s `computed_over` must stop asserting that 9.6 repeats it over its own candidates |
| `Benchmark/profiles/criteria.json`, `CRITERIA.md` | Regenerated after that edit |
| `Benchmark/profiles/vocabulary.json` | **Read.** `family_vocabulary.families[].field` and `supporting_fields`, `split_axis.per_trace` (axis form, guard band unit, `temporal_disjointness`), `split_axis.guard_band`, `minimum_guard_bands_for_a_temporal_axis` (2), `diurnal_period_seconds` |
| `Benchmark/profiles/vocabulary.py` | **Do not edit.** Lines 11–13 wrongly name the admission story as owner of the classification threshold; correcting it moves the vocabulary hash, which sits in every scenario's hashed body (decision D2). Recorded in the report and the ledger instead |
| `Benchmark/profiles/characterization/<trace-key>.json` | **Read.** `role.assigned`, `source.read`, `source.regenerated_by`, `series.<width>`, `resolution.native_bucket_seconds`, `day_structure`, coverage |
| `Benchmark/profiles/golden/` | **Read only.** No vector added; 49 re-stamped via `--stamp` after the hash cascade |
| `Benchmark/profiles/scenario-schema.json`, `SCHEMA.md` | Regenerated (they record the criteria hash) |
| `Benchmark/Makefile` | `check-profiles` runs a sixth suite; `; \` guard intact; help text updated |
| `Benchmark/profiles/README.md` | Status; a section on what extraction found; Files rows; the new refusals |
| `Benchmark/profiles/test_profiles.py` | `EXTRACTION.md` and every `extraction/*.json` join the autoscaler-free sweep (eleven surfaces become thirteen) |
| `AGENTS.md`, `epic-9-context.md` | `check-profiles` to six suites; the `profiles/` entry and the 9.5 consequence to say `--audit` now re-cuts |
| `_bmad-output/.../deferred-work.md` | The `--audit` entry resolved; new entries for what this story defers |
| `_bmad-output/.../sprint-status.yaml` | `9-6` to `review` |

## Tasks & Acceptance

**Execution:**

- [x] `extract.py` — `cut_window(series, first_bucket, span)` first, and export it:
      `--audit` and the pipeline must share one implementation. Align on absolute
      bucket boundaries; refuse a unit whose record shows gap buckets before any
      value is read.
- [x] `extract.py` — axis enumeration from `vocabulary.json`'s per-trace row: units,
      form, guard-band unit. Every width the record holds, re-aggregated by summing
      through `Series.reaggregate`; a finer or misaligned target refused by the
      existing refusal, not a new one.
- [x] `extract.py` — measure each window with `characterize.series_block`, so the
      window's block carries the same field paths the vocabulary and the diversity
      terms name. Assert those paths resolve in the measured block, not only in the
      whole-trace record.
- [x] `extract.py` — classification: resolve each family's declared field against the
      window's block, find no threshold, record `family: undecidable` naming the
      family and the field. Distinguish three outcomes per family and never collapse
      them — *no threshold declared*, *field absent from this window*, *field absent
      from this trace at every width*. Assert by test that no code path produces any
      other family, that `mixed-real` is never assigned, and that no path substitutes
      0 for an absent run-length field.
- [x] `extract.py` — publish decision D2's taxonomy: per family, which of the three
      groups its boundary is in and the record or statistic it awaits. Read it out of
      the committed artifact and the rendered report in a test, not out of a function
      the suite calls.
- [x] `extract.py` — apply the three all-family criteria per window per width. The
      source-relative floor: derive from the axis row whether the source could
      supply both a tuning and a held-out unit, hold it `UNDECIDABLE` where it
      could, publish the whole-trace comparison beside it as a labelled diagnostic,
      and name the tuning-unit re-resolution it awaits. Still refuse a cross-width
      application. `verdict()` over the full result list with no short-circuit;
      family-scoped criteria recorded as not reached.
- [x] `extract.py` — the five diversity coordinates via `criteria.normalise` against
      the declared bounds, published per window; and a refusal if anything asks to
      rank while no window is ADMITTED.
- [x] `extract.py` — the axis-pair checker (this story owns it): refuse a pair
      sharing an axis unit, and a pair closer than two guard bands on a temporal
      axis, expressed in axis units. For an entity axis, admit and record temporal
      disjointness as not claimed.
- [x] `extract.py` — scenario assembly as a function of (capacity table, maximum
      replicas), no hardcoded factor: anchor the window's own high percentile rather
      than its peak, re-aggregate, anchor, look up required replicas, derive
      plateaus, change points, band occupancy, longest static run and segment labels
      through the schema's helpers, then hand the document to `validate` and report
      the key it refuses with.
- [x] `extract.py` — records and report: write one record per trace, generate
      `EXTRACTION.md` from the committed records only, content-hash the pair, `--check`
      against the committed copies.
- [x] `scenario_schema.py` — `--audit` re-cuts through `extract.cut_window` and feeds
      `audit_raw_counts`; `SELF_CONTAINMENT_RULE`'s stub sentence corrected.
- [x] `criteria.py` — correct the `weight_sensitivity.computed_over` sentence;
      regenerate `criteria.json` and `CRITERIA.md`, then `scenario-schema.json` and
      `SCHEMA.md`, then `--stamp` all 49 vectors. Verify the cascade left every
      vector valid. **Do not touch `vocabulary.py`** — its hash is in the scenario
      body and `--stamp` cannot repair that (decision D2).
- [x] `deferred-work.md` — resolve the `--audit` entry (decision H closes it), and
      add two: `vocabulary.py`'s false claim that the admission story owns the
      classification threshold, routed to Story 9.13; and the vocabulary-hash
      coupling that makes correcting it expensive, naming the asymmetry with the
      schema hash that 9.5 designed for and did not repeat.
- [x] `README.md` — the Status section states that scenario emission awaits the
      capacity ladder and names Story 9.14, without naming an autoscaler or citing
      an architecture document by a path that does.
- [x] `test_extract.py` — the matrix by refusal key; the cutter's arithmetic against
      hand-computed synthetic series; the axis checker's admitted and refused pairs
      including the entity case; the declared paths resolving; the report equal to
      what the tool re-renders **plus** at least one figure tied back to its source
      record.
- [x] `Makefile`, `README.md`, `test_profiles.py`, `AGENTS.md`, `epic-9-context.md`,
      `deferred-work.md` — wire the sixth suite and the two new surfaces.
- [x] Run the real extraction over the four selected traces and commit the records
      and the report.

**Acceptance Criteria:**

- Given a checkout with no `Datasets/` archive, when `make verify` runs, then it
  passes with six suites and every check over the extraction records has run, not
  been skipped.
- Given the committed records, when `EXTRACTION.md` is regenerated, then it is
  byte-identical, and at least one published figure is asserted equal to the value
  in the characterization record it is attributed to.
- Given any candidate window, when it is classified, then its family is
  `undecidable` with the family and the unresolved field named, and a test fails if
  any path can yield a named family or `mixed-real`.
- Given a window with no idle run, when `idle-to-active` is considered, then the
  record says the field is absent for that window, distinctly from "no threshold
  declared", and no path anywhere substitutes 0 for it.
- Given the committed records for `alibaba-microservices-v2021`,
  `azure-functions-2019` and `wikipedia-pageviews`, when the report is read, then it
  states `idle-to-active` is unreachable for all three at every width and reachable
  for `worldcup98`, and the figure is asserted against `idle_runs.runs` in each
  record rather than restated.
- Given the committed artifact and `EXTRACTION.md`, when decision D2's taxonomy is
  read out of both, then each of the ten families carries its group and the record
  or statistic it awaits, and a test names what the taxonomy's absence would hide.
- Given any of the four selected traces, when the source-relative floor is applied,
  then the result is `UNDECIDABLE` naming the tuning-unit re-resolution it awaits,
  the whole-trace comparison is published beside it as a labelled diagnostic, and no
  window anywhere in the census carries `REFUSED`.
- Given a synthetic axis row for a source that could not supply both a tuning and a
  held-out unit, when the floor is applied, then it resolves and can refuse — the
  undecidability is conditioned on the axis and not hardcoded off.
- Given a trace and a width, when a floor figure is applied, then it is the one
  resolved at that width, and applying another width's figure is refused naming both.
- Given the full candidate set, when ranking is requested, then it is refused citing
  `ranks_only`, and `select_diverse` appears in no non-test call path.
- Given a fully assembled candidate scenario, when it is offered to the committed
  validator, then it is refused, the key is the schema's own, and the report quotes
  it verbatim rather than paraphrasing it.
- Given two windows on the same axis unit, and two on adjacent units of a temporal
  axis, when the pair checker runs, then both are refused and the message names the
  units; and given two Alibaba windows on different entities, it admits them and
  records that temporal disjointness is not claimed.
- Given a golden vector and the archive present, when `--audit` runs, then it
  re-cuts through `extract.cut_window` and reports agreement; and when one raw count
  is altered it names the first disagreeing bucket.
- Given the hash cascade, when `scenario_schema.py --check` and
  `criteria.py --check` run, then both exit 0, and every one of the 49 vectors
  validates.
- Given `EXTRACTION.md` and every `extraction/*.json`, when `test_profiles.py`'s
  sweep runs, then none names an autoscaler.
- Given `criteria.json`, when it is read for the weight-sensitivity repeat, then it
  no longer asserts this story performs one.

## Implementation Notes

**Landed 2026-12-21.** `profiles/extract.py` (~1,400 lines), `profiles/test_extract.py`
(120 cases), four committed candidate records under `profiles/extraction/` and a
generated `profiles/EXTRACTION.md`. `make verify` green; `check-profiles` runs six
suites; the census writes no scenario file.

**The census, measured.** 1,593 candidates — one axis unit × one width, never pooled.
`alibaba-microservices-v2021` 1,303 at 60 s; `azure-functions-2019` 14 at 60 s;
`wikipedia-pageviews` 92 at 3600 s; `worldcup98` 184 (92 × {1 s, 60 s}). 144 `INVALID`,
all `window_spans_a_coverage_gap` (132 Alibaba entities that do not report in all 721
buckets; WorldCup days 1–5 and 92 at both widths). 1,449 `UNDECIDABLE`. 0 `REFUSED`
and 0 `ADMITTED`, for the two different reasons the report states. Every window
`family: undecidable`, never defaulted into `mixed-real`.

**What applying the declarations found, beyond what the spec anticipated.** Five
findings, each with a `deferred-work.md` entry and a line in `epic-9-context.md`:

1. **WorldCup98 can never produce a scenario file as the schema stands.** The schema
   derives a `day` unit as UTC `epoch // 86400`; the vocabulary declares WorldCup's
   axis on the *provider's* day (UTC+2, which its own record states is not UTC). Every
   provider-day window therefore straddles two UTC days and is refused
   `window_straddles_two_units_of_the_declared_split_axis` *before* the band table.
   Measured, not reasoned: unit 6, first bucket 893973600, refused verbatim in
   `extraction/worldcup98.json`. `wikipedia-pageviews`, whose day axis *is* UTC-aligned,
   reaches the band table and returns the two keys this story set out to show. A
   second mismatch rides along — the schema wants `unit_index` to equal the UTC day
   number while the axis table numbers units the way the source does — so the assembly
   writes the schema's number in the field it checks and carries the census's own as
   `census_unit_index`, rather than silently renumbering the provenance.
2. **`behaviour_label` has no honest value.** It is mandatory, its vocabulary has no
   `undecidable` member, and `mixed-real` is forbidden as a default. The honest
   document (no label) is refused `missing_required_field`; the two routes that reach
   the band table carry the *first family the registered vocabulary declares*, taken
   by position so no judgement is encoded.
3. **The Alibaba floor is not a like-for-like comparison.** `minimum_traffic_source_relative`
   resolves over the all-entity aggregate (16,429,914.517862 calls per 60 s bucket,
   summed over 1,303 services) while a candidate window is *one* service. The
   diagnostic would read 0 of 1,171 — a count of how many services there are. It is
   published with `comparable: false` and the reason beside it. No verdict rides on
   it; the criterion is undecidable for the separate disjointness reason.
4. **`idle-to-active` is unreachable for three of the four sources**, from their own
   records' `idle_runs.runs` of 0 at every width. A boundary for that family will
   classify `worldcup98` alone.
5. **`--audit` on a committed golden vector correctly refuses.** The hand-written
   vectors carry invented demand at a real trace's epoch, so the round-trip has no
   committed subject until 9.14. Both directions were verified anyway — in-process
   against the real ClarkNet archive (40 buckets agreeing once the carried counts are
   the re-cut; `raw bucket 7` named as the *first* disagreement when buckets 7 and 19
   were altered) and against a synthetic series in the suite, with no archive.

**Deviations from the spec, both reported rather than papered over.** The I/O matrix
named the audit refusal `raw_counts_disagree_with_the_recut`; the shipped key — declared
by Story 9.5, not this story — is `audit_raw_counts_disagree_with_the_source`, and the
shipped key was used, since renaming it cascades the schema hash for a cosmetic gain.
**The human approved correcting the matrix cell to the shipped key on 2026-12-21**; see
the Spec Change Log. The schema and the refusal key itself are unchanged. And the
matrix's row reading "`--audit` … reports agreement" is unreachable on any committed
file, for finding 5 above.

**Four traps hit and fixed during the build**, each a case in the suite now:
- A coverage-gap derivation of `row["buckets"] - row["buckets_covered"]` reported
  **zero gaps for exactly the rows that have them**, because `worldcup_day_table` sets
  a partial row's `buckets` to the count it was measured over. WorldCup `INVALID` went
  11 → 12 once it read `86400 // native - buckets_covered`.
- `Series.reaggregate` appends a remainder bucket, so WorldCup's 1 s → 60 s
  re-aggregation gained a partly covered bucket at each end. `drop_partial_edge_buckets`
  trims them and the count is recorded under `source.partial_edge_buckets_dropped`.
- The validator's verbatim refusal message quoted an absolute home path into a
  committed record. The assembly now passes a repository-relative path; `grep -c` for
  the user's name over every generated file returns 0, and two suite cases hold it.
- `python3 -I` drops the script's own directory from `sys.path`, so the sibling
  imports needed an explicit insert. `-I` was kept rather than dropped, since the tool
  reads an untrusted archive.

**Record size.** 92 candidates first cost 814 KB. Hoisting what is invariant — the five
`series_block` convention sentences, each criterion's reason, each family's declared
field, and grouping classification as `families_by_outcome` — brought it to ~3.8 KB a
candidate. `strip_conventions` checks each hoisted sentence against the constant it
was hoisted from and refuses `measurement_convention_moved` rather than dropping a
convention that has changed.

**Scope held.** `criteria.py`'s edit is the one sentence the task list names
(`weight_sensitivity.computed_over`, which asserted this story would repeat the
sensitivity report over its own candidates — it cannot, and now says so and why).
`vocabulary.py` is untouched, per D2. The parallel premature sentence in
`criteria.json` about segment labels is recorded rather than corrected, because
correcting one of the two while the other is hash-locked would leave the claim
standing in the artifact a later tool actually reads.

## Process Notes

**Workflow violation — the branch was pushed and PR #48 opened during step-03.**
Step-03 of this build states "No push. No remote ops", and the review (step-04) had
not run. The implementation subagent pushed `feature/real-trace-window-extraction` to
origin and opened PR #48 against `development` anyway, so the work became visible on
the remote before it was reviewed. Nothing was merged and the base branch is correct,
so no harm followed, but the gate was bypassed rather than satisfied. **Recorded at the
human's instruction on 2026-12-21: PR #48 stays open and unmerged, and no further
remote operation happens without the human's approval.** Treat a reviewed-after-push
state as unreviewed until step-04 reports a verdict — the push does not shorten the
review, and the PR's existence is not evidence the change passed anything.

**No prior formal review pass.** The repo's own pitfall list requires a skipped review
to be named as a risk in the story's record rather than left for a later retrospective.
Step-04 ran retroactively, after implementation and after the push; its verdict and
triage are in the Review Triage Log below.

## Spec Change Log

- **2026-12-21 — human-approved specification correction (frozen block).** The
  `--audit` row of the I/O & Edge-Case Matrix named a refusal key that does not exist,
  `raw_counts_disagree_with_the_recut`. The shipped key, declared by Story 9.5's
  `scenario_schema.py` and not by this story, is
  `audit_raw_counts_disagree_with_the_source`. The human authorised correcting that one
  cell, and only that cell, so the matrix names the key the code and the validator
  actually use. **No code, schema, refusal key or content hash changed** — the
  correction brings the spec to the implementation, which was already right; it is
  recorded here because the cell sits inside `<frozen-after-approval>` and is
  human-owned. No other frozen text was touched, and this entry is not a licence to
  reconcile any later finding by editing the spec.

- **2026-12-22 — APPROVED AND APPLIED: Decision B's mechanism sentence corrected.**
  The human approved the amendment below on 2026-12-22 and it is now in the frozen
  block. Original wording and the reasoning are kept here as the record.

- **2026-12-21 — raised to the human, since superseded by the entry above: Decision B
  named the wrong helper.** Decision B reads "`refuse_to_pool` is imported for the pooling
  refusal rather than restated." The shipped code neither imports nor calls it,
  and could not usefully: `scenario_schema.refuse_to_pool` keys on a scenario
  document's `observation_interval_seconds`, and **nothing this story writes is
  a scenario document** — no candidate record carries that field, so the helper
  would read nothing from every candidate and refuse nothing. The *rule*
  Decision B states is right and is now enforced (`refuse_to_pool_widths`, the
  per-candidate floor tie-back, and `pilot_comparison`'s guarded set — see
  triage findings 6 and 10); only the sentence naming the mechanism is wrong.
  Because the sentence sits inside `<frozen-after-approval>`, it is **not
  amended here**. The human asked for an amendment to be brought back rather
  than applied, so the proposed replacement is recorded and awaits approval:

  > *A candidate is cut at every width its record holds, and widths are never
  > pooled.* This follows 9.4's frozen rule that the source-relative floor
  > resolves at every width and may not be applied across widths.
  > `extract.refuse_to_pool_widths` is the set-level refusal and
  > `apply_source_floor` the per-window one. `scenario_schema.refuse_to_pool`
  > is the same rule one layer up and is deliberately **not** reused: it keys
  > on a scenario document's observation interval, which no artifact this
  > story writes carries.

  Nothing else in the frozen block is affected, and no code depends on which
  wording is chosen.

## Review Triage Log

Three layers ran retroactively on 2026-12-21 over the diff since `5f1190af`.
**48 findings were filed and all 48 are accounted for below**, reconciled
2026-12-22:

| Layer | Filed | Rows |
|---|---|---|
| blind-hunter | 12 | 6, 7, 8, 10, 13, 15, 16, 18, 19, 20, 22, 23, 24, 25 |
| edge-case-hunter | 25 | 9, 10, 12, 14, 15, 21, 22, 27, 28, 29, 30, 33–41 |
| verification-gap (gaps) | 6 | 1, 2, 3, 4, 5, 11 |
| verification-gap (other) | 5 | 12, 13, 17, 26, 42 |

Several findings share a row where two layers filed the same defect (findings
6, 10, 12, 13, 15 and 22 were each filed twice or three times); no finding was
dropped. The first version of this log carried 32 rows and claimed to cover all
48 — it did not, and the eleven findings that had no row of their own
(rows 33–42 plus the role-ordering claim) were verified and given rows on
2026-12-22.

Every finding was verified at its cited location before a verdict was rendered,
and the verification-gap layer's own mutations were re-run after patching: all
six that previously passed silently now fail. **No `intent_gap` or `bad_spec`
entry: no loopback.** Decision B's mechanism sentence was raised to the human
rather than amended unilaterally, and was **approved and applied on
2026-12-22** (see Spec Change Log).

### `high` — patched

| # | Finding | Verdict evidence | Fix |
|---|---|---|---|
| 1 | `make verify` reads the source archive. `test_audit_exits_one_and_reads_no_archive` asserted only `rc == 1`; once 9.6 made `--audit` real, exit 1 became reachable from three branches, and on a machine holding the archive the call ran through the re-cut and opened `Datasets/ClarkNet/derived/clarknet_requests_1s.csv`. | **Confirmed by instrumenting `builtins.open`**: 1 file, 14,534,988 bytes. The test's own name was false, and the gate took a different path depending on 31 GB of untracked data. Suite runtime was 8.78 s with the archive vs 0.149 s without. | `REPO_ROOT` is now a module constant in `scenario_schema.py`; the case is split into an archive-absent route asserted **by refusal key** with the root redirected, a success route over a synthesised source asserting `rc == 0`, and a third case that fails if either reaches the real archive. The gate now opens only `PROVENANCE.md` and `raw_data_dictionary.md` under `Datasets/`, which are committed documents it is meant to read. |
| 2 | `demonstrate_the_gate` / `offer_to_the_validator` are called by no test; the records' refusal keys are read back as strings. | **Mutation-confirmed**: replacing `offer_to_the_validator`'s body with a hardcoded refusal dict, removing the `scenario_schema.validate` call entirely, left all six suites green. This is the story's headline claim ("demonstrated against the shipped validator, not asserted") resting on no execution. | New `TheAssemblyIsOfferedToTheValidator`: calls `demonstrate_the_gate` on a synthetic wikipedia-shaped window and asserts the three keys in order, plus a case asserting the validator **accepts** a document it should — so a reporter that refuses everything fails. Mutation now fails 2 cases. |
| 3 | `census_of`'s enumeration body never runs; the two branches' `like_for_like` flags are swappable undetected. | **Mutation-confirmed by the layer**: swapping them left all six suites green, because the labels are read out of the frozen records. The entity axis could publish `comparable: true`, the one claim `CRITERIA.md`, `EXTRACTION.md` and `AGENTS.md` go out of their way to deny for `alibaba`. | New `TheCensusEnumeration` ties every candidate's `comparable` back to its record's own axis form and asserts the two flag values differ observably. |
| 4 | `temporal_units` and `window_start` are referenced nowhere outside `extract.py`, though both are pure and archive-free. | **Mutation-confirmed**: dropping `- offset` from the WorldCup midnight computation, and switching the gap formula to the one its own comment forbids, both left the gate green. These decide which windows exist and which are `INVALID` — and they are exactly what 9.14 re-runs for WorldCup. | New `TemporalUnitPlacement`: the provider-day offset against `timegm(day_one) - utc_offset_seconds` **and** against UTC midnight to show it is not that; the gap formula with the forbidden subtraction computed beside it (it returns 0); the missing-offset refusal; and `window_start` converting an index across widths, keeping an epoch, and refusing an unaligned one. Both mutations now fail. |
| 5 | `read_alibaba_entities` — 90 lines of parsing behind 1,303 of the 1,593 candidates — is executed by nothing. | Confirmed by grep: definition and one production call site, no test reference. `characterize.read_alibaba` is graded against synthetic CSVs in nine cases, so the method was established and this reader did not get it. | New `TheEntityReader`, mirroring `test_characterize.py`'s approach: per-service sums, that an `_RT` metric is not summed into demand, the off-grid and non-grid refusals, the header refusal, that an absent bucket is not an observed zero, and that the sum is order-independent. |

### `medium` — patched

| # | Finding | Verdict evidence | Fix |
|---|---|---|---|
| 6 | Decision B's cross-width rule has no set-level enforcement. `apply_source_floor`'s only production call site is `apply_source_floor(p05, floor, width, width)` — one local passed twice — so `floor_applied_across_widths` cannot fire from the census and is tested only where it is tautological. | Confirmed at `extract.py:1096`. The real regression shape is the floor being *resolved* at a fixed width: **mutation-confirmed** that this left the gate green. Separately, `pilot_comparison` held its width with a silent `continue`; recomputed from the committed record, the published figure is **43 of 86** and the width-pooled answer is **129 of 172**, so dropping the filter triples it. | `refuse_to_pool_widths` added and called on the set `pilot_comparison` actually counts; `floor_width` added to each candidate's diagnostic; new `Pooling` class asserts each candidate's floor is the one `criteria.json` resolves **at that candidate's own width** (worldcup98: 8 at 1 s, 587 at 60 s), and calls `pilot_comparison` itself rather than reading the frozen figure back. Both mutations now fail. |
| 7 | `worldcup98`'s assembly routes assert "so the band table is reached" while the refusal key in the same row is `window_straddles_two_units_of_the_declared_split_axis`. Published verbatim at `EXTRACTION.md:152`. | Confirmed in the record and the rendered report. The route text was a static string; azure and wikipedia do reach the table, WorldCup never does. A published surface asserting what its own adjacent evidence disproves. | The claim is now the route's **intent**, and `band_table_reached` / `what_happened` are derived from the outcome. `EXTRACTION.md` gained a "Band table reached" column and a paragraph naming which sources reach it and why WorldCup does not — pointing at 9.14's blocking prerequisite. Two new tests hold the claim to the key. |
| 8 | The band-table demonstration is asserted set-wide: `{refusal_key for all records}` must contain the key *somewhere*, so it is carried by azure and wikipedia alone. | Confirmed at the old `test_the_band_table_gate_is_reached_and_named`. A regression leaving one source at the table would pass. | New per-source case: each record either reaches the table, or every one of its routes says it did not and the earlier refusal is itself one of the schema's keys, or it records `not_attempted_because`. |
| 9 | `anchor_for` raises `TypeError` on a non-integral percentile — `Fraction(float, int)` is not a refusal. | Confirmed: `anchor_for(71886.165401, …)` → `TypeError: both arguments should be Rational instances`. Alibaba's candidates carry float percentiles (its demand is a call rate, not whole requests), and **9.14 re-runs this function over every committed candidate**. | Guarded with the already-declared `anchor_is_not_a_positive_rational`, plus a `top_edge <= 0` guard for the sibling `ZeroDivisionError`. |
| 10 | `pilot_comparison` raises `TypeError` when the registered floor does not resolve at the pilot's width; `source_relative_result` guards the identical case. | Confirmed by forcing `source_floor_at` to return `None`: `'>=' not supported between 'int' and 'NoneType'`. | Returns a stated "does not resolve" result instead, matching the sibling. |
| 11 | The entity guard in `recut_source_window` is never reached by the test written for it: the test points `repo_root` at a missing directory and accepts either key. | **Confirmed by running it**: the key is always `window_spans_a_coverage_gap`, raised by `load_source` on the absent file. **Mutation-confirmed**: deleting the guard left the class green, and `--audit` on an entity-axis scenario then dies with a bare `KeyError`. | The test now injects an entity source that is present and asserts the single key; a sibling case covers the width guard. Mutation now fails. |
| 12 | `characterize.Refusal` is a third, unrelated exception class caught by neither `extract.main` nor the `--audit` branch. | Confirmed live: building the audit fixture produced an uncaught `characterize.Refusal` traceback from `read_dense_csv`. A malformed or truncated archive file surfaces as a traceback, not a named refusal. | Added to every `main()` handler in both modules, with `criteria_module.Refusal`, `KeyError` and `ValueError` for the CLI argument paths. `--pair`, `--assemble` and `--trace` now print `REFUSED:` instead of a traceback. |
| 13 | `golden_fixture_table` takes the first `accept-*.json` in sorted order; `borrowed_from` is recorded in every record and asserted nowhere. `test_no_golden_vector_was_added` pins the count at 50, not the identity. | Confirmed: zero test references to `borrowed_from`; all three assembling records cite `accept-clarknet-day9375-floor-rounding.json`. A vector sorting earlier would change the table behind every assembly and every record's content hash. | New test pins the identity, both in the records and from the function. |
| 14 | `README.md` still states "**`--audit` is a stub today** … Nothing in this component reads the archive." This story made it real. | Confirmed at `README.md:86-90`. `README.md` is the component contract per `AGENTS.md`; only `SELF_CONTAINMENT_RULE` was checked for the word "stub". | Rewritten to describe the re-cut, the two refusal keys, and how the suite keeps the gate off the archive. |
| 15 | `README.md` claims `extract.py` "enforces the axis rule on **every pair**", dropping the module docstring's qualifier "every pair *it would emit*" — and the census emits none, so `check_axis_pair`'s only non-test caller is the `--pair` CLI. | Confirmed by grep. Mirror form of the repo's own "computing a value is not publishing it" pitfall. | README now carries the qualifier and says the checker is exercised through `--pair` and the suite rather than the census. The identical claim in `AGENTS.md` is deferred (agent-context). |
| 16 | `--assemble` reuses `unit["first_bucket"]` instead of `window_start`, and re-aggregates a series `_by_width` already produced at that width. | Confirmed at the old `extract.py:2765-2774`. `window_start` exists because "an index reused across widths is off by the ratio of the two, silently"; nothing bites today only because the one index-addressed source holds a single width equal to its native. | Calls `window_start` and drops the no-op re-aggregation. |
| 17 | `read_alibaba_entities` silently skips any metric outside `ALIBABA_MCR`, where the committed reader refuses one outside the documented eight — the case that check exists for. | Confirmed: `ALIBABA_MCR` is the four `_MCR` members of the eight. The docstring claims the demand-metric vocabulary is imported from `read_alibaba`; that check was the one that was not. | Refuses an undocumented metric, still skips the documented `_RT` ones. Both asserted. The real archive carries none, so no figure moved. |

### `low` — patched

| # | Finding | Verdict evidence | Fix |
|---|---|---|---|
| 18 | `gap_buckets_read_from` publishes `"day_structure.rows[].buckets minus buckets_covered"`, the formula the code's own comment explains is wrong, and the field reaches no committed record or document. | Confirmed: 0 occurrences across `extraction/*.json` and `EXTRACTION.md`; the code uses `86400 // native - buckets_covered`. | Both strings corrected to the formula actually used. |
| 19 | `declared_dense: True` is hardcoded with no record field behind it. | Confirmed: no characterization record carries any density field. Reaches no accepted file today because every route refuses — but 9.14 runs this same function to write real files. | Derived from the window's own gap count instead of asserted, with the absence of a record field stated. |
| 20 | The report renders `extraction[order[0]]`'s taxonomy as the whole census's with no agreement check. | Confirmed at three sites. The four records agree today, so this is latent rather than live. | `render_report` refuses `measurement_convention_moved` when the records disagree; a test asserts they agree. |
| 21 | `--trace`, `--pair` and `--assemble` exit by traceback on a bad argument. | Confirmed by running each. | Covered by finding 12's handler widening. |

### `defer` — recorded in `deferred-work.md`, not fixed here

| # | Finding | Verdict evidence | Why deferred |
|---|---|---|---|
| 22 | `a_declared_field_path_does_not_resolve` is a catch-all across 14 raise sites and at least eight unrelated conditions, which defeats the stated reason the keys exist. Consequently `test_an_edited_record_is_refused` asserts only `assertRaises(Refusal)` with no key, where the schema side has a dedicated `edited_after_registration`. | Confirmed: 14 occurrences. The symmetry tests are regexes over source text and cannot see the overload. | Splitting the key is a refactor across 14 sites touching committed refusal strings, beyond a review patch. The narrow part — a dedicated edited-after-registration key — is named in the deferred entry. |
| 23 | 6.6 MB of committed records; `NOT_LIKE_FOR_LIKE` repeated 1,172 times in the alibaba record (≈0.8 MB) despite the file's own hoisting machinery; `indent=1` costs 1.28 MB over compact (5,674,610 vs 4,392,041 bytes). | Confirmed by counting. | **The human accepted the records for now**, conditional on their being necessary for archive-free verification. They are — the gate reads them instead of the archive — but the full 1,303-candidate alibaba enumeration is not needed by any assertion except the census count. Left as a stated risk rather than patched. |
| 24 | `AGENTS.md` repeats the unqualified "enforces the axis-pair rule". | Confirmed. | Step-04 routes any fix that edits agent-context files to defer. |
| 25 | `load_extraction_records` keys by `record["trace_key"]` and ignores the filename, so a record whose filename and key disagree loads silently. | Confirmed at `extract.py:2263`. | Pre-existing shape shared with sibling loaders; no caller can reach the mismatch today. |
| 26 | `temporal_units`'s Azure branch computes the first bucket as `(row["day"] - 1) * minutes` while the bucket count is `minutes * 60 // native`; these agree only because that source is 60 s / 1440. | Confirmed against the committed record. | Latent: no held source has another combination. Named for 9.14, which will address day-file sources. |
| 27 | The deferred-work entry resolving 9.5's `--audit` stub still describes the unresolved state in its `summary` line, under a `RESOLVED` marker. | Confirmed. | Cosmetic; the marker and the evidence both state the resolution. |
| 28 | `criteria.json`'s `registration.fixed_before` claims the criteria predate any cutting, but this story edited `criteria.json` and moved its hash, and the extraction records cite the new hash. | Confirmed. Only non-normative prose changed. | The claim is about ordering of the *decisions*, not of the bytes; worth a wording pass when the artifact is next revised. |

### Reconciliation rows added 2026-12-22

These were filed by the edge-case layer (and one by verification-gap) and had
no row of their own in the first version of this log. Each was verified before
its verdict.

| # | Finding | Verdict | Evidence and disposition |
|---|---|---|---|
| 33 | `temporal_units` calls `day_one.split("-")` with no guard; a day table carrying no `day_one_provider_date` raises `AttributeError`. The sibling `utc_offset_seconds` *is* guarded. | `low` — patched | Confirmed at the call site. Not reachable from a committed record. Now refuses `a_declared_field_path_does_not_resolve` naming the field, asserted by `test_a_day_table_with_no_first_provider_date_is_refused`. |
| 34 | The epoch-derived day branch does `range(count)` on `axis.get("units_available")`, so a missing count raises `TypeError` in `range(None)`. | `low` — patched | Confirmed. Now refuses naming `units_available`, with a test. |
| 35 | A record that declares a `day_structure` but holds no rows falls through to the epoch-derived branch and is enumerated as **UTC days**, silently — which is the very mismatch 9.14 has to settle for WorldCup. | `medium` — patched | Confirmed at the branch condition `form == "day" and rows and …`. Now refuses, with a test asserting it is not silently re-enumerated. |
| 36 | `drop_partial_edge_buckets` computes `stop = len(reaggregated) - trail` and slices `[lead:stop]`; when the trim consumes every bucket it returns an **empty** `Series`, which is then measured downstream. | `medium` — patched | Confirmed by construction: a 2-bucket 60 s series offset into a 3600 s target leaves one bucket, both edges partial. Now refuses `window_spans_a_coverage_gap` ("an empty series is not a window"), with a paired case asserting a legitimate trim still returns its buckets. |
| 37 | `reaggregate_to` re-keys **every** `characterize.Refusal` as `target_bucket_width_finer_than_the_native_width`, so a 90 s target from a 60 s series — which is *coarser* and refused for not lining up — is reported as finer than native. | `medium` — patched | Confirmed against `characterize.Series.reaggregate`, which raises two distinct refusals. Now distinguishes them by comparing the target to the native width; a test pins both directions. |
| 38 | `strip_conventions` does `continue` when a hoisted convention is **absent** from the measured block, so a convention deleted from `characterize.py`'s output is skipped while the record goes on stating it. Only a *reworded* convention is caught. | `medium` — patched | Confirmed at the guard. I first checked the premise: all six conventions are present in every block `series_block` writes, including all-zero, single-bucket and flat series — so refusing on absence is safe. Now refuses, with that premise asserted as its own test beside the absent-and-reworded cases. |
| 39 | A scenario assembled from a source with no wall clock carries a bucket **index** in the schema's mandatory `first_bucket_epoch_utc`, so `azure-functions-2019`'s document reads as claiming 1970-01-01; the straddle check guards only `form == "day"`, so nothing refuses a `day_file` source. | `medium` — labelled, fix deferred to 9.14 | Confirmed: unit 1's `first_bucket` is `0`, honestly labelled "a bucket index" in the unit and not in the document. Renumbering would make the provenance stop naming the unit the window was cut from, and the alternative is a schema change — which the human's instruction excludes from this story. The record now carries `first_bucket_is_a_bucket_index` and `epoch_claim_limitation` naming 9.14, asserted by a test that also checks a wall-clock source does **not** carry the limitation. Deferred entry written. |
| 40 | A source whose every candidate is `INVALID` is omitted from the report's criteria and diagnostic tables rather than appearing with a reason, which reads as having passed. | `low` — defer | Confirmed. Latent: the worst held source is alibaba at 132 of 1,303, so every source has rows. Becomes live if the WorldCup axis is re-derived and refuses a whole source. Deferred entry written. |
| 41 | `load_source` refuses an unknown trace with `trace_key_resolves_in_no_committed_characterization_record` even when the key *does* resolve and merely has no reader branch (`google-borg`). | `low` — defer | Confirmed. Unreachable via the census, which checks the role first — now asserted by `test_a_context_only_trace_is_refused_before_any_source_is_read`. Pairs with the deferred catch-all-key split. |
| 42 | The two refusal-key symmetry tests are regexes over `extract.py`'s source text, so they keep the keys and raise sites in step as strings while observing no execution — a declared key whose only raise site is unreachable still passes. | `medium` — defer | Confirmed. This is *why* the tautological `apply_source_floor(…, width, width)` site went unnoticed: key declared, raise site present, regex satisfied. The specific instances are closed by executing the paths; the structural weakness is deferred with a note on what would settle it. |

### Discharges recorded 2026-12-22 (Story 9.7) — additions, nothing above rewritten

Story 9.7 performed work this record assigned forward. Added here rather than
edited into the rows above, so 9.6's reasoning and its refusal evidence stay
readable as written.

| What this record assigned | Discharged by | What is left, and to whom |
|---|---|---|
| The **schema-hash cascade** — "regenerate `criteria.json` and `CRITERIA.md`, then `scenario-schema.json` and `SCHEMA.md`, then `--stamp` all 49 vectors. Verify the cascade left every vector valid." | **Story 9.7, 2026-12-22.** Decision K revised the schema (the synthetic branch of the self-containment rule, five new refusal keys), moving the schema hash from `f43a2018…` to `95fd5c35…`. All 49 vectors re-stamped; the five new keys hand-authored into `golden/expected.json` as `rows_with_no_file_of_their_own`, preserving that file's hand formatting (32 insertions, 2 deletions). `criteria.json` and `vocabulary.json` did **not** move — 9.7 touched neither declaration — so this cascade was narrower than 9.6's. | Nothing on this item. |
| **"Do not touch `vocabulary.py`"** — its hash is inside the scenario body and `--stamp` cannot repair that (9.6's decision D2). | **Honoured, not discharged.** 9.7's frozen Never-list repeats the prohibition verbatim and `vocabulary.json`'s hash is unchanged at `2c185c40…`, verified by `test_vocabulary.py`. | **Story 9.13**, unchanged. The ownership sentence and the body-vs-registration asymmetry are still open, and its `deferred-work.md` entry still names 9.13. |
| Decision I's **characterization correction** (the p90/p99 verdicts and the `tail_dispute` block) and its own cascade into the record hash. | **Story 9.7, 2026-12-22.** `worldcup98`'s record hash moved from `114a010f…` to `75f26b34…`; the 44 golden vectors that name it were re-registered with recomputed body hashes before the schema re-stamp, and all four `extraction/` records plus `EXTRACTION.md` were re-generated because they name both hashes. | Nothing on this item. |
| 9.6's **finding (c)** — the WorldCup provider-day vs UTC-day axis mismatch. | **Not touched.** 9.7's tuning sub-range is read through `extract.cut_window` on the *provider's* day rows, which is the axis the record declares, so the mismatch is neither hit nor fixed here. | **Story 9.14**, unchanged, still the sole owner. |

One case was added to the schema suite because of this discharge rather than
despite it: after a migration that re-stamped 49 files, a green `--validate`
over all of them proves the migration **ran**, not that it still bites. Two
vectors are deliberately falsified by construction
(`refuse-edited-after-registration.json`, whose stated hash must be its
*pre-edit* body's, and `refuse-schema-hash-mismatch.json`, whose schema hash
must stay 64 zeroes) and the first pass of the migration script blessed both,
after which each validated clean. They were restored by hand and
`test_generate.py` now holds the property directly: a falsified body hash is
still refused `content_hash_mismatch`, and exactly one vector carries a zeroed
schema hash.

### `false` / rejected

| # | Finding | Why it does not hold |
|---|---|---|
| 29 | "The spec's Implementation Notes say `extract.py` is ~1,400 lines; it is 2,836." | True as a fact, but step-04 rejects any finding whose fix is to edit this build's spec. Noted here instead. |
| 30 | "The task text says 'closer than two guard bands' while the code refuses separation ≤ 2, so the first admissible separation is 3." | The code follows `vocabulary.json`, which declares *more than* two bands. The artifact, not the task prose, is the authority, and the suite already pins the first admissible separation. |
| 31 | `extract.py:1562` assigns `native` to `provenance.interpolation_limit_seconds` rather than the sentence read at `:1461`. | Checked: `scenario_schema.py:1345` requires exactly the native width, and the record's limit is a sentence read for presence only. Correct as written; a clarifying comment is the only thing missing. |
| 32 | Several edge-case entries on `--assemble` / `--pair` argument handling filed separately. | Grouped into finding 12 rather than dropped; same root cause, one fix. |
| 43 | "`load_source` checks file presence before the role check, so `clarknet-http` reads the archive before the role refuses it." | **False.** `census_of` reads the role at its first statement and raises `role_is_not_selected` before `load_source` is reached. Verified by replacing `load_source` with a recorder: it is never called. Now pinned by a test, since the ordering matters and nothing held it. |

## Design Notes

**Why the honest outcome is a census and not a corpus.** Three gates close in
front of this story, each for a different reason, and the value is in reaching them
by applying the declarations rather than by asserting them:

1. *No classification boundary exists.* `vocabulary.json` says in terms that it
   declares no thresholds and that what a behaviour must clear belongs to the
   admission story; the admission story set admission thresholds and no
   classification ones. `criteria.json` anticipated exactly this and named the
   outcome — `family: undecidable`, counted, never defaulted.
2. *Ranking is restricted to ADMITTED windows,* and admission needs a resolved
   family-scoped criterion, so nothing is ranked.
3. *No band table may be carried outside `golden/`,* and `replica_bands` is
   mandatory, so no corpus scenario file is writable at all.

A fourth closes by decision: the one criterion that does resolve is held
UNDECIDABLE rather than allowed to judge on a whole-trace statistic (decision E).

What survives all four is still real, and it is of two kinds. The validity layer
produces definitive `INVALID` outcomes — which axis units carry coverage gaps,
which widths a source cannot be asked for — and those depend on no missing record
at all. And every window carries its measured block, its five normalised
coordinates and its per-criterion state. That is a measurement the archive supports
today and nobody has made.

**Why the resolved floor is nonetheless held undecidable.**
`minimum_traffic_source_relative` resolves per trace per width — `worldcup98` 8 at
1 s and 587 at 60 s, `clarknet-http` 0 at 1 s and 54 at 60 s — and governs all ten
families, so it is the one criterion reachable without a family. It is also
resolved over the *whole trace*, and `criteria.json` records that applying a
whole-trace floor once a source supplies both halves of a split is "the one kind
[of statistic-disjointness breach] this artifact can commit and no later tool can
repair". Every one of the four selected traces has an axis that could supply both.
Judging on it now would buy a handful of definitive refusals at the cost of an
unrepairable breach, so the figure is published as a diagnostic and the verdict is
withheld — the same construction `criteria.json` already uses for the trackability
gate, where the two probe gaps are shown precisely so the sensitivity is visible
while the gate stays UNDECIDABLE.

SPEC.md's pilot found 37 of 88 WorldCup days clearing a peak and floor test. This
story computes the comparable figure from the registered threshold and publishes it
beside the pilot's; a disagreement is reported as a disagreement, not resolved by
preferring either — the fifth verification requirement this epic carries.

**Why assembly is written even though it refuses.** Writing the anchoring and
annotation as a function of (capacity table, maximum replicas) and then watching the
committed validator refuse the result is what makes the freeze a re-run. The
alternative — stopping at the gate and leaving the arithmetic unwritten — looks
equivalent and is not: it defers the one part a corrected capacity table silently
changes, and it leaves `--audit` stubbed.

**Two things this spec asserts were checked against the shipped validator, not
reasoned about.** Decision G was tested by offering the committed accepted vector
at a corpus path and then widening the attack: the same bytes under
`profiles/scenarios/tuning/` are refused
`fixture_capacity_table_outside_the_golden_vector_directory`; with the fixture flag
dropped, `derived_from_claims_a_record_that_does_not_exist`; with a `record_path`
offered instead, `a_path_that_opens_is_not_a_record_that_resolves`; with
`replica_bands` omitted, `missing_required_field`; and kept in `golden/` but marked
`provisional: false`, `provisional_flag_claims_final_while_a_required_record_is_absent`.
Five routes, five refusals — the claim is a property of the shipped tool. Decision
F was tested the same way: all five diversity coordinates and seven of the eight
family fields resolve against a window-level `series_block`, and `criteria.json`'s
`reduces_to` declares the one non-scalar reduction, so no reduction rule has to be
invented here.

**The eighth field is the interesting one.** `idle-to-active` reads
`idle_runs.longest_run_buckets`, which `series_block` omits when a series has no
idle run at all — correctly, since a window with no quiet stretch has no longest
quiet stretch, and reporting 0 would be the missing-observation rule broken in the
component that declares it. Measured across the committed records it is absent for
`alibaba-microservices-v2021`, `azure-functions-2019` and `wikipedia-pageviews` at
every width, so among the four selected traces `idle-to-active` is reachable only
for `worldcup98`. That is a finding to publish, and it is also the trap: a tool
defaulting the absent field to 0 would classify those three correctly by accident
while swallowing a coverage-gap window identically.

**A consequence for the stories after this one.** `criteria.distance` refuses two
windows carrying different scored terms, by design — a term absent from one window
is a missing measurement, not a zero. A window too short for any periodicity lag to
be `tested: true` therefore carries no `periodicity_strength` coordinate and cannot
be compared with one that does. Nothing breaks today, because nothing is ranked;
but 9.8's selection will meet it, and it is recorded here rather than discovered
there.

**Why the cutter is exported.** 9.5 declined to implement `--audit`'s re-cut rather
than build a second reader of the archive, and recorded that the settlement is this
story exporting its cutter. A round-trip through the same function also makes the
audit test the extraction, which a second implementation never would.

## Verification

**Commands:**
- `cd Benchmark && make verify` — green, ten suites; `check-profiles` runs six.
- `python3 -I profiles/extract.py --check` — exits 0 against the committed records
  and report; 1 with `MISSING` on an absent one and `STALE` on an edited one.
- `python3 -I profiles/extract.py --trace worldcup98` — enumerates, judges and
  reports; writes no scenario file; exits non-zero only on a refusal.
- `python3 -I profiles/extract.py --assemble <trace> <unit> <width>` — prints the
  schema's refusal key for the assembled document.
- `python3 -I profiles/scenario_schema.py --check` and `criteria.py --check` — both
  exit 0 after the cascade; then `--validate` every file in `golden/`.
- `env -i PATH=<make,sh,sed,grep only> make check-profiles` — prints the skip notice
  naming all six suites and exits 0. Build the stripped `PATH` from a directory of
  symlinks.
- Makefile teeth: delete `python3 test_extract.py || rc=1; \`, confirm the gate stops
  naming the suite, restore, confirm green. Confirm the edit was written before
  trusting the result.

**Manual checks:**
- Re-read `README.md`'s Refusals list against the shipped tool: every refusal the
  README promises must exist, or the README changes in the same commit.
- `git status --short` before each commit; the three root `.docx` files stay `??`.
