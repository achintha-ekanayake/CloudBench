---
title: 'Family vocabulary and the split axis'
type: 'feature'
created: '2026-12-20'
status: 'done' # draft | ready-for-dev | in-progress | in-review | done
route: 'dispatch'
review_loop_iteration: 0
baseline_commit: '9b1607295a8b47be561f207d8976eb32517ce7c7'
context: ['_bmad-output/implementation-artifacts/epic-9-context.md']
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** Stories 9.4, 9.6, 9.7 and 9.8 all need two declarations that do not exist. Without the **family vocabulary**, Stories 9.6 and 9.7 invent labels as they go and Story 9.4 has nothing to scope a criterion to — CAP-4 is explicit that the vocabulary is "declared before extraction begins". Without the **split axis**, Story 9.8 can only filter leakage after the fact, and the one kind of leakage it most needs to stop cannot be caught that way at all: a 09:00–10:00 tuning window and a 09:15–10:15 held-out window are different files sharing 45 minutes of the same data, so both content hashes are honest and neither reveals the overlap. The axis has to make the overlapping pair unproducible, not detectable.

**Approach:** One registered, content-hashed declaration carrying both halves — the ten families with the measured behaviour each is scored on, and the per-source split axis with its guard band — fixed before any window is cut or any shape generated. Each family names the characterization record fields its behaviour is read from, so Story 9.4 can attach a threshold to a field that exists and Story 9.6 classifies against a fixed vocabulary. The axis half is a rule *plus* the per-trace table that applying the rule to Story 9.2's records produces, so Story 9.6 reads a decided axis rather than re-deriving one.

## Boundaries & Constraints

**Always:**
- **This story declares; it does not threshold, classify, cut or admit.** It names the behaviour each family is scored on and the record field that behaviour is read from. The numeric threshold that behaviour must clear is Story 9.4's and must not appear here in any form, including as a default, an example or a comment.
- **All ten families are declared**, as CAP-4 fixes them: `static`, `step-up`, `step-down`, `ramp`, `burst`, `periodic`, `fluctuation`, `idle-to-active`, `saturation`, `mixed-real`. `idle-to-active` is the one coverage gap the predecessor corpus identified in itself and never closed, and the only family under which a genuinely quiet stretch is the declared question rather than filler. No family is dropped because the held traces cannot currently supply it; CAP-4 says no scenario is required to exercise every behaviour.
- **Every family names the record field its behaviour is read from**, and a family whose behaviour has no field in Story 9.2's record schema is a declared gap with the reason, never a silently prose-only family. This is the no-invented-numbers rule one level up: a criterion cannot name its source measurement in Story 9.4 if the vocabulary never said which measurement it is.
- **Every shaping rule is two-sided.** Flat-and-idle and faster-than-provisioning are both degenerate. Each family's declaration states the behaviour it *requires* and the behaviour that would make it degenerate, so Story 9.4 writes a threshold against both ends. The predecessor evidence is on the record: a corpus ranked by coverage × change-density × steadiness — all three rewarding movement — selected a window with 0 of 240 buckets inside a trackable run.
- **The split axis prevents overlap by construction.** Windows from one source are drawn on the declared axis — day, day file, or entity — never on the bucket, so two windows sharing source data cannot be produced. The guard band is at least one diurnal period, expressed in units of the axis itself.
- **A trace with no wall clock expresses its guard band in axis units**, because it has no hours to express it in. For Azure that is whole day files, and one day file is one diurnal period, so the band is at least one file.
- **The per-trace axis table is derived from the committed records, not assigned by hand**, and each row names the record field that chose the axis. A trace whose record does not support any axis is a row saying so.
- **Alibaba's axis is the service entity, and temporal disjointness is explicitly not claimed for it** (Decisions). The declaration says so in those words, so Story 9.8 records a stated limitation rather than enforcing a property that does not hold.
- The declaration is **one artifact, one content hash**, covering both halves: they are fixed together or not at all, and a consumer that reads one has read the version of the other it was fixed against.
- Benchmark-facing: the declaration never names an autoscaler, an autoscaler product or a scaling policy, and is held to the same assertion `test_profiles.py` already applies to the README and `CHARACTERIZATION.md`.
- House pattern: stdlib `unittest` under `check-profiles`, guard joined to its run with `; \`, no third-party runtime dependency on the committed path.

**Never:**
- Do not set, suggest or exemplify a numeric threshold, a band edge, a minimum fraction, a diversity-score weight or a capacity figure. Those are Stories 9.4 and 9.12.
- Do not classify any window or trace into a family. Declaring that `periodic` is scored on autocorrelation at named calendar lags is this story's work; saying WorldCup98 *is* periodic is not.
- Do not assign, confirm or revisit any trace's **role**. Roles were settled in Story 9.2. In particular, `clarknet-http` keeps `context only` and this story does not reopen it: naming a family whose description ClarkNet would plausibly fit is not a role decision, and whether ClarkNet is admitted to any family is Story 9.4's criteria applied by Story 9.6.
- Do not cut a window, emit a scenario file, or define the scenario schema. Stories 9.5 and 9.6.
- Do not touch `cmd/profile-runner`, the Helm chart, any Go package, or `Datasets/`. Do not re-run or modify `characterize.py` or any committed record — this story reads them.
- Do not scrub the companion project's remaining names from the Helm chart or the Go packages. That work is recorded in `deferred-work.md` and bears on nothing here.
- Do not fit, generate or parameterize a shape. Story 9.7 — and its volatility parameter is separately blocked on the relative-change discrepancy recorded in `epic-9-context.md`.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| Declare the vocabulary | The ten CAP-4 family names | One registered artifact carrying all ten, each with its scored behaviour, the record field that behaviour is read from, and its degenerate end | Refuses a family whose name is outside CAP-4's ten, and refuses a declaration missing any of the ten |
| Family names a field that exists | A family's behaviour field against a committed record | The field resolves in at least one committed record and the artifact records which | Refuses a family naming a field no committed record carries — a criterion cannot later name a source that is not there |
| Family whose behaviour has no field yet | `saturation` (needs the capacity ladder) and `mixed-real` (needs a composition rule) | A declared gap row naming the family, the behaviour, and what record or artifact would have to exist | N/A — this is the expected output, not an error |
| Axis for a trace with day structure | `worldcup98`, 92 provider day numbers | Axis `day`, guard band in whole days, naming `day_structure` as the field that chose it | N/A |
| Axis for a trace with wall clock and no day table | `clarknet-http`, `wikipedia-pageviews` | Axis `day`, derived from the series' own epoch and span, naming `first_bucket_epoch_utc` and `span_seconds` | Refuses to claim a day axis for a series whose record carries no epoch |
| Axis for a trace with no wall clock but file structure | `azure-functions-2019`, 14 day files, no epoch | Axis `day_file`, guard band of at least one file, with the absence of a wall clock stated | N/A |
| Axis for a trace too short for a temporal guard band | `alibaba-microservices-v2021`, one 12-hour span, no epoch, 1,303 services | Axis `entity`, and the artifact states in words that temporal disjointness is **not** claimed for this source and why | Refuses to emit a temporal axis for a span shorter than two guard bands — the refusal is the point |
| Axis for an undecoded trace | Bitbrains, Google Borg | A row naming the trace, `none`, and the reason (no decoded series to draw an axis on) | N/A |
| Registration and hashing | The completed declaration | One content hash over the whole artifact, recomputed and compared on every `check-profiles` run | Fails naming the stale hash and the recomputed one, quoting neither as authoritative without the other |
| A threshold leaks into the declaration | A numeric comparison in any family's declaration | `check-profiles` fails, naming the family and the number | Failure quotes the offending line and cites this story's boundary |
| Declaration names an autoscaler | An autoscaler term in the artifact | `check-profiles` fails, citing SPEC.md's Constraint | Failure quotes the line |

## Decisions

Answered by the human, 2026-12-20, when Story 9.2 was accepted.

- **Alibaba's split axis is the service entity, with the limitation stated.** Its trace is one 12-hour span with no wall clock, so it cannot hold two windows separated by a diurnal guard band — the arithmetic is decisive, not a judgement call. Windows are therefore drawn on the entity axis over its 1,303 services, and two such windows are disjoint **on that axis only**: they share the same wall-clock interval, so temporal disjointness is explicitly not claimed for this source, and Story 9.8 records that as a stated limitation rather than enforcing a property that does not hold. This keeps Alibaba available as the second source CAP-6's source disjointness depends on, at the price of a named weaker guarantee — which is the trade `SPEC.md`'s own Open Question on that disjointness anticipated.
- **Story 9.3 declares the axis rule and applies it.** The artifact carries both the selection rule and the per-trace axis table that rule produces from Story 9.2's committed records, so Story 9.6 reads a decided axis instead of re-deriving one and the two cannot drift. The *checker* that refuses a violating window pair is **not** this story's: it belongs with the tool that produces the pairs, in Story 9.6 and Story 9.8. This story makes the overlapping pair unproducible by declaration; those stories enforce it in code.
- **One artifact, one hash.** `stories.yaml` says both "one registered, content-hashed artifact" and "content-hash both"; these are reconciled as one file whose single hash covers both declarations, because a consumer that reads the vocabulary must know which version of the axis it was fixed against. Two independently versioned halves would allow exactly the skew the registration exists to prevent.
- **Each family names a record field, not only prose.** The vocabulary binds to Story 9.2's record schema by field name so Story 9.4 can attach a threshold to something that demonstrably exists and the suite can check the link. The cost is a coupling to those field names, which is accepted: the records are committed and the coupling is checkable, whereas prose is neither.

</frozen-after-approval>

## Code Map

Read as a lookup table, not prose.

| Path | What it is | Why it matters here |
|---|---|---|
| `Benchmark/profiles/README.md` | The component contract; declares the role vocabulary and the measurement conventions | The family vocabulary is a sibling declaration and goes in the same register. Its "A missing observation is never an observed zero" convention **binds the axis**: a window spanning a coverage gap is refused or cut elsewhere, never interpolated across |
| `Benchmark/profiles/CHARACTERIZATION.md` | Generated report, 9.2 | The source of every behaviour figure a family might be scored on. Regenerated, never edited |
| `Benchmark/profiles/characterization/*.json` | Seven committed records, 9.2 | The field names the vocabulary binds to, and the input the axis table is derived from. Read-only here |
| `Benchmark/profiles/characterize.py` | The measurement tool, 9.2 | Not modified. Its `dig()` field-path helper is the pattern for resolving a declared field path against a record |
| `Benchmark/profiles/test_profiles.py` | Dataset-hygiene suite | Its `AUTOSCALER_TERMS` surface list grows to cover the new artifact |
| `Benchmark/profiles/test_characterize.py` | Characterization suite, 84 tests | The house shape for a new suite: synthetic fixtures for arithmetic, committed artifacts for structure |
| `Benchmark/Makefile` | `check-profiles` runs both suites and fails if either did | A third suite joins the same target, keeping the `; \` guard |
| `_bmad-output/specs/spec-load-profiles/SPEC.md` | CAP-4 family clause, CAP-6 axis clause | The authority for the ten names and the four disjointness rules |
| `_bmad-output/implementation-artifacts/epic-9-context.md` | Epic constraints and cross-story dependencies | Carries the two-sided-rule constraint, the missing-observation rule, and 9.7's volatility block |
| `docs/drake/ARCHITECTURE-SPINE.md` | AD-27 (five shapes, candidate list, survey clause) | The five shapes the ten families extend. Cite by decision and clause, never by path — the path names the companion project |

## Tasks & Acceptance

- [x] Declare the ten families in a new registered artifact under `Benchmark/profiles/`, each carrying its scored behaviour, the record field that behaviour is read from, and its degenerate end — the vocabulary is what Stories 9.4, 9.6 and 9.7 are all blocked on.
- [x] Record the declared gaps for `saturation` and `mixed-real`, naming what would have to exist — a family with no field today must say so rather than appear complete.
- [x] Derive the per-trace split-axis table from the committed records, each row naming the field that chose its axis, including `none` rows for the two undecoded traces.
- [x] State Alibaba's entity axis and its non-claim of temporal disjointness in words, per Decisions — a limitation a later story must record cannot be left implicit.
- [x] Content-hash the whole artifact and check the hash on every `check-profiles` run.
- [x] Add the third suite: the ten names against CAP-4, every declared field resolving in a committed record, the axis table against the records, the hash, and teeth cases for a leaked threshold and an autoscaler term.
- [x] Extend `test_profiles.py`'s wording-check surface list to the new artifact.
- [x] Wire the suite into `check-profiles` keeping the `; \` guard and the both-suites-run behaviour.
- [x] Update `AGENTS.md`'s `Benchmark/profiles/` entry and the `check-profiles` description, and `epic-9-context.md` where it describes 9.3 as pending.
- [x] Run `make verify` and confirm it stays well under a minute and depends on no archive, derived series or trace data — `test_profiles.py` does read the two committed `Datasets/` documents, which a clean checkout always carries, so "no dependency on `Datasets/`" would be the same overstatement Story 9.2's review caught in its own AC 1.

**Acceptance criteria:**

- Given the artifact, when a reader looks up any of the ten CAP-4 families, then each is present with a scored behaviour, a named record field or a declared gap, and a stated degenerate end.
- Given the artifact, when every declared field path is resolved against the committed records, then each resolves in at least one record or is listed as a declared gap, and `check-profiles` fails if one does neither.
- Given the per-trace axis table, when a reader looks up any of the seven traces, then each carries an axis or an explicit `none` with a reason, and the field that chose it.
- Given Alibaba's row, when a reader asks whether its windows are temporally disjoint, then the artifact says they are not and why, in words, rather than leaving it to be inferred.
- Given the artifact and its recorded hash, when the artifact is edited without re-registering, then `check-profiles` fails naming both hashes.
- Given the artifact, when it is searched for a numeric threshold or an autoscaler term, then there are none and `check-profiles` fails if one returns.
- Given a checkout with no source archive and no derived series, when `make verify` runs, then it passes: `vocabulary.py`'s only input is the committed records under `characterization/`, which is why this tool — unlike `characterize.py` — runs inside the gate.

## Implementation Notes

Implemented 2026-12-20 on `feature/family-vocabulary-and-split-axis` off
`9b16072`. `make verify` green in 14.2 s, now eight suites (the third profiles
suite adds 47 tests, for 37 + 84 + 47 under `check-profiles`).

**The artifact runs inside the gate, and that is the design difference from
Story 9.2.** `characterize.py` is kept out of `make verify` because its input
is the 31 GB audit path. `vocabulary.py`'s input is the *committed records*, so
the gate can rebuild the whole artifact and compare it byte for byte — which is
why `test_vocabulary.py` can hold `vocabulary.json` to "this is what the tool
builds from the records" rather than to a weaker structural check. The axis
table is derived here for the same reason: a restated table would drift from
the records, and nothing could catch it.

**Three refusals carried the work, and one of them decided Alibaba.**

1. *A family may not name a field that resolves nowhere.* This fired four times
   during implementation on paths I had guessed — `runs_above.p50...` where the
   record carries `runs_above.above_p50...`. Every corrected path was then
   checked against a real record rather than against my memory of the schema.
   The refusal is the reason the vocabulary can promise a later criterion a
   source measurement that exists.
2. *A span shorter than two guard bands cannot carry a temporal axis.* This is
   what selects Alibaba's entity axis — the arithmetic rules the temporal axis
   out and the entity axis is what remains, rather than being preferred. A
   short span with no entities is refused outright rather than given some
   fallback: a source that can supply only one window is a decision for the
   split-assignment story, not something this tool may invent an axis for.
3. *No threshold may appear in the declaration.* This fired three times on
   **derived prose**, not on anything I wrote by hand: the axis rows rendered
   sentences like "the span is 43200000 s, under the 172800 s that two guard
   bands require", and "under the N" matches a numeric bound stated in words.
   Rather than loosen the check, the figures moved into their own row fields
   (`span_seconds`, `two_guard_bands_seconds`) and the prose now refers to them
   without quoting a digit. Same resolution Story 9.2 reached for the report's
   disputed-tail note, and for the same reason: the guard is worth more than
   the convenience.

**What the derivation found.** Five traces are decoded and all five get an
axis; the two undecoded ones are `none` rows carrying their record's own
reason. Three take a `day` axis — `worldcup98` from its own day structure,
`clarknet-http` and `wikipedia-pageviews` from their epoch — one takes
`day_file` (`azure-functions-2019`), and one takes `entity` (Alibaba, the only
trace failing the span test).

**The count that matters is over window candidates, not over decoded traces,
and I first got it wrong.** `clarknet-http` is `context only`, so of the
**four** traces carrying `selected — real-trace window candidate`, **three
claim temporal disjointness and one does not**. An earlier draft of these
notes said "five usable sources, four claim it, a better position than
`SPEC.md`'s Open Question anticipated" — that counted a non-candidate and the
conclusion resting on it does not survive the correction. Three of four is a
materially weaker answer to the Open Question at `SPEC.md:109` and to CAP-6's
held-out source disjointness than the sentence claimed, and it is the honest
figure.

`idle-to-active`'s field resolves in **two** traces, `worldcup98` and
`clarknet-http`, against five for every other non-gap family. The absence
itself is correct — `idle_runs.longest_run_buckets` exists only where a series
reaches zero, and Wikipedia, Azure and Alibaba never do — but the consequence
is sharper than the raw count suggests: ClarkNet is `context only`, so among
actual window candidates **exactly one source** can supply the family the epic
added to close a known coverage gap. That is not this story's to fix (admission
is 9.4's and extraction 9.6's) and it is not hidden: the artifact's axis table
states that it covers every held record whatever its role, and names where role
is read from.

**Two declared gaps, and they are different kinds.** `saturation` needs a
measured capacity ceiling, which is an *external* record this spec consumes and
nobody has built. `mixed-real` needs segment labels, which is a *later story in
this spec* producing its own output. Both are declared rather than dropped —
the spec's family clause says no scenario is required to exercise every
behaviour — and each carries what would have to exist. The suite names both by
name, so a third gap appearing is a prompt rather than a silence.

**A name collision nearly broke four unrelated tests.** `test_profiles.py`
already had `cls.vocabulary`, holding the *role* vocabulary parsed out of
`README.md`. Adding the family vocabulary under the same attribute silently
replaced it and two role tests failed with a confusing message about
`VOCABULARY.md` not containing a role. Renamed to
`cls.family_vocabulary_doc` / `cls.family_vocabulary_artifact`, with a comment
at the assignment saying why. Worth noting because this component now carries
*two* declarations called a vocabulary, and the next one to touch either will
meet the same trap.

**One test of mine was wrong about this story's own boundary.** I first
asserted that no family entry may name a trace key at all, which failed on
`field_resolves_in`. That key is *field provenance* — "this measurement is
carried in these records", which is the point of naming a field — and not a
classification. The test now excludes the two provenance keys and a second
case asserts the provenance is actually populated, so narrowing the check
cannot pass by those keys being empty.

**Scope held.** No threshold, no classification, no role touched, no window
cut, no cluster. `SPEC.md`'s CAP-6 clauses were amended, which is a directing
artifact rather than scope creep: the temporal-disjointness clause stated a
rule this story's own measurement shows one source cannot meet, and the repo's
pitfall list is explicit that the directing artifact gets updated too, not just
the story record. ClarkNet keeps `context only` and this story does not mention
its role; the companion-project naming cleanup was not touched. The axis
*checker* is deliberately not here — `vocabulary.json` says so in its own
`enforcement` field, so Story 9.6 is told where the enforcement belongs rather
than having to infer it.

## Spec Change Log

| What | Why |
|---|---|
| Initial draft, 2026-12-20 | Written after Story 9.2 was accepted, with the two blocking design questions answered by the human and recorded in Decisions. |
| Acceptance criterion on a clean checkout corrected | It read "a clean checkout with no `Datasets/`", repeating the overstatement Story 9.2's review caught in its own AC 1: `test_profiles.py` reads the two committed `Datasets/` documents, which every checkout carries. The criterion is now "no source archive and no derived series", which is the real invariant and the reason this tool can run inside the gate. |
| Every task marked `[x]`; Implementation Notes, Design Notes and Verification filled | All ten landed. |

## Review Triage Log

Blind-hunter pass, 2026-12-20, against the full diff since the baseline.
Fourteen findings, **all fourteen verified real**, all patched. Nothing routed
to intent_gap or bad_spec, so no loopback; `review_loop_iteration` stays 0.

| # | Finding | Verdict | Evidence | Route |
|---|---|---|---|---|
| B1 | The undecoded rows read `undecoded.reason`; the records carry `not_decoded.reason`, so both `none` rows shipped the fallback string instead of the reason | high | Confirmed in both records and in the published `VOCABULARY.md`, which read "the record states the reason" where the record holds a two-sentence reason. Worse than a typo: **the fixture in `test_an_undecoded_trace_is_a_row_saying_none_with_its_reason` invented the same wrong key**, so the suite confirmed the bug it was written to catch. This is exactly the class the field-resolution refusal prevents in the family half, and the axis half resolves no paths through it | patch: key corrected, and the fallback **removed** — a record with no reason is now refused, because a default is how this shipped. The fixture builds from the real key with a comment saying why, and a new case reads the committed artifact against the records so a fixture can never again agree with a bug |
| B2 | The `Traces carrying it` column counted trace-and-width pairs, not traces | medium | `static` reads 7 under a "Traces" header against 5 distinct traces, and the prose directly below names five. My own Design Notes said "seven resolutions across five traces", so I knew the distinction and mislabelled the column anyway | patch: two columns, `Traces` and `Resolutions`, with a sentence defining both, plus a case asserting they differ somewhere — otherwise the check proves nothing |
| B3 | "Five usable sources, four claim temporal disjointness" counts a non-candidate | high | `clarknet-http` is `context only`. Four traces carry `selected — real-trace window candidate`, of which three claim temporal disjointness. The "better position than `SPEC.md`'s Open Question anticipated" conclusion rested entirely on the wrong count | patch: count corrected to three of four in the Implementation Notes, the conclusion withdrawn, and the correction stated rather than quietly rewritten. The sharper consequence is recorded too: among candidates, exactly **one** source can supply `idle-to-active` |
| B4 | The axis table carries no role, so a consumer told to read it may take it for a candidate list | medium | The epic context now tells 9.6 to read `vocabulary.json`, and the table hands it a `clarknet-http` row with axis `day` and disjointness `claimed` with nothing saying the trace is not a candidate | patch: `the_table_is_not_a_candidate_list` states that every held record gets a row whatever its role, that an axis says how a source *would* be split, and that role is read from the records — and why role is deliberately not duplicated here |
| B5 | `SPEC.md`'s CAP-6 temporal-disjointness clause states a rule this story shows one source cannot meet, and was not updated | medium | `SPEC.md:51` says the tool refuses an assignment breaking **any** of four rules; the artifact declares the first unmeetable for Alibaba. `epic-9-context.md` was updated and the spec was not — the repo's own named pitfall. Also unreconciled: the spec says "day or event", the artifact says `day`/`day_file`/`entity` | patch: both clauses amended — the measured exception with its figures, why a stated limitation beats a refusal, and `entity` mapped onto the event-structure axis as the one form carrying no temporal guarantee |
| B6 | The no-threshold check reads only strings, so a threshold stored as a number was invisible | medium | `{"minimum_trackable_buckets": 240}` passed clean while three documents assert any numeric bound fails the gate | patch: `check_no_numeric_leaves` refuses a bare int or float under any non-exempt key. It immediately caught the calendar-period seconds in the new resolution detail, which are measurements and are now exempt **with their reason**, in the same table as the other exemptions |
| B7 | Nothing held the Makefile to actually running the third suite | medium | `check_make_wiring` checked only that `check-profiles` appears in `verify:` and `.PHONY`. Deleting the `test_vocabulary.py` line left the gate green with the suite dead — in a repo whose history includes four recipes that printed a skip notice and then failed with 127 for months | patch: the recipe body is parsed and every suite filename asserted. Verified with teeth: removing the line fails two cases with the message naming the suite |
| B8 | Every check on `VOCABULARY.md` was render-equality, which cannot catch an error inside `render()` | medium | And did not: B2 passed every test. The sibling suite holds `CHARACTERIZATION.md`'s figures to its records, which `AGENTS.md` calls the stronger pattern; the vocabulary document had no equivalent | patch: every backticked integer in the document must be a number the artifact carries, derived counts included |
| B9 | The day/day-file unit and the sentence about it were decided by two different conditions | medium | `unit` from `row_label`, the "whole files" sentence from `epoch is None`. A provider-date record with no clock would claim files; a day-file record that gained a clock would lose the sentence and keep the axis. Latent only because live data couples them, and only the coupled case was tested | patch: one condition drives both, `has_wall_clock` is its own field, and two cases exercise the previously impossible combinations |
| B10 | "One file is one diurnal period" was asserted although the record measures it | medium | `azure-functions-2019.json` carries `minutes_per_day_file: 1440`, which is what makes the guard band valid; the derivation ignored it and hardcoded the claim under a heading promising every row names the field that chose it | patch: the field is read and a file that is not one diurnal period is refused, since a guard band of one such file would be a fraction of the band the rule requires |
| B11 | The short-span guard was skipped when the span field was absent, and `or`-on-falsy hid two more cases | medium | `span_seconds is not None and span < needed` granted a temporal axis without running the arithmetic that qualifies one. `cell(units or entities)` and `len(...) or "—"` both read a legitimate `0` as missing | patch: a decoded record with no span at its finest width is refused; both `or` expressions test for entries explicitly |
| B12 | "Field resolves" meant "key present", which is weaker than the declaration's promise | medium | `periodic` resolved on Alibaba's `periodicity.lags` where only the hourly lag was tested (0.0047) and daily and weekly are recorded `tested: false` with reasons — so what demonstrably exists there is partly a recorded refusal | patch: `usable()` rejects an empty list and a row set where nothing was tested; where some were, the resolution entry now carries which periods were and were not, so a criterion is not written against a refusal. Alibaba keeps `periodic` because its hourly lag *was* measured, which is the honest outcome |
| B13 | `ResourceWarning`s on every gate run, plus a function-local import and an unguarded key index | low | Four warnings observed in `make check-profiles` from check mode's `open(...).read()` | patch: `with` blocks, `import re` at module top, and `verify_registration` refuses a registration block with no `content_sha256` after going to the trouble of refusing a missing block |
| B14 | Three stale counts, a deleted conjunction and a broken rewrap in the docs | low | `AGENTS.md` said "**two** suites" while listing three, had lost the `and` joining the first two clauses, and said "four surfaces" while the change adds a fifth and sixth; `README.md` read "fails if any of them did. It"; the Implementation Notes said "Three carry a day axis" and then named four traces; the front matter said `in-review` while `sprint-status.yaml` said `in-progress` | patch: all six corrected. The axis sentence now names three `day` rows, one `day_file` and one `entity` separately, and `sprint-status.yaml` is at `review` |

**Net effect.** One published artifact was wrong in a way the suite endorsed
(B1), one column was mislabelled in a way render-equality structurally could
not see (B2, B8), one claim in the story's own notes was false and its
conclusion with it (B3), and one directing artifact still stated a rule the
work had disproved (B5). Suite count 47 to 54, `test_profiles.py` unchanged at
37 with a stronger Makefile check, `make verify` green in 14 s across eight
suites. The artifact's content hash moved from `b94c239d…` to the current one
as a result of these fixes, which is the registration working as intended: the
figures changed, so the hash did.


## Design Notes

**One hash over both halves, and the hash excludes its own block.** The
registration block is stripped, what remains is serialized with sorted keys and
no insignificant whitespace, and that is what is hashed. Two properties follow
and both are tested: the hash is a function of content rather than of
serialization (re-ordering keys does not move it), and it is recomputable from
the artifact alone by any reader who strips the block. A change to the axis
half moves the hash the vocabulary half is read under, which is the skew the
registration exists to prevent and is asserted directly.

**The no-threshold check reads the artifact, not the source.** A number can
reach the declaration two ways: written into a family's prose by hand, or
rendered in from a record field. Checking `vocabulary.py` would catch only the
first. The check walks the built artifact's own strings, which is why it caught
the derived axis prose — a case no review of the source would have found.
Exemptions are **by key, never by pattern**: `units_available`, `entities`,
`span_seconds` and the guard-band arithmetic are measured counts rather than
chosen bounds, each listed with why, and a case asserts the same digits in
prose under any other key still fail.

**`{width}` keeps the vocabulary out of the resolution question.** A family
names a statistic, not a resolution; which width a window is cut at is the
extraction story's decision and the observation interval is still unsettled. So
a declared field path carries `{width}` and resolves against every width a
record holds, reporting each. This also makes the resolution count informative
— seven resolutions across five traces means two traces carry two widths — at
no cost to the declaration.

**Every family states its degenerate end, and the suite requires it.** Not as
prose discipline but as a structural check: each family must carry
`degenerate_when` and `two_sided_because`, and the former must be substantial
enough to be a bound a later story can write against. The epic's own evidence
is why — a predecessor corpus ranked by three terms that all reward movement
selected a window with 0 of 240 buckets inside a trackable run. `burst` carries
the sharpest version of this: it is scored on `peak_shape` rather than on
`peak_to_mean` precisely because Story 9.2 measured a peak-to-mean of 14.2 on a
series where one bucket of 721 carried it.

**The axis prevents rather than detects, and the artifact says which tool
enforces.** Two windows sharing source data are different files with honest
content hashes, so no hash reveals the overlap; the axis has to make the pair
unproducible. But declaring an axis is not enforcing one, and conflating the
two would have pulled the checker into this story. The artifact carries an
`enforcement` field naming extraction and split assignment as its owners, so
the separation is in the artifact a later story reads rather than only in this
record.

**The coverage convention is named in the axis half deliberately.** "A missing
observation is never an observed zero" governs where a window may be cut: a
window spanning a coverage gap is refused or cut elsewhere, never interpolated
across. It is restated in `coverage_gaps_bind_the_axis` rather than left in the
README, because the extraction story reads the artifact and may not read the
README, and `idle-to-active` is the family most exposed to a filled gap being
mistaken for its subject.

## Verification

**Commands, as run on 2026-12-20:**
- `cd Benchmark && make verify` -- green in 14.2 s, eight suites OK. Under
  `check-profiles`: `Ran 37` (`test_profiles.py`), `Ran 84`
  (`test_characterize.py`), `Ran 47` (`test_vocabulary.py`).
- `python3 -I profiles/vocabulary.py` -- writes `vocabulary.json` and
  `VOCABULARY.md` and prints the registered hash
  `b94c239df1793076a7a3b6b7b1436247c29048221a59dec8c50d124797f8dca6`.
- `python3 -I profiles/vocabulary.py --check` -- exits 0 against the committed
  pair, and the suite calls it too (`TheToolRunsAsACommand`), so check mode is
  exercised rather than merely available. A missing artifact exits 1.
- `env -i PATH=<no python3> make check-profiles` -- prints the SKIPPED notice,
  now naming all three suites, and exits 0.
- `grep -rniE '<the forbidden terms>' profiles/vocabulary.json
  profiles/VOCABULARY.md profiles/vocabulary.py` -- no hits. The wording check
  in `test_profiles.py` now covers the artifact **and** its document: the
  artifact is what a later tool reads, so a term reaching it reaches every
  consumer of the vocabulary and not only a human.
- `git grep -niE 'story 9\.3|family vocabulary|split axis|whoever implements'`
  -- one live forward-pointing reference found and fixed:
  `characterize.py`'s module docstring said the family vocabulary "belongs to
  another story", which was true when written and is not now. It now names
  `vocabulary.py` and states the direction of the dependency (the vocabulary
  reads the records, never the reverse). `cmd/catalog/main.go:279`'s marker is
  the usual unrelated instance and is left; it belongs to a Go package this
  story's Never-list forbids touching.

**Checks against the matrix, each by a case that ran:**
- Ten names declared, a name outside them refused, one missing refused, a
  duplicate refused -- four cases.
- A family naming a field that resolves nowhere refuses the build, with the
  message naming the path.
- The two declared gaps are asserted by name, so a third is a prompt.
- Each axis branch has its own case over a synthetic record: own day structure,
  file structure without a wall clock, wall clock without a day table, span too
  short, undecoded, decoded-with-no-series, and no-axis-at-all. The last three
  are refusals or `none` rows rather than guesses.
- A long span with entities present still takes the temporal axis -- order
  matters, and the case pins it, because the temporal axis is the one carrying
  the disjointness guarantee.
- The hash: content-not-serialization, any change moves it, the block is
  excluded from its own hash, an edited artifact reports **both** hashes, and a
  change to one half moves the hash the other is read under.
- A leaked threshold is caught in four spellings; a behaviour described without
  a number passes; an exempt key is skipped while the same digits under any
  other key still fail.

**Manual checks:**
- Read `VOCABULARY.md` end to end for sentence capitalisation after replacing
  `str.capitalize()` (which lower-cases the tail of every stored clause) with
  the same `sentence()` helper `characterize.py` uses.
- Confirmed the axis table against the records by hand: five decoded traces,
  four claiming temporal disjointness, one (Alibaba, 43,200 s against 172,800 s)
  not, and two `none` rows.
