---
inputDocuments: [_bmad-output/specs/spec-autoscaler-readiness/SPEC.md, _bmad-output/specs/spec-autoscaler-readiness/stories.yaml]
---

# Autoscaler Readiness - Epic Breakdown

Derived view of `stories.yaml`, which stays the source of truth for this spec's
stories. It exists so `bmad-sprint-planning` can fold this spec into
`sprint-status.yaml`: that file's key grammar is epic-numbered
(`epic-N`, `N-M-slug`), so each follow-up spec is tracked as one epic continuing
the Reference Benchmark's 1-6. Spec story `N` is sprint-status story `8.N`;
commit subjects for this spec say `(Story N, spec-autoscaler-readiness)`.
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

## Epic 8: Autoscaler Readiness

Make the Reference Benchmark measurable and controllable enough to serve as an
autoscaler's test application: per-pod metrics, CPU requests so a CPU baseline
works, bounded monitoring, a warm-up dial, a scale-out delay instrument,
calibration subjects and presets, an autoscaler-owned flag, episode reset and a
trace replay check. Tracked as a follow-up spec
(`_bmad-output/specs/spec-autoscaler-readiness/SPEC.md`), not part of the
Reference Benchmark's original six epics.

### Story 8.1: Per-pod scrape discovery and per-pod rates

Replaces Prometheus `static_configs` with per-pod discovery and makes Metrics report per-pod and per-service summed served/offered rates (SPEC.md CAP-1). Blocks Stories 8.3, 8.4 and 8.5.

### Story 8.2: CPU requests and limits on domain Deployments

Adds Helm-valued CPU requests and limits to `frontend`, `catalog`, `checkout` and `orders` so an HPA CPU baseline works (SPEC.md CAP-6).

### Story 8.3: Prometheus limits, allowlist, retention, scrape interval

Makes Prometheus CPU/memory bounds, series allowlist, retention and scrape interval Helm values (SPEC.md CAP-7, chart half only). Reading the monitoring pods' own CPU and memory was split out at planning time into its own CLI-subcommand item in `deferred-work.md`, so CAP-7 is only partly covered here.

### Story 8.4: Warm-up dial with logs

Adds a Helm-configurable warm-up dial to `frontend`, `catalog` and `checkout`, off by default: a startup delay plus one ramp table per cost knob (time and/or request count), with structured stage logs (SPEC.md CAP-2). Depends on Story 8.1 for per-pod verification; the startup CPU burn is Story 8.11.

### Story 8.11: Startup CPU burn with probe-derived bounds

Adds the warm-up dial's optional startup CPU burn and the render-time guard bounding it against each service's own probe budget, moving the chart's probe timings into `values.yaml` so the guard can read them (SPEC.md CAP-2). Split from Story 8.4 at planning time; depends on Story 8.4. Listed fifth to mirror `stories.yaml`'s execution order, where spec story id `11` runs directly after id `4`; the id is non-sequential because ids 5-10 are referenced from six `sprint-status.yaml` keys, the architecture spine and several story specs, and renumbering them would invalidate all of it.

### Story 8.5: G3 scale-out delay recorder

Builds the per-pod timestamp recorder (created, scheduled, started, Ready, warmed) with JSONL output, plus `internal/warmjudge` -- the one shared warmed judgement AD-24 requires, which Story 8.9 also calls (SPEC.md CAP-3). Depends on Stories 8.1 and 8.4. **Narrowed 2026-10-27:** the HTML timeline report was split into Story 8.12 at this story's own scope gate, the same gate that split 8.11 out of 8.4; the recorder and the judgement are what Stories 8.7 and 8.9 depend on, and the report is presentation over files that already exist.

### Story 8.12: G3 HTML timeline report

Renders Story 8.5's JSONL into one self-contained HTML page -- the per-pod series against time since start, latency and CPU against time, the per-pod created/scheduled/started/Ready/warmed timeline, and the Ready-to-warmed gap as a sensitivity curve over the warmed thresholds (SPEC.md CAP-3). No server, no CDN, no new module dependency; the module has no charting library, so inline SVG via `html/template`. Depends on Story 8.5. Id non-sequential for the reason Story 8.11's entry gives.

**Shipped 2026-10-31** as `cmd/scaleout-report` / `internal/scaleoutreport`. Two things this entry used to say were decided differently at the story's scope gate (human decision, 2026-10-31), and are recorded here so this entry stops asserting them: view 1 was described as **"the capacity curve"** and ships as the **raw per-pod `served_rate_per_cpu`**, because a normalised capacity fraction is defined once in `calibration/derive-preset.py` and a second Go implementation would duplicate that definition; and the **fifth view -- the dial's configured curve overlaid on the measured one -- was split out** rather than deferred-within-the-story, and is tracked as its own entry in `_bmad-output/implementation-artifacts/deferred-work.md`. The page names that view as deferred instead of omitting it silently. Story 8.7 still owns *producing* the overlay comparison, which it shipped as the artifacts under `Benchmark/calibration/overlays/`; rendering them is the deferred entry.

### Story 8.6: Port catalog to Java Spring Boot, Node and Python

Writes Java Spring Boot, Node and Python versions of the `catalog` service doing the same JSON plus Postgres work, as calibration subjects (SPEC.md CAP-8). Lives outside the Reference Benchmark's production path.

### Story 8.7: Calibration runs, presets and dial overlay

Measures the four `catalog` runtimes with the Story 8.5 tool, turns the results into named presets, and overlays the dial's curve on the measured curve (SPEC.md CAP-8). Depends on Stories 8.4, 8.5 and 8.6; needs a live cluster and a human review of the measured curves.

### Story 8.8: Autoscaler-owned flag

Adds a CLI command that sets and clears an autoscaler-owned marker on the cluster; while set, `Lifecycle.scale` returns the existing 409 error (SPEC.md CAP-5).

### Story 8.9: Episode reset to a warm baseline

Adds a reset that scales to N, waits until ready and warmed, clears the NATS backlog and starts a new episode id; refused while a run is active (SPEC.md CAP-4). Depends on Stories 8.5 and 8.8.

### Story 8.10: Trace replay check

Replays a long synthetic trace of thousands of stages through the profile runner and `set_rate` and reports timing error, rate-change latency and the achieved-rate series (SPEC.md CAP-9). A check, not a feature.
