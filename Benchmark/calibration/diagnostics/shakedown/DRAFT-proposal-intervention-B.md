# DRAFT proposal: a re-registrable intervention B

**Status: DRAFT, written 2026-12-23 while the A arm was still running.**
Nothing here is registered, and no threshold is touched. The sections marked
MEASUREMENT REQUIRED carry no figures, because the measurements they name
would contend with the running A campaign for the same node's CPU and would
corrupt the evidence they sit beside. They are to be taken after A completes.

This proposal is **not** a claim that B can be made to work. It is the
experiment that would decide it.

## 1. What the deferral established, and what it did not

[[DECISION-defer-intervention-B.md]] recorded, before any A evidence existed:

| declared | delivered CPU | node loadavg |
|---|---|---|
| 8 cores  | **7.90 cores** | 18.83 |
| 16 cores | **6.88 cores** | 23.33 |
| 32 cores | **6.87 cores** | 43.74 |

Delivered CPU saturates near 7 cores and is non-monotone. That is enough to
refuse the declared ladder and is **not** enough to specify its replacement:
it is one settle per rung, with no repeat and therefore no measured
reproducibility.

## 2. Why it saturates -- a mechanism, offered as a hypothesis to test

Reading the harness rather than inferring from the numbers: `competitor_up`
creates `--replicas=$1` of a single-threaded `python3 -c 'while True: pass'`,
with **no CPU request or limit declared**. One replica is therefore one
runnable thread, and the declared "cores" axis is in fact a **replica count**.

The witness at 32 replicas recorded 32 pods delivering 7115m in total --
about 0.22 of a core each. The pods were running; they were not getting CPU.
The ceiling is thus most likely the CPU available to the kind node container,
less what the benchmark itself consumes, fair-shared across however many
runnable threads exist. On that reading:

- the ceiling is a property of the **host and the node**, not of the
  competitor, and would move on a different machine;
- **below** the ceiling the axis should be close to linear, which the one
  sub-ceiling point is consistent with (8 declared, 7.90 delivered);
- above it, adding replicas cannot add CPU and can only divide it, which is
  why 16 and 32 deliver *less* than 8 rather than the same.

This is a hypothesis with one supporting point. Section 4 measures it.

## 3. The witness problem, which is the harder half

The arm must be witnessed **independently of p95**, or it cannot be evidence
about a p95-derived gate. Three candidate witnesses, with what disqualifies
each:

**Competitor CPU (the current witness).** Graded only below the ceiling, and
the ceiling is exactly where the interesting disturbance lives. Keep it, but
it cannot be the only one.

**Node loadavg.** It *was* monotone and well separated across the three
declared magnitudes (18.83 / 23.33 / 43.74), which makes it the most
promising quantity measured so far. But it is a **1-minute** exponential
average and the injection window is **25 s**. A figure captured inside the
window is therefore dominated by what preceded it, and cannot be attributed
to the injection. Unusable as the primary witness at this window length.
Either the window grows or this is diagnostic only.

**CPU pressure stall information**, `/proc/pressure/cpu`. Present on this
host (verified: `some avg10=0.43 avg60=0.96 avg300=2.32`). The `some avg10`
field is a **10-second** window, which fits inside a 25 s injection with room
to settle, and it measures the quantity the mechanism in section 2 says is
actually being graded -- time spent waiting for CPU -- rather than CPU
consumed, which is the quantity that saturates. This is the proposed primary
witness.

Its limitation is stated rather than worked around: PSI here is **host-level**
and the host runs more than the cluster, so it is only usable if section 4
shows it responds to the competitor by more than the host's own idle
variation. That is a measurement, not an assumption.

## 4. MEASUREMENT REQUIRED, before anything is registered

To be run after A completes, with the cluster otherwise idle:

1. **A quiet baseline.** PSI `some avg10`, loadavg and `procs_running`
   sampled over several minutes with no competitor, to establish the
   host's own variation. Without this the rung separations in step 2 cannot
   be told from noise.
2. **A sub-ceiling ladder at 1, 2 and 4 replicas**, chosen to sit under the
   ~7-core ceiling rather than at or above it, each repeated at least three
   times, each after a fixed settle, recording delivered CPU, PSI and
   loadavg. The rungs must be shown **monotone and separated by more than
   the step-1 variation**, in PSI, and reproducibly so across repeats.
3. **A ceiling measurement**, to test section 2's mechanism directly rather
   than leaving it as a reading of two numbers: sweep the replica count
   upward and find where delivered CPU stops rising. If the mechanism is
   right, the knee sits near the node's allocatable CPU minus the
   benchmark's own usage, and the magnitudes in step 2 must be re-derived on
   any other host rather than carried over.

## 5. The bar for re-registration

Registration requires **three distinguishable, reproducible rungs witnessed
independently of p95**. Concretely, all of:

- [ ] Three magnitudes, monotone in the witnessed quantity across every repeat.
- [ ] Adjacent rungs separated by more than the measured quiet-baseline
      variation -- separation demonstrated, not asserted.
- [ ] At least three repeats per rung, with the spread reported.
- [ ] The witness readable inside the 25 s injection window, or the window
      changed and the change registered as an amendment.
- [ ] The ceiling located, and the magnitudes stated as host-relative.

If PSI fails criterion 2 -- if the competitor cannot be distinguished from
the host's own variation -- then B is **reported as not realisable on this
host** rather than registered with a witness that cannot see it. That is a
legitimate outcome of this proposal and must not be engineered around.

## 6. What this does not touch

The four candidate bands and the 10% amplitude tolerance are unchanged; this
concerns the disturbance axis, not the decision boundary. B's 24 slots remain
in the full schedule. No baseline is registered and CAP-4 stays refused.
Whatever A establishes remains **partial** validation until B is resolved.
