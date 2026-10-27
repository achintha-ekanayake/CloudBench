# Reference Benchmark

**Deliverable 3 of 3.** An application built to satisfy the Standard, proving
the Standard is implementable.

**Status:** Implemented. The control plane and four-service data plane expose
all five interfaces; see [ARCHITECTURE.md](ARCHITECTURE.md) for the shape of
the system.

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

## Guarding a Run: the Autoscaler-Owned Flag

While an autoscaler under test is driving a run it must be the only writer of
`replicas` (SPEC-autoscaler-readiness CAP-5). Nothing enforced that before:
`lifecycle scale` and `scaleout-recorder --scale-to` both patched replicas
whenever asked, so an operator, a leftover script or a calibration tool could
silently corrupt a run — and the resulting data looked like the autoscaler's
own decision.

The autoscaler-owned flag is a marker you set for the duration of a run. While
it is set, every caller of Lifecycle's `scale` is refused — the CLI's
`lifecycle scale` and `scaleout-recorder --scale-to` alike, because the guard
sits in the one scale path they share:

```sh
control-plane lifecycle autoscaler-owned set --note "drake run 17"
# ... the autoscaler under test drives the run ...
control-plane lifecycle autoscaler-owned clear
```

| Verb | Effect |
|---|---|
| `set` | Marks `replicas` as autoscaler-owned, recording when, plus an optional `--note`. Setting while already set succeeds and leaves the existing marker entirely alone — both its timestamp and its note, so a second `set`'s `--note` is reported but not recorded. |
| `clear` | Removes the marker. Clearing while already clear succeeds. |
| `status` | Reports whether the flag is set, since when, and any note. |

Both mutations are idempotent, so a run script can set at the start and clear
at the end without ever branching on the current state.

A refused scale fails with AD-13's 409 envelope under the code
`autoscaler_owned`, naming the marker and when it was set so you know what to
clear. The refusal happens before the lifecycle lock is acquired and before any
patch, so a refused scale leaves `.spec.replicas` untouched and never churns
the lock. There is deliberately **no `--force` override** — a guard the same
CLI could wave away would protect nothing.

**What the flag does not cover.** It guards `scale`, not every route by which
`replicas` can change. A chart-driven rollout — `lifecycle deploy`, or a
`helm upgrade` — still applies whatever replica counts the chart carries, and
`lifecycle teardown` deletes the namespace and the marker along with it. Both
stay permitted while the flag is set, by design: CAP-5 scopes the refusal to
`scale`. So treat a deploy or a teardown during a run as a replica-mutating
event this flag will not stop.

The flag is a ConfigMap (`cloudbench-autoscaler-owned`, in the benchmark's
namespace) rather than process state, so it survives a control-plane restart, a
second client sees the same answer, and you can inspect it with `kubectl`. Its
state is also reported by `lifecycle status` and by `GET
/api/lifecycle/status`, as `autoscalerOwned` plus `autoscalerOwnedSince` when
that is known. Reading it is unrestricted; setting and clearing are CLI-only,
like the other cluster-mutating lifecycle verbs. A marker whose own timestamp
is missing or unreadable still counts as owned and still refuses the scale —
presence is the signal, and treating a corrupt marker as permission to scale is
the one failure this flag exists to prevent.

## Measuring Scale-Out Delay

`cmd/scaleout-recorder` is a standalone CLI that records, per pod, when it was
created, scheduled, had its containers started, became Ready and became
**warmed**, so a scale-out's delay can be measured
(SPEC-autoscaler-readiness CAP-3). Like `profile-runner` it runs outside the
cluster on your kubeconfig and is never deployed into it.

It reads each pod's `/metrics` directly through the API server's pod-proxy
subresource, which is what makes a one-second sampling cadence and per-pod CPU
possible: Prometheus scrapes every 5s and its ingestion allowlist keeps only
the three `cloudbench_*` series, so `process_cpu_seconds_total` never reaches
it, and metrics-server resolves at roughly 15s. Nothing here queries
Prometheus.

"Warmed" is not a guess and has no defaults: a pod is warm when its own p95
latency and served-rate-per-CPU are within the configured tolerances of the
**median warm pod**, or of a **supplied warm baseline** when fewer than two
pods are warm (a cold release, a scale from zero, a single-pod calibration
run). Every figure comes from a threshold artifact you pass in, and the tool
ships none of its own — measured presets are Story 8.7's job. The judgement
itself lives in `internal/warmjudge` and is shared with the episode reset, so
the two can never disagree (CB AD-24).

Run it with the benchmark already deployed and traffic flowing:

```sh
go run ./cmd/scaleout-recorder \
  --thresholds thresholds.yaml \
  --service catalog \
  --duration 2m \
  --conditions image-cached,node-idle,one-pod-at-once \
  --scale-to 3 \
  --output-dir ./run-1
```

| Flag | Meaning |
|---|---|
| `--thresholds` | The YAML threshold artifact below. Required — there are no default tolerances and no default baseline. |
| `--service` | The service whose pods to record, matched on the `app.kubernetes.io/name` label. Required. |
| `--duration` | How long to record, as a Go duration. Required. |
| `--interval` | Sampling cadence. Default `1s`. Must not exceed the artifact's `window`, or no verdict would ever read a full window. |
| `--conditions` | Comma-separated condition names recorded verbatim into every row (image-cache state, node load, how many pods started at once). Declared by you: the tool has no honest way to measure them. |
| `--scale-to` | Optionally scale `--service` to this replica count once the pre-scale baseline is recorded. **Calibration runs only** — the [autoscaler-owned flag](#guarding-a-run-the-autoscaler-owned-flag) refuses this scale with 409 `autoscaler_owned` during a real autoscaler run, which is expected. |
| `--output-dir` | Where to write the two JSONL files. Default the current directory. An existing file is never overwritten. |
| `--kubeconfig` | Path to the kubeconfig. Defaults to the usual discovery (`KUBECONFIG`, then `~/.kube/config`). |

Two files are written, one JSON object per line, flushed as the run proceeds
so an interrupted run still parses to its last complete line:

- **`scaleout-events-<service>-<timestamp>.jsonl`** — one row per pod per
  event, in CB AD-24's four-stage vocabulary (`pending`, `starting`,
  `ready-warming`, `warm`). Rows carry `source: measured` for this tool's own
  judgement and `source: declared` for the warm-up dial's own marker, read
  from the pod's logs. The declared marker is recorded *beside* the measured
  verdict to be validated against it, never substituted for it.
- **`scaleout-samples-<service>-<timestamp>.jsonl`** — the raw per-pod series,
  written before any judgement is applied: cumulative counters plus the
  derived rate, CPU and p95, with both seconds-since-start and request count.
  **This file alone is enough to re-apply different thresholds offline**, which
  is the point of keeping it. In the derived fields, `-1` means "not derivable
  at this tick" (no second scrape yet, a gap, or a counter reset) and `0` means
  a measured zero.

Ctrl-C (or SIGTERM) ends the run early and still writes the close-out rows. A
pod that never reaches warm is reported as `never-warmed` with what it was
judged against — that is a finding, not a tool failure, so the run still exits
zero.

### Threshold artifact format

Every field is mandatory; a partially-filled file is rejected before any
cluster call, naming the first field at fault. The figures below are
illustrative — **do not treat them as defaults**.

```yaml
window: 10s                 # how much of each pod's series one verdict reads
latencyEpsilon: 0.15        # fraction above the warm p95 still counted warm
ratePerCPUEpsilon: 0.15     # fraction below the warm rate-per-CPU still warm
warmBaseline:               # governs whenever fewer than 2 pods are warm
  p95LatencyMs: 12.0
  servedRatePerCPU: 40.0
  recordedFrom: "run-2026-10-27-catalog-go"   # names the run these came from
```

`recordedFrom` is required because a baseline whose provenance is unknown is
indistinguishable from an invented number. The same artifact is what the
episode reset reads, so one file governs both.

## Driving a Load Profile

`cmd/profile-runner` is a standalone CLI that runs a multi-stage load profile
against an already-deployed benchmark. It is a pure client of the control
plane's Workload HTTP API (`start`, `set_rate` once per stage, `stop`, plus
`GET /api/workload/status` to read each stage's achieved rate) and is never
deployed into the cluster. It is a prototype of the future Evaluator's
load-ramp driver, not the Evaluator itself.

The control plane's Service is cluster-internal, so make it reachable first,
for example with a port-forward (the Service is `control-plane`, port 8080):

```sh
kubectl port-forward -n <namespace> svc/control-plane 8080:8080
```

Save the example profile below as `ramp-hold-spike.yaml`, then run the runner
from this directory (the Go module root):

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

#### How short a stage can usefully be

The generator imposes two floors on how briefly a rate can be held. Neither is
rejected -- a replayed trace is legitimately made of very short stages -- but
the runner prints a warning for each before the run starts, naming the profile
entry it came from.

| Floor | Why | What happens below it |
|---|---|---|
| One request interval (`1/rate`) | Each `set_rate` restarts the generator's pacing epoch, so a stage's first request is not due until a full interval has passed. | The stage fires **no requests at all**. |
| The generator's wake period (100ms) | The pacing loop polls for a rate change at most that often. | The stage may end before its rate is ever noticed, so the **previous** stage's rate runs instead -- while the results file still records the stage as having run at its own. |

A ramp is where this bites unannounced, because the sub-stage durations come
from the step count rather than from anything you wrote: `ramp: {from: 1, to:
10, duration: 10s}` is ten 1s sub-stages, and its first asks 1 req/s for 1s --
exactly on the first floor. The same ramp with `steps: 100` is 100ms
sub-stages, which fire nothing at all below 10 req/s. If a ramp's slow end
matters, give it a longer duration or fewer steps so that
`duration/steps > 1/from`.

Separately, the first stage's rate reaches the generator just *after* `start`,
never before: `set_rate` is rejected while the generator is stopped, so the
order cannot be swapped. `start` does not reset the rate a previous run left
configured, so a second run briefly offers that old rate until the first
`set_rate` lands. The per-stage status sample reports it when the window is
wide enough to matter.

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
      "end_time": "2026-09-21T14:02:41.120+05:30",
      "source_file": "ramp-hold-spike.yaml",
      "source_entry": 1
    }
  ]
}
```

`source_file` and `source_entry` name the profile entry a stage came from, so
an expanded stage can be traced back to what you wrote: every sub-stage of a
ramp carries the one entry number of that ramp. They are omitted for a stage
with no recorded origin.

Use the start and end times to line a stage up against `get_metrics` or
Prometheus afterward. The file deliberately holds no latency, error-rate, or
throughput: that is Metrics' job, and this is only the index into it.

- `achieved_rate` is what the generator itself reported firing during the
  stage. If it is well below `configured_rate`, the generator's bound on
  in-flight requests was reached and it dropped sends, so the offered load was
  lower than configured. A slow or hung target is a common cause, because it
  keeps requests in flight; treat a low value as "the configured rate was not
  actually offered", then check Metrics to see why.
- Above roughly 1000 requests per second the generator sends small
  back-to-back bursts about once per millisecond rather than evenly spaced
  requests; the average rate still matches `configured_rate`. A single burst
  sends at most the in-flight bound (1000 requests). A send dropped because
  the bound was full is not logged or reported anywhere else: it shows up only
  as `achieved_rate` falling below `configured_rate`.
- It is `0` if the stage was cut short by an interrupt, or if reading the
  status endpoint failed (the failure is logged to stderr). Zero does not
  always mean the generator fired nothing.
- A run that fails or is interrupted part-way still writes a file for the
  stages it recorded. An interrupted stage is included, with its `end_time`
  at the moment of the interrupt (not the configured duration) and
  `achieved_rate` `0`. If no stage was recorded at all - `start` failed, or
  the first `set_rate` failed or was interrupted - no file is written.

## Design Decisions

The questions that once blocked implementation - interface transport (B1),
metadata format (B2), units and measurement windows (B3), error semantics
(B4), fault taxonomy (B5), and scope (B12) - were decided during the
Reference Benchmark's architecture design. They are recorded, dated, in the
[Open Decisions register](../docs/04-open-decisions.md), each pointing at the
architecture decision that settled it. Unless a decision says otherwise, it
binds this implementation only; the Standard-level question can stay open.

## Related Documents

- [Locked Definition v3](../docs/00-locked-definition-v3.md) - source of truth
- [The Standard](../docs/01-standard.md) - what this must satisfy
- [Open Decisions](../docs/04-open-decisions.md)
