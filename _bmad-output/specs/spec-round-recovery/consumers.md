# Consumers of the sample-row schema

`scaleout.SampleRow` (`internal/scaleout/jsonl.go`) is a published artifact contract, not an internal struct: **`spec-autoscaler-readiness`'s CAP-3** requires the raw per-pod series be kept so thresholds can be re-applied offline, so anything that can read the JSONL is a consumer. (That spec's capability numbering is its own; `CAP-N` in this spec folder means this spec's capabilities and nothing else.) Adding `round_index` touches all of them, and each row below states what the change requires of it.

## Go

| File | Role | Required of it |
|---|---|---|
| `internal/scaleout/jsonl.go` | Defines `SampleRow`; the schema itself | Add the field with its sentinel convention documented beside the existing `-1`-means-not-derivable note |
| `internal/scaleout/recorder.go` | **Writer.** Builds a round per tick, judges it (`:366`), writes rows for Ready pods only | Advance the index once per tick **including ticks that write no rows**, and stamp it on every row written |
| `internal/scaleoutreport/load.go` | **Reader.** Rebuilds rounds from the file (`groupRounds`, `:330`) | Group on the stamped index when present; keep the pod-order rule as the legacy path and as a cross-check; reconstruct empty rounds from index gaps |
| `internal/scaleoutreport/sensitivity.go` | Re-judges rounds offline (`replay`, `:459`) | Judge recovered empty rounds too, so streaks reset offline as they did live |
| `internal/scaleoutreport/model.go` | Reads rows for the timeline views | No behavioural change expected; confirm nothing infers tick identity itself |
| `internal/scaleout/recorder_test.go` | White-box tests over the writer | Expect churn: AGENTS.md's pitfall about tests depending on a state-transition method's current behaviour applies directly here |

`internal/episode/reset.go` consumes `scaleout.Round` **live**, from `LastRound()`, never from the file. It is unaffected by the schema change but shares the `Round` type, so a field added to `Round` (as opposed to `SampleRow`) reaches it.

## Python

Each tool reads the sample JSONL directly and must keep working on both old and new files. All four read by key, so an unknown key is ignored — to be confirmed per tool rather than assumed.

| Tool | Reads | Required of it |
|---|---|---|
| `calibration/check-run.py` | `pod`, `seconds_since_start`, `request_count`, `cpu_seconds`, `ts`, `served_rate_per_cpu`, `error` | Nothing, if unknown keys are ignored. It decides which runs are citable, so a regression here re-decides which Helm presets ship |
| `calibration/derive-preset.py` | Sample rows via the citable ledger | Nothing expected; verify |
| `trace-replay/analyse-run.py` | `request_count`, `seconds_since_start`, `ts`, `pod`, `error` only — never the stage column or derived rates | Nothing expected; verify |
| `calibration/test_calibration.py`, `trace-replay/test_trace_replay.py` | Synthesize sample rows in fixtures | Fixtures that build rows by hand may need the new key once a reader requires it; they must stay valid as *legacy* rows to keep CAP-4 covered |

## The compatibility rule this produces

A 1-based index means `0` — the zero value a legacy row decodes to, and the value an absent JSON key yields in every one of these readers — is unambiguously "no index recorded". No reader needs a second has-index field, and no Python tool needs to distinguish null from missing.
