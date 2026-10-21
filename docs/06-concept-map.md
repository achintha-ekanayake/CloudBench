# Concept Map

A tree view of the concepts CloudBench touches, from the broad field down to
what this repository defines and builds. Status markers:
**[built]** in the Reference Benchmark, **[spec]** defined by the Standard or
design docs but not built, **[context]** background concept the project relies
on but does not implement.

```
CLOUD COMPUTING
│
└── CLOUD-NATIVE / DISTRIBUTED SYSTEMS
    │
    ├── Containers  [context]
    │   ├── Container Runtime
    │   ├── Resource Isolation
    │   └── Container Resource Visibility - cgroup v2 awareness (checked by the Currency Profile)
    │
    ├── Microservices  [context]
    │   ├── Service Dependencies - sync, async, database, cache
    │   ├── Multi-tier Systems
    │   └── Bottlenecks - the service that saturates first
    │
    └── Container Orchestration
        │
        └── Kubernetes
            │
            ├── Resource Management
            │   ├── CPU
            │   ├── Memory
            │   ├── Resource Requests/Limits - declared per service in Metadata
            │   └── Replica Count - changed by Lifecycle.scale, read via get_resource_usage
            │
            ├── Application Lifecycle
            │   ├── Install / Deploy / Teardown - Helm chart  [built]
            │   ├── Startup / Readiness - startup gating in internal/startup  [built]
            │   └── State Reset & Seeding - via Lifecycle (Data Realism Profile)
            │
            ├── Observability
            │   ├── Metrics - per-service RED metrics (metricsmw)  [built]
            │   ├── Prometheus - queried by the control plane via PromQL  [built]
            │   ├── Logs
            │   └── Traces
            │
            ├── Load Balancing
            │   ├── L4 / Connection-level - bounded connection lifetime on generator and frontend clients  [built]
            │   └── L7 / Request-level
            │
            └── Kubernetes-hosted Benchmark Applications
                │
                └── (see BENCHMARK STANDARD below)



BENCHMARK STANDARD  (Deliverable 1 - docs/01-standard.md)
│
├── Scope
│   ├── Kubernetes benchmark applications
│   ├── Existence-proof principle - the Standard wins over any implementation
│   └── Out of scope - evaluating autoscalers, schedulers, service meshes (consumers of a benchmark)
│
├── Conformance Model
│   ├── Behavioral, not nominal - contracts are checked by behavior, not by names
│   ├── Layer 1 - the only pass/fail
│   └── Layer 2 - describes, never ranks
│
├── Layer 1 - The Five Interfaces
│   │
│   ├── Metadata  (data contract)  [built]
│   │   ├── Service List
│   │   ├── Dependency Topology - sync/async links, database/cache links marked
│   │   ├── Declared SLO per service
│   │   ├── Declared Resource Requirements
│   │   └── Claims, not measurements - never used to self-classify health
│   │
│   ├── Metrics  (behavioral)  [built]
│   │   ├── list_services
│   │   ├── get_metrics(service_id)
│   │   │   ├── Latency
│   │   │   ├── Error Rate
│   │   │   ├── Offered Rate
│   │   │   └── Served Throughput - distinct from offered rate, own counter
│   │   └── get_resource_usage(service_id)
│   │       ├── CPU
│   │       ├── Memory
│   │       └── Replica Count
│   │
│   ├── Workload  (behavioral)  [built]
│   │   ├── start / stop - traffic only
│   │   ├── set_rate - observable through offered rate
│   │   ├── get_status - configured vs achieved rate
│   │   └── Load Generator
│   │       ├── Paced Sending
│   │       ├── Bounded In-flight Requests
│   │       └── Burst Sending above ~1000 req/s
│   │
│   ├── Lifecycle  (behavioral)  [built]
│   │   ├── install
│   │   ├── deploy / teardown - never aliased to start/stop
│   │   ├── scale(service_id, replicas)
│   │   └── status
│   │
│   └── Fault  (behavioral)  [built]
│       ├── inject / clear / status
│       ├── Fault Types
│       │   ├── latency - tc/netem
│       │   ├── packet-loss - tc/netem
│       │   ├── abort - iptables
│       │   └── cpu-stress - stress-ng
│       ├── One active fault per target
│       ├── clear restores the exact pre-injection condition
│       └── Fault Daemon - per-node privileged DaemonSet
│
├── Layer 2 - The Quality Profile  (described separately, never combined)  [spec]
│   ├── Architecture Profile
│   │   ├── Number of Services
│   │   ├── Dependency Depth
│   │   ├── Fan-out / Fan-in
│   │   ├── Sync / Async / Database / Cache Dependencies
│   │   └── Critical Paths / Single-dependency Components
│   ├── Resilience Profile
│   │   ├── Timeouts, Retries, Circuit Breakers
│   │   └── Degrade vs. Fail under a slow or failed dependency
│   ├── Data Realism Profile
│   │   ├── Real Database and Cache vs. Mocked Data
│   │   └── State Reset and Seeding
│   └── Maintenance / Currency Profile
│       ├── Dependency and Runtime Age
│       ├── Observability Tooling Compatibility
│       └── Shelf life - result carries its measurement date
│
├── Capacity Testing  (docs/03-capacity-testing.md)  [spec]
│   ├── Offered Load vs. Served Throughput
│   ├── State Model - HEALTHY / DEGRADED / FAILED
│   ├── Threshold Definition - why the declared SLO is excluded
│   ├── Termination Condition
│   └── Capacity Profile - per service, per resource dimension, raw allocation alongside normalized
│
└── Reporting Rules
    ├── Profiles, not single scores
    ├── No cross-profile aggregation
    ├── Declared values labeled as claims
    ├── Measured values attributed to the Evaluator's method
    └── Served throughput, never offered load, as the basis



REFERENCE BENCHMARK  (Deliverable 3 - Benchmark/, Go)  [built]
│
├── Architecture
│   ├── Control Plane - single Go binary
│   │   ├── Implements all five interfaces over HTTP/1.1 + JSON
│   │   ├── Talks to Kubernetes API, Helm, Prometheus, fault mechanism
│   │   └── Error Semantics - matching HTTP status codes, JSON error body
│   └── Data Plane - business services that know nothing about the benchmark
│       ├── frontend  -> catalog (sync, cache-backed read, database)
│       ├── frontend  -> checkout
│       └── checkout  -> orders (async, message queue, database)
│
├── Deployment
│   ├── Single Helm Chart
│   ├── Local kind / k3d cluster
│   └── Image Build and Load - Makefile
│
├── Load Profile Driver  (cmd/profile-runner)
│   ├── Pure client of the Workload API
│   ├── Profile YAML
│   │   ├── Stage {rate, duration}
│   │   ├── hold
│   │   ├── spike
│   │   └── ramp {from, to, duration, steps}
│   ├── Chained Profile Files - one continuous run
│   └── Results File - stage timing, configured vs. achieved rate
│
└── Architecture Decisions
    ├── AD-2 - Transport
    ├── AD-12 - Metadata format
    ├── AD-13 - Error semantics
    ├── AD-14 - Fault taxonomy
    ├── AD-15 - Units and measurement windows
    └── AD-6 - Scope



EVALUATOR  (Deliverable 2 - Evaluator/, not started)  [spec]
│
├── Conformance Gate
│   └── Checks behavior, not names
├── Measurement
│   ├── Load-ramp Driver - prototyped by the profile runner
│   ├── State Classification - HEALTHY / DEGRADED / FAILED
│   └── Normal Operating Envelope
└── Report
    ├── Layer 1 pass/fail
    └── Layer 2 profiles



WORKLOAD CHARACTERIZATION
│
├── Load Shapes  [built - profile runner]
│   ├── Steady / Hold
│   ├── Ramp
│   ├── Spike / Burst
│   └── Multi-stage Sequences
├── Generator Limits
│   ├── In-flight Bound
│   ├── Achieved vs. Configured Rate
│   └── Dropped Sends - visible only as a rate shortfall
└── Real-World Traces  [context, not implemented]



EVALUATION
│
├── Performance
│   ├── Latency
│   ├── Throughput - served, not offered
│   └── Error Rate / Declared-SLO Comparison
├── Resource Efficiency
│   ├── CPU Utilization
│   ├── Memory Utilization
│   └── Replica Count
└── Measurement Discipline
    ├── Measurement Windows - AD-15
    ├── Alignment of stage timestamps with Metrics
    └── Raw measurements survive normalization
```
