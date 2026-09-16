# Rubric Walk — ARCHITECTURE-SPINE.md (CloudBench Reference Benchmark)

Reviewer: rubric walker (checklist-driven pass)
Target: `architecture/architecture-CloudBench-2026-09-15/ARCHITECTURE-SPINE.md`
Cross-checked against: `specs/spec-reference-benchmark/SPEC.md`, `.memlog.md`

Overall: the spine is well-formed, terse, and its 16 ADs correctly resolve all six of SPEC.md's Open Questions (Q1–Q6) with matching, traceable decisions in the memlog. However, two capability-relevant mechanism gaps and a handful of operational-envelope silences leave real divergence risk on the table, plus some rationale bloat and non-pinned dependencies that undercut the document's own anti-divergence purpose.

---

## High-severity findings

### H1 — AD-5's stated mechanism (tc/netem) cannot implement 2 of AD-14's 4 fault types

AD-5 ("Fault mechanism") is the single AD that binds CAP-5 and is supposed to fix *how* fault injection is implemented. Its Rule says: "Fault.inject/clear/status are implemented via tc/netem applied to a target pod's network namespace... (or an equivalent per-node helper)."

AD-14 then defines the accepted `fault_type` taxonomy as `latency`, `abort`, `packet-loss`, `cpu-stress`.

- `latency` and `packet-loss` are genuinely tc/netem primitives — fine.
- `cpu-stress` ("CPU contention on the target") is **not a network-namespace/tc-netem concept at all** — it requires a CPU-stress tool (e.g. `stress-ng`) or a cgroup/resource-limit manipulation, neither of which AD-5 names.
- `abort` ("drop/reset connections to the target") is also questionable under pure tc/netem: netem gives you delay/loss/duplication/corruption/reorder, not a TCP RST. Reset-on-drop is typically an iptables/nftables job (`--reject-with tcp-reset`), not tc/netem.

AD-5's parenthetical "(or an equivalent per-node helper)" is doing unstated, load-bearing work for at least `cpu-stress` and possibly `abort`, without naming what that helper is. Two independently-built stories for `inject(cpu-stress)` could reasonably pick completely different mechanisms (stress-ng sidecar? cgroup `cpu.max` patch via client-go? a busy-loop container?) with different failure modes, different `clear()` semantics, and different privilege requirements — exactly the divergence an AD's Rule is supposed to foreclose. This is a real gap, not a nitpick: the mechanism AD does not actually cover its own taxonomy AD.

**Recommendation:** either narrow AD-14's taxonomy to what tc/netem-family tooling can do, or split AD-5 into per-mechanism sub-rules (network-namespace tc/netem for latency/packet-loss/abort; a named CPU-stress tool/technique for cpu-stress).

### H2 — CAP-2's `get_resource_usage` (CPU/memory/replica count) has no defined data path

SPEC.md's CAP-2 success criterion requires `get_resource_usage` to return CPU, memory, and replica count per service. AD-4 states: "The control-plane's Metrics port reads only from Prometheus, never by calling a domain service directly." The Capability → Architecture Map assigns CAP-2 to `internal/controlplane/metricsquery` (described in the Structural Seed as "Prometheus query adapter") plus `internal/metricsmw` (described as emitting only the RED/offered/served application-level counters).

Nothing in the spine establishes how cluster-level resource metrics (CPU, memory, replica count) get into Prometheus in the first place — that normally requires `kube-state-metrics` and/or `metrics-server`/cAdvisor scraping, none of which appear anywhere in the Stack table, the Structural Seed, or the Deferred list. `metricsmw` (AD-4) is explicitly an application-metrics middleware; it cannot report a pod's CPU/memory/replica count. So either:

- the Metrics port needs a second adapter (client-go/K8s API, or metrics-server client) that isn't in the seed and isn't excepted from AD-4's "reads only from Prometheus" rule, or
- Prometheus needs a scrape target for infra metrics that isn't named anywhere.

This is silent, not deferred, and it sits directly on a stated SPEC success criterion — a real risk that two builders (one building the metrics handler, one building the Helm chart) diverge on where replica-count/CPU/memory data actually comes from.

---

## Moderate-severity findings

### M1 — Container image build/registry/tagging strategy is entirely unaddressed

AD-10's Helm chart packages "the control-plane, all four domain services, both Postgres instances, Redis, and NATS." Postgres/Redis/NATS are off-the-shelf images, but the control-plane + 4 domain services are five custom Go binaries that need Dockerfiles, a build process, an image naming/tagging convention, and a registry. None of this appears in the Stack table, Structural Seed, or Deferred section — it isn't decided, and it isn't explicitly deferred either, it's just silent. This is a classic cross-story divergence point: the "helm chart" story and the "control-plane binary" story need to agree on image repo names and tags before the chart can reference the binaries it packages. It also interacts with H1: the privileged debug container AD-5 relies on for tc/netem needs a specific base image (netem/tc tooling available) that is likewise never named.

### M2 — Capability → Architecture Map is internally inconsistent about AD-1

AD-1's Rule explicitly names Prometheus's query API and tc/netem (alongside the Kubernetes API and Helm) as calls reserved to the control-plane binary. Yet the Capability → Architecture Map lists AD-1 as governing only CAP-4 (Lifecycle) — not CAP-2 (Metrics, which uses the Prometheus query API) or CAP-5 (Fault, which uses tc/netem), even though AD-1's own text names exactly those two capabilities' external systems. The map should either list AD-1 against CAP-2/CAP-4/CAP-5 consistently, or explain why CAP-4 is called out specially.

### M3 — Two Stack entries break the document's own "pin everything" convention

Every other Stack row pins an exact version (Go 1.27.1, Helm v4.3.0, client_golang v1.24.1, Postgres 18.6, NATS server 2.14.6, etc.) — but:

- `github.com/nats-io/nats.go` is listed as "latest tag at build time"
- `github.com/jackc/pgx/v5` is listed as "latest v5 (requires Go 1.25+, PostgreSQL 14+)"

A spine's job is to stop independently-built units from diverging; an unpinned library version does the opposite — two builds of the same story done weeks apart can pull different client library versions with different APIs/behavior. This should either be pinned like everything else, or the spine should explicitly say why these two are intentionally left floating (and accept the reproducibility risk as a stated tradeoff, not a silent one).

---

## Minor findings

### m1 — Secrets management for the Helm-chart/`install()` split is unaddressed

AD-10 says `install()` "idempotently prepares the cluster via client-go directly (namespace, secrets, PVCs, any prerequisite the chart's templates assume)" but never says how secrets (e.g. the two Postgres instances' credentials) are generated or sourced (chart-generated random secret? fixed dev credentials? external secret store?). Low risk since this is single-binary-implemented, but it's a real "how do install() and the chart's templates agree on secret names/keys" divergence point between the `k8sclient` code and the Helm chart templates.

### m2 — No readiness/liveness probe convention, despite direct relevance to AD-3's own concern

AD-3 exists specifically because scale events can corrupt measurements if traffic reaches not-yet-ready pods. Whether domain services expose Kubernetes readiness probes (and whether the chart wires them) directly affects whether Kubernetes routes traffic to a pod before it's actually serving — the same failure category AD-3 is trying to close off from a different angle (connection stickiness). This dimension is left completely silent.

### m3 — Rationale bloat in AD Prevents clauses (belongs in memlog, not spine)

- AD-3: "Confirmed this affects gRPC identically (single multiplexed HTTP/2 connection) unless client-side LB is configured, so it is not a transport-specific problem AD-2 could dodge." — this is investigation rationale (already recorded near-verbatim in `.memlog.md`'s AD-2b entry), not an invariant. The spine only needs the Rule and a one-line Prevents; the "confirmed... so it is not a transport-specific problem" clause is decoration.
- AD-10: "avoids building new work against Helm v3, which is maintenance-only (bug fixes ended 2026-07, security fixes end 2026-11)." — the specific EOL dates are historical justification, not a build-time invariant; "Helm v3 is EOL" would suffice, with dates left in the memlog (which already has them, near-verbatim, in the AD-9 amendment entry).

---

## Nitpicks

### n1 — "Redis | 8.10-compatible" doesn't actually pin a server version

Every other datastore/runtime row (Postgres 18.6, NATS 2.14.6) pins an exact deployed version. "8.10-compatible" reads as a client-library compatibility target, not a commitment to deploy a specific Redis (or Redis-fork) version. Worth the version-verification reviewer's attention — it's also the kind of version number worth double-checking given Redis's post-license-change fork landscape (Redis Ltd vs. Valkey etc.).

### n2 — External access path to the control-plane's HTTP API is unstated

The Structural Seed diagram shows `Researcher/script --HTTP--> CPBin` but never says how that HTTP traffic reaches a pod inside a local kind/k3d cluster (NodePort, `kubectl port-forward`, Ingress). Very low risk (kind/k3d dev-loop detail), but it is a silent dimension.

### n3 — Frontmatter `sources: []` is empty

Not a template placeholder violation, but odd given the rich, authoritative `.memlog.md` sits in the same directory and is the actual source of every AD in this document. Consider listing it under `sources:` for traceability (it's currently only referenced informally in the task prompt, not from the spine itself).

---

## Checklist items with no findings (explicitly checked, clean)

- **Deferred section load-bearing check:** all 7 Deferred items (multi-node/cloud target, live/CRD metadata, wider fault taxonomy, multi-tenancy, the Evaluator, gRPC, Helm v3) are genuinely optional-later items; none of them are secretly required for two independently-built units to agree today.
- **SPEC capability coverage:** CAP-1 through CAP-5's `intent` fields are each named field-for-field in the corresponding AD (e.g. AD-12 lists all four Metadata fields verbatim; AD-13's error envelope matches SPEC's Q4; AD-14's four fault types resolve Q5; AD-15's units/windows resolve Q3). Naming conventions (`deploy`/`teardown` never `start`/`stop`) are correctly enforced in the Consistency Conventions table, matching SPEC's explicit constraint.
- **No literal placeholders / unfilled template tokens** found anywhere in the body.
- **No other internal AD-vs-AD contradictions** found beyond H1 (e.g. AD-6/AD-9's topology and async-link claims are mutually consistent; AD-8's "no cross-service DB access" is restated consistently in Consistency Conventions; Stack table versions match `.memlog.md`'s web-verified entries for every pinned row).
