# Warm-up presets

One Helm values file per warm-up arm, applied with `-f`:

```sh
helm upgrade --install cloudbench-benchmark deploy/helm/cloudbench-benchmark \
  -f deploy/helm/cloudbench-benchmark/presets/off.yaml
```

| Preset | State | What it is |
|---|---|---|
| `off.yaml` | **shipped** | The dial off, written out explicitly so a control arm is named like every other arm. Needs no measurement: it asserts the absence of a curve. |
| `go-like.yaml` | **shipped, measured 2026-10-28** | The fast-runtime class, measured on Go `catalog` with Python `catalog` as corroboration. Deliberately shallow: a Go pod reads 0.97 of a warm pod the first instant that figure is derivable, so there is no deep ramp to encode. |
| `node-like.yaml` | **shipped, measured 2026-10-28** | Node `catalog`'s curve, from five runs — a real climb from 0.53 to parity in ~3.6 minutes. **Node is a slow-warming runtime**, which this table used to imply it was not. |
| `jvm-like.yaml` | **shipped, measured 2026-10-28** | Java Spring Boot `catalog`'s curve, from five runs — the slowest, an S-curve flat near 0.11–0.37 for ~230s before climbing steeply to parity at ~6.3 minutes. The interesting case for an autoscaler. |

**All four presets are now measured and shipped.** `node-like` and `jvm-like`
carry five repeats rather than three, because they are the two that encode an
actual delay figure rather than a bound — and that mattered: three repeats put
Node's run-to-run spread at 9.8% of the mean, five put it at **55.9%**. Read
`node-like`'s 215.6s as a central value with wide spread, not a figure good to
the second; its own header says so, and cites the literature that says a
tiered JIT behaving this way is the norm rather than a measurement fault.

**Tolerance**, used by the overlay reports in
`Benchmark/calibration/overlays/`:
`max(20% of the mean gap, half the window, half the observed range)` —
±30s `go-like`, ±60s `node-like`, ±75s `jvm-like`. The third term was added
after five repeats showed Node's real spread, because the two-term rule had
left the tolerance tighter than the measurement could itself hit.

**One limit of the one-preset-per-class decision, stated plainly.** Python
measures ~18.5s faster than `go-like` declares. Both figures are upper
bounds and 7.5s is consistent with "at most 26s", so the overlay reports it
as `within-bound` — but a researcher dialling Python with `go-like` gets a
warm-up slower than real Python. If that matters for your experiment,
measure Python and write your own values file; the dial has never needed a
shipped preset.

**Read `go-like` as a bound, not a figure.** Its mean Ready-to-warmed gap is
26.2s with a run-to-run range of 62.3% of the mean, against a 60s measurement
window. A gap that is 0.44 of its own window is dominated by the measuring
estimator settling rather than by the pod warming. The overlay tolerance for
every preset follows one rule — `max(20% of the measured gap, half the
window, half the observed run-to-run range)` — which for the fast class
collapses to the window floor, correctly saying the instrument cannot do
better.

**Why a missing file is better than an estimated one.** A preset is a table of
*measured* points. `values.yaml` ships no ramp point for the same reason:
a delay figure nobody measured makes an experiment report a delay that was
never real. The measurement procedure is
`Benchmark/calibration/run-calibration.sh`, the derivation from a run to the
table below it is `Benchmark/calibration/derive-preset.py` (and which runs may
be cited at all is `Benchmark/calibration/runs/citable.txt`, not a glob), its
subjects are the four `catalog` runtimes of Story 8.6, and the progress and
findings live in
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

What the render refuses — each of these would otherwise fail silently: fewer than two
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

## Known constraint: the JVM, the probe, and why the rate is 200 req/s

Two separate JVM limits were measured at the chart's 250m, and only one of
them has a workaround.

**Startup under load — worked around.** A cold JVM cannot start while the
cluster is under calibration load with the chart's own probe timings:
`/healthz` exceeds the kubelet's default 1s probe timeout while the JVM is
still JIT-compiling, and the pod is killed by its liveness probe before it
ever serves. In a quiet cluster the same image is Ready in ~51s with no
restarts. Widening the liveness runway through `catalog.probes.liveness`
(`initialDelaySeconds` 180, `failureThreshold` 6 — reachable precisely
because Story 8.11 moved those fields into `values.yaml`) lets a second pod
reach Ready in 52s under load with no restarts, which is what every scale
run needs.

**Saturation — not worked around, and the reason for the offered rate.**
That same widening does *not* keep a warm, already-serving JVM alive once it
saturates. `initialDelaySeconds` only delays the first probe and
`failureThreshold` merely sets how many consecutive failures are tolerated,
so a pod whose `/healthz` is continuously over budget still dies — observed
twice at `exitCode 137`, with `Liveness probe failed: ... context deadline
exceeded` followed by `failed liveness probe, will be restarted`. The field
actually being exceeded is `timeoutSeconds`, which this chart's probe block
deliberately does not expose: it carries exactly `initialDelaySeconds`,
`periodSeconds` and `failureThreshold`. Worse, a restart resets the counters
the scale-out recorder samples, so a saturated JVM is not merely slow to
measure but unmeasurable.

A JVM pod at 250m sustains **200 req/s** and saturates at 250 (measured:
150 → 150.0 achieved, 200 → 200.0, 250 → 201.3). Held at 350 it falls
further behind the longer it runs. **200 req/s is therefore the offered rate
for every calibration run**, chosen so that one rate, one CPU limit and one
probe spec hold across all four runtimes — Go, Node and Python have ample
headroom there, having used only 0.112, 0.089 and 0.201 of 0.25 cores at
350 req/s.

This is the fifth appearance of the startup-step-versus-liveness-probe race
in this project (epic-2 Finding A, epic-3 Finding A, AD-26's own guard, and
this story's Stage 0), the first caused by a runtime being genuinely slow
rather than a chart timing being stale, and the first where the probe kills
a pod that is already warm and serving.

## Presets dial `catalog` only; the three-service configuration is not validated

Until 2026-10-29 every preset here carried a `warmup` block for `frontend`,
`catalog` **and** `checkout`, so `helm upgrade -f <preset>.yaml` put three
dials on one request path. The three measured presets now dial `catalog`
alone — the configuration the measurements below actually validate — and
carry the other two services as commented aliases of the same curve, so
restoring the old behaviour is a deliberate two-line edit rather than the
default. (`off.yaml` still names all three: it asserts the absence of a
curve, and asserting it for one service only would be a narrower claim than
the control arm needs.) `internal/warmup`'s own `observe` comment says what
three dials on one path means:

> a dialled catalog inflates frontend's `s`, and therefore frontend's own
> burn, even with frontend's dial left at a mild factor; **a run that dials
> two services on the same edge is not two independent treatments**

Measured, 2026-10-29 (Story 8.7, Findings 24b and 25; Findings 23 and 24 record two readings that were withdrawn):

| configuration | result |
|---|---|
| `go-like`, three services | `exceeds-bound` +36.28s, worst point deviation 0.113 (run `20261028T124100Z`) |
| `go-like`, `catalog` only | `within-bound` +24.24s, worst point deviation 0.195 (run `20261028T224206Z`). Still below the instrument's resolution: 48.74s against a 26.2s dial-off mean whose own 3-rep range is 16.32s |
| **`jvm-like`, `catalog` only** | **`within-tolerance`** — 400.73s measured against 371.5s declared, +7.9% under the *equality* test, in **one run** |
| `jvm-like`, three services | **service died.** 85 requests served in 25 minutes, 308 failed scrapes, all pods at ~100 rate-per-CPU against ~3200 |

**So: the dial is validated for one dialled service with a curve large
enough to resolve.** That is now what the presets ship, which is the whole
reason they were narrowed — a default that disagrees with the only
validated run is worse than a warning telling you not to use it. Uncomment
`frontend` and `checkout` and you are in the unvalidated configuration, and
at a low first capacity (`jvm-like`'s 0.11) you should expect the request
path to collapse rather than slow down. If an experiment needs more than
one dialled service, widen the CPU limit and re-derive rather than taking
these curves across three dials.

Note the asymmetry the table above makes visible: `catalog`-only is
validated for `jvm-like` in **one** run, and for `go-like` only as a bound
the instrument cannot resolve. One dialled service is the configuration
with evidence behind it, not a configuration with much evidence behind
it.

**Expect a flatter curve than you configure.** On the validated run the
delivered capacity ran above configured through the low range — `0.11`
delivered about `0.25` at the first *measured* instant — and −0.03 to −0.09
below it near the top. The ramp's own `at: 0s` falls before the pod is Ready
and is therefore not measured at all; an earlier version of this table read
a figure there by extrapolation, which is withdrawn. The burn is sized from an EWMA of the inner handler's duration while
served-rate-per-CPU is set by the pod's total per-request CPU, which
accounts for the sign and most of the magnitude. A preset's `capacity`
numbers are therefore a *control input*, not a promise about measured
capacity; its **gap** is what was validated.
