---
title: 'Trace characterization report'
type: 'feature'
created: '2026-12-20'
status: 'in-review' # draft | ready-for-dev | in-progress | in-review | done
route: 'dispatch'
review_loop_iteration: 0
baseline_commit: '6b3d93be4f779c6c437962efdcdaecd267f365c9'
context: ['_bmad-output/implementation-artifacts/epic-9-context.md']
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** Every later story in this epic cites measurements of the held traces that nobody has taken. Stories 9.3 (families), 9.4 (admission thresholds) and 9.7 (fitted synthetic ranges) are all blocked on them, the SPEC's own four pilot findings exist only as prose in `Assumptions` with no reproducible artifact behind them, and two traces carry a role nobody measured — Alibaba is `disputed` and waiting on this story, while Wikipedia is `selected` on AD-27's say-so rather than on evidence.

**Approach:** One stdlib tool that reads `Datasets/`, measures each decodable trace, and emits a committed per-trace record plus one readable report; the report then assigns each trace its role from the measurement, states plainly what was not decoded and why, and records every place the measurement contradicts AD-27's candidate list as a contradiction rather than quietly resolving it. The `check-profiles` suite grows a second file that grades the tool against synthetic series with hand-computed answers and holds the committed report to the records it claims to summarise.

## Boundaries & Constraints

**Always:**
- The tool touches no cluster and judges no consumer: it measures and classifies, admits nothing and ranks nothing. Admission criteria are Story 9.4's, the family vocabulary Story 9.3's.
- **A role is a classification, not a verdict.** The report says which family of demand each trace is evidence for, and never ranks traces against one standard: a trace that suits no tracking scenario may be the best evidence held for another question.
- Stdlib only on the committed path — no `numpy`, which `extract_series.py` may use because it is not on that path. Percentiles over the dense integer series are **exact**, from an integer-keyed count histogram; never sampled or interpolated.
- The four pilot findings in `SPEC.md` `Assumptions` are each reproduced or contradicted by name, with the measured value beside the claimed one: Wikipedia peak/mean 1.6 at 3600 s; WorldCup98 37 of 88 days clearing peak ≥ 200 and p05 ≥ 20 req/s; WorldCup98 `|relative change|` per 60 s bucket p50 0.050 / p90 0.181 / p99 0.443; ClarkNet 1 s mean 2.8 and max 45 req/s.
- Every figure in the report is traceable to a field in a committed per-trace record, and the suite proves it. **The report is generated from the records by the same tool, not hand-authored** — including each trace's role sentence, which is assembled from named record fields (the assigned role and the measurement that assigns it), so the prose is data too and the traceability check is structural rather than a reading exercise. Narrative that is not a measurement belongs in the README.
- **The WorldCup per-day boundary is the provider's, not UTC.** `worldcup-readme.txt:241` defines each day as 00:00–23:59:59 Paris local time; the derived series is UTC epoch. The per-day table is cut on the provider's boundary — a constant UTC+2 across the whole 1998-04-26..1998-07-26 span, which lies entirely inside that year's European summer time, so no transition falls inside it — and the record states the offset it used. A UTC cut gives different days and would make the pilot's "37 of 88" unreproducible. The trace carries 92 day numbers of which days 1–4 are empty by the provider's own statement; both counts are reported, so 88 is explained rather than asserted.
- **Azure demand is per trigger, not per invocation.** The `Trigger` column takes `http`, `timer`, `queue`, `event` and `orchestration`; only `http` is offered *request* load in this benchmark's sense, so a total-invocations series measures something else. The tool reports the `http` series as the demand series and the other triggers separately, and the record names the split.
- Each trace states whether its native resolution is finer than, equal to, or coarser than the observation interval — which is **unsettled** (`SPEC.md` Open Questions; AD-8 allows no finer than the 10 s metric window or the 5 s scrape interval, and the derived series are 1 s), so the report compares against each candidate interval rather than picking one. A coarser trace gets a stated interpolation limit; nothing is interpolated.
- An undecoded trace is a report row naming what it holds, why it was not decoded, and what decoding would take. Neither silence nor a blank is an option. After the Azure decode (Decisions) the undecoded set is Bitbrains and Google Borg, and both stay undecoded here: neither is a request-rate series.
- Where the report contradicts AD-27 it says so as a contradiction, citing AD-27's own clause that "the available sources are surveyed when the load profiles are created".
- Any role change lands in `PROVENANCE.md` and `raw_data_dictionary.md` **together**, with the README's disagreements row removed in the same change — the suite already fails a row whose documents have come to agree.
- `CHARACTERIZATION.md` is benchmark-facing and held to the same no-autoscaler assertion `test_profiles.py` already applies to the README. House pattern otherwise: stdlib `unittest` under `check-profiles`, guard joined to its run with `; \`.

**Never:**
- Do not commit a derived demand series, an archive, or any per-bucket series — only the per-trace statistics and the report.
- Do not run the tool inside `make verify`: the gate stays well under a minute and must not depend on `Datasets/` existing at all.
- Do not invent a threshold, family name, band edge or capacity figure. This story measures; it sets no criterion.
- Do not treat Alibaba's `instance_count` as a required or correct replica count — it is the *observed* count, context and a plausibility check only.
- Do not touch `cmd/profile-runner`, the Helm chart or any Go package, and do not re-decode WorldCup98 or ClarkNet: `extract_series.py` already produced the dense series. `.gitignore`'s ignore and re-include **rules** are not touched — only the DRAKE sentence in its comment block (Decisions).
- Do not extract the Azure archive to disk. It is streamed from the `.tar.xz` in memory, the same way `aggregate_msrtqps.sh` streams the Alibaba shards, so no derived series lands under `Datasets/` to be ignored or committed by accident.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| Dense integer series | `worldcup98_requests_1s.csv`, 7.5 M rows | Exact mean, p50, p99, max, zero-bucket fraction and peak-to-mean from a count histogram, in one streaming pass | N/A |
| Bucket re-aggregation | A 1 s series and a requested 60 s bucket | Sums, never averages, and states the bucket it reports at | Refuses a bucket that is not a whole multiple of the native one |
| Relative-change distribution | Consecutive buckets, previous bucket zero | That transition is excluded and the excluded count is reported — `x/0` is undefined, not infinite | Report carries the excluded count, so a mostly-idle trace cannot hide behind a clean-looking distribution |
| Day structure | WorldCup98's 88 days | Per-day table with peak, mean, p05, peak-to-mean, and the day's provider date from `worldcup-readme.txt` | A day with no records is a row reading zero, not a missing row |
| Coarser than the observation interval | Wikipedia, 3600 s buckets | Characterized at 3600 s with the resolution comparison and a stated interpolation limit | Refuses to emit any finer-resolution figure for it |
| Per-service trace | Alibaba, 1302 services × 721 buckets | Aggregate plus a per-service table for the services the report's stated selection rule picks, with `instance_count` recorded as *observed* | Refuses a row whose `metric` is outside the documented eight, and labels each service's bucket coverage rather than reading an absent bucket as zero. `instance_count` is a count of reporting rows and so is never zero beside a value — it is recorded, not validated against |
| Nested per-function archive | Azure `.tar.xz`, 14 days of `invocations_per_function_md.anon.dNN.csv`, one row per function with 1440 per-minute columns | Streamed from the archive in memory; per-day aggregate demand series at 60 s plus the per-function table the stated selection rule picks | Refuses a day file whose header does not carry 1444 columns — four identifier fields then the 1440 minute buckets (`raw_data_dictionary.md:100`) — rather than padding it |
| Trace present but undecoded | Bitbrains and Borg archives on disk | A report row naming the contents, the reason (neither is a request-rate series), and what decoding would take | N/A — this is the expected output, not an error |
| Input absent | A clean checkout with no `Datasets/` | Tool exits with a message naming the missing path; the suite still passes, because it grades the committed records | Never a partial record and never a silent zero |
| Report quotes a figure no record carries | Hand-edited `CHARACTERIZATION.md` | `check-profiles` fails, naming the figure and the record it is missing from | Failure quotes the offending line |
| Report names an autoscaler | An autoscaler term in `CHARACTERIZATION.md` | `check-profiles` fails, citing SPEC.md's Constraint | Failure quotes the line |

## Decisions

Answered by the human at Checkpoint 1, 2026-12-20.

- **Wikipedia keeps `selected — real-trace window candidate`, with its resolution recorded as a stated interpolation limit.** The measurement is expected to confirm ~1.6 peak-to-mean at 3600 s, which satisfies no AD-27 criterion, but the role is not demoted: the report records 3600 s as the limit and leaves per-family admission to Stories 9.3 and 9.4, which is where a window is actually accepted or refused. The declared vocabulary is **not** extended — no third role is invented — so Story 9.1's declaration stands unchanged and the contradiction with AD-27 is carried in the report rather than in the role.
- **Azure Functions 2019 is decoded in this story.** The record that it was undecodable is wrong: `tarfile` and `lzma` are stdlib, and the archive holds `invocations_per_function_md.anon.d01..14.csv`, per-function per-minute invocation counts over 14 days. Decoding it gives the corpus a third independent source and a second trace at 60 s, which is what CAP-6's source disjointness otherwise rests on Alibaba alone for. Its role is then assigned from the measurement like any other trace, and the correction to the earlier claim is stated in the report. No trace is *added* — the count stays seven, so `EXPECTED_TRACES` is unchanged.
- **The no-autoscaler constraint does reach the `Datasets/` documents, and this story scrubs those four references and no others.** `Datasets/PROVENANCE.md`, `raw_data_dictionary.md` (two places) and `.gitignore`'s comment block are rewritten to cite the architecture decision by its own reasoning — the source archive is an audit path only — without naming the project it belongs to. `.gitignore`'s ignore rules themselves do not change. **Scope narrowed at review:** the companion project is named in 12 tracked files outside `_bmad-output/`, not four — `docs/drake/*` (exempt: it is the companion's own document), the Helm chart's `values.yaml` (3), `internal/warmup/warmup.go` (2) and a `helm install`-time `fail` message in `templates/_warmup.tpl`. Scrubbing the chart and the Go comments would mean lifting this story's "never touch the chart or any Go package" boundary, so the remaining eight are recorded in `deferred-work.md` instead and the question stays visible. This story's rule is therefore "the files this story touches", not "the whole repository".
- **The spec is kept whole**, above bmad-build's 1,600 ceiling, because measuring, reporting and assigning the roles are one deliverable — neither half reviews or ships alone, and 9.3, 9.4 and 9.7 are blocked on all of it. Same judgement Story 9.1 recorded at ~2,200–2,800. The bulk is Code Map and I/O matrix rather than prose. Approved at ~3,300–4,200 tokens; the review pass below added ~1,000 more in fixes, so the spec as handed over is ~5,200–6,500. The context-rot risk is real and accepted: an implementation agent should read `## Boundaries & Constraints`, `## Decisions` and `## Tasks & Acceptance` first and treat `## Code Map` as a lookup table rather than prose to absorb.

</frozen-after-approval>

## Code Map

- `Benchmark/profiles/README.md` -- the contract. `## Status` ("Skeleton. Only this README, `test_profiles.py` and the `check-profiles` target exist today") becomes false; `## Files` gains the tool, report and records; `## Declared role vocabulary` is the single declaration and is **not** touched: no third role is invented (Decisions). `## Recorded disagreements` (`:180-200`) loses the `alibaba-microservices-v2021` row once the role is assigned in both documents — the stale-row rule makes that removal mandatory, not optional.
- `Benchmark/profiles/test_profiles.py:441-460,619-668` -- `RepositoryState` is the only class allowed to depend on what the documents currently say; `CheckersHaveTeeth` builds its own two-trace synthetic world precisely so closing the Alibaba disagreement does not break the teeth tests (Story 9.1 finding R2). Do not re-point them at the real files. `:464-487` hardcodes 7 traces and `:468` says to update `EXPECTED_TRACES` if one is added — none is: the Azure decode measures a trace both documents already hold, so the count stays 7.
- `Benchmark/Makefile:213-215` -- `check-profiles`; extend to a second test file exactly as `check-probe` (`:205-207`) does, guard still joined with `; \`.
- `Benchmark/conformance/analyse-e1.py:1-20,689-735` -- house shape for a judging tool: docstring naming what it judges and refuses, `argparse` with `--out`, JSON payload plus a committed markdown table, exit status carrying the verdict. `probe/analyse-probe.py` is the same shape larger.
- `Datasets/scripts/extract_series.py` -- how the dense series are regenerated and the exact record layouts; cited by the report as the regeneration path, never re-implemented.
- `Datasets/WorldCup/derived/worldcup98_requests_1s.csv` (7,518,579 rows), `_60s.csv` (125,311), `Datasets/ClarkNet/derived/clarknet_requests_1s.csv` (1,209,512), `_60s.csv` (20,161) -- `epoch_utc,requests`, dense with real zeros. A full streaming pass over the largest is ~2.5 s in stdlib Python, so no sampling is needed anywhere.
- `Datasets/Wikipedia/pageviews_en.wikipedia_hourly_2026-07_2026-09.csv` -- `timestamp_utc,views`, 2208 rows, `YYYYMMDDHH` keys. The only trace with no finer source held.
- `Datasets/AzureFunctions2019/azurefunctions_dataset2019_azurefunctions-dataset2019.tar.xz` -- 137 MB. Of its members only `invocations_per_function_md.anon.d01..14.csv` are demand; `app_memory_percentiles` and `function_durations_percentiles` are not. Each invocations file is one row per function with 1440 per-minute columns, so a day is a 1440-bucket 60 s series. Stream it with `tarfile`+`lzma`; do not extract. `raw_data_dictionary.md:86` holds the field layout as inspected.
- `Datasets/Alibaba-microservices-v2021/aggregated/msrtqps_by_service.csv` -- 558 MB, `timestamp,msname,metric,sum_value,instance_count`; `run_all.sh:59-64` shows it is the 25 `agg_*.csv` shards concatenated under one header, so it is the single authoritative input. `*_MCR` rows carry the call rate and `instance_count` the *observed* replica count; `*_RT` rows are response times and are not demand. Span 0..43,200,000 ms, 721 buckets of 60 s, 1302 services.
- `Datasets/WorldCup/worldcup-readme.txt` -- the provider's day-to-date mapping, for the per-day table's dates.
- `Datasets/PROVENANCE.md:98-110` (Alibaba `disputed` + the disagreement naming this story), `:51` (Wikipedia); `raw_data_dictionary.md:34-43,311` are the matching entries. Both carry `**Role:** <value>. **Trace key:** \`<key>\`.` in the declared spelling — keep that form.
- `docs/drake/ARCHITECTURE-SPINE.md:222-226` -- AD-27: the candidate list ("WorldCup98 and Wikipedia are the candidates"), the survey clause, and the note that hourly page views need a finer source or a stated interpolation limit. Contradictions are cited against this text.
- DRAKE references to remove (re-grep; line numbers drift): `Datasets/PROVENANCE.md` ~`:116`, `raw_data_dictionary.md` ~`:161` and ~`:329`, `.gitignore` ~`:39` ("DRAKE AD-27 is explicit that ..."). Each is a *comment or citation*, not a rule; rewrite to the decision's own reasoning without the project name.
- `_bmad-output/implementation-artifacts/deferred-work.md:395-397,409-411` -- the two open entries naming this story. The second (the suite curating ungraded integrity claims) concerns `Datasets/` evidence files, not trace statistics, and stays deferred.

## Tasks & Acceptance

**Execution:**
- [x] `Benchmark/profiles/characterize.py` -- the measurement tool, Azure included: stream each decodable series once, build an integer count histogram per bucket size, and emit one JSON record per trace carrying resolution, span, mean/p50/p99/max, peak-to-mean, zero-bucket fraction, the `|relative change|` distribution with its excluded-transition count, excursion and burst durations, idle-run durations, periodicity, and a per-day table where a day structure exists -- the records are the only thing later figures may be traced to, so they exist before any prose does.
- [x] `Benchmark/profiles/characterization/<trace-key>.json` -- one committed record per trace, undecoded traces included as a row carrying its reason rather than nulls -- these are what CAP-8 means by "every number quoted anywhere in the component traces to a committed artifact".
- [x] `Benchmark/profiles/CHARACTERIZATION.md` -- the report: per-trace sections, the resolution comparison against each candidate observation interval, the four pilot findings reproduced or contradicted by name, the AD-27 contradictions with the survey clause cited, the undecoded rows, and each trace's assigned role beside the measurement that assigns it -- a bare table of numbers would leave the role assignment, which is this story's actual output, unexplained.
- [x] `Benchmark/profiles/test_characterize.py` -- stdlib `unittest` over the tool: synthetic series with hand-computed answers for every statistic, every refusal in the I/O matrix, and the report-to-record traceability check -- a statistics tool whose own arithmetic is ungraded is the grader-that-passes-everything in a new costume.
- [x] `Benchmark/Makefile` -- run `test_characterize.py` after `test_profiles.py` under `check-profiles`, guard still joined with `; \` -- a suite outside the gate is not a gate.
- [x] `Datasets/PROVENANCE.md`, `Datasets/raw_data_dictionary.md` -- assign every changed role in both documents in one change, replacing the "Story 9.2 assigns it" deferral with the measurement that assigned it and a pointer to the report; assign Azure's role from the measurement, stating the `http`-trigger basis; and remove the three DRAKE references (`PROVENANCE.md` ~`:116`, `raw_data_dictionary.md` ~`:161` and ~`:329`) -- the suite checks that the two documents can never disagree again, and the Decisions settle that these files are benchmark-facing.
- [x] `.gitignore` -- rewrite the DRAKE sentence in the `Datasets/` comment block to the same reasoning without the project name, leaving every ignore and re-include rule byte-identical -- the rule is correct and load-bearing; only the citation is out of bounds.
- [x] `Benchmark/profiles/README.md` -- remove the resolved disagreement row, correct `## Status`, add the tool, report and records to `## Files` -- AGENTS.md's pitfall list warns about a directing artifact left asserting something false, which "Skeleton. Only this README ... exist today" becomes.
- [x] `AGENTS.md` -- update the `Benchmark/profiles/` entry ("Skeleton as of Story 9.1") and the `check-profiles` description, which lists dataset-hygiene invariants only, to name the characterization tool, the records, the report and the second test file -- the repo's own pitfall list names a directing artifact left asserting something false as a known failure mode, and this is one.
- [x] `_bmad-output/implementation-artifacts/deferred-work.md` -- close the DRAKE-naming entry as answered and applied, and open one entry for the eight remaining references (chart ×3, `_warmup.tpl` ×1, `warmup.go` ×2, with `docs/drake/*` exempt) -- the narrowed scope is a decision, and an undocumented narrowing reads later as an oversight.
- [x] `Benchmark/profiles/test_profiles.py` -- point the existing `AUTOSCALER_TERMS` check at `Datasets/PROVENANCE.md`, `raw_data_dictionary.md` and `.gitignore`'s `Datasets/` comment block only, with `spec-autoscaler-readiness` recorded as a declared exception naming why -- a scrub nothing grades comes back, but `.gitignore:21` legitimately contains that BMAD spec-folder name, so a whole-file check would fail on correct content. No new term is needed: `\bDRAKE\b` is already in the list (`:76`).

**Acceptance Criteria:**
- Given a clean checkout with no archive and no derived series, when `make verify` runs from `Benchmark/`, then it passes with both profiles suites reported and still completes well under a minute. The gate reads `Datasets/PROVENANCE.md` and `raw_data_dictionary.md`, as `test_profiles.py:40-41` already does, and no archive, derived series or trace data.
- Given `Datasets/` as retrieved, when `python3 -I profiles/characterize.py` runs, then it reproduces the committed records byte-identically — the committed output is a function of the input, not of the run.
- Given the committed report, when a reader picks any figure in it, then that figure appears in a committed record for the trace it is attributed to, and `check-profiles` fails if it does not.
- Given the four pilot findings, when a reader looks each up in the report, then each is marked reproduced or contradicted with both the claimed and the measured value, and no pilot finding is absent.
- Given both dataset documents after this story, when a reader looks up any of the seven traces, then each carries a terminal role in the declared vocabulary, no trace reads `disputed`, and the README's disagreements table is empty.
- Given `Datasets/PROVENANCE.md`, `raw_data_dictionary.md` and `.gitignore`'s `Datasets/` comment block, when each is searched for the companion project's name, then there are no hits and `check-profiles` fails if one returns; the eight references elsewhere are recorded as deferred, not silently left.
- Given `.gitignore` before and after this story, when its ignore and re-include rules are diffed, then only comment lines changed and `git check-ignore` returns the same answer for every path in the README's audit-path table.

## Implementation Notes

Implemented 2026-12-20 on `feature/trace-characterization-report` off `6b3d93b`.
`make verify` green end to end in about 14 s, both profiles suites reported
(36 + 78 tests). `characterize.py` takes about 65 s over the full audit path and
its output reproduces byte for byte across runs.

**Role assignment, and what was deliberately not re-derived.** Two roles were
assigned from measurement: `alibaba-microservices-v2021` (the recorded
disagreement this story existed to settle) and `azure-functions-2019` (the
frozen Decisions), both now `selected — real-trace window candidate`. The
`disputed` row is gone from `README.md`'s table and every trace carries a
terminal role, which `test_characterize.py` holds the records and both dataset
documents to together. The other five carry their existing role forward with
the measurement recorded as consistent, and the record says so in
`role.assigned_by` rather than implying the measurement chose it.

`clarknet-http` is the uncomfortable one and is recorded as such. Measured at
1 s it is a request-count series over time — the same *kind* of evidence as the
named candidates — and the only measured difference from them is amplitude
(mean 2.752048 req/s, max 45, the smallest held). A uniform kind-based rule
would promote it; an amplitude rule would be an admission criterion, which this
story's Never-list forbids. So it is carried in `CHARACTERIZATION.md` as an
**open item** against AD-27 rather than resolved either way, and recorded in
`deferred-work.md` for Story 9.4. Flagging it explicitly: this is the one role
question the story leaves open, and reversing the decision is a two-line change
in `clarknet_record`.

**What the measurement found that the spec did not anticipate.** Five things,
all now in the report and the records:

1. **Alibaba holds 1,303 services, not the documented 1,302.** Both dataset
   documents said 1,302; the aggregate carries 1,303 distinct 64-character
   `msname` values. Corrected in both documents.
2. **Azure's `Trigger` column takes seven values, not five.** `storage` and
   `others` are present in every day file and neither dataset document listed
   them (the dictionary's list was prefixed "e.g.", so it was not wrong, only
   incomplete). The tool therefore does **not** refuse an unknown trigger — the
   matrix's only Azure refusal is the 1444-column header, which is what the
   spec specified, and refusing on the trigger vocabulary would have rejected
   the real archive.
3. **The per-trigger constraint was load-bearing, not pedantic.** `http` is
   2,812,026,070 of 12,495,810,846 invocations — a share of 0.225. A
   total-invocations series would have been four and a half times the demand
   and would have measured something else entirely.
4. **Two of Alibaba's four metric families carry identical `_MCR` and `_RT`
   values in all 721 buckets** (`consumerMQ`, `HTTP`). One of each pair is not
   an independent measurement. The demand series uses the `_MCR` members either
   way so it is unaffected, but a reader taking those `_RT` columns for
   response times would be reading a call rate. Recorded in both documents.
5. **Re-aggregating the 1 s series to 60 s reproduces the committed 60 s file
   bucket for bucket**, for both WorldCup98 and ClarkNet. `extract_series.py`
   wrote the two widths independently from the same decoded records, so the
   coarser file is an independent witness that re-aggregation sums rather than
   averages and aligns on absolute boundaries. Recorded as a result in each
   record, not asserted.

Beyond the four pilot findings, nineteen quantitative claims the two dataset
documents make about these inputs are now checked rather than trusted — row
counts, request totals, span epochs, bucket counts, day numbers. Eighteen
reproduce; the nineteenth is the 1,302/1,303 error above.

**The four pilot findings: two reproduced, two contradicted.** Wikipedia's
peak-to-mean is 1.60475, which reproduces 1.6 at the claim's own precision.
ClarkNet's 1 s mean is 2.752048 and its max 45, which reproduces 2.8 and 45.
WorldCup98's day rule gives **40** days clearing both, not 37 — days 38, 40,
44–80 and 82 on the provider's own boundary at 1 s, against the pilot's "37,
concentrated in days 40–73". WorldCup98's `|relative change|` per 60 s bucket
gives p50 0.050306 (reproduces 0.050), p90 0.182073 and p99 0.462217 (both
contradicted at the third decimal). The body of that distribution matches
closely while its **maximum is 1713.0 against the claimed 12.467** — two orders
of magnitude — which says the pilot used a different tail convention, probably
excluding transitions out of very small buckets rather than only out of empty
ones. The max is not one of the three named figures so it carries no verdict,
but Story 9.7 fits a volatility parameter to this distribution and would
inherit whichever convention it reads, so it is in `deferred-work.md`.

**Three implementation decisions worth knowing about.**

*Exact fixed-point arithmetic for the Alibaba aggregate.* The first version
summed `sum_value` as floats and the metric-pair comparison reported 69 of 721
and 47 of 721 identical buckets for `HTTP` and `consumerMQ` — while their
whole-span totals matched to every decimal. The rows are byte-identical; the
per-bucket sums differed in their last bits because the two metrics' rows
arrive in different (hash) order. Every value is now parsed as an exact integer
of millionths — the aggregation script writes `printf "%.6f"`, so the
conversion is lossless — and a value outside that form is refused rather than
falling back to float arithmetic. The comparison then reads 721 of 721 for both
families, which is the data. This is also part of why the records reproduce
byte for byte.

*A hex identifier prefix can read as a float literal.* The traceability check
scans backticked tokens and the report quotes a 12-character prefix of each
anonymised identifier. `6190227e8489` parses as scientific notation to a loose
numeric regex, so the check reported a fabricated figure where the report had
quoted a hash. Python's `str()` and `json` always write a scientific exponent
with its sign, so the regex now requires one; and each prefix is carried as its
own record field (`msname_prefix`, `hash_function_prefix`) so the report quotes
nothing the records do not hold.

*The report cites the architecture decision by name and clause, never by path.*
`CHARACTERIZATION.md` is benchmark-facing and `test_profiles.py` now grades it
for the companion project's name case-insensitively, so citing
`docs/drake/ARCHITECTURE-SPINE.md` as the source — which the first draft did —
fails the gate. The decision is cited as "the architecture decision on scenario
sets, AD-27" with its survey clause quoted verbatim, and the path lives in this
story record instead.

**The wording check now covers four surfaces plus the report**, with
`spec-autoscaler-readiness` a declared and masked exception rather than a
loosened pattern. `.gitignore` is checked a block at a time, from the
`Datasets/` comment to the end of the file; the exception is asserted to be
outside that block today *and* to survive the line moving into it, so the reason
stays true if a later story reorganises the file.

**Scope correction the spec itself needs.** The frozen Decisions and the task
list say "eight remaining references" while itemising `chart ×3, _warmup.tpl
×1, warmup.go ×2`, which is six. Re-grepped: six uppercase `DRAKE` occurrences
across three files, plus eight lowercase occurrences of the illustrative note
string `drake run 17` across `Benchmark/README.md` and three Go test files, and
one `docs/drake/...` path citation in `values.yaml`. The Checkpoint-1 review's
own figure of twelve counted *files*, not references. `deferred-work.md`
carries the re-grepped inventory rather than the spec's number; the frozen block
is left as approved.

**Not done, and why.** No live-cluster step exists in this story and none was
taken. `test_profiles.py`'s `EXPECTED_TRACES` stays at 7, as the frozen
Decisions require — the Azure decode measured a trace both documents already
held. The deferred entry about the suite curating ungraded *integrity* claims
(`_integrity_failures.txt`, `_verify.txt`'s 503 `OK` lines, the 249-entry
agreement) stays open: this story quotes no figure from those files, so its
stated trigger did not fire. Its entry now records what the adjacent
document-claims table does, as a shape to copy.

## Spec Change Log

Edits to this record during implementation; the `<frozen-after-approval>` block
is untouched.

| What | Why |
|---|---|
| Every task in `## Tasks & Acceptance` marked `[x]` | All eleven landed; the diff is the evidence. |
| `## Verification`'s repository-wide grep corrected to exclude the two suites | As written it expected no hits from a recursive grep over `Benchmark/profiles/`, which is unachievable: `test_profiles.py` must contain every forbidden term in order to check for it. The command now excludes the two suites, and the expectation is true of everything else. |
| `## Verification` gained the `.gitignore` rule-equivalence check as a concrete command | The stated expectation -- that `git check-ignore` returns the same answer for every path in the README's audit-path table -- had no command beside it; one is now written out. |
| `## Verification` gained the record-reproducibility and skip-path commands in the form they were actually run | The spec named both; the exact invocations are recorded so a reader can repeat them. |
| `## Implementation Notes` filled | Five measurement findings the spec did not anticipate, three implementation decisions, the one role question left open, and the scope-arithmetic correction. |
| `## Review Triage Log` gained the blind-hunter pass's seventeen rows | Sixteen patches and one rejection, all applied to the diff; no loopback. |
| Two day-table tests and two periodicity tests had their expectations updated | They pinned behaviour the review condemned (zero-filling a partly covered day; dropping an untestable period silently). The matrix was re-read first: it requires only that a day with *no* records read zero, which the fix preserves, and says nothing about periodicity rows -- so neither expectation came from the matrix. The reasoning is in each test's docstring. |
| `## Verification` gained the post-review re-run and the `check-profiles` teeth check | The first attempt at that teeth check appended a failing case after `unittest.main()`, where it never registers, which made the Makefile fix look unnecessary. The invalid run and its correction are both recorded. |

No change was needed to the I/O & Edge-Case Matrix: every row is covered by at
least one test that ran and passed, including the two whose expected output is
a refusal and the one whose expected output is a report row rather than an
error. The `<frozen-after-approval>` block's one arithmetic slip -- "eight
remaining references" against its own itemisation of six -- is left as approved
and corrected in `deferred-work.md` instead, since correcting it here would mean
editing the frozen block.

## Review Triage Log

Checkpoint-1 review pass, 2026-12-20, run inline against the repository rather
than against the spec's own claims. Eleven findings, all accepted; ten fixed in
the spec, one escalated to the human and answered by narrowing scope.

| # | Finding | Verdict | Evidence | Disposition |
|---|---|---|---|---|
| 1 | AC 1 and Verification claimed `make verify` reads no file under `Datasets/` | high | `test_profiles.py:40-41` opens `PROVENANCE.md` and `raw_data_dictionary.md` on every run | Fixed: the invariant is no archive, derived series or trace data |
| 2 | AC 6 ("no hits for the companion's name in the published repository") unachievable, and the decision wider than the task list | high | 12 tracked files outside `_bmad-output/` name it: `docs/drake/*`, `values.yaml` x3, `warmup.go` x2, `_warmup.tpl:544` (a `helm install`-time `fail` message). The spec's own Never-list forbids touching the chart or any Go package | Escalated; human narrowed scope to the four named references. Remaining recorded in `deferred-work.md` |
| 3 | The WorldCup per-day table had no day-boundary convention | high | `worldcup-readme.txt:241` defines a day as 00:00 Paris local; the derived series is UTC epoch, so a UTC cut yields different days and "37 of 88" is unreproducible | Fixed: provider boundary pinned at a constant UTC+2 for the span, 92 day numbers and 4 empty days both reported |
| 4 | Pointing the existing autoscaler-term check at all of `.gitignore` would fail on correct content | medium | `.gitignore:21` contains `spec-autoscaler-readiness`, a BMAD folder name, which matches `autoscal` | Fixed: check scoped to the `Datasets/` block with that name a declared exception. No new term needed -- `\bDRAKE\b` is already at `:76` |
| 5 | Task asked to "correct Azure's 'not decoded' claim" in both documents | medium | No such claim exists: `PROVENANCE.md:73-78` lists the archive and `raw_data_dictionary.md:93-105` already documents all 1444 columns. The premise is the story brief's | Fixed: task now assigns Azure's role from measurement instead |
| 6 | A total-invocations series would not be request demand | medium | `raw_data_dictionary.md:100` shows `Trigger` taking `http`, `timer`, `queue`, `event`, `orchestration` | Fixed: `http` is the demand series, other triggers reported separately, the split named in the record |
| 7 | Code Map cross-referenced a deleted `## Open Questions` section | medium | Two stale references | Fixed: both now state the decided outcome |
| 8 | `AGENTS.md`'s `Benchmark/profiles/` entry becomes false | medium | It reads "Skeleton as of Story 9.1" and scopes `check-profiles` to dataset-hygiene invariants only | Fixed: added as a task; the repo's pitfall list names this failure mode |
| 9 | Azure refusal named the wrong column count | low | 1444 columns: four identifiers then 1440 minute buckets | Fixed |
| 10 | The `instance_count`-zero refusal was a dead branch | low | `aggregate_msrtqps.sh` increments `cnt[key]` per row, so the field is never zero beside a value | Fixed: replaced with a metric-vocabulary refusal and explicit coverage labelling |
| 11 | Spec never said whether the report is generated or authored | low | The byte-identical AC covered only the records, while the traceability check's design depends on the answer | Fixed: the report is generated from the records, role sentences included |

**Implementation-time outcomes against these findings.** Finding 6's fix was
load-bearing and then some -- `http` turned out to be 22.5% of all invocations
-- but its premise was incomplete: the `Trigger` column takes **seven** values,
not the five `raw_data_dictionary.md:100` lists, and `storage` and `others` are
present in every day file. The tool therefore refuses only on the header column
count, as finding 9 specified, and does **not** refuse an unknown trigger; a
vocabulary refusal would have rejected the real archive. Finding 10's
replacement refusal (metric vocabulary) fired as designed in the tests, and the
coverage labelling it asked for is in every per-service row. Finding 3's
provider boundary is implemented and tested directly -- the last second of a
provider day is 21:59:59 UTC, and a case pins that a record there lands in that
day and not the next -- and the resulting count is 40, not the pilot's 37, which
is reported as a contradiction. Finding 2's narrowed scope is applied, with the
re-grepped inventory in `deferred-work.md` because the frozen block's own figure
is wrong. No review pass was skipped on this story; the formal pass follows this
record.

### Blind-hunter pass, 2026-12-20 (post-implementation)

One layer ran against the full diff since the baseline. Fifteen findings plus
two smaller notes; each verified at its cited location before a verdict. Nothing
routed to intent_gap or bad_spec, so no loopback: all seventeen are patches to
the diff or rejections. `review_loop_iteration` stays 0.

| # | Finding | Verdict | Evidence | Route |
|---|---|---|---|---|
| B1 | The Alibaba record states two different values for the same total -- `series.60s.total` `…554577` against `per_entity.demand_total` `…554585` -- and the report publishes both | high | Confirmed by reading the record. `Histogram.add` summed the already-divided floats while the per-entity path summed the exact millionths and divided once; the four `_MCR` rows in the report's own table add to the second figure. This is the order-dependence `parse_fixed6` exists to remove, surviving on one of the two paths | patch: `series_block` takes `exact_total`, mean derives from it; percentiles and extrema are stored values and need no change. Both figures now read `13517808696.554585` |
| B2 | "`47` clear the peak alone and `53` clear the floor alone" is false -- those count days clearing each test *at all* | high | Recomputed from the record's own rows: 47 and 53 clear each test, 40 clear both, and the exclusive counts are 7 and 13. The field names (`days_clearing_peak_only`) asserted the same falsehood | patch: fields renamed to what they count, the two exclusive counts added, and the sentence reworded. The report now reads 40 both, 47/53 separately, 7/13 exclusively |
| B3 | The WorldCup day table zero-filled buckets the trace never reaches, which this component's own conventions forbid | medium | `README.md`: "Bucket coverage is labelled, never zero-filled", and `read_dense_csv` refuses a gap outright. Day 5 covered 1,783 of 86,400 buckets and carried 84,617 injected zeros, giving mean `0.00375` and peak-to-mean `1333.333333` -- arithmetic over buckets nobody observed. The matrix asks only that a day with *no* records read zero, which is a different case | patch: a day with no coverage is still 86,400 buckets reading zero (the provider states it is empty, so the absence is the measurement); a partly covered day is measured over the buckets covered and labelled. Day 5's peak-to-mean is now `27.515432` over its 1,783 buckets, and the two partial days are named under the table |
| B4 | The "With data" column is never defined and means different things per trace | medium | For WorldCup it was buckets inside the covered span, not non-empty buckets -- an interior day read `86400` while holding empty seconds. For Azure it was `len(day)`, a tautology always equal to Buckets | patch: renamed **Covered**, defined in a sentence above the table in both traces, and Azure's row says why it always equals Buckets |
| B5 | ClarkNet's 1 s periodicity block silently omits the weekly lag its own 60 s block reports | medium | Confirmed: lag 604,800 > 1,209,511 // 2, so `autocorrelation` returned None and the row vanished, while at 60 s it is reported as `0.303499`. The two blocks' "strongest named period" therefore ranged over different candidate sets with nothing saying so | patch: every named period is now a row, tested or not, carrying the reason it was not tested, and the strongest line states how many were actually tested |
| B6 | "Functions in the trace: `30440`" counts http-trigger functions only | medium | `function_totals` is populated after `if trigger != AZURE_DEMAND_TRIGGER: continue`, so the figure is the http population while the sentence and the field name read as the whole archive. The other six groups carry 9.68 B of 12.5 B invocations | patch: the entity label is "http-trigger function", a `population_note` states what the total counts and does not count, and the renderer branches on a new `entity_kind` rather than on the reader-facing label |
| B7 | The figures this change newly wrote into the two dataset documents are themselves ungraded | medium | Real, and against the report's own preamble ("a number in a committed document that nothing grades is the same failure mode as a grader that passes everything"). `DOCUMENT_CLAIMS` did not cover the http split, the 1,303 correction, the pair identity or the trigger-value count | patch: ten claims added, covering every figure this story wrote into either document. All ten reproduce |
| B8 | `DOCUMENT_CLAIMS` is hand-transcribed and nothing ties a literal to the document line it came from | low | Confirmed: the values are Python literals. A document edit -- including a correction this component writes -- could leave the table reporting a claim no document makes, as a check that passes | patch, as a test rather than a parser: `test_every_claimed_figure_is_actually_stated_in_a_dataset_document` requires each claimed figure to appear in one of the two documents in one of the spellings a document plausibly uses, with a teeth case for absent figures. No document parsing added |
| B9 | `README.md`'s regeneration note overstates what the tool reads and quotes a duration nothing can falsify | low | The tool opens six paths, not 31 GB; `make verify` never runs it, so the stated minute is unfalsifiable from the gate | patch: the note lists the six paths, says the archive is streamed and never extracted, and states why no timing is quoted |
| B10 | "It refuses; it does not warn and carry on" held only in `read_azure` | medium | `read_dense_csv`, `read_wikipedia` and both `read_alibaba` passes unpacked a fixed field count from a bare `split(",")` and called `int()` on the result, so a short, long or non-numeric row exits with an unhandled `ValueError` that `main`'s `except Refusal` does not catch | patch: `fields()` and `whole_number()` helpers refuse with the file, the row number and the offending text; applied to all four readers and to the cross-check reader |
| B11 | No tail caveat, on the two traces whose role this story *assigned* from the measurement | medium | Confirmed: Alibaba's peak is 12.49x its own p99 with 7 of 721 buckets above p99, and Azure's 4.43x with 201 of 20,160 -- in both cases one bucket. The role sentences cite `peak_to_mean` as basis while Wikipedia is marked down on the same statistic, so a reader compares a single spike against a sustained shape | patch: every series block carries `peak_shape` -- buckets at the peak, the peak's share of the span total, peak over p99, and how many buckets exceed p99 -- so the headline ratio is never read as the shape of the series. No role changed; the basis is now legible |
| B12 | Three generated sentences begin lower-case because a stored clause was inlined at sentence start | low | Confirmed in the committed file at the three cited lines | patch: `sentence()` applied on the `correction`, `span["note"]` and AD-27 `authority` paths, then regenerated |
| B13 | The Overview table mixes bucket widths in Mean, Max and Peak/mean with no comparability caveat | low | The only note covered the *Bucket s* column, while the Measurement conventions section forbids exactly the comparison the table invites | patch: the note now states that those three columns are per bucket of each row's own width and are not comparable down the column |
| B14 | `check-profiles` chained the two suites with `&&`, so one broken hygiene invariant hid the whole state of the measurement half | medium | Confirmed by inserting a deliberate failure into `test_profiles.py` before its `unittest.main()` call -- the first attempt appended the case *after* that call, where it never registers, and that invalid run is what made the fix look unnecessary | patch: both suites run and either failure fails the target, with the `python3` guard still joined by `; \`. Re-verified with the deliberate failure in the right place: `Ran 37 ... FAILED` then `Ran 84 ... OK`, target exit 2 |
| B15 | `sprint-status.yaml` says `in-progress` while the story's frontmatter says `in-review`, and `AGENTS.md` names the former the source of truth | false | At the commit under review both read `in-progress` (`git show HEAD:` on each). The frontmatter's `in-review` is this review step's own transient state, which step-05 reconciles when the story closes. Nothing in the diff asserts anything false | rejected on its refutation |
| B16 | `resolve_contradictions` picks the finest series with `sorted(...)[0]`, which is lexicographic | low | Latent, not live: both traces reaching that code carry one width. `"3600s" < "60s"` and `"10s" < "1s"`, and the renderer already uses the numeric key for the same job | patch: `min(..., key=lambda name: int(name[:-1]))` in both places |
| B17 | The traceability check is described as holding each figure to "a field of the record for the trace it is attributed to", which overstates it | low | Confirmed: it tests membership in the set of all numbers anywhere in that trace's record, so a figure rendered into the wrong row of the right trace passes. The full re-render is what actually pins a figure to its field | patch to the wording, not the check, in all three places that made the claim (module docstring, generated banner, report preamble) plus `AGENTS.md` |

**Net effect.** Two statements in the committed report were false (B2's "alone",
B1's second total) and one figure was an artifact of zero-filling (B3's day 5);
all three are corrected. Two tests pinned behaviour the review condemned
(`test_every_day_is_86400_buckets_whatever_the_trace_reaches` and the two
periodicity cases). The matrix was re-read before touching them: it requires
only that *a day with no records* read zero, which the fix preserves, and says
nothing about periodicity rows -- so the expectations were updated, with the
reasoning recorded in each test's own docstring, rather than the code being bent
back. Suite count 82 to 84; `make verify` green in 14 s; the records and report
still reproduce byte-identically.

## Design Notes

**Exact percentiles, not estimates.** Every dense series is non-negative integer
counts per bucket, so a `dict` keyed by count value summarises 7.5 M rows
losslessly in a few thousand entries and percentiles off its cumulative sum are
exact. Measured: WorldCup98's 1 s series holds **3,885** distinct bucket values
across 7,518,579 buckets, and its `|relative change|` distribution holds 137,491
distinct ratios -- so an exact float-keyed histogram is bounded in practice as
well as in principle. A full pass over the largest file takes about 5 s, so
there is no reason to sample and none for "no invented numbers" to tolerate an
interpolated percentile.

**`x/0` is excluded and counted, not treated as infinite.** The
`|relative change|` distribution is the statistic Story 9.7 fits a bounded
random walk's volatility to, and how zero-to-nonzero transitions are handled
changes the answer more than any other choice in this story. Excluding them
silently would understate volatility; calling them infinite would make p99
meaningless. Both the distribution and the excluded count are reported, and the
measurement bears the design out: at 1 s WorldCup98 excludes 19,106 of
7,518,578 transitions and at 60 s just 10 of 125,299, so the convention barely
moves this trace -- while ClarkNet excludes 196,824 of 1,209,510 at 1 s, which
is 16% of its transitions. The same figure means different things in the two
traces, which is exactly why it is reported beside the distribution.

**Per-entity selection is a stated rule, not a hand-pick.** Alibaba holds 1,303
services and Azure 30,440 http functions, so neither can be characterized entry
by entry and neither should be reduced to one hand-chosen example. The rule: the
all-entity aggregate, plus the top ten by total demand, with the rule, the
excluded count and the excluded demand share written into the record. Those
shares matter: the ten reported Alibaba services carry 26% of the call volume
and the ten reported Azure functions carry 61%, so a reader can see at a glance
that the Azure demand is concentrated and the Alibaba demand is not. The
aggregate and the per-entity rows are labelled distinctly -- a sum over 1,303
services is not a service's demand.

**Run levels and periodicity are self-referential by construction.** This story
sets no criterion, so a run length had to be defined without importing a
threshold. Runs are reported above the series' own p50, p90 and p99, all three
together, and the record says in so many words that they carry no admission
meaning. Periodicity is tested only at named calendar lags -- hourly, daily,
weekly -- which is a measurement of stated quantities rather than a search for
the strongest period, and the rule says so rather than letting a reader assume a
spectrum was examined.

**The tool and the gate are decoupled.** `make verify` must stay runnable on a
clean checkout with no 31 GB archive, so the suite grades the tool's arithmetic
against synthetic series and the report against the committed records -- never
against `Datasets/`. Same separation `conformance/` already holds between
`run-e1.sh` and `analyse-e1.py`, one step further: here the recorder's input is
not in the repository at all. The report-to-record check is what makes that
affordable. It is structural rather than a reading exercise: every backticked
numeric token in the report is attributed to a trace, by the `**Trace key:**`
line that opens its section or by the trace key in its own table row, and must
appear as a number in that trace's record. A separate case asserts that *every*
token is attributed, so the weaker fallback -- checking against the union of all
records -- is never the thing doing the work.

**Three independent cross-checks, because a measurement tool should not be its
own only witness.** Re-aggregating each dense 1 s series to 60 s is compared
against the committed 60 s file, which `extract_series.py` wrote independently
from the same decoded records. Nineteen figures the two dataset documents state
about these inputs are recomputed. And the four pilot findings are checked at
their own precision. Together they caught one real documentation error
(1,302 services against 1,303 measured) and two unreproducible pilot figures,
which is what cross-checks are for.

## Verification

**Commands, as run on 2026-12-20:**
- `cd Benchmark && make verify` -- green end to end in 14.4 s, both profiles
  suites reported (`Ran 36 tests ... OK` for `test_profiles.py`, `Ran 78 tests
  ... OK` for `test_characterize.py`). No archive, derived series or trace data
  is read; the two dataset documents are, as `test_profiles.py:40-41` already
  did.
- `cd Benchmark && python3 -I profiles/characterize.py --out /tmp/.../repro
  --report /tmp/.../repro.md` then `diff -r profiles/characterization /tmp/.../repro`
  and `diff profiles/CHARACTERIZATION.md /tmp/.../repro.md` -- no difference.
  Run twice against the committed output; the records and the report are a
  function of the input alone. (`git diff --stat profiles/characterization`
  after an in-place run is the same check and is what `README.md` tells a
  reader to use.)
- `cd Benchmark/profiles && python3 test_characterize.py` -- 78 tests OK, the
  same result as through the target, so the target adds no setup the suite
  depends on.
- `env -i PATH=<a directory with sh, bash, make, command, echo, cd, grep, env
  and no python3> make check-profiles` -- prints
  `check-profiles: python3 not found, SKIPPED (the profiles invariants and the
  characterization tool are unverified in this run)` and exits 0. Both suites
  skip together; the guard is still joined to its run with `; \`.
- `grep -rniE 'autoscal|auto-scal|\bscaler\b|\bHPA\b|KEDA|horizontal pod|cluster autoscaler|scaling polic|\bDRAKE\b' Benchmark/profiles/ Datasets/*.md --exclude=test_profiles.py --exclude=test_characterize.py`
  -- no hits. The two suites are excluded because they must contain every
  forbidden term in order to check for it; the spec's original form of this
  command could not have passed.
- `sed -n '/^# Public workload trace archives/,$p' .gitignore | grep -niE '...'`
  -- no hits in the `Datasets/` comment block, which is the scope
  `test_profiles.py` now holds it to.
- `diff <(grep -v '^#' .gitignore.before) <(grep -v '^#' .gitignore)` -- no
  difference: only comment lines changed, no rule did.
- `git check-ignore -q --no-index -- <each of the 18 paths in README.md's
  audit-path table>` -- all 18 return 1 (not ignored), unchanged, which is the
  rule-equivalence the acceptance criterion asks for. The byte total in
  `README.md` was updated from 461,770 to 464,798 in the same change, because
  the two dataset documents are themselves declared audit path and
  `test_profiles.py` recomputes the figure.
- `git grep -niE 'story 9\.2|trace characterization|whoever implements'` --
  three live forward-pointing markers found and resolved in this change
  (`profiles/README.md`'s "belongs to the trace characterization story", and
  two `test_profiles.py` comments written as predictions about this story).
  `cmd/catalog/main.go:279`'s "whoever implements Story 2.2" marker is the
  fourth and is left: it belongs to a Go package this story's Never-list
  forbids touching, and the epic-7 retrospective already tracks it.

**Re-run after the blind-hunter patches, same day:**
- `cd Benchmark && make verify` -- green, 14 s, suites now 16 / 63 / 59 / 36 /
  58 / 36 / 84.
- Reproducibility re-checked against a third scratch run after every patch --
  records and report still byte-identical.
- `check-profiles` teeth: a deliberate failure inserted into
  `test_profiles.py` **before** its `unittest.main()` call gives
  `Ran 37 ... FAILED (failures=1)` followed by `Ran 84 ... OK`, and the target
  exits 2 -- both suites run and either one fails the gate. The first attempt
  appended the case after `unittest.main()`, where it never registers; that run
  reported exit 0 and is not evidence of anything.
- `test_every_claimed_figure_is_actually_stated_in_a_dataset_document` passes
  over all nineteen-plus-ten claims, so every figure the table grades is still
  a figure one of the two documents states.

**Manual checks:**
- All four pilot findings read against `SPEC.md` `Assumptions`: each appears in
  the report with its claimed figure, its measured figure and a
  reproduced-or-contradicted verdict. Two reproduce (Wikipedia 1.6, ClarkNet
  2.8/45), two are contradicted (37 days measured as 40; relative-change p90
  and p99). None is absent, and `test_characterize.py` asserts that.
- Each contradiction read against AD-27: the report quotes the survey clause
  verbatim as the authority it acts under and never claims to override the
  decision. The three contradictions and the one open item are separated by a
  `kind` column rather than all being called contradictions, because ClarkNet's
  is an unresolved question and not a disagreement with the text.
