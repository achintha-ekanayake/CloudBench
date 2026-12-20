---
title: 'Real-trace window extraction into scenario files'
type: 'feature'
created: '2026-12-21'
status: 'in-review' # draft | ready-for-dev | in-progress | in-review | done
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
every width and may not be applied across widths. `refuse_to_pool` is imported for
the pooling refusal rather than restated.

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
| `--audit` with the archive | A golden vector, archive present | Re-cuts through `cut_window` and compares; refuses naming the first disagreeing bucket | `raw_counts_disagree_with_the_recut` |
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

- [ ] `extract.py` — `cut_window(series, first_bucket, span)` first, and export it:
      `--audit` and the pipeline must share one implementation. Align on absolute
      bucket boundaries; refuse a unit whose record shows gap buckets before any
      value is read.
- [ ] `extract.py` — axis enumeration from `vocabulary.json`'s per-trace row: units,
      form, guard-band unit. Every width the record holds, re-aggregated by summing
      through `Series.reaggregate`; a finer or misaligned target refused by the
      existing refusal, not a new one.
- [ ] `extract.py` — measure each window with `characterize.series_block`, so the
      window's block carries the same field paths the vocabulary and the diversity
      terms name. Assert those paths resolve in the measured block, not only in the
      whole-trace record.
- [ ] `extract.py` — classification: resolve each family's declared field against the
      window's block, find no threshold, record `family: undecidable` naming the
      family and the field. Distinguish three outcomes per family and never collapse
      them — *no threshold declared*, *field absent from this window*, *field absent
      from this trace at every width*. Assert by test that no code path produces any
      other family, that `mixed-real` is never assigned, and that no path substitutes
      0 for an absent run-length field.
- [ ] `extract.py` — publish decision D2's taxonomy: per family, which of the three
      groups its boundary is in and the record or statistic it awaits. Read it out of
      the committed artifact and the rendered report in a test, not out of a function
      the suite calls.
- [ ] `extract.py` — apply the three all-family criteria per window per width. The
      source-relative floor: derive from the axis row whether the source could
      supply both a tuning and a held-out unit, hold it `UNDECIDABLE` where it
      could, publish the whole-trace comparison beside it as a labelled diagnostic,
      and name the tuning-unit re-resolution it awaits. Still refuse a cross-width
      application. `verdict()` over the full result list with no short-circuit;
      family-scoped criteria recorded as not reached.
- [ ] `extract.py` — the five diversity coordinates via `criteria.normalise` against
      the declared bounds, published per window; and a refusal if anything asks to
      rank while no window is ADMITTED.
- [ ] `extract.py` — the axis-pair checker (this story owns it): refuse a pair
      sharing an axis unit, and a pair closer than two guard bands on a temporal
      axis, expressed in axis units. For an entity axis, admit and record temporal
      disjointness as not claimed.
- [ ] `extract.py` — scenario assembly as a function of (capacity table, maximum
      replicas), no hardcoded factor: anchor the window's own high percentile rather
      than its peak, re-aggregate, anchor, look up required replicas, derive
      plateaus, change points, band occupancy, longest static run and segment labels
      through the schema's helpers, then hand the document to `validate` and report
      the key it refuses with.
- [ ] `extract.py` — records and report: write one record per trace, generate
      `EXTRACTION.md` from the committed records only, content-hash the pair, `--check`
      against the committed copies.
- [ ] `scenario_schema.py` — `--audit` re-cuts through `extract.cut_window` and feeds
      `audit_raw_counts`; `SELF_CONTAINMENT_RULE`'s stub sentence corrected.
- [ ] `criteria.py` — correct the `weight_sensitivity.computed_over` sentence;
      regenerate `criteria.json` and `CRITERIA.md`, then `scenario-schema.json` and
      `SCHEMA.md`, then `--stamp` all 49 vectors. Verify the cascade left every
      vector valid. **Do not touch `vocabulary.py`** — its hash is in the scenario
      body and `--stamp` cannot repair that (decision D2).
- [ ] `deferred-work.md` — resolve the `--audit` entry (decision H closes it), and
      add two: `vocabulary.py`'s false claim that the admission story owns the
      classification threshold, routed to Story 9.13; and the vocabulary-hash
      coupling that makes correcting it expensive, naming the asymmetry with the
      schema hash that 9.5 designed for and did not repeat.
- [ ] `README.md` — the Status section states that scenario emission awaits the
      capacity ladder and names Story 9.14, without naming an autoscaler or citing
      an architecture document by a path that does.
- [ ] `test_extract.py` — the matrix by refusal key; the cutter's arithmetic against
      hand-computed synthetic series; the axis checker's admitted and refused pairs
      including the entity case; the declared paths resolving; the report equal to
      what the tool re-renders **plus** at least one figure tied back to its source
      record.
- [ ] `Makefile`, `README.md`, `test_profiles.py`, `AGENTS.md`, `epic-9-context.md`,
      `deferred-work.md` — wire the sixth suite and the two new surfaces.
- [ ] Run the real extraction over the four selected traces and commit the records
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
names the audit refusal `raw_counts_disagree_with_the_recut`; the shipped key is
`audit_raw_counts_disagree_with_the_source` and the shipped key was used, since
renaming it cascades the schema hash for a cosmetic gain. And the matrix's row reading
"`--audit` … reports agreement" is unreachable on any committed file, for finding 5
above.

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

## Spec Change Log

## Review Triage Log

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
