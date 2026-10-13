---
title: 'CPU requests and limits on domain Deployments'
type: 'feature'
created: '2026-10-13'
status: 'done'
route: 'dispatch'
baseline_commit: '2d7aa9da6acb9dea082a3bc9340f663b644fe338'
review_loop_iteration: 0
context:
  - '{project-root}/_bmad-output/specs/spec-autoscaler-readiness/SPEC.md'
  - '{project-root}/_bmad-output/planning-artifacts/architecture/architecture-CloudBench-2026-09-15/ARCHITECTURE-SPINE.md'
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** The `frontend`, `catalog`, `checkout` and `orders` Deployments set no `resources`, so a CPU-utilisation HPA reports `<unknown>` (utilisation is a percentage of the request) and no CPU baseline autoscaler can run.

**Approach:** Add Helm-valued CPU and memory requests and limits to the four Deployments. Defaults reproduce the figures already declared in `metadata.yaml` (250m CPU; 128 MiB for `frontend` and `checkout`, 256 MiB for `catalog` and `orders`) as a visible default, to be replaced by measured values after the first capacity run (decision, 2026-10-12).

## Boundaries & Constraints

**Always:** `replicas` stays omitted on all four Deployments (Story 2.2: `scale()` owns it). Each service's resources are read from its own values block (`frontend.resources`, etc.) so values can differ per service. Request and limit are separate values, both defaulting to the `metadata.yaml` figure (decision, 2026-10-13: request equals limit by default; either can be changed independently). Run `go build`, `go vet`, `gofmt -l .` and `go test ./...` from `Benchmark/`.

**Never:** No change to `metadata.yaml`, the Metadata interface, the Standard or any Go service code. No resources on datastores, Prometheus, the control plane or metrics-server (Story 3 covers Prometheus). No HPA shipped in the chart. No invented figures: nothing but the `metadata.yaml` values as defaults.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| Default render | no overrides | each Deployment has `requests` and `limits` cpu `250m`; memory 128Mi (frontend, checkout) / 256Mi (catalog, orders) | N/A |
| Override | `--set catalog.resources.limits.cpu=500m` | only catalog's CPU limit changes | N/A |
| HPA on frontend | temporary HPA, CPU target 50% | `kubectl get hpa` shows a numeric utilisation, not `<unknown>` | N/A |
| Helm upgrade | chart upgraded on a running release | replica count set by `scale()` is preserved | N/A |

</frozen-after-approval>

## Code Map

- `Benchmark/deploy/helm/cloudbench-benchmark/values.yaml` -- add a `resources` block (`requests`, `limits`, each `cpu` and `memory`) under `frontend`, `catalog`, `checkout`, `orders`, with a comment naming `metadata.yaml` as the source and "replace after the first capacity run".
- `Benchmark/deploy/helm/cloudbench-benchmark/templates/{frontend,catalog,checkout,orders}-deployment.yaml` -- add `resources:` to the container, rendered with `toYaml` from the service's own values block.
- `Benchmark/deploy/helm/cloudbench-benchmark/files/metadata.yaml` -- read-only reference for the default figures.
- `Benchmark/internal/controlplane/k8sclient/chart_test.go` -- `TestLoadEmbeddedChart_DomainServiceDeploymentsOmitReplicas` (~525) is the pattern for per-Deployment checks; `TestLoadEmbeddedChart_MetadataConfigMap` (~715) already parses the embedded metadata.

## Tasks & Acceptance

**Execution:**
- [x] `values.yaml` -- add per-service `resources` defaults -- visible, overridable figures from `metadata.yaml`.
- [x] Four `*-deployment.yaml` templates -- render `resources` on the container -- enables CPU utilisation.
- [x] `chart_test.go` -- tests: each Deployment renders requests and limits for cpu and memory; a values override changes only the targeted service; `replicas` still omitted (existing test must still pass); default CPU and memory equal `metadata.yaml`'s `resources` for the same service, so the two cannot drift silently.
- [x] Live check on a kind cluster: install the chart, create a temporary HPA on `frontend` (CPU target), run the generator briefly, confirm utilisation is numeric; then delete the HPA. Record the result in Implementation Notes.

**Acceptance Criteria:**
- Given the chart is rendered with defaults, when the four Deployments are inspected, then each container has CPU and memory requests and limits equal to its `metadata.yaml` figures and no `replicas` field.
- Given a values override for one service's resources, when rendered, then only that service changes.
- Given a live cluster with an HPA on `frontend` targeting CPU utilisation, when the service is under load, then the HPA reports a utilisation value.

## Implementation Notes

Live check (kind-cloudbench, 2026-10-13), full: the first attempt could not upgrade the old release (server-side-apply conflicts with field manager `cp` on Secrets and StatefulSets), so the release was torn down and reinstalled from the chart (`lifecycle teardown`, `install`, `deploy`; images reused, the fault-daemon image rebuild failed on `apt-get`, unrelated). Rendered resources on all four Deployments matched the defaults. `lifecycle scale frontend 2` then `lifecycle deploy` (upgrade) kept replicas at 2. A temporary HPA (CPU 50%, min=max=2) on `frontend` reported `<unknown>` while pods were fresh, then 18% under a 200 req/s profile-runner hold (achieved 199.5), matching `kubectl top` (about 48m of a 250m request). HPA deleted, `frontend` scaled back to 1.

## Spec Change Log

## Review Triage Log

Reviewers: Blind Hunter, Edge Case Hunter, Verification Gap (3 subagents).

| Finding | Verdict | Route / evidence |
|---|---|---|
| Override test only touched catalog; a frontend/checkout/orders template reading another block passes (identical defaults) | medium | patched: override test loops all four services with distinct request/limit values |
| Override test unchecked type assertions | low | patched: checked, fails with a message |
| Rendered map accepts extra keys | low | patched: `len(got) != 2` assertion |
| Live check ran at idle and not against the chart (deploy conflicts) | low | accepted, recorded in Implementation Notes; conflicts were on Secrets and StatefulSets only, no Deployment resources listed, so independent of this change |
| Helm-upgrade row (replicas preserved) not exercised live | low | accepted: `OmitReplicas` test guards the template; live upgrade blocked by pre-existing `cp` conflicts |
| `resources: null` / partial override (request above limit) | false | no guard needed: an invalid override is rejected loudly by the API server at deploy time |
| Numeric quantity unmarshal / Quantity compare / hard-coded 4 | false | defaults are quoted strings; count mirrors the four-service spec |
| Defaults duplicated in values.yaml and metadata.yaml | low | by decision (2026-10-12); drift pinned by `DomainServiceResourcesMatchMetadata` |
| Request equals limit gives throttling at the limit | low | by decision (2026-10-13); both independently overridable, noted in values.yaml comment |
| README does not mention `<svc>.resources` | low | rejected: values.yaml comment documents the knob; README does not list other values |
| `docs/06-concept-map.md` untracked | false | unrelated, pre-existing |
