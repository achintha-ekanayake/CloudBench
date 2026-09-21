---
title: 'Multi-file profile chaining'
type: 'feature'
created: '2026-09-21'
status: 'done'
route: 'oneshot'
review_loop_iteration: 0
context: []
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** `cmd/profile-runner` (Story 2, CAP-1) only accepts a single `--profile` file per invocation — nothing lets an operator chain several independently-authored profile files into one continuous run (spec-load-profile-driver `SPEC.md` CAP-6).

**Approach:** Make `--profile` repeatable (a custom `flag.Var`-based slice flag) so `profile-runner` accepts one or more profile files, in the order given on the command line. Load and validate every file's stages upfront (before any HTTP call, matching the existing single-file behavior), concatenate them into one ordered stage sequence, and run that sequence through the existing, unmodified `runProfile` — one `start`, `set_rate` per stage across every file in order, one `stop` at the very end. This makes the transition between files seamless (no restart in between), matching `SPEC.md`'s own recorded assumption for CAP-6 exactly, since `runProfile` itself needs no changes — only what feeds it does.

</frozen-after-approval>

## Implementation Notes

- `--profile` is now a repeatable flag (`profileFlagValue`, a `flag.Value` slice type — the standard library's own documented pattern for repeatable flags), replacing the single `fs.String`. Existing single-file usage is unaffected: one `--profile` still works exactly as before, confirmed by every pre-existing test passing unmodified.
- Every file's stages are loaded and validated in command-line order, entirely client-side, before any HTTP call is made — mirrors the existing single-file validate-before-any-call guarantee, just extended across N files. The validated stage lists are concatenated into one ordered sequence and handed to the existing, unmodified `runProfile` — it has no notion of "files" at all, only one stage list, which is what makes chaining seamless (one `start`, one `stop`, no restart in between) for free.
- Small addition beyond the literal Intent: `validateProfile`'s error is now wrapped with the offending file's path at the call site in `run()`. Without it, an error from the second (or later) file would just say "stage 1: rate ... must be > 0" with no way to tell which file that was — a real ambiguity with more than one file in play, not a design choice needing a decision, so fixed directly rather than filed as an Open Question.
- Fixed a stale doc comment on the `Stage` type while touching this file: it previously said multi-file chaining (CAP-6) was "a separate, later story" — that's this story, so it now says so.
- Tests added (before review): `TestRun_MultipleProfileFilesChainSeamlessly` (two files, verifies exactly one `start`, every stage across both files in file order, exactly one `stop`) and `TestRun_SecondProfileFileValidationErrorNamesThatFile` (a malformed second file is caught before any HTTP call and named in the error).
- No intent gaps surfaced during implementation; nothing irreversible; footprint stayed within the two files the spec named.
- **Post-review additions** (see Review Triage Log): `signal.NotifyContext` moved before the load/validate loop; the wrapped validation error now also reports the failing file's starting position in the overall chained sequence (`fmt.Errorf("profile %q (starts at overall stage %d): %w", ...)`); two more tests added (`TestRun_ThreeProfileFilesChainInOrder`, `TestRun_ThirdProfileFileValidationErrorReportsOverallStagePosition`) proving both the fix and that concatenation/numbering genuinely scale past two files, not just reset-vs-accumulate ambiguously at the two-file boundary.

## Review Triage Log

### 2026-09-21 — Review pass (blind-hunter, oneshot)
- 7 findings — high 0, medium 0, low 5, false 2
- `[low]` `[patch]` Validation-error stage numbers reset per file with no overall-chain position, forcing an operator to manually add up earlier files' stage counts. Applied: the wrapped error now also reports the failing file's starting position in the overall sequence (`... (starts at overall stage %d): ...`), verified by `TestRun_ThirdProfileFileValidationErrorReportsOverallStagePosition`.
- `[low]` `[patch]` `signal.NotifyContext` was installed after the load/validate loop, leaving a SIGINT/SIGTERM unobserved (window widening with the number of chained files) while still reading local files. Applied: moved before the loop — a direct reorder, no other behavior change.
- `[low]` `[patch]` No test exercised a chain of 3+ files, so nothing distinguished "stage numbering resets per file" from an off-by-one only visible past the two-file boundary. Applied: added `TestRun_ThreeProfileFilesChainInOrder` (three files, distinct stage counts, asserts full rate sequence) and `TestRun_ThirdProfileFileValidationErrorReportsOverallStagePosition` (asserts the overall-position fix above).
- `[false]` `[reject]` Passing the same profile file path twice (`--profile a.yaml --profile a.yaml`) is silently accepted and runs its stages twice — refuted as a defect: this is standard, expected behavior for a repeatable flag (no reason to forbid reusing one file as a building block); forbidding it would be the surprising choice, not allowing it.
- `[low]` `[reject]` No mention of multi-file chaining in `README.md`/`ARCHITECTURE.md`/`docs/02-evaluator.md` beyond `--help` and this story file. Real, but out of scope: matches this project's already-established, repeatedly-accepted pattern (Stories 1 and 2's own reviews) that these docs don't enumerate individual binaries' CLI-flag-level detail; `profile-runner` itself was never added there either.
- `[false]` `[reject]` Wrapping `validateProfile`'s error with the file path changes the exact error text for the pre-existing single-file case too — refuted as a defect: no test pins the old exact text (only non-nil), the new text is strictly more informative, and this was already called out as a deliberate choice in Implementation Notes, not an accidental regression.
- `[low]` `[reject]` `profileFlagValue.String()` joins paths with a bare comma, ambiguous if a path itself ever contains one — real but purely cosmetic (only affects `-h`'s displayed default, never actual parsing/behavior, since `Set` handles each occurrence independently), and a path containing a literal comma is exceedingly unlikely; not worth the added complexity of a different display format for a display-only string.
