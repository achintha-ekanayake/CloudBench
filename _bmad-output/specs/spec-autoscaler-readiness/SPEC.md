---
id: SPEC-autoscaler-readiness
companions: ["../../../docs/drake/DRAKE-CHANGE-REQUEST.md", "../../planning-artifacts/architecture/architecture-CloudBench-2026-09-15/ARCHITECTURE-SPINE.md"]
sources: []
---

> **Canonical contract.** This SPEC and the files in `companions:` are the complete, preservation-validated contract for what to build, test, and validate. Source documents listed in frontmatter are for traceability — consult them only if you need narrative rationale or prose color this contract intentionally omits.

# Autoscaler Readiness

## Why

DRAKE, a Kubernetes RL autoscaler operator, uses CloudBench's Reference Benchmark as its first test application, and the Benchmark cannot yet support that use. Metrics under-reads any service above one replica because Prometheus scrapes one static ClusterIP target per service (measured in commit 1137163), which blocks per-pod rates, the scale-out delay measurement (G3) and fair scoring. The services reach full speed the instant they start, so there is no scale-out delay to measure or forecast. Nothing records when a new pod becomes usable capacity. A run cannot start from a known warm baseline, and nothing stops a stray `scale` from changing replicas mid-run. The domain Deployments carry no CPU requests, so a CPU-based baseline such as HPA cannot work, and monitoring has no resource bounds on a shared single machine. This is a mandate from the research: the delay-aware autoscaler work needs a measurable, controllable application. The Standard and Locked Definition v3 stay untouched.

## Capabilities

- **CAP-1**
  - **intent:** Metrics reports served and offered rates per pod, and per service summed across all its pods, so no replica's traffic goes unread.
  - **success:** With a domain service scaled to 3 replicas under a known load, the summed served rate matches the generator's achieved rate within the tolerance a test sets from a measured baseline (the 1-replica under-read measured in commit 1137163 is gone), each pod's own rate is readable, rates use the 10s window, and `get_metrics` and AD-4 metric names are unchanged.

- **CAP-2**
  - **intent:** An operator can give the domain services a configurable startup delay and warm-up ramp through Helm values, with the ramp driven by time since start, by requests handled, or both, so new pods behave like a real application that takes time to reach full capacity, and can see each pod's warm-up progress in logs. The dialled services are `frontend`, `catalog` and `checkout`; **`orders` is deliberately excluded** because it exposes no inbound HTTP domain route (only `/healthz`, `/readyz` and `/metrics`), so a request-driven dial would never run on it and a time-driven one would have no served traffic to slow.
  - **success:** With the dial off, behaviour and metrics match today's. With it on, a freshly started pod passes readiness yet serves measurably less than a warm pod until the configured delay and ramp elapse, then converges to warm-pod latency and rate. The ramp is given as a table of points (since-start or request count against capacity fraction) that the dial interpolates, plus an optional startup CPU burn. **Extra CPU cost per request is the mandatory primary mechanism** (CB AD-25): it is the only one that lowers served rate and raises CPU use together, so served-rate-per-CPU falls, which is what the warmed judgement reads. An optional extra request-time cost may be configured alongside it but never as the only knob imposing cost, and a per-request CPU table with no point below 1 is rejected as a legal no-op. **Each cost knob carries its own ramp table** rather than deriving both from one shared capacity factor, because a cold cache and a cold JIT warm on separate clocks; CAP-8 therefore calibrates and overlays one curve per knob, and the dial's declared `warm` is the latest of the configured ramps. Convergence to warm is guaranteed by the time axis, which is mandatory whenever the request-count axis is used. Each warm-up state change is logged as structured JSON naming pod, **`stage` from the single four-stage vocabulary shared with DRAKE AD-9 (`pending`, `starting`, `ready-warming`, `warm`, CB AD-24)** and the current capacity factor; the dial's `warm` is a declared marker only, since measurement is the sole authority on whether a pod is warm. Startup CPU burn is bounded per service against the tighter of that service's liveness and readiness budgets, derived from the probe fields the same chart renders (CB AD-26).

- **CAP-3** *(depends on CAP-1 and CAP-2)*
  - **intent:** An operator can measure, per pod, when it was created, scheduled, had its containers started, became Ready and became warmed, under named conditions (image cached or cold, node load, number of pods started at once), and can see the result as a timeline. The same tool measures a single pod of any runtime, so it is also the calibration instrument for CAP-8.
  - **success:** A run scaling a service from N to N+k writes one machine-readable row per pod per event with the condition names, and an HTML timeline renders from that file. Every pod event is reported in the single stage vocabulary shared with DRAKE AD-9 (CB AD-24) -- `pending`, `starting`, `ready-warming`, `warm` -- carried in a field named `stage`, with `pending` and `starting` read from the Kubernetes API. **This measurement is the sole authority** on `ready-warming` versus `warm`: "warmed" is decided from the pod's own p95 latency and served-rate-per-CPU against the median warm pod using configurable thresholds, the raw per-pod series is kept so thresholds can be re-applied offline, the judgement has exactly one implementation shared with CAP-4 reading one threshold artifact, the transition to `warm` is latched for the pod's lifetime so a noisy sample cannot send a warmed pod back, and because "the median warm pod" is undefined when fewer than two pods are warm -- a cold release, a scale from zero, a CAP-4 reset, CAP-8's single-pod calibration -- the judgement falls back to a **supplied warm baseline** recorded from a prior run and carried in that same threshold artifact, and the report shows the Ready-to-warmed gap as a sensitivity curve over the thresholds. With the warm-up dial on, the measured Ready-to-warmed gap tracks the configured delay and ramps, and the dial's own declared `warm` is overlaid against the measured curve as a marker to validate -- never substituted for it, since the dial is off during real autoscaler runs. The report is one self-contained HTML page built from the JSONL files, showing the capacity curve against time since start, latency and CPU against time, and the per-pod timeline. Per-second rows carry both seconds since start and request count. Node provisioning is not measured.

- **CAP-4** *(depends on CAP-3)*
  - **intent:** An operator or harness can reset the application between runs to a warm baseline: scaled to N replicas, ready and warmed, message backlog cleared, as a new episode.
  - **success:** After a reset from a dirty state (different replica count, queued NATS messages), the application reports N ready and warmed replicas -- "warmed" being CAP-3's measured judgement through its one shared implementation and its supplied warm baseline (CB AD-24), never the dial's declared marker -- an empty backlog and a new episode id, and two consecutive resets leave the same observable state. A reset requested while a run is active is refused.

- **CAP-5**
  - **intent:** While an "autoscaler-owned" flag is set, `Lifecycle.scale` is rejected so only the autoscaler under test changes replicas during a run.
  - **success:** A CLI command sets and clears the flag as a marker stored on the cluster, so it survives a control-plane restart. With the flag set, `scale` fails with the existing 409 error shape and replicas are unchanged; with it cleared, `scale` behaves as today; the flag's state is readable from `lifecycle status`.

- **CAP-6**
  - **intent:** The four domain Deployments carry CPU requests and limits set through Helm values, so a CPU-based baseline can compute utilisation.
  - **success:** The rendered chart sets CPU requests and limits on `frontend`, `catalog`, `checkout` and `orders` from values, defaulting to the `metadata.yaml` figures (250m CPU, 128 to 256 MiB) until a capacity run measures different ones, with `replicas` still omitted, and an HPA targeting CPU utilisation on `frontend` reports a utilisation value on a live cluster.

- **CAP-7** *(depends on CAP-1)*
  - **intent:** Prometheus runs with bounded CPU and memory, a series allowlist, short retention and a scrape interval, all set through Helm values, and the monitoring pods' own CPU and memory are readable so they can be recorded with a run's data.
  - **success:** The rendered chart sets Prometheus requests and limits, retention, allowlist and scrape interval from values; after a scale event every series CAP-1 and `metricsquery` need is still present; at the configured interval at least 2 samples fall inside the 10s window; and the monitoring pods' CPU and memory can be read through the same path as the other pods' usage.
  - **split (2026-10-21):** Story 3 covers the chart half only. The monitoring pods' own CPU and memory read is tracked as its own CLI-subcommand item in `_bmad-output/implementation-artifacts/deferred-work.md`; no story claims it yet, so CAP-7 is only partly covered.

- **CAP-8** *(depends on CAP-2 and CAP-3)*
  - **intent:** The warm-up dial ships with named presets calibrated from measured runtimes, so delay conditions in an experiment come from real behaviour, not invention.
  - **success:** `catalog` ports in Java Spring Boot, Node and Python, plus the existing Go one, are each measured on the kind cluster with the CAP-3 tool under the same load, image-cache state and node conditions (Python is the no-JIT control). Each preset (`off`, `go-like`, `node-like`, `jvm-like`) is a table of measured points that names the runs that produced it, and the CAP-3 report overlays the dial's curve on the measured curve for each runtime within a tolerance the pilot sets. The repeat count per runtime is chosen from a pilot's observed spread, not fixed in advance.

- **CAP-9**
  - **intent:** The team knows whether the profile runner and `set_rate` can replay a trace of thousands of short stages in real time.
  - **success:** A long synthetic trace replays end to end and reports stage timing error, how quickly each rate change takes effect, and the achieved-rate series, so a shortfall is visible; anything that fails is fixed, and nothing is built if it holds.

## Constraints

- The Standard and Locked Definition v3 are not edited; changes are to the Reference Benchmark only. A new capability reachable only through the CLI or Helm is allowed where an interface cannot carry it.
- Metric names, label meaning and semantics (AD-4), units and the 10s window (AD-15), no health classification (AD-16), connection recycling (AD-3), unbounded `set_rate` and open-loop pacing (AD-23 and the load-profile-driver spec) are preserved. The warm-up dial changes how services behave, never what a metric means. Three decisions added 2026-10-26 bind this spec and live in the adopted spine: **AD-24** (the stage vocabulary and measurement as sole authority on warm), **AD-25** (the dial's cost model -- per-request CPU mandatory and primary, an optional request-time cost that may never be the only knob imposing cost, no memory knob, cost variance deferred), and **AD-26** (a warm-up setting that consumes CPU *before serving begins* -- today the startup burn alone -- bounded at render time against that service's own tighter probe budget, computed from the probe fields the same chart renders and never a shared constant; the per-request CPU cost is deliberately **not** covered, because what it costs depends on the offered rate, which the chart cannot see, so it is bounded by nothing and is tracked as its own open item in `_bmad-output/implementation-artifacts/deferred-work.md`).
- Every new behaviour defaults to off or to today's behaviour. No tuning value (warm-up delay and ramp, warmed thresholds, CPU requests and limits, Prometheus bounds) is hard-coded or invented; each comes from Helm config or from a recorded measurement. Warm-up presets record the measurement that produced them, and no preset ships before it is measured.
- The Prometheus scrape interval must keep at least 2 samples inside the 10s window (today 5s, set for that reason); an allowlist must never drop a series the benchmark reads.
- "Warmed" is judged by comparison with the median warm pod on signals that do not depend on how connection balancing split the traffic (latency, rate per CPU). Per-pod rate alone is not a warmed signal (CB AD-3) -- which is why DRAKE AD-9's own bare-per-pod-rate detection is its concern and not this benchmark's. The comparison has a mandatory base case: with fewer than two warm pods there is no median, so a supplied warm baseline from a prior run governs, and the judgement is implemented once and shared by CAP-3 and CAP-4 rather than written twice (CB AD-24).
- Cite decisions as `CB AD-n` for CloudBench and `DRAKE AD-n` for DRAKE; the local cluster is kind with the node image pinned (DRAKE AD-31).

## Non-goals

- A seeded arrival process: dropped; the deterministic open-loop pacer serves the purpose.
- The phase-2 benchmark layer (scenario sets, arm runner, metrics scorer), which stays in the DRAKE change request until phase 1 is accepted.
- Node provisioning delay; the G3 tool measures pod-level events only.
- Making the Evaluator, or any DRAKE-specific code, part of CloudBench; the benchmark never imports DRAKE.
- Inventing warm-up numbers: no default preset ships before a real application has been measured.
- Narrowing what `set_rate` accepts.
- A Grafana dashboard or any server for the warm-up report; it is a self-contained HTML file.

## Success signal

A researcher can scale a CloudBench service under a fixed load, read a correct per-pod and per-service rate, see on a timeline how long each new pod took to go from created to warmed, repeat that under a different warm-up setting and watch the delay move accordingly, and then reset to a warm baseline and run the next arm — with replicas written only by the autoscaler under test, and the monitoring's own resource use recorded beside the data.

## Assumptions

- Assumed the reset's "warm" step reuses CAP-3's warmed judgement, so CAP-4 waits on CAP-3.
- Assumed the adopted companion `docs/drake/DRAKE-CHANGE-REQUEST.md` (an untracked snapshot; the DRAKE repository holds the canonical copy) is kept for phase-2 context and for rationale on CAP-1 to CAP-7.
- Assumed the warm-up mechanism (admission-rate ramp, decaying per-request cost, optional startup CPU burn) is a build-time decision, not a kernel commitment, provided the dial changes only service behaviour (AD-4).
- Assumed presets for the warm-up dial come after a measurement story, not with the dial itself.
- Assumed the pilot-then-fix repeat count was accepted (proposed with the calibration choice, not objected to).

## Open Questions

- Does the dial follow time, request count or both for each preset? Both are recorded during calibration; each preset declares the one the data supports.
- Is a check against a real third-party application (for example Sock Shop `carts`) wanted after the ported `catalog` calibration, to confirm realism?
