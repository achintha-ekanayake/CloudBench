# DRAKE change request for the CloudBench Reference Benchmark

Status: a request for a plan. Nothing here is approved for implementation.

## Context

DRAKE is a Kubernetes RL autoscaler operator (separate repository). CloudBench's Reference Benchmark is its first test application. DRAKE's architecture spine is in `ARCHITECTURE-SPINE.md` in this folder; read DRAKE AD-6, AD-8, AD-9, AD-17, AD-20 to AD-30. Cite DRAKE decisions as `DRAKE AD-n` and CloudBench's as `CB AD-n`.

## Goal

Make the Reference Benchmark usable as an autoscaler benchmark application. Do **not** edit the Standard or Locked Definition v3. All changes are to the Reference Benchmark and to a new benchmark layer that uses only the five interfaces and the Kubernetes API.

## How to work

1. Do not write code first. Read the Standard, `ARCHITECTURE-SPINE.md` (CB AD-1 to CB AD-23), the load-profile-driver SPEC, and the workloadgen, metricsmw, k8sclient and profile-runner code.
2. Verify the assumptions below against the code and report each as confirmed or wrong.
3. Propose a plan: a new SPEC (CAPs with intent and success criteria), the architecture amendments as new CB ADs with Binds, Prevents and Rule, and a story breakdown, using the BMad skills in this repository.
4. Stop and wait for approval before implementing. Ask when a tuning value (threshold, window, scale factor) is not taken from a measurement or config. Never hard-code one.

## Required changes, phase 1 (application side)

1. **Per-pod scrape discovery.** Prometheus currently scrapes one static ClusterIP target per service, so Metrics under-reads any service above one replica (CloudBench commit 1137163 measured this). This blocks DRAKE AD-6, AD-9, AD-17, AD-25 and the G3 measurement until fixed. Add per-pod discovery and per-pod served and offered rates, keeping the 10 s window semantics (CB AD-15) and not breaking get_metrics.
2. **Warm-up dial.** A configurable startup delay and warm-up ramp in the domain services (at minimum `frontend`), set by Helm values. Default off, which keeps today's behaviour. Propose the mechanism (for example a decaying per-request cost or an admission-rate ramp). Metric semantics (CB AD-4) must not change. Defaults must come from measurement of a real application, not invention.
3. **Scale-out delay measurement (G3).** A tool that records, per pod, timestamps for created, scheduled, containers started, Ready and warmed, under named conditions (image cached or cold, node load, number of pods started at once). "Warmed" is judged from the warm pods' own per-pod rate and latency, with a configurable threshold. Pod-level only; node provisioning is out of scope. Output is machine-readable, one row per pod per event.
4. **Workload.** Trace-driven profiles at fine granularity (thousands of stages), a seeded arrival process so a run is reproducible, real time with no compression, and the generator's configured and achieved rate recorded as a series. Keep the open-loop firing model, and never narrow the rate set_rate accepts.
5. **Lifecycle.** An episode reset to a warm baseline (scale to N, wait until ready and warmed, clear message backlog, return to a known state). While an "autoscaler-owned" flag is set, Lifecycle.scale is rejected with the existing 409 error shape, so only the autoscaler under test writes replicas during a run. Reset is allowed only between runs.
6. **Chart and monitoring.** CPU requests and limits on the domain Deployments so a CPU-based baseline can work (the chart already omits `replicas` for the four domain Deployments). Prometheus CPU and memory limits, a series allowlist, retention and scrape interval, all through Helm values, with the monitoring pods' CPU and memory readable so they can be recorded with a run's data.

## Phase 2 (plan now, implement after phase 1)

A benchmark layer in this repository that uses only the five interfaces:

- **Scenario sets:** versioned, real traces plus synthetic profiles, split into training, validation and test, with a content hash (DRAKE AD-27).
- **Arm runner:** deploys one autoscaler at a time (HPA, KEDA, published designs with a public implementation, or DRAKE), runs a scenario set, writes a run manifest. HPA and KEDA never run against the same Deployment together; KEDA's minimum replicas is set explicitly to the shared lower bound (DRAKE AD-24).
- **Metrics scorer:** reports service, cost and churn as separate profiles from the application side only (generator ground truth, the application's own series, pod timestamps from the Kubernetes API), never a combined score (DRAKE AD-25).

## Assumptions to verify

- The reference services have no startup or warm-up behaviour.
- The generator's arrival process is deterministic, not seeded.
- set_rate and the profile runner can handle fine-grained, high-count stage lists, and how quickly a rate change takes effect.
- Connection-level balancing makes per-pod rate uneven after a scale-up (CB AD-3), which affects the "warmed" threshold.
- Lifecycle.scale is CLI-only (CB AD-2 exception).
- Load enters only through `frontend` POST /orders, so per-service demand for catalog, checkout and orders is derived.

## Constraints

- Units and windows per CB AD-15. No health classification in the benchmark (CB AD-16). Honour CB AD-3 and CB AD-23.
- Go 1.27.1. Run go build, go vet, gofmt and go test, with -race on concurrency changes. There is no CI.
- Branch as `feature/<name>`; commit subjects are `<type>: <what changed>` with type feat, docs, fix or test.
- Keep changes minimal; write docs only after the code is accepted.
- Local cluster: kind, node image pinned (DRAKE AD-31).

## Report back

What you verified, the proposed CAPs and CB ADs, the story list, and any question that blocks the plan.
