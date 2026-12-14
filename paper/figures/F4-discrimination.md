**Figure F4 — a consumer's behaviour changes measurably with the declared startup dynamics.**

The same benchmark application under the same offered-load profile (400 req/s, replayed identically) and the same Kubernetes HPA on CPU, with only the declared warm-up preset differing. **(A)** The Ready-to-warmed gap — the interval between a pod reporting Ready and carrying its share of load — is 6.30 s (range 0.93 s, n=3) with warm-up off and 384.36 s (range 13.14 s, n=3) at jvm-like: a factor of 61, with no overlap between the arms' ranges. The autoscaler is blind to this interval in both arms. **(B)** Declared-SLO violation time does not separate the arms: 1 of 3 jvm-like runs is non-zero (max 6.00 s), so the 2.00 s arm mean rests on a single run. **(C)** Served-rate shortfall is 0.00 s in all 6 runs. B and C are reported as null results; only the gap discriminates.

The HPA is an instrument in this experiment, not a subject: the figure makes no claim about any autoscaler, and no autoscaler is compared with another.

---

Rendered by `Benchmark/probe/render-f4.py` from `matrix-20261214T142353Z.json`. Re-render after any new matrix run; do not edit the SVG by hand.

Per-run values (s):

| arm | repeat | run | Ready-to-warmed gap | declared dial | declared-SLO violation | served-rate shortfall |
|---|---|---|---|---|---|---|
| off | 1 | `20261214T115139Z-off-r1` | 6.61 | — | 0.00 | 0.00 |
| off | 2 | `20261214T121708Z-off-r2` | 5.68 | — | 0.00 | 0.00 |
| off | 3 | `20261214T124232Z-off-r3` | 6.60 | — | 0.00 | 0.00 |
| jvm-like | 1 | `20261214T130749Z-jvm-like-r1` | 386.69 | 371.58 | 0.00 | 0.00 |
| jvm-like | 2 | `20261214T133308Z-jvm-like-r2` | 376.62 | 372.00 | 0.00 | 0.00 |
| jvm-like | 3 | `20261214T135831Z-jvm-like-r3` | 389.76 | 377.10 | 6.00 | 0.00 |
