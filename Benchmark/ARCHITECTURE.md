# Reference Benchmark — Architecture Walkthrough

A light walkthrough of how the Reference Benchmark is put together, for anyone
reviewing this repository who wants the shape of the system without reading
the code. For the binding technical contract, see
[`ARCHITECTURE-SPINE.md`](../_bmad-output/planning-artifacts/architecture/architecture-CloudBench-2026-09-15/ARCHITECTURE-SPINE.md);
for what it must do and why, see
[`SPEC.md`](../_bmad-output/specs/spec-reference-benchmark/SPEC.md) and
[the Standard](../docs/01-standard.md).

## Why this shape

The Reference Benchmark exists to prove [the Standard](../docs/01-standard.md)
is implementable: a Kubernetes benchmark application that exposes five fixed
interfaces — Metadata, Metrics, Workload, Lifecycle, Fault — without
constraining anything else about how it's built. That freedom is a property
of the Standard itself, and this implementation exercises it as part of the
existence proof.

## Control plane, data plane

The system splits cleanly into two halves:

- **The control plane** — one Go binary. It is the *only* component that
  implements the five Standard interfaces, and the only one that talks to the
  Kubernetes API, Helm, Prometheus, or the fault-injection mechanism.
- **The data plane** — four small business-logic services (`frontend`,
  `catalog`, `checkout`, `orders`) plus their datastores. They carry real
  traffic and know nothing about being benchmarked, beyond emitting standard
  metrics.

```mermaid
flowchart LR
    subgraph ControlPlane["Control Plane"]
        API["Metadata / Metrics / Workload /\nLifecycle / Fault (HTTP)"]
    end
    API -->|Helm install/scale/teardown| K8S[(Kubernetes API)]
    API -->|PromQL| Prom[(Prometheus)]
    API -->|inject/clear faults| DataPlane
    subgraph DataPlane["Data Plane"]
        FE[frontend] --> CAT[catalog]
        FE --> CHK[checkout]
        CHK -->|async| ORD[orders]
        CAT --> Cache[(cache)]
        CAT --> DB1[(database)]
        ORD --> DB2[(database)]
    end
```

Keeping control logic out of the data plane means the domain services stay
ordinary — nothing about `frontend` or `catalog` reveals that a benchmark
harness is driving them, which is exactly what lets the Standard's five
interfaces be checked without touching business logic.

## The five interfaces, briefly

The control plane exposes each of the Standard's interfaces as a small HTTP
API:

- **Metadata** — declares the service list, dependency topology, and each
  service's claimed SLO and resource needs. A static declaration, not a live
  computation.
- **Metrics** — per-service latency, error rate, offered rate, and served
  throughput (the last two are deliberately distinct — see the Standard §3.2),
  plus CPU/memory/replica counts.
- **Workload** — starts, stops, and adjusts the rate of traffic driven at the
  system. In this implementation, `get_status` also reports the configured
  target rate and the rate actually achieved (an addition beyond what the
  Standard requires of `get_status`), so a caller can tell when the generator
  could not offer the configured load. The generator bounds its own in-flight
  requests, but never narrows the rate a caller may ask for.
- **Lifecycle** — installs, deploys, scales, and tears the benchmark down.
- **Fault** — injects and clears controlled faults at a named service, for
  studying degraded behavior.

The full behavioral contract for each — what "conforming" actually means — is
in [the Standard](../docs/01-standard.md); this walkthrough only sketches the
shape.

## Driving load over time: the profile runner

The Workload interface holds one rate at a time. Running a real load shape
(a ramp, a hold, a spike) means calling `set_rate` at the right moments, and
`cmd/profile-runner` does that so an operator does not have to.

`cmd/scaleout-recorder` is the other standalone operator CLI. It measures how
long a service's new pods take to become usable capacity, writing per-pod
event and sample JSONL (SPEC-autoscaler-readiness CAP-3). It reads pods and
their logs through the Kubernetes API and scrapes each pod's `/metrics`
through the API server's pod-proxy subresource — never through Prometheus,
whose 5s scrape interval and ingestion allowlist cannot supply a one-second
cadence or per-pod CPU. The warmed judgement lives in `internal/warmjudge`,
which is deliberately a separate package because CB AD-24 requires exactly one
implementation of it, shared with the episode reset.

`cmd/scaleout-report` is the reading end of that recorder, and the third
standalone operator CLI. It renders one recording's two JSONL files as a
single self-contained HTML page — the per-pod series against time since start,
the per-pod created → scheduled → containers-started → Ready → warmed
timeline, and the Ready-to-warmed gap as a sensitivity curve over the warmed
thresholds. Its logic is `internal/scaleoutreport`; the page is one
`html/template` with an inline stylesheet and hand-built inline SVG, because
the module has no charting library and a report is not a reason to acquire
one. It is the one CLI here that touches no cluster at all: its only inputs
are the two files and, optionally, the run's threshold artifact.

Two boundaries are worth naming, because both were deliberate. It recomputes
**nothing** this repository computes elsewhere — no capacity normalisation
(that is `calibration/derive-preset.py`'s single definition), no preset, no
tolerance, and no pass/fail verdict of its own. And the one thing it does
derive, the gap as a function of the thresholds, goes through
`internal/warmjudge` by replaying the recorded samples round by round rather
than through a second warmed rule: CB AD-24 permits exactly one
implementation, and a `scaleout.SampleRow` carries precisely the two figures a
`warmjudge.Sample` is built from, so the replay feeds the judge what the
recorder fed it. The page proves that to the reader by reproducing the events
file's own gap at the artifact's own epsilons and printing the residual.

## Resetting between runs: the episode reset

`control-plane lifecycle reset` (CAP-4) is the one operation that composes
three subsystems — the scale path, that same warmed judgement, and the
checkout → orders backlog — and the first that *waits*. It therefore lives in
its own package, `internal/episode`, rather than in
`internal/controlplane/k8sclient`: that package is a cluster-call library whose
callers expect a round trip, and a minutes-long wait loop inside it would make
every one of them carry that.

The dependency direction is one-way. Only `cmd/control-plane` depends on
`internal/episode`, and `internal/episode` depends on
`internal/controlplane/k8sclient` (the scale path, the autoscaler-owned guard,
the episode marker, AD-13's envelopes), `internal/scaleout` (the sampler the
wait drives), `internal/warmjudge` (the warmed judgement and its threshold
artifact), client-go's `tools/portforward` and `transport/spdy`, `nats.go` and
its `jetstream` package, and — the one worth naming — **`internal/domain/
checkout`**, for `StreamName` alone. That is the first import of a domain
package by a control-plane-side package. It is deliberate: the stream name
lives in exactly one place so a second declaration cannot drift, and a
mismatch would silently purge nothing while reporting success.

Nothing in it decides what `warm` means. There is no threshold, epsilon,
window, sustained count or warm rule in the package: the judgement is
`internal/warmjudge`'s, reading the same threshold artifact
`scaleout-recorder` reads, and the sampling and windowed derivation feeding it
are `internal/scaleout`'s — driven through `Recorder.Tick` rather than
reimplemented, because a second sampler would be a second definition of the
measurement the judgement reads. The reset owns the ticker, the timeout, the
stop condition and the order of the steps, and nothing else.

It is CLI-only for the same reasons `scale` and `teardown` are, plus one of its
own: the NATS backlog is only reachable from outside the cluster over a
port-forward on the operator's own credentials, since `nats://nats:4222` is a
ClusterIP and the control-plane binary has no NATS client at all. See the
[README](README.md#resetting-to-a-warm-baseline) for the step order and what
each step refuses.

It sits outside the system: a separate CLI, run against a reachable control
plane, that is never deployed into the cluster and is not one of the five
interfaces. It is a plain HTTP client of the Workload API and never bypasses
it to hit `frontend` directly, so a load profile exercises exactly the path
any other Workload caller would. It is a small prototype of the future
Evaluator's load-ramp driver.

```mermaid
flowchart LR
    Profiles["profile YAML file(s)"] --> PR[profile-runner]
    PR -->|start / set_rate per stage / stop / status| API["Control plane\nWorkload API"]
    PR --> Out["results JSON\n(stage timing + configured vs achieved rate)"]
```

Profiles are declarative YAML. Named ramp, hold, and spike entries are
expanded by the runner into plain `{rate, duration}` stages before any call is
made, so the API only ever sees `set_rate`. Several profile files can be
chained into one continuous run. The results file records each stage's
timing and rates so it can be lined up against Metrics afterward; it holds no
latency or error data of its own. Usage, the profile format, and the results
format are in the [README](README.md#driving-a-load-profile).

## Why four services, this shape

`frontend → catalog` and `frontend → checkout → orders` give the benchmark a
synchronous path, an asynchronous path, a cache-backed read, and two
independently-owned databases — enough dependency variety for the Standard's
Architecture Profile (fan-out, dependency depth, sync/async/database/cache
counts) to describe something real, without building more application than an
existence proof needs.

## Deployment

The whole system — control plane, four services, both databases, cache, and
message queue — ships as a single Helm chart. For now it targets a local
`kind`/`k3d` cluster while the benchmark itself is under construction;
running it against a larger cluster for real capacity measurements is a
later step.

## Where to go next

- [`SPEC.md`](../_bmad-output/specs/spec-reference-benchmark/SPEC.md) — the
  five capabilities, constraints, and open questions this implementation
  answers.
- [`ARCHITECTURE-SPINE.md`](../_bmad-output/planning-artifacts/architecture/architecture-CloudBench-2026-09-15/ARCHITECTURE-SPINE.md) —
  every binding design decision (`AD-1`…`AD-21`), with what each one prevents.
- [Open Decisions](../docs/04-open-decisions.md) — what the wider project
  still hasn't settled.
