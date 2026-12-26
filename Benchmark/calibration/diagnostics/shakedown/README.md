# 2026-12-23 shakedown diagnostics — not published evidence

Two runs, executed through exactly the campaign's code path, to establish that
the measurement pipeline works before committing 56 runs to it. They are
**diagnostics, not measurements**, and are kept out of `runs/` so they can
never be read as part of the arm's evidence. A `diag` repeat label also cannot
satisfy a ladder slot, so the separation holds in the scheduler as well as on
disk.

## `20261223T125812Z-python-instability-A80-rdiag1` — pipeline established

All 14 admissibility checks pass, including the two that were structurally
impossible for this rung before the injection window was excluded from the
served checks: 42,857 requests over 214.0 s, the 26 s span removed from 240 s.
The intervention delivered +79.89 req/s against a declared +80, witnessed from
the pod's own served rate and independent of p95. Both gates fired —
maximum relative change 0.121441 against a frozen 0.036655, window range
0.349777 against a frozen 0.10 — so the verdict is TRUE POSITIVE.

## `20261223T130540Z-python-instability-B32-rdiag1` — CONFOUNDED, and why

Both gates fired hard (1.15241 and 3.82579) while the witness reported that
the competitor never ran, so the run was correctly refused as CONFOUNDED
rather than published as a detection. The competitor had in fact run: a
competitor is not visible to `kubectl top` until roughly 25 s after creation
(measured: nothing at t+5/10/15/20 s, first reading at t+25 s), and the
witness captured at 12.5 s into a 25 s window. The witness now polls and
rejects a reading until the pod count matches the replicas asked for, because
metrics-server also lists a deleted deployment's pods for a while and a sum
over them double-counts.

That fix alone does not make the B arm runnable. The deferral decision and
its reasoning are in DECISION-defer-intervention-B.md; the magnitude finding
recorded with it, measured at steady state over a 55 s settle.

    declared  8 cores -> delivered 7.90 cores, loadavg 18.83
    declared 16 cores -> delivered 6.88 cores, loadavg 23.33
    declared 32 cores -> delivered 6.87 cores, loadavg 43.74

Delivered CPU saturates at roughly 7 cores and is **non-monotone** in the
declared magnitude. The quantity that is actually graded is run-queue
pressure, not CPU, so intervention B's three rungs are nominally distinct and
physically nearly identical in the quantity its own witness measures.
