---
story_id: '1'
spec: spec-calibration-records
title: Histogram resolution and the metric-series budget
status: 'review'
started: '2026-12-22'
---

# Story 10.1 — Histogram resolution and the metric-series budget

## What this story is

AD-29 step 2 is blocked because `cloudbench_request_duration_seconds` cannot
resolve the latency it measures. This story gives it boundaries that can, as an
architecture note against AD-4, with the resulting series count held against
Story 8.3's Prometheus limits.

## The correction this story had to make to its own brief

**The brief said to derive the boundaries from "the latency range already observed
in the retained runs under `calibration/runs/`, which are committed and need no
cluster." That instruction was wrong, and this story could not follow it.**

Measured across all 48 retained runs (46,456 samples carrying a `p95_latency_ms`
field): 3,562 are the `-1` sentinel, **42,582 of the remaining 42,894 sit below
5.0 ms** and only 312 reach 5.0 ms or above. The sub-5 ms values are not a
distribution — they cluster on 4.7500 (29,836 of them exactly) with a tail of
4.75xx values. That spread is the *interpolation* moving with the fraction of
observations in the first bucket, not latency moving.

The reason is structural: `histogram_quantile` over a first bucket of `(0, 5 ms]`
returns `0 + 5 ms × 0.95` whenever the 95th-percentile rank lands inside it, and
the retained runs store **only the derived p95**, never raw bucket counts. So the
sub-5 ms shape was never written down. **Resolution lost at write time cannot be
recovered at read time by any replay** — exactly the test Story 10.2 was given for
deciding when retained evidence is insufficient, arriving here first.

The boundaries were therefore grounded in a **new measurement**, which the live
cluster made possible.

## Evidence the boundaries rest on

Measured on the live kind cluster at the **ratified 200 req/s reference load**,
reading `cloudbench_request_duration_seconds_sum / _count` per route — a ratio
carrying no bucket quantization, and therefore immune to the defect under
investigation:

| Route | n | Mean latency |
|---|---|---|
| `catalog` `GET /catalog/{id}` | 15,990 | **0.1294 ms** |
| `checkout` `POST /checkout` | 16,808 | **0.2340 ms** |
| `frontend` `POST /orders` | 18,445 | **0.7965 ms** |

And the raw exposition for catalog at the moment of reading: **all 12,199
observations in the `le=0.005` bucket**, every higher bucket carrying the same
cumulative count. The histogram held exactly zero information about the shape.

Latency here is **sub-millisecond**. The lowest mean is ~39× below the old floor.

## The diagnosis worth keeping

The 2026-09-16 decision was not bad arithmetic; it reasoned about the wrong
quantity. It sized buckets against *the declared SLO* — "sufficient resolution for
the millisecond-scale SLOs declared in Metadata (AD-12)" — rather than against *the
latency the services exhibit*. A histogram has to resolve the observed
distribution, because that is what a quantile is computed from; the declared
threshold only says where to draw a line through it. Both can be
"millisecond-scale" while the buckets are useless, which is what happened.

## What shipped

Boundaries: the Prometheus default decade pattern (1, 2.5, 5) **extended two
decades down**, `0.00005, 0.0001, 0.00025, 0.0005, 0.001, 0.0025` ahead of the
eleven defaults. **Every default boundary is preserved**, so a figure recorded
under the old buckets stays directly comparable at its own resolution — which is
what lets Story 10.2 compare rather than restart. All three measured means are
bracketed, and five boundaries span the 0.25–5 ms band where p95 is expected.

**Cardinality — measured, not estimated**, on the same cluster and load:
12 `le` values × 3 (service, route) pairs = **36 of 62 total TSDB series**. At 18
`le` values: **54 of 80, +29%**, against a Prometheus observed at 4m CPU / 31Mi,
with `prometheus-config.yaml`'s allowlist already bounding ingestion. The count is
linear in boundaries × routes × scrape targets. Revisit if route cardinality or the
replica ceiling grows materially.

**`internal/scaleout/sampler.go` needed no change.** `quantileFromBucketDeltas`
sorts whatever upper bounds the exposition carries and assumes no particular set —
verified by test rather than by reading: `recorder_test.go` now pins **both**
readings of one sub-millisecond distribution, **4.75 ms** through the old
boundaries against **0.25 ms** through the new. The pair demonstrates what the
change bought instead of asserting the new figure alone, and it fails if anyone
makes that function boundary-dependent.

## Verification

- `make verify` — exit 0, 13 `OK` blocks.
- `gofmt` clean, `go build ./...` clean.
- `TestQuantileFromBucketDeltas` — 6 cases, including the new pair.

### The acceptance test: p95 moved off 4.75

Images rebuilt, loaded into kind and rolled out across all four domain services,
then the ratified 200 req/s driven through the benchmark's own generator.
**p95 read through Prometheus's `histogram_quantile` over the same 10 s window
`get_metrics` uses:**

| Route | p95 before | p95 after |
|---|---|---|
| `frontend` `POST /orders` | 4.75 ms | **2.4130 ms** |
| `checkout` `POST /checkout` | 4.75 ms | **0.4895 ms** |
| `catalog` `GET /catalog/{id}` | 4.75 ms | **0.4617 ms** |

Three routes that were **indistinguishable** — all pinned to the same artifact —
now separate by a factor of five, and the fan-out path is visibly the slow one.
That separation is the capability AD-25's normal range needs and never had.

The raw exposition shows the distribution the old histogram could not hold:
of catalog's 16,038 observations, 0 below 0.05 ms, 11 in (0.05, 0.1], **11,517 in
(0.1, 0.25]**, 4,479 in (0.25, 0.5], 21 in (0.5, 1], 10 in (1, 2.5] and none above.
Computing p95 by hand off those counts gives 0.457 ms against Prometheus's
0.4617 ms over a different window — consistent.

### Cardinality: predicted, then measured

Predicted before the change from the measured 12 `le` × 3 pairs: 54 bucket series
of 80 total. **Measured after: 54 bucket series, 80 total, 18 distinct `le`
values** — exactly as predicted, +29% on total series.

### Ratification condition 1, incidentally evidenced

The generator reported `achieved_rate` **199.99418115297394** against
`target_rate` 200 for the measurement window — the aggregate-throughput evidence
condition 1 requires, recorded here because this story happened to produce it.
Conditions 2 and 3 are **not** discharged by this story and remain Story 10.4's:
this was a single-pod-per-service measurement, so no per-pod split was at issue,
and no saturation signals were gathered.

## Housekeeping

- The generator was stopped at the end of the run (`{"state":"stopped"}`) and the
  port-forwards closed. The cluster is back to idle.

## Review, 2026-12-22

Reviewed before merge. `make verify` green (exit 0, 13 `OK`), nothing breaks, and
the acceptance test passes — but the review found one class of problem the
implementation had not considered, and it is the user's own stated rule arriving
from an unexpected direction.

### R1 (high) — eleven sites carry 4.75 ms as "the measured healthy p95", and one of them is a hard refusal

The change fixed the metric and **did not sweep the figure it invalidated**. Found
by grep across the tree, excluding the run archives:

| Site | What it is |
|---|---|
| `deploy/helm/.../templates/_fault.tpl:231` | **a hard Helm `fail`** |
| `deploy/helm/.../templates/_fault.tpl:223` | the comment above it |
| `deploy/helm/.../values.yaml:717` | published chart documentation |
| `cmd/fault-daemon/main.go:235` | a **user-facing error message** |
| `cmd/fault-daemon/main.go:91`, `:240` | the reasoning behind the magnitude |
| `cmd/fault-daemon/main_test.go:305` | test rationale |
| `internal/controlplane/k8sclient/fault_chart_test.go:201`, `:216`, `:270` | asserts the string `4.75ms` is published |
| `internal/episode/reset_test.go:242` | fixture rationale |

The load-bearing one is `_fault.tpl:231`. It **refuses** any latency fault below
1 ms, justified in these words: *"The measured healthy p95 on the request path is
4.75ms (E1 run 20261214T154235Z-e1), so a sub-millisecond delay perturbs nothing a
measurement can see."* That premise is now false by an order of magnitude — the
measured healthy p95 is **0.4617 ms** on catalog and **2.4130 ms** on the frontend
fan-out path — so a 0.5 ms delay would now be plainly visible against catalog's
baseline. The chart refuses a legitimate configuration on a figure that was never a
measurement, and it cites an E1 run whose number was the artifact.

**Nothing was changed here, deliberately.** Re-deriving the floor needs the
per-runtime p95 distribution that Story 10.4 measures, and picking a new floor now
would be inventing a calibration value — the one thing this epic exists to stop.
The floor may also still be correct for an unrelated reason (tc/netem granularity),
which is itself a question for whoever re-derives it. Routed to **Story 10.2**,
whose enumerated blast radius has been extended to carry all eleven sites, with
`_fault.tpl`'s refusal named as the priority because it is the only one with
behavioural force.

### R2 (medium) — the warm-judge latency criterion is still vacuous, now in the other direction

With a `warmBaseline.p95LatencyMs` of 4.75 and `latencyEpsilon` 0.05, the criterion
passes anything at or below 4.9875 ms. The real p95 is 0.4617 ms, so it now passes
by a **10× margin** rather than by artifact equality. The half of every warm verdict
that reads latency therefore still decides nothing — before the change because the
measurement was an artifact, after it because the baseline is. This is exactly
Story 10.2's subject and is listed in its brief already; recorded here because the
change moved the *reason* without moving the *conclusion*, which is the kind of
thing a reassessment can mistake for "unchanged, no action".

### R3 (low) — one correct historical record, deliberately left alone

`conformance/analyse-e1.py:374` quotes `4.75 -> 4.75 -> 4.75` as what the
2026-12-14 run measured. That is a true statement about that run and must stay. Its
*cause* is now fixed, which is worth a pointer when Story 10.2 reaches the E1
Metrics row, but the figure itself is not to be rewritten.

### What the review did not find

No behavioural regression. `metricsquery` builds its `histogram_quantile` query
without naming boundaries; `check-run.py` validates no latency range; the
Prometheus allowlist matches the bucket metric by name, so new `le` values are
ingested without a config change; and the full gate is green with the two new
boundary cases passing.

## What this story does NOT close

- AD-29 step 2 itself. This story made the baseline *measurable*; Story 10.4
  measures it, as a normal range per runtime, under the ratification's three
  binding conditions.
- Story 10.2's reassessment. The four threshold files' `p95LatencyMs` fields are
  still the old artifact, and this story deliberately re-stamped nothing — the
  evidence above is precisely why they cannot be carried across resolutions.
- The four calibration runtimes. Only Go is deployed on this cluster; the
  java/node/python baselines are Story 10.2's and 10.4's to re-measure.
