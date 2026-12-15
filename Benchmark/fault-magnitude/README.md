# fault-magnitude -- what latency delay the chart ships, and why

This directory holds the measurement behind `faultDaemon.latencyDelay`
(`spec-observable-latency-fault`, story 2). `run-sweep.sh` drives one
candidate delay end to end against one service and **records**. It judges
nothing.

**Read this before quoting any number from `runs/`.** Unlike `calibration/`,
`probe/`, `conformance/` and `trace-replay/`, this directory has **no
analyser and no `make verify` target**. That was a deliberate, recorded
trade (story 2's Decisions section): the pass rule is applied by hand, so
nothing in CI stops a later reader from applying it differently. The rule is:

> `replicas_ready == replicas_desired` for every sample of the fault window,
> by the Metrics port **and** the API server; reported p95 at least 2x the
> healthy baseline; offered rate, served throughput and p95 all non-zero
> throughout; and no container restart on the target.

## The result

Measured 2026-12-15 on kind, `catalog`, 50 req/s offered, 60s fault window
sampled every 5s, two replicas.

| delay | reported p50 | reported p95 | ratio | Ready held | restarts | verdict |
|-------|-------------|--------------|-------|-----------|----------|---------|
| 5ms   | 7.5  | 9.7   | 2.1x  | yes | none | pass (no API-server evidence -- see below) |
| 10ms  | 17.5 | 24.2  | 5.1x  | yes | none | pass |
| 20ms  | 17.5 | 24.2  | 5.1x  | yes | none | pass |
| 40ms  | 37.5 | 48.8  | 10.3x | yes | none | pass |
| 80ms  | 75.0 | 97.5  | 20.5x | yes | none | pass |
| **100ms** | **175.0** | **242.5** | **51.1x** | **yes** | **none** | **pass, twice** |
| 120ms | 175.0 | 242.5 | 51.1x | yes | none | pass |
| 166ms | 175.0 | 242.5 | 51.1x | yes | none | pass |

`100ms` ships. It is confirmed by two independent runs, sits two ladder steps
below the highest delay this chart can express, and its signal is far clear of
the resolution limit described next. Healthy baseline for every run: p50
2.5ms, p95 4.75ms.

## Four limits on these numbers

**1. The reported p95 is a bucket interpolation, not the latency.** The
duration histogram uses Prometheus' default buckets (5, 10, 25, 50, 100,
250, 500ms, ...). A 100ms delay puts essentially every request near 102ms,
inside the `(100, 250]` bucket, and `histogram_quantile` interpolates to
242.5ms. **Requests did not take 242ms.** Direction and ordering are sound;
magnitude is not, and neither is any ratio computed from it. This is also
why 10ms and 20ms are indistinguishable here (both 24.2), and why 100ms,
120ms and 166ms are identical: one bucket holds them all. Quote these as
*reported* p95, never as measured latency.

**2. The request path pays about 1x the delay, not 2x.** Fitting the p50
bucket placements across the ladder gives `p50 ~ baseline + 1 x delay`
(5->~7, 20->~22, 40->~42, 80->~82, 120->~122): every point lands in the
bucket that one delay predicts. `probe-budgets.md` models the kubelet path
at 2x and `catalog` at 4x. Those are different paths -- this sweep measures
`/products`, not `/readyz` -- but the measured factor is below the model's,
so the chart's 6x multiplier is conservative by an amount this sweep did not
quantify.

**3. The breaking point was not found.** No candidate failed, so these runs
do not locate where a delay empties the Service. It is above 166ms, which is
the most the chart will render, and at or below 250ms, which emptied
`catalog` in E1 run `20261214T154235Z-e1` (`replicas_ready` 0 of 3). The
sweep therefore bounds the safe region from below and says nothing about the
margin above 166ms.

**4. Known gaps in the evidence.** The `t+5s` sample of every run is the
inject transition -- the qdisc is not yet in effect, and p95 still reads
baseline -- and is excluded from the rule by name, not quietly dropped; from
`t+10s` on, every run is steady to three figures. The 5ms run carries **no
API-server cross-check**: the first version of `run-sweep.sh` selected pods
with `app=`, which matches nothing in this chart (`app.kubernetes.io/name=`
is the label), so its restart comparison and its pre-run phase precondition
both passed vacuously. The bug was fixed before the 10ms run; the 5ms
artifact is kept as recorded rather than re-run, and its row is marked. All
runs were at `replicas_desired: 2`, not the chart's default 3.

## Running it

Each candidate needs the daemon restarted, because `--latency-delay` is a
flag on the DaemonSet and not a field on the inject request:

```sh
kubectl -n cloudbench port-forward svc/control-plane 18080:8080 &
helm upgrade --install cloudbench-benchmark deploy/helm/cloudbench-benchmark \
  -n cloudbench --set faultDaemon.latencyDelay=40ms --wait
kubectl -n cloudbench rollout status ds/fault-daemon
./run-sweep.sh --delay 40ms
```

`run-sweep.sh` refuses, with a reason in `refusal.json`, if the live
DaemonSet's flag is not the candidate it was asked for -- the easiest way to
record a mislabelled measurement -- and also if the control plane is
unreachable, any HPA exists, a fault is already active, or the target has a
pod that is not Running. When you are done, `helm upgrade --reset-values`:
a bare `helm upgrade` keeps `--set` values, which would silently carry a
sweep's delay into a later conformance run.
