---
inputDocuments: [_bmad-output/specs/spec-calibration-records/SPEC.md, _bmad-output/specs/spec-calibration-records/stories.yaml]
---

# Calibration Records - Epic Breakdown

Derived view of `stories.yaml`, which stays the source of truth for this spec's
stories. It exists so `bmad-sprint-planning` can fold this spec into
`sprint-status.yaml`: that file's key grammar is epic-numbered
(`epic-N`, `N-M-slug`), so each follow-up spec is tracked as one epic continuing
the Reference Benchmark's 1-6. Spec story `N` is sprint-status story `10.N`;
commit subjects for this spec say `(Story N, spec-calibration-records)`.
Regenerate `sprint-status.yaml` by passing all **five** epic files together --
`_bmad-output/planning-artifacts/epics.md`, which carries Epics 1-6, and each
follow-up spec's own file: `_bmad-output/specs/spec-load-profile-driver/epics.md`
(Epic 7), `_bmad-output/specs/spec-autoscaler-readiness/epics.md` (Epic 8),
`_bmad-output/specs/spec-load-profiles/epics.md` (Epic 9) and this file (Epic 10).
Passing fewer drops the omitted epics' entries as orphans, because the generator
rebuilds `development_status` from only the epic files it is given -- and for the
same reason a comment written inside `development_status` does not survive the
next run, so anything that must persist belongs in `action_items` or outside that
block. Keep this file in step with `stories.yaml` whenever stories are added,
renamed or renumbered.

## Epic 10: Calibration Records

Measure and record the calibration facts AD-29's later steps cite, for the five
steps nobody owned: the latency baseline (step 2), the SLO threshold and bounds
(step 3), the capacity ladder (step 4), G3 as a distribution (step 6) and the
timebase (step 7). Steps 1 and 5 were delivered by Epic 8; step 8 is Epic 9 and
consumes these records without producing them. Tracked as a follow-up spec
(`_bmad-output/specs/spec-calibration-records/SPEC.md`), not part of the Reference
Benchmark's original six epics.

**Why this epic exists.** Investigation on 2026-12-22 found AD-29 steps 2, 3, 4, 6
and 7 unowned by any epic, spec or story, while Epic 9's Story 9.14 is blocked on
step 4 and 9.14 in turn blocks Stories 9.8, 9.9, 9.10, 9.11 and 9.12. No gate was
failing, because no gate covers an absent record.

**The chain is ordered and the order is AD-29's.** Story 10.1 blocks everything:
`internal/metricsmw`'s default histogram buckets put every observed latency inside
the first 5 ms bucket, so the published p95 is an interpolation artifact rather than
a measurement, and AD-25's threshold cannot be derived from it. The reference load is settled: 200 req/s
per pod, ratified 2026-12-22, with four conditions recorded in SPEC.md that bind
every measurement story in this epic.

### Story 10.1: Histogram resolution and the metric-series budget
Bucket boundaries that resolve latency at the calibration rate, as an AD-4
architecture note, with the series count held against Story 8.3's Prometheus limits.
Depends on nothing. **Blocks every other story here.**

### Story 10.2: Reassess the committed records against the new resolution
Every record carrying a bucket-dependent figure re-measured or recorded as
superseded, with nothing carried across resolutions. Depends on 10.1.

### Story 10.3: Ratify and record the reference load
The researcher's chosen rate written into a hashed record. Depends on 10.1.
**Ratified 2026-12-22 at 200 req/s per pod**, with four binding conditions:
aggregate throughput verified, per-pod distribution verified, harness saturation
ruled out by evidence, and the ~875 req/s knee held provisional until 10.8
measures it. The conditions bind 10.4, 10.6, 10.7 and 10.8, not just this story.

### Story 10.4: The latency baseline at the reference load
AD-29 step 2, as a normal range rather than a point, per runtime. Depends on 10.1,
10.2 and 10.3.

### Story 10.5: The SLO threshold, bounds and sensitivity curve
AD-29 step 3 and AD-25: latency threshold, error bound, unmet-demand margin, plus
the neighbouring-threshold curve. Depends on 10.4.

### Story 10.6: End-to-end load-path verification
The rate the four-service path sustains at served share 1.0000 under the current
connection-lifetime configuration. Depends on 10.1. A ladder prerequisite.

### Story 10.7: The replica ceiling on one machine
AD-30's open decision, measured against the SLO rather than against Ready. Depends
on 10.1 and 10.6. A ladder prerequisite.

### Story 10.8: The capacity ladder
AD-29 step 4. Depends on 10.5, 10.6 and 10.7. **Unblocks Story 9.14** and the five
stories behind it.

### Story 10.9: G3 as a per-condition delay distribution
AD-29 step 6, superseding the two point gaps. Depends on 10.2 and 10.8.

### Story 10.10: The timebase
AD-29 step 7 and AD-8, from a G3 percentile. Depends on 10.9.

### Story 10.11: Re-derive the fault magnitude floor
The chart's 1 ms latency-fault floor and every published "measured healthy p95"
figure, re-derived from the real baseline instead of the histogram artifact.
Depends on **10.4**. Assigned 2026-12-22 by user decision to follow the
re-measurement rather than precede it, because choosing a floor before a real
distribution exists would invent a calibration value. Eleven sites, one of them
a hard Helm `fail` that today refuses a legitimate configuration.
