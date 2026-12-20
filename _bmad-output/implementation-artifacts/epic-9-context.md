# Epic 9 Context: Load Profiles

<!-- Compiled from planning artifacts. Edit freely. Regenerate with compile-epic-context if planning docs change. -->

## Goal

Turn the 31 GB of held public workload traces into a library of declared load profiles the Reference Benchmark can carry. The benchmark can already *declare* a load profile (`cmd/profile-runner`, Epic 7) but ships no profiles to declare, so every study invents its own rate ladder inline — and a ladder written in a shell script cannot be hashed, split, cited or replayed byte-identically by a second consumer. This epic builds the missing layer: a measured characterization of what each held trace contains, a declared family vocabulary and leakage-split axis, per-family window-admission criteria with a diversity score, a versioned scenario-file schema, real-trace window extraction and a synthetic generator whose parameters are *fitted* to that characterization, a tuning/selection/held-out split with leakage rules enforced as refusals, a compiler down to the profile format the runner already accepts, and a corpus check that the assembled set separates obviously bad behaviour from reasonable behaviour before anything is frozen. It is a follow-up spec continuing the Reference Benchmark's original six epics, tracked as Epic 9; the Standard and Locked Definition v3 are not touched. Source gap: no PRD or UX document covers this epic — the contract is the spec, its stories file, and the architecture spine named under Technical Decisions.

## Stories

Spec story `N` is sprint-status story `9.N`; commit subjects for this spec read `(Story N, spec-load-profiles)`.

- Story 9.1: Dataset hygiene, roles and the component skeleton — **partly landed** (989c567): the `.gitignore` rule and the Datasets audit-path re-includes are in. Remaining: the PROVENANCE.md / raw_data_dictionary.md role reconciliation, `Benchmark/profiles/` with its README contract, and the `check-profiles` make target.
- Story 9.2: Trace characterization report
- Story 9.3: Family vocabulary and the split axis
- Story 9.4: Window admission criteria and the diversity score
- Story 9.5: Scenario file schema and golden vectors
- Story 9.6: Real-trace window extraction into scenario files
- Story 9.7: Synthetic shape generator fitted to the measurements
- Story 9.8: Split assignment with leakage refusals
- Story 9.9: Scenario-to-profile compiler with floor accounting
- Story 9.10: Replay fidelity check on a live cluster
- Story 9.11: Corpus discriminability check
- Story 9.12: Freeze the first three sets — **blocked, not merely last.** It cannot start until the capacity ladder, a G3 percentile and the timebase exist as hashed calibration records; all three are outside this spec and none exists today. Reaching it while they are missing means reporting the gate and stopping, never picking values.

## Requirements & Constraints

- **Benchmark-facing documentation never names an autoscaler.** This is a hard constraint, and it governs every artifact this epic produces: `Benchmark/profiles/README.md`, the schema, the criteria file and the characterization report are autoscaler-agnostic and stand on their own. The architecture decisions behind them are cited in the spec and in story records only. The component never imports, bundles or schema-shares with the autoscaler project.
- **No invented numbers.** Every threshold, parameter range and scaling factor names the measurement or calibration record it came from, and a tool that reads one with no source **refuses** rather than warns. Same rule `calibration/` and `probe/` already hold.
- **Every shaping rule is two-sided.** Flat-and-idle and faster-than-provisioning are both degenerate, and a rule that only names the first drives the corpus into the second. Every threshold, score term and refusal is reviewed against both ends. Prior evidence: a predecessor corpus ranked windows by coverage × change-density × steadiness — all three reward movement — and selected a window with 0 of 240 buckets inside a trackable run.
- **Classification precedes admission, and admission is per family.** A window is classified by its measured behaviour, then tested only against the criteria of the family that classification puts it in. No criterion is corpus-wide; a window refused by one family is re-offered to the others, and one refused by all is counted and reported, never silently dropped. The trackability floor is a **gate applied before ranking**, not a term inside the score.
- **The provisioning delay is the unit of scenario design and it is a distribution, not a constant.** Plateau length, trackability and sub-delay are all measured against it, by a named percentile read from one calibration record — never restated as a literal in a shape, criterion or test, and never "the delay". Demand predictability is recorded as a characteristic but deliberately not folded into trackability.
- **Algorithm-independent corpus.** No scenario is included, excluded, shortened or smoothed because some class of consumer performs badly on it; any avoided regime needs a reason that holds for *any* consumer.
- **Separation of powers, as `conformance/` and `probe/` already hold it.** The tools that read traces and build scenarios touch no cluster and judge nothing; exactly one tool (the replay-fidelity check) contacts a cluster, and it reports fidelity only.
- **Python house pattern:** stdlib `unittest`, no third-party runtime dependency on the committed path, wired into `make verify` as `check-profiles`, skipped with a printed notice when `python3` is absent (true of all five suites since 2026-12-20; keep each guard joined to its run with `; \` or the target prints the notice and then fails with error 127).
- **Nothing raw is committed.** The source archives stay out of version control as an audit path only, and the large derived series are regenerated rather than committed. Scenario files themselves are committed and self-contained.
- **Licence duties bind anything published from this component** — general-traffic-pattern-level analysis only and non-anonymised hosts for one trace, non-commercial tooling for another, research-use-only with notification on publication for two more; the provenance document is authoritative.
- **Out of scope:** ranking, tuning or evaluating any autoscaler; measuring the capacity ladder, delay distribution, SLO threshold or timebase (this epic consumes those records); a seeded arrival process; retrieving further traces; request-mix or payload realism; any change to `cmd/profile-runner`.

## Technical Decisions

- **Read the right spine.** The architecture decisions this epic cites — the scenario-file-schema contract, the scenario-sets decision and the calibration-order decision — are **not** in the planning-artifacts architecture spine, which stops short of them. They live in `docs/drake/ARCHITECTURE-SPINE.md` (AD-23 contract 6, AD-27, AD-29 respectively). Do not look for them in the planning-artifacts spine.
- **Demand is carried in replica-capacity units** — one unit is one pod's measured *sustainable* capacity under the declared SLO, never its maximum achievable throughput. Not absolute req/s, and never min-max normalised to [0, 1], because normalisation makes band structure depend on the window's own extremes. Absolute req/s is derived once, at compile time, from the calibration record.
- **Units to replicas is a lookup into a measured capacity table, not a multiplication.** Co-located replicas do not serve N times one pod's rate, so the band edges are not the integers and nothing may assume they are. The table must be the benchmark's own measurement; only the representation is borrowed from elsewhere.
- **Three replica counts stay distinct by name** throughout: the *observed* count a production system ran (context and a plausibility check only — one trace carries it, and it reflects that platform's own policy, not a correct answer), the *required* count derived from demand against the calibrated table (the only reference), and the *actual* count a consumer commands.
- **The scenario file carries its own discriminability statistics**, computed once by the builder and never re-derived by a consumer: band occupancy including the saturated fraction, the longest static run as a fraction of the scenario, and a per-bucket segment label in the vocabulary `trackable` / `untrackable` / `saturated`, where `saturated` takes precedence.
- **Scenario file and profile file are separate artifacts**, and the profile is generated, never authored. A change to the runner's profile schema must not invalidate a frozen scenario hash. Keep the schema independent of the runner's existing profile struct.
- **Schema is versioned and carries the observation interval as data.** An unknown version is refused, not best-effort parsed. The interval is unsettled (a 1 s series is finer than both the metric window and the scrape interval), so it cannot be assumed.
- **Self-containment is validated, not asserted**: the schema's own validator reconstructs the series from the provenance block plus the named source. Design that check first and let it drive the field list.
- **Determinism is a pinned contract.** The generator uses a small in-tool LCG, never the language's `random`, and emits byte-identical files per seed; compilation is a pure function of the scenario file.
- **Pacing floors are reused, not restated** — the per-request interval, the 100 ms wake period and the two composed, as `trace-replay/gen-trace.py` already pins them. A measurement-carrying stage below a floor is refused; a labelled control stage below one is permitted.
- **Provisional output is a marked state.** Amplitude anchoring and the plateau refusal need the two missing calibration records, so Stories 9.6 and 9.7 emit schema-valid, annotated scenarios marked provisional, and the split tool refuses to freeze anything so marked.
- **The freeze is a reclassification pass, not a re-render.** A corrected capacity table moves band edges → required replica counts → occupancy, run lengths, trackability → family classification → which windows are admitted at all. Parameterizing the tools buys that no tool needs editing, not that no scenario changes.
- **Component home:** `Benchmark/profiles/`, sibling to `calibration/`, `probe/`, `trace-replay/` and `conformance/`, following their README-plus-tools-plus-`test_*.py` shape.

## Cross-Story Dependencies

- **9.2 is the analytics pass the whole epic cites** and blocks 9.3, 9.4 and 9.7. 9.5 (schema) is independent of it and may run in parallel; 9.5 blocks 9.6, 9.7, 9.8 and 9.9.
- **Declare before you cut:** 9.3 (family vocabulary + split axis) must be fixed before any window is extracted or any shape generated — assigning splits after cutting lets two overlapping windows be produced and only then found to overlap, which no content hash catches. 9.3 blocks 9.4, 9.6, 9.7 and 9.8.
- **9.4 → 9.6**; 9.6 and 9.7 both feed 9.8's split assignment. 9.9 depends on 9.5; 9.10 and 9.11 both depend on 9.9. 9.11 gates 9.12.
- **9.1 blocks nothing but should land first** — its remaining half is the component skeleton and `check-profiles`, which everything later lands into.
- **9.12 depends on 9.6, 9.7, 9.8, 9.10 and 9.11 and on three external calibration records** (capacity ladder, a G3 percentile, the timebase) that are another effort's work entirely. Stories 9.1–9.11 need none of them and can run now, in order.
- **Within the wider project:** this epic consumes `cmd/profile-runner` (Epic 7) unchanged and reuses `trace-replay/`'s pinned floor definitions; if the runner cannot carry a compiled scenario, that is a reported finding for another spec, not a change made here.
