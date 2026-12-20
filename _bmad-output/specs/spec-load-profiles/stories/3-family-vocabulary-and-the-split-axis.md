---
title: 'Family vocabulary and the split axis'
type: 'feature'
created: '2026-12-20'
status: 'draft' # draft | ready-for-dev | in-progress | in-review | done
route: 'dispatch'
review_loop_iteration: 0
baseline_commit: 'TBD'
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

- [ ] Declare the ten families in a new registered artifact under `Benchmark/profiles/`, each carrying its scored behaviour, the record field that behaviour is read from, and its degenerate end — the vocabulary is what Stories 9.4, 9.6 and 9.7 are all blocked on.
- [ ] Record the declared gaps for `saturation` and `mixed-real`, naming what would have to exist — a family with no field today must say so rather than appear complete.
- [ ] Derive the per-trace split-axis table from the committed records, each row naming the field that chose its axis, including `none` rows for the two undecoded traces.
- [ ] State Alibaba's entity axis and its non-claim of temporal disjointness in words, per Decisions — a limitation a later story must record cannot be left implicit.
- [ ] Content-hash the whole artifact and check the hash on every `check-profiles` run.
- [ ] Add the third suite: the ten names against CAP-4, every declared field resolving in a committed record, the axis table against the records, the hash, and teeth cases for a leaked threshold and an autoscaler term.
- [ ] Extend `test_profiles.py`'s wording-check surface list to the new artifact.
- [ ] Wire the suite into `check-profiles` keeping the `; \` guard and the both-suites-run behaviour.
- [ ] Update `AGENTS.md`'s `Benchmark/profiles/` entry and the `check-profiles` description, and `epic-9-context.md` where it describes 9.3 as pending.
- [ ] Run `make verify` and confirm it stays well under a minute with no dependency on `Datasets/`.

**Acceptance criteria:**

- Given the artifact, when a reader looks up any of the ten CAP-4 families, then each is present with a scored behaviour, a named record field or a declared gap, and a stated degenerate end.
- Given the artifact, when every declared field path is resolved against the committed records, then each resolves in at least one record or is listed as a declared gap, and `check-profiles` fails if one does neither.
- Given the per-trace axis table, when a reader looks up any of the seven traces, then each carries an axis or an explicit `none` with a reason, and the field that chose it.
- Given Alibaba's row, when a reader asks whether its windows are temporally disjoint, then the artifact says they are not and why, in words, rather than leaving it to be inferred.
- Given the artifact and its recorded hash, when the artifact is edited without re-registering, then `check-profiles` fails naming both hashes.
- Given the artifact, when it is searched for a numeric threshold or an autoscaler term, then there are none and `check-profiles` fails if one returns.
- Given a clean checkout with no `Datasets/`, when `make verify` runs, then it passes.

## Implementation Notes

_To be filled during implementation._

## Spec Change Log

| What | Why |
|---|---|
| Initial draft, 2026-12-20 | Written after Story 9.2 was accepted, with the two blocking design questions answered by the human and recorded in Decisions. |

## Review Triage Log

_No review pass yet._

## Design Notes

_To be filled during implementation._

## Verification

_To be filled during implementation._
