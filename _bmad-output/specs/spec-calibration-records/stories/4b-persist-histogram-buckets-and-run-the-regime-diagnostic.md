---
story_id: '4b'
spec: spec-calibration-records
title: Persist the histogram buckets and run the regime diagnostic
created: '2026-12-25'
status: 'done'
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

- [x] Pre-declared classification in `calibration/regime.py`: regime A/B
      within **`3σ̂`, σ̂ = range ÷ d₂(n)**, **AMBIGUOUS** where both,
      **INTERMEDIATE** where neither-while-between, **UNSEEN** outside the
      span. Every non-regime verdict carries its distance in σ̂.
      **AC:** *Given* a value between the two levels, *when* it is
      classified, *then* it is not coerced into the nearer regime; *given* a
      third level, *then* it is reported as such. — **MET, after an
      amendment that the first form FAILED.** `3 × spread` multiplied the
      observed range, which is 11.5σ at n=22 and 8.1σ at n=7; for python it
      spanned 47.7% of the whole A-to-B separation and classified two
      *admissible* sham controls at 0.900/0.902 — a level in no clean run —
      as regime A. Pinned by
      `test_the_sham_controls_are_not_absorbed_into_regime_a`. The historical
      22/7 split is unchanged, so no published figure and no frozen hash
      moved.
- [x] Transition counting that credits one host event once.
      **AC:** *Given* a transition exhibited by both runtimes with
      overlapping brackets, *when* transitions are counted, *then* the count
      is 1; *given* two transitions of one runtime a day apart, *then* 2. —
      **MET**, and verified on the real corpus (2 recorded, 1 counted). Three
      downward biases are recorded in the protocol §3.2 rather than fixed
      mid-campaign: an 88-minute false-merge window at this schedule, the
      inconsistency of merging across runtimes while counting within one, and
      a non-regime endpoint splitting one event in two.
- [x] Shared admissible-corpus selection, so no analysis can read an
      inadmissible run. **AC:** *Given* an analysis, *then* it reaches the
      corpus only through `records.admissible_runs`. — **MET.** One run
      (`20261223T034309Z-python-validation-r1`, two restarts) is dropped, and
      it had contaminated three prior analyses.
- [x] Close the review layers' confirmed findings.
      **AC:** *Given* a confirmed finding, *then* it is fixed with a
      demonstrated regression, or recorded with its owner. — **MET.** Both
      layers run; the second checked the *claims*, and found four wrong
      published figures (one above its arithmetic ceiling), a circular
      representativeness argument, a wrong transition timestamp quoted in
      three documents, a runtime-pooling defect in the predictor search, and
      two overclaims in O1/O2. All corrected in `1a127a1`; I4 fixed in
      `2d6b6ba` with its regression demonstrated.
- [x] Execute: one run per 30 min over 12 h, alternating go and python,
      stopping at 3 counted transitions or 24 attempts.
      **AC:** *Given* the campaign ends, *when* it is reported, *then* every
      attempt is retained and the outcome is one of the **five** declared
      ones. *(Was "four" — MAGNITUDE UNINTERPRETABLE was added at §4 during
      this story and the AC was not updated with it.)*
      — **DONE.** Ran 2026-12-25T16:19:09Z to 2026-12-26T03:53Z. 24 attempts,
      24 clean exits, 0 skipped, 0 without a run directory. 27 run
      directories committed in `bab192b`, including the pre-campaign run and
      the two aborted starts; every attempt retained. The stopping rule never
      fired — 0 counted events against the 3 required — so the campaign ran
      to its full budget.
- [x] Report the outcome and the candidate predictors.
      **AC:** *Given* a separating field, *then* it is published as a
      CANDIDATE with the family-wise chance rate beside it, never as an
      identifier.
      — **DONE**, and the AC is satisfied vacuously: **there is no separating
      field.** Regime B was never reached in either runtime, so all 18
      candidate fields report `needs both A and B` and none can be tested.
      Computed over the 24 SCHEDULED attempts (12 go, 12 python); the smoke
      test is excluded by a declared-token rule, not a run-id blacklist.
      Derived outcome `NOT ESTABLISHED` (protocol §4a). The predictor search
      returning nothing is STRUCTURAL, not a negative result — Phase 2a
      cannot answer the prospective-identifier question even in principle,
      which is a finding about the design. Two claims died here: python's
      co-tenant separation did not survive 3-vs-9 (both runtimes now
      overlap), and the like-for-like regime-A spread is 0.91x / 1.45x,
      confirming the instrumentation inflates nothing.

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

Four items are open **within this story's own subject matter** and are named
here so "done" is not read as "nothing outstanding":

- **O1's empirical coverage check.** The exact interval is arithmetically
  cross-checked against the project's own zero-event figures; its *coverage*
  under the real dependence structure is not checked. Stated, not closed.
- **The `regime-diagnostic` marker is in no registered declaration.** It is a
  marker this story relies on and `records.json` does not carry it. Carried to
  **10.4d**, which must move that content hash anyway.
- **§2.4's `/F` ratios are not interpretable** until a like-for-level control
  set exists (**10.4c**). The MME-based ordering is unaffected and verified.
- **§3.2's three transition-counting biases** are recorded and were *not*
  changed mid-campaign, because the counting rule was pre-declared. Revisiting
  the rule belongs to Phase 2b's design, not to a campaign already run.

Phase 2a's own finding bounds what any of the above can inherit: **no run
reached regime B**, so this story produced no candidate predictor and no
prospective identifier, and 2b cannot build on one from here.
