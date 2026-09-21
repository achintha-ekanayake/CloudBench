---
title: 'External profile runner (single file)'
type: 'feature'
created: '2026-09-20'
status: 'done'
baseline_revision: 'bbdd244940e2176250bff42b4fc2916d71425de8'
review_loop_iteration: 0
followup_review_recommended: false
context: []
warnings: []
deferred: []
---

<intent-contract>

## Intent

**Problem:** CloudBench's Reference Benchmark only exposes a single-rate `set_rate` knob; nothing drives a multi-stage load profile (ramp/hold/spike) against it, so today an operator would have to manually re-call `set_rate` at the right moments (spec-load-profile-driver `SPEC.md` CAP-1).

**Approach:** A new standalone CLI binary, `cmd/profile-runner`, reads a declared sequence of `{rate, duration}` stages from a YAML file and drives them end to end purely through the existing Workload HTTP API (`POST /api/workload/start`, `POST /api/workload/rate`, `POST /api/workload/stop`) — one `start`, then one `set_rate` per stage (sleeping for that stage's duration in between), then one `stop`. It is a pure HTTP client of the control-plane; it never imports `workloadgen` or any control-plane-internal package.

## Boundaries & Constraints

**Always:**
- The runner calls only the three documented Workload HTTP endpoints above — no other path, no direct package import of `workloadgen`/`k8sclient` internals (`SPEC.md` Constraints).
- Exactly one `start` call precedes the first stage, and one `stop` call is always attempted at the end — including when a stage's `set_rate` call fails or the process is interrupted (`SIGINT`/`SIGTERM`) mid-profile — so a failed or interrupted run never leaves the generator running.
- The profile file format is YAML via `sigs.k8s.io/yaml` (mirrors `k8sclient/metadata.go`'s existing convention for a human-authored declarative config file — same library, same `json`-tag-on-struct pattern).
- Stage validation (non-empty stage list, `rate > 0`, `duration` parses via `time.ParseDuration` and is `> 0`) happens client-side before any HTTP call, mirroring `ScaleWith`'s own validate-before-any-cluster-call ordering.
- Follows this codebase's own established binary shape: `func run(args []string) error` split from `main`, `flag.NewFlagSet`, `fs.NArg() > 0` rejects trailing args, `signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)` for graceful interrupt (mirrors every existing `cmd/*/main.go`).

**Never:**
- No Helm chart, Dockerfile, or `Makefile` image-build entry — this binary is never deployed into the cluster; it is an external tool an operator runs against an already-reachable control-plane URL (confirmed: `Makefile`'s `SERVICES` list only builds images for in-cluster workloads).
- No named ramp/hold/spike primitives (CAP-4) and no multi-file chaining (CAP-6) — both separate, later stories; this story's profile format is the flat `stages: [{rate, duration}]` array only.
- No results dump (CAP-5) — a separate, later story.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| Valid N-stage profile, healthy control-plane | 2-stage profile file | Exactly: 1 `start`, 2 `set_rate` calls in stage order with correct values, 1 `stop` | N/A |
| `start` call fails (non-200) | control-plane returns an error envelope on `/start` | Runner exits non-zero reporting the parsed AD-13 error; no `set_rate`/`stop` calls made | Reports `error.code`/`error.message` from the response body |
| `set_rate` call fails mid-profile | one stage's rate rejected by the control-plane | Runner still calls `stop` before exiting non-zero | Reports the error; `stop` attempted regardless of the failure |
| Interrupted (`SIGINT`) mid-profile | Ctrl-C during a stage's wait | Runner stops waiting, calls `stop`, exits cleanly (0) | N/A |
| Malformed profile file (bad YAML, `rate<=0`, unparseable duration) | invalid profile file | Runner exits non-zero before making any HTTP call | Clear client-side validation error naming the bad field |

</intent-contract>

## Code Map

- `Benchmark/cmd/profile-runner/main.go` (new) -- CLI entrypoint (`--control-plane-addr`, `--profile` flags; `run(args []string) error` mirrors every existing `cmd/*/main.go`); `Profile`/`Stage` YAML types (`sigs.k8s.io/yaml`, mirrors `internal/controlplane/k8sclient/metadata.go`'s convention); `loadProfile`/`validateProfile`; `runProfile(ctx, client *http.Client, baseURL string, stages []parsedStage) error` -- the testable seam issuing `start`/`set_rate`-per-stage/`stop` against the documented endpoints only, matching `internal/controlplane/api/workload.go`'s exact request/response shapes (`{"rate":<number>}` request, `{"state":...}`/`{"state":...,"rate":...}` responses, AD-13 `{"error":{"code":...,"message":...}}` envelope on failure).
- `Benchmark/cmd/profile-runner/main_test.go` (new) -- `httptest.Server` recording the exact request sequence (method/path/body) for the I/O Matrix rows above; a request to any path other than the three documented endpoints fails the test.

## Tasks & Acceptance

**Execution:**
- `cmd/profile-runner/main.go` + test -- CLI wiring, profile loading/validation, `runProfile`'s start/set_rate-per-stage/stop sequence, interrupt handling -- the runner's entire surface, covering every I/O Matrix row via `httptest` fakes

**Acceptance Criteria:**
- Given a profile file with N stages and a healthy control-plane, when the runner executes it, then the exact sequence 1 `start`, N `set_rate` (correct values, in order), 1 `stop` is observed, and no other endpoint is ever called
- Given the control-plane rejects `start` or a mid-profile `set_rate`, when the runner exits, then `stop` was still attempted (unless `start` itself failed) and the process exits non-zero with the parsed error reported
- Given `SIGINT`/`SIGTERM` arrives mid-profile, when the runner handles it, then it calls `stop` and exits without hanging

## Spec Change Log

## Review Triage Log

### 2026-09-20 — Review pass (blind-hunter, edge-case-hunter, verification-gap, intent-alignment)
- verdicts: 23 findings — high 0, medium 2, low 14, false 7, maybe-false 0
- findings:
  - `[medium]` `[patch]` (verification-gap + blind-hunter, merged) `runProfile`'s final `stop()` call failing is entirely untested in both branches: `stageErr == nil` (should return the `stop` error) and `stageErr != nil` (should print to stderr and still return the original `stageErr`). Pre-verified (verification-gap): a regression that silently swallowed a `stop` failure would ship a runner that exits 0 while the generator was left running -- exactly the guarantee the story's own Always section depends on being *observed*, not just attempted -- and no existing test would catch it. Action: applied — add two tests via `newRecordingWorkloadServer`'s `statusFor`, failing only `/api/workload/stop` for (a) an otherwise-healthy run (assert the stop error is returned) and (b) a run where a stage also failed (assert the original stage error still wins, stop failure only logged).
  - `[low]` `[patch]` (verification-gap + blind-hunter, merged) `--control-plane-addr` has no format validation beyond a non-empty check (untested), and no test covers the empty-string case either; a malformed value only surfaces late as an opaque `"build request: ..."` error. Action: applied — mirror `workloadgen.New`'s own URL validation (`net/url.Parse`, check `Scheme`/`Host` non-empty) for `controlPlaneAddr`, with tests for both the empty-string and malformed-URL cases.
  - `[low]` `[patch]` (blind-hunter + edge-case-hunter, merged) `TestRunProfile_InterruptedMidProfile` relies on a fixed `time.Sleep(50ms)` before calling `cancel()`, assuming `runProfile` has already sent `start`/`set_rate` and entered its stage-wait -- a timing assumption that could flake under load (fewer than 3 recorded requests). Action: applied — loosen the assertion to tolerate a slower interrupt (e.g. assert `start` was sent and `stop` was eventually called, rather than an exact count of 3), the smallest fix that removes the flake risk without a full synchronization redesign.
  - `[low]` `[patch]` (blind-hunter + edge-case-hunter, merged) `ctx` canceled before or during the initial `start()` call falls through to a hard `fmt.Errorf("start: %w", err)`, inconsistent with the clean-shutdown (exit 0) treatment every other interrupt point in the file gets, and untested. Real but low-impact (nothing was ever started, so nothing is left running either way) -- a cosmetic exit-code inconsistency, not a functional defect. Action: applied — mirror the existing mid-stage `ctx.Err() != nil` check for the `start()` failure path too.
  - `[low]` `[patch]` (blind-hunter + intent-alignment, merged) `setRateRequest` is declared `struct { Rate float64 }`, but the real `internal/controlplane/api/workload.go` type is `Rate *float64` (deliberately, to distinguish a missing field from an explicit 0) -- the new comment's claim that this "mirrors...exactly" is false at the Go type level, even though it's harmless for every value this runner ever sends (always validated `> 0` first). Action: applied — reword the comment to claim only wire-shape equivalence for the values this runner sends, not an exact type match.
  - `[low]` `[patch]` (edge-case-hunter) If a genuine `set_rate` rejection (e.g. a real 400) happens to race an unrelated `SIGINT`/`SIGTERM` at almost the same instant, the current `ctx.Err() != nil` check (checked after the fact, not tied to the failure's actual cause) misclassifies the real rejection as a clean interrupt, silently discarding the genuine error. Verified: `callWorkload`'s returned error already wraps `context.Canceled` via `%w` when the request itself was aborted by cancellation, so checking `errors.Is(err, context.Canceled)` on the request error directly (instead of the ambient `ctx.Err()`) would correctly distinguish the two cases. Narrow race window, low likelihood, but the fix is a direct one-line swap. Action: applied — replace the `ctx.Err() != nil` check with `errors.Is(err, context.Canceled)` on the `set_rate` call's own returned error.
  - `[low]` `[patch]` (edge-case-hunter) `callWorkload`'s non-2xx path silently drops `io.ReadAll`'s own read error (`readErr`) when it occurs, falling through to report an empty/partial body as the error message instead of surfacing that the read itself failed. Action: applied — when `readErr != nil`, report it directly in the returned `apiError`'s message instead of silently using whatever partial `respBody` was read.
  - `[low]` `[patch]` (edge-case-hunter) A server response with a valid AD-13 envelope but an empty `code` and a non-empty `message` falls through to reporting the raw JSON blob as the error message, since the parse-success check requires `envelope.Error.Code != ""`. Currently unreachable (every real `k8sclient` error constructor sets both fields together), but a real defensive-coding gap given the var is a general client of the envelope shape. Action: applied — broaden the condition to `envelope.Error.Code != "" || envelope.Error.Message != ""`.
  - `[low]` `[patch]` (edge-case-hunter) `strings.TrimSuffix(*controlPlaneAddr, "/")` only removes one trailing slash; an address like `"http://host//"` would produce a double-slash in every constructed endpoint URL. Very low likelihood, but the fix is a one-word change. Action: applied — use `strings.TrimRight(*controlPlaneAddr, "/")` instead.
  - `[false]` `[reject]` (blind-hunter) The story's own `## Verification` section doesn't list `go test -race` despite the new test using a goroutine/channel/mutex -- refuted: `-race` was in fact run, both by the implementing subagent and independently reconfirmed by this review pass's own Verify step, both clean; no actual unverified risk, only an incomplete list in the story's own Verification section.
  - `[low]` `[reject]` (blind-hunter) No sample/example load-profile YAML file ships with this story. Real usability gap, but not required by any Acceptance Criterion -- additive polish beyond this story's stated scope, not a correctness gap.
  - `[false]` `[reject]` (blind-hunter) `Benchmark/ARCHITECTURE.md` isn't updated to mention the new `profile-runner` binary -- refuted: that doc's "Deployment" section specifically describes what ships in the Helm chart, and `profile-runner` is deliberately never deployed (this story's own Design Notes); even `fault-daemon`, a binary that *is* deployed, isn't named there either -- the doc doesn't enumerate binaries individually, so this omission is consistent with its existing scope, not a gap this diff introduces.
  - `[low]` `[reject]` (blind-hunter) `runProfile` gives no per-stage progress output, only a final summary line -- real UX gap for a long-running multi-stage profile, but not required by any Acceptance Criterion; additive polish beyond this story's stated scope.
  - `[false]` `[reject]` (blind-hunter) A second `SIGINT`/`SIGTERM` during the final `stop()` call's up-to-10s window won't force-exit the process -- refuted as a new gap: this is `signal.NotifyContext`'s standard, already-documented behavior, used identically (with no "second signal force-exits" fallback) in every other `cmd/*/main.go` in this codebase; not introduced or made worse by this diff.
  - `[false]` `[reject]` (edge-case-hunter) `ctx` canceled mid-profile (a clean interrupt, `stageErr == nil`) but the final `stop()` call itself then genuinely fails is reported as a non-zero exit, framed as "contradicting the clean-shutdown intent" -- refuted: this is correct behavior, not a defect. The spec's own Always section guarantees `stop` is *attempted*, not that the exit code is always 0 on interrupt -- if `stop` itself fails, the generator's state is genuinely unconfirmed, and silently reporting success (exit 0) in that case would be the actual defect, masking a real failure to stop.
  - `[false]` `[reject]` (intent-alignment) Interrupt-handling machinery (SIGINT/SIGTERM-safe shutdown) is "intent-adjacent" engineering not literally requested by the verbatim intent text -- not a defect: reasonable, necessary engineering judgment falling directly out of "never leaves the generator running," explicitly framed as descriptive by the auditor itself, not prescriptive.
  - `[false]` `[reject]` (intent-alignment) The story's title says "single file" but the diff adds two files (`main.go` + `main_test.go`) -- refuted: the auditor's own more natural reading (R4a) already accounts for this as standard Go convention (a companion `_test.go` file is not "another file" in the sense the title means); the diff correctly follows that reading.
  - `[false]` `[reject]` (intent-alignment) The verbatim intent doesn't specify the profile's declaration format; the diff supplies YAML -- not a divergence requiring a fix: a reasonable, codebase-consistent choice already justified in this story's own Design Notes (matches `k8sclient/metadata.go`'s established precedent), not an unresolved gap.

## Auto Run Result

**Summary:** A new standalone CLI binary, `cmd/profile-runner`, drives a declared multi-stage load profile (YAML file, a `{rate, duration}` stage sequence) end to end purely through the existing Workload HTTP API — one `start`, one `set_rate` per stage, then one `stop`, always attempted even on a mid-profile failure or `SIGINT`/`SIGTERM`. It never imports `workloadgen`/`k8sclient`; it's a pure HTTP client. Implements spec-load-profile-driver `SPEC.md` CAP-1.

**Files changed:**
- `Benchmark/cmd/profile-runner/main.go` — CLI entrypoint, profile YAML loading/validation, `runProfile`'s start/set_rate-per-stage/stop sequence with interrupt-safe shutdown at every point (start, each stage's `set_rate`, and the inter-stage wait).
- `Benchmark/cmd/profile-runner/main_test.go` — 14 tests covering every I/O Matrix row plus the review-added stop-failure and address-validation cases, using an `httptest.Server` that fails the test outright on any undocumented path.
- `Benchmark/.gitignore` — added `/profile-runner`, matching the existing per-binary entries for every other `cmd/*` binary (this was missing and a stray build artifact from this session's own verification runs nearly got committed as a result — caught and fixed).

**Review findings breakdown** (23 total across blind-hunter, edge-case-hunter, verification-gap, intent-alignment):
- **Patched (9):** untested `stop()`-failure paths in both branches (medium — the one finding that actually risked shipping a silent "generator left running" regression); no `--control-plane-addr` format validation; flaky fixed-sleep timing in the interrupt test; inconsistent interrupt handling during `start()` itself; an overclaiming code comment (`*float64` vs `float64`); a narrow race where a genuine `set_rate` rejection could be misclassified as a clean interrupt; a silently-dropped `io.ReadAll` error; an unreachable-today envelope-parsing gap (empty `code`, non-empty `message`); a double-trailing-slash edge case in the base URL.
- **Rejected (14):** 7 refuted on direct verification (`-race` was in fact run despite not being listed in the story's own Verification section; `ARCHITECTURE.md`'s omission matches its existing scope — it doesn't name `fault-daemon` either; a second Ctrl-C not force-exiting matches every other binary's identical `signal.NotifyContext` usage; a `stop()`-fails-after-clean-interrupt case is actually *correct* behavior, not a bug — silently reporting success there would be the real defect; and 3 intent-alignment divergence points that turned out to be reasonable, already-justified engineering choices, not gaps). 2 rejected as real-but-out-of-scope (no sample profile file, no per-stage progress output — neither required by any Acceptance Criterion).

**Follow-up review recommendation: `false`.** Only one medium-severity finding was patched this pass (not two-or-more, and no high) — per this workflow's own rule, that doesn't warrant an automatic second look. Unlike Story 1, this is a genuinely fresh component with no prior-incident history in this class of code.

**Verification performed:**
- `go build ./...`, `go vet ./...`, `gofmt -l .` — clean (both pre- and post-patch)
- `go test ./cmd/profile-runner/...` — all 14 tests pass
- `go test -race ./cmd/profile-runner/...` — pass, no races
- Full-repo `go test ./...` — all 18 packages pass
- I/O & Edge-Case Matrix audit: all 5 rows covered by tests that ran and passed
- Confirmed no stray build artifact remains in the working tree

**Residual risks:** none rising above the low-severity findings recorded above; nothing else outstanding.

## Design Notes

- **Why a new standalone binary, not a `control-plane` CLI subcommand.** `control-plane`'s own CLI (`lifecycle install/deploy/teardown/scale`) manages the *benchmark's own lifecycle*; this tool *drives load against* an already-deployed benchmark from outside -- a different concern, and `SPEC.md` itself frames this runner as "a minimal, reusable prototype of the future Evaluator's load-ramp driver" (a separate component per `docs/02-evaluator.md`). A separate binary keeps that boundary real in the code, not just in prose, mirroring AD-1's own control-plane/data-plane import-graph discipline.
- **Why YAML, not JSON or a bespoke DSL.** `sigs.k8s.io/yaml` is already a direct dependency (Metadata's own format, AD-12) -- reusing it needs no new dependency and matches this project's one existing precedent for a human-authored declarative config file.

## Verification

**Commands:**
- `go build ./...` -- expected: no compile errors
- `go vet ./...` -- expected: clean
- `gofmt -l .` -- expected: no output
- `go test ./cmd/profile-runner/...` -- expected: all pass
