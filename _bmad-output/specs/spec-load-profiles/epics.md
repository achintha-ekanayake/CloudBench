---
inputDocuments: [_bmad-output/specs/spec-load-profiles/SPEC.md, _bmad-output/specs/spec-load-profiles/stories.yaml]
---

# Load Profiles - Epic Breakdown

Derived view of `stories.yaml`, which stays the source of truth for this spec's
stories. It exists so `bmad-sprint-planning` can fold this spec into
`sprint-status.yaml`: that file's key grammar is epic-numbered
(`epic-N`, `N-M-slug`), so each follow-up spec is tracked as one epic continuing
the Reference Benchmark's 1-6. Spec story `N` is sprint-status story `9.N`;
commit subjects for this spec say `(Story N, spec-load-profiles)`.
Regenerate `sprint-status.yaml` by passing all **five** epic files together --
`_bmad-output/planning-artifacts/epics.md`, which carries Epics 1-6, and each
follow-up spec's own file: `_bmad-output/specs/spec-load-profile-driver/epics.md`
(Epic 7), `_bmad-output/specs/spec-autoscaler-readiness/epics.md` (Epic 8),
`_bmad-output/specs/spec-load-profiles/epics.md` (Epic 9) and
`_bmad-output/specs/spec-calibration-records/epics.md` (Epic 10, added
2026-12-22). Passing fewer drops
the omitted epics' entries as orphans, because the generator rebuilds
`development_status` from only the epic files it is given -- and for the same
reason a comment written inside `development_status` does not survive the next
run, so anything that must persist belongs in `action_items` or outside that
block. Keep this file in step with `stories.yaml` whenever stories are added,
renamed or renumbered.

## Epic 9: Load Profiles

Turn the 31 GB of held public workload traces into a library of declared load
profiles the Reference Benchmark can carry: a measured characterization of what
each trace contains, a declared family vocabulary and split axis, per-family
window-admission criteria, a versioned scenario-file schema, real-trace window
extraction and a synthetic generator whose parameters are fitted to the
characterization, a tuning/selection/held-out split with leakage rules enforced
as refusals, a compiler down to the profile format `cmd/profile-runner` already
accepts, and a check that the assembled corpus separates obviously bad
behaviour from reasonable behaviour before anything is frozen. Tracked as a follow-up spec
(`_bmad-output/specs/spec-load-profiles/SPEC.md`), not part of the Reference
Benchmark's original six epics.

Stories 9.1-9.11 can all be *run* without AD-29's missing calibration records,
in order, and Stories 9.1-9.9 have been. Running is not the same as finishing:
Stories 9.6 and 9.7 write no scenario file at all -- not a provisional one --
because the band table a scenario must carry has no record behind it, and
Story 9.8's freeze therefore ships exercised and refuses every scenario that
exists, so CAP-6 is not complete on it. Story 9.12 is deliberately gated on the
capacity ladder, a G3 percentile and the timebase, and additionally on the
near-duplicate threshold Story 9.8 left provisional. Those records are
**Epic 10** (`_bmad-output/specs/spec-calibration-records/`), created
2026-12-22 because AD-29 steps 2, 3, 4, 6 and 7 were owned by no epic, spec or
story at all. This epic consumes them and must not measure any of them.

### Story 9.1: Dataset hygiene, roles and the component skeleton

Keeps the 31 GB of source archives out of version control, brings PROVENANCE.md and raw_data_dictionary.md into agreement on every trace's role, and creates Benchmark/profiles/ with its README contract and the check-profiles make target (SPEC.md CAP-8, part). Blocks nothing but should land first: Datasets/ is untracked and un-ignored, so one `git add .` commits 31 GB.

### Story 9.2: Trace characterization report

One tool that reads Datasets/ and emits a committed characterization report per trace -- resolution, dynamic range, excursion structure, bucket-to-bucket volatility, burst duration, periodicity, idle duration, per-day tables -- and assigns each trace its role from the measurement (SPEC.md CAP-1, and the role half of CAP-8). Blocks Stories 3, 4 and 7. Story 5 is independent and may run in parallel. This is the analytics pass the whole spec cites.

### Story 9.3: Family vocabulary and the split axis

Declares the workload family vocabulary and the leakage-split axis as one registered, content-hashed artifact, fixed before any window is cut or any shape generated (SPEC.md CAP-4's family clause and CAP-6's axis clause). Depends on Story 2. Blocks Stories 4, 6, 7 and 8.

### Story 9.4: Window admission criteria and the diversity score

The registered, content-hashed artifact carrying AD-27's four window criteria with numeric thresholds, the minimum-traffic floor, the trackability floor, and the diversity score's terms and weights -- each threshold naming its source measurement, and each criterion scoped to the family it governs (SPEC.md CAP-2). Depends on Stories 2 and 3. Blocks Story 6.

### Story 9.5: Scenario file schema and golden vectors

The versioned schema for the committed, self-contained scenario file -- series in replica-capacity units, annotations, band occupancy, longest static run, segment labels, replica bounds, provenance block, content hash -- plus golden vectors and a validator that refuses an unknown schema version (SPEC.md CAP-3, DRAKE AD-23 contract 6). Independent of Story 2; blocks Stories 6, 7, 8 and 9.

### Story 9.6: Real-trace window extraction into scenario files

The tool that classifies candidate windows by measured behaviour, applies each family's own criteria, ranks the survivors by the diversity score and cuts them into annotated scenario files -- resolution alignment, amplitude anchoring, plateau and change-point annotation, band occupancy, segment labels (SPEC.md CAP-4). Depends on Stories 3, 4 and 5. Emits provisional scenarios until the capacity ladder and a G3 percentile exist.

### Story 9.7: Synthetic shape generator fitted to the measurements

The seeded, deterministic generator over the declared family vocabulary, whose every parameter range names the Story 2 statistic it was fitted to, refusing a range with no source (SPEC.md CAP-5). Depends on Stories 2, 3 and 5. **That additional block is DISCHARGED as of 2026-12-22**: the pilot's convention is a floor on each transition's reference bucket, and at 1 req/s all four of the Assumptions' figures reproduce at the precision they are stated to (p50 0.050182, p90 0.180875, p99 0.442643, max 12.467213), with the unfloored maximum still published beside them as a genuine interior transition. Originally: **additionally blocked, for its bucket-to-bucket volatility parameter only, on the unexplained relative-change discrepancy Story 2 recorded** — measured max 1713.0 against the Assumptions' 12.467, with the distribution's body matching closely. Neither figure is authoritative; this story may not fit a volatility range until the discrepancy is explained or the range is independently justified from a source that does not turn on which figure is right. Every other parameter is unaffected.

### Story 9.8: Split assignment with leakage refusals

The tool that assigns scenarios to the tuning, selection and held-out sets, refusing any assignment that breaks temporal, event-structure, statistic or source disjointness or that admits a near-duplicate across sets, and freezing each set by content hash with the held-out set requested explicitly by name (SPEC.md CAP-6). Depends on Stories 3, 6 and 7.

### Story 9.9: Scenario-to-profile compiler with floor accounting

The pure-function compiler from a scenario file to a stages profile cmd/profile-runner accepts unchanged, recording per stage which measured pacing floor it sits below and refusing a scenario whose measurement-carrying stages fall below one (SPEC.md CAP-7). Depends on Story 5.

### Story 9.10: Replay fidelity check on a live cluster

The one tool in this component that contacts a cluster: replays a compiled profile through cmd/profile-runner and reports configured-against-achieved rate per stage, so a scenario is admitted as replayable on evidence rather than assumption (SPEC.md CAP-7, live half). Depends on Story 9.

### Story 9.11: Corpus discriminability check

Replays each scenario's own annotated series against trivial declared policies and reports, per family, whether the corpus separates obviously bad behaviour from reasonable behaviour; a non-discriminating report blocks the freeze (SPEC.md CAP-9). Depends on Story 9, gates Story 12.

### Story 9.12: Freeze the first three sets

Re-derives every scenario against the real calibration records once the capacity ladder, a G3 percentile and the timebase exist, reclassifies and reselects where the corrected band edges change the answer, revalidates, and registers the three set hashes (SPEC.md CAP-4 and CAP-6, gated half). Depends on Stories 6, 7, 8, 10 and 11, and on AD-29 steps 4, 6 and 7, which are outside this spec (Epic 10, `spec-calibration-records`). **Additionally blocked as of 2026-12-22 by the near-duplicate threshold Story 9.8 left provisional** — every merely-similar scenario pair is UNDECIDABLE until it resolves, so the corpus cannot be shown free of near-duplicates and the freeze may not complete on the three calibration records alone. The threshold needs no further measurement here: its relationship to the delay percentile is declared in `split.json`, so it resolves when Epic 10's delay record lands.

### Story 9.13: Family classification rules

Declares the numeric boundary that assigns a window to each of the ten families — the one declaration no story owns today. `vocabulary.py` states the threshold "belongs to the window-admission story"; Story 9.4's frozen Never-list excludes classifying a real window and it declared admission thresholds only, so the boundary exists nowhere in the component. **Its number is not its order:** it runs after Story 9.6 publishes the measured taxonomy of what each boundary awaits, and it is a **prerequisite for the family-dependent half of Story 9.11 and for Story 9.12's freeze**. Depends on Stories 2, 3 and 6, and — for seven of the ten boundaries — on the capacity ladder and the delay distribution, which are outside this spec. Two sub-clauses (`burst`'s peak magnitude, `periodic`'s autocorrelation strength) reduce to neither record and must be fitted to a characterization statistic under Story 9.7's rule.

**Note on Stories 9.8 and 9.9: implementation is complete, corpus execution is not.** Both rows read `done` in `sprint-status.yaml` and both tools ship, are registered under content hashes, are in `make verify` and have green suites. Neither has run over a real corpus, because none exists until Story 9.14 emits one. `split.py`'s freeze refuses every scenario that exists and CAP-6 is held incomplete on three published conditions; `compile.py` has only compiled golden vectors, one of which is uncompilable by design, so CAP-7 is not complete and its labelled-control-stage clause is unexercised. In the execution order these appear as **9.8-exec** and **9.9-exec**, after 9.14, and they are outstanding work despite the `done` rows.

### Story 9.15: The signed change statistic

Measures the **sign** of a per-bucket change, which `characterize.py` discards today, and declares it in the vocabulary, so `step-up`, `step-down` and `ramp` stop declaring behaviour no committed field can express. **Added 2026-12-23 by user decision. Its number is not its order: it runs BEFORE Story 9.14 and before Story 9.11**, both of which it blocks. Story 9.13 declared this gap and left it UNASSIGNED on the ground that it is a two-artifact migration rather than an edit; that reasoning stands, but an unassigned gap in front of two scheduled stories is a dependency hole, so it is scheduled here instead. Depends on Stories 2, 3 and 13.

**Why it blocks two stories rather than merely annoying them.** `characterize.py` measures `|relative change|` — its own statistic docstring says so — so the sign is discarded before any record is written and no downstream reader can recover it. `step-up` and `step-down` consequently declare the *same* clause set, and `classify` returns a multi-match refusal for any window satisfying either. Story 9.14 writes `behaviour_label` into a scenario and Story 9.11's discriminability argument rests on windows being distinguishable by family: neither may treat the two as separable while this is open, and neither can honestly emit or argue a direction family.

**It is a two-artifact migration, in this order.** Measure the statistic in `characterize.py` (which reads the 31 GB audit path and is deliberately outside `make verify`, so the arithmetic is graded against hand-computed synthetic series); re-stamp all five `characterization/*.json` records and regenerate `CHARACTERIZATION.md`; then declare the field in `vocabulary.py`, which moves `vocabulary.json`'s content hash and cascades into all 49 golden vectors plus three hand-transcribed digests in their hand-written manifest. **Pay that cascade once**: the still-open deferred-work entries for `vocabulary.py`'s in-body ownership sentence, `criteria.py`'s "change points" term and `vocabulary.py`'s `mixed-real` sentence all owe the same re-stamp. Decide first between rebuilding the vectors and moving the vocabulary hash out of the hashed body, as Story 9.5 already did for the schema hash — a human decision either way. One measured trap: a re-stamping migration **can silently bless a deliberately falsified vector**, as Story 9.7's first pass did to two vectors that exist to carry a wrong hash, so a green `--validate` over all 49 is not the gate on this work.

**Its completion deletes its own ownership entry.** `classification.py`'s `check_every_gap_has_an_owner` refuses an owner entry for a gap that is no longer unexpressible, deliberately in that direction, so the registry cannot keep describing work nobody owes once the field resolves.

### Story 9.14: Scenario emission from candidate records

The gated step that turns Story 9.6's committed candidate records and Story 9.7's shape declarations into validated, annotated scenario files on disk. Separated from Story 9.6 because emission is a **calibration dependency, not a tooling one**: `replica_bands` is a mandatory schema field whose `derived_from` must name the capacity ladder, a non-fixture table is refused because that record does not exist, and a fixture table is refused outside the golden-vector directory — verified against the shipped validator in Story 9.6, five escape routes and five refusals. No corpus scenario file is writable by anyone until the ladder lands. Depends on Stories 6 and 7 and on AD-29 step 4, which is **Story 10.8** (`spec-calibration-records`, created 2026-12-22) and was unowned before it; **blocks Stories 9.8, 9.9, 9.10, 9.11 and 9.12**, each of which presupposes scenario files on disk. It writes no new arithmetic — Story 9.6 ships the anchoring and annotation as a function of (capacity table, maximum replicas). **This story CITES the measured capacity ladder; it does not produce one.** Corrected 2026-12-22: the earlier wording "this story supplies the real table" read as if 9.14 measures the ladder, which this spec's own scope exclusions forbid — measuring it is AD-29 step 4 and `spec-load-profiles/SPEC.md` states that this spec is step 8 and "consumes their records and does not produce them". What 9.14 does is read the ladder record Story 10.8 writes, run Story 9.6's function over the committed candidate records, hand each document to `scenario_schema.validate`, and file the survivors. Reaching this story before 10.8 lands means reporting the gate and stopping — never flagging a fixture table to get a file written.

**Blocking prerequisite — the WorldCup day boundary and unit numbering.** `scenario_schema.py` derives a `day` axis unit as `epoch // 86400`: a day beginning at UTC midnight, numbered in whole days since the epoch. The registered vocabulary draws `worldcup98`'s axis on the *provider's* day, which begins at 22:00 UTC — Story 9.6's committed record has day 6 starting at epoch 893973600, 79200 s into UTC day 10346. Every provider-day window therefore straddles two UTC days and the validator refuses it with `window_straddles_two_units_of_the_declared_split_axis` before the band table is reached. WorldCup is blocked at the **axis layer, not the capacity ladder**, and Story 9.6's three assembly routes record exactly that. Resolve it before emitting any WorldCup scenario, as a declaration change (the schema reads the source's declared day boundary from the vocabulary, or the vocabulary re-derives the axis onto UTC days and Story 9.6's unit indices for this trace are re-cut) — both touch a content-hashed registered artifact, so both are human decisions. The existing refusal evidence is preserved, not replaced.

**The same mismatch blocks admission as well as emission, and that is the stricter gate.** Story 9.8 measured the second consequence on 2026-12-22: the barred-unit list every fit record carries is in the vocabulary's *provider*-day numbering (units 6..19 of 92) while a scenario's `provenance.split_axis.unit_index` is the schema's UTC `epoch // 86400`. Both call the axis form `day`, so a membership test between them can never fire — CAP-6's statistic-disjointness rule, the one that keeps tuning evidence out of the held-out set, cannot run for this source at all. `split.py` refuses `statistic_disjointness_is_undecidable_the_numberings_differ` rather than reporting the pass. Emitting a WorldCup file and admitting it to a set are two gates: the day boundary fails the first, the numbering fails the second. **No WorldCup window may be admitted to any set, and CAP-6's statistic-disjointness rule may not be reported as enforced for this source, until the numberings agree.** Settling one half does not settle the other, and a Story 9.14 run that fixes the straddle and emits WorldCup files has cleared emission only.
