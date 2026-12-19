---
inputDocuments: [_bmad-output/specs/spec-load-profile-driver/SPEC.md, _bmad-output/specs/spec-load-profile-driver/stories.yaml]
---

# Load Profile Driver - Epic Breakdown

Derived view of `stories.yaml`, which stays the source of truth for this spec's
stories. It exists so `bmad-sprint-planning` can fold this spec into
`sprint-status.yaml`: that file's key grammar is epic-numbered
(`epic-N`, `N-M-slug`), so each follow-up spec is tracked as one epic continuing
the Reference Benchmark's 1-6. Spec story `N` is sprint-status story `7.N`;
commit subjects for this spec say `(Story N, spec-load-profile-driver)`.
Regenerate `sprint-status.yaml` by passing all four epic files together --
`_bmad-output/planning-artifacts/epics.md`, which carries Epics 1-6, and each
follow-up spec's own file: `_bmad-output/specs/spec-load-profile-driver/epics.md`
(Epic 7), `_bmad-output/specs/spec-autoscaler-readiness/epics.md` (Epic 8) and
`_bmad-output/specs/spec-load-profiles/epics.md` (Epic 9). Passing fewer drops
the omitted epics' entries as orphans, because the generator rebuilds
`development_status` from only the epic files it is given -- and for the same
reason a comment written inside `development_status` does not survive the next
run, so anything that must persist belongs in `action_items` or outside that
block. Keep this file in step with `stories.yaml` whenever stories are added,
renamed or renumbered.

## Epic 7: Load Profile Driver

Drive the benchmark with a declared multi-stage load profile instead of a single
constant rate, and make the generator able to deliver the rate it is given:
bounded in-flight concurrency, a clock-based pacer, bounded connection lifetime
on both high-rate hops, and a durable record of what each stage actually ran at.
Tracked as a follow-up spec (`_bmad-output/specs/spec-load-profile-driver/SPEC.md`),
not part of the Reference Benchmark's original six epics.

### Story 7.1: Bound the generator's concurrency

Bounds `workloadgen.Generator`'s concurrent in-flight request-firing so an extreme configured rate against a slow target can't grow resource usage without limit (SPEC.md CAP-2). Must not narrow the rate `SetRate` itself accepts (AD-23).

### Story 7.2: External profile runner (single file)

Adds an external profile runner that executes a declared sequence of `{rate, duration}` stages end to end, using only the existing Workload HTTP API (SPEC.md CAP-1). Never bypasses `set_rate` or reaches into `workloadgen` internals.

### Story 7.3: Multi-file profile chaining

Extends the profile runner to accept multiple independently-authored profile files and run them back-to-back as one continuous run, with no stop/restart gap between files (SPEC.md CAP-6).

### Story 7.4: Self-reported achieved-vs-target rate

The generator reports both its configured target rate and its actually-achieved rate, so a caller can tell target-slowness apart from generator-bottleneck (SPEC.md CAP-3).

### Story 7.5: Profile-correlated results dump

Running a profile produces a durable artifact recording each stage's timing and configured-vs-achieved rate, for correlating against Metrics afterward (SPEC.md CAP-5). Deliberately excludes latency/error-rate/throughput, which stays Metrics' job.

### Story 7.6: Named ramp/hold/spike profile primitives

The external profile format supports named ramp/hold/spike stage primitives in addition to raw `{rate, duration}` stages (SPEC.md CAP-4). Pure syntax sugar over CAP-1's stage list — resolves to the identical stage sequence.

### Story 7.7: Clock-based pacer so the generator reaches the requested rate

`workloadgen.Generator` offers the rate `SetRate` was given whenever the target and its in-flight bound allow, instead of one request per timer tick (SPEC.md CAP-7).

### Story 7.8: Bound connection lifetime instead of idle count on both high-rate hops

The generator's client and `frontend`'s downstream client reuse connections but retire each within a bounded lifetime, replacing AD-3's `MaxIdleConnsPerHost <= 2` rule that exhausts ephemeral ports under sustained load (SPEC.md CAP-8).
