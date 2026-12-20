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

The measured characterization of the held traces is here: `characterize.py`,
one committed record per trace under `characterization/`, and the generated
report `CHARACTERIZATION.md`. Every trace now carries a terminal role, so the
recorded-disagreements table below is empty.

The schema, the criteria file, the window and shape tools, the split and the
compiler arrive in the stories that follow, and each lands under the gate this
README is graded by. What is already binding is everything in this file: the
role vocabulary, the audit path, and the measurement conventions below.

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

The declared audit path totals **464,798 bytes** across the files listed above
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
result and lives in `CHARACTERIZATION.md`, where each trace's role sits beside
the measurement that assigns it and the record field that measurement came
from. A trace whose role the two documents state differently is written down as
an open item; it is not silently reconciled by editing whichever document was
opened first.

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
reconciliation that opened a row; they are the history of a question, not
current state.

| Trace key | `PROVENANCE.md` claimed, pre-reconciliation | `raw_data_dictionary.md` claimed, pre-reconciliation | Resolved by |
|---|---|---|---|

**The table is empty, and that is the current state.** The one row it carried
was `alibaba-microservices-v2021`, which both documents recorded as `disputed`
while neither resolved it. The trace characterization measured the aggregate
and assigned the role from that measurement, both documents now state it, and
the row was removed in the same change — which is what the stale-row rule above
requires. The measurement and the role sentence are in `CHARACTERIZATION.md`.

## Files

| File | What it does |
|---|---|
| `README.md` | this contract |
| `characterize.py` | measures every decodable trace under `Datasets/` and generates the report from the records. Reads no cluster, judges no consumer, admits nothing. Not run by `make verify`: the gate must stay runnable on a checkout with no archive |
| `characterization/<trace-key>.json` | one committed record per trace — the only thing a figure quoted from this component may be traced to. An undecoded trace is a record with a reason, never a blank |
| `CHARACTERIZATION.md` | the generated report. Regenerate it; never edit it |
| `test_profiles.py` | the hygiene half of `check-profiles` — roles, the audit path, and the benchmark-facing wording rule |
| `vocabulary.py` | declares the family vocabulary and derives the split axis from the committed records, then registers both under one content hash. **Is** run by `make verify`, unlike `characterize.py`: its input is the records, not the archive |
| `vocabulary.json` | the registered artifact — both declarations, one hash. The file a later tool reads |
| `VOCABULARY.md` | the generated document. Regenerate it; never edit it |
| `criteria.py` | declares AD-27's four window criteria, both traffic floors, the trackability floor and the set-level diversity score, resolving each threshold against the committed records or declaring it provisional. **Is** run by `make verify`, for the same reason `vocabulary.py` is |
| `criteria.json` | the registered artifact — criteria and score, one hash. The file Story 9.6 reads |
| `CRITERIA.md` | the generated document. Regenerate it; never edit it |
| `test_criteria.py` | grades the criteria: the threshold model, state precedence, non-substitution, evidence separation, that every score term's field resolves, and that set-level selection reaches a window a per-window ranking would miss |
| `test_characterize.py` | the measurement half of `check-profiles` — the tool's arithmetic against hand-computed answers, every refusal, and the report-to-record traceability check |
| `test_vocabulary.py` | the declaration half of `check-profiles` — the ten family names, every declared field resolving in a record, the axis derivation against synthetic records, the content hash, and the no-threshold check |

Run from `Benchmark/` as `make check-profiles`, which runs all four suites
and fails if any of them failed, rather than stopping at the first. It
prints a notice and exits 0 when `python3` is absent, in the same wording the
four sibling targets use. All five skip for real; the four siblings printed the
notice and then failed with error 127 until that was fixed on 2026-12-20. See
the comment above the targets in `../Makefile`.

To regenerate the characterization, from `Benchmark/`:

```
python3 -I profiles/characterize.py
```

It does not read the 31 GB. It opens six paths — the two committed dense 1 s
series, the Wikipedia hourly series, WorldCup's provider readme, the Azure
`.tar.xz` (streamed, never extracted) and the Alibaba aggregate — and writes
nothing but the records and the report. Both are a function of the input alone,
so a second run over the same archive reproduces them byte for byte; `git diff`
after a run is the check. No timing is quoted here on purpose: `make verify`
never runs this tool, so a duration stated here is a figure the gate cannot
falsify.

## Declared family vocabulary and split axis

`vocabulary.json` is the second declaration this component carries, after the
role vocabulary above. It holds two halves under **one** content hash, because
a consumer that reads the vocabulary must know which version of the axis it was
fixed against:

- **The ten families** — `static`, `step-up`, `step-down`, `ramp`, `burst`,
  `periodic`, `fluctuation`, `idle-to-active`, `saturation`, `mixed-real` —
  each naming the behaviour it is scored on, **the committed record field that
  behaviour is read from**, and the behaviour that would make it degenerate.
  Naming a field is what lets a later criterion attach a threshold to something
  that demonstrably exists; a family whose behaviour has no field yet is a
  declared gap carrying what would have to exist, never prose alone. Two are
  gaps today: `saturation` needs a measured capacity ceiling, and `mixed-real`
  needs segment labels a later story produces.
- **The split axis** — which unit each source's windows are drawn on, with a
  guard band of at least one diurnal period expressed in units of that axis.
  The axis exists to make an overlapping pair of windows *unproducible* rather
  than detectable: two windows that share source data are different files with
  honest hashes, so no content hash reveals the overlap.

**The declaration sets no threshold.** It says which measurement a behaviour is
read from, never what that measurement must clear. A numeric bound written into
it fails `check-profiles`, with the named exceptions of counts the records
already measured and the guard-band rule's own arithmetic.

**An entity axis does not provide temporal disjointness.** Where a source's
span is shorter than two guard bands, no temporal axis is possible at all and
the axis is the entity; two windows then share that source's wall-clock
interval and are disjoint on the entity axis and on no other. The artifact
says so in those words for every such source, so a later story records a stated
limitation instead of assuming a property that does not hold.

Regenerate with `python3 -I profiles/vocabulary.py` from `Benchmark/`, or check
without writing with `--check`. Unlike `characterize.py` this reads only the
committed records, so `make verify` runs it.

## Window admission criteria and the diversity score

`criteria.py` declares the criteria a real-trace window must satisfy and how an
admitted set is chosen, registering `criteria.json` and a generated
`CRITERIA.md` under one content hash. Three layers, separate because they fail
for different reasons: **validity** (well-formed measurement, never
provisional), **admission** (per family, two-sided, the only provisional
layer), **ranking** (set-level, never a gate).

A threshold is **resolved** — read from a field of a committed record that
exists — or **provisional**: it names the record, field and statistic it awaits
and carries no value. There is no default. A criterion resting on a provisional
threshold is `UNDECIDABLE`, and a family with any such criterion reaches
provisional admission only, which Story 9.8's freeze refuses. **Final admission
is therefore impossible until the capacity ladder and a delay percentile
exist** — structurally, not by anyone's discipline.

Read before quoting anything from it: today only the source-relative traffic
floor resolves, it resolves **per bucket width**, and it may not be applied
across widths — ClarkNet's p05 is 0 at 1 s and 54 at 60 s, so the floor gates
at the coarser width and not the finer one. It does not resolve at all for the
two undecoded traces. The generator-capacity criterion resolves in one direction
only — a lower bound can admit a peak but never refuse one — and generator
evidence is never a statement about what one pod of the application serves.
Admission states are ordered `INVALID > REFUSED > UNDECIDABLE > ADMITTED`, so a
window failing on measured evidence is not held open pending a record that
cannot change the failure.

## Measurement conventions

`CHARACTERIZATION.md` cites this section, and every record repeats the
convention it used beside the figures that used it, so a figure read out of one
record carries its own definition.

- **Percentiles are exact, by the nearest-rank rule.** The reported value for
  `q` is the bucket value at rank `ceil(q/100 * n)` of the `n` buckets sorted
  ascending, taken from a count histogram keyed by the exact bucket value.
  Nothing is sampled and nothing is interpolated — a dense series of millions
  of buckets holds only a few thousand distinct counts, so the histogram
  summarises it losslessly and a full pass takes seconds. A percentile is
  therefore always a value the series actually holds.
- **Re-aggregation sums; it never averages.** A coarser bucket is the sum of
  the finer ones it contains, aligned on absolute bucket boundaries so two cuts
  at the same width line up. A bucket that is not a whole multiple of the
  native one is refused, and a bucket *finer* than the native one is refused
  outright rather than interpolated.
- **A transition out of an empty bucket is excluded from the relative-change
  distribution, and counted.** `x/0` is undefined, not infinite: excluding it
  silently would understate a mostly-idle series' volatility, and calling it
  infinite would make the upper percentiles meaningless. Both the distribution
  and the excluded count are reported, so a figure from one series is only
  comparable to a figure from another that states the same convention.
- **Run lengths are reported above the series' own percentiles**, all three of
  them, so no threshold enters from outside the series. They are descriptive:
  they are not an excursion criterion and carry no admission meaning.
- **Periodicity is tested at named calendar lags only** — hourly, daily,
  weekly — and only where the lag is a whole multiple of the bucket width and
  fits in half the series. No spectral analysis is performed, so the strongest
  reported period is the strongest of those tested and not the strongest that
  exists.
- **A missing observation is never an observed zero, anywhere in this
  component.** The two are different facts and no tool here may convert one
  into the other. A bucket an entity does not report in, a day the trace
  reaches for only part of, a gap in a series documented as dense — each is
  *absence of measurement*; a bucket the trace covers and records no demand in
  is *measured zero demand*. Coverage is therefore labelled rather than filled:
  `read_dense_csv` refuses a gap outright instead of reading it as a zero, a
  partly covered day is measured over the buckets it covers and carries the
  count, and a transition out of an empty bucket is excluded from the
  relative-change distribution *and counted*. The one place a zero is written
  for an absence is a day the provider itself states holds no records, where
  the absence is the provider's measurement and the row says so.

  **This binds every story downstream of the characterization**, not just the
  report. A window cut for a scenario file must not include unobserved buckets
  as zero demand — that manufactures idle periods the trace never showed — and
  a generated shape must not be fitted to a statistic computed over filled
  buckets. Where a window would span a coverage gap, the gap is a reason to
  refuse or to cut elsewhere, never something to interpolate across. Each
  record states its own coverage so a later tool can check this rather than
  assume it.
- **Three replica counts stay distinct**, as above: a trace that carries one
  carries the *observed* count, which is context and a plausibility check only.
