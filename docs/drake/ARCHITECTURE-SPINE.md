---
name: 'DRAKE'
type: architecture-spine
purpose: build-substrate
altitude: initiative
paradigm: 'Kubernetes operator (controller-runtime) with ports and adapters around a pure decision pipeline; offline learning plane in Python, online inference in Go'
scope: 'DRAKE, a Go RL autoscaler operator with a demand forecaster, its Python training plane and simulator, and the benchmark layer built on CloudBench'
status: draft
created: '2026-10-05'
updated: '2026-10-06'
binds: []
sources: ['docs/design/forecaster-retarget-design.md', 'docs/design/memory-forecaster-teardown-plan.md', 'docs/issues/BUGSHEET.md', 'docs/architecture/operator.md', 'CloudBench: docs/01-standard.md, docs/03-capacity-testing.md, ARCHITECTURE-SPINE.md, spec-load-profile-driver (CloudBench _bmad-output/specs/spec-load-profile-driver/SPEC.md)']
companions: []
---

# Architecture Spine — DRAKE

DRAKE is a research project feeding a thesis and papers. Every decision below serves reproducibility and falsifiability first. Items tagged `[PROPOSED]` were added by review and await the researcher's confirmation.

## Design Paradigm

**A Kubernetes operator (controller-runtime) whose decision pipeline is pure and sits behind ports and adapters, split from an offline learning plane.**

- The online plane is Go: one operator, one custom resource per target Deployment, inference only.
- The offline plane is Python: simulator, reward, PPO training, forecaster training, model export. It never runs inside the control loop.
- The two planes share data files, never code: the feature spec, the trajectory record schema and the reward version.

```mermaid
flowchart LR
  subgraph Online["Online plane (Go, in cluster)"]
    CTL[controller] --> PORTS[ports]
    ADP[adapters] -.implements.-> PORTS
    CTL --> DOM[domain: pure mask, envelope, features]
    ADP --> DOM
  end
  subgraph Offline["Offline plane (Python, workstation)"]
    SIM[simulator] --> TR[PPO and forecaster training]
    RW[reward] --> TR
    TR --> EXP[export]
  end
  SPEC[(shared spec files:\nfeature spec, record schema,\nreward version)]
  Online --- SPEC
  Offline --- SPEC
  REC[(trajectory records)] --> Offline
  Online --> REC
  EXP --> STORE[(object store: model bundles)]
  STORE --> Online
```

Dependency direction (a rule, not a picture): `controller` may depend on `ports`, `domain` and `adapters`. `adapters` may depend on `ports` and `domain`. `domain` depends on nothing in this system. `ports` depend only on `domain` types. `training` never imports operator code, and the operator never imports training code.

## Invariants & Rules

### AD-1 — Forecaster and policy are separate components `[ADOPTED]`

- **Binds:** the forecaster-to-policy interface; forecaster training.
- **Prevents:** prediction learned implicitly inside the policy, which cannot be inspected or tested alone.
- **Rule:** an LSTM-family forecaster produces a demand forecast over a horizon. The RL policy takes the forecast together with the current state and chooses the scaling action. The forecaster is trained first, then frozen while the policy trains (staged, not joint). The forecaster can be evaluated without the policy.

### AD-2 — Two run modes, TRAIN and EVAL `[ADOPTED]`

- **Binds:** every component that learns, explores or writes training data.
- **Prevents:** an evaluation run that quietly keeps learning.
- **Rule:** in TRAIN the policy updates. In EVAL the policy and the forecaster are frozen: no exploration, no learning, no writes to any training buffer. The mode is set on the resource and does not change during a run. Final evaluation uses test scenarios only.

### AD-3 — Learner is PPO, trained in Python, served in Go `[ADOPTED]`

- **Binds:** the training and serving split, and the model export format.
- **Prevents:** a Go reimplementation of training, and learning inside the controller.
- **Rule:** PPO with action masking is the learning algorithm. Training runs in Python. The Go controller runs inference only, from an exported model. The policy is exported as logits only, with the action mask supplied as an input; the masking constant is spec data (sb3-contrib masks with -1e8, not negative infinity). The export of the masked PPO policy and of the forecaster is verified by a gating test that compares the serving output with the training framework's own prediction before either is relied on (Deferred). The ONNX Runtime shared library is an exact deployment pin and the operator needs cgo.

### AD-4 — Hybrid training: simulator, measured gap, conditional live fine-tune `[ADOPTED]`

- **Binds:** the training pipeline and the evaluation protocol.
- **Prevents:** a policy that exploits simulator quirks, and a benchmark contaminated by training data.
- **Rule:** (1) train in a simulator calibrated from measurements; (2) measure the sim-to-real gap by running the same frozen policy in the simulator and on the cluster over the same scenarios; (3) fine-tune live only if the gap is large, with the stop rule taken from the measured gap; (4) test scenarios are never used in fine-tuning, and the gap is measured on validation scenarios only, as the live tier of validation (AD-19). Live-only training is not used: KubePredict stepped every 15 s and measured about 460 loaded steps in about 2 h, and PPO needs fresh samples for every update.

### AD-5 — Action space: relative replica delta `[ADOPTED]`

- **Binds:** the policy output, the mask builder, the safety envelope and the simulator's action model.
- **Prevents:** boundary and rejection penalties leaking into the reward; training on the wrong action.
- **Rule:** actions are {+2, +1, 0, -1, -2}, applied as a change to desired replicas (`spec.replicas`). Actions that would leave the replica bounds are masked, not penalized. The record holds the sampled action, the mask, the executed action (after the safety envelope) and the bundle hash. The trainer recomputes the behavior log-probability from that bundle and the recorded mask, so Go never has to reproduce training numerics; the executed action is used for state and reward. An override is treated as part of the environment's dynamics. Each decision has a decision id and computes an absolute target replica count, recorded before the scale patch, so actuation is idempotent. A ramp-rate check is required: from the scenarios, confirm the largest per-decision change can cover the steepest demand growth over the warmup horizon; if it cannot, training does not start until the action set or the decision interval is revisited and the change is recorded. A bounded delta limits the speed of change; it does not prevent oscillation (AD-8).

### AD-6 — Forecast target is offered demand, from exogenous inputs `[ADOPTED]`

- **Binds:** forecaster training data, inputs and target definition.
- **Prevents:** a feedback loop between forecaster and policy, and under-reading demand when pods saturate.
- **Rule:** the target is offered demand (arrivals), not served requests, per-pod rate or CPU. Inputs are exogenous: no replica counts, no CPU, no time of day. Ground truth for evaluation is the load generator's offered rate. What the live controller observes is the per-service arrival count (the metric is configured on the resource; for the CloudBench application it is `cloudbench_requests_offered_total`, counted at the service's own inbound edge). The benchmark validates that the observed arrivals match the generator's offered rate.

### AD-7 — The forecaster is selected by a pre-registered feasibility gate `[ADOPTED]`

- **Binds:** forecaster selection and the thesis claim about forecasting.
- **Prevents:** shipping a forecaster that only denoises or undoes sensor lag.
- **Rule:** test whether the forecaster predicts offered demand at horizons corresponding to, or exceeding, the measured usable-capacity delay (G3). LSTM first. Baselines: naive persistence, moving average, lag-shifted persistence, ridge autoregression. A newer model is an ablation. Evaluate at a median and a high percentile of the measured delay plus nearby horizons, giving a skill-versus-horizon curve. Report per workload, not pooled, with error expressed in replicas (error divided by per-pod capacity). Use workloads with real structure at horizons beyond warmup. The pass margin is set by the researcher and registered before any run. If the gate fails, DRAKE runs reactive-only: the policy must work with the forecaster absent, and that is a reported arm using its own bundle trained with the forecast masked.

### AD-8 — Three time constants, all derived from measured delay `[ADOPTED]`

- **Binds:** control-loop timing, the reward horizon and the stabilization logic.
- **Prevents:** a fixed 15 s decision interval whose actions take 20 or more steps to show an effect.
- **Rule:** the observation interval is how often metrics are sampled. The decision interval is how often the policy acts, derived from the G3 distribution. The stabilization window is a period after a scale action during which opposite actions are masked, derived from the same distribution. No value is hard-coded; each comes from measurement or configuration. The timebase is a spec artifact (AD-23): it names which statistic of the G3 distribution sets each constant, fixes the decision interval as an integer multiple k of the observation interval, and fixes the rate window and units (seconds). Rules: the forecast horizon is a high percentile of the total provisioning delay (AD-7 also tests the median); the delay-grounded reward look-ahead window (used in Stage 2, AD-24) is at least the horizon plus settling time; the stabilization window is tied to the median time for a scale-up's capacity to become useful and is swept as an ablation; the decision interval is an integer multiple of the observation interval and is swept in the simulator; the observation interval is not finer than the metric window or the scrape interval. G3 is measured per condition (cold or cached image, node load, simultaneous pod starts), with enough pods to support the chosen percentile and with confidence intervals reported. "Warmed" is defined from the warm pods' own measured per-pod rate and latency. The delay measured (G3) is pod-level; node provisioning and cluster autoscaling are out of scope. Provisioning delay is the whole span from pod start until the pod is warmed up and serving as a normal warmed pod; G3 breaks it into scheduling, startup, readiness and warm-up. KubePredict measured decision to 80% useful capacity at 338 s (106 s to Ready, 232 s warm-up); a later figure of about 540 s is cited in its teardown plan and not re-verified.

### AD-9 — In-flight pods are part of the policy state `[ADOPTED]`

- **Binds:** the state definition.
- **Prevents:** the policy re-requesting capacity that is already on the way.
- **Rule:** the state includes pods that are starting, ready and warming, each with its age or stage, so the process stays Markov despite the delay. Observable stages: pending (not scheduled), starting (scheduled, not Ready), ready-warming (Ready, but per-pod served rate below the warm pods' rate, with the fraction taken from G3) and warm. Pod conditions and age come from the Kubernetes API; the warming stage needs per-pod served rate (AD-21). The simulator models exactly these observable stages. Nothing is held in process memory.

### AD-10 — Reproducibility `[ADOPTED]`

- **Binds:** training, evaluation and reporting.
- **Prevents:** results that cannot be reproduced for a paper.
- **Rule:** seeded runs, versioned models, recorded run configuration, and ablations as first-class arms. A run manifest is written for every training, evaluation and benchmark run (contents: run id, kind, start and end time, mode and arm; image digests; bundle hash, contract hash, lineage and version; scenario-set hash, split, scenario ids and all seeds; resource spec snapshot, reward weights, version and look-ahead configuration, discount factor and GAE lambda, spec versions; cluster tool and Kubernetes version, node CPU and memory, OS and container runtime, library versions; locations and checksums of records and result files). EVAL and benchmark records are kept permanently, TRAIN records while their lineage is alive, and all are backed up off the machine. Reproducibility here means statistical reproducibility: seeded runs are not bit-identical across hardware or library versions.

### AD-11 — DRAKE is a Kubernetes operator with a CRD `[ADOPTED]`

- **Binds:** how DRAKE runs, where state lives, how applications attach.
- **Prevents:** process-local state lost on restart (the KubePredict singleton).
- **Rule:** a controller-runtime operator. A custom resource names the target Deployment, the run mode, the pinned model bundle and the configuration. The reconciler runs the loop on the decision interval. Anything durable lives in the resource status or is derived from the cluster. Applications and benchmarks attach by declaring a resource. DRAKE never depends on CloudBench.

### AD-12 — Component set and boundaries `[ADOPTED]`

- **Binds:** the package layout and the interfaces between units.
- **Prevents:** one module owning collection, decision, safety and learning together.
- **Rule:** each component sits behind a small interface so it can be replaced by the simulator or a test double. State is passed explicitly; there is no global state. Ports: Observer, Forecaster, Policy, Actuator, Recorder, Model store. Pure domain functions: mask builder, safety envelope, feature construction.

| Component | Responsibility |
| --- | --- |
| Observer | Reads arrivals, CPU and pod state (age, stage) and returns one snapshot |
| Forecaster | Inference on demand history; returns the forecast and a validity flag; neutral when invalid |
| Mask builder | Computes allowed actions from replica bounds and the stabilization window, before the policy runs |
| Policy | Inference on state and forecast; chooses only among allowed actions |
| Safety envelope | Chosen action to executed action with a reason; last-line hard clamp |
| Actuator | Patches the scale subresource with the decision's absolute target and reads back the result; idempotent; the only writer of replicas for the autoscaler under test |
| Recorder | Appends one record per decision, including holds, under the AD-23 schema |
| Model store | Saves and loads versioned bundles, pinned together by a contract hash |
| Reward | A pure function of the recorded trajectory, offline (AD-13) |

### AD-13 — Boundary rules `[ADOPTED]`

- **Binds:** the Go and Python split and the loop's responsibilities.
- **Prevents:** train/serve skew, reward logic tangled with live control, learning inside the controller.
- **Rule:** (1) Go never learns. Go acts with the current policy and records trajectories; Python updates the policy and publishes a new version. (2) Feature construction, mask rules, stabilization rules, envelope invariants and the timebase are spec data, versioned, shared by Go and Python and verified by golden test vectors so both implementations produce identical values (AD-23). (3) Reward is not computed in the live loop. The loop only records; reward is a pure function of the recorded trajectory, run offline, and the same code serves the simulator and live fine-tuning.

### AD-14 — Scope: one target Deployment per resource `[ADOPTED]`

- **Binds:** the CRD shape, model scoping and benchmark design.
- **Prevents:** shared state between targets.
- **Rule:** each custom resource manages one Deployment, with its own loop, state and model versions. Delay (G3) and per-pod capacity are measured per target; models are per target. Interaction between targets through shared node capacity is out of scope and stated as a limitation.

### AD-15 — State definition `[ADOPTED]`

- **Binds:** the policy input, the shared feature spec and the simulator's observation model.
- **Prevents:** state that breaks across targets, or whose scaling changes between retrains.
- **Rule:** demand is expressed relative to per-pod capacity, not raw requests per second. Feature scaling is part of the shared feature spec and is fixed, not fitted. Memory is excluded unless a target shows it varies with load. Feature groups: demand now and its trend; forecast and its validity flag; desired, ready and in-flight pods with age or stage; CPU and error or saturation indicators; time since the last scale action and its direction; the allowed-action mask. Further features are added by a feature-spec version bump after ablations (Deferred).

### AD-16 — Reward: weighted sum, computed offline `[ADOPTED]`

- **Binds:** the offline reward function and the training signal.
- **Prevents:** a reward that rewards inaction at low load while another term penalizes scale-down (a hypothesised contributor to KubePredict's scale-up bias; the bugsheet marks it unproven).
- **Rule:** one scalar from a weighted sum of three terms: service (unmet demand, errors or latency violations over the window after the action), cost (provisioned replica-time) and churn (needless changes, kept small). Computed offline from the recorded trajectory, looking ahead over a configurable window: a fixed window that is not grounded in the delay in Stage 1, and the delay-grounded window in Stage 2 (AD-24). The discount factor γ and GAE's λ are fixed configuration across both stages and recorded in the manifest. The service and cost terms are normalised per unit time over the window, so a longer window does not change the reward's scale, and the look-ahead window in seconds is part of the reward version. Weights are an explicit, reported, swept parameter taken from measurement or the researcher. The reward is tested against hand-built trajectories (scaled up late versus early) before any training. A constrained formulation is an ablation, not the default.

### AD-17 — Simulator: fluid, stage-based, calibrated from measurement `[ADOPTED]`

- **Binds:** the training environment, calibration and gap measurement.
- **Prevents:** a policy that exploits simulator quirks, and a simulator tuned to produce a result.
- **Rule:** a discrete-time fluid model at the observation interval. Pods move through lifecycle stages, with time in each stage sampled from the G3 distribution for the episode's matching condition. It models the warm-up ramp, saturation (served capped by ready capacity) and observation noise and sensor lag. It writes the same trajectory record as the live loop, uses the same feature spec and is scored by the same offline reward. It also produces the application-side series the scorer reads (served, offered, latency violation), so simulator validation is scored by the same definitions. Randomize only what was measured, within the measured range. Every simulator parameter traces to a G3 measurement, a capacity ladder or a trace; a parameter with no source is listed as an assumption. Training, validation and test scenario families are split before any training. The simulator has no request-level latency; it maps utilisation to a latency violation using the latency-versus-utilisation curve measured in the capacity ladder (AD-25). Request-level queueing is added only if the gap measurement shows this mapping is not enough.

### AD-18 — Safety: mask plus minimal invariant envelope `[ADOPTED]`

- **Binds:** the mask builder, the safety envelope and the benchmark arms.
- **Prevents:** a safety layer that silently does the policy's work (the KubePredict validator overwrote or rejected the learner's actions), and results that cannot separate policy from override.
- **Rule:** the main benchmark runs the mask plus a minimal invariant envelope. The mask removes illegal actions before the policy runs (replica bounds, stabilization window). The envelope enforces only these hard invariants, a closed list: replica bounds, no actuation while paused, and no actuation on invalid inputs. An emergency override (forced scale-up under saturation) is an optional configuration switch, off by default, and a separate benchmark arm; any trigger value comes from measurement or configuration. Whenever the envelope changes an action it records the chosen action, the executed action and a reason. If inputs are invalid (stale metrics, or a configured forecaster or the policy failed to load) the controller holds and records the reason; there is no reactive fallback. A forecaster that is absent by configuration is legal: that arm uses its own bundle trained with the forecast masked (AD-7). The run mode is immutable on the resource, enforced by CRD validation. A hold is recorded without a sampled action. A pause switch on the resource stops DRAKE acting without deleting it. The override rate, the invalid-input rate and the mask-block rate (how often the stabilization mask blocked an action the policy would otherwise have chosen) are reported metrics.

### AD-19 — Versioning: immutable bundles, lineages, aliases for rollback `[ADOPTED]`

- **Binds:** the model store, the training workflow and the evaluation protocol.
- **Prevents:** a degraded model silently continuing to train; results not traceable to the exact model; comparing models trained under different schemas or rewards.
- **Rule:** a bundle is immutable and identified by a content hash. It holds policy and forecaster weights, the feature spec, the reward version, and metadata (training configuration, seeds, data and simulator hashes, code commit). Bundles live in an object store, run on the host outside the cluster, as a directory plus a manifest, fetched by hash and checksum-verified. The resource pins a bundle by hash and refuses to start if the bundle's contract hash differs from the one the controller computes from the resource and its own spec files. Aliases are resolved by tooling outside the operator (the trainer and the arm runner), never inside the operator. Mutable aliases (`latest`, `best`, `stable`) detect degradation and roll back to a stable model to continue training; every alias move is logged; EVAL runs name a hash, never an alias. A lineage is defined by the contract hash (AD-23) and the reward version; a change to either starts a new lineage, versions are numbered inside a lineage with a recorded parent, and rollback and "best" apply only within one lineage and one training seed. The reward version is the hash of the reward definition, weights, look-ahead window in seconds, discount factor and GAE lambda. Every trained seed is reported; no result is reported from a best-seed selection. A checkpoint holds training state (optimizer and random generator state); a release holds inference artifacts. Degradation is judged on a fixed validation scenario set run frozen, never on the running training reward alone. Validation has two tiers: in the simulator at every checkpoint, for degradation detection, rollback and the `best` and `stable` aliases; and on the live cluster, only for the sim-to-real gap measurement, the choice of best horizon for Stage 2, and any candidate promoted to a reported result. Both tiers use the validation scenarios, never test, with the same frozen semantics and record schema. Scenarios are split into training, validation and test; validation selects, test reports final results. Promotion: a candidate becomes `best` only if it beats the current `best` on validation under a pre-registered rule; `stable` is the last promoted bundle that passed. The numerical margin is set later from measured validation variance.

### AD-20 — Benchmark: separate module, one application first, real and synthetic scenarios `[ADOPTED]`

- **Binds:** how applications and autoscalers attach to the benchmark, and what it reports.
- **Prevents:** results that depend on DRAKE's training reward, and a benchmark that only works with DRAKE.
- **Rule:** the benchmark is a module separate from DRAKE, built on CloudBench (AD-21). One application first: the CloudBench reference application. Scenario profiles are real traces plus synthetic profiles; there is no time compression, because the delay cannot be compressed (AD-27). Five pieces: scenario set (profiles, the train, validation and test split, a version hash); load generator (sends the scenario, logs offered demand); metrics scorer (service, cost and churn as separate profiles, computed from the application side (AD-25) so every arm is scored the same way, never a combined score, never the training reward); arm runner (deploys one autoscaler, runs a scenario set, writes a run manifest; during a run only the autoscaler under test writes replicas, enforced by RBAC, and the arm runner resets the application only between runs, each reset starting a new episode id, with DRAKE paused or its resource detached and any HPA or KEDA object removed and recreated); isolated monitoring (AD-22). Arms and experiments are defined in AD-24. The benchmark's only coupling to DRAKE is the resource the arm runner creates for the DRAKE arm; the scorer, scenarios and baselines never import DRAKE code, bundles or schemas.

### AD-21 — CloudBench integration and required changes `[ADOPTED]`

- **Binds:** the CloudBench reference application and its Workload, Metrics and Lifecycle interfaces as used by the benchmark.
- **Prevents:** DRAKE and CloudBench disagreeing on units, signals or ownership of replicas; and DRAKE edits to the Standard.
- **Rule:** extending CloudBench's Standard for autoscaler evaluation is postponed without a date; its locked definition is not edited. The benchmark layer uses the five interfaces and the changes below, made to the reference application. Decision IDs are cited with a prefix (`DRAKE AD-n`, `CB AD-n`). Units follow CB AD-15 (latency p50, p95, p99 in ms; rates in requests per second over a 10 s window; CPU in millicores; memory in MiB). Required changes: a configurable startup and warm-up ramp, calibrated from a measured real application; a per-pod, per-stage delay measurement (G3); per-pod served and offered rate, which first needs per-pod scrape discovery, because Prometheus currently scrapes one static ClusterIP target per service, so Metrics under-reads any service above one replica (CloudBench commit 1137163), and this blocks AD-6, AD-9, AD-17, AD-25 and G3 until it is fixed; and a defined way to read fine-resolution series; trace-driven workload profiles at fine granularity with a seeded arrival process, in real time with no compression, with the offered-demand log recorded as a series; a lifecycle episode reset to a warm baseline; CPU requests and limits on the domain Deployments so a CPU-based baseline can work (the chart already omits replicas for the four domain Deployments). Connection-level balancing makes per-pod rate uneven after a scale-up, so per-pod capacity and the warmed threshold are measured over a window and compared with the median warm pod.

### AD-22 — Monitoring and measurement contention `[ADOPTED]`

- **Binds:** the monitoring configuration and every capacity or delay measurement.
- **Prevents:** results contaminated by monitoring load (KubePredict measured throughput ratio falling from 1.054 to 0.839 and latency from 74 ms to 220 ms when monitoring was restored on warm pods).
- **Rule:** on a single machine contention cannot be removed, so it is bounded, shrunk and recorded. Prometheus gets CPU and memory requests and limits; only the series the benchmark and DRAKE need are kept; retention is short; the scrape interval is chosen from the observation interval, not left at a default. Monitoring's own CPU and memory are recorded with the run's measurement data, not in the manifest. The Recorder writes locally during a run and uploads afterwards, so network and disk traffic stays out of measured intervals; training is not run while a live measurement run is in progress. Every arm runs with the identical monitoring configuration. The load generator's achieved rate and resource use are recorded. Capacity, delay and calibration measurements are taken under the same monitoring configuration the benchmark uses.

### AD-23 — Shared contracts between the Go and Python planes `[ADOPTED]`

- **Binds:** the operator, simulator, trainer, scorer and model store.
- **Prevents:** units that obey every other AD yet disagree on shared data, units or timing.
- **Rule:** seven spec artifacts live in `spec/`, are versioned and carry golden vectors: (1) the feature spec (state and forecast-input construction, scaling constants); (2) the timebase (AD-8); (3) the mask and envelope rules, including the masking constant; (4) the trajectory record schema; (5) the reward version; (6) the scenario-file schema (series in seconds at the observation resolution, annotations for change points, plateaus and behaviour labels, initial replicas, replica bounds, and references to the G3 and capacity-ladder records it was built from); (7) a shared definitions file for "warmed", the violation window, unmet demand, replica-time, scaling action and reversal, used by both the reward and the scorer, which share definitions and not data sources. The contract hash is computed over (1) to (3), the action set, the replica-bound representation, the forecaster bundle hash and the reward version; the resource and the bundle must agree on it. The record schema is fixed at spine level: decision id, episode id, run id, mode (TRAIN or EVAL), scenario split tag, timestamp, observation snapshot (served, offered and error rate, latency percentiles, desired and ready replicas, per-pod stage counts), forecast and validity, mask, sampled action (absent on a hold), executed action, absolute target, override or hold reason, bundle hash, random seed. The trainer ingests only records tagged TRAIN and a training split; EVAL records go to a separate location the trainer never reads. TRAIN sampling uses a seeded generator; EVAL takes the highest-probability action. The scorer reads the application side (AD-25), not autoscaler-written records, so every arm is scored the same way.

### AD-24 — Experiment design and arms `[ADOPTED]`

- **Binds:** the arm runner, the training pipeline, the scorer and lineage creation.
- **Prevents:** confounded comparisons, and credit-window effects mixed into the horizon result.
- **Rule:** the arms are: HPA and KEDA (deployed as they are, one at a time and never against the same Deployment together, because KEDA creates and manages an HPA; KEDA's minimum replicas is set explicitly to the shared lower bound; HPA keeps its own native scale-down stabilization; every baseline is tuned on the validation scenarios only, within what the cluster-wide HPA sync period and tolerance allow, and given the same replica bounds as every other arm); a predictive-only controller, a fixed-rule hybrid and a control-theoretic delay-aware controller (existing solutions from the research literature, used only where a public implementation exists; a design with no public implementation is left out of the arms and reported as such, not reimplemented); and the DRAKE variants: single-interval learned (forecast horizon equal to one decision interval, at the same decision interval as full DRAKE), full DRAKE (horizon from the measured delay), reactive-only (forecast absent), and emergency override on. Experiments run in two stages. Stage 1 (H1) asks whether delay-grounded forecasting improves performance: a horizon sweep over the decision interval and fractions and multiples of the measured delay, with the reward and credit look-ahead held at one fixed configuration that is independent of G3 and identical for the single-interval and every delay-grounded horizon arm. Stage 2 (H2) runs only if Stage 1 is insufficient, judged on the validation scenarios by a rule registered before Stage 1, and asks whether matching the reward and credit window to the delay further improves learning: a comparison of the Stage 1 fixed configuration against a G3-derived delay-grounded credit window, with the forecast horizon fixed at the best Stage 1 horizon. Further experiments: a reward ablation removing the cost and stability terms, a component ablation (AD-28), decision-interval and stabilization-window sweeps (AD-8), and full DRAKE against the fixed-rule hybrid for learned versus fixed arbitration. The horizon is independent of the decision interval. Delay conditions are an experimental factor for RQ1b: the application's warm-up settings, each with its own measured G3 distribution. The predictive-only, hybrid and control-theoretic controllers are specified in AD-30. Each sweep point is a separately trained policy and its own lineage (AD-19). Sweep values come from the G3 measurement. The fixed Stage 1 look-ahead configuration is not yet defined; it is not set to one decision interval unless that duration is shown to be sufficient and justified. It is fixed and recorded before Stage 1 begins. The discount factor γ and GAE's λ are fixed configuration across both stages. Selecting the best horizon uses the live tier of validation (AD-19) on the validation scenarios, never the test scenarios, by a rule registered in advance and aggregated over all training seeds.

### AD-25 — Metrics and service-level definition `[ADOPTED]`

- **Binds:** the scorer, the reward's service term, scenario evaluation and CloudBench's baseline measurements.
- **Prevents:** a hard-coded or author-declared threshold, an autoscaler meeting latency by shedding load, and arms measured differently.
- **Rule:** the SLO threshold is baseline-derived. The warm pods' latency baseline is measured at a reference load under the benchmark's monitoring configuration, and the threshold and the error and unmet-demand bounds derive from that normal range. It is fixed and recorded before any run and is identical for every arm. The declared SLO is reported only as the author's claim. Violation rate is also reported at neighbouring thresholds as a sensitivity curve. An observation window is a violation if any of: latency above its threshold; error rate above its bound; served throughput below offered by more than a margin. Metrics: SLO-violation rate (p95 and p99); tail latency (p95 and p99); resource consumption as replica-seconds of every existing pod (starting, ready and warming), plus ready-replica-seconds, optionally priced; scaling stability as scaling actions (any non-zero executed change) and reversals (consecutive non-zero actions in opposite directions) per hour; recovery time as the time until violations stop after demand falls back below what the maximum replicas can serve; reaction lag as the time from a scenario-defined change point until warmed replicas reach the required replicas, where required replicas are demand divided by the per-pod ceiling from the capacity ladder, rounded up, with no headroom unless it comes from a measurement. The scorer reads the application side only: the generator's ground truth and the application's own series (latency, errors, served, offered, desired and ready replicas, per-pod values) through CloudBench's Metrics interface; scaling actions are derived from the replica series sampled at the observation interval, the violation window is one observation interval, and replica-seconds of starting and warming pods use pod lifecycle timestamps from the Kubernetes API (the same source as G3). It never reads autoscaler-written records or the training reward. Results are separate profiles, never a combined score.

### AD-26 — Run protocol and statistics `[ADOPTED]`

- **Binds:** the arm runner, the training pipeline, the scorer and the analysis plan.
- **Prevents:** a claim that rests on one lucky run or one lucky trained policy, an unfair comparison, and exclusions or tests chosen after seeing results.
- **Rule:** (1) Every comparison is repeated. (2) Each DRAKE variant is trained with several training seeds, and every trained policy is evaluated; training seeds are replicates. (3) Fairness: every arm faces the same frozen workload with the same workload seed, so comparisons are paired; within each block of one scenario and one seed the arms run in randomised order; the application is reset to a warm baseline between runs (AD-21); image-cache state is recorded. (4) Pre-registered comparisons (H1: single-interval against delay-grounded; H2: the Stage 2 comparison; H3: DRAKE against the fixed-rule hybrid; RQ4: the reward ablation; RQ5: DRAKE against each baseline) are tested with a paired Wilcoxon signed-rank test, reported with the matched-pairs rank-biserial correlation as the effect size and bootstrap confidence intervals for each metric, with a Holm correction across the pre-registered comparisons. Results are reported per scenario, never pooled; null results and boundary conditions (for example a small delay) are reported. (5) The number of training seeds and evaluation repeats is not fixed here: a pilot measures run-to-run noise for the same arm and seed, workload-seed variance and training-seed variance, and the numbers are chosen from that variance and the researcher's target effect size. The significance level is set by the researcher and registered in advance. The number of pairs must be large enough for the tests to be able to reach significance: the exact signed-rank p-value cannot fall below 2 divided by 2 to the power n for n pairs, so the count is at least what the Holm-corrected level requires. The unit of analysis for DRAKE-versus-DRAKE comparisons (H1, H2, RQ4) is the independently trained policy, with each policy's results averaged over the scenarios and traffic seeds; for comparisons against deterministic baselines (H3, RQ5) the units are paired scenario and traffic-seed runs. Repeated evaluations of one trained policy are not independent replicates of training. The number of training seeds is set by the pilot, not fixed in advance. The Holm family (comparisons, metrics and scenarios), the handling of ties and zero differences, the exact or permutation p-value method and the bootstrap method are registered in the analysis plan. The pilot runs on the validation scenarios or a disjoint set, never on test. The same variance measurements inform the promotion margin (AD-19). (6) A run is invalid only if it meets criteria declared in advance (for example the generator's achieved rate below target by more than a measured tolerance, or background or monitoring load above a measured bound); an invalid run is rerun in the same position, and no run is excluded afterwards because of its result. The tolerances come from the pilot. (7) Before any test run the analysis plan is registered: hypotheses, metrics, the SLO threshold (AD-25), the tests, the significance level and these rules. The test scenarios are requested explicitly and never used for training by default.

### AD-27 — Scenario sets `[ADOPTED]`

- **Binds:** the scenario set, the training pipeline, the scorer and the arm runner.
- **Prevents:** test leakage, plateaus too short for capacity to settle, behaviours averaged away, and compression distorting the ratio between demand dynamics and delay.
- **Rule:** there are three sets. Training: generated parameterised shapes (step, ramp, periodic cycle, plateau, bounded random walk), resampled each cycle from a random seed, plus real-trace windows used in neither validation nor test. Validation: a frozen set drawn once from a fixed seed, combining shapes in ways training does not show, plus its own real-trace window; used to select horizons and to promote or roll back models (AD-19, AD-24). Test: another frozen set plus a different real-trace window, requested explicitly, used for final results only and never for training or selection. Every autoscaler is replayed byte-identical scenarios. A plateau is a segment whose required replica count is constant; every plateau in every scenario, synthetic or real, lasts at least the high-percentile delay that sets the forecast horizon (AD-8), except in scenarios labelled as sub-delay fluctuation tests, which exist to contain shorter changes; each scenario set records the G3 measurement it was built from, so it is built after G3, and it is frozen when its hash is registered in the analysis plan. Demand is scaled to the benchmark's calibrated per-pod capacity, and each scenario file stores its series in seconds at the observation resolution, not at the decision interval, so the file is the same whatever decision interval is swept. Real-trace windows come from public web-request traces (WorldCup98 and Wikipedia are the candidates; the available sources are surveyed when the load profiles are created, and Wikipedia page-view data, which is hourly counts, needs a finer source or a stated interpolation limit) and are chosen by criteria and a diversity-score ranking fixed and recorded before any autoscaler runs: the excursion is fully contained with lead-in and lead-out, the excursion lasts at least the delay, the peak is within the generator's capacity, and at least one bucket saturates the maximum replicas. Scenarios are scored per behaviour: tracking a changing demand (violation rate, reaction lag); holding still when the right replica count never changes (actions, reversals); ignoring fluctuations shorter than the delay (actions during them); overload above the maximum replicas (errors stay bounded, recovery time). There is no time compression: scenarios run in real time at the required length. If compression is ever introduced, delay and demand are scaled together and the factor is recorded. Scenario files are committed and self-contained; the real-trace source archive is not committed and is an audit path only.

### AD-28 — Safety-layer ablation `[ADOPTED]`

- **Binds:** the component ablation, the arm runner and the lineage definition.
- **Prevents:** an ablation that removes a safeguard every arm needs, and stability credited to the learned policy when the mask produced it.
- **Rule:** the replica bounds, the hold on invalid inputs and the pause switch are on in every DRAKE-family arm, so every action is checked before it is applied; HPA and KEDA keep their own native behaviour with the same minimum and maximum replicas, and the rates below are reported for DRAKE-family arms only. The ablation varies only the stabilization-window mask and the emergency override. The component ablation builds DRAKE up in this order, each step a separately trained policy and its own lineage (the mask rule is part of the contract hash, AD-23): (1) reactive-only policy with no forecast; (2) add the forecast with the single-interval horizon; (3) add the delay-grounded horizon; (4) add the delay-grounded credit window, only if Stage 2 runs; (5) add the reward's cost and stability terms; (6) add the stabilization mask; (7) add the emergency override. A test of the stabilization mask against the reward's stability term (with and without each) is optional and not planned. The mask-block rate, the override rate and the invalid-input rate are reported for every DRAKE-family run. In Stage 1 both the single-interval and the delay-grounded DRAKE variants run with the stabilization mask on and the emergency override off. The configuration each arm runs in (which components are on) is a table in the analysis plan.

### AD-29 — Calibration order `[ADOPTED]`

- **Binds:** every measurement that later steps depend on.
- **Prevents:** circular dependencies between the SLO threshold, the capacity ladder, "warmed", G3, the timebase, the scenarios and the reward.
- **Rule:** calibration runs in this order, and each step writes a hashed calibration record that the next step cites: (1) the monitoring configuration (AD-22); (2) the latency baseline at an absolute, configured reference load that is not defined as a fraction of capacity; (3) the SLO threshold and bounds (AD-25); (4) the capacity ladder; (5) the definition of "warmed"; (6) G3; (7) the timebase (AD-8); (8) the scenario sets (AD-27); (9) the reward version (AD-16). The reward's service term needs step 3 before the first TRAIN run. The reference load value is configuration, chosen and recorded by the researcher.

### AD-30 — Baseline harness `[PROPOSED, open: needs researcher decisions]`

- **Binds:** the predictive-only, fixed-rule hybrid and control-theoretic controllers, and the HPA and KEDA arms.
- **Prevents:** baselines with no owner, and a benchmark that depends on DRAKE bundles (AD-11 forbids the reverse).
- **Rule:** baselines are existing solutions from the research literature, used as published and not built by the researcher. Each baseline arm records the source it was taken from, the repository and language of the implementation used, its ports, its metric source, its decision interval, its forecaster source and its tuning budget. A baseline never loads a DRAKE bundle. Only publicly available implementations are used; a design with none is omitted and reported. The availability search results are recorded in the memlog and confirmed before the arm runner is built (Deferred).

### AD-31 — Local cluster tool is kind `[ADOPTED]`

- **Binds:** the local cluster used for calibration, G3, training-time live runs and evaluation.
- **Prevents:** a cluster tool that adds its own idle load or startup noise to the measured delay, and results that cannot be tied to a tool version.
- **Rule:** the local cluster is kind, with the node image pinned to the Kubernetes version of the existing cluster and the CPU and memory budget set in configuration. The choice came from the comparison in `cluster-tool-comparison/`: kind and minikube (Docker driver) under the same version and budget, alternating blocks, idle CPU and memory sampled from the node container, and pod startup stamped stage by stage from a live pod watch. A tool is replaced only if the comparison, repeated, shows another tool lower on every criterion with non-overlapping interquartile ranges; otherwise kind stays. The tool and its version are recorded in every run manifest (AD-10). k3d was not measured because it is not installed on the machine, so the comparison covers kind and minikube only.

## Consistency Conventions

| Concern | Convention |
| --- | --- |
| Naming | Decision IDs from other projects carry a prefix (`CB AD-n`). Bundles are named by content hash; versions as `<lineage>/<n>`. Services are referred to by their literal Kubernetes Service name. |
| Data and formats | Timestamps RFC3339 UTC. Units per CB AD-15. Demand in per-pod-capacity units inside the state. One versioned feature spec and one trajectory record schema, shared as data files with golden vectors. |
| State and cross-cutting | No global state. Durable state lives in the resource status or is derived from the cluster. Configuration via the resource spec; no tuning value is hard-coded. Invalid inputs mean hold. Every override and every hold is recorded with a reason. |

## Stack

| Name | Version |
| --- | --- |
| Go | 1.27.1 |
| sigs.k8s.io/controller-runtime | v0.25.2 |
| Kubernetes and k8s.io/client-go | 1.37.x and v0.37.0 (controller-runtime v0.25.2 requires client-go v0.37.0 and Go 1.26.0 or later) |
| Python | >=3.10 |
| stable-baselines3 | 2.9.0 |
| sb3-contrib (MaskablePPO) | 2.9.0 |
| PyTorch | >=2.8 (required by stable-baselines3 2.9.0) |
| kind | v0.30.0, node image kindest/node:v1.34.0 |
| github.com/yalue/onnxruntime_go | v1.36.0, which needs cgo and the exact ONNX Runtime 1.29.0 shared library |

## Structural Seed

```mermaid
flowchart TB
  subgraph Local["Local single-node cluster (kind); cloud later"]
    OP[DRAKE operator] -->|patch scale| APP[CloudBench reference application]
    OP -->|PromQL, K8s API| MON[(Prometheus, bounded)]
    CBCP[CloudBench control plane\nworkload generator] -->|offered load| APP
    MON -.scrapes.-> APP
  end
  WS[Workstation: Python training plane] -->|publish bundle| OS[(object store)]
  OS -->|fetch by hash| OP
  OP -->|trajectory records| OS
  OS -->|records| WS
  ARM[arm runner] --> CBCP
  ARM --> OP
```

```text
drake/
  api/v1/                 # CRD types
  cmd/operator/
  internal/
    domain/               # pure: mask, envelope, feature construction, types
    ports/                # Observer, Forecaster, Policy, Actuator, Recorder, ModelStore
    adapters/             # k8s, prometheus, onnx, objectstore, recorder
    controller/           # reconciler, wiring
  spec/                   # feature spec, record schema, reward version, golden vectors
  training/               # Python
    simulator/ reward/ trainer/ forecaster/ export/
benchmark/                # lives in the CloudBench repository; scenario set, scorer, arm runner
```

Experiment dependencies:

```mermaid
flowchart LR
  G3["G3: pod-level delay\n(stages, as a distribution)"] --> H["Horizon and time constants (AD-7, AD-8)"] --> F["Forecaster gate (AD-7)"]
  G3 --> S["Simulator calibration (AD-17)"] --> T["PPO training in simulator"] --> GAP["Sim-to-real gap"] --> FT["Live fine-tune if gap is large"] --> E["EVAL on test scenarios, frozen"]
  GAP --> E
  F --> T
```

## Deferred

| Item | Why it can wait | Resolved by | Revisit when |
| --- | --- | --- | --- |
| Method that turns the measured baseline into the normal range (percentile margin, variance band or change-point) and its margins | AD-25 fixes baseline-derived thresholds and the violation definition | Literature and the measured baseline; decided once for the benchmark layer and aligned with CloudBench open decisions A2 and A3 (its Standard is unaffected) | Before the first benchmark run |
| Reward weights | AD-16 makes them a swept configuration parameter | Measured replica cost versus violation cost, and literature | Before the first training run |
| Forecaster gate pass margin | AD-7 fixes metrics and logic | Researcher decision after baseline numbers exist | Before the forecaster is trained |
| Promotion margin | AD-19 fixes the logic | Measured validation variance across repeated evaluations | After repeated validation runs |
| Extra state features (latency, queue depth, cost) | The feature spec is versioned | Ablations on simulator and live data | After the first policy trains |
| Object-store product and its version | AD-19 fixes the contract, not the product | Web verification at implementation; KubePredict used MinIO | Before the model store is built |
| Training framework version for the LSTM forecaster | AD-1 and AD-7 fix the role, not the library | Verified at implementation (PyTorch expected via stable-baselines3) | Before forecaster training |
| Export of the masked PPO policy and of the LSTM forecaster to the serving format (mask as an input, logits out) | AD-3 fixes the split and the test | A gating export test comparing serving output with the training framework | Before the model store is built |
| Exact CRD schema, the serialization of the AD-23 contracts, hash canonicalisation and the golden-vector format | AD-11, AD-12 and AD-23 fix what they must carry | Detailed design | Before any Go or Python implementation, because both planes build against them |
| Observability of DRAKE itself (its own metrics, dashboards, alerts beyond the reported rates) | The reported rates are fixed in AD-18 | Detailed design | At implementation |
| Operator upgrade, CRD versioning, RBAC and security posture | Not needed for a single-target research prototype | Detailed design | Before any non-local deployment |
| Multi-target management | AD-14 scopes to one Deployment | Future work | After the single-target results |
| Cloud phase | Local first | Repeat G3, calibration and the gap measurement | After local results |
| Extending CloudBench's Standard for autoscaler evaluation | Postponed without a date | A new Standard version | Not scheduled |
| Sweep points and total training budget (points times seeds) | AD-24 fixes the structure | Counted from the G3 values and the simulator's measured training speed | Before Stage 1 |
| Stage 1 fixed reward and credit look-ahead configuration | AD-24 requires it independent of G3 and identical across Stage 1 arms; it is not set to one decision interval unless shown sufficient and justified | Evidence that the chosen configuration is sufficient, then fixed and recorded | Before Stage 1 |
| Live validation budget (runs times scenario duration) and how many candidates reach the live tier | AD-19 fixes which decisions use it | Measured in the pilot | After the pilot |
| Pilot design and results: noise, workload-seed variance and training-seed variance | AD-26 requires it before the counts are fixed | A pilot run set | Before Stage 1 |
| Number of training seeds and evaluation repeats, target effect size, significance level | AD-26 fixes how they are chosen | Pilot variance, with the target effect size and significance level set by the researcher and registered | After the pilot |
| Invalid-run tolerances and total experiment time budget | AD-26 fixes the rule | Measured in the pilot | After the pilot |
| Shape parameter ranges for generated scenarios | AD-27 fixes the shape vocabulary and the three sets | Derived from the calibrated per-pod capacity and the replica bounds | Before scenario sets are built |
| Real-trace window criteria thresholds and the diversity score | AD-27 fixes the criteria and requires them fixed before any run | Researcher decision using the measured delay and the generator's capacity | Before scenario sets are built |
| Operator build, image registry and CI | Single local cluster, no external consumers | Detailed design | Before the first live run |
| Operator restart and leader election | State is derived from the cluster and the resource status (AD-11), so a restart loses nothing; election matters only with several operator replicas | Detailed design | Before any non-local deployment |
| Operational definition of "warmed up and serving as a normal pod" (the threshold that ends the warm-up stage) | AD-8 fixes provisioning as the span from pod start to that state | Derived from the warm pods' measured per-pod rate and latency, aligned with CloudBench's baseline-derived normal envelope (its open decisions A2 and A3) | Before the G3 measurement is designed |
| Numerical values of the time constants and the percentile each uses | AD-8 fixes the rules | Taken from the measured G3 distributions | After G3, before the first training run |
| CloudBench change process for the AD-21 changes | CloudBench's own branch and commit policy applies | Follow CloudBench's AGENTS.md | At the first change |
| Availability check of implementations for each published baseline, and the fields AD-30 lists | AD-30 lists what must be specified | Researcher decision after the check | Before the arm runner is built |
| Calibration reference load and the stale-metrics bound | AD-29 fixes the order, AD-18 the hold | Chosen and recorded by the researcher, then measured | Before calibration |
| Rule that sets the decision-interval multiple and the stabilization-window sweep values | AD-8 fixes that they are swept | G3 and simulator runs | After G3 |
| Sim-to-real gap metric, the threshold for a "large" gap and the live fine-tune stop rule | AD-4 fixes the logic | Pilot and researcher decision | Before the gap measurement |
| Rollout and bundle-swap protocol for live fine-tuning | AD-4 and AD-19 fix the pieces | Detailed design | Before live fine-tuning |
| Holm family, tie handling and p-value method (the unit of analysis is fixed in AD-26) | AD-26 fixes the constraints | The registered analysis plan | Before Stage 1 |
| Replica ceiling on one machine and the total wall-clock budget under real time, with a fallback if exceeded | AD-26 and AD-27 | Measured in the pilot | After the pilot |
| Optional repeat of key experiments on an established microservice benchmark (PPRS) | Not planned | Researcher decision | After the main results |
