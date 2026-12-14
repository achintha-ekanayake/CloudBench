# frontend capacity measurement, 2026-12-14

**This is not a probe run and no figure here may appear in F4.** It carries no
`run.json`, `analyse-probe.py` does not read it, and it had no HPA attached.
It exists to answer one question that two refused `jvm-like` pilots raised:
what does `frontend` actually demand under the probe's own dialled load?

## What was run

`measure-frontend-mem.sh` (kept here) reproduces `run-probe.sh` phase 1 --
chart defaults + `presets/jvm-like.yaml` + `values/probe-apparatus.yaml` --
with two deliberate differences:

- `frontend` memory request and limit raised to **1Gi**, so the peak is
  observable rather than truncated by an OOMKill. Request raised with the
  limit, so the pod stays Guaranteed and its eviction class is not also a
  variable.
- **No HPA, `catalog` pinned at 2.** The third pod never arrives, so this is
  the worst case for `frontend`'s queue and the conservative direction for
  sizing anything from it.

`catalog` and `frontend` were both rolled first, so the dial started cold.
The full `profiles/discriminating-probe.yaml` was then driven through
`cmd/profile-runner` while every pod's working set was sampled every 5s.

## What it measured

Every stage achieved **100.0%** of target, including the 300 req/s rung that
refused twice (`20261214T062602Z-jvm-like-r0` at 205.24,
`20261214T070038Z-jvm-like-r0` at 221.47) and the 400 req/s measurement rate,
held 13m. Zero restarts on `frontend` and `catalog`.

| pod | memory min / median / peak | cpu peak | limit |
|---|---|---|---|
| frontend | 7 / 9 / **10 Mi** | **199m** | 128Mi, 250m |
| catalog | 6 / 7 / 8 Mi | 92m | 256Mi, 250m |
| checkout | 8 / 9 / 11 Mi | 113m | 128Mi, 250m |
| orders | 8 / 9 / 11 Mi | 81m | 128Mi, 250m |

`frontend`'s memory is flat across the whole 23 minutes -- no upward trend,
so nothing grows with time at this rate.

## What follows, and what does not

**The memory limit was never the constraint.** 10 Mi against 128Mi is ~12x
headroom, and raising it fixes nothing. The figure is now recorded against
`frontend.resources` in `values.yaml`, which asked for exactly this ("Replace
with measured values after the first capacity run").

**The CPU limit is the one that is close:** 199m of 250m at 400 req/s. Not a
failure here, but it is thin, and it is part of why 400 req/s is a stated
limitation of the probe rather than a calibrated operating rate -- the three
shipped presets were calibrated at 200 req/s on `catalog` alone.

**What this does not explain.** The pod the two pilots ran against had been up
46 days with 69 restarts and was OOMKilled at this same 128Mi, 38s into one of
its lives. A freshly rolled pod peaks at 10 Mi under the identical load. A
leak over 46 days and a cold start into an already-saturating load both fit
the evidence; this run separates neither, and nothing here should be read as
having diagnosed it.

**What it does establish for the harness:** the probe's load is carryable, and
what the two pilots lost 25 minutes each to was the state of a pod
`run-probe.sh` neither rolls nor checks. It rolls `catalog` and judges
`catalog`'s restarts inside the window; `frontend`, `checkout` and `orders`
enter a run in whatever state the cluster left them.
