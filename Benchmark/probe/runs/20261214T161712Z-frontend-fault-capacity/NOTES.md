# frontend's peak memory under an injected fault

**This is not a probe run and no figure here may appear in F4 or T1.** It
carries no Ready-to-warmed gap, no SLO figure and no served-rate figure. It
exists to size one resource limit from a measurement instead of a guess.

## Why it was run

The 64Mi limit set earlier on 2026-12-14 (commit `d03cc30`) was derived
from a 10 Mi peak measured under the section 6 probe's dialled load with
**no fault injected**. Later the same day a `latency` fault on `catalog` at
~200 req/s OOMKilled `frontend` (exit 137) eight seconds into a life, four
times, and cost the first `cpu-stress` E1 run
(`Benchmark/conformance/runs/20261214T153356Z-e1` refused on the restart
count). `values.yaml`'s own provenance block said: *"Raise it back, and say
why, if a run is ever lost to it."* One was.

## Instrument

cgroup v2 **`memory.peak`** read from the node, not `kubectl top`. `kubectl
top` reports a metrics-server working-set average on a ~15s cadence, and a
kill that happens 8s into a life is invisible to it. `memory.peak` is the
kernel's own high-water mark and sampling cannot miss it. The limit was
raised to 1Gi for the run: a limit truncates the quantity being measured,
so measuring at 64Mi would only re-measure 64Mi.

The run also takes a **no-fault leg at the same 200 req/s through the same
instrument**, which is what separates an instrument change from a condition
change. That leg is why the headline below is a condition finding and not a
measurement-error finding.

## What it measured

`frontend`, fresh pod, 0 restarts throughout (a restart resets
`memory.peak` and would invalidate the figure):

| stage | current | peak |
|---|---|---|
| cold, no load | 2.7 MiB | 4.6 MiB |
| 200 req/s, **no fault**, 90s | 8.1 MiB | **10.6 MiB** |
| latency on catalog, +30s | 137.9 MiB | 139.0 MiB |
| +60s | 261.0 MiB | 262.7 MiB |
| +90s | 277.0 MiB | 278.1 MiB |
| +120s | 284.7 MiB | 286.1 MiB |
| +150s to +240s | ~285 MiB | 286.5 MiB (flat) |
| fault cleared, +60s | 33.6 MiB | **293.8 MiB** |
| load stopped, +30s | 32.8 MiB | 293.8 MiB |

Same run, the rest of the request path: `catalog` 46.4 MiB peak against
256 declared, `checkout` 24.9 against 128, `orders` 12.6 against 256. All
comfortably inside, so this is a `frontend`-specific correction.

## What it settles

1. **The original 10 Mi figure was correct.** The unfaulted peak through
   the high-water instrument is 10.6 MiB, so `kubectl top` was not
   understating it and the 64Mi limit really did carry ~6x margin for
   unfaulted operation. An earlier reading of this session claimed the
   instrument was at fault, on the basis of a surviving pod showing 40.3
   MiB of peak; that pod had been through a faulted E1 run, so the 40.3
   MiB was fault-driven too. **The defect in the 64Mi decision was not the
   measurement. It was that no fault was ever injected during the sizing
   run.**
2. **The faulted demand is 293.8 MiB** -- 27.7x the unfaulted peak and
   4.6x the limit it was given.
3. **It is bounded, not a leak.** The peak plateaus at ~286.5 MiB from
   t+120s and does not move for the remaining two minutes, and current
   memory drains to 32.8 MiB once the fault clears. `frontend` holds a
   bounded queue of in-flight requests; it does not grow without limit.
4. **It therefore also explains the 128Mi death left unexplained earlier.**
   A pod needing ~290 MiB under a slow upstream passes 128Mi as readily as
   it passes 64Mi. A 46-day leak is no longer needed to account for it.

## What it does NOT settle

The real defect is that `frontend` bounds nothing in flight: a slow
upstream converts offered load directly into resident memory at roughly
1.4 MiB per req/s at this rate. Sizing the limit to fit 293.8 MiB makes the
benchmark survive the condition; it does not fix the amplification. That is
recorded in `deferred-work.md` as its own entry and is a code change, not a
values change.

## Reproducing

    bash measure-frontend-fault-mem.sh

Two earlier attempts of this run failed and are worth knowing about: the
first (`../20261214T160830Z-frontend-fault-capacity-partial`) selected
`items[0]` for the cgroup lookup, which during a rollout can be the old
Terminating pod whose cgroup the kubelet has already removed -- `frontend`,
the subject, was silently absent from every stamp while the three un-rolled
services resolved fine. The guard added after it turned the next failure (a
`!` operator kubectl's jsonpath rejects outright) into a two-second abort
instead of another nine-minute run with no subject in it.
