# Epic 10 Context: Calibration Records

<!-- Compiled from planning artifacts. Edit freely. Regenerate with compile-epic-context if planning docs change. -->

## Goal

Measure and record the calibration facts the benchmark's later calibration steps
cite but nobody owned: the latency baseline, the SLO threshold and its bounds, the
capacity ladder, the inter-condition delay distribution, and the timebase. An
investigation on 2026-12-22 found these five steps unowned by any epic, spec or
story while a load-profiles story was already blocked on one of them and that story
in turn blocked five more. No gate was failing, because **no gate covers an absent
record**. The epic exists to turn that silence into committed, hashed records that
later stories cite rather than re-derive. Epic 9 consumes these records and must
never measure one.

## Stories

- Story 10.1: Histogram resolution and the metric-series budget
- Story 10.2: Reassess the committed records against the new resolution
- Story 10.3: Ratify and record the reference load
- Story 10.4: The latency baseline at the reference load
- Story 10.5: The SLO threshold and bounds
- Story 10.6: End-to-end load-path verification
- Story 10.7: The replica ceiling
- Story 10.8: The capacity ladder
- Story 10.9: G3 as a per-condition delay distribution
- Story 10.10: The timebase
- Story 10.11: Re-derive the fault magnitude floor

## Requirements & Constraints

**No figure crosses a resolution, and nothing is re-stamped.** Resolution lost at
write time cannot be recovered at read time, so a record whose figure depended on
the old histogram boundaries is either re-measured from a fresh run or recorded as
superseded. Re-stamping an old number under new boundaries is the specific error
this epic forbids.

**A baseline is a range, not a point.** The SLO threshold and the error and
unmet-demand bounds all derive from the *shape* of the warm pods' latency
distribution. A single p95 is precisely the artifact whose unavailability blocked
the whole chain.

**The reference load is configuration, not a derivation** — an absolute rate, never
a fraction of capacity. It is **ratified at 200 req/s per pod (2026-12-22)** under
one documented condition set: 250m CPU / 256Mi, single pod, single node with
nothing else scheduled, images pre-loaded, liveness runway widened to 180s/6, and a
50+100+150 req/s warm-up ladder ahead of the measurement window.

**Four conditions bind every measurement story here**, as acceptance requirements
rather than advice. A measurement lacking them is not a measurement of this
reference load: (1) aggregate throughput verified — achieved rate and served share
reported, never assumed from the request; (2) per-pod distribution verified
wherever more than one pod exists, because long-lived connections have been measured
pinning traffic unevenly across pods; (3) absence of harness saturation shown by
evidence for the generator, the request path and the node, since folding a harness
limit into the application's normal range propagates silently into the SLO
threshold and from there into every violation verdict; (4) the estimated per-pod
knee stays labelled an extrapolation until a story measures it.

**Per-runtime independence.** Baselines are per-runtime by design. Copying or
inferring one runtime's figure from another is forbidden in those words by the
threshold files' own README.

**Capacity means sustainable throughput under the declared SLO**, never maximum
achievable throughput.

## Technical Decisions

Widening the request-duration histogram's buckets is an architecture decision
against the monitoring AD, so it carries an architecture note and a cardinality
check against the Prometheus series limits an earlier epic established — not a
quiet edit to a bucket list.

Baseline **validity is declared, required, and has no default**. The warm judge
carries a third authority that refuses to reach an authoritative warm verdict when
a baseline's latency figure is declared invalid: no pod is newly latched, no streak
accumulates, and the refusal is recorded in the run artifact. An undeclared
validity is treated as invalid, because an undeclared one must never *grant*
authority. The route to a judgeable verdict is the live median of two warm peers,
which a 2 → 3 scale-out arranges; the single-pod baseline fallback is unavailable
while a baseline is invalid.

Consequently **the episode reset cannot complete against any shipped threshold file
until a valid baseline exists**, and it refuses at entry naming the cause rather
than timing out on a pod that silently never warms. No code change restores it: a
runtime whose baseline is measured and declared valid restores its own reset, which
is to be verified per runtime rather than assumed.

## Cross-Story Dependencies

Story 10.1 blocks every other story in the epic; the chain then follows the
calibration order: 10.3 (configuration) → 10.4 (baseline) → 10.5 (threshold) →
10.8 (ladder) → 10.9 → 10.10, with 10.6 and 10.7 as ladder prerequisites and 10.2
sweeping the existing records once resolution changed. Story 10.11 depends on 10.4,
because the published fault-magnitude floor rests on a figure only a real
distribution can replace.

Outside the epic: a load-profiles story cites the capacity ladder this epic
produces and must not produce it itself, and the autoscaler-readiness epic already
delivered the monitoring configuration and the definition of "warmed" that the
measurement stories here depend on.
