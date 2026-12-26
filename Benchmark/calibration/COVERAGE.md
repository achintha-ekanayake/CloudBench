# O1: what the exact interval's nominal 95% is actually worth

Generated evidence for the O1 question Story 10.4b left open. Produced by
`coverage.py`; graded by `test_coverage.py`, which is in `make verify` via
`check-calibration`.

## The question

`regime.exact_interval` is a Clopper–Pearson interval, and Story 10.4b
cross-checked its **arithmetic** against the project's own zero-event
figures. Arithmetic is not coverage. Clopper–Pearson is exact only for
**independent** Bernoulli trials at constant *p*, and `crossing_margin`
applies it to the count of requests at or below a latency boundary within
one window — where request latencies are autocorrelated through queueing,
scheduling and GC, and *p* drifts across the window.

Under positive dependence the effective sample size is below *n*, so the
interval is too **narrow** and the nominal 95% **under-covers**. The
direction was never in doubt. O1 asked for the magnitude.

## The measurement

Per-request indicators are simulated as a stationary two-state Markov chain
with marginal *p* and lag-1 autocorrelation ρ, at the real window size
(n = 1799) and the real measured fraction (p = 0.9492). 400 replicates per
row; Monte Carlo standard error at the nominal rate is **0.0109**.

| ρ | coverage | shortfall | n_eff | mean width |
|---|---|---|---|---|
| 0.00 | 0.9625 | −0.0125 | 1799.0 | 0.02079 |
| 0.10 | 0.9275 | 0.0225 | 1471.9 | 0.02076 |
| 0.25 | 0.8900 | 0.0600 | 1079.4 | 0.02076 |
| 0.50 | 0.7600 | 0.1900 | 599.7 | 0.02083 |
| 0.75 | 0.5675 | 0.3825 | 257.0 | 0.02047 |
| 0.90 | 0.3375 | 0.6125 | 94.7 | 0.01981 |

The ρ=0 row sits about one SE above nominal, which is Clopper–Pearson being
conservative by construction. Every row below it is many SE away and is not
noise. **At ρ=0.90 a nominal 95% interval covers 34%.**

Note the mean width barely moves across the table. The interval does not
widen as dependence rises — it cannot, because it never sees the dependence.
That is the whole failure mode: the figure looks equally precise and is
progressively wrong.

## What this does NOT settle, and why

**The real ρ is not measurable from anything this project has recorded.**
The committed records hold per-window **bucket counts**, not per-request
outcomes, so within-window request-to-request dependence is unobservable.
The p95 series' own autocorrelation (0.928 at lag 1 over a selected window)
is **between** windows: a different quantity at a different timescale, and
not a substitute.

So no row above is "the" coverage, and this document does not name one.

## Disposition

**O1 resolves to a bound and a requirement, not to a validated procedure.**

- *Bound:* coverage is at or above nominal only at independence, and falls
  monotonically — reaching a third of nominal at strong dependence.
- *Requirement:* choosing a row needs **retained per-request latencies**,
  which the histogram deliberately does not keep. Acquiring them is a
  measurement change, not an analysis change, and is not in this story.

Until then, any interval `crossing_margin` publishes should be read as a
**lower bound on uncertainty**: the true interval is at least this wide and
may be several times wider. No decision in this epic currently rests on that
interval's width — `crossing_margin` is reported as context for the regime
step, never as a gate — so nothing is blocked by leaving O1 here, but
nothing may start resting on it either.
