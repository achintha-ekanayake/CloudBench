# Sprint Change Proposal — 2026-09-16

**Project:** CloudBench Reference Benchmark
**Status:** Approved by Achintha, 2026-09-16
**Trigger:** Findings from the pre-build review (`bmad-review`, all four lenses) run on the planning package before Build started

## 1. Issue Summary

The pre-build review surfaced two kinds of problems in the planning package (SPEC.md, ARCHITECTURE-SPINE.md, epics.md, docs/04-open-decisions.md):

1. **Doc drift** (already fixed in a prior session): the architecture spine had resolved several of the Standard's Open Decisions register items (B1, B3–B5, B12) and partially resolved B2, but SPEC.md's Open Questions and the register itself still stated they were unanswered.
2. **Genuine unresolved design gaps** (this session's scope): ~25 edge-case and adversarial findings clustered into 8 real decision points that the architecture spine, SPEC, and epics left unspecified — things a developer would otherwise have to invent ad hoc mid-implementation, risking inconsistent behavior between the control-plane and its own test coverage.

No code exists yet (`sprint-status.yaml` shows all 6 epics still `backlog`), so this is pre-build gap-filling, not mid-sprint course correction — Section 2 (Epic Impact) and Section 4's rollback option are not applicable; the path forward is Option 1, Direct Adjustment, applied directly to the still-editable planning artifacts.

## 2. Impact Analysis

- **Epic impact:** No epics added, removed, or resequenced. Epics 1, 2, 3, 4, 5, 6 all gained additional acceptance criteria on existing stories; no new stories were needed.
- **Artifact conflicts:** ARCHITECTURE-SPINE.md (updated most heavily — 2 new ADs, 9 existing ADs amended), SPEC.md (1 wording fix), epics.md (12 stories gained ACs), docs/04-open-decisions.md (B2/B4 status entries closed out further).
- **Technical impact:** Two of the eight decisions are architecturally consequential enough to affect implementation effort: the Metadata schema (Decision 1, new AD-22) and NATS JetStream (Decision 8, updated AD-19, adds an idempotent-write requirement to `orders`). The rest are boundary/error-semantics clarifications with minimal implementation cost.

## 3. Recommended Approach

**Option 1 — Direct Adjustment.** All eight decisions were resolved as amendments to existing architecture decisions (or two new ADs) and additional story acceptance criteria — no PRD/MVP scope change, no epic restructuring, no rollback of any completed work (none exists yet). Effort: Low. Risk: Low (all changes are pre-implementation; nothing built against the old ambiguity yet).

## 4. Detailed Change Proposals

Each decision was brainstormed as 2–3 concrete options with trade-offs, presented to Achintha, and decided interactively during this session (see conversation history for the full option sets). Recorded decisions:

| # | Decision | Resolution | Artifacts changed |
|---|---|---|---|
| 1 | Metadata YAML schema + validation | Unified `services` list (domain + datastores) + flat `dependencies` edge list with `kind` enum; validation requires unique names, resolvable refs, acyclic sync/async subgraph | ARCHITECTURE-SPINE.md (AD-12 updated, new AD-22); epics.md (Stories 3.1, 3.3) |
| 2 | Lifecycle state machine & concurrency | Strict `install()`→`deploy()` ordering (400 if skipped); in-process lock, 409 on concurrent lifecycle calls; Helm `--atomic` auto-rollback; pre-install `status()` reuses "not deployed"; explicit transitional status value; `teardown()` removes `install()`'s prerequisites too | ARCHITECTURE-SPINE.md (AD-10 updated); epics.md (Stories 1.2, 1.3, 1.4, 2.2) |
| 3 | `scale()` boundary semantics | 0 replicas is valid, not "unreachable" | ARCHITECTURE-SPINE.md (AD-13 updated); epics.md (Story 2.2) |
| 4 | Non-domain `service_id`/`target` scope | All five runtime ops (`get_metrics`, `get_resource_usage`, `inject`, `clear`, `status`) reject datastore/control-plane names with 404 | ARCHITECTURE-SPINE.md (AD-13 updated); epics.md (Stories 4.2, 4.3) |
| 5 | Metrics/resource-usage windowing & staleness | Cold-start window served best-effort (zero if no samples); Prometheus default histogram buckets; `offered==served` wording fixed to allow coincidence at 0% error; replica count split into `replicas_desired`/`replicas_ready` | ARCHITECTURE-SPINE.md (AD-4, AD-17 updated); SPEC.md (CAP-2 wording); epics.md (Story 4.2, 4.3) |
| 6 | Workload robustness | `start()` has no Lifecycle precondition check; `stop()` idempotent; `set_rate()` rejects `<=0`, no upper bound; AD-3 clarified as symmetric for scale-down | ARCHITECTURE-SPINE.md (AD-3 updated, new AD-23); epics.md (Stories 5.1, 5.2) |
| 7 | Fault interface hardening | `inject()` on already-active target → 409; zero-pod target → trivial success; partial injection failure → all-or-nothing auto-cleanup; `clear()` on fault-free target → no-op success; pod-restart-in-place → explicitly out of scope | ARCHITECTURE-SPINE.md (AD-18 updated, Deferred section); epics.md (Stories 6.1, 6.2) |
| 8 | NATS delivery guarantee | JetStream, at-least-once; durable consumer; ack-after-persist; idempotent insert on `orders` | ARCHITECTURE-SPINE.md (AD-19 updated, Stack table note); epics.md (Story 2.1) |

Plus: docs/04-open-decisions.md B2 status updated from "partially decided" to fully decided (schema now fixed by AD-22); B4 status updated to close out the two examples it had left open (scale-to-0, fault-stacking), now resolved by Decisions 3 and 7.

## 5. Implementation Handoff

- **Scope classification: Minor.** All changes are documentation/specification updates to not-yet-implemented capabilities. No code exists to migrate or refactor.
- **Route to:** Developer agent (`bmad-build`), directly — the updated ARCHITECTURE-SPINE.md and epics.md are now the build contract; no PO/DEV backlog reorganization or PM/Architect escalation needed.
- **Success criteria:** Build proceeds against the updated artifacts; no further "is this decided?" questions should arise for the 8 areas covered here during Epics 1–6.

## Not addressed in this pass (flagged for a future session, not silently dropped)

These review findings were out of scope for the 8 decisions agreed at the start of this session:

- AD-10's ambiguity between "one chart" and Epic 1's "minimal chart" vs Epic 2's "full chart" (adversarial finding #4)
- Missing acceptance criterion for AD-3's inter-service (frontend→catalog/checkout) connection recycling under scale — only the workload-generator→frontend leg is tested (Story 5.3) (adversarial finding #5)
- Structure lens's redundancy findings in epics.md (duplicated epic-description paragraphs, restated AD text) — cosmetic, no build-blocking effect
- Prose lens's copy-editing findings (punctuation consistency, hyphenation, "vs"/"vs." consistency)
