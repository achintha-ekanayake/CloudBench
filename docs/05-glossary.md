# Glossary

Terms are used with exactly these meanings throughout the project. Where two
terms are easy to confuse, the confusion is called out - several of them exist
specifically to remove an ambiguity.

---

**Benchmark application**
An application deployed to Kubernetes for the purpose of being measured
(Online Boutique, TeaStore, the Reference Benchmark). The subject of this
Standard.

**The Standard**
The specification defining what a benchmark application must expose to be
usable. Deliverable 1.

**The Evaluator**
The tool that checks a benchmark against the Standard and produces a report.
Deliverable 2. It evaluates benchmarks - never autoscalers or other tools that
*use* a benchmark.

**Reference Benchmark**
An application built to satisfy the Standard, proving the Standard is
implementable. Deliverable 3. It is an existence proof, not the definition.

---

**Layer 1 - Conformance**
The pass/fail gate: all five interfaces present *and behaving according to
their contracts*. The only pass/fail in the Standard.

**Layer 2 - Quality Profile**
The descriptive layer: Architecture, Resilience, Data Realism, Currency. Never
pass/fail, never scored, never combined.

**Profile**
A set of separate reported values. Deliberately not a score. The design
principle behind every result in this project: a single combined number hides
trade-offs and is easy to game.

**Behavioral contract**
A contract fixing the *operations* and their observable effects, leaving the
implementation free. Four of the five interfaces are behavioral.

**Data contract**
A contract fixing required *fields* rather than operations. Metadata is the
only one.

---

**Offered load** / **offered rate**
The rate of requests arriving at a service's boundary - from the Workload
interface directly or from an upstream caller. Per boundary, not global.

**Served throughput**
The rate a service actually **completes successfully**, read from the Metrics
interface.

> These two are never interchangeable. Every capacity number and every state
> classification uses **served throughput**. Using offered load silently
> inflates results - a service driven at 500 RPS that completes 320 RPS has a
> capacity of 320.

---

**Measured baseline**
Per-service latency and error rate observed directly by the Evaluator during
a short minimal-load phase. The **only** input to state classification.

**Normal Operating Envelope**
The band derived from the measured baseline by the Evaluator's own method,
inside which a service counts as HEALTHY. The method that derives it is an
[open decision](04-open-decisions.md#a2-statistical-method-for-the-normal-operating-envelope).

**Declared SLO**
The author's stated service-level objective, from the Metadata contract.
Reported as-is and labeled as a claim. **Never used to classify state** - an
author could declare a loose SLO to look unbreakable, and any rule consuming
it inherits that weakness.

**HEALTHY / DEGRADED / FAILED**
The three per-service states. Not a single break point.

**Soft ceiling**
The load at which a service reaches DEGRADED.

**Hard ceiling**
The load at which a service reaches FAILED.

**Termination condition**
What ends the load ramp. Explicitly *not* the first service reaching FAILED -
stopping there would hide every other service's ceiling. The exact condition
is an [open decision](04-open-decisions.md#a4-termination-condition-for-the-load-ramp).

**Capacity Profile**
Per service, per resource dimension: served throughput per CPU core, per GB,
and per replica - each computed at both the soft and hard ceiling, and always
reported alongside **raw resource allocation**.

**Raw resource allocation**
The CPU, memory, and replica count actually given to the cluster. Always
reported next to the normalized ratios, never replaced by them, because CPU is
not the only thing capacity depends on.

---

**`deploy` / `teardown`** (Lifecycle)
Control the **application's own running state**.

**`start` / `stop`** (Workload)
Control **traffic**.

> The Lifecycle interface deliberately avoids `start`/`stop`. One word meaning
> two different things is exactly the ambiguity this Standard exists to
> remove.

---

**Realism evidence**
Published production data (e.g. large-scale trace studies) optionally shown
*alongside* the Architecture Profile as context. Supporting evidence only.
**Realism is never defined as distance from a reference company's numbers.**

**Shelf life** (Currency Profile)
The Maintenance / Currency Profile describes the benchmark at the time it was
checked and expires. Every Currency result carries its measurement date.
