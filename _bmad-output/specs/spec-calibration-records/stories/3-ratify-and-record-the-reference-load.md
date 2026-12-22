---
story_id: '3'
spec: spec-calibration-records
title: Ratify and record the reference load
created: '2026-12-22'
status: 'in-progress'
route: 'dispatch'
baseline_commit: '9c8c11aa03449fd7ac874b5d55097a22fed27d15'
review_loop_iteration: 0
context: []
---

# Story 10.3 — Ratify and record the reference load

Also delivers **Story 10.4's declarative phase**. The measurement phase of 10.4
is split out by user decision (ledger entry 138).

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** The ratified reference load (200 req/s per pod, 2026-12-22) and its
four binding conditions live only in `SPEC.md` prose, so no tool can cite them and
nothing checks a measurement against them. Worse for what comes next: the rule that
decides *which samples* a baseline is computed from — the last 40% of each run's
comparable samples — was written into `calibration/runs/README.md` **after** the
2026-10-27 runs it describes, is implemented in no code, and is enforced by
nothing. Story 10.4 is about to measure four new baselines; if the selection rule
is still unfixed when the numbers arrive, the window can be chosen to suit them.
And `p95LatencyMsValid` is today a bare boolean that any editor can set to `true`
by assertion, which is the whole defence against stale baselines resting on one
unchecked character.

**Approach:** Register the reference load **and** the steady-state selection rule
as one hashed calibration record, fixed before any measurement, so the rule
provably predates the data. Then make baseline validity unforgeable: a baseline may
declare itself valid only while it carries the evidence it was derived from and the
monitoring configuration it was measured under, and the recorded histogram
boundaries are checked against the ones the binary actually exports — so a future
resolution change invalidates every stale baseline automatically instead of relying
on someone remembering to re-check.

## Boundaries & Constraints

**Always:**
- The record carries the ratified value, the full condition set, the ratifier, the
  date, and all **four** binding conditions **inside the artifact**, not in
  commentary around it: a later story reading this record to decide how to measure
  must find them there.
- One content hash over the reference load and the selection rule together, by the
  established convention (`sha256` of the artifact with its `registration` block
  removed, sorted keys, no insignificant whitespace). A change to either moves the
  hash the other is read under.
- The artifact states `fixed_before`: the selection rule predates every
  measurement Story 10.4 takes, which is the property that makes it a rule rather
  than a description.
- The generated document is generated. Regenerate it, never edit it, or the gate
  fails — matching every other declaration in this repository.
- Baseline validity is **verified against the records themselves, never against
  the presence of fields**. This repository's own pitfall list names the failure
  being avoided: *"A refusal for an unresolvable field path is not a test that the
  paths resolve."* A complete-looking `validity` block earns nothing. Each claim is
  checked by resolution or recomputation against the committed calibration records
  the baseline names:
  - every run id **resolves to a run record that exists on disk**, and a named run
    that is absent is a refusal naming the id;
  - each named run's own recorded `offered_rate` **equals** the baseline's
    `recordedAtPerPodRate`, which **equals** the ratified reference load in the
    registered record — three figures agreeing, not one copied;
  - each named run's `cpu_limit`, `mode` and image digest **match** the condition
    set the baseline claims, so a baseline cannot claim conditions its runs did not
    have;
  - the sample count is **recomputed** from the named runs' sample series and must
    equal the stated one;
  - the selection-rule hash **equals** the registered artifact's current
    `content_sha256`, and the reference-load record hash likewise;
  - the recorded histogram boundary hash **equals** the boundaries the binary
    exports.
  A test must include a case where the records and the claim **disagree**, so the
  verification is proved to be reading the records rather than echoing the claim.
- The recorded histogram boundary hash is checked against the boundaries the
  binary exports. A mismatch invalidates the baseline **whichever way it differs**.
- Per-runtime independence: each runtime's record stands alone. No runtime's figure
  may be copied from, defaulted to, or inferred from another's.

**DECIDED 2026-12-22 (researcher) — what the steady-state selection rule is.**
The registered rule is **the last 40% of each run's comparable samples**, the
convention `calibration/runs/README.md:49` already describes, registered as-is and
justified as continuity: it keeps Story 10.4's baselines a like-for-like re-reading
of the 2026-10-27 condition at finer resolution, which is the property that makes
`CAL-2`'s reassessment a real comparison rather than two unrelated numbers. The
rule's own weakness is recorded with it rather than hidden: **40% is a fraction, not
a detection of steadiness**, and nothing in it measures whether the tail it selects
was actually steady.

So a **measured steadiness check gates baseline validity** (amended 2026-12-22 by
researcher decision — it was first specified as a non-binding diagnostic): the
longest suffix of comparable samples over which the per-sample `|relative change|`
of p95 stays within a declared band, reported as its length, its band, and its
overlap with the 40% window. Four properties are binding, and the first two are
what keep "gate" and "selector" apart:

- **It gates, it does not select.** The selected window is the last 40% of
  comparable samples, always, whatever the check finds. The check decides only
  whether a baseline computed from that window may declare itself **valid**. A
  failing check never moves, shrinks, grows or re-centres the window, and never
  substitutes its own suffix for it.
- **A failure is a refusal, not a correction.** When the selected 40% window is not
  steady by the declared band, the baseline is refused validity and the run is
  reported as needing re-running under better conditions. Nothing is salvaged by
  re-selecting, and no partial window is published.
- It is evaluated for **each run independently**, never pooled across runtimes or
  across the two runs that pool into one baseline. Both runs must pass; one
  runtime's steadiness never stands in for another's.
- Its band is a **declared threshold with a resolution state**, on the model this
  project already uses for admission criteria — not a constant dropped into code.

**The band is PROVISIONAL and this story resolves nothing.** It cannot be fitted
from the retained runs, and the reason is the defect this epic exists for: those
runs' p95 series is the interpolation artifact, a near-constant, and a constant
series is **maximally steady by this measure**. Fitting a steadiness band to it
would calibrate the gate on exactly the data that proves nothing. So the band is
registered with no value, the check's state is `UNDECIDABLE` until it has one, and
a baseline whose steadiness is `UNDECIDABLE` **may not declare itself valid**.

The consequence is stated rather than engineered around: **until the band resolves,
no baseline is valid, and therefore CAP-4's episode reset stays refused for every
runtime.** That is the same ordering constraint the researcher set — reset returns
only after valid baselines exist — reaching one step further back than expected.
The band resolves in Story 10.4's measurement phase, by this project's own
precedent for fitting a threshold without contaminating what it judges: from a
**declared tuning run per runtime, fixed before the measurements and permanently
barred** from contributing to any published baseline, exactly as the load-profiles
epic bars its tuning sub-range from its held-out set. A band fitted on a run that
also feeds a baseline is circular and is refused.

This is the `fixed_before` clause's whole point: the rule, the gate and the barring
of the tuning run are all registered before Story 10.4 measures anything, so none
of them can be chosen to suit the numbers.

**Never:**
- No measured latency figure is written by this story. The record is
  **configuration**; the baseline it governs is 10.4's measurement phase.
- No `p95LatencyMsValid` is flipped to `true` here, for any runtime. Nothing is
  re-stamped from the widened histogram.
- CAP-4's episode reset is **not** restored here, and no override, bypass flag or
  escape hatch for its refusal is added. It comes back per runtime, by measurement,
  and only after a valid baseline exists.
- The estimated ~875 req/s knee is not cited as measured anywhere in the artifact.
- Do not widen or re-tune histogram boundaries in this story.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| Register | `--write` on a clean tree | `records.json` + generated `RECORDS.md`, one `content_sha256` over both blocks | N/A |
| Check, current | artifact matches what the tool renders | reports current, exit 0 | N/A |
| Edited artifact | `content_sha256` no longer matches the body | refused, naming stated vs actual hash | refuse: regenerate, don't edit |
| Edited document | `RECORDS.md` differs from the re-render | refused, naming the document | refuse |
| Valid without evidence | `p95LatencyMsValid: true`, no `validity` block | refused, naming the missing evidence field | refuse |
| Valid, partial evidence | evidence present, `measuredUnder` absent (or vice versa) | refused in **both** directions, naming which half is missing | refuse |
| Named run absent | evidence names a run id with no record on disk | refused, naming the unresolvable id | refuse |
| Rate disagreement | a named run's `offered_rate` differs from `recordedAtPerPodRate` | refused, naming both figures and the run | refuse |
| Condition mismatch | a named run's `cpu_limit`/`mode`/image digest differs from the claim | refused, naming the field and the run | refuse |
| Sample count inflated | stated count exceeds what the series recomputes to | refused, naming stated vs recomputed | refuse |
| Complete and true | every claim resolves and matches | **accepted** — proves the refusals do not fire on everything | N/A |
| Steadiness band absent | band provisional, so steadiness is `UNDECIDABLE` | validity refused: an undecidable gate never passes | refuse |
| Steadiness fails | selected 40% window exceeds the band | validity refused, run reported as needing re-running; **window unchanged** | refuse |
| Steadiness disagrees | diagnostic's steady suffix differs from the 40% window | the 40% window is still the selected one; the disagreement is reported | N/A |
| Boundary drift | recorded boundary hash ≠ the exported one | refused, naming both hashes and that the baseline predates a resolution change | refuse |
| Boundary drift, reverse | recorded hash is for *newer* boundaries than the binary | refused the same way — the check is not one-sided | refuse |
| Invalid baseline | `p95LatencyMsValid: false` | accepted; no `validity` block required, and none consulted | N/A |
| Undeclared | `p95LatencyMsValid` absent | refused as required, unchanged from Story 10.2 | refuse |

</frozen-after-approval>


## Code Map

- `Benchmark/profiles/criteria.py` -- the registration convention to **reuse, not
  re-derive**: `canonical()`, `content_hash()` (sha256 over the artifact minus its
  `registration` block), `register()` with its `fixed_before` clause, and
  `verify_registration()`. Do not import across directory boundaries; follow the
  same shape.
- `Benchmark/calibration/runs/README.md:49` -- the only statement of the current
  selection rule ("the last 40% of each run's comparable samples, 192 samples in
  all"), written after the runs it describes. The source for Open Question option A.
- `Benchmark/calibration/README.md:137` -- `bootstrap` mode: one pod, no scale,
  output is the steady tail of the raw series, never the `stage` column.
- `Benchmark/calibration/thresholds/README.md:23-26` -- the three caveats, the
  pooling convention (two independent runs, `recordedFrom` names both), and the
  enforcement Story 10.2 added. Must be updated, not contradicted.
- `Benchmark/internal/warmjudge/warmjudge.go` -- `Baseline` (the struct gaining the
  validity binding), `Thresholds.Validate()` (where the new refusals belong, beside
  the existing `p95LatencyMsValid is required`), `reference()` and `AuthorityRefused`
  (Story 10.2's mechanism — **extend, do not re-litigate**).
- `Benchmark/internal/metricsmw/metricsmw.go:92` -- the 17 boundaries. Export them
  and their hash; this is the configuration a baseline binds to.
- `Benchmark/internal/episode/reset.go:380` -- the entry refusal keyed on
  `p95LatencyMsValid`. **Leave its behaviour alone**; it is how CAP-4 comes back by
  itself once a baseline is valid.
- `Benchmark/calibration/test_calibration.py` -- `HistogramBucketsAgreeAcrossEveryRuntime`
  keeps all four runtimes on one boundary list, which is why ONE recorded boundary
  hash is sufficient for all four runtimes; new suites go beside it.
- `Benchmark/calibration/conformance.sh:73` -- `EXPECTED_BUCKETS`, pinned to the
  same list. Changes with the boundaries or not at all.
- `Benchmark/Makefile` -- `check-calibration`; a new suite must be reached by it,
  and the `python3` guard must stay joined to its run with `; \`.

## Tasks & Acceptance

**Execution:**
- [x] `Benchmark/calibration/records.py` -- new: declare the reference load (value,
      condition set, ratifier, date, the four binding conditions) and the
      steady-state selection rule per the answered Open Question; register both
      under one content hash with a `fixed_before` clause; `--write` emits
      `records.json` and generates `RECORDS.md`; default checks both are current
      and refuses an edited artifact or document by hash -- so the decision is
      citable by a tool instead of readable in prose.
- [x] `Benchmark/calibration/records.py` -- the steadiness **gate**: longest suffix
      within the declared band and its overlap with the 40% window, computed per run
      and never pooled; the band registered with NO value and a resolution state, so
      the gate reports `UNDECIDABLE` and no baseline can pass it yet; the tuning-run
      bar declared here, before any measurement, so a band fitted on a run that also
      feeds a baseline is refusable as circular. The gate must be unable to alter the
      selected window -- assert that by a case where the steady suffix and the 40%
      window differ and the 40% window is still what is selected.
- [x] `Benchmark/calibration/records.json`, `Benchmark/calibration/RECORDS.md` --
      generated outputs, committed. Never hand-edited.
- [x] `Benchmark/internal/metricsmw/metricsmw.go` -- export the boundary list and a
      `sha256` over its canonical form, so a baseline can bind to the monitoring
      configuration it was measured under rather than merely claim a date.
- [x] `Benchmark/internal/warmjudge/warmjudge.go` -- add the `validity` binding to
      `Baseline` (evidence: run ids, sample count, selection-rule hash, steadiness
      state; measuredUnder: boundary hash, CPU and memory limits, per-pod reference
      load, image digest, reference-load record hash). Refuse
      `p95LatencyMsValid: true` without a complete block, refuse each half missing
      independently, refuse a boundary hash differing from the exported one in
      either direction, and refuse a steadiness state that is not a pass -- an
      `UNDECIDABLE` gate never grants validity.
- [x] `Benchmark/internal/warmjudge/evidence.go` -- new: resolve a baseline's named
      run records against the calibration runs directory and verify by recomputation
      rather than presence -- ids resolve, `offered_rate` agrees three ways,
      `cpu_limit`/`mode`/image digest match the claim, sample count recomputes. The
      resolver is injected so the judge stays testable without a fixture tree, and
      the shipped resolver reads the real directory.
- [x] `Benchmark/calibration/records.py` -- `--verify-baseline <thresholds.yaml>`:
      the same verification on the Python side, wired into `make verify`, so every
      committed threshold file claiming validity is re-verified against the real run
      records on every gate run rather than only when a Go caller happens to look.
- [x] `Benchmark/calibration/test_calibration.py` -- suites for the registration
      (hash recomputes; artifact and document each refused when falsified; every
      declared field resolves; the four binding conditions are read **out of the
      committed artifact and the rendered document**, not computed in the test).
- [x] `Benchmark/internal/warmjudge/warmjudge_test.go` -- cases for every new
      refusal, each asserting **which alternative wins**: a complete block accepted,
      each half absent refused by name, boundary drift refused both ways, and an
      invalid baseline accepted with no `validity` block consulted.
- [x] `Benchmark/calibration/thresholds/README.md`, `Benchmark/calibration/README.md`
      -- record the binding and the rule, so the prose does not keep describing a
      convention that is now declared and enforced elsewhere.
- [x] `_bmad-output/specs/spec-calibration-records/stories/4-*.md` -- create 10.4's
      record carrying its declarative phase as complete and its measurement phase as
      open, naming the frozen rule the measurements will be judged against.
- [x] `AGENTS.md` -- one entry: where the record lives, that it is generated, that
      validity is content-derived and boundary-bound, and that CAP-4's reset returns
      per runtime by measurement.
- [x] `_bmad-output/implementation-artifacts/sprint-status.yaml` -- 10.3 `done`,
      10.4 `in-progress`; also correct 10.1's and 10.2's story-file frontmatter,
      which still says `review` while sprint-status says `done`.

**Acceptance Criteria:**
- Given the committed `records.json`, when a reader recomputes the hash over the
  body with `registration` removed, then it equals the stated `content_sha256`.
- Given `RECORDS.md`, when the tool re-renders it from the artifact, then the file
  is byte-for-byte equal.
- Given a threshold file claiming `p95LatencyMsValid: true` with no evidence, when
  `Validate()` runs, then it is refused naming the missing field — and given one
  with complete evidence and a matching boundary hash, it is accepted, so the
  refusal is proved not to fire on everything.
- Given a valid baseline recorded under boundaries that differ from the exported
  ones, when `Validate()` runs, then it is refused in both drift directions.
- Given the four shipped threshold files unchanged, when `make verify` runs, then
  it passes and every one still declares `p95LatencyMsValid: false`.
- Given `episode.Reset` against any shipped threshold file, when it is called, then
  it still refuses at entry — CAP-4 is not restored by this story.
- Given a run whose steady suffix differs from the 40% window, when a baseline is
  selected, then the 40% window is still the one selected — asserted by a case where
  the two differ, so the gate is proved not to be the selector.
- Given a baseline claiming validity whose named run record is absent, or whose
  run's `offered_rate`, `cpu_limit`, mode or image digest contradicts the claim, or
  whose sample count does not recompute, when verification runs, then each is
  refused naming the specific disagreement — and given one where every claim
  resolves and matches, it is accepted, so no refusal is proved by absence alone.
- Given the steadiness band is provisional, when any baseline claims validity, then
  it is refused as `UNDECIDABLE`, and `make verify` passes with that state recorded
  in the committed artifact and its rendered document.

## Implementation Notes

**Gate:** `make verify` exit 0, **15** `OK` blocks (was 14; `test_records.py` is the
new suite, 33 tests). `go test -race` clean on `warmjudge`, `metricsmw`, `episode`,
`scaleout` and `cmd/scaleout-recorder`. `warmjudge` now carries 74 passing cases.

**Decisions taken during implementation, with their reasons.**

- **The boundary hash is canonicalised as whole microseconds.** The obvious form —
  the shortest round-tripping decimal — is exactly where this repository has
  already been bitten: Go's `'f'` verb at precision −1 and Python's `repr` disagree
  on `5e-05`, which is the *first* boundary here. Integers remove the hazard
  entirely. A boundary that is not a whole number of microseconds is refused rather
  than rounded, because rounding one would make two different configurations hash
  the same — the precise confusion the hash exists to prevent. Go and Python both
  produce `dea64bcd…`, and each asserts its own computation against the **same
  committed value** in `records.json`, so the two implementations cannot drift.
- **`validateValidity()` runs LAST inside `Validate()`.** Placed first, it masked a
  missing `servedRatePerCPU` or `recordedFrom` behind a message about evidence.
  `cmd/control-plane`'s `missingField` fixture proved this: it deliberately omits
  `recordedAtPerPodRate` and asserts the error names that field, and it still does.
- **The recorder verifies after flag validation, before any cluster call.** A
  missing `records.json` is a real refusal, but it must not mask a typo in
  `--interval` or `--scale-to`, which a caller can fix without ever touching the
  calibration records. Same principle as the point above.
- **`nil` evidence on an invalid baseline is not refused.** An invalid baseline
  makes no claim, so refusing it for carrying a stale `validity` block would punish
  honesty about a figure already declared unusable. Asserted in both directions,
  including with a resolver that fails if consulted.
- **The resolver is injected.** A verification that found its own authority could
  not be tested against a disagreeing one. The stub resolver's whole purpose is to
  contradict the claim on demand.

**Two defects this work found in its own tests, both fixed.**

1. The discriminating case for "the gate cannot move the window" **did not
   discriminate** in its first draft: the spike sat outside the selected window, so
   the gate rightly passed and the test proved nothing. The guard assertion
   (`steady_suffix_start > selected_window_start`) is in the test now, so the next
   non-discriminating fixture fails loudly.
2. Story 10.1 moved the bucket literal into a named `var`, which silently broke the
   regex in `test_calibration.py`'s cross-runtime parity suite as well as the new
   reader. Both were updated together; the parity suite still passes, which is what
   makes one recorded boundary hash sufficient for all four runtimes.

**Verified non-vacuous.** Disabling the sample-count comparison in `evidence.go`
makes `TestVerifyEvidence_RefusesEachDisagreement/the_stated_sample_count_does_not_recompute`
fail, confirming the suite reads the records rather than echoing the claim. Restored
immediately.

**Scope honoured.** No measured latency figure was written, no
`p95LatencyMsValid` was flipped to `true`, and `episode.Reset` is behaviourally
untouched — its refusal still fires against every shipped threshold file, which a
test asserts. The eight measurement runs are ledger entry 138.

**One consequence reached further back than the brief anticipated.** Making the
steadiness check a validity gate means its *provisional band* now blocks validity
itself: no baseline can be stamped valid until the band resolves, and so CAP-4's
episode reset stays refused for every runtime. That is published in `RECORDS.md`
and in Story 10.4's record rather than engineered around, and the band's resolution
route — a declared tuning run, barred from every published baseline — is registered
now, before the runs exist.


## Spec Change Log

## Review Triage Log

## Design Notes

**Why one hash over both blocks.** `vocabulary.py` set the precedent: two halves
registered under one content hash so no consumer can pair one version of the
declarations with another. Here it is load-bearing rather than tidy — a reference
load means nothing without the rule that says which samples are measured at it, and
a selection rule means nothing without the load it selects under.

**Why validity binds to the boundary hash.** Story 10.1's defect was that a figure
outlived the configuration that produced it. Binding each baseline to the
boundaries it was measured under makes that failure structurally unrepeatable: the
next resolution change invalidates every stale baseline by itself. One hash covers
all four runtimes because `HistogramBucketsAgreeAcrossEveryRuntime` already holds
them to one list — if that parity ever broke, the gate fails before any baseline is
consulted.

**Why the reset is untouched.** Its refusal is keyed on `p95LatencyMsValid`, so a
runtime whose baseline becomes valid restores its own reset with no code change.
Adding a bypass would reintroduce exactly the hole Story 10.2 closed.

## Verification

**Commands:**
- `cd Benchmark && make verify` -- expected: exit 0, and one more `OK` block than
  before (15), since `check-calibration` gains the new suites.
- `cd Benchmark && python3 calibration/records.py` -- expected: reports both
  artifact and document current, exit 0.
- `cd Benchmark && go test -race ./internal/warmjudge/ ./internal/episode/ ./internal/metricsmw/`
  -- expected: ok.
- `cd Benchmark && python3 -c "import json,hashlib; ..."` -- recompute the content
  hash independently of the tool and compare; expected: equal.

**Manual checks (if no CLI):**
- `calibration/RECORDS.md` states the ratified value, the ratifier, the date, the
  condition set and all four binding conditions, each readable without consulting
  `SPEC.md`.
