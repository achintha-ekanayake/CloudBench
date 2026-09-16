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
silently. **None of them has been answered.** Each needs an explicit decision
before the corresponding implementation work can start.

### B1. Interface transport / wire form

v3 fixes the operations of the five interfaces but not how they are invoked -
HTTP, gRPC, a CLI, or a Go interface a plugin implements. Until this is
decided, "expose the Metrics interface" has no single concrete meaning, and
the Evaluator cannot be written against it.

**Blocks:** Evaluator implementation, Reference Benchmark implementation.

### B2. Metadata format

Where the Metadata data contract lives (file in the repo, endpoint served by
the benchmark, cluster resource) and in what schema.

**Blocks:** Architecture Profile computation, conformance checking.

### B3. Units and measurement windows

Latency (which percentiles?), error rate (over what window?), offered rate and
served throughput (per second, averaged over how long?), CPU (cores?
millicores?), memory (GB? GiB?).

Without fixed units and windows, two conforming benchmarks can report
incomparable numbers while both satisfying the contract.

**Blocks:** Capacity Profile comparability.

### B4. Error and failure semantics of interface operations

What a conforming implementation does when an operation cannot be satisfied -
`scale` to a replica count the cluster cannot provide, `inject` with an
unsupported fault type, `get_metrics` for an unknown service id.

**Blocks:** Behavioral conformance checking (a check needs a defined
expectation for the failure path, not only the success path).

### B5. Fault taxonomy

v3 fixes `inject(target, fault_type)` but not the set of valid `fault_type`
values. The Resilience Profile asks whether a slow or failed dependency
degrades or kills a service - which implies at least a slow fault and a
failure fault, but v3 does not enumerate them.

**Blocks:** Resilience Profile, Fault interface conformance.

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
