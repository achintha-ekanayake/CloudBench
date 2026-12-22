---
story_id: '2'
spec: spec-calibration-records
title: Reassess the committed records against the new resolution
status: 'review'
started: '2026-12-22'
---

# Story 10.2 — Reassess the committed records against the new resolution

## The defect this story found first

**Story 10.1 broke the cross-runtime histogram contract and neither its gate nor
its review caught it.**

`internal/metricsmw` moved to 17 boundaries. The three ported runtimes
(`catalog-java`, `catalog-node`, `catalog-python`) each **hardcode their own copy**
of the boundaries, and each carried a comment pinning them to "client_golang's 11
default bucket boundaries, pinned so quantiles are comparable across the four
runtimes." They stayed on eleven.

Worse, the contract check enforces the old set by literal: `conformance.sh:73` held
`EXPECTED_BUCKETS="+Inf 0.005 ... 5"` and line 389 asserted
`histogram buckets are client_golang's 11 defaults`. The Go catalog is **the oracle
the ports are graded against**, so after 10.1 the oracle silently stopped satisfying
the contract it defines, while the three ports passed a check that no longer
described the system. CAP-8 compares the four runtimes at one offered rate; a p95
computed from different boundaries is not a comparison.

Why nothing caught it: `conformance.sh` is a manual script run against a live image
and is **not in `make verify`**, and `test_calibration.py` asserted nothing about
boundaries. 10.1's own review grepped for `4.75`, not for `0.005`, and excluded
`.java`/`.js` — so the one grep that would have found it was the one not run.

## What shipped

### 1. A drift guard, written before the fix and watched to fail

`test_calibration.py` gains `HistogramBucketsAgreeAcrossEveryRuntime`, a **static**
check (no cluster, no images) that parses the bucket literal out of all four source
files and asserts they are identical, and separately asserts that
`conformance.sh`'s `EXPECTED_BUCKETS` equals what the code declares, normalised the
way `conformance.sh` itself normalises (`awk %g`, `sort -u`, space-joined).

It was run **before** the fix and failed on both halves — 11 boundaries against 17,
and a stale `EXPECTED_BUCKETS` — which is how the two failures above are known to be
real rather than inferred. It strips `//` and `#` comments so a commented-out
boundary cannot count, and it fails loudly if a declaration is moved or renamed
rather than silently dropping a runtime from the comparison.

### 2. Parity restored

All three ports now carry Go's 17 boundaries, each comment rewritten to name
`internal/metricsmw` as the source, to record why the sub-millisecond half exists,
and to say that **all four runtimes and `conformance.sh` change together or the
guard fails**. `conformance.sh`'s expected value and assertion label follow the
code. Java (17 literals, braces balanced, javadoc closed), Node (`node --check`) and
Python (`py_compile`) all verified.

## The general rule this reassessment established

**A figure at or near 4.75 ms is an artifact and carries no latency information. A
figure materially above 5 ms was always a real measurement**, because it left the
first bucket. This single rule resolves most of the blast radius and is what let the
verdicts below be assigned by evidence instead of by guesswork.

## Per-record verdicts

| Record | Verdict | Basis |
|---|---|---|
| `thresholds/{go,java,node,python}.yaml` → `warmBaseline.p95LatencyMs` | **INVALID — re-measure (10.4)** | 4.7500 / 4.7598 / 4.7504 / 4.7500, all artifacts, now known to be ~10× high against the measured 0.4617 ms. **Not re-stamped**: the runs stored only the interpolated p95, so resolution lost at write time cannot be recovered at read time. Left in place solely because `warmjudge` refuses a file with `p95LatencyMs <= 0`; each file now carries a `SUPERSEDED` block saying it must not be used, quoted or carried forward. |
| `thresholds/*.yaml` → `warmBaseline.servedRatePerCPU` | **UNAFFECTED — stands** | Never read from the histogram. This is why the warm presets' substance survives: warm detection already rested on this term alone. |
| `thresholds/bootstrap.yaml` | **UNAFFECTED — stands** | Its `1e-06` is a deliberately unmatchable sentinel, never a measurement. Left untouched. |
| `internal/warmjudge` latency criterion | **STILL VACUOUS — reason changed, conclusion did not** | Passes anything ≤ 4.9875 ms against a real p95 of 0.4617 ms. It decided nothing before because the *metric* could not resolve, and decides nothing now because the *baseline* is stale. Flagged because a reassessment comparing verdicts alone would record "unchanged, no action" over a criterion that measures nothing. |
| `derive-preset.py`'s absent `requestTime` ramp | **STILL CORRECT — new reason** | Omitted because no measured request-time curve existed. The metric now resolves, but no run has been taken under the new boundaries, so there is still no curve and inventing one is what CAP-8 forbids. Becomes derivable after 10.4. |
| `internal/scaleout/sampler.go` | **UNAFFECTED — stands** | Boundary-agnostic; proved by test in 10.1, which pins both readings of one distribution. |
| `probe/runs/matrix-*.json` → `figures.slo.worst_pod_p95_ms` | **ARTIFACT — disclosed, amended, not re-stamped** | All three values sit at ~4.75. `probe/README.md` already disclosed the cause honestly; it now carries a dated amendment, because its premise no longer holds for new runs. The 164.05 ms arm quoted in that document was **always real**. |
| E1 conformance Metrics row / `analyse-e1.py:374` | **CORRECT RECORD — do not rewrite** | `4.75 → 4.75 → 4.75` is a true statement about the 2026-12-14 run. Its cause is fixed; the figure is history. |
| The eleven `4.75 ms` sites in fault tooling and the chart | **CARRIED — not closed here** | Inherited from 10.1's review, including `_fault.tpl:231`'s hard `fail`. Re-deriving the 1 ms floor needs 10.4's per-runtime distribution, and choosing one now would invent a calibration value. |

## Verification

- `make verify` — exit 0, 13 `OK`.
- `test_calibration.py` — 18 tests (was 16), including the two new guard cases.
- The guard was **mutation-checked by construction**: it failed on the real defect
  before the fix and passes after, with nothing else changed.
- Node `--check`, Python `py_compile`, Java structural check all pass.

## What this story does NOT close

- **No latency figure was re-measured.** That is Story 10.4, under the ratified
  reference load and its three binding conditions. This story reassessed and
  annotated; it produced no new measurement and invented no value.
- The ported images were **not rebuilt or re-run through `conformance.sh`**. The
  source and the contract now agree, and the guard holds them there, but an actual
  cross-runtime conformance run on live images is 10.4's.
- `_fault.tpl`'s 1 ms floor still rests on the artifact.

## Second phase (2026-12-22): the declaration is enforced, not just written

The first phase marked the four `thresholds/*.yaml` p95 fields SUPERSEDED in a
comment. A comment is not machine-readable, and `warmjudge` went on accepting
those files and reaching warm verdicts against them. This phase closes that.

**`internal/warmjudge` gained a third authority, `AuthorityRefused`.** Each
threshold file now declares `warmBaseline.p95LatencyMsValid`, required with no
default. When it is false, `reference()` returns no latency reference: no pod
is newly latched, no streak accumulates toward a latch, `RefP95LatencyMs`
reports 0, and the still-valid rate reference is reported beside it so a reader
sees which half was missing rather than two zeros that read as a scrape failure.
All five files declare `false` — the four runtimes because their figure is the
pre-Story-10.1 artifact, and `bootstrap.yaml` because its sentinel was never a
measurement, which makes the refusal enforce what `thresholds/README.md` had
only promised in prose.

Why refuse rather than judge on the rate half alone: `isWarm` requires both
halves, and a 4.75 ms bar passes anything at or below 4.9875 ms against a real
p95 near 0.4617 ms. The latency half was therefore *satisfied without being
tested* while the verdict still claimed to have tested it. Judging on rate alone
would be a different criterion than the one AD-24 declares, and silently
narrowing a criterion is how a measurement becomes a claim nobody can audit.

**Two things the review found, both fixed here.**

1. `reference()` dereferenced the new pointer and panicked, because `Judge` is
   reachable without `Validate()` — `internal/scaleoutreport`'s round-trip and
   sensitivity fixtures build `Thresholds` directly. `nil` is now treated as
   `false`: an undeclared validity must never *grant* authority, and refusing is
   the fail-safe direction (worst case a run reports no warm verdict, against a
   worst case of a fictional one). Pinned by its own case.
2. **A consequence worth stating plainly: CAP-4's episode reset cannot complete
   against any shipped threshold file until Story 10.4 re-measures a baseline.**
   `MinWarmPodsForMedian`'s own doc names "an episode reset" as a case the
   single-pod fallback exists for, and this change disables that fallback for
   invalid baselines. Rather than leave an operator with a timeout and a pod
   that "never warmed", `validate()` now refuses at entry, naming the cause, the
   absence of any override, and Story 10.4 as the remedy. This does not change
   *whether* a reset could have succeeded — it converts a confusing timeout into
   a stated reason. `checkReferenceAuthority`'s Finding-6 refusal is unaffected
   and still reachable for a *valid* baseline, which is the case it was written
   for.

**The warm-up procedure for Story 10.4 is written into its `invoke_dev_with`**,
because the obvious route is now closed on purpose: bootstrap under the new
boundaries (every verdict refused, the output is the raw series, which is what a
bootstrap is for), derive the baseline from that run's steady tail and only then
set `p95LatencyMsValid: true` for the runtime actually measured, and use 2 -> 3
scale runs thereafter, which reach `AuthorityMedian` and do not depend on the
baseline at all. Deriving a baseline from a run judged against a stale baseline
is the circularity the ordering exists to prevent. Nothing stops a human from
simply setting the flag; it is a declaration, and the suite cannot catch a lie
in it.

**Historical estimates are treated at their actual resolution, not rewritten.**
`conformance/analyse-e1.py:374`'s `4.75 -> 4.75 -> 4.75` and the probe's
`worst_pod_p95_ms` figures stay exactly as recorded — they are true records of
what those runs read. What changed is that each now carries a dated statement of
what the number can and cannot support. The probe's 164.05 ms arm was always a
real measurement and is marked as such.

**Deferred by assignment, not oversight:** the eleven sites carrying 4.75 ms as
"the measured healthy p95" — including `_fault.tpl:231`, a hard Helm `fail` that
today refuses a legitimate sub-millisecond latency fault on a false premise — are
now **Story 10.11**, assigned 2026-12-22 by user decision to follow 10.4. Picking
a floor before a real distribution exists would invent a calibration value, and
the floor may still be right at 1 ms for a tc/netem reason that has nothing to
do with p95.

**Gate:** `make verify` exit 0, 14 `OK` blocks (`test_split.py` arrived with
9.8's merge). `go test -race` clean on `warmjudge`, `episode`, `scaleout` and
`scaleoutreport`. `test_calibration.py` 18 tests; `warmjudge` gained four cases
and `episode` one three-way case.
