# Calibration Records — Spec

Status: **draft, 2026-12-22.** Created because AD-29's calibration steps 2, 3, 4,
6 and 7 are **unowned**: no epic, spec or story in `_bmad-output/` produces them,
while Epic 9's Story 9.14 is blocked on step 4 and 9.14 in turn blocks Stories
9.8, 9.9, 9.10, 9.11 and 9.12. The gap was found by investigation on 2026-12-22,
not by a failing gate, which is why nothing had surfaced it.

## What this spec is

The component that **measures and records** the calibration facts every later
step cites. AD-29 fixes the order and requires each step to write a hashed
record the next one names; this spec owns the steps nobody else does.

| AD-29 step | What | Owner before this spec | State |
|---|---|---|---|
| 1 | Monitoring configuration (AD-22) | Epic 8 | done |
| 2 | Latency baseline at a configured reference load | **nobody** | **blocked — see CAL-1** |
| 3 | SLO threshold and bounds (AD-25) | **nobody** | not started |
| 4 | **Capacity ladder** | **nobody** | not started |
| 5 | Definition of "warmed" | Epic 8 (Story 8.7) | done, four presets, 2026-10-27 |
| 6 | G3 | Epic 8 part-way (Stories 8.5, 8.12) | **two point gaps, no distribution** |
| 7 | Timebase (AD-8) | **nobody** | not started |
| 8 | Scenario sets (AD-27) | Epic 9 (`spec-load-profiles`) | in progress |
| 9 | Reward version (AD-16) | outside CloudBench | n/a |

This spec is **steps 2, 3, 4, 6 and 7**. It is deliberately **not** part of Epic 9:
`spec-load-profiles/SPEC.md` states in its own scope exclusions that measuring the
capacity ladder, the G3 delay distribution, the SLO threshold and the timebase
"are AD-29 steps 2–7 and this spec is step 8; it consumes their records and does
not produce them." Keeping the two apart is what stops a profiles story from
quietly measuring a ladder to unblock itself.

## The blocking fact: CAL-1

**AD-29 step 2 looks done and is not.** `calibration/thresholds/*.yaml` carry a
latency baseline measured at 200 req/s on 2026-10-27, but those are *warm-detection*
baselines and their `p95LatencyMs` is **not a latency measurement**. `internal/metricsmw`
uses Prometheus default histogram buckets whose first edge is 5 ms; every service's
real latency at that rate falls inside that bucket, so `histogram_quantile`
interpolates and p95 reads ~4.75 ms regardless of behaviour. All four runtimes agree
to three decimal places because none of them was measured.

AD-25 requires the SLO threshold to derive from the baseline's **normal range**. A
range cannot be derived from a constant produced by an interpolation. Everything
downstream — step 3, therefore step 4, therefore Story 9.14 and the five stories
behind it — rests on this one unresolved measurement defect.

Recorded in `deferred-work.md` as its own entry on 2026-12-22. Owned here by **Story 10.1**.

## Capabilities

- **CAL-1 — Usable latency resolution.** The request-duration histogram resolves
  latency at the calibration rate, the change is an architecture note against AD-4,
  and the resulting metric-series count is held against Story 8.3's Prometheus
  limits before it ships. Verified by p95 moving off 4.75 under unchanged load.
- **CAL-2 — Honest reassessment.** Every committed record carrying a bucket-dependent
  figure is re-examined against the new resolution and either re-measured or recorded
  as superseded. **No figure is carried across resolutions and none is re-stamped.**
- **CAL-3 — A recorded reference load.** The absolute offered rate the latency
  baseline is measured at is ratified by the researcher and written into a hashed
  record. AD-29 makes this configuration, not a derivation. **Ratified 2026-12-22 at
  200 req/s per pod**, with four binding conditions; Story 10.3 records it.
- **CAL-4 — A measured latency baseline** at that reference load (AD-29 step 2),
  with a stated normal range rather than a point.
- **CAL-5 — A derived SLO threshold and bounds** (AD-29 step 3, AD-25): latency
  threshold, error-rate bound, unmet-demand margin, plus the sensitivity curve at
  neighbouring thresholds AD-25 requires.
- **CAL-6 — A verified end-to-end load path.** The offered rate the four-service
  path sustains at served share 1.0000 under the *current* connection-lifetime
  configuration, established before any sweep relies on it.
- **CAL-7 — A measured replica ceiling** on one machine (AD-30's open decision):
  the ladder's last row, and the bound every `saturation` scenario is read against.
- **CAL-8 — The capacity ladder** (AD-29 step 4): per replica count, the maximum
  offered rate sustained while meeting the SLO of CAL-5. Capacity means **sustainable
  throughput under the declared SLO, never maximum achievable throughput**.
- **CAL-9 — G3 as a per-condition delay distribution** (AD-29 step 6) with
  percentiles, superseding the two Ready-to-warmed point gaps.
- **CAL-10 — The timebase** (AD-29 step 7, AD-8): the observation interval and the
  forecast horizon, derived from a G3 percentile.

## Out of scope

- Anything under `Benchmark/profiles/` — that is Epic 9, step 8, and consumes these
  records without producing them.
- Story 9.8 (`feature/split-assignment`), which is in flight in its own worktree and
  is not touched by this spec.
- Autoscaler evaluation of any kind. These are benchmark-side measurements; the
  records are autoscaler-agnostic and benchmark-facing documentation never names one.
- The reward version (AD-29 step 9), which is outside CloudBench.

## RATIFIED 2026-12-22: the reference load is 200 req/s per pod

AD-29 says the reference load "is configuration, chosen and recorded by the
researcher", and AD-30 lists it as an open decision. **The researcher ratified
200 req/s per pod on 2026-12-22.** Story 10.3 records that decision; it no longer
proposes one, and the reasoning below is kept as the record of why rather than as
an open question.

**Ratified value: 200 req/s per pod**, under the condition set every existing
calibration run already shares (250m CPU / 256Mi, single pod, single node with nothing else
scheduled, images pre-loaded, liveness runway widened to 180s/6, and the
50+100+150 req/s warm-up ladder ahead of the measurement window).

Reasons to ratify it:

1. **It satisfies AD-29's structural constraint by construction.** The rule demands
   an absolute rate "not defined as a fraction of capacity". 200 req/s was chosen for
   CAP-8 before any capacity figure existed, so it cannot be a fraction of one.
2. **Every existing baseline is already at exactly this rate**, for all four runtimes,
   under one fully documented condition set. Re-measuring at 200 makes CAL-4 a
   *re-reading of a known condition at finer resolution* rather than a new condition,
   which keeps the old and new records comparable and makes CAL-2's reassessment a
   real comparison instead of two unrelated numbers.
3. **It sits well inside the proven request path** (400 req/s at served share 1.0000).
   A baseline measured near the path's own ceiling would fold harness saturation into
   the application's "normal range", which is precisely the error AD-25's threshold
   would then inherit.
4. **CAP-8 already compares runtimes at one offered rate and that rate is 200.** A
   different reference load would create two competing "one rate" conventions.
5. **`recordedAtPerPodRate: 200` is already a checkable field** that CAP-4's episode
   reset refuses on mismatch. Changing the reference load invalidates that check in
   four committed files and in the reset path.

Risks you should weigh before approving — stated because they are real, not as
hedging:

1. **200 req/s is roughly 23% of the ESTIMATED per-pod knee.** `servedRatePerCPU` of
   3505.2 at 250m extrapolates to a knee near 875 req/s — an estimate derived from a
   200 req/s measurement, never a measured knee (condition 4 below). A normal range measured at a quarter
   of capacity may not describe latency behaviour near the SLO boundary, where the
   threshold actually bites. AD-25 asks for the *warm pods'* baseline, which is
   arguably a low-load figure by design — but this should be a conscious choice, not
   an inherited one.
2. **That implied knee is an extrapolation, not a measurement.** It comes from
   `servedRatePerCPU` × 0.25 CPU and nothing has looked for the knee. CAL-6 and CAL-8
   settle it; until they do, point 1's "23%" is itself provisional.
3. **If CAL-6 finds the current path tops out near 400 req/s**, then 200 is half the
   path ceiling, which is uncomfortably close for a figure meant to represent normal
   operation.

### Conditions attached to the ratification (researcher, 2026-12-22)

These are **binding acceptance requirements**, not advice. A measurement that does
not carry them is not a measurement of this reference load, and a story that reports
a baseline without them is incomplete regardless of what it measured.

1. **Aggregate throughput is verified at the measurement.** The offered 200 req/s per
   pod has to be shown to have been actually offered and actually served — achieved
   rate and served share reported beside the baseline, never assumed from the request.
   Carried by CAL-4, CAL-6 and CAL-8.
2. **Per-pod load distribution is verified.** Wherever more than one pod is present,
   the per-pod split is reported. The ledger already measured long-lived connections
   pinning traffic unevenly — 555/408/239 req/s across three pods after a 1 → 3
   scale-out — and a per-pod baseline measured while one pod carried twice its share
   is not a per-pod baseline. Carried by CAL-4, CAL-6, CAL-7 and CAL-8.
3. **Absence of harness saturation is verified, not assumed.** The generator, the
   request path and the node must each be shown not to be the binding constraint in
   the measurement window: achieved against offered, error counts, and the saturation
   signals this project has already measured — TIME_WAIT climbing toward the port
   range, conntrack, host load. This is the failure that would fold a harness limit
   into the application's "normal range" and from there into AD-25's threshold.
   Carried by CAL-4, CAL-6, CAL-7 and CAL-8.
4. **The estimated knee stays provisional until measured.** The ~875 req/s per-pod
   figure is `servedRatePerCPU` 3505.2 × 0.25 CPU — an **extrapolation from a
   measurement taken at 200 req/s**, not a measurement of a knee. No story may cite it
   as measured, derive a band edge from it, or size a sweep's upper bound on it
   without stating what it is. CAL-8 settles it; until then every appearance of it is
   labelled an estimate.

AD-25's sensitivity curve at neighbouring thresholds (CAL-5) and CAL-8's record of
what fraction of the measured knee 200 req/s turned out to be both stand as well, so
the choice stays auditable after the fact rather than permanent.

## Assumptions

- **Assumed the histogram fix precedes every measurement here.** Any baseline taken
  before CAL-1 lands has to be thrown away, so ordering it first is cheaper than
  re-running the chain.
- **Assumed reassessment may invalidate warm verdicts.** `warmjudge` requires
  `p95LatencyMs > 0` and applies `latencyEpsilon` to it; today that half of the
  criterion is satisfied by an artifact. At real resolution it becomes a live
  discriminator, which can move warm verdicts, the G3 gaps derived from them and the
  presets derived from those. CAL-2 is scoped to find out, not to assume either way.
- **Assumed `derive-preset.py`'s missing `requestTime` ramp may become derivable.**
  It is absent only because no measured request-time curve exists. That is a
  consequence of CAL-1, and reconsidering it belongs to CAL-2 rather than to Epic 8.
- **Assumed the ladder needs a sweep the current harness does not have.**
  `run-calibration.sh` requires a single `--rate` ("CAP-8 compares runtimes at ONE
  offered rate") and has modes `bootstrap|scale` only. CAL-8 needs per-replica-count
  rate search against an SLO predicate; that is new machinery, not a new flag on an
  existing run.
