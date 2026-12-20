---
title: 'Dataset hygiene, roles and the component skeleton'
type: 'feature'
created: '2026-12-20'
status: 'done'
route: 'dispatch'
baseline_commit: 'dd7fff19cd699d856425235f4650c046e600ac2c'
review_loop_iteration: 1
context: ['_bmad-output/implementation-artifacts/epic-9-context.md']
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** `Benchmark/profiles/` does not exist, so Stories 9.2–9.12 have nowhere to land and no `check-profiles` gate to land under. Meanwhile the two documents that make the ignored 31 GB auditable contradict each other: `PROVENANCE.md` assigns Alibaba microservices-v2021 no role at all while `raw_data_dictionary.md` calls it "context only", `PROVENANCE.md` files Google Borg under "Not retrieved" when 876 MB of it is on disk and documented as retrieved by the dictionary, and the retrieval evidence for three traces — the WorldCup URL lists, the integrity manifests, the download logs — is itself ignored, so `PROVENANCE.md` asserts verification whose proof is not in git.

**Approach:** Finish the audit path the `.gitignore` rule already promises, correct what is factually wrong in `PROVENANCE.md`, record the one genuine role disagreement as open rather than resolving it, and stand up `Benchmark/profiles/` as a sibling of `calibration/`, `probe/`, `trace-replay/` and `conformance/` — README contract, `test_profiles.py`, and a `check-profiles` target wired into `make verify`. The new suite's job is to hold these hygiene invariants, so the reconciliation cannot silently rot.

## Boundaries & Constraints

**Always:**
- `Benchmark/profiles/README.md` never names an autoscaler, any autoscaler product, or a specific scaling policy — SPEC.md's hard Constraint. Write it as the contract for a load-profile library. `test_profiles.py` enforces this by assertion, not by review.
- Roles are recorded, never assigned: Story 9.2 assigns them from measurement. A disagreement is written down as an open item naming both documents' claims.
- The role vocabulary is declared in `Benchmark/profiles/README.md` and nowhere else. Both dataset documents cite that declaration; a role outside it fails `check-profiles`.
- Factual corrections about retrieval state are in scope and are made; role changes are not.
- Python is stdlib `unittest` only, no third-party import on the committed path, mirroring `calibration/`, `probe/`, `trace-replay/` and `conformance/`.
- `check-profiles` is skipped with a printed notice when `python3` is absent, in the exact wording the four sibling targets use.
- Nothing raw is committed. Only text provenance and integrity evidence is re-included — **415,275 bytes** in total, no archive, no derived series. (Approved at 180 KB; renegotiated to the measured figure on 2026-12-20 — see the Spec Change Log.)

**Never:**
- Do not re-do what `989c567` landed: the `Datasets/*` ignore rule and its existing re-includes stay as they are and are extended, not rewritten.
- Do not assign, rank or invent a role for any trace, and do not resolve the Alibaba disagreement.
- Do not create analysis tooling, read a trace, or compute a statistic — that is Story 9.2.
- Do not touch `cmd/profile-runner`, the Helm chart, or any Go package.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| Both documents agree on a trace's role | `PROVENANCE.md` and `raw_data_dictionary.md` both state a role for a trace | Test passes for that trace | N/A |
| A trace has no role in one document | Alibaba heading carries a retrieval state, not a role | Test passes **only** because the trace is listed in the README's recorded-disagreements table; an unlisted roleless trace fails | Failure names the trace and both documents' claims |
| A recorded disagreement is silently resolved | Someone edits one document to agree, leaving the README table stale | Test fails: a trace in the disagreements table whose documents now agree must be removed from the table | Failure says the table is stale |
| README names an autoscaler | README body contains an autoscaler term | Test fails, citing SPEC.md's Constraint | Failure quotes the offending line |
| Audit path regresses | A provenance or integrity file becomes ignored again | Test fails, naming the file | Failure prints the `git check-ignore` result |
| A role outside the declared vocabulary | A document states a role the README does not declare | Test fails, naming the role and the document | Failure lists the declared vocabulary |
| `python3` absent | `make check-profiles` on a host with no `python3` | Target prints the SKIPPED notice and exits 0 | Not a gate failure, by convention |

## Decisions

- **Role vocabulary is declared locally.** The `PPRS Section 2.6 / Appendix E` citation is removed from both dataset documents: PPRS is not in this repository and cannot be validated against. `Benchmark/profiles/README.md` becomes the single declaration, carrying exactly the two values already in use — `selected — real-trace window candidate` and `context only` — plus `disputed`, which means the two documents disagree and Story 9.2 decides. No new role is invented, and both documents cite the README so they point at something that exists. Accepted divergence: the dataset documents no longer track that paper's role section.
- **Full spec kept at roughly 2,200–2,800 tokens**, above bmad-build's 1,600 ceiling, on the grounds that the detail is I/O matrix and Code Map rather than prose and that splitting would leave `check-profiles` with nothing real to grade.

</frozen-after-approval>

## Code Map

- `.gitignore:36-58` -- the landed rule. `Datasets/*` plus re-includes for `*.md`, `scripts/` and Alibaba's `scripts/`. Extend with the missing re-includes; do not rewrite the comment block.
- `Datasets/PROVENANCE.md:1-3` -- retrieval date and the PPRS role citation to be removed. `:53` Alibaba heading reads "— retrieved" where every sibling heading carries a role. `:88` "Not retrieved — context only" wrongly contains Google Borg, whose body text only describes access gating.
- `Datasets/PROVENANCE.md:78-84` -- already describes `instance_count` as a per-60 s replica count, which is the evidence that "context only" undersells the trace. Cite this in the disagreement record; change no role.
- `Datasets/raw_data_dictionary.md:8` -- same PPRS citation, same removal. `:28` Alibaba "**Role:** context only". `:197,247` both Borg releases documented as retrieved and SHA-256 verified.
- `Benchmark/Makefile:161` -- `verify` target list; append `check-profiles`. `:187-188` the comment says "The four suites below" and becomes wrong at five. `:197-199` `check-probe` is the closest template (it runs two test files).
- `Benchmark/conformance/test_e1.py:1-30` -- house test header: stdlib-only docstring, `importlib` sibling load, golden fixtures. Mirror the shape; this story has no tool to load, so the fixtures are the repo's own files.
- `Benchmark/probe/README.md:1-30` -- house README shape: what the thing is for, then a prominent "read this before quoting anything" constraint section, then the contract and refusals.

## Tasks & Acceptance

**Execution:**
- [x] `.gitignore` -- re-include `Datasets/WorldCup/*.txt`, `Datasets/Bitbrains/_*.txt`, `Datasets/Bitbrains/_*.log`, `Datasets/GoogleBorg/_download.log` and `Datasets/GoogleBorg/clusterdata-2011-2/_verify.txt`, each re-included by name under its parent as the existing comment explains -- the rule promises the fetch and verification evidence stays in git; for three traces it does not, so `PROVENANCE.md` asserts "All 503 files SHA-256 verified" with the 503-line proof untracked.
- [x] `Datasets/PROVENANCE.md` -- move Google Borg out of the "Not retrieved" section into its own retrieved section carrying the role both documents already agree on; set Alibaba's role to `disputed` and record the disagreement citing Story 9.2; replace the PPRS citation with a pointer to the README's declaration -- the Borg placement is factually wrong against the disk, the Alibaba role is 9.2's to assign, and the PPRS citation points outside the repository.
- [x] `Datasets/raw_data_dictionary.md` -- set Alibaba's role to `disputed` cross-referencing `PROVENANCE.md`'s `instance_count` description and Story 9.2, and replace the PPRS citation with the same pointer -- the two documents must state the same open question in both places or the next reader resolves it from whichever file they opened.
- [x] `Benchmark/profiles/README.md` -- the component contract: what a scenario file is, what may and may not be quoted from one, every refusal the tools will impose, the recorded-disagreements table, and the declared role vocabulary (`selected — real-trace window candidate`, `context only`, `disputed`) -- benchmark-facing, autoscaler-free.
- [x] `Benchmark/profiles/test_profiles.py` -- stdlib `unittest` covering every row of the I/O matrix -- the suite is the only thing that keeps this reconciliation from rotting; a grader that passes everything is indistinguishable from no grader.
- [x] `Benchmark/Makefile` -- add `check-profiles`, append it to `verify` and to the two `.PHONY` lines, and correct "The four suites below" to five -- AGENTS.md's own pitfall list warns about directing comments left asserting something false.

**Acceptance Criteria:**
- Given a clean checkout, when `make verify` runs from `Benchmark/`, then it passes with `check-profiles` among the suites it reports.
- Given a host with no `python3`, when `make check-profiles` runs, then it prints the SKIPPED notice and exits 0.
- Given the repository as committed, when `git check-ignore` is run over every `.txt`, `.log`, `.sh`, `.py` and `.md` file under `Datasets/`, then no provenance, URL-list or integrity file is ignored and every archive and derived series still is.
- Given `PROVENANCE.md` as committed, when a reader looks up any of the seven traces, then each carries an explicit role or an explicit recorded disagreement, and none is filed under a retrieval state contradicted by the disk.
- Given either dataset document as committed, when a reader follows its role citation, then it resolves to the declared vocabulary in `Benchmark/profiles/README.md`, and no reference to PPRS Section 2.6 or Appendix E remains in either file.

## Implementation Notes

**Trace keys.** The two dataset documents could not be compared entry by entry:
`PROVENANCE.md` heads the Alibaba trace "Alibaba cluster trace,
microservices-v2021" and holds Google Borg as one trace, while
`raw_data_dictionary.md` heads them "Alibaba microservices v2021" and splits
Borg into two release entries. Heading text is therefore not a join key, and a
hardcoded alias map in `test_profiles.py` would have been a fixture standing in
for the files under test. Both documents now carry an explicit
`**Trace key:** \`<key>\`` field beside `**Role:**`, and several dictionary
entries may share one key. This is an addition beyond the per-file task list; it
is what makes the agreement invariant checkable at all.

**Role fields, not role headings.** `PROVENANCE.md` carried each role in its
`## ` heading, in a spelling (`— selected, real-trace window candidate`) that
differs from the dictionary's (`**Role:** **selected** — real-trace window
candidate`). Both now carry one `**Role:** <value>.` field in the declared
spelling, and the headings are plain trace names. No role changed except
Alibaba's, which became `disputed`.

**Google Borg.** Moved out of "Not retrieved" into its own retrieved section
with role `context only`, the role both documents already agreed on. The old
entry's claim that "ClusterData2019 is BigQuery-only" was also wrong against
the disk -- 792 MB of Parquet objects are held -- and is corrected. 85 MB +
792 MB = the 876 MB the Intent cites.

**The `python3`-absent skip needed a real fix, not a copy.** The four sibling
targets guard with `command -v python3 || { echo ...; exit 0; }` on its own
recipe line. `exit 0` ends only that line's shell, so all four print the
SKIPPED notice and then run the suite anyway, failing with exit 127 -- verified
against `check-probe`, `check-conformance`, `check-calibration` and
`check-trace-replay` on a PATH with no `python3`. `check-profiles` keeps the
siblings' exact notice wording, as the Constraint requires, but joins guard and
run into one shell with `; \` so the skip is a real skip and the target exits
0, as the Acceptance Criterion requires. The four siblings are left as they are
-- they are outside this story's file list -- and the defect is reported.

**`Datasets/WorldCup/_download.log` stays ignored, deliberately.** It is the
one piece of retrieval evidence the task list does not name, and it is also the
only one of the ten that contains the author's absolute home path (198 of its
273 lines), which would de-anonymise the artifact mirror. Its last line,
`249/249 present, 0 failing integrity`, is nevertheless WorldCup98's integrity
proof, so that one claim in `PROVENANCE.md` still has no in-git evidence.
Recorded as a finding rather than widened here.

## Spec Change Log

**2026-12-20 — re-included evidence: 180 KB → 415,275 bytes (human-directed).** The frozen
Constraint's figure was written before review round 1 added
`clusterdata-2011-2/_expected.sha256` and `SHA256SUM` (264 KB) — the 503 digests the
`_verify.txt` results were checked against, without which "503 verified" cannot be re-checked
from git. Round 1 filed the 180 KB figure as finding 20 and rejected it by the rule that a
finding whose fix edits this build's frozen spec is not a patch; the figure then drifted
further, to 2.3x the stated bound. Corrected on the human's explicit instruction, which is the
renegotiation the `<frozen-after-approval>` marker requires. The Constraint's substance is
unchanged and still holds: nothing raw, no archive, no derived series, text evidence only.
Measured over the 11 files this story adds (`git diff --name-only --diff-filter=A`), and
`.gitignore`'s own "About 410 KB" was already correct.

## Review Triage Log

Review round 2, 2026-12-20 -- independent review of the pushed branch
(`2ef4671` against baseline `dd7fff1`), 8 findings, all accepted and fixed,
plus one introduced by those fixes and caught in the same pass (R9).
Every guard named in round 1 was re-proved by mutation first; round 2's own
fixes were then re-proved the same way. The round-1 triage below was not
re-litigated.

| # | Finding | Severity | Fix | Proof |
|---|---|---|---|---|
| R1 | `MUST_STAY_IGNORED` checked the ignore rules but never the index, so `git add -f Datasets/WorldCup/_download.log` staged all 198 absolute home paths with the suite reporting every test OK. Round 1's finding 5 added the index half to `check_audit_path` only; `git_check_ignore` passes `--no-index` by design, so the rule half is blind to the index by construction. | high | `check_must_stay_ignored` takes `tracked` and fails on any deliberate exclusion present in the index, in the opposite direction to `check_audit_path`. New regression case `test_a_force_added_deliberate_exclusion_fails` uses the real path. | Force-add reproduced: OK before the fix, 1 failure after. |
| R2 | The teeth cases mutated the *real* parsed state, so they required a live open disagreement. Simulating Story 9.2's correct closing move -- role assigned in both documents, row removed as README.md instructs -- failed `test_a_silently_resolved_disagreement_fails_as_stale` on its `assertTrue(self.disagreements)` guard. The design note calls the deferral "self-closing"; closing it broke the gate, reported against the checker rather than any defect. | high | `CheckersHaveTeeth` builds its own two-trace world (`synthetic-agreed-trace`, `synthetic-open-trace`); role *values* are still read from README.md's declared vocabulary, only the keys are synthetic. `test_the_fixture_world_is_itself_valid` pins that the fixture starts valid, and `test_a_legitimate_resolution_leaves_the_gate_green` pins the resolution outcome for both plausible roles, table emptied. `RepositoryState` remains the only class that may depend on what the documents currently say. | Resolution simulated in the real files (both documents set to `selected -- real-trace window candidate`, row deleted): failed before, 28 tests OK after. |
| R3 | WorldCup's integrity argument called the record count "the stronger evidence ... the count the provider and Arlitt and Jin (2000) report". No committed file carries a provider record count -- `worldcup-readme.txt`, committed partly as provider evidence, has none -- and the decoded output is not committed either. Round 1 downgraded this trace's claims; this clause upgraded them again. | medium | `PROVENANCE.md`'s WorldCup entry now separates what the committed evidence supports from what it does not: the **file count** is corroborated by a verbatim quote from the held `worldcup-readme.txt` plus the two 249-entry URL lists; the **integrity result** is a quotation from an uncommitted log, with the empty `_integrity_failures.txt` named as a restatement rather than confirmation; the **record count** is this project's own dated measurement, explicitly not independently checkable here. `raw_data_dictionary.md` matched in both places. | Quote verified verbatim in the committed readme; "the count the provider ... report" removed from both files. |
| R4 | Acceptance criterion 5 names "PPRS Section 2.6 **or Appendix E**"; the test graded `"PPRS" not in text` only. Both documents were clean of "Appendix E", and nothing stopped it returning. | nit | `UNHELD_CITATIONS` grades four patterns -- `PPRS`, `Appendix <letter>`, `Section 2.6`, `sec:dataset-review` -- and the failure quotes the match and the criterion. | Re-adding "Appendix E" to `PROVENANCE.md` and "Section 2.6" to the dictionary each fail. |
| R5 | The Verification section recorded 17 tests, 13 files and 162,807 bytes -- a pre-round-1 run, never the committed state (11 files, 415,275 bytes, and the suite had grown). | nit | Section re-run and replaced, with the superseded figures and why they were wrong kept above the new list rather than quietly overwritten. | Re-measured: 18 tracked files, 18 table rows, 11 added, 415,275 bytes. |
| R6 | The frozen Constraint said "180 KB in total" against 415,275 bytes actual -- 2.3x. Round 1 filed this as finding 20 against the then-current 162,807 and rejected it by the frozen-spec rule; `SHA256SUM` + `_expected.sha256` (264 KB) then widened it. | nit | Corrected inside `<frozen-after-approval>` on the human's explicit instruction, which is the renegotiation that marker requires, and recorded in the Spec Change Log. The Constraint's substance is unchanged. | `.gitignore`'s own "About 410 KB" was already right. |
| R7 | `sprint-status.yaml`'s `last_updated` moved backwards, `12-20-2026 10:00` -> `04:30`. | nit | Set to `12-20-2026 12:30`, after the prior value and not in the future. | -- |
| R9 | *(self-inflicted, caught in the same pass.)* R5's rewrite put "415,275 bytes in total" directly under README.md's 18-row audit-path table, but that is the total of the 11 files **this story** adds; the 18 declared files total 461,770. A number in a graded document that nothing grades is the failure mode this suite exists to prevent. | nit | Figure corrected and both totals stated, and `test_the_readmes_stated_audit_path_total_is_correct` now recomputes it from the declared files. | Mutating the figure to 999,999 fails with both numbers in the message. |
| R8 | The deferred DRAKE entry enumerated three locations and missed a fourth, `.gitignore:39` ("DRAKE AD-27 is explicit that ..."), landed by `989c567`. Whoever acts on that entry would have left it. | nit | Entry corrected to four sites, with a note that the line numbers shift and should be re-grepped. | Grep over `Datasets/`, `.gitignore` and `Benchmark/profiles/`. |

**Timezone metadata -- documented, normalisation deferred by decision.** Every
timestamp in the two committed retrieval logs carries the `+05:30` UTC offset,
which narrows the retrieval machine's locality in an artifact mirror meant to be
anonymous. It is the same class of signal as the 198 absolute home paths that
keep `WorldCup/_download.log` out of git, but far weaker -- a region, not a
person or a directory layout. Deliberately **not** normalised: these files are
retrieval evidence, and rewriting their timestamps would commit a document no run
produced, which is the provenance failure the audit path exists to prevent. If
an anonymisation policy requires it, the honest form is a scrubbed copy beside a
stated transform, not an edit in place. Recorded in `deferred-work.md` and beside
the audit-path table in `Benchmark/profiles/README.md`.

**Round-1 deferrals, closed in the follow-up commit (2026-12-20).** Four of the
six were cheap and were fixed once Story 9.1 was verified: the four sibling
`check-*` targets now genuinely skip without `python3` (guard joined to its run
with `; \`; all five verified to exit 0 on a stripped PATH), `AGENTS.md` now
says five suites, names them all, carries a `Benchmark/profiles/` entry, and its
skip claim is true because the targets were fixed rather than the claim
softened, `epic-9-context.md` likewise, and the four trace directories now carry
the `.gitignore` scaffold. That last entry's premise turned out to be **wrong**
and is corrected in the ledger: the trap was never silent -- `check-profiles`'
sweep catches a text file under an un-scaffolded directory the moment it is on
disk, verified by dropping one in, and declaring it without a scaffold fails
loudly too. What was missing was a confusing two-step, not a hole.

**Still open, and correctly so:** the DRAKE mentions in the dataset documents and
`.gitignore` (an intent question -- does the no-autoscaler Constraint reach
`Datasets/*.md` at all), the quantitative claims the suite curates but does not
grade (an enhancement, natural at Story 9.2), and the `+05:30` timezone metadata
(a policy decision, deliberately not normalised).

Review round 1, 2026-12-20 -- 18 findings, all accepted and fixed.

- **Audit path was declared but not enforced.** `check_audit_path` only proved no
  rule excluded a file; a declared file could be absent from the index with the
  gate green, while `PROVENANCE.md` says "in git". Added a `git ls-files` index
  check per row; the 11 evidence files are staged so the claim and the tracking
  land together.
- **Deliberate exclusions were comment-only.** Appending `!Datasets/WorldCup/*.log`
  un-ignored the 198-home-path log and the suite still passed. Added
  `MUST_STAY_IGNORED` (the log plus the four WorldCup scratch files) with a test
  that prints the offending `check-ignore -v` rule; verified by mutation.
- **Acceptance criterion 3's sweep was not implemented.** The walk filtered on
  `DATA_SUFFIXES`, none of which is `.txt`/`.log`/`.sh`/`.py`/`.md`, so no file of
  those kinds was examined. Added the sweep; every text file under `Datasets/` is
  now declared audit path or explicitly excluded. Verified by mutation.
- **`.gitignore` wildcard replaced by five by-name re-includes**, matching
  GoogleBorg's precision, so the four scratch files and any future `.txt` are not
  auto-committed.
- **`SHA256SUM` and `_expected.sha256` re-included.** The 503 `OK` lines were in
  git while the digests they were checked against were not. `_expected.sha256` is
  the 503-line list actually passed to `sha256sum -c`; `SHA256SUM` (2004 entries)
  is the provider manifest it was cut from. The teeth test's "ignored data" probe
  moved to `WorldCup.html`.
- **Nothing asserted the gate was still wired.** Added a test parsing `../Makefile`
  for `check-profiles` in `verify:` and in a `.PHONY:` line.
- **Claims downgraded to what the evidence supports:** "byte-exact against the
  provider" for WorldCup98 in both documents (the ITA publishes no digests; what
  is established is arrival at the declared byte count plus `gzip -t`, with the
  record count as the stronger check); "all 503 files verified" to "503 of the 506
  retrieved; the three manifests are the reference and are not themselves
  verified"; ClusterData2019 given the integrity statement it lacked (no manifest
  ships, so unverified; byte counts matched content-length per `_download.log`).
- **Other corrections:** `collection_events` is 784 MiB, not the directory's 792
  MiB, and the objects are `.parquet.gz`; the one remaining "production
  autoscaler" sentence made consistent with the two that paraphrase it; the
  preamble scoped to the held traces; the disagreement table's claim columns
  retitled as pre-reconciliation history; `_still_missing.txt` given a dated
  SUPERSEDED header (all 101 names arrived in the same run); the README's false
  "as the four sibling targets are" inverted; the `make help` string reworded so
  benchmark-facing output does not name an autoscaler.


Pass 1 — three layers (blind-hunter, edge-case-hunter, verification-gap). Each
claim was checked at its cited location before a verdict was rendered; several
were re-checked by mutating the working tree and reverting.

| # | Finding | Verdict | Evidence | Route |
|---|---|---|---|---|
| 1 | README says `check-profiles` skips "as the four sibling targets are" | high | False, and disproved by the Makefile comment in the same diff. Re-verified on a PATH with no python3: four siblings print the notice then fail 127. | patch |
| 2 | `_still_missing.txt` contradicts the new "249/249 present" line | high | All 101 names in it are present on disk; it is a stale inter-pass artifact with no date or superseded marker, committed beside the claim it appears to refute. | patch |
| 3 | `!WorldCup/*.txt` commits 4 files the audit-path table does not declare | high | 13 files enter git, 9 declared. Undeclared: `robots.txt`, `_work.txt`, `_todo_urls.txt`, `_work_urls.txt`. GoogleBorg re-includes by exact name; WorldCup should match. | patch |
| 4 | The privacy invariant on `WorldCup/_download.log` is enforced by a comment only | high | Demonstrated: appending `!Datasets/WorldCup/*.log` un-ignores it and the suite still reports 17 tests OK. No probe, suffix or basename covers `.log` under WorldCup. | patch |
| 5 | Audit path is checked as "not excluded by a rule", never as "in git" | high | `PROVENANCE.md` asserts six files are "in git" while they are untracked in this very tree and `make verify` exits 0. Deleting a table row plus re-ignoring the file also passes. | patch |
| 6 | AC3's sweep over `.txt/.log/.sh/.py/.md` is not implemented | high | The walk filters on `DATA_SUFFIXES`/`DATA_BASENAMES`; none of those five extensions appears in either, so the sweep examines no file of the kinds the criterion names. | patch |
| 7 | Nothing asserts `check-profiles` stays wired into `verify`/`.PHONY` | medium | `grep -c Makefile test_profiles.py` = 0. Dropping it from `verify` leaves the suite green and unrun. | patch |
| 8 | Makefile help string prints "autoscaler-free README" | medium | Confirmed at `Makefile:216`; `make help` prints it. New in this diff, and the suite cannot see it. | patch |
| 9 | `PROVENANCE.md:118` keeps "the production autoscaler" where the change paraphrased it everywhere else | medium | README and dictionary both render the sentence as "the production platform"; the source bullet the new disagreement paragraph points at was not updated. Half-applied rewrite, caused here. | patch |
| 10 | "All 503 files SHA-256 verified" is attached to a 506-file enumeration | medium | `_verify.txt` holds exactly 503 `: OK` lines, none a manifest; both documents enumerate 506 items including the three manifests. | patch |
| 11 | ClusterData2019 carries no integrity statement and nothing says so | medium | 792 MB on disk in the same section as the "all 503 verified" claim; no `_verify.txt` under `clusterdata_2019_a/`, no table row, no stated asymmetry. | patch |
| 12 | `SHA256SUM` stays ignored, so the reference behind the 503 `OK` lines is not in git | medium | Confirmed ignored; 211,870 bytes. `_verify.txt` records results with no digests, so the result is committed and the reference it was checked against is not. | patch |
| 13 | "Byte-exact against the provider" is not supported by retained evidence | medium | The ITA publishes no digests for these logs; `gzip -t` detects corruption, not identity, and an empty failures file cannot distinguish "none failed" from "never ran". | patch |
| 14 | Dictionary attributes 792 MB to `collection_events` | low | Directory is 792 MB; `collection_events` alone is 784 MB. The two documents state one number about different things. | patch |
| 15 | Role regex `[^.\n]+` omission lets a role span newlines | low | `[^.]+` crosses line breaks, so a role written without a trailing period reports a multi-line value instead of the real defect. | patch |
| 16 | `==7` trace count will blame Story 9.2 for adding an eighth trace | low | Hardcoded `assertEqual(len(...), 7)` with a message reading as though the addition is the bug; no matching count for the dictionary. | patch |
| 17 | PROVENANCE preamble claims every trace carries Role and Trace key | low | The "Not retrieved" section's entries carry neither, by design, and the parser skips them; the preamble describes entries it does not cover. | patch |
| 18 | README's recorded-disagreements table states pre-reconciliation claims as current | low | Its two `said` columns read "a retrieval state and no role at all" / "`context only`" while both documents now read `disputed`; no test covers those cells. | patch |
| 19 | An undeclared role passes every check silently | false | Refuted by mutation: a bogus role with no trace key fails three tests. The vocabulary check indeed does not fire — the count and agreement checks catch it — but the filed bad outcome does not occur. | rejected |
| 20 | Spec states "180 KB" where the measured figure is 162,807 bytes | low | Correct as filed; `.gitignore`'s "about 160 KB" is right. The figure sits inside `<frozen-after-approval>`, and a finding whose fix edits this build's spec is rejected by rule. | rejected |
| 21 | Four sibling `check-*` targets print SKIPPED then fail 127 | high | Verified on all four. Pre-existing, outside this story's file list; `make verify` fails rather than degrading on a host without python3. | defer |
| 22 | `AGENTS.md` says "three stdlib-unittest suites" and repeats the false skip claim | medium | There are five after this change, and the skip claim is false for four. Fix edits an agent-context file. | defer |
| 23 | Three remaining DRAKE mentions in the dataset documents | medium | `PROVENANCE.md:98`, `raw_data_dictionary.md:161,326`. Pre-existing; the frozen intent scopes the no-autoscaler rule to `Benchmark/profiles/README.md`, so widening it is an intent question, not a patch. | defer |
| 24 | Four trace directories have no re-include, so future evidence lands silently ignored | medium | `Wikipedia/`, `ClarkNet/`, `AzureFunctions2019/` paths confirmed IGNORED. A standing trap for the next story that fetches anything. | defer |
| 25 | `epic-9-context.md` repeats the false python3-skip claim | low | Generated agent-context file; same false clause as finding 1. | defer |
| 26 | Suite grades none of the quantitative claims it curates | low | Empty failures files, 503 `OK` lines, 249-entry URL lists are all checkable from committed files. Enhancement beyond the intent, not a defect in it. | defer |

## Design Notes

`check-profiles` has no analysis tool to grade at skeleton stage, which invites a placeholder that asserts the README exists. That would be the grader-that-passes-everything this project has already named as a failure mode. Instead the suite grades the invariants this story establishes, so it has teeth from the first commit and keeps them: role agreement between the two documents, the disagreements table being neither stale nor a dumping ground, the audit path staying unignored, and the README staying autoscaler-free.

The disagreements table is the load-bearing idea. A roleless trace is not simply tolerated — it passes only while it is listed as a known open item, and it stops passing once the documents agree and the entry is not removed. That makes the Alibaba deferral to Story 9.2 visible and self-closing rather than a silence someone later reads as agreement.

## Verification

**Superseded figures.** The list below previously recorded 17 tests, 13 untracked
files and 162,807 bytes. Those were the numbers of a run taken *before* review
round 1 finished: the by-name `.gitignore` re-includes cut 13 files to 11, the
`SHA256SUM` / `_expected.sha256` pair added 264 KB, and the suite grew. The
section was not re-run after round 1, so the record described a state that was
never committed. Re-measured and replaced below (round 2, finding R5).

Re-run 2026-12-20 on this branch, after review round 2.

- `cd Benchmark && make check-profiles` -- **28 tests, OK**.
- `cd Benchmark && make verify` -- green end to end, exit 0, with
  `check-profiles` running last among the five Python suites.
- `cd Benchmark && python3 profiles/test_profiles.py` -- 28 tests, OK;
  the target adds no setup the suite depends on.
- `PATH=<no python3> make check-profiles` -- prints
  `check-profiles: python3 not found, SKIPPED (the profiles invariants are
  unverified in this run)` and exits 0. Re-confirmed against `check-probe` on the
  same PATH, which prints its notice and then fails with `Error 127` (the
  deferred sibling defect).
- `git check-ignore -q Datasets/WorldCup/urls.txt` -- exit 1, not ignored.
  (`-v` exits 0 on this path and prints `!Datasets/WorldCup/*.txt`: with `-v`
  the exit status answers "did any pattern match", which a re-include also
  satisfies. `test_profiles.py` calls it both ways for this reason.)
- `git ls-files Datasets` -- **18 tracked files**, matching README.md's
  audit-path table one for one (18 rows, zero on either side only). The 11 this
  story adds total **415,275 bytes**. No archive, no derived series, nothing
  under `derived/`, `raw/`, `aggregated/`, `job_events/` or
  `clusterdata_2019_a/`.
- Digest chain re-checked independently: `_verify.txt` is 503 lines, all
  `: OK`; `_expected.sha256` is 503 lines; all 503 digest+name pairs appear in
  `SHA256SUM` (2004 entries) once its `*` binary-mode prefix is normalised;
  the subset is exactly 500 `job_events` + `machine_events` + `README` +
  `schema.csv`. Three digests re-computed against the files on disk: all match.
- Privacy scan over the 11 added files: zero hits for `/home/`, `/Users/`,
  `$HOME`, `~/`, the author's name, or any email address.
  `Datasets/WorldCup/_download.log` confirmed still ignored *and* untracked
  (198 of its 273 lines carry absolute paths).

**Commands:**
- `cd Benchmark && make check-profiles` -- expected: the new suite passes; every assertion runs against real repository files, not fixtures copied into the test.
- `cd Benchmark && make verify` -- expected: full gate green, `check-profiles` listed among the suites.
- `cd Benchmark && python3 profiles/test_profiles.py` -- expected: same result when invoked directly, confirming the target adds no setup the test depends on.
- `git check-ignore -v Datasets/WorldCup/urls.txt` -- expected: no match, i.e. the file is no longer ignored.
- `git status --short Datasets/` -- expected: the newly re-included text files appear as untracked additions and no archive or derived series does.

**Verification pass (orchestrator, against the diff rather than the report).**
Four mutations were applied to the working tree and reverted, to prove the new
suite can fail: an autoscaler term appended to the README (2 failures), an
undeclared role value in `PROVENANCE.md` (4), the Alibaba dispute silently
resolved in `raw_data_dictionary.md` so the README table went stale (2), and a
re-ignored `WorldCup/urls.txt` (1). The `python3`-absent skip was exercised
against a PATH containing no `python3`: `check-profiles` prints the notice and
exits 0, while all four sibling targets print it and then fail with error 127.

**`git check-ignore` needed `--no-index` (orchestrator fix).** The audit-path
mutation first reported a false pass. The cause was not the mutation: git
short-circuits `check-ignore` on any path already in the index and reports it
as not ignored whatever the rules say. Every audit-path file this story adds is
committed, so the plain form would have answered "not ignored" unconditionally
from the moment this branch merged, making
`test_declared_audit_path_is_not_ignored` permanently vacuous -- the exact
grader-that-passes-everything failure the suite exists to prevent. Fixed by
passing `--no-index` on both calls in `git_check_ignore`, and re-proved by
staging the files and re-running the mutation: baseline green, mutation caught.

**WorldCup integrity proof relocated, not dropped (orchestrator fix).**
`WorldCup/_download.log` stays ignored because 198 of its lines carry absolute
paths from the retrieval machine. Its one load-bearing line -- `249/249
present, 0 failing integrity` -- is now quoted in `PROVENANCE.md`'s WorldCup
section, so that trace's integrity claim has in-git backing like Bitbrains' and
Borg's. `.gitignore` carries a comment saying why the `.log` is excluded while
the `.txt` files are not, so the pattern is not "completed" later and the paths
published.

**Two stale claims corrected.** `Benchmark/Makefile`'s comment asserted that
each Python suite "is skipped, loudly, without python3", which is false for four
of the five; it now states the defect, that it was verified on all four, and
that the fix is deferred as out of this story's scope. `PROVENANCE.md`'s last
reference to an unheld survey document (`Appendix E`, cited for the Wikipedia
series selection rather than for a role) was reworded, satisfying the acceptance
criterion that no such reference remains in either file.
