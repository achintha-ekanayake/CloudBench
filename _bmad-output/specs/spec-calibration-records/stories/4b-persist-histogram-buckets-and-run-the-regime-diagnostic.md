---
story_id: '4b'
spec: spec-calibration-records
title: Persist the histogram buckets and run the regime diagnostic
created: '2026-12-25'
status: 'in-progress'
route: 'dispatch'
---

# Story 10.4b — Persist the histogram buckets and run the regime diagnostic

Split from Story 10.4 by `sprint-change-proposal-2026-12-24.md`. Phase 1
(instrumentation) and Phase 2a (discovery) are in scope. **Phase 2b
(prospective validation), threshold registration, baseline measurement and
CAP-4 restoration are separately gated and NOT in scope.**

## The problem

Two mid-campaign p95 levels appeared on 2026-12-23 under an unchanged image
digest, CPU limit and harness session, 14 minutes apart:

| runtime | regime A (n=22) | regime B (n=7) | ratio |
|---|---|---|---|
| go | 0.242262 ms, spread 0.000302 | 0.470469 ms, spread 0.001930 | **1.942×** |
| python | 0.868962 ms, spread 0.017525 | 0.979196 ms, spread 0.002573 | 1.127× |

The state **reverted** before the instability arm. A baseline measured in
one regime and a detection floor measured in the other are not comparable,
so this blocks 10.4c/d/e.

The recorder read each window's differenced histogram bucket counts,
computed p95 and **discarded the counts** (`recorder.go:537`), so nothing on
disk can distinguish a real latency change from the interpolation moving.

## What the evidence already settles, with no new runs

1. **go's two levels sit in ADJACENT buckets** — regime A at 94.8% across
   (0.1, 0.25] ms, regime B at 87.8–88.4% across (0.25, 0.5] ms. Its step is
   **one boundary crossing**, which persisted counts address directly.
2. **python's two levels sit INSIDE one bucket** — both in (0.5, 1.0] ms,
   the interpolation moving from 71.8–75.3% to 95.6–96.1% across it. No
   instrument built on these boundaries can resolve python's shift.
3. **The step places NO lower bound on the real change.** The reported p95 is
   a deterministic function of the counts, and inverting the interpolation is
   underdetermined: the same 1.94× step is reachable from an arbitrarily small
   movement of mass across the 0.25 ms boundary. This is why the counts had to
   be persisted, and why the mechanism is genuinely unrecoverable from the
   historical corpus rather than merely inconvenient to recover.
4. **No recorded field identifies a regime.** Re-checked against the 58
   admissible runs: go A [0.51, 1.80] vs B [1.31, 1.66]; python A [0.44,
   3.86] vs B **[1.09, 2.40]**. Each regime B range sits strictly *inside*
   its regime A range. The first pass called load average a separator by
   testing set-disjointness on continuous values, and also reported python's
   B as n=8, [0.73, 2.40] by omitting the admissibility filter — the extra
   run was `20261223T034309Z-python-validation-r1`, two restarts.

## Tasks & Acceptance

### Phase 1 — instrumentation (DONE, `8fd6e01` + `a9e0611`)

- [x] `QuantileTrace` in `internal/scaleout/sampler.go` records the window's
      differenced counts (whole-microsecond keys, the form
      `metricsmw.BucketBoundariesSHA256` hashes) and the interpolation's own
      inputs.
      **AC:** *Given* a recorded trace, *when* an offline reader applies
      `lower + (upper − lower)·(target − lower_count)/(upper_count − lower_count)`,
      *then* it reproduces the recorded value to 1e-12.
- [x] `p95_trace` is `omitempty` on `SampleRow`.
      **AC:** *Given* a sample file written before this field, *when* it is
      unmarshalled, *then* the figure survives and the trace is `nil`, not a
      zero that reads as measured.
- [x] A 5-second timestamped environment series per run.
      **AC:** *Given* a completed run, *when* the series is read, *then* it
      carries PSI cpu/io totals, the pod cgroup's throttling counters, CPU
      frequency and thermal state at ≤10 s resolution, and an unreadable
      source is `null` rather than `0`.
- [x] **Defect:** an infinite bucket bound aborted the whole recording.
      **AC:** *Given* a window whose p95 reaches the top bucket, *when* the
      row is encoded, *then* it encodes, and the absent bound is `null`.
- [x] **Defect:** a second `trap … EXIT` displaced the workload cleanup.
      **AC:** *Given* an abnormal exit, *when* the script leaves, *then* the
      load generator is stopped and the sampler is killed.
- [x] **Defect:** `${x:+…}` emitted an empty token for absent PSI.
      **AC:** *Given* a host with no `/proc/pressure`, *when* the sampler
      runs, *then* every line still parses as JSON with `null` PSI fields.
- [x] **Contamination:** `records.admissible_runs` decides classification
      and admissibility together, once, reporting every exclusion.
      **AC:** *Given* the corpus, *when* an analysis selects runs, *then* the
      selection is a strict subset of what classification alone admits, the
      two-restart run is excluded, and no consumer re-derives membership.

### Phase 2a — discovery (APPROVED, 24 attempts / 12 hours)

- [ ] Pre-declared classification in `calibration/regime.py`: regime A/B
      within `3 × spread`, **AMBIGUOUS** where both or neither-while-between,
      **UNSEEN** outside both and outside the span.
      **AC:** *Given* a value between the two levels, *when* it is
      classified, *then* it is AMBIGUOUS and is **not** coerced into the
      nearer regime; *given* a third level, *then* it is UNSEEN.
- [ ] Transition counting that credits one host event once.
      **AC:** *Given* a transition exhibited by both runtimes with
      overlapping brackets, *when* transitions are counted, *then* the count
      is 1; *given* two transitions of one runtime a day apart, *then* 2.
- [ ] Execute: one run per 30 min over 12 h, alternating go and python,
      stopping at 3 counted transitions or 24 attempts.
      **AC:** *Given* the campaign ends, *when* it is reported, *then* every
      attempt is retained and the outcome is one of the four declared ones.

## Design Notes

- **Classification is not mechanism.** A field separating the historical
  regimes is a *candidate predictor*. Promotion needs Phase 2b.
- **The co-tenant is measured, not assumed away.** A second kind cluster
  (`drake-teastore-control-plane`, created 2026-10-19, restarts on boot) runs
  a TeaStore deployment at **0.216 cores average** since boot, **capped at 8
  cores**, against a measured pod limited to 250m. It violates the
  ratification's "single node with nothing else scheduled" and could not
  itself produce a sharp step that later reverted — but a *change* in its
  activity could, which is why the series samples it.
- **4 minutes, not 6** (researcher direction O2), so Phase 2a stays
  comparable with the 58 admissible clean runs.

## What this story does NOT close

Phase 2b, the effect witness (10.4c), the magnitude axis (10.4d), the ladder
(10.4e), threshold registration, the latency baseline, CAP-4's episode reset,
and the java/node clean-arm failures (I5). `metricsmw.go:51` still claims the
histogram resolution is sufficient.
