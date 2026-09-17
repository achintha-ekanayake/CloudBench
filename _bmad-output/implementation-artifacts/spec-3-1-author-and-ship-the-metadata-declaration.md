---
title: 'Author and ship the Metadata declaration (Story 3.1)'
type: 'feature'
created: '2026-09-17'
status: 'done'
route: 'oneshot'
review_loop_iteration: 0
context: []
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** The benchmark has no declared ground truth for its own topology — an operator (and, eventually, the future Evaluator) has no static description of what services exist, how they depend on each other, and what SLO/resource envelope each one is supposed to meet, to compare against Epic 4's *measured* Metrics later. Nothing in the chart today ships this declaration.

**Approach:** Author the Metadata content as a static YAML file in-repo, exactly matching AD-12's schema and its worked example (`ARCHITECTURE-SPINE.md`, AD-12 — a flat `services` list: the four domain services each with `slo`/`resources`, the four datastores each `kind: datastore`; a flat `dependencies` list of `{from, to, kind}` edges), and ship it as a literal-named Kubernetes ConfigMap via the existing Helm chart (`deploy/helm/cloudbench-benchmark/`), using Helm's `.Files.Get` so the ConfigMap's `data` is the file's content verbatim — never re-derived or re-typed through `values.yaml` templating, keeping it genuinely "static" per AD-12's own wording. No Go code in this story: reading/serving this Metadata is Story 3.2, and startup validation is Story 3.3 — this story only needs the declaration to exist, correctly, in the cluster once the chart is installed. Add a chart-render test (mirroring the project's existing `chart_test.go` pattern) that renders the ConfigMap, parses its embedded YAML, and checks the epic's own acceptance criterion mechanically: every `dependencies[].to`/`.from` resolves to a `services[].name` that's actually declared.

**If investigation during implementation finds a real gap** (AD-12's schema doesn't actually cover something epics.md's AC needs, or the exact numeric SLO/resource values in AD-12's example turn out to be placeholders rather than the values to ship), stop and replan per this route's own escape hatch rather than inventing an answer.

</frozen-after-approval>

## Implementation Notes

- `Benchmark/deploy/helm/cloudbench-benchmark/files/metadata.yaml` -- new; AD-12's worked example content, copied verbatim (services + dependencies, exact SLO/resource values). Investigation confirmed no other source contradicts these numbers, and AD-12 presents them as the schema's own concrete example rather than a placeholder, so they were treated as the values to ship, per the Intent's own escape-hatch guidance.
- `Benchmark/deploy/helm/cloudbench-benchmark/templates/metadata-configmap.yaml` -- new; a literal-named (`cloudbench-metadata`, AD-20) ConfigMap whose `data["metadata.yaml"]` is `{{ .Files.Get "files/metadata.yaml" | indent 4 }}` -- the file's content verbatim, not re-derived through `values.yaml`, keeping it genuinely "static" per AD-12's wording.
- `Benchmark/internal/controlplane/k8sclient/chart_test.go` -- added `TestLoadEmbeddedChart_MetadataConfigMap`: renders the chart, parses the ConfigMap's embedded YAML, and mechanically checks epics.md's own AC ("its dependency topology references only services present in its own service list") plus the services list's shape (all 4 domain services carry `slo`/`resources` and no `kind`; all 4 datastores carry `kind: datastore` and neither `slo` nor `resources`; no duplicate names).
- Also added `ConfigMap` to `namespacedResourceKinds` (Story 2.3's `TestLoadEmbeddedChart_AllResourcesAreNamespaceScoped` allowlist) -- that test's own design (fail loudly on any kind not on the list) caught the new ConfigMap immediately, exactly as intended.
- No Go production code beyond the chart -- reading/serving Metadata is Story 3.2, validating it at startup is Story 3.3.
- `go build ./...`, `go vet ./...`, `go test ./... -count=1`, and `gofmt -l .` all pass.

## Review Triage Log

- **`TestLoadEmbeddedChart_RendersWithoutError`'s `wantFiles` table wasn't extended for `metadata-configmap.yaml`**, unlike every prior template addition — verdict: **low**. Confirmed real. Fixed: added to `wantFiles`.
- **`TestLoadEmbeddedChart_MetadataConfigMap` only checked shape, never the actual numeric SLO/resource values against AD-12's worked example** — verdict: **medium**: a later edit swapping two services' numbers would pass silently. Confirmed real. Fixed: added exact-value assertions for `latency_p99_ms`/`error_rate_max`/`cpu_millicores`/`memory_mib` per domain service.
- **Spec/sprint-status showed `in-progress` while the story was fully implemented** — verdict: **false**. The review ran before this Finalize Spec step; both transition to their correct final values (`done` here, `review` in sprint-status) as part of this same run, not left stale.
- **Branch `metadata-declaration` dropped the repo's established `feature/` prefix** (`feature/deploy-minimal-benchmark`, `feature/teardown-benchmark`, etc.) — verdict: **low**. Confirmed real, and also true of my prior two branches this session (`scale-domain-service`, `teardown-full-topology`), already merged so left as-is. Fixed for this branch: renamed to `feature/metadata-declaration`.
- **`ARCHITECTURE-SPINE.md`'s CAP-1 traceability row still names the old `deploy/helm/metadata.yaml` path** — verdict: **low**. Confirmed stale. Fixed: updated to name both actual files.
- **`metadata-configmap.yaml` carries `app.kubernetes.io/part-of`, but every other chart resource that isn't a Deployment/StatefulSet (the two Secrets, every Service) carries only `app.kubernetes.io/name`** — verdict: **low**. Confirmed via direct grep across every Service/Secret template. Fixed: removed `part-of` to match the established non-workload-resource pattern.
- **`files/metadata.yaml` shipped with no comment identifying AD-12** — an operator running `kubectl get configmap cloudbench-metadata -o yaml` would see raw YAML with no pointer back to the schema it must satisfy — verdict: **low**. Confirmed real. Fixed: added a header comment (ships into the ConfigMap verbatim via `.Files.Get`, so it's visible from `kubectl` too, not just the chart source).

**`bmad-review` pass — adversarial + edge-case-hunter + verification-gap:**

- **`.Files.Get "files/metadata.yaml"` had no `required` guard** (edge-case-hunter) — verdict: **low**. Confirmed: Helm's `.Files.Get` returns an empty string, not an error, on a wrong path. Fixed: wrapped in `required`.
- **Dependency edges were checked for validity (resolution, kind enum) but never against AD-12's exact 6-edge list** (adversarial) — verdict: **medium**: a dropped/flipped/duplicated edge would pass every existing check. Confirmed real. Fixed: added an exact-match assertion against AD-12's worked example, mirroring the services list's value pinning.
- **The ConfigMap-name assertion cited AD-20**, but AD-20's own text scopes itself to "the Helm chart's Service templates" only, never ConfigMaps (adversarial) — verdict: **low**. Confirmed by reading AD-20 directly. Fixed: cite AD-12 instead.
- **No check that the ConfigMap's `data` has exactly one key** (adversarial) — verdict: **low**. Confirmed real. Fixed: added a `len(cm.Data) != 1` check.
- **The `name`-only label convention isn't documented anywhere**, inferred from four resources (adversarial) — verdict: **low**. Fixed: added a one-line comment to the template explaining the convention.
- **Story 3.2/3.3's future parser must tolerate the comment header now shipped into the ConfigMap's payload**, unproven since no such parser exists yet (adversarial) — verdict: **low**, forward-looking. Recorded in `epic-3-context.md`'s Cross-Story Dependencies.
- **`kind` vs. endpoint node-type isn't cross-validated, and `kind: ""` is ambiguous** (adversarial) — verdict: **low**, correctly out of this story's scope: epics.md's Story 3.1 AC is referential integrity only; this is exactly Story 3.3's ("reject malformed Metadata") job. Recorded as a handoff note in both `chart_test.go` and `epic-3-context.md` rather than expanded here.
- **Three independently hand-maintained copies of the same schema data** (spine doc, shipped file, test) with no sync-check (adversarial) — verdict: **low**, real but the proper fix (a doc-parsing sync-check) is more than a quick patch. Deferred, not fixed.
- **Stale `deploy/helm/metadata.yaml` reference in `reviews/review-adversarial.md`** (adversarial) — verdict: **false**. That's a frozen historical review record, not living documentation; it's expected to reflect what was true when it was written, not stay in sync.
- **No live-cluster/admission-path verification, only template rendering** (adversarial) — verdict: **low**, matches every prior story's precedent (manual cluster check always deferred to Achintha). Not newly actionable here.
