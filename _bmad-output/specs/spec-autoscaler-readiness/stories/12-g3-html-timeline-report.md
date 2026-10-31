---
title: 'G3 HTML timeline report'
type: 'feature'
created: '2026-10-31'
status: 'done'
route: 'dispatch'
baseline_commit: '41c9bae6bc476b6f4390585b46163ca0a21e2ae3'
review_loop_iteration: 0
context:
  - '{project-root}/_bmad-output/specs/spec-autoscaler-readiness/SPEC.md'
  - '{project-root}/_bmad-output/implementation-artifacts/epic-8-context.md'
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** CAP-3 requires the scale-out measurement to be readable "as a timeline", and Story 8.5 stopped at two JSONL files. Forty-eight recorded runs exist and the only way to read one is `jq` or an ad-hoc script — so the per-pod event sequence, the warm-up series and the sensitivity of the Ready-to-warmed gap to the thresholds that produced it are invisible without writing code per question.

**Approach:** A new operator CLI renders one run's two JSONL files into a single self-contained HTML page built with `html/template` and hand-written inline SVG: the per-pod series against time since start, the per-pod created → scheduled → containers-started → Ready → warmed timeline, and the Ready-to-warmed gap as a sensitivity curve over the warmed thresholds, re-judged offline by calling `internal/warmjudge` rather than by a second rule.

**Decided at planning (2026-10-31), not open:**
- **Four views, not five.** The dial-overlay view is split back out at this story's scope gate and logged in `deferred-work.md`; `calibration/overlays/README.md`'s claim that these artifacts are what 8.12 renders is now wrong and must be amended.
- **The series views plot the raw per-pod figures** (`served_rate_per_cpu`, `p95_latency_ms`, `cpu_cores`) against time since start. The normalised capacity fraction stays defined once, in `calibration/derive-preset.py`; with the overlay view deferred no normalised curve appears here, and the page says so rather than letting the raw series read as one.
- **The sensitivity sweep varies the two epsilons only.** `window` governs the recorder's *derivation* of p95 and rate-per-CPU, not the judgement, so it cannot be re-applied to rows already derived. State that limit on the page.
- **No live cluster.** `Benchmark/calibration/runs/` holds 48 real runs — dialled, seeded, single-pod and collapsed; verification is against those files.

## Boundaries & Constraints

**Always:** One HTML file — no server, no CDN reference, no JavaScript dependency, no new module requirement. Inputs are the run's two JSONL files plus, optionally, a threshold artifact for the sensitivity view; nothing else, and never the cluster. A warmed verdict is only ever `internal/warmjudge`'s: the sweep replays the recorded samples through it round by round in timestamp order, seeds exactly the pods the events file records as `warm-at-start`, and back-dates a latch by `(WarmStreak-1) * interval` as `recorder.go` does, so the sweep's centre point reproduces the events file's own gap. Rows are selected on `event` **and** `source`: `warmed`+`measured` is the measured verdict, `warmed`+`declared` is the dial's claim, and the declared marker is shown beside the measured one, never instead of it. `never-warmed`, `warm-at-start` and `pod-gone` are distinct outcomes, not warmed rows. `-1` in a sample field means "not derivable at this tick" and renders as a break, never as zero. Wherever a gap is quoted, its `timestamp_resolution_seconds` is quoted with it.

**Never:** No recomputation of a capacity normalisation, preset, tolerance or verdict this repository computes elsewhere. No pass/fail judgement of its own and no invented threshold. No change to `internal/scaleout`'s row types, `internal/warmjudge`'s rule, any metric name or the chart. No cluster call, no control-plane endpoint. No multi-run pooling — one run per page.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| Dialled run | Ready, measured `warmed` and declared `warmed` rows | One HTML file; measured gap and declared marker side by side, each labelled by `source` | N/A |
| Sensitivity view | Samples plus the run's threshold artifact | Gap against each epsilon; the centre point equals the events file's measured gap | N/A |
| No thresholds given | `--thresholds` omitted | Series and timeline render; the sensitivity view says it needs a threshold artifact | N/A |
| Pod never warmed | Run ends with a pod `ready-warming` | Timeline shows `never-warmed`; no gap for that pod | N/A |
| Unscrapable ticks | Sample rows with `error` set or `-1` figures | Series breaks; the gap is visible as a gap | N/A |
| Collapsed run | A run whose pods served ~0 | Renders truthfully — flat series, no gap, no verdict | N/A |
| Unreadable input | Missing file, unparseable line, empty events file | Refuse before writing output, naming file and line | Exit non-zero, no partial HTML |

</frozen-after-approval>

## Code Map

- `internal/scaleout/jsonl.go` -- the complete input schema: `EventRow`, `SampleRow`, the nine `Event*` constants, `SourceMeasured`/`SourceAssumedPreWindow`, and the `-1` sentinel contract documented on `SampleRow`. Read these types; do not change them or re-declare the tags.
- `internal/warmup/warmup.go:96-112` -- `StagePending`/`StageStarting`/`StageReadyWarming`/`StageWarm`, `SourceDeclared`. Use the constants, never the spellings.
- `internal/scaleout/recorder.go:292-418` -- the rule the sweep must mirror: a pod joins a round only when Ready and its derived figures came back (`-1`/`error` rows excluded), `warmjudge.Sample` is `{P95LatencyMs, ServedRatePerCPU}` straight from the row, seeding runs before `Judge`, and a latch is dated back by `(WarmStreak-1) * Interval`. `derive` (`:446`) is windowed — do not try to re-derive it from the rows.
- `internal/warmjudge/warmjudge.go` -- `Load`/`Validate` (`:117`,`:140`), `Thresholds.SustainedRounds(interval)` (`:200`), `New` (`:301`), `SeedPreWindowWarm` (`:343`), `Judge` (`:362`), `Verdict.WarmStreak`/`PreWindowWarm`. One fresh `Judge` per epsilon pair; `Judge` is not safe for concurrent use.
- `cmd/scaleout-recorder/main.go` -- the CLI precedent and this tool's sibling: `run(args) error`, `flag.NewFlagSet(name, flag.ContinueOnError)`, **string flags only** (no `flag.Bool`/`Duration` exists module-wide), `fs.NArg() > 0` rejection, validate before any work, `createOutput` (`:219`), and the `scaleout-{events,samples}-<service>-<stamp>.jsonl` naming this tool reads back.
- `calibration/runs/` -- 48 real runs as fixtures. `20261028T220226Z-go-scale-r1` is the validated dial-on run (seeded references, declared and measured rows); the `*-bootstrap-*` runs are single-pod; `calibration/thresholds/go.yaml` is a real artifact. `run.json` is written by `run-calibration.sh`, not the recorder — do not depend on it.
- `Benchmark/README.md`, `Benchmark/ARCHITECTURE.md` -- both document `cmd/scaleout-recorder`; Story 8.5's review finding 14d is why a new binary must appear here too.
- `Makefile:50` -- `verify` = `build vet fmt-check test`; `test` never passes `-short`.

## Tasks & Acceptance

**Execution:**
- [x] `internal/scaleoutreport/load.go` -- **new**: strict readers for the two JSONL files into `jsonl.go`'s row types, refusing an unparseable line by file and line number, plus the run summary (service, conditions, pods, and the tick interval derived from consecutive distinct sample timestamps, cross-checked against a measured `warmed` row's `timestamp_resolution_seconds` with a disagreement stated on the page).
- [x] `internal/scaleoutreport/model.go` -- **new**: the view model — per-pod series with `-1`/`error` ticks as breaks, the per-pod event timeline, and each pod's outcome (`warmed` measured, declared marker, `never-warmed`, `warm-at-start`, `pod-gone`) with its gap and resolution.
- [x] `internal/scaleoutreport/sensitivity.go` -- **new**: replay the samples through `internal/warmjudge` per epsilon pair, mirroring `recorder.go`'s round assembly, seeding and back-dating; return gap against epsilon plus the centre point for the equality check.
- [x] `internal/scaleoutreport/render.go` + `report.gohtml` -- **new**: one `html/template` with an embedded stylesheet and hand-built inline SVG axes, paths and timeline; broken segments drawn as gaps.
- [x] `cmd/scaleout-report/main.go` -- **new binary**: `run(args) error`, string flags only — `--run-dir` (resolving both JSONL files by the recorder's naming) or `--events`/`--samples`, plus `--thresholds` and `--out` — all validated before reading; output written only after rendering succeeds.
- [x] `internal/scaleoutreport/*_test.go`, `cmd/scaleout-report/main_test.go` -- the I/O matrix: strict-load rejections, `-1`/`error` gap handling, `source` discrimination on `warmed` rows, the three non-warmed outcomes, flag-validation ordering, and the sensitivity centre point against a committed real run.
- [x] `calibration/overlays/README.md` -- correct the line claiming these artifacts are what Story 8.12 renders; point at the `deferred-work.md` entry instead, so the directing artifact stops asserting something false.
- [x] `Benchmark/README.md`, `Benchmark/ARCHITECTURE.md` -- document the binary and its inputs beside `cmd/scaleout-recorder`.

**Acceptance Criteria:**
- Given `calibration/runs/20261028T220226Z-go-scale-r1` and `calibration/thresholds/go.yaml`, when the report is generated, then one HTML file is produced that opens offline with no network request, and its sensitivity view's centre point equals the measured Ready-to-warmed gap in that run's events file.
- Given that same dialled run, when the page is read, then the dial's `declared` marker appears beside the `measured` verdict rather than in place of it, and every pod's outcome is attributable to one `event`+`source` pair.

## Implementation Notes

**Shipped (2026-10-31).** `cmd/scaleout-report` + `internal/scaleoutreport`
(`load.go`, `model.go`, `sensitivity.go`, `render.go`, `report.gohtml`), with
tests in both packages. `make verify` passes clean; `go test -race` run on both
new packages as well.

- **Round recovery.** Ticks are recovered from the sample file's own
  structure -- the recorder writes each tick's rows in **sorted** pod order
  (`sortedRowKeys`) and each pod at most once per tick, so a row whose pod name
  does not strictly increase *is* a tick boundary. Grouping on the RFC3339 `ts`
  would have merged two ticks inside one second and split one tick straddling a
  second boundary. The real run recovers 1501 rounds from 4436 rows.
  **Corrected at review (finding 1):** the first implementation used the weaker
  rule "a pod repeats", which silently absorbs the defining case -- a pod
  joining mid-run whose name sorts *before* a survivor (ticks {b,c} then
  {a,b,c} are written b,c,a,b,c, where nothing repeats until the second `b`).
  Pod suffixes are random, so that is roughly half of all added pods; the
  acceptance run passed only because its newcomer sorts last.
- **The cadence has two readings and both are kept.** The stamped one
  (`timestamp_resolution_seconds` off a measured `warmed` row, falling back to
  `warm-at-start`/`never-warmed`/`pod-gone`, all of which the recorder stamps
  with its configured interval) governs, because it *is* the interval rather
  than a measurement of it; the median gap between consecutive ticks is the
  cross-check, and a disagreement is stated on the page rather than resolved.
- **The centre point agrees to 2.6ms, not exactly, and the page says why.**
  The recorder dates a latch from `Now()` read *after* it has scraped the
  round; the only clock an offline replay has is that round's last sample row.
  Replayed 400.7308s against the events file's 400.7335s -- the page prints
  both and the residual, and the test asserts it stays under 10ms as well as
  inside the stated +/-1s.
- **The sweep found a real result.** On the acceptance run the
  `ratePerCPUEpsilon` axis moves the gap monotonically from 428.73s (epsilon 0)
  to 335.73s (epsilon 0.2), while the `latencyEpsilon` axis is perfectly flat
  over the same 4x range -- which is Story 8.7's own finding (at 200 req/s
  every latency falls inside `internal/metricsmw`'s first histogram bucket, so
  p95 carries no signal). A flat curve reads as a broken chart, so the view
  states it in words.
- **Three directing artifacts were corrected, not one.** The forward-marker
  grep this repo's pitfall list requires found two beyond the one the task
  named: `calibration/overlay.py`'s docstring ("the machine-readable artifact
  Story 8.12 renders") and `internal/scaleout/jsonl.go`'s comment on
  `EventRow.CapacityFactor`, which named "Story 8.12's capacity-curve view" as
  that field's consumer. With the overlay view deferred the field has **no**
  consumer; the comment now says it is retained *for* the deferred renderer
  rather than claiming something reads it. `jsonl.go`'s `EventNeverWarmed`
  comment, which predicted the query this report would make, is now written in
  the present tense against `internal/scaleoutreport`, which does make it.
- **A hang, found by rendering all 46 committed runs rather than the one the
  acceptance criterion names.** `20261027T175103Z-go-bootstrap-r1`'s whole p95
  series reads `4.749999999999999` or `4.75` and nothing else -- a span of
  2e-16, which is the last bit of a float64 and an interpolation artifact of
  `internal/metricsmw`'s first histogram bucket, not a measurement. The axis
  step that falls out of it is 2.5e-16, which added to 4.75 rounds straight
  back to 4.75, so the tick loop never advanced and the tool never returned.
  Fixed at the cause (`paddedRange` treats a span below one part in 1e9 of the
  magnitude as flat, so representation error is not scaled into a dramatic
  curve) and at the loop (`niceTicks` refuses a step that cannot advance its
  value, and is iteration-capped). Both are pinned by a regression test, and
  `TestRender_EveryCommittedRun` now renders all 46.
- **Deliberate, and worth a reviewer's attention.** (1) Strict loading uses
  `DisallowUnknownFields`, which is also what catches the two files being
  swapped on the command line -- at the cost of refusing a future recorder
  that adds a field. (2) `--out` overwrites, unlike the recorder's `O_EXCL`,
  because a report is a pure function of files that still exist; writing it
  over one of its own inputs is refused instead. (3) Seeded pods are read from
  the events file's `warm-at-start` rows rather than re-derived from Ready
  timestamps, so a run recorded without `--seed-prewindow-warm` replays as the
  run it was. (4) The one yes/no on the page -- "does the replay reproduce the
  recording" -- is the tool checking *itself*, not a verdict about the run.

**The review pass has since run** (2026-10-31, blind-hunter against the 180 kB
diff); see the Review Triage Log. It named two of the three targets flagged as
highest-value and found a real defect in each: the round-recovery rule
mis-grouped a pod joining mid-run, and the SVG geometry's claimed
viewBox/label-fit verification was asserted by no test.

**All sixteen patched rows are now applied**, each with a test. Three of them
are worth carrying forward beyond their row:

- **Two wrong figures came from one line.** `stageBars` was handed the
  *padded axis maximum* as the run's end, and the timeline axis came from the
  milestones rather than the recording, so the acceptance run's timeline
  stopped at ~519s of a ~1500s recording *and* every "to run end" tooltip
  quoted a duration longer than the run. Both are fixed by bounding the chart
  on `sampleTimeBounds` and passing the real end;
  `TestBuildTimelineChart_SpansTheWholeRecording` pins both halves.
- **Adding the assertion the record claimed found a real overflow.**
  `TestRender_TimelineLabelsFitTheirColumn` failed on first run, because the
  signed declared-offset label had grown to 342 user units against a
  300-unit column. `SignedGapLabel` is now the compact form (its only caller
  is that cramped row; the table keeps `GapLabel`'s longer wording). This is
  the argument for making a claimed verification real rather than softening
  the claim.
- **One fix had to be walked back partway.** Using `os.SameFile` for the
  input-overwrite guard made a *missing* `--thresholds` fail the whole run,
  when a threshold artifact that cannot be read is documented to withhold one
  view and nothing else. The guard now falls back to absolute paths when
  either side does not exist -- which is as strong as it needs to be, since a
  file that does not exist cannot be aliased to another name.

Rejected rows are unchanged: 14d (a branch for a situation never shown to
occur), 14e (negligible), 14f (`flag.ErrHelp` is a module-wide convention this
story should not break unilaterally). The page has still **not** been looked at
in a browser -- no headless browser would run in this environment -- so the SVG
geometry rests on the three structural assertions named above.

## Spec Change Log

- **2026-10-31 (step-02 scope gate, human decision):** the full five-view spec came to ~3,300 tokens against the 1,600 ceiling. The **dial-overlay view was split out** and logged in `deferred-work.md`; this story ships the four views this spec folder's own `epics.md` assigns it (not `planning-artifacts/epics.md`, which stops at Epic 6). The same gate settled view 1: **raw per-pod series only**, no second implementation of `derive-preset.py`'s normalised capacity in Go. **KEEP, do not re-derive:** `SampleRow` carries the derived figures `warmjudge.Sample` is built from, so an offline replay feeds the judge exactly what the recorder fed it; `run.json` is not the recorder's output; the overlay schema and its honesty fields (`circular`, `comparison`, `verdict`, `dial_clock_offset_seconds`, `caveats`) are documented in `calibration/overlays/README.md` for whoever picks the deferred view up.

## Review Triage Log

One layer ran (blind-hunter) against the 180 kB diff; it filed 14 findings against a floor of 10. Every finding has a row. Verdicts are this session's, after verifying each claim at its cited location; the reviewer assigned none. No `intent_gap` and no `bad_spec` entries, so no loopback and `review_loop_iteration` stays 0.

| # | Finding | Verdict | Evidence | Route |
|---|---------|---------|----------|-------|
| 1 | `groupRounds` mis-groups a pod joining mid-run | `high` | Confirmed by reading both sides. The recorder writes each tick in sorted pod order (`recorder.go:426`), so a newcomer sorting *before* a survivor is absorbed into the previous round: ticks {b,c} then {a,b,c} give round 1 = [b,c,a] with a's later clock, and round 2 = [b,c] with a missing. A pod joining mid-run is a scale-out recording's defining case and pod suffixes are random, so about half of all added pods hit it. The acceptance run passed only because its newcomer sorts last. | patch |
| 2 | Timeline axis bounded by the last milestone, not the recording | `high` | Confirmed empirically. `timelineBounds` reads milestones only, so on the acceptance run the series charts span 0→1500s while the timeline stops near 519s -- the last ~980s absent from a chart the page's own prose invites comparing with the series above. | patch (grouped with 3) |
| 3 | Every "to run end" bar duration inflated, and quoted as fact in a tooltip | `high` | Confirmed empirically, same root cause: `stageBars` is handed the *padded* axis maximum as the run's end, so a pod Ready at -563.72s renders `warm (assumed, not observed): 1082.62s (ready to run end)`, implying a run end of 518.9s on a run that sampled for 1500s. | patch (grouped with 2) |
| 4 | `outcomeLabel` unreachable while two comments claim it renders | `medium` | Confirmed: its only callers are two in `model_test.go`; the template builds the cell inline. What never renders is the "never-warmed has no gap" and "pod-gone is not never-warmed" distinctions the frozen Boundaries require the page to draw, and a unit test passes against the unreachable function. | patch (grouped with 9) |
| 5 | `SweepGap.Authority` computed and then discarded | `medium` | Confirmed: `Authority` matches exactly one line of the template -- the outcome table -- and `sweepChart`'s Summary carries only the latch count, while the field's own doc says it is "carried to the page rather than averaged away" (Story 8.7 Finding 6). | patch (grouped with 6) |
| 6 | The load-matched-baseline constraint is printed but never checked | `medium` | Confirmed, and the same root cause as 5: with the authority absent from the sweep, a curve resting on `supplied-baseline` renders indistinguishably from one resting on the live median, which `epic-8-context.md:48` names 8.12 as inheriting. Half the ask is not implementable from these inputs -- the per-pod offered rate is in neither JSONL file -- so that half becomes a stated limit rather than a check. | patch (grouped with 5) |
| 7 | `epic-8-context.md` and the spec folder's `epics.md` left asserting something false | `medium` | Confirmed: `epic-8-context.md`'s UX section still promises the capacity curve and the 8.7 overlay, and `epics.md:53` still gives view 1 as "the capacity curve", while view 1 ships as the raw per-pod series and the overlay is deferred. Exactly this repo's named pitfall about directing artifacts. | patch |
| 8 | `Render(w, model, nil)` can never succeed | `low` | Confirmed: `buildPage` guards `sens != nil` but the template dereferences `.Sensitivity.Available` with no nil guard, so `Execute` fails. Reachable only from outside this package, where there are no callers today -- but the exported signature permits it and nothing documents the prohibition. | patch |
| 9 | A pod with no close-out row renders a sentence with a hole in it | `medium` | Confirmed: the inline cell reads `none — {{.Outcome.Kind}} carries no gap`, and `Kind` is "" exactly when the events file has no close-out row for a pod -- the case `outcomeLabel` already handles and no test covers. | patch (grouped with 4) |
| 10 | Input-overwrite guard is lexical; the "no partial HTML" promise fails mid-write | `medium` | Confirmed: `samePath` compares `filepath.Abs` only, so a symlink, hard link or bind mount defeats it, and `os.SameFile` is available since the inputs exist. Separately `O_TRUNC` plus a write leaves exactly the half-written page the comment forbids on `ENOSPC`; the contract holds for render refusals only. | patch (grouped with 14g) |
| 11 | The strict reader drops its own file:line contract on over-long lines | `low` | Confirmed: the `maxLineBytes` path -- the one case the limit exists for -- returns bufio's "token too long" with no line number, while every other defect in `decodeLines` names file and line, and `line` is in scope. A direct correction, so not rejected as cosmetic. | patch |
| 12 | Flat-curve detection cannot fire in a multi-pod run | `medium` | Confirmed: `sweep` pools `MinGap`/`MaxGap` across all pods and all points, so two pods with different gaps make the range non-degenerate and suppress the one sentence that exists because "a flat curve reads as a broken chart". It fired on the acceptance run only because a single pod warmed there. | patch |
| 13 | `TestRender_EveryCommittedRun` cannot fail by rendering nothing | `medium` | Confirmed: it `continue`s on any directory lacking `run.json` -- a file this story's own Code Map says not to depend on -- and its only guard counts globbed directories, not runs rendered, so renaming `run.json` would empty the test silently while it still passed. 46 subtests do run today. | patch |
| 14a | The story record overstates what the SVG geometry verification asserted | `low` | Claim accurate: `render_test.go` holds zero `viewBox` assertions and asserts neither containment nor label fit, while the record claims both. Not rejected as a spec-edit fix -- the cheaper correction is to add the two assertions, making the claim true rather than softening the record. | patch |
| 14b | Markdown backticks in `Limits`/`Reason` render literally | `low` | Confirmed in the rendered page (`<li>`warmSustainedFor` is held at…`), where the rest of the page uses `<code>`. | patch (grouped with 14c) |
| 14c | `row.Declared` hardcodes `+`, so a pre-Ready dial reads `+-3.20s` | `low` | Confirmed at `render.go:448`. Same root cause as 14b: a label assembled in Go without the formatting the page uses everywhere else. | patch (grouped with 14b) |
| 14d | `podIndex` returns 0 for an unknown pod, silently giving it pod #0's colour | `low` | Claim accurate, bad outcome unreachable: every pod reaching it comes from `run.Pods` by construction. Rejected on the rule against `low` findings whose fix adds a branch for a situation never shown to occur. | rejected |
| 14e | `sampleTimeBounds` rescans every sample once per series field | `low` | Claim accurate: three passes instead of one, over at most a few thousand rows, in a tool that renders one file offline. Negligible. | rejected |
| 14f | `-h` prints "flag: help requested" and exits 1 | `low` | Claim accurate but not this story's defect: no CLI in the module handles `flag.ErrHelp` -- `profile-runner`, `scaleout-recorder` and `scaleout-report` all have zero occurrences -- so fixing this one alone would diverge from the module's convention. A module-wide change if anyone wants it. | rejected |
| 14g | `run, err := scaleoutreport.LoadRun(...)` shadows the enclosing `run` function | `low` | Confirmed, cosmetic, and a one-word rename with no added complexity, so corrected rather than rejected. | patch (grouped with 10) |

**Routing outcome.** Fourteen findings, 19 rows after splitting finding 14's sub-items. Three rejected (14d on the complexity rule, 14e as negligible, 14f as a module-wide convention this story should not break unilaterally); everything else patched in place. Findings 2+3, 4+9, 5+6, 10+14g and 14b+14c were each grouped on a shared root cause rather than a shared location.

## Design Notes

**Why the sensitivity view calls `warmjudge` instead of reading the gap.** CAP-3 asks for the gap *as a function of the thresholds*, which only exists by re-judging. That is safe here because `SampleRow` carries exactly the figures `warmjudge.Sample` is built from, so the replay feeds the judge what the recorder fed it. Anything else would be a second warmed rule — which AD-24 forbids, and which this epic's own history (two tools reporting 5.40s and 540.39s for one run) shows is not theoretical.

## Verification

**Commands:**
- `cd Benchmark && make verify` -- expected: all pass, `gofmt -l` prints nothing.
- `cd Benchmark && go run ./cmd/scaleout-report --run-dir calibration/runs/20261028T220226Z-go-scale-r1 --thresholds calibration/thresholds/go.yaml --out /tmp/report.html` -- expected: exit 0, one file.

**Manual checks:**
- Open the generated file with the network disabled: every view renders, no request is attempted, and the quoted gap matches the events file.
