---
title: 'Tear down the full topology (Story 2.3)'
type: 'feature'
created: '2026-09-17'
status: 'done'
route: 'oneshot'
review_loop_iteration: 0
context: []
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** Story 2.1 grew the topology to four domain services plus both Postgres instances, Redis, and NATS (with PVCs); `teardown()` (Story 1.4) has only ever been exercised against Epic 1's minimal skeleton (`control-plane` + `frontend`, no datastore PVCs beyond `install()`'s own placeholder). Nothing yet proves `teardown()`'s whole-namespace-deletion approach actually covers the full topology's additional resource types, including their PVCs, per epics.md's Story 2.3 AC ("all domain service pods, both Postgres instances, Redis, and NATS terminate and their PVCs are removed").

**Approach:** No production code change: `TeardownWith` (`k8sclient/teardown.go`, unchanged since Story 1.4) deletes the `cloudbench` namespace by name — a cascade that removes every namespaced object inside it (Deployments, StatefulSets, PersistentVolumeClaims, Secrets, Services, the lifecycle lock Lease) regardless of how many services the currently-deployed chart happens to render. It never enumerates resources by type, so it is chart-content-agnostic and already covers Story 2.1's additions "for free." Confirmed via investigation: the chart (`deploy/helm/cloudbench-benchmark/`) defines no cluster-scoped resources (no ClusterRole/ClusterRoleBinding/StorageClass/PersistentVolume) and no custom PVC reclaim-policy overrides that would let anything escape the namespace-delete cascade — a repo-wide grep for `ClusterRole`, `StorageClass`, `PersistentVolume`, `reclaimPolicy`, and `storageClassName` across the chart found none. The second-call-returns-404 AC is likewise unaffected: the existing gate (`namespaceExists`) checks the namespace, not any specific resource, so it behaves identically regardless of topology size.

This story's actual deliverable is a regression guard proving that claim stays true as the chart grows: a chart-render test asserting every template in the chart is namespace-scoped (uses `.Release.Namespace` or omits `namespace:` to inherit it — never a hardcoded or different namespace) and that the chart still defines no cluster-scoped resource kinds. Plus a manual verification pass against a real `kind` cluster with the actual full topology deployed, confirming via `kubectl` that all pods, both Postgres StatefulSets, Redis, NATS, and their PVCs are gone after `teardown()`, and that a second `teardown()` call returns the 404 envelope rather than crashing.

**If investigation during implementation finds a real gap** (a resource that does escape the namespace, or a Story 2.1/2.2 change that broke the existing 404 gate), stop and replan per this route's own escape hatch — do not force a no-code-change conclusion that isn't actually true.

</frozen-after-approval>

## Implementation Notes

- No changes to `teardown.go`, `lock.go`, or any other production Go source — the Intent's investigation held up under implementation: `TeardownWith` genuinely needs no changes for the full topology.
- Added `TestLoadEmbeddedChart_AllResourcesAreNamespaceScoped` (`Benchmark/internal/controlplane/k8sclient/chart_test.go`): renders the full chart and asserts every non-empty rendered manifest is either namespace-less (inherits `.Release.Namespace`) or explicitly namespaced to `cloudbench`. Per review (found by `bmad-build`'s blind-hunter), a denylist of unwanted cluster-scoped kinds would silently miss a future kind not on the list (e.g. `PriorityClass`, `CustomResourceDefinition`); switched to an allowlist of the kinds this chart actually renders today (`Deployment`, `Secret`, `Service`, `StatefulSet`, confirmed via `grep -h '^kind:'` across every template), so any future kind — cluster-scoped or not — fails loudly instead of silently passing.
- Manual cluster verification (deploy the full topology, run `teardown()`, confirm via `kubectl` that all pods/StatefulSets/PVCs are gone and a second `teardown()` call 404s) was not performed — no cluster access in this environment. Story 2.1's own spec has the same kind of unresolved manual check pending (deploy the full topology against a `kind` cluster) — bundle this story's check with that one. Story 2.2 ("Scale a domain service") also has an equivalent pending manual check, but its spec lives on the not-yet-merged `scale-domain-service` branch, not on this one — `sprint-status.yaml` here still shows it as `backlog` until that branch merges.
- `go build ./...`, `go vet ./...`, `go test ./... -count=1`, and `gofmt -l .` all pass.

## Review Triage Log

- **Frontmatter `created` used MM-DD-YYYY (`'09-17-2026'`) instead of this repo's ISO convention** (every prior spec uses `'YYYY-MM-DD'`) — verdict: **low**. Confirmed by checking spec-1-1/1-4/2-1. Fixed.
- **Title dropped the `(Story 2.3)` suffix** every sibling spec's title carries — verdict: **low**. Confirmed by checking spec-1-1/1-4/2-1's titles. Fixed.
- **Implementation Notes wrongly attributed the shared pending-manual-check note to "Story 2.2"** — verdict: **medium**: `sprint-status.yaml` on this branch shows `2-2-scale-a-domain-service: backlog` with no visible spec, so the reference was ungrounded from this branch's own artifacts (Story 2.2 is real and done, just on an unmerged branch this reader can't see). Fixed: now references Story 2.1's genuinely-visible pending manual check, plus an explicit note about Story 2.2's branch situation.
- **`clusterScopedKinds` was a denylist of known-cluster-scoped kinds**, so a future kind not on the list (`PriorityClass`, `CustomResourceDefinition`, ...) would silently pass the regression guard even though it would break `teardown()`'s namespace-cascade guarantee — verdict: **medium**: undermines the exact invariant this test exists to protect, for currently-unknown future kinds. Fixed: switched to `namespacedResourceKinds`, an allowlist of the kinds this chart renders today (`Deployment`/`StatefulSet`/`Service`/`Secret`), so anything unexpected fails loudly regardless of whether it's cluster-scoped.
- **The new test only decodes the first YAML document per file** (`yaml.Unmarshal` on a potentially multi-document string) — verdict: **low**, and not currently reachable (confirmed via `grep -c '^---'` that no template renders more than one document). Routed: **defer** rather than patched now — the fix (a proper multi-document decoder) is more than a simple correction for a gap nothing in this chart triggers today. Logged to `deferred-work.md`.
- **`sprint-status.yaml` moved 2-3 to `in-progress` while 2-2 still shows `backlog`, with no explanation** of why the next story was skipped — verdict: **low**: real risk of a future reader mistaking this for an error rather than the unmerged-branch situation it actually is. Fixed: added an inline comment.
