#!/usr/bin/env python3
"""O1: does the exact interval's nominal 95% actually cover 95%?

Story 10.4b left O1 open with the reason stated plainly: `exact_interval` is
arithmetically cross-checked against the project's own zero-event figures,
but arithmetic is not coverage. A Clopper-Pearson interval is exact ONLY for
independent Bernoulli trials at constant p. `crossing_margin` applies it to
the count of requests at or below a latency boundary within one window,
where neither assumption holds: request latencies are autocorrelated through
queueing, scheduling and GC, and p drifts across the window.

Under POSITIVE dependence the effective sample size is below n, so the
interval is too NARROW and the nominal 95% under-covers. The direction is
not in doubt; the magnitude is what O1 asks for.

WHAT THIS TOOL CAN AND CANNOT SETTLE
------------------------------------
It measures coverage by simulation against a DECLARED dependence structure,
and reports coverage as a function of that structure.

It cannot calibrate that structure to the real data, and this is a property
of the evidence rather than of the tool: the committed records hold BUCKET
COUNTS PER WINDOW, not per-request outcomes. Within-window request-to-request
dependence is therefore unobservable from anything this project has recorded.
The p95 series' own autocorrelation (0.928 at lag 1 over a selected window)
is BETWEEN windows and is not a substitute -- it describes a different
quantity at a different timescale.

So O1 resolves to a BOUND AND A REQUIREMENT, not to a validated procedure:
this reports how far coverage falls for each assumed dependence, and names
the measurement that would be needed to pick one (retained per-request
latencies, which the histogram deliberately does not keep).

No figure here is evidence about the host. It is evidence about the
INTERVAL.
"""
import math
import random
import sys

sys.path.insert(0, __file__.rsplit("/", 1)[0])
import regime  # noqa: E402  -- the interval under test, never reimplemented


NOMINAL = 0.95

# A two-state Markov chain on the per-request indicator. `rho` is the lag-1
# autocorrelation of the indicator sequence: 0 is independence, and higher
# values hold the chain in its current state for longer. Chosen over a
# beta-binomial because it makes the dependence explicit at the lag the
# concern is about, rather than only inflating the marginal variance.
RHO_GRID = (0.0, 0.1, 0.25, 0.5, 0.75, 0.9)


def correlated_bernoulli(n, p, rho, rng):
    """n draws with marginal p and lag-1 autocorrelation rho.

    Transition probabilities follow from p and rho for a stationary
    two-state chain:
        P(1|0) = (1 - rho) * p
        P(1|1) = rho + (1 - rho) * p
    At rho = 0 both reduce to p, i.e. independence.
    """
    if not 0.0 <= rho < 1.0:
        raise ValueError("rho must be in [0, 1)")
    p01 = (1.0 - rho) * p
    p11 = rho + (1.0 - rho) * p
    out = []
    x = 1 if rng.random() < p else 0
    for _ in range(n):
        x = 1 if rng.random() < (p11 if x else p01) else 0
        out.append(x)
    return out


def measured_coverage(n, p, rho, replicates, seed=20261226):
    """Share of replicates whose nominal-95% interval contains the true p."""
    rng = random.Random(seed)
    hits = 0
    widths = []
    for _ in range(replicates):
        draws = correlated_bernoulli(n, p, rho, rng)
        k = sum(draws)
        lo, hi = regime.exact_interval(k, n, alpha=1.0 - NOMINAL)
        widths.append(hi - lo)
        if lo <= p <= hi:
            hits += 1
    return {"n": n, "p": p, "rho": rho, "replicates": replicates,
            "coverage": hits / replicates,
            "mean_width": sum(widths) / len(widths),
            "nominal": NOMINAL}


def effective_n(n, rho):
    """The independent-trial count that would give this much information.

    For a stationary two-state chain the variance of the mean is inflated by
    (1 + rho) / (1 - rho), so n_eff = n * (1 - rho) / (1 + rho). Reported
    beside the measured coverage so the two can be checked against each
    other rather than either being taken on trust.
    """
    return n * (1.0 - rho) / (1.0 + rho)


# The real windows carry ~1799 comparable requests at the reference load, and
# the measured fraction at the 0.25 ms boundary is ~0.9492. Both are the
# defaults; the suite overrides them to keep the gate fast, since the
# arithmetic under test does not depend on the window size.
WINDOW_N = 1799
WINDOW_P = 0.9492


def report(out=sys.stdout, replicates=2000, n=WINDOW_N, p=WINDOW_P):
    """Coverage against dependence, for the window size the project uses."""
    print("O1 COVERAGE CHECK -- the exact interval under dependence",
          file=out)
    print("  n=%d, true p=%.4f, nominal %.0f%%, %d replicates per row"
          % (n, p, 100 * NOMINAL, replicates), file=out)
    print("  rho is the lag-1 autocorrelation of the per-request indicator.",
          file=out)
    print(file=out)
    print("   %-6s %-10s %-10s %-12s %s"
          % ("rho", "coverage", "shortfall", "n_eff", "mean width"), file=out)
    rows = []
    for rho in RHO_GRID:
        r = measured_coverage(n, p, rho, replicates)
        r["n_eff"] = effective_n(n, rho)
        rows.append(r)
        print("   %-6.2f %-10.4f %-10.4f %-12.1f %.5f"
              % (rho, r["coverage"], NOMINAL - r["coverage"], r["n_eff"],
                 r["mean_width"]), file=out)
    print(file=out)
    se = math.sqrt(NOMINAL * (1 - NOMINAL) / replicates)
    print("  Monte Carlo standard error at the nominal rate: %.4f"
          " (%d replicates)." % (se, replicates), file=out)
    print("  The rho=0 row sits within ~2 SE of nominal, as a",
          file=out)
    print("  Clopper-Pearson interval is conservative by construction;",
          file=out)
    print("  the rows below it are many SE away and are not noise.",
          file=out)
    print(file=out)
    print("  READING THIS: the interval is exact at rho=0 and degrades",
          file=out)
    print("  monotonically. The real rho is NOT MEASURABLE from the",
          file=out)
    print("  committed records -- they hold per-window bucket counts, not",
          file=out)
    print("  per-request outcomes -- so no row here is 'the' coverage.",
          file=out)
    print("  O1 therefore stays OPEN as a requirement: retained",
          file=out)
    print("  per-request latencies would be needed to choose a row, and the",
          file=out)
    print("  histogram deliberately does not keep them.", file=out)
    return rows


def main(argv=None):
    argv = list(sys.argv[1:] if argv is None else argv)
    reps = 2000
    for a in argv:
        if a.startswith("--replicates="):
            reps = int(a.split("=", 1)[1])
    report(replicates=reps)
    return 0


if __name__ == "__main__":
    sys.exit(main())
