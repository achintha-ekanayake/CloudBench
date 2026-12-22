# Retained calibration runs

One directory per run, named `<UTC timestamp>-<runtime>-<mode>-r<repeat>`,
each holding the recorder's `events` and `samples` JSONL, its `recorder.log`
and a `run.json` of provenance — image digest, CPU limit, offered rate,
replica counts, the liveness probe as rendered, restart counts before and
after the recording window, and the `conditions` string carried verbatim
into every row.

**The timestamp is a run's identity, not the `r<N>` suffix.** `--repeat`
numbers repeats within a pass, and three passes of Stage 1 each began at
`r1`, so `r1` alone is ambiguous while the timestamp never is.

Everything here is kept, including runs nothing may cite: CAP-8 requires the
raw series be retained so a threshold change re-applies offline, and a run
that failed is the evidence for why the procedure changed. **Which runs are
authoritative is this ledger's job to state** — a pile of directories cannot
say so, and the `conditions` string alone does not say which procedure was
current when it was written.

## Stage 1 — bootstrap runs

| Run | Offered | Status | Why |
|---|---|---|---|
| `170710Z-go-bootstrap-r1` | 350 | **superseded** | The first pass, at the rate Stage 0 chose to buy Python a latency signal it turns out not to have there. Cited as evidence for Findings 1–3, never for a figure. |
| `171223Z-node-bootstrap-r1` | 350 | **superseded** | As above. |
| `171724Z-python-bootstrap-r1` | 350 | **superseded, bad provenance** | As above, and it carries **Node's image digest**: the `.items[0]` defect, since a Terminating pod still reports `phase=Running`. Fixed in the script afterwards. |
| (java, 350) | 350 | **refused, not retained** | The rate guard refused it — one JVM pod at 250m achieved 235.6 of 350 req/s. It produced no artifacts and its empty directory was removed. |
| `175103Z-go-bootstrap-r1` | 200 | **valid, not cited** | Second pass, at the agreed rate but before the warm-up ladder existed. Sound for Go; superseded for consistency of procedure. |
| `175541Z-node-bootstrap-r1` | 200 | **valid, not cited** | As above. |
| `180021Z-python-bootstrap-r1` | 200 | **valid, not cited** | As above. First run with the digest fix in place — it records Python's own `7a9f678f28d4f`. |
| `180459Z-java-bootstrap-r1` | 200 | **DISCARDED — kept as evidence** | The run that produced Finding 4. `restarts_before_record` 0 → `restarts_after_record` **2**: a cold JVM taking 100% of 200 req/s saturated, passed its 1s `/healthz` budget and was killed by the liveness probe, twice, inside the window. **104 rows where every other run has 241**, most unscrapable, p95 to 3.63s. It is the measurement that produced the warm-up ladder and the restarted-before-recording guard. Nothing may derive a figure from it. |
| `181147Z-go-bootstrap-r2` | 200 | **cited for its series** | Third pass, laddered and clean, but its `conditions` mis-delimits the ladder — `warm-ladder-50,100,150@45s` splits on the commas that separate conditions. Repeated as `r3` for that reason; the series itself is sound and is pooled into the baseline. |
| `181840Z-node-bootstrap-r2` | 200 | **cited for its series** | As above. |
| `182533Z-python-bootstrap-r2` | 200 | **cited for its series** | As above. |
| `183226Z-java-bootstrap-r2` | 200 | **cited for its series** | As above. The first JVM bootstrap to survive its window, and the run showing a warm JVM matching Go's CPU efficiency (3576 against 3568 served-rate-per-CPU). |
| `184045Z-go-bootstrap-r3` | 200 | **authoritative** | Fourth pass: correct conditions, 0 restarts either side, 241 samples. |
| `184738Z-node-bootstrap-r3` | 200 | **authoritative** | As above. |
| `185431Z-python-bootstrap-r3` | 200 | **authoritative** | As above. |
| `190124Z-java-bootstrap-r3` | 200 | **authoritative** | As above. |

The three 350 req/s runs predate the `restarts_after_record` field and
record it as `null`. That is an absent field, not a count of zero.

## What the threshold files cite

Each `../thresholds/<runtime>.yaml` names **both** its `r2` and `r3`
bootstrap runs in `recordedFrom`, and its `warmBaseline` is the pooled
steady tail of the two — the last 40% of each run's comparable samples, 192
samples in all. That convention is **registered** in `../records.json`
(`steady_state_selection.rule`) and generated into `../RECORDS.md`; this
paragraph is prose about it, not a second declaration. The registered record
is what `make verify` checks a baseline against, including the rounding rule
and the fact that the count is the **selected window's**, never the run's
total — each of these runs carries 240 comparable samples, so the run totals
are 480 where the baselines cite 192. Pooling two independent runs rather than picking one makes
the run-to-run drift visible instead of hidden: between the two means it
came out at 3.6% (Go), 0.1% (Node), 0.7% (Python) and 2.7% (Java).

So the `r2` runs are cited for their **series** while their `conditions`
string is known-malformed. That is stated here rather than silently relied
on, and it is why `r3` exists.

## Stage 2/3 — scale-out runs

`191152Z-go-scale-r1` is the single run that validated the scale path before
the pilot: the new pod reached Ready at 6.0s and was judged warm at 10.0s, a
**4.0s Ready-to-warmed gap**, under authority `supplied-baseline` (one warm
pod is below `MinWarmPodsForMedian`, so the supplied baseline is the
reference — as designed).

### Pilot, rep 1 (the only rep run)

| Run | Gap | Status |
|---|---|---|
| `191806Z-go-scale-r1` | 5.4s | **usable** — Go is the one runtime whose warm pod holds its threshold at the post-scale per-pod load (-2.2%) |
| `192552Z-node-scale-r1` | 195.3s | **confounded, do not derive from** — Finding 5 |
| `193345Z-python-scale-r1` | 6.5s | **confounded (marginal), do not derive from** — Finding 5 |
| `194138Z-java-scale-r1` | 143.7s | **confounded, do not derive from** — Finding 5 |

**Finding 5, in one line:** these baselines were measured on one pod
carrying all 200 req/s, but a 1 → 2 scale-out leaves each pod serving ~100
req/s, where an already-warm pod reads 2.2–15.8% lower — below its own warm
threshold for Node, Python and Java. So the gap those runs report is when a
noise excursion cleared a bar the pod cannot hold, not when it warmed. The
story's Implementation Notes carry the measurements and three candidate
fixes.

Reps 2 and 3 were not run: more runs under the same method would produce
more of the same confounded gaps. Two empty directories from the interrupted
reps were removed. **No preset is derived from any run in this tree yet.**

**Resolved 2026-10-28 (human decision, Finding 5 option 1): scale runs go
2 -> 3.** Two already-warm pods remain in place, so `warmjudge` reaches
`MinWarmPodsForMedian = 2` and judges the newcomer under `AuthorityMedian`
against pods carrying its own per-pod load -- load-matched by construction,
with the stored single-pod baseline demoted to a fallback. `thresholds/`
needed no re-measurement. The pilot restarts at **rep 1** under the new
method; every run above stays in the tree as Finding 5's evidence and
**none of them may be cited by a preset**, including `191806Z-go-scale-r1`,
whose gap is unconfounded but was measured under the superseded method and
so is not comparable with the runs the presets will cite.

### Java, first run under the repaired method

| Run | Gap | Status |
|---|---|---|
| `015124Z-java-scale-r1` | 91.5s (Ready +31.5s, warm +123.0s) | **invalid for derivation, retained as evidence** -- passes every acceptance check (authority `median-warm-pod`, both reference pods `warm-at-start`, no `never-warmed`, 199.97/200, 0 restarts) and the gap is still a false latch: the reference halved between t=122 and t=123 while the newcomer climbed, and the newcomer was back at 0.18 of the reference at t=156, long after being latched warm for life. The reference's own spread over the run is 120% of its median (Findings 10 and 11). |

### First run under the repaired method

| Run | Gap | Status |
|---|---|---|
| `215122Z-go-scale-r1` | 1.5s (Ready +2.51s, warm +4.01s) | **NOT citable (downgraded 2026-10-28, Finding 12)** -- replaying the series under `derive`'s own windowing shows the latch at t=4 held for a single tick, one of 19 separate pass stretches with transients up to 25 ticks. The run is clean in every other respect -- the first clean run of the repaired method on the fixed recorder. Authority `median-warm-pod`, reference 3152.2 read live off the two pods beside the newcomer, achieved 199.96/200, 0 restarts before and after the window, and no `never-warmed` row for either reference pod. |
| `214332Z-go-scale-r1` | 2.4s (Ready +1.63s, warm +4.01s) | **valid, not cited** -- the measurement is sound and is the proof the method works: authority `median-warm-pod`, reference 3546.4 read live off the two pods beside the newcomer, generator at 199.93/200. But its events file also carries `never-warmed` rows for both reference pods at +180s, written by a close-out defect this run exposed (Finding 8, since fixed). A preset may not cite a run whose own ledger contradicts itself. |

### Stage 2 under the repaired method -- three reps, all twelve valid

Every run below passes `../check-run.py`: authority `median-warm-pod`, the
sustained criterion held for 30 consecutive rounds, two reference pods with a
`warm-at-start` row and no `never-warmed` row, the generator within 0.1% of
200 req/s, and 0 restarts either side of the window. **These are the runs a
preset may cite.**

| runtime | rep 1 | rep 2 | rep 3 |
|---|---|---|---|
| go | `052333Z` 20.38s | `080930Z` 36.70s | `085606Z` 21.54s |
| python | `053025Z` 11.07s | `081630Z` 7.83s | `090306Z` 3.64s |
| node | `060514Z` 244.92s | `082225Z` 256.73s | `090906Z` 232.68s |
| java | `054426Z` 364.39s | `083715Z` 416.27s | `092406Z` 361.15s |

All timestamps are `20261028T<shown>`. `20261028T053626Z-node-scale-r1` is
rep 1's **first** node attempt and is superseded, not invalid: its 5m
recording ended with the newcomer still climbing at 0.90 of the reference, so
it never produced a gap. It is retained as the evidence that node's run
duration had to go to 12m.

Run-to-run range as a share of the mean, at three reps: python **98.9%**,
go **62.3%**, node **9.8%**, java **14.5%**. **Node's 9.8% was luck** --
see the five-rep table below. The split is on whether the mean gap exceeds
the runtime's window (node 2.33x, java 2.54x; go 0.44x, python 0.25x) -- above
it the instrument measures the pod, below about half a window it measures its
own estimator settling. **So python's and go's figures are bounds**, and a
preset must say so rather than quote them as gaps. The conditions themselves
reproduce: Ready time varies by 0.33s (go), 0.43s (python), 0.80s (node) and
5.88s (java) across the three reps.

The repeat count and the overlay tolerance are the human's to set from this
spread and were not chosen here.

### Node and Java at five reps -- the count the human set

n=3 for go and python (both instrument-limited, so more repeats measure the
estimator rather than the pod) and **n=5 for node and java**, the two presets
that encode a figure rather than a bound.

| runtime | rep 4 | rep 5 | n=5 mean | n=5 range | n=3 said |
|---|---|---|---|---|---|
| node | `110518Z` 136.25s | `113901Z` 207.62s | **215.64s** | 120.48s (**55.9%**) | 24.05s (9.8%) |
| java | `112013Z` 322.67s | `115351Z` 421.15s | **377.13s** | 98.48s (26.1%) | 55.12s (14.5%) |

**Three reps understated node's spread nearly sixfold**, which is the whole
argument for having run 4 and 5. Node's 136.25s is a genuinely fast warm-up,
not a premature latch: every one of the sixteen citable runs holds its latch
at >= 0.88 of the reference (median >= 0.97) for the remainder of the run,
which `../check-run.py` now tests as an acceptance rule rather than leaving
to a reader. That same rule rejects `20261028T015124Z-java-scale-r1`
automatically, where every earlier rule passed it.

So node's warm-up varies run to run by nearly a factor of two, and that is a
property of the runtime rather than of the instrument.

Everything a reader should check on a scale run, in order: the newcomer's
`warmed` row names authority **`median-warm-pod`** (not `supplied-baseline`
-- Finding 6), each pre-existing pod has a `warm-at-start` row and **no**
`never-warmed` row, and `run.json` records the achieved rate within 5% of
the offered one.

### Dial-on runs (Findings 21-25) -- none is citable for a preset

Recorded with a preset **applied**, so they test the dial rather than a
runtime. No preset may be derived from any of them.

| Run | Dialled | Gap | Status |
|---|---|---|---|
| `124100Z-go-scale-r1` | `go-like`, 3 services | 56.93s | **valid run, inconclusive.** Passes every rule (`served load` 1.086). `exceeds-bound` +36.28s, delivered 0.723 where 0.97 was configured -- but see the one-dial row: at n=1 these are not separable. |
| `205446Z-go-scale-r1` | `jvm-like`, 3 services | 717.41s | **INVALID -- kept as evidence, and the one robust negative.** At `capacity: 0.11` on three services the newcomer served **85 requests in 25 minutes**, 308 scrapes failed, all pods fell to ~100 rate-per-CPU against ~3200, reference spread **429.6%**. Fails `post-latch hold` (0.17) and `served load` (**0.001**). Its declared marker landed at Ready+693.82s for a **377s** ramp -- `checkWarm` runs on the request path, so a starved pod's declaration is late, not absent. `achieved_rate` read 199.96/200 throughout, which is why `served load` now exists. |
| `213257Z-go-scale-r1` | `go-like`, `catalog` only | 15.51s | **CONTAMINATED -- kept as evidence.** Ran **concurrently** with `213338Z` (21:35:57-21:39:57 against 21:36:23-21:40:24). Both carry `serialised-runs`, which is false for both. |
| `213338Z-go-scale-r1` | `go-like`, `catalog` only | 13.00s | **CONTAMINATED -- kept as evidence.** The twin of the above. The two recorders watched the **same** newcomer pod and reported 15.51s and 13.00s for one physical event, while both drove the workload generator and both scaled the Deployment. Superseded by `224206Z`, whose clean figure is **48.74s** -- so neither contaminated figure was representative, and a reading built on the 13.00s was withdrawn. |
| `224206Z-go-scale-r1` | `go-like`, `catalog` only | **48.74s** | **valid, the clean replacement.** Reference 3359.7, reference spread 7.6%, post-latch hold >= 0.95 (median 0.99), served load 1.084, 1 failed scrape in 660. `within-bound` +24.24s, worst point deviation 0.195. Still **inconclusive about the dial**: 48.74s against the three-dial 56.93s is a smaller difference than the dial-off three-rep range of 16.32s. |
| `220226Z-go-scale-r1` | `jvm-like`, **`catalog` only** | **400.73s** | **valid, and the story's one positive non-circular result.** `WITHIN-TOLERANCE` against a declared 371.5s (+29.27s, +7.9%, +/-80.1s) under the **equality** test, since the gap exceeds the window. Cleanest run recorded for this story: reference 3334.2, reference spread **6.2%**, post-latch hold >= 0.92 with median 1.00 over **1033** samples, served load 1.015, 2 failed scrapes in 4436. Cross-runtime by design. |

**Why the two contaminated runs happened**, recorded because it is the
second instance of one class of defect in this story. The launch wrapper
was waited on instead of the script, and `setsid` detaches the script from
that wrapper -- so the wrapper exited at once, the wait returned, a `>`
redirect truncated the live run's log, and a healthy run looked dead and was
relaunched on top of itself. Finding 15's self-matching `pgrep` was the same
class: **a wait condition that does not track the thing being waited for.**
Wait on the pid whose own args are the script.

**Why a cross-runtime run is the right validation**, against this tree's own
`Design Notes` claim that checking a preset against a different runtime
"measures nothing but the difference between two runtimes": that holds for
asking *does this preset describe that runtime*, but not for asking *does
the dial reproduce a configured curve at all*. For the second question the
host's own warm-up must be small relative to the declared curve, and Go's
~26s bound against `jvm-like`'s 377s is the largest such ratio available.
The note is amended in the story spec rather than contradicted silently.
