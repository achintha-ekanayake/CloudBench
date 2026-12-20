# Declared load profiles

A library of **declared load** the Reference Benchmark can carry, so that two
consumers of the benchmark are offered the same demand over time, byte for
byte, and a third party can check that they were.

The benchmark can already declare a load profile (`cmd/profile-runner`), but it
ships no profiles to declare, so every study writes its own rate ladder inline.
A ladder written in a shell script cannot be hashed, split, cited, or replayed
identically by a second consumer. This component supplies the missing layer: a
measured characterization of the held public workload traces, a declared family
vocabulary, per-family window-admission criteria, a versioned **scenario file**
schema, the tools that cut real-trace windows and generate synthetic shapes
fitted to the measurements, and a compiler down to the profile format the
runner already accepts.

The component is a sibling of `calibration/`, `probe/`, `trace-replay/` and
`conformance/`, and follows their shape: a README that states the contract,
Python tools with no third-party runtime dependency, and a `test_*.py` suite
wired into `make verify` — here as `make check-profiles`.

## Read this before quoting anything from this component

Three rules, and they are the reason the suite exists.

1. **Every number names its source.** A threshold, parameter range or scaling
   factor carries the measurement or calibration record it came from. A tool
   that reads one with no source **refuses**; it does not warn and carry on.
   Same rule `calibration/` and `probe/` already hold.
2. **A scenario file's own statistics are the only ones quotable about it.**
   They are computed once, by the builder, and recorded in the file. A consumer
   that re-derives them has computed something else and may not report it as
   the scenario's.
3. **The source archives are not in this repository.** `Datasets/` is an audit
   path, not an input: see below. Any figure traced back to a trace must be
   traceable to a committed artifact first.

## Status

Skeleton. Only this README, `test_profiles.py` and the `check-profiles` target
exist today. The schema, the tools and the scenario files arrive in the stories
that follow, and each lands under the gate this README is graded by. What is
already binding is everything in this file: the role vocabulary, the recorded
disagreements, and the audit path.

## What a scenario file is

A scenario file is a **committed, self-contained, versioned description of one
demand series over time**, plus the provenance needed to re-cut it from a
re-retrieved source archive, plus the statistics that describe its own shape.
It is not a profile: the profile the runner consumes is *generated* from a
scenario file and never authored, so a change to the runner's profile schema
cannot invalidate a frozen scenario.

Demand is carried in **replica-capacity units** — one unit is one pod's
measured *sustainable* capacity under the declared SLO, never its maximum
achievable throughput. Not absolute requests per second, and never min-max
normalised to `[0, 1]`: normalisation would make a scenario's band structure
depend on that window's own extremes, so two scenarios would not be comparable.
Absolute request rates are derived once, at compile time, from a named
calibration record.

Three replica counts stay distinct by name throughout this component, and a
document that blurs them is wrong:

| Name | Meaning |
|---|---|
| *observed* | the count a production system ran. Context and a plausibility check only — one held trace carries it, and it reflects that platform's own policy, not a correct answer |
| *required* | the count derived from demand against the calibrated capacity table. The only reference |
| *actual* | the count a consumer of the benchmark commands during a run |

## What may and may not be quoted

**May be quoted**, because the scenario file carries it: band occupancy
including the saturated fraction, the longest static run as a fraction of the
scenario, the per-bucket segment label in the vocabulary
`trackable` / `untrackable` / `saturated` (where `saturated` takes
precedence), the behaviour label, the schema version, the observation interval,
and the content hash.

**May not be quoted:** anything re-derived by a consumer rather than read from
the file; any statistic from a scenario marked *provisional*, which is a marked
state and not a nearly-finished one; any figure from a set that has not been
frozen; and any comparison across scenarios whose observation intervals differ,
which the tools refuse to pool.

## Refusals

A refusal is an exit with a message, never a warning. The tools in this
component will refuse:

- a threshold, range or factor with no named measurement or calibration record;
- an unknown schema version — it is refused, not best-effort parsed;
- a scenario whose series cannot be reconstructed from its own provenance block
  plus the named source, so self-containment is validated rather than asserted;
- a source series coarser than the declared observation interval, unless an
  interpolation limit is declared in the file;
- a measurement-carrying stage paced below the floors `trace-replay/` already
  pins — the per-request interval, the 100 ms wake period, and the two
  composed. A stage explicitly labelled as a control stage may sit below a
  floor;
- a plateau shorter than the named delay percentile, except in a scenario
  explicitly labelled a sub-delay fluctuation test;
- freezing any set that still contains a scenario marked *provisional*;
- pooling arms, windows or scenarios that are not comparable;
- a role, in either dataset document, that is not in the vocabulary declared
  below.

## The source archives are an audit path, not an input

The 31 GB of retrieved public workload traces under `Datasets/` is **not** in
version control, and neither are the large derived demand series: scenario
files are committed and self-contained and carry what is needed to re-cut them.
Several of the licences make that the right outcome anyway. `PROVENANCE.md`
(source URLs, licences, attribution and notification duties) and
`raw_data_dictionary.md` (field layouts) stay in git, because an ignored
archive with neither is unreproducible and its licence duties go unrecorded.

The data is ignored; the audit path is not. These files are the evidence behind
the retrieval and integrity claims those two documents make, and
`check-profiles` fails if any of them becomes ignored again.

| Path | What it is evidence of |
|---|---|
| `Datasets/PROVENANCE.md` | source URLs, licences, attribution and notification duties |
| `Datasets/raw_data_dictionary.md` | field layouts, as inspected on the retrieved files |
| `Datasets/scripts/extract_series.py` | how the derived demand series are regenerated |
| `Datasets/Alibaba-microservices-v2021/scripts/msrtqps_urls.txt` | the exact objects fetched |
| `Datasets/Alibaba-microservices-v2021/scripts/fetch_parallel.sh` | how they were fetched |
| `Datasets/Alibaba-microservices-v2021/scripts/aggregate_msrtqps.sh` | how the aggregate was produced |
| `Datasets/Alibaba-microservices-v2021/scripts/run_all.sh` | the order the two were run in |
| `Datasets/WorldCup/urls.txt` | the 249 source URLs |
| `Datasets/WorldCup/_all_files.txt` | the provider's file list the URLs were built from |
| `Datasets/WorldCup/_integrity_failures.txt` | empty, and that is the claim: no file failed |
| `Datasets/WorldCup/_still_missing.txt` | a dated, superseded snapshot of what was outstanding mid-run |
| `Datasets/WorldCup/worldcup-readme.txt` | the provider's day-to-date mapping |
| `Datasets/Bitbrains/_download.log` | both archives retrieved at their stated byte counts |
| `Datasets/Bitbrains/_integrity_failures.txt` | empty, and that is the claim |
| `Datasets/GoogleBorg/_download.log` | the retrieval of both releases |
| `Datasets/GoogleBorg/clusterdata-2011-2/_verify.txt` | the 503 `OK` lines behind "503 of the 506 retrieved files SHA-256 verified" |
| `Datasets/GoogleBorg/clusterdata-2011-2/_expected.sha256` | the 503 digests `_verify.txt` was produced against |
| `Datasets/GoogleBorg/clusterdata-2011-2/SHA256SUM` | the provider's manifest (2004 entries) `_expected.sha256` was cut from |

The declared audit path totals **461,770 bytes** across the files listed above
(of which the 11 added when this table was created are 415,275 bytes).
`check-profiles` recomputes that total and fails if this figure drifts, so a
later story that adds evidence has to update it here. None of these files
carries an absolute path, a username or an address. `Datasets/WorldCup/_download.log` is deliberately *not* here and
stays ignored: 198 of its 273 lines carry absolute paths from the retrieval
machine. Its one load-bearing line is quoted in `PROVENANCE.md` instead.

**Known residual, deliberately not normalised.** Every timestamp in the two
committed retrieval logs carries the `+05:30` UTC offset, which narrows the
retrieval machine's locality. It is left as the run produced it: these files are
evidence, and rewriting a timestamp would commit a document no run produced. If
an anonymisation policy requires it, the honest form is a scrubbed copy beside a
stated transform, not an edit in place. Recorded in `deferred-work.md`.

## Declared role vocabulary

This is the **only** declaration of the role vocabulary. `Datasets/PROVENANCE.md`
and `Datasets/raw_data_dictionary.md` both cite this section, and both are
checked against it. A role outside this table fails `check-profiles`, naming the
role and the document it was found in.

| Role | Meaning |
|---|---|
| `selected — real-trace window candidate` | the trace is a candidate source for real-trace windows |
| `context only` | the trace informs the characterization but no window is cut from it |
| `disputed` | the two dataset documents do not agree, and the role is assigned later from measurement. Every disputed trace is a row in the table below |

Roles are **recorded here, never assigned here.** Assignment is a measurement
result and belongs to the trace characterization story. A trace whose role the
two documents state differently is written down as an open item; it is not
silently reconciled by editing whichever document was opened first.

## Recorded disagreements

Both dataset documents tag every entry with a **trace key**, which is what makes
them comparable entry by entry; several `raw_data_dictionary.md` entries may
share one key where a trace was retrieved as more than one release.

A trace is listed here when, and only when, the two documents do not agree on
its role — because both record it as `disputed`, or because one of them records
no role for it at all. The table is checked in both directions: a trace the
documents do not agree on and that is missing here fails, and a row whose
documents have since come to agree fails as stale and must be removed. A trace
recorded `disputed` in one document and something else in the other fails too:
a dispute is spelled `disputed` in both documents, or in neither.

The two claim columns record what each document said **before** the
reconciliation that opened the row (both now read `disputed`); they are the
history of the question, not current state.

| Trace key | `PROVENANCE.md` claimed, pre-reconciliation | `raw_data_dictionary.md` claimed, pre-reconciliation | Resolved by |
|---|---|---|---|
| `alibaba-microservices-v2021` | a retrieval state and no role at all | `context only` | Story 9.2, trace characterization, from measurement |

The evidence that makes this a real question rather than an oversight is in
`PROVENANCE.md`'s own description of `aggregated/msrtqps_by_service.csv`: its
`instance_count` column is the replica count the production platform held,
sampled every 60 s, which is a per-service demand series with a companion
capacity series rather than background context. Neither document resolves it.

## Files

| File | What it does |
|---|---|
| `README.md` | this contract |
| `test_profiles.py` | the `check-profiles` suite — stdlib `unittest`, run from `Benchmark/` as `make check-profiles` |

`make check-profiles` prints a notice and exits 0 when `python3` is absent, in
the same wording the four sibling targets use. All five skip for real; the four
siblings printed the notice and then failed with error 127 until that was fixed
on 2026-12-20. See the comment above the targets in `../Makefile`.
