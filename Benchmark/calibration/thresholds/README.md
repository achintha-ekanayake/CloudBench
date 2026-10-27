# Warmed-judgement thresholds, per runtime

`internal/warmjudge` reads one of these per calibration run
(`run-calibration.sh --thresholds`). Every field is mandatory and nothing
has a default: the window, both epsilons, and a `warmBaseline` whose
`recordedFrom` names the run its figures came from.

| File | State | Purpose |
|---|---|---|
| `bootstrap.yaml` | shipped | The sentinel used by a **bootstrap** run, whose job is to produce a baseline and which therefore does not have one yet. Its baseline is deliberately unmatchable, so every verdict it emits is inert and meaningless by construction; a bootstrap run's output is the raw series, never the stage column. |
| `go.yaml`, `node.yaml`, `java.yaml`, `python.yaml` | **shipped, measured 2026-10-27** | Each runtime's real thresholds. `warmBaseline` is the pooled steady tail of **two** independent bootstrap runs of that runtime at 200 req/s, and `recordedFrom` names both. Every file carries two caveats you should read before trusting a verdict judged with it: p95 is a histogram-bucket artifact rather than a latency measurement at this rate, and the baseline is **load-dependent**, so it is not a valid reference for a 1 -> 2 scale-out (Story 7, Finding 5) -- resolved 2026-10-28 by scaling 2 -> 3 instead, which puts the verdict under `AuthorityMedian` and makes these baselines a fallback rather than the reference. |

A per-runtime file cannot be written before its bootstrap run, because
`warmBaseline` is the steady p95 and served-rate-per-CPU that run measures.
Copying another runtime's figures would make a JVM be judged against Go's
warm behaviour, which is exactly the comparison the baseline exists to
prevent.

The epsilons are `0.05` in all four files, and deliberately the same in all
four: the baseline is what should differ per runtime, and letting the
tolerance differ too would make the four Ready-to-warmed gaps incomparable.
They were sized against the bootstrap condition -- an already-warm pod at
its bootstrap load reads below its own 0.05 threshold only 0.4% (Go), 1.5%
(Node) and 0.2% (Python) of the time -- and that is the condition they are
valid for. They are **not** a remedy for the load-dependence in Finding 5,
which moves a warm pod by up to 15.8%; widening them to cover it would hide
a systematic bias behind a tolerance.
