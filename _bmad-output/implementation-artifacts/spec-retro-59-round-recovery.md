---
title: 'Round recovery: stamp a round index and judge empty ticks offline'
type: 'bugfix'
created: '2026-11-18'
status: 'in-review' # draft | ready-for-dev | in-progress | in-review | done
route: 'dispatch'
baseline_commit: 'a88ac25882f36bd25addbcc8e722b01c7c16be72'
review_loop_iteration: 0
context: ['{project-root}/_bmad-output/specs/spec-round-recovery/SPEC.md', '{project-root}/_bmad-output/specs/spec-round-recovery/divergence-mechanisms.md', '{project-root}/_bmad-output/specs/spec-round-recovery/consumers.md']
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** The offline replay infers tick boundaries from the order rows were written. So it merges two consecutive ticks whose Ready pod sets are name-order-disjoint (F-11), and it cannot see a tick that wrote no rows at all — leaving a warm streak that the live recorder destroyed alive in the replay (F-9 mechanism 1). Both make a live figure and its replayed figure disagree, and `paper/OUTLINE.md` §5.3 and §6 quote figures derived through that path.

**Approach:** Record round identity instead of inferring it. Stamp a 1-based round index on every sample row, group on it, reconstruct the ticks that wrote no rows from gaps in the index sequence, and let the existing replay judge them. Keep the pod-order rule as the path for the 46 runs recorded before the index existed, and as a cross-check where both apply.

## Boundaries & Constraints

**Always:** The index is 1-based, so `0` — a legacy row's zero value and an absent JSON key in every reader — means "absent" with no second has-index field. AD-24 holds: the replay keeps calling `internal/warmjudge`, and this changes only *which rounds it is asked about*, never what it decides. All 46 committed runs still render. The derived cadence reading stays independent of the stamped one (see Design Notes). `-race` on every touched package.

**Never:** Regenerate or re-record the archive — those runs are evidence. Stamp the index onto events rows. Change any threshold, epsilon, or what `warmjudge` decides. Group rounds by timestamp (rows in one tick do not share one). Delete the pod-order rule.

**Decided by the human:** (1) On a *new* recording, a stamped index disagreeing with the pod-order cross-check is a **hard load error**, not a page note — such a file is not what its rows say it is. Legacy runs carry no index, so they are unaffected. (2) The index on events rows stays out of scope.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|---|---|---|---|
| Name-order-disjoint ticks | `{svc-aaa}` at tick *k*, `{svc-zzz}` at *k+1*, both stamped | Two rounds, not one | N/A |
| All-NotReady tick | Index sequence jumps *k* → *k+2* | An empty round is reconstructed at *k+1*; the replay's streaks reset there as they did live | N/A |
| Legacy recording | Every row's index is `0` | Pod-order grouping; the page names which rule it used | N/A |
| Stamped vs pod-order disagree | New recording, index says 1 round where pod order says 2 | Load fails, naming the file and both readings | Hard error |
| Index gap, no stamped interval | Gaps present, no `timestamp_resolution_seconds` | No empty-round reconstruction; the sensitivity view already refuses such runs | N/A |
| Interrupted final tick | Run killed mid-tick, partial rows stamped | Round kept as recorded; no reconstruction past the last index | N/A |

</frozen-after-approval>

## Code Map

All paths under `Benchmark/`. The full consumer matrix is in `consumers.md` (loaded via `context:`); this is only what the change touches.

- `internal/scaleout/jsonl.go:129` -- `SampleRow`. Add the field, documenting the 1-based/`0`-absent convention beside the existing "`-1` means not derivable" note — the file's established sentinel idiom.
- `internal/scaleout/recorder.go:423,438` -- `lastRound` and the `WriteSample` loop. Advance the counter **once per tick, including ticks that write no rows**; stamp every row.
- `internal/scaleout/recorder.go:427,751` -- two write-order comments implying row order is *sufficient* for recovery. It is necessary, not sufficient — that is F-11. Correct them (supersedes part of `233a149`).
- `internal/scaleout/recorder.go:366` -- unconditional `judge.Judge(samples)`. **Do not change**: the live behaviour the replay must reproduce.
- `internal/warmjudge/warmjudge.go:369-373` -- deletes the streak of every pod absent from `samples`. **Read-only.** `j.warm` latches separately, so only *unlatched* streaks diverge.
- `internal/scaleoutreport/load.go:330` -- `groupRounds`: group on the index, cross-check pod order, fail hard on disagreement.
- `internal/scaleoutreport/load.go:365,400` -- `resolveInterval`, `medianRoundGap`: **rows-bearing rounds only** (see Design Notes).
- `internal/scaleoutreport/sensitivity.go:459` -- `replay`: no change expected; empty rounds yield an empty sample map.
- `internal/scaleoutreport/render.go:196` -- `RoundCount` now counts empty ticks. Truthful, but visible.
- Tests: `recorder_test.go` (expect churn — AGENTS.md's pitfall on tests depending on a state-transition method's behaviour), `load_test.go`, `sensitivity_test.go`, `fixtures_test.go`'s `sample()`.

## Tasks & Acceptance

**Execution:**
- [x] `Benchmark/internal/scaleout/jsonl.go` -- add `RoundIndex` with its sentinel convention documented -- the schema is the contract ten consumers read
- [x] `Benchmark/internal/scaleout/recorder.go` -- advance and stamp the per-tick index; correct the two write-order comments -- rounds become recorded rather than inferred
- [x] `Benchmark/internal/scaleoutreport/load.go` -- group on the index, cross-check against pod order, fail hard on disagreement, reconstruct empty rounds from index gaps using the stamped interval, and keep `medianRoundGap` on rows-bearing rounds -- closes F-11 and makes M1 observable
- [x] `Benchmark/internal/scaleout/recorder_test.go`, `internal/scaleoutreport/{load,sensitivity,fixtures}_test.go` -- cover every I/O matrix row, including a single fixture carrying *both* failure states -- the success signal is live-vs-replay agreement pinned by a test

**Acceptance Criteria:**
- Given a recording with an all-NotReady tick and two name-order-disjoint consecutive ticks, when the report replays it, then the warmed verdicts, authorities and Ready-to-warmed gaps equal those the recorder wrote.
- Given any of the 46 committed runs, when the report loads it, then it renders as before and names the pod-order fallback.
- Given a new recording whose two groupings disagree, when it loads, then loading fails naming the file and both readings.

## Implementation Notes

**The cross-check's direction, and why the frozen decision needed reading carefully.**
Implemented as: a load fails when a pod name does not strictly increase *inside one index
round*. That is the only disagreement that signals corruption, and the asymmetry is the
reason. Within a tick the recorder writes each pod at most once in sorted order, so the
write-order rule can never SPLIT a true tick — it can only fail to cut and MERGE two.
A pod-order round spanning several index rounds is therefore the index being right (it is
F-11 being fixed) and is not an error. Had "any disagreement fails the load" been
implemented literally, the F-11 fixture would have failed to load instead of recovering two
rounds, defeating CAP-2. The I/O matrix row names the corruption direction correctly
(`index says 1 round where pod order says 2`), so no renegotiation was needed.

**Where the counter is incremented is load-bearing.** `r.round++` sits after `Tick`'s two
early returns (the pod list and the API events) and before the judgement, which from there
always runs. An index is therefore consumed if and only if the tick reached
`judge.Judge` — exactly the invariant that lets a reader treat a gap as "a tick that judged
with no Ready pod". Incrementing at the top of `Tick` would manufacture phantom gaps on a
transient apiserver error, resetting streaks in the replay that the live run never reset.
`TestRecorder_RoundIndexDoesNotAdvanceWhenTheTickAbandonsBeforeJudging` pins it.

**`replay` was not touched**, as the spec predicted. A reconstructed empty round yields an
empty sample map and `warmjudge.Judge` already deletes every absent pod's streak.

**Files touched:** `internal/scaleout/{jsonl.go,recorder.go}`,
`internal/scaleoutreport/{load.go,report.gohtml}`, plus tests in
`internal/scaleout/recorder_test.go` and
`internal/scaleoutreport/{load,sensitivity,render,fixtures}_test.go`.

**Visible changes beyond the fix:** the page gained a `ticks recovered by` row naming which
rule was used (CAP-4), and `RoundCount` now counts reconstructed empty ticks, so a run with
a silent tick reports one more tick than it has rows for. Truthful, and now explained on the
page itself.

**Surprises.** (1) `fixtures_test.go`'s `sample()` was deliberately left unstamped so the
legacy path keeps real fixture coverage; `sampleRound()` is the new stamped helper. (2) The
recorder fake returns a *nil pod list* whenever `podsErr` is set at all, so the
abandoned-tick test clears the hook rather than making it conditional. (3) Replacing the
`Round` doc's description of the write-order rule left it saying "described below" with
nothing below describing it — caught reading the diff, and the rule is stated again.
(4) An external edit to `paper/abstract.md` (removing a stray `> pl` line) was present in
the working tree; it was left unstaged rather than swept into this commit.

**Not done, by design:** the index is not stamped on events rows (non-goal), and the archive
is not re-recorded.

**The Python tools, stated precisely after review.** They are untouched, and their tolerance
of the new key is now *verified* rather than reasoned: `calibration/test_calibration.py`'s
synthetic run stamps its rows, and `trace-replay/test_trace_replay.py`'s
`StampedSampleRowsAreTolerated` requires a fully stamped recording to produce figures
identical to the unstamped reading. What they still do *not* do is group on the index — they
keep their own tick rules, which `load.go` documents as weaker (`analyse-run.py`) or wrong
(`check-run.py`, `derive-preset.py`). That is pre-existing, out of scope here, and ledgered
in `deferred-work.md`.

**Review pass 1 changed code in nine places** — see the Review Triage Log. The one that
mattered: nothing joined the writer to the reader, so reversing `sortedRowKeys` passed both
packages. `TestRoundTrip_ReaderRecoversExactlyTheTicksTheRecorderWrote` now drives
`Recorder.Run` into real files and loads them back, which is what acceptance criterion 1
actually asked for.

## Spec Change Log

## Review Triage Log

Review pass 1 — one blind reviewer over the committed diff; floor 8, filed 13. All verified
at the cited location before a verdict was rendered. No `intent_gap` or `bad_spec`, so no
loopback: every surviving entry was a patch.

| # | Finding | Verdict | Evidence / disposition |
|---|---|---|---|
| 1 | Leading/trailing index gaps never reconstructed, and no doc states the exception | medium | Confirmed by reading `reconstructEmptyRounds`: it fills only between two rows-bearing rounds. Patched by stating both boundary exceptions and why an edge gap cannot be clocked (one-sided anchor), plus `TestLoadRun_DoesNotReconstructAtTheEdges`. Not reconstructed on purpose: extrapolating outside the observed window invents a clock. |
| 2 | An interpolated empty-round clock can overshoot the next real round, so the documented monotonicity is false | medium | Confirmed by arithmetic and by the reviewer's probe (clocks `…3@1.20 4@2.20 5@3.20 6@1.00`). Patched: the clock is clamped to a proportional share of the real span, pinned by `TestLoadRun_ReconstructedClocksStayMonotonic` using exactly that shape. |
| 3 | A negative `round_index` is silently read as "absent" | medium | Confirmed: `groupRounds` counts `>= 1`, so an all-negative file took the legacy path while the page asserted no index. Patched in `validateSample` (where the file-and-row machinery already lives), pinned by `TestLoadRun_RefusesANegativeRoundIndex`. |
| 4 | The half-stamped refusal names no row, against the loader's stated contract | low | Confirmed. Patched to name the first row that breaks the pattern. The related `i+1`-is-not-a-file-line point is pre-existing in `validateSample`'s loop and routed to **defer**. |
| 5 | The Python tools still infer ticks with the weaker and the wrong rules, and none reads `round_index` | medium | Confirmed at all three cited sites. **Deferred**: pre-existing, not caused by this change, and every recording those tools read today is unstamped. Ledgered in `deferred-work.md`. |
| 6 | "confirmed end to end" was unsupported for the Python side | medium | Upheld — the cited Go test reads only legacy files and no Python fixture carried `round_index`. Patched by *doing* the verification: `calibration/test_calibration.py`'s synthetic run now stamps its rows, and `trace-replay` gained `StampedSampleRowsAreTolerated`, which requires a fully stamped recording to produce figures identical to the unstamped reading. Claim below restated as verified. |
| 7 | The archive count is wrong (48 committed recordings, not 46) and "four Python tools" miscounts | low | Confirmed: `git ls-files '*scaleout-samples-*.jsonl'` returns 48 — 46 under `calibration/runs`, 2 under `trace-replay/runs`. Patched in five comment sites; the brittle Python-tool count was dropped rather than corrected. |
| 8 | No producer-side test pins the write order the change calls load-bearing; the comment still names a reader-side test as the pin — and nothing joins writer to reader, so acceptance criterion 1 is unpinned | high | Confirmed empirically: reversing `sortedRowKeys` passed both packages. Grouped with the reviewer's separate AC-1 finding — one root cause, nothing crossed the seam. Patched with `TestRoundTrip_ReaderRecoversExactlyTheTicksTheRecorderWrote`, which drives `Recorder.Run` into real files and loads them back; re-reversing `sortedRowKeys` now fails it by name. This also supplies the producer-side pin retro item 60 (F-19) asks for. |
| 9 | The new sensitivity test misquotes the guard it supersedes | low | Confirmed: the name-order-disjoint boundary is not one of the quoted exclusions, and the never-comparable seeded pod (F-10, item 58) is still uncovered. Patched: the comment now separates the one stated exclusion it covers from the F-11 state, and names what stays uncovered. |
| 10 | The directing artifacts were not updated | medium | Confirmed, and AGENTS.md's pitfall applies directly. Patched: `sprint-status.yaml` item 59 is `done` carrying the caveat that F-9 mechanism 3 is *not* closed; the retrospective's F-9 and F-11 headings now carry resolution markers instead of "fix now"; mechanism 3 is ledgered in `deferred-work.md`. |
| 11 | The spec's `context:` paths are dangling | medium | Confirmed: `git ls-files _bmad-output/specs/spec-round-recovery/*` returned nothing on this branch — the folder was committed to `development` (`cab3070`) while this branch forked from `bugfix/epic-8-retro-findings`. Patched by merging `development` so the committed record points at readable files. |
| 12 | The page names the legacy rule but not its known defect, and no render test covers the stamped page text | medium | Confirmed. Patched: the legacy `RoundSource` now carries the F-11 caveat, and two render tests assert the rendered page for both paths. The suggested "clock span exceeds one interval" heuristic was **rejected** — it adds a guessing branch for a state never demonstrated, and the honest statement is the caveat. |
| 13 | `scaleout.Round` gained no `Index` for the live `LastRound()` consumer (reviewer's optional note) | low | **Rejected.** `internal/episode` reads the live round and never the file; exposing a tick number there adds public surface for a need not demonstrated. |

## Design Notes

**The circularity trap, and the pipeline order that avoids it.** An empty round needs a clock, and the only honest source is the stamped interval. But `resolveInterval` prints a disagreement note when the *derived* cadence diverges from the stamped one, and that note is the cross-check guarding F-9 mechanism 2 (closed in `a88ac25`). If interpolated empty rounds entered `medianRoundGap`, the derived reading would agree with the stamped one **by construction** and the check would quietly stop being one. So:

```
1. group rows into rows-bearing rounds, carrying their stamped index
2. resolveInterval over those rounds only  -> derived stays independent
3. reconstruct empty rounds from index gaps, clocked by the stamped interval
```

**Why `replay` needs no change.** An empty round yields an empty sample map, and `warmjudge.Judge` already deletes every absent pod's streak. Reconstructing the round *is* the fix; adding a judging branch would be a second code path and the kind of divergence this work exists to remove.

**Empty-round reconstruction requires a stamped interval**, and a run without one gets none. That is consistent rather than arbitrary: the sensitivity view already refuses such runs, so no replay happens for them anyway.

## Verification

**Commands:**
- `cd Benchmark && make verify` -- expected: exit 0; 26 Go packages, 16 calibration tests, 62+ trace-replay tests
- `cd Benchmark && go test -race ./internal/scaleout/ ./internal/scaleoutreport/ -count=1` -- expected: ok, no race reports
- `cd Benchmark && go test ./internal/scaleoutreport/ -run EveryCommittedRun -count=1 -v` -- expected: all 46 committed runs render
