# Decision: intervention B is deferred, intervention A proceeds

**Taken 2026-12-23, before any A-arm evidence was collected.** Recorded here
so the reason cannot later be reconstructed from the results it preceded.

## What was measured

Intervention B scales a co-scheduled CPU competitor for the declared window.
Its three registered magnitudes were measured at steady state, each after a
55 s settle, on the 16-core host the campaign runs on:

| declared | delivered CPU | node loadavg |
|---|---|---|
| 8 cores  | **7.90 cores** | 18.83 |
| 16 cores | **6.88 cores** | 23.33 |
| 32 cores | **6.87 cores** | 43.74 |

Delivered CPU saturates at roughly 7 cores and is **non-monotone** in the
declared magnitude: 16 and 32 cores deliver *less* than 8. The quantity that
is in fact graded is run-queue pressure, not CPU.

## Why that defers the arm

The arm exists to establish a **graded** detection floor — the smallest
disturbance the frozen gates still catch. Its witness measures competitor CPU,
deliberately rather than the measured pod's own CPU, since under node pressure
that may fall rather than rise. But the three rungs differ in that witnessed
quantity by less than their own noise, so they are one effective magnitude
wearing three labels. Running them would spend about three hours of cluster
time and produce a floor with a single point on it, which a reader could
easily mistake for three.

Collecting that and reporting it as a three-rung ladder would be the more
serious error, so the arm is held rather than run as declared.

## What is NOT being done

- No threshold is changed. The four candidate bands and the 10% tolerance are
  untouched; this concerns the disturbance axis, not the decision boundary.
- B is **not deleted**. Its 24 slots remain in the full schedule, and
  `--arm full` still produces all 56 runs. A test pins that, so holding B
  cannot quietly become dropping it.
- No claim is made that intervention B cannot work, nor that these runtimes
  lack a steady state. The finding is about this competitor's magnitude axis
  on this host.

## What must happen before B is re-registered

A revised experiment must demonstrate **three distinguishable, reproducible
rungs, witnessed independently of p95**, before it is registered: candidate
axes are run-queue pressure, which measured as graded here, and CPU
magnitudes **below** the ~7-core saturation point. Reproducibility has to be
shown across repeats, not asserted from one measurement each — the figures
above are one settle per rung and are enough to refuse the declared ladder,
not enough to specify its replacement.

## Status of the A arm

Unaffected and proven end to end: the A80 diagnostic passed all 14
admissibility checks, delivered +79.89 req/s against a declared +80 witnessed
from the pod's own served rate, and fired both gates. The A arm is 8 negative
controls and 24 intervention-A runs.

**Any detection floor the A arm produces is PARTIAL VALIDATION only, and must
be reported as such until B is resolved.** One intervention type establishes
that the gates catch an offered-load step; it says nothing about a
resource-contention disturbance, which is the other half of the registered
design.
