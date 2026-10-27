# Warmed-judgement thresholds, per runtime

`internal/warmjudge` reads one of these per calibration run
(`run-calibration.sh --thresholds`). Every field is mandatory and nothing
has a default: the window, both epsilons, and a `warmBaseline` whose
`recordedFrom` names the run its figures came from.

| File | State | Purpose |
|---|---|---|
| `bootstrap.yaml` | shipped | The sentinel used by a **bootstrap** run, whose job is to produce a baseline and which therefore does not have one yet. Its baseline is deliberately unmatchable, so every verdict it emits is inert and meaningless by construction; a bootstrap run's output is the raw series, never the stage column. |
| `go.yaml`, `node.yaml`, `java.yaml`, `python.yaml` | not yet measured | Each runtime's real thresholds, created from that runtime's bootstrap run. |

A per-runtime file cannot be written before its bootstrap run, because
`warmBaseline` is the steady p95 and served-rate-per-CPU that run measures.
Copying another runtime's figures would make a JVM be judged against Go's
warm behaviour, which is exactly the comparison the baseline exists to
prevent.
