# Warmed-judgement thresholds, per runtime

`internal/warmjudge` reads one of these per calibration run
(`run-calibration.sh --thresholds`) and per CAP-4 episode reset
(`control-plane lifecycle reset --thresholds`). Every field is mandatory and
nothing has a default: the window, both epsilons, and a `warmBaseline` whose
`recordedFrom` names the run its figures came from and whose
`recordedAtPerPodRate` states the per-pod offered rate it was measured at.

`recordedAtPerPodRate` is required because the baseline is **load-specific**
(Story 7, Finding 5) and that has to be *checkable*, not merely written down:
`recordedFrom` records the same condition in prose, but it is free text and
must never be parsed for a number. Every file here carries `200`, which is
the 200 req/s single-pod condition its own `recordedFrom` already names — a
transcription, not a new measurement. CAP-4's reset is the consumer: below
`warmjudge.MinWarmPodsForMedian` warm pods it compares its own offered rate
per pod against this field and **refuses** if they differ, rather than
stretching a single-pod baseline to a rate it was never measured at.

| File | State | Purpose |
|---|---|---|
| `bootstrap.yaml` | shipped | The sentinel used by a **bootstrap** run, whose job is to produce a baseline and which therefore does not have one yet. Its baseline is deliberately unmatchable, so every verdict it emits is inert and meaningless by construction; a bootstrap run's output is the raw series, never the stage column. |
| `go.yaml`, `node.yaml`, `java.yaml`, `python.yaml` | **shipped, measured 2026-10-27** | Each runtime's real thresholds. `warmBaseline` is the pooled steady tail of **two** independent bootstrap runs of that runtime at 200 req/s, and `recordedFrom` names both. Every file carries **three** caveats you should read before trusting a verdict judged with it. **(1) The `p95LatencyMs` in all four is INVALID as of 2026-12-22 and must not be used, quoted or carried forward** (Story 10.2, `spec-calibration-records`): it was always a histogram-bucket artifact rather than a latency measurement, and Story 10.1 has now measured what the real figure is — 0.4617 ms on the Go catalog at this same 200 req/s, roughly an order of magnitude below what these files record. The figures are left in place only because `warmjudge` refuses a file whose `warmBaseline.p95LatencyMs` is `<= 0`, and they have **not** been re-stamped: the retained runs stored only the interpolated p95, and resolution lost at write time cannot be recovered at read time, so a fresh run under the new boundaries is the only route to a real number and that run is **Story 10.4's**. Treating the latency half of every verdict judged with these files as carrying no information is no longer advice you have to remember: each file now also declares `warmBaseline.p95LatencyMsValid: false`, and `warmjudge` answers that with a third authority, `AuthorityRefused` -- **no pod is newly latched warm, no streak accumulates toward a latch**, `RefP95LatencyMs` reports 0, and the recorded `authority` field in the run's JSONL says which it was, so the refusal is auditable in the artifact rather than only true in memory. `p95LatencyMsValid` is **required with no default**, and an omitted one is treated exactly like `false`, because an undeclared validity must never *grant* authority. The route to a judgeable verdict is `AuthorityMedian` -- two live warm pods, which caveat (2)'s 2 -> 3 scale-out already arranges -- and **CAP-4's episode reset cannot complete against any of these four files until Story 10.4 re-measures a baseline**, which `episode.Reset` now refuses at entry rather than letting it time out on a pod that silently never warms. `servedRatePerCPU` is unaffected throughout, having never been read from the histogram. **A baseline may no longer declare itself valid by assertion** (Story 10.3): `p95LatencyMsValid: true` is refused unless the baseline also carries a `validity` block, and that block is checked by **resolving records and recomputing figures** rather than by being present -- every named run must resolve to a real run record under `runs/`, each run's own `offered_rate` must equal both the baseline's `recordedAtPerPodRate` and the ratified reference load in `../records.json` (three figures agreeing, so one copied from another is caught), each run's `cpu_limit`, `mode` and image digest must match what the baseline claims, the sample count is recomputed from the runs' own series, and the recorded histogram boundary hash must equal the one the binary exports -- refused in **either** direction, so a baseline survives no resolution change. `make verify` re-runs that verification over every file in this directory, and `cmd/scaleout-recorder` runs it before any cluster call. The gate also requires `evidence.steadinessState: PASS`, and **the steadiness band is still provisional**, so no file can claim validity today and `../RECORDS.md` publishes that consequence: until the band resolves, CAP-4's episode reset stays refused for every runtime. **(2)** The baseline is **load-dependent**, so it is not a valid reference for a 1 -> 2 scale-out (Story 7, Finding 5) -- resolved 2026-10-28 by scaling 2 -> 3 instead, which puts the verdict under `AuthorityMedian` and makes these baselines a fallback rather than the reference. |

A per-runtime file cannot be written before its bootstrap run, because
`warmBaseline` is the steady p95 and served-rate-per-CPU that run measures — noting caveat (1) above, which makes the p95 half of every shipped file invalid pending Story 10.4, and refused rather than merely distrusted. **`bootstrap.yaml` declares `p95LatencyMsValid: false` too**, which is why a bootstrap run now reaches no warm verdict at all instead of an inert one: this file's own promise that "every verdict it emits is inert and meaningless by construction" is enforced rather than documented, and the run's output is the raw series, which is what a bootstrap was always for. Story 10.4's procedure starts here for exactly that reason.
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
