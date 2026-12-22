---
story_id: '1'
spec: spec-calibration-records
title: Histogram resolution and the metric-series budget
status: 'in-progress'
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

## Open at time of writing

- **Live end-to-end verification that p95 moves off 4.75** is the story's own
  acceptance test and requires the rebuilt images rolled onto the cluster.
- The generator was left running at 200 req/s for the measurement and must be
  stopped when the story closes.
