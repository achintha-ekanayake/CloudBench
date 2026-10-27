# Warm-up presets

One Helm values file per warm-up arm, applied with `-f`:

```sh
helm upgrade --install cloudbench-benchmark deploy/helm/cloudbench-benchmark \
  -f deploy/helm/cloudbench-benchmark/presets/off.yaml
```

| Preset | State | What it is |
|---|---|---|
| `off.yaml` | **shipped** | The dial off, written out explicitly so a control arm is named like every other arm. Needs no measurement: it asserts the absence of a curve. |
| `go-like` | not yet measured | Go `catalog`'s own warm-up curve. |
| `node-like` | not yet measured | Node `catalog`'s curve. |
| `jvm-like` | not yet measured | Java Spring Boot `catalog`'s curve — the slowest, and the interesting case for an autoscaler. |

**Why three files are missing rather than estimated.** A preset is a table of
*measured* points. `values.yaml` ships no ramp point for the same reason:
a delay figure nobody measured makes an experiment report a delay that was
never real. The measurement procedure is
`Benchmark/calibration/run-calibration.sh`, its subjects are the four
`catalog` runtimes of Story 8.6, and the progress and findings live in
`_bmad-output/specs/spec-autoscaler-readiness/stories/7-calibration-runs-and-presets.md`.
Until a runtime has been measured, its file does not exist — an absent file
is an honest "not known yet" where a plausible-looking one is not.

## Writing your own

The dial is fully configurable and has been since Stories 8.4 and 8.11 —
you do not need a shipped preset to use it. Copy the shape below into your
own values file and set the figures you want:

```yaml
catalog:                        # frontend, catalog and checkout only
  warmup:
    enabled: true
    startupDelay: 5s            # holds every ramp at its first point
    startupBurn: 2s             # CPU-SECONDS, not wall clock; optional
    cpu:                        # MANDATORY once enabled
      rampByTime:
        - {at: 0s,  capacity: 0.25}
        - {at: 45s, capacity: 1.0}
    requestTime:                # optional, never the only knob
      rampByTime:
        - {at: 0s,  capacity: 0.5}
        - {at: 20s, capacity: 1.0}
```

The figures above are **illustrative, not measured** — that is why they
live in a code block here and not in a file you can apply by accident.

What the render refuses, every case of it silent otherwise: fewer than two
points on an axis; `capacity` outside (0, 1] or quoted; `at` not strictly
increasing; `capacity` decreasing; a last point other than exactly 1 (every
ramp must converge to warm); a ramp whose every point is capacity 1 (a
legal no-op); `rampByRequests` without `rampByTime` beside it; a
`requestTime` ramp with no real `cpu` ramp beside it; any unknown key at any
level; and a `startupBurn` whose wall-clock cost exceeds that service's own
tighter probe budget (~3 CPU-seconds at the shipped 250m limit). The rules
are enforced twice — at render time by `templates/_warmup.tpl` and again at
pod startup by `internal/warmup`'s strict loader — so neither a values file
nor a hand-written ConfigMap can get a bad curve into a pod. The full
rationale for every key is in `values.yaml`'s "Warm-up dial" header.

## What a measured preset must carry

Each one records the runs behind it, because a figure whose provenance is
unknown is indistinguishable from an invented one: the run ids, the runtime
and image digest, the offered rate, the **CPU limit it was measured at**
(a preset calibrated at 250m describes 250m), and the conditions the
operator declared. A curve measured at one CPU limit does not transfer to
another.

## Known constraint, from the pilot (2026-10-27)

A cold JVM at the chart's 250m limit cannot start while the cluster is
under calibration load: `/healthz` exceeds the kubelet's default 1s probe
timeout while the JVM is still JIT-compiling, and the pod is killed by its
liveness probe before it ever serves. In a quiet cluster the same image is
Ready in ~51s with no restarts. Measuring `jvm-like` therefore needs the
liveness runway widened through `catalog.probes.*` for the duration of the
run — which is reachable precisely because Story 8.11 moved those fields
into `values.yaml`. This is the fourth appearance of the
startup-step-versus-liveness-probe race in this project, and the first
caused by a runtime being genuinely slow rather than a chart timing being
stale.
