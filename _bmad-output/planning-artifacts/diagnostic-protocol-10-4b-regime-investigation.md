# Diagnostic Protocol — Story 10.4b, the between-run regime investigation

**Date:** 2026-12-25
**Status:** DRAFT — presented for researcher review. **Not approved, not run.**
**Parent:** `sprint-change-proposal-2026-12-24.md` §2.8 (finding), §3 I2, §9 O4
**Blocks:** 10.4c onward, and therefore the detection ladder and registration

This protocol answers one question and refuses to answer others:

> **Is the measured quantity trustworthy enough to establish a detection floor,
> and can a run's regime be identified prospectively — from state recorded
> before its gate verdict — rather than inferred from the p95 it produced?**

It establishes no threshold, registers nothing, measures no baseline and
produces no floor.

---

## 1. What is already known, and what cannot be learned without new measurement

**The finding.** Mean selected-window p95 over the admissible clean runs is
bimodal, in both runtimes, stepping at the same instant (2026-12-23 09:17 UTC)
with identical image digest, CPU limit and offered rate:

| runtime | regime A | regime B | ratio |
|---|---|---|---|
| go | n=22, median 0.242262 ms, spread 0.000302 | n=7, median 0.470469 ms, spread 0.001930 | **1.94×** |
| python | n=22, median 0.868962 ms, spread 0.017525 | n=7, median 0.979196 ms, spread 0.002573 | 1.13× |

The state **reverted** before the instability arm: go's 11:06 and 11:13 controls
sit in regime B, its 15:47 controls and all six counted interventions in regime
A. So it is intermittent, and its observed period is **hours**.

**Phase 0 — already performed, at no cost, on the 59 clean runs carrying an
environment capture.** The recorder writes eight fields: `conntrack`, `loadavg`,
`nproc`, `plan_hash`, `port_range`, `run_id`, `session`, `time_wait`. **None
identifies the regime.** `nproc`, `plan_hash`, `port_range` and `session` are
constant or administrative; `conntrack` and `time_wait` do not vary with it; and
`loadavg` **cannot separate the regimes in either runtime** — regime B's
one-minute load lies strictly *inside* regime A's range:

| runtime | regime A loadavg₁ | regime B loadavg₁ | separable? |
|---|---|---|---|
| go | [0.51, 1.80] | [1.31, 1.66] | **no** — B is contained in A |
| python | [0.44, 3.86] | [0.73, 2.40] | **no** — B is contained in A |

(An earlier set-disjointness test appeared to show `loadavg` separating the
regimes. That was an artifact of comparing continuous values as strings, where
disjointness is near-automatic and means nothing. The numeric test above is the
one that counts.)

**The mechanism cannot be tested against existing evidence.** The recorder reads
each scrape's cumulative histogram bucket counts, computes p95 from two scrapes
(`internal/scaleout/recorder.go:537`) and **discards the counts**. Neither
`scaleout-samples-*.jsonl` nor `scaleout-events-*.jsonl` carries any bucket or
histogram field, and nothing else persists them. The leading hypothesis — that
go's 94% step is one modest underlying change amplified by proximity to the
0.25 ms bucket boundary, the Story 10.1 defect class `metricsmw.go:51` still
claims is resolved — is therefore **untestable retrospectively**.

Hence this protocol. Phase 0 having failed is what makes new instrumentation
necessary rather than merely desirable.

---

## 2. Phase 1 — instrumentation (no new runs)

Instrumentation only: **nothing here changes a judgement, a threshold or a
verdict.** Each item is separately verifiable and separately revertible.

| # | change | where | why |
|---|---|---|---|
| 1 | persist each scrape's cumulative bucket counts in the sample row | `internal/scaleout/jsonl.go`, `recorder.go` | the counts already exist in memory and are discarded; without them no transition, past or future, can be diagnosed |
| 2 | persist the interpolation inputs beside the output p95: the bucket the quantile fell in, its two boundaries, the cumulative fraction at each, and the interpolated position across it | `recorder.go` near `quantileFromBucketDeltas` | makes the bucket-edge hypothesis directly checkable: a regime change *in the interpolation* and one *in the latency distribution* look identical in p95 alone |
| 3 | capture host state at a resolution that can resolve a regime: PSI `/proc/pressure/cpu` `some avg10`, the pod cgroup's `nr_throttled` and `throttled_time`, and CPU frequency / thermal state | `run-calibration.sh` environment capture | the one-minute load average demonstrably cannot (Phase 0); `some avg10` is a 10 s window and is verified present on this host |
| 4 | record the capture **before and after** the recording, not once | `run-calibration.sh` | a single snapshot cannot show the state changed during a run |

**Cost and risk.** 17 boundaries × 241 rows ≈ 4k extra numbers per run; the
sample file roughly doubles and stays well under a megabyte. This is the
recorder's own JSONL, **not** Prometheus, so Story 8.3's cardinality limits are
not engaged — but that claim is to be checked, not assumed, before item 1 lands.

**Verification for Phase 1:** `make verify` green; a test asserting the bucket
counts round-trip and that the persisted interpolation inputs **reproduce** the
recorded p95 when recomputed offline (if they cannot, the instrumentation is
wrong and nothing downstream is trustworthy).

---

## 3. Phase 2 — the measurement campaign

**Condition.** The registered reference load, unchanged: 200 req/s to one pod,
`mode=bootstrap`, 4 m recording, go and python only, all four binding conditions
honoured. **Nothing about the measured condition changes** — the point is to
observe the existing protocol with better instruments, not a new protocol.

**Schedule — spread, not back-to-back.** The observed transition period is
*hours*, so 24 consecutive runs (3.6 h) could plausibly capture **zero**
transitions while exhausting the budget. The same 24 runs are therefore spaced
**one run every 30 minutes over 12 hours**, alternating go and python, so the
observation window matches the timescale of the thing being observed. Wall-clock
cost is 12 h; compute cost is the same 24 runs.

**Run class.** Each run declares `calibration-run` — a new class added to
`RUN_CLASSES` for this purpose, so A7's exclusivity covers it and every corrected
consumer excludes it from the clean corpus, the ladder and every published
baseline. *(This is the one run-class change the programme needs; it was
deliberately kept out of 10.4a, which changes only how runs are counted.)*

**Budget and stopping rule, fixed in advance (O4):**

- **Maximum 24 runs.** Not extendable without a further researcher decision.
- **Stop** at 3 captured transitions, or at 24 runs, whichever comes first.
- A *transition* is a change of regime between consecutive runs **of the same
  runtime**, where regime is assigned by the run's own window-mean p95 against
  the two established levels.

**Analysis, for every captured transition:**

1. Did the **latency distribution** change, or only the **reported quantile**?
   Read from the persisted bucket counts: compare the full empirical
   distribution across the transition, not just p95. If the distribution is
   materially unchanged and only the interpolated p95 moved, the finding is a
   measurement artifact and Story 10.1's defect is not closed.
2. Does any Phase 1 field separate the regimes **numerically**, with no overlap,
   across all captured transitions? Tested the way Phase 0 should have been —
   numerically, per field, with the overlap check stated.
3. Is the transition coincident with a host event (PSI excursion, cgroup
   throttling, frequency change) at 10 s resolution?

---

## 4. Outcomes — all three are publishable, and two block the ladder

| outcome | condition | consequence |
|---|---|---|
| **MECHANISM ESTABLISHED, regime identifiable** | ≥3 transitions captured, and some Phase 1 field separates the regimes numerically with no overlap | a prospective regime identifier is pre-registered; the ladder may proceed, with every run carrying its regime; MME is re-derived per regime |
| **MECHANISM ESTABLISHED, measurement untrustworthy** | the bucket counts show p95 moved without the distribution moving | **the ladder does not run.** The published p95 is not measuring what a floor would be about, and this returns to the researcher as a Story 10.1 question |
| **REGIME MECHANISM NOT ESTABLISHED** | fewer than 3 transitions in 24 runs, or transitions captured but no field separates them | report what was captured, publish the limitation, and **return to the researcher** with two options: extend the budget, or proceed with a declared limitation that regime membership cannot be determined prospectively. **It does not silently extend, and does not proceed as though the mechanism were known.** |

The third outcome is the likely one if transitions are rarer than the 12-hour
window, and it is a legitimate result, not a failure of the protocol.

---

## 5. Acceptance criteria for Story 10.4b

1. Phase 1 lands with `make verify` green and the round-trip test passing: the
   persisted interpolation inputs recompute the recorded p95.
2. Phase 2 runs to its stopping rule, within 24 runs, every attempt retained.
3. The report states one of §4's three outcomes explicitly, with its evidence.
4. If a regime identifier is found, it is **pre-registered** — evaluated on a
   run's own recorded state, before its gate verdict, and demonstrated on the
   captured transitions before any ladder run uses it.
5. No threshold registered, no baseline measured, no verdict changed, CAP-4
   still refused. Regimes are **neither pooled nor retrospectively selected**.

## 6. What this protocol deliberately does not do

- It does not fix the histogram resolution. If outcome 2 obtains, that is a
  Story 10.1 decision with an AD-4 architecture note and a cardinality check
  against Story 8.3's limits — named here, owned there.
- It does not touch java or node, whose control and clean-arm failures are a
  separate investigation (I5).
- It does not settle O1 (the uncertainty estimator), O2 (the 4 m versus 6 m
  duration collision) or O3 (which intervention type is binding). Those are
  design decisions, not measurements, and are owed before 10.4c.
- It does not decide whether the clean arm must be re-run. O2 does, and it is a
  researcher decision.

## 7. Open question for the researcher, before approval

The 12-hour schedule is chosen to match an observed transition period of hours,
inferred from exactly **two** observed transitions (one step, one reversion).
That is a weak basis for a schedule. If 24 runs over 12 hours capture nothing,
the honest reading is that the budget was too small rather than that the regime
is gone — and extending it is the researcher's call under O4, not mine.
