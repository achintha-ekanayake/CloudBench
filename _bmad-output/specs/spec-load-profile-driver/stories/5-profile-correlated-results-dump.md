---
title: 'Profile-correlated results dump'
type: 'feature'
created: '2026-09-21'
status: 'done'
route: 'oneshot'
review_loop_iteration: 0
context: []
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** Running a load profile via `profile-runner` today leaves no durable record of what actually ran — no way to correlate stage timing and configured-vs-achieved rate against Metrics afterward (SPEC.md CAP-5).

**Approach:** After each stage's wait ends (full duration elapsed or the run was interrupted), `profile-runner` samples the generator's achieved rate via the existing `GET /api/workload/status` endpoint (CAP-3, Story 4) and records that stage's start time, end time, configured rate, and achieved rate. Once the run ends (normally, on error, or on interrupt), it writes one JSON artifact naming the profile file(s) and every stage actually executed. Deliberately excludes latency/error-rate/throughput — that stays Metrics' job (SPEC.md Non-goals).

</frozen-after-approval>

## Implementation Notes

- `cmd/profile-runner/main.go`: after each stage's `set_rate` and wait (whether ended by the timer or by an interrupt), samples `GET /api/workload/status`'s new `achieved_rate` field (CAP-3, Story 4) and records a `stageResult{ConfiguredRate, AchievedRate, StartTime, EndTime}`. `runProfile` now returns `([]stageResult, error)` instead of just `error`. `callWorkload` now returns the response body bytes on 2xx (previously discarded them) so the new `getWorkloadAchievedRate` helper can decode `achieved_rate` from it; the three existing start/set_rate/stop call sites just ignore the new return value.
- New `--output` flag (default: `profile-result-<UTC timestamp>.json` in the current directory, via extracted `defaultResultsPath` for testability) writes one JSON `runResult{ProfileFiles, Stages}` artifact after the run ends -- attempted regardless of the run's own outcome (success, error, or interrupt), so a partial run still leaves an artifact for whatever stages did complete. `writeResultsArtifact` is a no-op when no stage ever completed (e.g. `start()` itself failed), so no empty/misleading file is written in that case.
- Design decision (not an intent gap -- the spec explicitly left the artifact format open): a stage's *configured* rate is never re-queried from the server -- it's the value `set_rate` was just called with, already known locally. Only *achieved* rate needs the new `GET /status` round trip.
- Design decision: a failed achieved-rate sample (non-2xx status, or an undecodable body) is best-effort -- logged to stderr, `AchievedRate` left at 0, the run and the stage's own results entry both continue unaffected. CAP-5 is a correlation aid layered on top of CAP-1's existing run semantics, not a new failure mode.
- Design decision, revised after review (see Review Triage Log): an interrupted stage's achieved-rate sample is skipped entirely, not attempted with a shortened timeout -- see the triage entry for why.

## Review Triage Log

### 2026-09-21 — Review pass (blind-hunter, oneshot)
- 10 findings -- high 0, medium 2, low 6, false 1, defer 1 (info/docs)
- `[medium]` `[patch]` `run()`'s final completion message reported `len(stages)` (the configured total across all files) rather than the actual number of stages that ran, so on a clean interrupt (`runErr == nil` but the run stopped early) it could read "completed 3 stage(s)" directly beneath this story's own new "wrote results for 1 stage(s)" line -- a self-contradictory pair of lines for the same run. Applied: reworded to `"ran %d of %d configured stage(s) ..."` using `len(results)` for the actual count, `len(stages)` for the configured total, so the two lines can never disagree.
- `[medium]` `[patch]` The new per-stage `GET /status` sample ran synchronously (up to `statusSampleTimeout`, 10s) even on an interrupted stage, *before* the tail's `stop()` call -- working against `runProfile`'s own documented "stop must still go out regardless, promptly" guarantee, and specifically worst when the control-plane is already unresponsive (a plausible reason for the interrupt in the first place). Applied: the achieved-rate sample is now skipped entirely when the stage's wait ended via interrupt (`interrupted == true`); the stage still gets a `stageResult` entry (start/end time reflect what actually happened), just with `AchievedRate` left at 0 rather than sampled. Verified via `TestRunProfile_InterruptedMidProfile`, extended to assert the whole call returns within 2s (not up to statusSampleTimeout) and that no `GET /status` call is made for the interrupted stage.
- `[low]` `[patch]` No test exercised the interrupted-stage `stageResult` content itself (only that `runProfile` returned nil and `stop()` was called). Applied: extended `TestRunProfile_InterruptedMidProfile` to assert the interrupted stage's own result entry (when set_rate reached the server before cancellation raced it) has correct `ConfiguredRate`, `StartTime <= EndTime`, and `AchievedRate == 0`.
- `[low]` `[patch]` No test exercised a failed achieved-rate sample (`GET /status` returning non-2xx). Applied: added `TestRunProfile_FailedAchievedRateSampleDoesNotFailStage`, asserting the run still succeeds, the stage still gets a results entry with `AchievedRate == 0`, and the failure is logged to stderr.
- `[low]` `[patch]` No test exercised `writeResultsArtifact`'s own write failure (e.g. `--output` pointing at a nonexistent directory) surfacing through `run()`. Applied: added `TestRun_ResultsArtifactWriteFailureSurfacesAsRunError`.
- `[low]` `[reject]` A failed achieved-rate sample is recorded as `AchievedRate: 0` with no distinguishing marker from a genuine zero reading. Real, but rare in practice (the same control-plane the status call targets just answered a `set_rate` call successfully moments earlier) and the smallest real fix -- a new schema field such as `achieved_rate_available` -- is a JSON-artifact public-API addition, not a simple correction; the existing stderr log already lets an operator correlate the anomaly. Meets the "rarely hit + fix bigger than a simple correction" reject bar.
- `[low]` `[reject]` `defaultResultsPath` has only 1-second resolution and no collision guard -- two runs completing within the same UTC second would silently overwrite each other's default-named artifact. Rare in practice (a real load-profile run takes minutes; the default path is a convenience for a single ad hoc run, and anything scripted/repeated is expected to pass `--output` explicitly), and any real fix is unlikely to matter for the intended usage pattern.
- `[false]` Stage `StartTime`/`EndTime` use local time (`time.Now()`) while the default `--output` filename is built from `now.UTC()` -- flagged as a representation inconsistency. Disproven: `time.Time` JSON-marshals via RFC3339 with an explicit UTC offset, so it round-trips through any downstream parser (including Prometheus/Grafana-side UTC normalization) unambiguously; there is no actual correctness gap, just two independently-fine representations.
- Spec's own `Implementation Notes`/`Review Triage Log` being empty at review time was flagged as a process-gap risk (this repo's own pitfall about not leaving a skipped review for a later retro to discover). Addressed by this Finalize Spec pass itself -- not a separate code fix.
- `[defer]` `cmd/profile-runner` (Stories 2-5) has no mention anywhere in `Benchmark/README.md`/`ARCHITECTURE.md` -- its flags and CAP-5's JSON schema exist only in code comments/usage strings. Real, but pre-existing since Story 2 (this component's introduction), not caused by this story specifically. Logged to `_bmad-output/implementation-artifacts/deferred-work.md`.
- Verified: `go build ./...`, `go vet ./...`, `gofmt -l .` clean; `go test ./cmd/profile-runner/... -race -count=1` (26 tests) clean; full-repo `go test ./... -count=1` (18 packages) all pass.
