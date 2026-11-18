---
id: SPEC-round-recovery
companions: [divergence-mechanisms.md, consumers.md]
sources: [../../implementation-artifacts/epic-8-retro-2026-10-31.md]
---

> **Canonical contract.** This SPEC and the files in `companions:` are the complete, preservation-validated contract for what to build, test, and validate. Source documents listed in frontmatter are for traceability — consult them only if you need narrative rationale or prose color this contract intentionally omits.

# Round recovery

## Why

A pain, and a measurement one. The Reference Benchmark judges a pod warm live, inside the recorder, and re-judges it offline from the JSONL the recorder wrote — and those two paths can disagree. AD-24 permits exactly one warmed implementation, and the code honours that; but *calling* it identically from both places is a separate problem, and the Epic 8 retrospective verified two open mechanisms by which it fails. Both come down to one cause: the offline reader has to **guess where the recorder's ticks were**, because no row says. It infers tick boundaries from pod name ordering, which merges two ticks whose Ready pod sets are name-order-disjoint (F-11), and it cannot see a tick that wrote no rows at all, so a warm streak the recorder destroyed live survives in the replay (F-9 mechanism 1).

This matters now because the Ready-to-warmed gap is the headline measurable of the paper in `paper/OUTLINE.md`, §5.3 and §6 quote figures derived through this replay path, and a figure whose live and offline readings can disagree is one that cannot be defended in review. `paper/PLAN.md` §6 names the divergences as paper-blocking. The third mechanism of the same finding (a cadence derived rather than stamped) is already closed; this spec is the remaining two thirds of retrospective action item 59.

## Capabilities

`CAP-N` below is local to this spec folder, matching the convention in `spec-reference-benchmark` and `spec-autoscaler-readiness`, which each restart at `CAP-1`. Capabilities of those specs are cited by spec name wherever they appear here.

- **CAP-1** — Round identity is recorded, not inferred
  - **intent:** An offline reader can tell which tick produced each sample row without inferring it from the order rows were written in.
  - **success:** Every row a new recording writes carries a round index, indices increase by exactly one per tick **including ticks that write no rows**, and grouping rows by that index recovers exactly the rounds the recorder judged.

- **CAP-2** — Name-order-disjoint ticks stay separate
  - **intent:** The report recovers two consecutive ticks as two rounds whatever the pod names happen to be.
  - **success:** A recording whose consecutive ticks are name-order-disjoint — tick *k* = `{svc-aaa}`, tick *k+1* = `{svc-zzz}` — recovers as two rounds. Where the stamped index and the pod-order rule both apply and disagree, the disagreement is reported rather than silently resolved.

- **CAP-3** — Empty ticks are judged offline as they were live
  - **intent:** A tick in which no pod was Ready affects the replay's warm streaks exactly as it affected the live run's.
  - **success:** A recording containing an all-NotReady tick replays to the same warmed verdicts, authorities and Ready-to-warmed gaps the recorder wrote. A streak does not survive the gap offline when it did not survive it live.

- **CAP-4** — The archive still reads
  - **intent:** Recordings made before round indices existed continue to produce a report.
  - **success:** All 46 committed runs still render, a run with no stamped index is grouped by the pod-order rule, and the page names which rule it used.

## Constraints

- `scaleout.SampleRow` is the artifact contract **six Go files and four Python tools** read (see `consumers.md`). Adding a field must not change the meaning of any existing field, and no reader may begin requiring it.
- The index is **1-based**, so a legacy row decoding to `0` is unambiguously "absent" without a second has-index field. Chosen over a nullable field because four Python tools read these rows and a sentinel is cheaper there than a null.
- **AD-24: one warmed implementation.** The replay keeps calling `internal/warmjudge` with the same inputs. This change alters *which rounds it is asked about*, never what it decides.
- The 46 committed runs are **evidence and are not regenerated.** Backward compatibility is mandatory, not best-effort.
- Commit `233a149` pinned the sample-row write order, and its comment implies that order is *sufficient* for round recovery. Order is necessary but **not** sufficient — that is F-11 — so this change corrects that comment rather than leaving it asserting something false.
- `make verify` is the whole gate (no CI exists) and `-race` applies: the recorder's tick path is concurrent, and this project has shipped two real goroutine defects that only `-race` plus a targeted stress test caught.
- The recorder's sample-row write order is load-bearing for the report's tick recovery on *legacy* runs. Nothing in this change may reorder those writes while the fallback path depends on them.

## Non-goals

- **F-9 mechanism 3** — the 8 archived runs whose `warmed` rows predate the `warmSustainedFor` rule — stays disclosure-only. The retrospective already ledgered it; re-recording the archive is explicitly out of scope.
- **Re-measuring the served-load floor per statistic**, the open architect call left by retrospective item 63.
- Changing what `warmjudge` decides, any threshold, or any epsilon.
- A wall-clock or timestamp-based grouping rule. Timestamps were considered and rejected before: rows in one tick do not share a timestamp.
- Stamping the index onto events rows (see Open Questions).

## Success signal

A single recording that contains **both** failure states — an all-NotReady tick and two name-order-disjoint consecutive ticks — replays to the same warmed verdicts and Ready-to-warmed gaps the live recorder wrote. The centre check that today holds only "for one pod, on one run, with no zero-row tick and no never-comparable seeded pod in it" holds across those states too, so live-vs-replay agreement is pinned by a test rather than by the absence of a provoking run.

## Assumptions

- The recorder can advance a per-tick counter without restructuring its tick loop, since `LastRound()` and `r.lastRound` already track one tick at a time.
- Every current reader of the sample files tolerates an unknown JSON key. Verified for the Go decoders; to be confirmed per Python tool during implementation (`consumers.md` lists them).

## Open Questions

- Should the stamped index also be written onto the events-file close-out rows, so a reader can tie a `warmed` event to the round that confirmed it without re-deriving? Neither F-9 nor F-11 requires it, and it would widen the schema change.
- When the stamped index and the pod-order cross-check disagree on a *new* recording, is that a page note or a hard load error? A disagreement there means the file is not what its rows say it is, which argues for refusing.
