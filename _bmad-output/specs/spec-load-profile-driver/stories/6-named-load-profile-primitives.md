---
title: 'Named ramp/hold/spike load profile primitives'
type: 'feature'
created: '2026-09-21'
status: 'done'
route: 'oneshot'
review_loop_iteration: 0
context: []
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** A profile YAML file today can only describe stages as raw `{rate, duration}` entries, so common shapes (a gradual ramp up or down, a steady hold, a brief spike) require hand-rolling the stage array by hand (SPEC.md CAP-4).

**Approach:** Each entry in a profile file's `stages` list may now be either a raw `{rate, duration}` stage (unchanged) or exactly one of three named primitives: `hold` (`{rate, duration}`, semantically identical to a raw stage, named for readability) `spike` (same shape as `hold`, named to signal a deliberately brief burst) or `ramp` (`{from, to, duration, steps?}`, expanded client-side into `steps` evenly-spaced raw `{rate, duration}` sub-stages that linearly interpolate from `from` to `to`, `steps` defaulting to 10 when omitted). Expansion happens entirely in `validateProfile`, before any HTTP call — `runProfile` and the Workload HTTP API are both untouched, matching CAP-4's "pure syntax sugar" framing.

</frozen-after-approval>

## Implementation Notes

- `cmd/profile-runner/main.go` only -- `runProfile`, `run()`, the Workload HTTP API, and CAP-5's results dump are untouched. `Stage` gains optional `Ramp`/`Hold`/`Spike` fields (with `NamedStage` shared by hold/spike and a new `RampStage`); `validateProfile` enforces exactly one shape per entry (raw `{rate, duration}` counts as one shape) and expands whichever is present into the flat `[]parsedStage`, so multi-file chaining (CAP-6) and the stage-position error reporting keep working unchanged.
- Design decisions (SPEC.md's Assumptions explicitly left primitive syntax/defaults to this story): `hold` and `spike` are structurally identical to a raw stage (named for author intent only). `ramp` expands to `steps` sub-stages (default `rampDefaultSteps` = 10, must be >= 2) of equal duration `dur/steps` (last one absorbs the integer-division remainder so durations sum exactly), with rate_i = from + (to-from)*i/(steps-1), so the first sub-stage is exactly `from` and the last exactly `to`. Fixed step *count* rather than fixed step *duration*, so a long ramp can't generate an unbounded number of `set_rate` calls.
- `from == to` is accepted (a flat ramp is harmless, just `steps` identical sub-stages); `steps: 0` explicit is treated the same as omitted (documented on `RampStage`).
- Test note: the canonical ramp-up -> hold -> ramp-down comparison test uses ms-scale durations; first draft used real seconds and took 20s.

## Review Triage Log

### 2026-09-21 — Review pass (blind-hunter, oneshot)
- 8 findings -- high 0, medium 0, low 8 (5 patched/addressed, 3 rejected)
- `[low]` `[patch]` Package doc comment at the top of `main.go` wasn't updated for CAP-4 (it names CAP-6 and CAP-5). Applied.
- `[low]` `[patch]` No invalid-input test table for hold/spike (`parseNamedStage`'s rate/duration validation was untested; ramp and raw both had one). Applied: `TestValidateProfile_HoldAndSpikeInvalid`, covering both names.
- `[low]` `[patch]` `expandRamp` had no upper bound on `steps`, so a typo like `steps: 5000000` would build a huge stage list and fire that many `set_rate` calls. Applied: `maxRampSteps` = 10000 with a validation error (bounds stage count only, never rate -- AD-23 unaffected); covered by a new case in `TestValidateProfile_RampInvalid`.
- `[low]` `[patch]` `--profile` help text listed the four stage shapes but not the exactly-one-per-entry rule. Applied.
- `[low]` `[addressed]` Spec's Implementation Notes empty at review time -- filled in by this Finalize pass.
- `[low]` `[reject]` `steps: 0` explicit is indistinguishable from omitted (would need `*int`). Rare author mistake, already documented on `RampStage` ("omitted/zero"), and a pointer field is more than a simple correction for the payoff.
- `[low]` `[reject]` `from == to` ramp accepted without comment/test. Not a defect: it expands to identical sub-stages, which is valid and harmless; now recorded in Implementation Notes.
- `[low]` `[reject]` `omitempty` tagging inconsistency across `Stage`/`NamedStage`/`RampStage`. Cosmetic; these types are unmarshal-only.
- Verified: `go build ./...`, `go vet ./...`, `gofmt -l .` clean; `go test ./cmd/profile-runner/... -race -count=1` clean; full-repo `go test ./... -count=1` all pass.

### 2026-09-21 — Review pass (`code-review` skill, PR #3)
- 7 findings -- high 0, medium 4, low 3 (6 patched, 1 rejected)
- `[medium]` `[patch]` Profile YAML was decoded non-strictly, so a misspelled optional key (e.g. `step` for a ramp's `steps`) was silently ignored and ran the default 10 steps -- previously a typo'd *required* field at least errored. Applied: `loadProfile` uses `yaml.UnmarshalStrict`. Test: `TestLoadProfile_RejectsUnknownKeys`.
- `[medium]` `[patch]` `run()`'s "starts at overall stage N" counted expanded sub-stages while `validateProfile`'s own "stage N" counts file entries, so a ramp in file A made file B report as "starting at overall stage 11" with only one entry in A. Applied: the position now counts profile entries. Test: `TestRun_ProfileFilePositionCountsEntriesNotExpandedStages`.
- `[medium]` `[patch]` The last ramp sub-stage's rate, `From + (To-From)*i/(steps-1)`, could land one ulp off `To` (e.g. 1.1 -> 7.7 gave 7.699999999999999), contradicting the documented "exactly To". Applied: last sub-stage is pinned to `To`. Test: `TestValidateProfile_RampEndpointsAreExact` -- first draft used endpoints that happen not to drift and passed even with the fix removed; caught by temporarily removing the pin, then switched to endpoints (7.7, 12.9) that do drift, confirmed failing without the pin and passing with it.
- `[low]` `[patch]` `rate: 0` with no duration reported the generic "specify a raw {rate, duration}..." error instead of "rate must be > 0" (an explicit zero is indistinguishable from absent). Applied: the generic message now says `{rate > 0, duration}`; a full fix would need pointer fields, not worth it.
- `[low]` `[patch]` The rate>0 / parse-duration / duration>0 rule was written three times, with identical hold/spike cases. Applied: shared `parseRateDuration` helper (replaces `parseNamedStage`), hold/spike collapsed into one case; raw-stage error text unchanged.
- `[low]` `[patch]` The CAP-4 success-criterion test compared only sent rates, so a wrong sub-stage duration split would pass. Applied: it now also compares the parsed stage sequences (rate and duration) of the primitive vs. hand-written profile with `reflect.DeepEqual`.
- `[medium]` `[reject]` A ramp can be split into tiny sub-stages (up to 10000, no minimum step duration), so each sub-stage's two serial HTTP calls make wall time exceed the declared duration and 1ms achieved-rate windows can be noise. Real but self-inflicted (an author choosing `steps: 10000` over 10s), the same per-stage overhead already applies to any raw 1ms stage, and a minimum step duration is a new tunable that would also break this suite's ms-scale test convention. `maxRampSteps` already bounds the worst case.
- Verified: `go build ./...`, `go vet ./...`, `gofmt -l .` clean; `go test ./cmd/profile-runner/... -race -count=1` clean; full-repo `go test ./... -count=1` all pass.
