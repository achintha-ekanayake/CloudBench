# Epic 6 Context: Inject and Clear Controlled Faults

<!-- Compiled from planning artifacts. Edit freely. Regenerate with compile-epic-context if planning docs change. -->

## Goal

An operator can inject a configurable fault (`latency`, `packet-loss`, `abort`, `cpu-stress`) into a named domain service and clear it, restoring the service to its exact pre-injection condition. This is the benchmark's Fault capability — it lets the future Evaluator observe how the topology behaves under controlled failure. This epic requires Epic 4 (Metrics) to be in place so a fault's effect is demonstrable (e.g. a latency or error-rate change); it benefits from, but does not require, Epic 5 (Workload) generating load during the fault.

## Stories

- Story 6.1: Inject a fault
- Story 6.2: Clear a fault
- Story 6.3: Check fault status

## Requirements & Constraints

- The Fault interface exposes exactly three operations: `inject(target, fault_type)`, `clear(target)`, `status(target)`.
- `inject` must produce an observably measurable effect (visible via Metrics), and `clear` must restore the target to its exact pre-injection condition.
- `fault_type` accepts exactly four values: `latency`, `packet-loss`, `abort`, `cpu-stress`. Any other value is a 400 error.
- `target` is always a domain service's literal Kubernetes Service name (`frontend`, `catalog`, `checkout`, `orders`) — never an individual pod, and never a datastore or the control-plane itself. Any non-domain target on `inject`/`clear`/`status` returns 404.
- The benchmark itself must never self-classify service health from a fault's effect — that judgment belongs to the future Evaluator, not this epic's code.
- This is an existence proof, not the Standard's definition — behavior should not be over-narrowed beyond what these stories specify.

## Technical Decisions

- **Mechanism:** A small privileged per-node DaemonSet (Chaos-Mesh-`chaos-daemon`-like pattern) applies faults by `nsenter`-ing into the target pod's network namespace. No service-mesh sidecar is required for any domain service.
  - `latency` and `packet-loss`: tc/netem.
  - `abort`: iptables DROP/REJECT rules.
  - `cpu-stress`: `stress-ng` run in an ephemeral debug container sharing the target pod's PID namespace.
- **Target resolution:** `inject()` fans out to every pod currently backing the target Service at the moment of injection, and the control-plane records that exact pod set (snapshot semantics — a pod that scales up after injection is not retroactively faulted).
- **Clear semantics:** `clear()` reverses the fault only on the recorded pod set. A recorded pod that no longer exists (e.g. scaled down since injection) is a silent no-op for that pod, not an error — the call still succeeds for the remaining pods.
- **Fault stacking:** One active fault per target at a time. `inject()` on a target with an already-active fault returns a 409 — the operator must `clear()` first.
- **Zero-pod target:** `inject()` on a target currently backing zero pods succeeds trivially, recording an empty pod set.
- **Partial injection failure:** If the DaemonSet applies the fault to some but not all recorded pods, the control-plane reverses whatever it did apply before returning the failure response — all-or-nothing from the caller's perspective, no partial-application state to track.
- **`clear()` on a fault-free target:** No-op success, not an error — matches `status()`'s empty-result case.
- **`status(target)`:** Reports the active `fault_type`, scoped to currently-existing pods from the recorded set; empty/clear result (not an error) when nothing is active.
- **Out of scope (explicitly deferred):** If a recorded pod survives a fault but its container restarts in place (resetting tc/netem/iptables state without the pod being evicted), the control-plane does not detect or re-apply the fault. A wider fault taxonomy (DNS faults, disk faults, etc.) beyond the four listed types is also deferred.
- **Error envelope:** All failures return the matching HTTP status code (404 unknown/non-domain target, 400 invalid `fault_type`, 409 already-faulted target) with body `{"error":{"code":"...","message":"..."}}`. No endpoint returns HTTP 200 on failure.
- **Naming:** `target` values are always the literal Kubernetes Service name — no Helm fullname prefixing, no separate ID scheme.
- **Ownership boundary:** Only the control-plane binary calls the Kubernetes API, Helm, Prometheus's query API, or tc/netem. Domain services carry no Fault-related code.
- **Relevant source layout:** Fault HTTP handler lives under the control-plane's `api/fault` port; the tc/netem adapter lives in `internal/controlplane/faultinject`.

## Cross-Story Dependencies

- Requires Epic 4 (Metrics) to demonstrate a fault's effect (e.g. `get_metrics`'s p95 latency rising after `inject("catalog", "latency")`).
- Benefits from, but does not require, Epic 5 (Workload) running to generate load during a fault.
- Story 6.2 (clear) and Story 6.3 (status) both depend on Story 6.1's pod-set recording behavior.
