# Live-vs-replay divergence mechanisms

The three ways the live judgement and the offline replay can disagree, as verified at source by the Epic 8 retrospective (F-9, F-11). Line references are against `Benchmark/` at commit `a88ac25`.

## In scope for this spec

### M1 — An all-NotReady tick resets every streak live and preserves it offline (F-9 mechanism 1)

`internal/scaleout/recorder.go:366` calls `r.judge.Judge(samples)` unconditionally. With no Ready pods it passes an empty map, and `warmjudge.Judge` deletes every streak — the live run's streaks are destroyed. That same tick writes **zero sample rows**, because rows are only written for Ready pods, so `internal/scaleoutreport/load.go:330`'s `groupRounds` recovers no round for it and `replay` (`sensitivity.go:459`) never judges it. The streak survives the gap offline.

Reachable by a readiness flap, or by the crash-looping warm-up that the recorder's own comment calls "one of the states this tool exists to observe".

**Why it needs CAP-1 first:** the tick left no trace in the file. It is only observable as a gap in a stamped index sequence — which is why M1 and M2 below are one change, not two.

### M2 — Round recovery merges two name-order-disjoint ticks (F-11)

`load.go:330` cuts a round when a pod name stops strictly increasing. Story 8.12's review replaced a weaker "a pod repeats" rule with this one and documented the case that rule missed. The **converse** is still open: two consecutive ticks whose Ready pod sets are name-order-disjoint — tick *k* = `{svc-aaa}`, tick *k+1* = `{svc-zzz}` — are written `aaa, zzz`, which is strictly increasing, so they merge into one round.

Reachable whenever the lowest-named Ready pod of a tick sorts after the highest-named of the previous one: a rolling restart, an eviction plus replacement, a readiness flap on a two-pod service.

Found independently by both review lenses **and** by Story 8.12's own walkthrough, which flagged it as the top residual risk. The `Round` doc argues carefully against the weaker rule and does not mention this one.

**Note on commit `233a149`:** it pinned the write-order dependency, and its comment implies that order is sufficient for round recovery. Order is **necessary but not sufficient** — this finding is the proof — so that comment is corrected by this change.

## Already closed

### M3 — The sustained round count re-derived over an approximate cadence (F-9 mechanism 2)

The replay re-derived the sustained round count by `ceil` over a cadence that could be the *median gap between ticks* rather than the recorder's own stamped interval. 0.998s against a nominal 1s turns `warmSustainedFor: 5s` into 6 required rounds instead of 5, and the same approximate figure then drove the back-dating.

**Closed** in commit `a88ac25`: the sensitivity view now takes the stamped interval only and refuses rather than approximating. All 46 committed runs carry `timestamp_resolution_seconds`, so the strictness costs nothing today.

## Out of scope — disclosure only

### M4 — The pre-`warmSustainedFor` archive (F-9 mechanism 3)

8 of 30 committed runs carry a `warmed` row produced before the sustained rule existed, so their recorded gap and today's replay answer different questions. Already ledgered by the retrospective. Re-recording the archive is a non-goal: those runs are evidence.

## The guard these mechanisms defeat

`TestBuildSensitivity_CentrePointEqualsTheRecordedGap` (`sensitivity_test.go:18`) does pin live-vs-replay agreement end to end — but, in the adversarial lens's own words, "for one pod, on one run, with no zero-row tick and no never-comparable seeded pod in it." Every mechanism above is narrower than the guard is wide. Widening that guard to cover M1 and M2 is this spec's success signal.
