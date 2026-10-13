---
title: 'Per-pod scrape discovery and per-pod rates'
type: 'feature'
created: '2026-10-13'
status: 'done'
route: 'dispatch'
baseline_commit: '876b9d3306bdad4b70a2b9162dc41d42747b478b'
review_loop_iteration: 0
context:
  - '{project-root}/_bmad-output/specs/spec-autoscaler-readiness/SPEC.md'
  - '{project-root}/_bmad-output/planning-artifacts/architecture/architecture-CloudBench-2026-09-15/ARCHITECTURE-SPINE.md'
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** Prometheus scrapes one static ClusterIP target per service, so each scrape reads whichever single pod answers and Metrics under-reads any service above one replica (commit 1137163). Per-pod rates are not available at all, which blocks the scale-out delay tool, the warm-up dial's verification and Story 3's allowlist check.

**Approach:** Replace the four static scrape targets with Kubernetes pod discovery so every domain pod is scraped on its own with a `pod` label, keeping job names, metric names and the 10s window. `metricsquery` keeps its summed queries, which become correct without change, and gains a per-pod rate read.

## Boundaries & Constraints

**Always:** AD-4 metric names and semantics, AD-15 units and the 10s window, `get_metrics` and its response shape, and the 5s scrape interval stay unchanged. Job names stay `frontend|catalog|checkout|orders` so `up{job=~...}` still reads 1 per pod. RBAC stays namespace-scoped (a `Role`, no `ClusterRole`). Run `go build`, `go vet`, `gofmt -l .` and `go test ./...` from `Benchmark/`.

**Never:** No change to the Standard, Locked Definition or the five interfaces. No series allowlist, retention or limits here (Story 3). No new HTTP endpoint or API change: per-pod rates are exposed only as a Go method on `metricsquery.Client` (decision, 2026-10-13: option A), with operators reading the `pod` label in Prometheus. No hard-coded tolerance in the live check.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| Scaled service | `frontend` at 3 replicas under known load | summed served rate matches the generator's achieved rate; 3 `pod` series | N/A |
| Per-pod read | `service` with pods A,B | one rate per pod name, sorted by pod | N/A |
| Pod added or removed | scale 3 to 2 | removed pod's series stops; sum reflects 2 pods | stale series ignored |
| No samples yet | pod just started | zero for that pod (AD-4 cold-start rule) | no error |
| Prometheus unreachable | query fails | error propagates as in `Metrics` | wrapped error |

</frozen-after-approval>

## Code Map

- `Benchmark/deploy/helm/cloudbench-benchmark/templates/prometheus-config.yaml` -- four `static_configs` jobs to replace with `kubernetes_sd_configs` (role `pod`, this namespace only); scrape_interval 5s stays.
- `Benchmark/deploy/helm/cloudbench-benchmark/templates/prometheus-deployment.yaml` -- has no `serviceAccountName`; add one.
- `Benchmark/deploy/helm/cloudbench-benchmark/templates/control-plane-serve-role.yaml`, `control-plane-serve-rolebinding.yaml`, `control-plane-serviceaccount.yaml` -- pattern to copy for a `prometheus` ServiceAccount, `Role` and `RoleBinding`.
- Domain Deployments (`frontend|catalog|checkout|orders-deployment.yaml`) -- pods carry `app.kubernetes.io/name: <service>` and a container port named `http`; use both to select targets.
- `Benchmark/internal/controlplane/metricsquery/metricsquery.go` -- all queries already `sum(...)` across series; add a per-pod query next to `offeredRateQuery`/`servedThroughputQuery`.
- `Benchmark/internal/controlplane/k8sclient/chart_test.go` -- `TestLoadEmbeddedChart_PrometheusScrapeConfig` (rewrite for pod discovery), `..._AllResourcesAreNamespaceScoped`, `..._ControlPlaneServeRBACWiring` (RBAC test pattern), file lists at lines ~108 and ~155.

## Tasks & Acceptance

**Execution:**
- [x] `templates/prometheus-serviceaccount.yaml`, `prometheus-role.yaml`, `prometheus-rolebinding.yaml` -- new -- Role grants `get,list,watch` on `pods` in the release namespace only.
- [x] `templates/prometheus-deployment.yaml` -- set `serviceAccountName: prometheus` -- discovery needs the grant.
- [x] `templates/prometheus-config.yaml` -- one job per service using `kubernetes_sd_configs` role `pod`, keeping pods whose `app.kubernetes.io/name` equals the service, container port name `http`, phase `Running`; relabel `pod` from the pod name; update the file comment.
- [x] `internal/controlplane/metricsquery/metricsquery.go` -- add a per-pod served/offered rate read (`sum by (pod)`, 10s window) returning pod-to-rate maps -- per-pod visibility.
- [x] `metricsquery_test.go`, `chart_test.go` -- unit tests for the per-pod query and the new chart shape, RBAC scoping and ServiceAccount wiring.

**Acceptance Criteria:**
- Given the chart is rendered, when inspected, then Prometheus has a `Role` limited to pods in its own namespace and no static targets remain.
- Given a service at 3 replicas, when the generator runs at a known rate, then the summed served rate is within the live baseline's tolerance of the achieved rate and 3 `pod` series exist per service.
- Given any `get_metrics` call, when compared before and after, then its fields and units are unchanged.

## Implementation Notes

## Spec Change Log

## Review Triage Log

Reviewers: Blind Hunter, Edge Case Hunter, Verification Gap (3 subagents).

| Finding | Verdict | Route / evidence |
|---|---|---|
| Keep rules not tied to Deployment label and `http` port name | medium | patched: `TestLoadEmbeddedChart_PrometheusKeepRulesMatchDeployments` |
| Matrix row "no samples yet: zero for that pod" not met (pod absent) | medium | patched: `PodRates` zero-fills both maps |
| Offered and served queried at different instants | low | patched: shared `ts` |
| Duplicate keep rules hidden by map in chart test | low | patched: keep-rule count asserted |
| Call-order dependence in `NoSamplesAndBadValues` test | low | patched: dispatch on query text |
| Stacked parentheses in deployment comment | low | patched |
| Metric `pod` label collision (`exported_pod`) | false | no `pod` label emitted anywhere in `internal/` |
| Port name or label missing in Deployments | false | all four name port `http` and carry the label (now also tested) |
| Stale docs describing static targets | false | grep of ARCHITECTURE.md and README.md found none |
| Non-Vector result or warnings silently tolerated | low | skipped: same behaviour as existing `scalarQuery` |
| Shared timeout across both queries | low | skipped: mirrors `Metrics` |
| Terminating pods still scraped | low | accepted: documented Running-not-Ready design; 10s window ages out |
| SA namespace not asserted | low | skipped |
| Live-cluster acceptance (3 replicas, 3 pod series) | resolved | ran on kind after teardown and clean redeploy (2026-10-13): `up` = 1 for all 3 frontend pods, 3 `pod` series, summed served rate averaged 60.0 req/s over 20 samples (100s) against the generator's achieved 59.97 req/s; single 10s samples scatter 48-83 (bursty pacing), so use a mean. A first in-place `lifecycle deploy` upgrade failed on server-side-apply field-manager conflicts with the pre-existing release (unrelated to this chart change) |
| `cmd/control-plane` test fails | n/a | pre-existing, identical with changes stashed |

## Design Notes

Pods in phase `Running` are scraped whether or not they are Ready, so Story 5 can see a pod's series from the moment its containers start; the Service still routes only to Ready pods, so a not-Ready pod simply reports a zero rate. The `service` label is set by `metricsmw` inside the application, not by Prometheus, so adding a `pod` label never changes the existing `sum(...{service=...})` queries.

## Verification

**Commands:**
- `cd Benchmark && go build ./... && go vet ./... && gofmt -l . && go test ./...` -- expected: all pass, `gofmt -l` prints nothing.

**Manual checks (if no CLI):**
- On a kind cluster: `helm upgrade --install`, scale `frontend` to 3, run the generator at a known rate, and compare the summed served rate and per-pod series in Prometheus with the generator's achieved rate. No live cluster is available in every session; record if skipped.
