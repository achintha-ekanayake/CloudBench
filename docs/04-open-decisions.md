# Open Decisions Register

**Status:** Live. This is the working list of everything not yet decided.
Nothing here has been decided on the project's behalf.

Two sections:

- **Section A** - the four decisions v3 explicitly leaves open. These are part
  of the locked definition.
- **Section B** - gaps noticed while writing the documentation. These are
  **questions, not proposals**. No answer has been chosen for any of them.

When a decision is made, record it here with its date and reasoning, then
update the affected documents.

---

## Section A - Open Decisions from Locked Definition v3

### A1. Step size and wait time between load increases

**Affects:** [Capacity Testing §2](03-capacity-testing.md), the Evaluator's ramp.

Too large a step overshoots the DEGRADED point and reports a soft ceiling that
never actually existed. Too small a step makes every run long. Too short a
wait classifies a service before it has settled, and the state recorded is
transient rather than real.

**Status:** Open.

### A2. Statistical method for the Normal Operating Envelope

**Affects:** [Capacity Testing §5](03-capacity-testing.md), every state
classification, and therefore every Capacity Profile number.

v3 names three candidate families without choosing: a percentile margin, a
variance-based band, a change-point method. The constraint v3 *does* fix is
that the method takes **only the measured baseline** as input - never the
declared SLO, and never a multiplier chosen to look reasonable.

**Status:** Open. **Highest-leverage decision in the project** - the DEGRADED
and FAILED points, and every ratio computed at them, depend on it.

### A3. Signal(s) defining DEGRADED vs FAILED

**Affects:** [Capacity Testing §4](03-capacity-testing.md).

Latency alone, error rate alone, or a combination. A service can hold latency
steady while shedding a growing share of requests, or serve everything slowly
with no errors at all - the two signals fail in different ways, and the choice
determines which of those counts as degradation.

**Status:** Open.

### A4. Termination condition for the load ramp

**Affects:** [Capacity Testing §6](03-capacity-testing.md).

Candidates named in v3: all services reach FAILED, a maximum load ceiling, a
maximum duration, or some combination. What is already fixed is the negative:
the run does **not** stop at the first FAILED service.

Note that "all services reach FAILED" is not guaranteed to be reachable - a
service may never fail within any load the harness can generate, so the
condition likely needs a bound regardless.

**Status:** Open.

---

## Section B - Questions Raised While Documenting

These are gaps in v3, surfaced so they are visible rather than filled in
silently. Six of them (B1-B5, B12) were decided during the Reference
Benchmark's architecture design and are marked **Decided** below, each dated
and pointing at the deciding architecture decision (AD-*) in
[ARCHITECTURE-SPINE.md](../_bmad-output/planning-artifacts/architecture/architecture-CloudBench-2026-09-15/ARCHITECTURE-SPINE.md).
Unless a decision says otherwise, it binds the Reference Benchmark
implementation only — it does not by itself decide the Standard or the future
Evaluator, so the Standard-level question can remain open even where the
Reference Benchmark's own copy is closed. The rest are Evaluator-scoped and
remain open.

### B1. Interface transport / wire form

v3 fixes the operations of the five interfaces but not how they are invoked -
HTTP, gRPC, a CLI, or a Go interface a plugin implements. Until this is
decided, "expose the Metrics interface" has no single concrete meaning, and
the Evaluator cannot be written against it.

**Blocks:** Evaluator implementation, Reference Benchmark implementation.

**Status:** Decided for the Reference Benchmark, 2026-09-15 - HTTP/1.1 + JSON
for all five interfaces; no gRPC, no CLI-only operations. Keeps the surface
scriptable for research use and for a future Evaluator. See
[AD-2](../_bmad-output/planning-artifacts/architecture/architecture-CloudBench-2026-09-15/ARCHITECTURE-SPINE.md#ad-2--transport-http--json).
Scoped to this implementation only - the Standard and any future Evaluator
remain free to choose a different transport; this does not close B1 at the
Standard level.

### B2. Metadata format

Where the Metadata data contract lives (file in the repo, endpoint served by
the benchmark, cluster resource) and in what schema.

**Blocks:** Architecture Profile computation, conformance checking.

**Status:** Decided for the Reference Benchmark, 2026-09-15 (location) and
2026-09-16 (schema) - a static YAML file in-repo, shipped as a ConfigMap by
the Helm chart, read once by the control-plane at startup, with a flat
`services` list (domain services + datastores) and a flat `dependencies` edge
list (`kind`: sync/async/db/cache). See
[AD-12](../_bmad-output/planning-artifacts/architecture/architecture-CloudBench-2026-09-15/ARCHITECTURE-SPINE.md#ad-12--metadata-format)
for the schema and
[AD-22](../_bmad-output/planning-artifacts/architecture/architecture-CloudBench-2026-09-15/ARCHITECTURE-SPINE.md#ad-22--metadata-validation-2026-09-16)
for the validation rules Story 3.3 implements.

### B3. Units and measurement windows

Latency (which percentiles?), error rate (over what window?), offered rate and
served throughput (per second, averaged over how long?), CPU (cores?
millicores?), memory (GB? GiB?).

Without fixed units and windows, two conforming benchmarks can report
incomparable numbers while both satisfying the contract.

**Blocks:** Capacity Profile comparability.

**Status:** Decided for the Reference Benchmark, 2026-09-15 - latency as
p50/p95/p99 in milliseconds; error rate, offered rate, and served throughput
each over the same rolling 10-second window, in requests/second; CPU in
millicores; memory in MiB. See
[AD-15](../_bmad-output/planning-artifacts/architecture/architecture-CloudBench-2026-09-15/ARCHITECTURE-SPINE.md#ad-15--units-and-measurement-windows).

### B4. Error and failure semantics of interface operations

What a conforming implementation does when an operation cannot be satisfied -
`scale` to a replica count the cluster cannot provide, `inject` with an
unsupported fault type, `get_metrics` for an unknown service id.

**Blocks:** Behavioral conformance checking (a check needs a defined
expectation for the failure path, not only the success path).

**Status:** Decided for the Reference Benchmark, 2026-09-15 - failures return
the matching HTTP status code (404 for an unknown `service_id`/`target`, 400
for an invalid/unsupported `fault_type` or an unreachable replica count) with
a `{"error":{"code":"...","message":"..."}}` JSON body; no endpoint returns
200 on failure. See
[AD-13](../_bmad-output/planning-artifacts/architecture/architecture-CloudBench-2026-09-15/ARCHITECTURE-SPINE.md#ad-13--error-semantics).
This fixes the general contract; two specific cases initially left open under
it are now also decided (2026-09-16): `scale` to 0 replicas is valid, not
"unreachable" (AD-13); a second `inject` on an already-faulted target is
rejected with 409, requiring `clear()` first (AD-18). Both remain
implementation-level questions, not open Standard questions.

### B5. Fault taxonomy

v3 fixes `inject(target, fault_type)` but not the set of valid `fault_type`
values. The Resilience Profile asks whether a slow or failed dependency
degrades or kills a service - which implies at least a slow fault and a
failure fault, but v3 does not enumerate them.

**Blocks:** Resilience Profile, Fault interface conformance.

**Status:** Decided for the Reference Benchmark, 2026-09-15 - exactly four
`fault_type` values: `latency`, `packet-loss`, `abort`, `cpu-stress`. Any other
value is a 400 per AD-13. See
[AD-14](../_bmad-output/planning-artifacts/architecture/architecture-CloudBench-2026-09-15/ARCHITECTURE-SPINE.md#ad-14--fault-taxonomy).

### B6. Standard versioning

How the Standard is versioned after v3, and how a benchmark declares which
version it targets.

### B7. Report format

The file format and structure of the Evaluator's output. v3 fixes what the
report must *distinguish* ([Evaluator §6](02-evaluator.md)) but not its form.

### B8. Behavior when Layer 1 fails

Whether the Evaluator stops at a conformance failure or attempts a Layer 2 run
clearly marked as built on unverified inputs.

### B9. Placement of the fault phase

Whether the Resilience measurement runs before, after, or interleaved with the
load ramp, and whether the ramp is repeated under each injected fault.

### B10. Evaluator implementation language

The Reference Benchmark is being built in Go. Whether the Evaluator is also Go
is not decided.

### B11. Cluster assumptions

What the Evaluator may assume about the cluster it runs against - Kubernetes
version, available metrics collectors, whether it provisions the cluster or is
handed one. Related to the Currency Profile's tooling-compatibility checks.

### B12. Reference Benchmark scope

How many services the Reference Benchmark has and what domain it models. Its
stated job is to prove the Standard is implementable; how much application it
needs to do that is undecided.

**Status:** Decided, 2026-09-15 - four domain services: `frontend` (stateless)
-> `catalog` (Redis cache + own Postgres) and `frontend` -> `checkout` ->
`orders` (own Postgres, async via NATS). See
[AD-6](../_bmad-output/planning-artifacts/architecture/architecture-CloudBench-2026-09-15/ARCHITECTURE-SPINE.md#ad-6--domain-scope).

### B13. Architecture Profile metrics on a cyclic topology

**Affects:** [The Standard §4.1](01-standard.md), every Architecture Profile
computed for a benchmark whose declared topology contains a cycle.

v3's Architecture Profile lists *dependency depth* and *critical paths* without
defining either, and says nothing about cycles anywhere. Both metrics assume an
acyclic graph: depth is unbounded on a cycle, and there is no unique critical
path through one. Nothing in v3 forbids a benchmark from declaring a cyclic
topology, so the Architecture Profile has a hole the first time one is
evaluated.

A candidate - not a decision - is to compute both over the **condensation**:
collapse each strongly connected component to a single node, which yields a DAG
by construction, measure depth and paths on that, and report the collapsed
components alongside (how many, and which services are in each) so the
collapsing is visible rather than silent. What this does *not* settle is what
depth across a collapsed component should count as, and whether a "critical
path" is a structural claim at all or a runtime one - the declared graph cannot
say which requests actually traverse which edges.

Choosing any of this adds a requirement v3 does not state, so it needs a v4 of
the locked definition, not an edit to a derived document.

**Status:** Open. Raised 2026-12-16 while establishing whether AD-22's no-cycle
rule had a downstream dependency; it does not, and the rule was relaxed
independently of this question - see
[AD-22](../_bmad-output/planning-artifacts/architecture/architecture-CloudBench-2026-09-15/ARCHITECTURE-SPINE.md).
