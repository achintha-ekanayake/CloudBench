# Reference Benchmark

**Deliverable 3 of 3.** An application built to satisfy the Standard, proving
the Standard is implementable.

**Status:** Documentation stage. No implementation yet - this directory holds
the component's scope and constraints only.

---

## Purpose

This is an **existence proof**. Its job is to demonstrate that a benchmark
application can expose all five Standard interfaces and honour their
contracts.

It is explicitly **not** the definition of the Standard. If the Reference
Benchmark and [the Standard](../docs/01-standard.md) disagree, the Standard is
correct and this implementation is the bug. The Standard must never be
narrowed to whatever this implementation happens to do.

## What It Must Expose

All five interfaces, behaving according to their contracts -
see [The Standard §3](../docs/01-standard.md#3-layer-1--the-five-interfaces):

| Interface | Kind | Operations |
|---|---|---|
| Metadata | Data contract | service list, dependency topology, declared SLO per service, declared resource requirements |
| Metrics | Behavioral | `list_services`, `get_metrics`, `get_resource_usage` |
| Workload | Behavioral | `start`, `stop`, `set_rate`, `get_status` |
| Lifecycle | Behavioral | `install`, `deploy`, `scale`, `teardown`, `status` |
| Fault | Behavioral | `inject`, `clear`, `status` |

Points that are easy to get wrong and are checked behaviorally:

- **Metrics reports per service**, not only at the front door.
- **Offered rate and served throughput are two distinct values.** Reporting
  the same number for both does not satisfy the contract.
- **`scale` actually changes the replica count**, observably through
  `get_resource_usage`.
- **Lifecycle uses `deploy`/`teardown`**, not `start`/`stop` - those belong to
  Workload and mean traffic.
- **`clear` restores the target** to its pre-injection condition.

## Implementation

**Language:** Go.

Nothing else about the internals is constrained. The Standard does not
restrict language, framework, database, or messaging system - only the five
contracts. That freedom is a property of the Standard, and this
implementation exercising it is part of what the existence proof demonstrates.

## Driving a Load Profile

`cmd/profile-runner` is a standalone CLI that runs a multi-stage load profile
against an already-deployed benchmark. It is a pure client of the control
plane's Workload HTTP API (`start`, `set_rate` once per stage, `stop`, plus
`GET /api/workload/status` to read each stage's achieved rate) and is never
deployed into the cluster. It is a prototype of the future Evaluator's
load-ramp driver, not the Evaluator itself.

Run it from this directory (the Go module root):

```sh
go run ./cmd/profile-runner \
  --control-plane-addr http://localhost:8080 \
  --profile ramp-hold-spike.yaml \
  --output run-1.json
```

| Flag | Meaning |
|---|---|
| `--profile` | A YAML profile file. Repeat it to chain several files back-to-back as one continuous run: one `start`, every stage in order across all files, one `stop`, no restart in between. Required. |
| `--control-plane-addr` | Base URL of the control plane. Default `http://localhost:8080`. |
| `--output` | Where to write the results file. Default `profile-result-<UTC timestamp>.json` in the current directory. |

Ctrl-C (or SIGTERM) ends the run early, still calls `stop`, and exits
cleanly. Every profile file is validated before the first HTTP call, so a
malformed profile never starts the generator.

### Profile format

A profile is a list of `stages`. Each entry is exactly one of:

| Entry | Meaning |
|---|---|
| `{rate, duration}` | Hold `rate` requests/second for `duration` (a Go duration such as `30s` or `5m`). |
| `hold: {rate, duration}` | Same as a raw stage, named for readability. |
| `spike: {rate, duration}` | Same as `hold`, named to mark a deliberate brief burst. |
| `ramp: {from, to, duration, steps?}` | A linear change from `from` to `to` over `duration`, expanded into `steps` evenly spaced stages (default 10, at least 2, at most 10000). The first is exactly `from`, the last exactly `to`. |

```yaml
stages:
  - ramp:              # 10 -> 200 req/s over 5 minutes, in 10 even steps
      from: 10
      to: 200
      duration: 5m
  - hold:              # steady at 200 req/s for 2 minutes
      rate: 200
      duration: 2m
  - spike:             # brief burst
      rate: 500
      duration: 10s
  - rate: 20           # a raw stage works alongside the named ones
    duration: 1m
```

Every rate must be greater than 0. Unknown keys are rejected, so a typo such
as `step` for `steps` is an error rather than a silently different schedule.
The named entries are only shorthand: they expand into the same list of
`{rate, duration}` stages a hand-written profile would contain.

### Results file

After the run, one JSON file names the profile files and lists every stage
that actually ran, in order:

```json
{
  "profile_files": ["ramp-hold-spike.yaml"],
  "stages": [
    {
      "configured_rate": 10,
      "achieved_rate": 9.8,
      "start_time": "2026-09-21T14:02:11.120+05:30",
      "end_time": "2026-09-21T14:02:41.120+05:30"
    }
  ]
}
```

Use the start and end times to line a stage up against `get_metrics` or
Prometheus afterward. The file deliberately holds no latency, error-rate, or
throughput: that is Metrics' job, and this is only the index into it.

- `achieved_rate` is what the generator itself reported firing during the
  stage. If it is well below `configured_rate`, the generator hit its own
  concurrency limit rather than the target service being slow.
- It is `0` if the stage was cut short by an interrupt, or if reading the
  status endpoint failed (the failure is logged to stderr). Zero does not
  always mean the generator fired nothing.
- A run that fails or is interrupted part-way still writes a file for the
  stages that completed. A run that never gets past `start` writes none.

## Deliberately Undecided

Recorded in the [Open Decisions register](../docs/04-open-decisions.md), not
answered here:

- **Interface transport** (B1) - until this is fixed, "expose the Metrics
  interface" has no single concrete meaning to build against.
- **Metadata format** (B2) - where the declaration lives and in what schema.
- **Units and measurement windows** (B3) - what `get_metrics` actually returns.
- **Error semantics** (B4) - behavior when an operation cannot be satisfied.
- **Fault taxonomy** (B5) - which `fault_type` values this benchmark supports.
- **Scope** (B12) - how many services, and what domain they model.

B1, B2, and B3 block implementation. B12 shapes it.

## Related Documents

- [Locked Definition v3](../docs/00-locked-definition-v3.md) - source of truth
- [The Standard](../docs/01-standard.md) - what this must satisfy
- [Open Decisions](../docs/04-open-decisions.md)
