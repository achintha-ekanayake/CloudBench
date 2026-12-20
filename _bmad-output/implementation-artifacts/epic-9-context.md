# Epic 9 Context: Load Profiles

<!-- Compiled from planning artifacts. Edit freely. Regenerate with compile-epic-context if planning docs change. -->

## Goal

Turn the 31 GB of held public workload traces into a library of declared load profiles the Reference Benchmark can carry. The benchmark can already *declare* a load profile (`cmd/profile-runner`, Epic 7) but ships no profiles to declare, so every study invents its own rate ladder inline — and a ladder written in a shell script cannot be hashed, split, cited or replayed byte-identically by a second consumer. This epic builds the missing layer: a measured characterization of what each held trace contains, a declared family vocabulary and leakage-split axis, per-family window-admission criteria with a diversity score, a versioned scenario-file schema, real-trace window extraction and a synthetic generator whose parameters are *fitted* to that characterization, a tuning/selection/held-out split with leakage rules enforced as refusals, a compiler down to the profile format the runner already accepts, and a corpus check that the assembled set separates obviously bad behaviour from reasonable behaviour before anything is frozen. It is a follow-up spec continuing the Reference Benchmark's original six epics, tracked as Epic 9; the Standard and Locked Definition v3 are not touched. Source gap: no PRD or UX document covers this epic — the contract is the spec, its stories file, and the architecture spine named under Technical Decisions.

## Stories

Spec story `N` is sprint-status story `9.N`; commit subjects for this spec read `(Story N, spec-load-profiles)`.

- Story 9.1: Dataset hygiene, roles and the component skeleton — **partly landed** (989c567): the `.gitignore` rule and the Datasets audit-path re-includes are in. Remaining: the PROVENANCE.md / raw_data_dictionary.md role reconciliation, `Benchmark/profiles/` with its README contract, and the `check-profiles` make target.
- Story 9.2: Trace characterization report
- Story 9.3: Family vocabulary and the split axis — **landed**: `profiles/vocabulary.py` declares the ten families (each naming the committed record field its behaviour is read from) and derives the per-trace split axis from Story 9.2's records, registered as one content-hashed artifact (`vocabulary.json`) with a generated `VOCABULARY.md`. Two families are **declared gaps**: `saturation` needs a measured capacity ceiling and `mixed-real` needs segment labels Story 9.6 produces. Alibaba's axis is the entity and temporal disjointness is explicitly not claimed for it.
- Story 9.4: Window admission criteria and the diversity score
- Story 9.5: Scenario file schema and golden vectors — **landed**: `profiles/scenario_schema.py` declares the scenario file's shape and validates one, registered as `scenario-schema.json` plus a generated `SCHEMA.md` under one content hash, with hand-written golden vectors under `profiles/golden/`. Read the schema rather than inventing a field. Four consequences bind the stories it blocks — see Cross-Story Dependencies.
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
- **A named source that is itself disputed does not satisfy the no-invented-numbers rule.** Naming a statistic is necessary and not sufficient: if the measurement and the figure the spec's own Assumptions state for it disagree, and the disagreement is unexplained, the parameter has no settled source yet. See the bucket-to-bucket volatility dependency under Cross-Story Dependencies — this is live, not hypothetical.
- **A missing observation is never an observed zero.** Absence of measurement and measured zero demand are different facts, and no tool in this component converts one into the other — not when characterizing, not when cutting a window, not when fitting or generating a shape. Coverage is labelled and carried in the record; a window that would span a coverage gap is refused or cut elsewhere, never interpolated across. `Benchmark/profiles/README.md`'s "A missing observation is never an observed zero" convention is the binding statement and Story 9.2's day tables and readers are the worked example: a partly covered day is measured over the buckets it covers, and a gap in a series documented as dense is refused rather than read as zero.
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

## Verification Requirements (every remaining story in this epic)

Four failure modes have now recurred across Stories 9.2, 9.3 and 9.4 and were
each caught by review rather than by a gate. Every remaining story in this epic
carries these as acceptance criteria, not as advice.

1. **Upstream artifact compatibility, asserted against the real artifact.**
   Any field path, record key or schema assumption a tool declares must be
   resolved against the *committed* upstream artifact in a test, not against
   the author's memory of its shape. Evidence this is needed: 9.3's axis
   derivation read `undecoded.reason` where the records carry
   `not_decoded.reason`, and both published rows shipped a fallback string;
   9.4's `relative_change_spread` read a path that resolved in **zero of
   seven** records and shipped. Both tools had a refusal for an unresolvable
   path; neither had a *test* that the declared paths resolve.
   **The criterion:** for every declared path, a case asserting it resolves in
   at least one committed record, and failing if it resolves in none.

2. **Published-output completeness.** A value a frozen decision requires the
   artifact to report must be *in* the artifact, not merely computable by a
   function the suite calls. Evidence: 9.4 wrote `weight_sensitivity()`, the
   per-term normalisation bounds and the delay record's stated reason, and
   published none of them — the artifact asserted a normalisation rule a
   reader could not apply, and the document dropped five fields including the
   one warning that keeps generator evidence from being read as application
   capacity.
   **The criterion:** for each thing a decision says the artifact reports, a
   case reading it out of the *committed artifact and its rendered document*,
   and a case naming what its absence would hide.

3. **Independent semantic assertions.** A test must assert *what* the result
   is, not that the code is self-consistent or repeatable. Evidence: 9.4's
   tie-break test asserted only that two calls agree, and passed while the
   seed broke ties toward the last key and the loop toward the first; 9.3's
   undecoded-row test built its fixture with a key the records do not use, so
   the suite confirmed the bug it existed to catch; and render-equality
   checks cannot see an error inside the renderer, which is how a column
   headed "Traces" counting trace-and-width pairs survived.
   **The criterion:** where a rule picks among alternatives, assert which one
   wins. Where a document is checked against its generator, add at least one
   assertion tying a figure to its source record. Where a fixture mirrors a
   committed artifact's shape, build it from that artifact or assert the shape
   matches.

4. **Explicit git staging.** Never `git add -A` or `git add .` in this
   repository. Evidence: it committed a live LibreOffice lock file naming the
   user and host, plus two of the user's `.docx` documents, into Story 9.4's
   first commit — and then swept in a third while staging the fix. The branch
   history had to be rewritten.
   **The criterion:** stage by explicit path, and run `git status --short`
   before committing, treating every `??` entry as deliberately excluded until
   shown otherwise.

A fifth, carried from 9.2 and still binding: **a measurement that cannot
explain a disagreement with the figure it was meant to check is not thereby
the answer** — see the volatility dependency below.

## Cross-Story Dependencies

- **9.2 is the analytics pass the whole epic cites** and blocks 9.3, 9.4 and 9.7. 9.5 (schema) is independent of it and may run in parallel; 9.5 blocks 9.6, 9.7, 9.8 and 9.9.
- **Declare before you cut:** 9.3 (family vocabulary + split axis) must be fixed before any window is extracted or any shape generated — assigning splits after cutting lets two overlapping windows be produced and only then found to overlap, which no content hash catches. 9.3 blocks 9.4, 9.6, 9.7 and 9.8. **Landed:** read `profiles/vocabulary.json` rather than re-deriving either half. Three consequences bind the stories it blocks: 9.4 attaches each threshold to the record field the family already names, rather than choosing both; 9.6 reads the per-trace axis table rather than picking an axis, and **owns the checker** that refuses a violating window pair — 9.3 declares the axis, it does not enforce it; and 9.8 must record Alibaba's non-claim of temporal disjointness as a stated limitation rather than enforcing it, since an entity axis cannot provide it.
- **9.7's bucket-to-bucket volatility parameter is blocked on an unexplained discrepancy, and this is a hard dependency rather than a note.** SPEC.md's Assumptions state WorldCup98's `|relative change|` per 60 s bucket as p50 0.050 / p90 0.181 / p99 0.443 / max 12.467. Story 9.2 measured p50 0.050306 (reproduces), p90 0.182073 and p99 0.462217 (both contradicted at the third decimal) and a **maximum of 1713.0** — two orders of magnitude from 12.467 while the body of the distribution matches closely. That pattern says the two used different tail conventions, most likely over transitions out of very small buckets. **Neither figure is authoritative.** Story 9.2's is the only one computed by a tool whose arithmetic is graded, but a measurement that cannot explain a two-order-of-magnitude disagreement with the figure it was meant to check is not thereby the answer. Story 9.7 may not fit a volatility range to this distribution until one of two things is true: the discrepancy is **explained** — the pilot's convention identified and either reproduced or recorded as superseded — or the parameter range is **independently justified** from a source that does not depend on which figure is right, with that independence stated. Quoting Story 9.2's percentiles because they are the measured ones does not clear this; it moves an unexplained disagreement into a generated corpus. The three percentiles carry verdicts in `CHARACTERIZATION.md`; the maximum deliberately carries none.
- **9.4 landed (2026-12-20).** Read `profiles/criteria.json` rather than restating any criterion. Four consequences bind the stories it blocks: **final admission is structurally impossible today** — three of AD-27's four criteria, the capacity-relative traffic floor and the whole trackability gate rest on records that do not exist, so 9.6 can only ever emit `provisional: true` scenarios until the capacity ladder and a delay percentile land, and 9.8's freeze must refuse them; a **definitive refusal outranks an undecidable**, so 9.6 must not reopen a window that failed a resolved criterion; the **two minimum-traffic floors do not substitute** for each other, and the source-relative one resolves at **every width the record holds** and may not be applied across widths (ClarkNet's p05 is 0 at 1 s and 54 at 60 s, so the floor gates at the coarser width and not the finer one); and **diversity is a property of the selected set**, so 9.6 selects by marginal contribution and never by a descending per-window score.
- **9.5 landed (2026-12-20).** Read `profiles/scenario-schema.json` and `SCHEMA.md` rather than restating the file's shape, and import `scenario_schema.py` rather than writing a second validator. Four consequences bind 9.6, 9.7, 9.8 and 9.9: a scenario carries the **raw source counts of its own window** at the source's native bucket width alongside the derived capacity-unit series, because self-containment is checked by *recomputation* inside `make verify` on a checkout with no archive — so an extraction or generation tool must emit both, and `--audit` is the only path that reads the archive — and is a **stub today**: it validates, resolves the record's source paths and refuses when they are absent, then reports the re-cut itself unimplemented and exits 1, so the window arithmetic is 9.6's to write; **units to replicas is a lookup**, the interval convention is `[lower, upper)` so a value exactly on an edge takes the higher count, band edges must be integers at the series' own fixed-point scale and a table whose edges are all whole capacity units is refused — the golden vectors place demand where a lookup and `ceil(units)` disagree, so the set grades the two implementations rather than merely covering a row; **provisionality is derived from the file's own content**, resolving each required record by *kind* against a closed registry, so 9.8's freeze must read the derivation and **never** the carried `awaiting` list — a tool that reads the list to decide whether a scenario is final has reintroduced the hole 9.5 closed, and because the discriminability block is mandatory no non-provisional scenario is writable until the capacity ladder and a delay percentile land; and the **file-naming and directory layout is fixed** at `profiles/scenarios/<set>/<trace-key>--<axis-form>-<axis-unit>--<first-bucket-epoch>.json` for a real-trace window and `synthetic--<family>--<seed>.json` for a generated one, so 9.6, 9.7 and 9.8 land into one layout rather than three. Two further notes: a *fixture* capacity table is admissible only inside `profiles/golden/` and only when flagged and reasoned, checked on the flag AND the path, so neither alone admits one; and the committed `golden/expected.json` is hand-written and no tool in the repository may generate it.
- **9.4 → 9.6**; 9.6 and 9.7 both feed 9.8's split assignment. 9.9 depends on 9.5; 9.10 and 9.11 both depend on 9.9. 9.11 gates 9.12.
- **9.1 blocks nothing but should land first** — its remaining half is the component skeleton and `check-profiles`, which everything later lands into.
- **9.12 depends on 9.6, 9.7, 9.8, 9.10 and 9.11 and on three external calibration records** (capacity ladder, a G3 percentile, the timebase) that are another effort's work entirely. Stories 9.1–9.11 need none of them and can run now, in order.
- **Within the wider project:** this epic consumes `cmd/profile-runner` (Epic 7) unchanged and reuses `trace-replay/`'s pinned floor definitions; if the runner cannot carry a compiled scenario, that is a reported finding for another spec, not a change made here.
