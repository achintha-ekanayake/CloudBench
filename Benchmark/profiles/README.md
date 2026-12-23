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

The schema, the criteria file, the window extraction, the **synthetic shape
generator**, the **scenario-to-profile compiler**, the **split assignment** and
the **family classification boundaries** have landed. What is already binding
is everything in this file: the role vocabulary, the audit path, and the
measurement conventions below.

**No set is frozen, and none can be.** The split's rules, its assignment and
its freeze all ship and are exercised, and the freeze refuses every scenario
that exists: a scenario's provisionality is derived from its own content, the
discriminability block is mandatory, and the two records it rests on do not
exist yet. There is no corpus directory at all, because no scenario file is
writable by anyone until a measured replica-capacity table lands. Both facts
are results of the declarations, not gaps in the tooling.

**CAP-6 is held incomplete on three conditions, and `SPLIT.md` lists all three
with what each awaits.** Two of them were measured rather than inherited: a
merely-similar pair cannot be judged, because the near-duplicate threshold is
provisional; and statistic disjointness cannot be *checked* for `worldcup98` at
all, because the barred-unit list and a scenario's unit index are in two
different numberings of the same `day` axis. The third is the structural one —
no non-provisional scenario is writable. None of the three is closable here,
each names its owner, and each says how its resolution becomes observable in
the suite. Reading "the freeze is implemented" as "CAP-6 is done" is the one
misreading the conditions exist to prevent.

**No family boundary resolves, and none of the ten families is classifiable.**
`classification.py` declares all ten as clause sets, ships and exercises the
fitting and stability machinery, and resolves nothing: eight families carry a
clause awaiting the capacity ladder or the actuation-delay distribution, three
carry one no committed field can express at all, two are the vocabulary's
declared gaps, and the two sub-clauses that reduce to neither record were
fitted by a derived cut and neither was adopted — one declined by a guard at
both widths, one computed and held provisional on its own leave-one-out
result. A family is counted once per reason it carries, so those figures
overlap; the artifact derives them from its own clause blocks rather than
stating them, and `CLASSIFICATION.md` renders the breakdown. Read the section
below before quoting any figure from it; `classify` returns `undecidable` for
every measured window the census committed.

**Where a scenario's upstream hashes live, and why it changed.** As of 2026-12-23 (Story 9.15) `registration` holds **every** upstream-artifact hash a scenario records — the schema's, the characterization record's and the vocabulary's — and `provenance` holds facts about the window itself. The two record hashes used to sit in `provenance`, *inside* the hashed body, so re-measuring one characterization statistic or declaring one vocabulary field invalidated all 49 vectors' own content hashes and forced a **hand** rebuild, because `--stamp` refuses to bless a file whose stated hash no longer matches its body. Story 9.5 had already designed that away for the schema hash and the asymmetry for these two was undeclared anywhere. A scenario's content hash is now a function of the scenario's own content, and no upstream revision rewrites it. A file still carrying either hash under `provenance` is refused `upstream_hash_in_the_old_location` — an error and not a fallback, since a value sitting where nothing reads it looks checked and is not, which is the exact failure the relocation exists to prevent for the next revision. The golden set is **50** vectors plus the hand-written manifest: the relocation added one, for that refusal.

**Every open boundary is placed with an owner.**
`classification.json`'s `who_owes_what_is_missing` block places each gap, and
the build refuses one it does not place — a clause awaiting a record no
registry names, *and* a registry entry no clause awaits, so the assignment
cannot go stale in either direction. The capacity ladder is Story 10.8 of
`spec-calibration-records` and the per-condition delay distribution is Story
10.9; neither is this epic's to measure. The signed change statistic the three
direction clauses need is **Story 9.15**, scheduled 2026-12-23 and running
**before** Stories 9.14 and 9.11 despite its higher number, because it blocks
both: it is a hard precondition for emitting a `behaviour_label` or arguing
discriminability, since while `|relative change|` is unsigned `step-up`'s
clause set is a strict subset of `step-down`'s. It is its own story rather
than a task inside either because closing it is a two-artifact migration
across `characterize.py` and `vocabulary.py`, and the vocabulary half
re-stamps all 49 golden vectors — a cascade the still-open ledger entries for
`vocabulary.py`'s in-body sentence, `criteria.py`'s "change points" term and
`mixed-real` all share, and which should be paid once.

The generator is `generate.py`, with one committed fit record per shape under
`fits/` and the generated report `FITS.md`. Every parameter range it carries
names the committed statistic it was fitted to, the bucket width it was
measured at and the measurement convention it was measured under; a parameter
with no source statistic carries no value and generation under it refuses. Two
of the ten declared families -- `saturation` and `mixed-real` -- are exactly
that case, which is why eight of the ten are generatable. Read `FITS.md` before
quoting any fitted range: the fit is confined to a declared **tuning-only
sub-range** of one trace's axis, the units it read are permanently barred from
the held-out set, and three rules it states bind whichever story assigns the
sets.

**No scenario file is writable yet -- generated or real -- and that is a
calibration dependency rather than a missing tool.** A scenario must carry a band table, the band edges are
rows of a measured per-replica capacity table, and that table has not been
measured — so the schema refuses a table claiming it, and refuses a *fixture*
table anywhere outside `golden/`. The extraction therefore commits one
**candidate record** per selected trace under `extraction/`, with the measured
block, the normalised diversity coordinates and the per-criterion result of
every candidate window, and it demonstrates that refusal against the shipped
validator rather than asserting it. Turning those candidate records into
validated scenario files is **Story 9.14**, which supplies the real capacity
table and re-runs the extraction's own anchoring and annotation function; it
writes no new arithmetic. The generator reaches the same wall from the other
side: it assembles a synthetic scenario parameterized on (capacity table,
maximum replicas), offers it to the shipped validator and publishes the keys it
comes back with verbatim in `FITS.md`. Expect the pool to *move* rather than merely
materialise, because a corrected table shifts band edges and everything derived
from them.

## What a scenario file is

A scenario file is a **committed, self-contained, versioned description of one
demand series over time**, plus the raw source counts of its own window, plus
the provenance needed to re-cut it from a re-retrieved source archive, plus the
statistics that describe its own shape. It is not a profile: the profile the
runner consumes is *generated* from a scenario file and never authored, so a
change to the runner's profile schema cannot invalidate a frozen scenario.

`scenario-schema.json` and the generated `SCHEMA.md` are the declaration, and
`scenario_schema.py` is both the validator a later tool imports and a CLI.
**Self-containment is recomputed, not re-read:** a scenario carries the raw
counts at its source's native bucket width alongside the derived
capacity-unit series, and the validator rebuilds the committed series from them
— re-aggregate by summing, divide by the recorded anchor, compare — and refuses
any disagreement naming the first disagreeing bucket. That check runs inside
`make verify` on a checkout with no archive, which is the point: a validator
that could only check reconstruction with the 31 GB present would check nothing
in the gate. The archive supplies only the first link of the chain — that the
carried counts really are the source's — and `--audit` is the only path that
may read it. **`--audit` is real as of Story 9.6:** it validates the file,
resolves the source paths the record names and refuses with
`audit_requires_the_archive` when they are absent, then re-cuts the window
through the extraction tool's own `extract.cut_window` and compares the result
against the carried raw counts, refusing
`audit_raw_counts_disagree_with_the_source` and naming the first disagreeing
bucket. One implementation of the window arithmetic serves both the extraction
and the audit, which is what keeps the audit a round-trip of the extraction
rather than a second reader. `make verify` never passes `--audit`, and the
suite holds that line two ways: the archive-absent route is asserted by
refusal key with the repository root redirected, and a case asserts that
neither audit test opens anything under `Datasets/`. `characterize.py` and
`extract.py` are the tools that read the archive, and neither is in the gate.

Demand is carried in **replica-capacity units** — one unit is one pod's
measured *sustainable* capacity under the declared SLO, never its maximum
achievable throughput. Not absolute requests per second, and never min-max
normalised to `[0, 1]`: normalisation would make a scenario's band structure
depend on that window's own extremes, so two scenarios would not be comparable.
Absolute request rates are derived once, at compile time, from the scenario's
own `anchoring` block — the anchor that already carries the measured capacity
table's contribution, which is what makes compilation a function of the file
rather than of whichever table happens to be on disk.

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
- a scenario whose capacity-unit series does not recompute from the raw counts,
  re-aggregation factor and anchoring parameters the file itself carries, so
  self-containment is validated rather than asserted — and validated with no
  archive present;
- a required replica series that is not reproducible by lookup against the
  scenario's own band table, including the series a multiplication of units by
  a per-pod rate would have produced;
- a band table whose edges are all whole capacity units with no record saying
  the measurement found them so, and one whose edges are not integers at the
  series' own fixed-point scale;
- a scenario carrying a *fixture* capacity table outside the golden-vector
  directory, checked on the flag and on the path, and a table not flagged a
  fixture at all, which claims a measurement that does not exist;
- a scenario whose own fields require a record its dependency list does not
  name, or whose `provisional` flag disagrees with what those fields imply;
- a dependency offered a file path instead of a resolved record kind;
- a source series coarser than the declared observation interval, unless an
  interpolation limit is declared in the file;
- a measurement-carrying stage paced below the floors `trace-replay/` already
  pins — the per-request interval, the 100 ms wake period, and the two
  composed, the last reported only where neither of the first two fired. CAP-7
  also permits a stage *explicitly labelled* a control stage to sit below a
  floor; no such field is declared and no scenario carries one, so that clause
  has no input and the compiler's refusal is unconditional;
- a demand bucket carrying no demand at all, because the runner's own rule is
  `rate > 0` with no lower bound beneath it and it cannot express a quiet
  stage — reported upward as a finding about the runner rather than worked
  around here;
- a plateau shorter than the named delay percentile, except in a scenario
  explicitly labelled a sub-delay fluctuation test;
- freezing any set that still contains a scenario marked *provisional*;
- pooling arms, windows or scenarios that are not comparable;
- a role, in either dataset document, that is not in the vocabulary declared
  below;
- a window that reaches past either end of the series its source holds, or
  whose axis unit's own committed record shows an unobserved bucket — refused
  before any value of the window is read;
- a window whose span is not a whole number of the series' own buckets, or
  whose first bucket is not on one of their absolute boundaries;
- a minimum-traffic floor resolved at one bucket width applied against a window
  cut at another, which compares quantities a factor of the widths apart;
- two windows of one source falling in the same unit of its declared axis, or
  closer than the declared minimum number of guard bands, expressed in units of
  the axis itself;
- a window asked for at a bucket width finer than its source's native width —
  nothing here is interpolated, and a finer width would be invented demand;
- a window asked of a source whose committed role does not select it, or whose
  declared split axis is absent, or whose key resolves in no committed
  characterization record;
- a request to rank candidates while none of them is admitted;
- a scenario assembled without a capacity table, or anchored on a window whose
  own high percentile is zero;
- a generated scenario whose carried raw counts are not what its own `(seed,
  shape, parameters)` reproduce — the synthetic branch of the self-containment
  rule, checked in the gate with no archive — and, in both directions, a file
  declaring the generated kind with no `generation` block or carrying one
  without declaring the kind;
- a scenario declaring a window kind the validator does not know, which selects
  no self-containment branch and is refused rather than validated down the
  default one;
- a shape parameter range with no source statistic — the range carries no value
  and the generator names the field path rather than substituting a plausible
  one;
- a range fitted at a bucket width asked for at another it was not fitted
  at, for the same
  arithmetic reason a minimum-traffic floor may not cross widths;
- a fit asked for over an axis unit the declared tuning-only sub-range does not
  name, or over a partly covered unit;
- a level a generated shape *holds* landing exactly on a band edge, and a level
  in the unbounded top band, which has no distance to a nearer edge and so no
  jitter bound;
- a convention floor re-identified inside the tuning sub-range that disagrees
  with the whole-trace identification over the stated window — reported as a
  finding about the identification, never resolved by preferring one figure;
- a fitted range whose two endpoints the measurement orders the other way
  round, which is refused rather than silently swapped;
- a generated scenario offered to `--audit`, which re-cuts a window from the
  source archive: a generated shape was never cut from one, and its
  self-containment is checked by regeneration in the gate instead;
- a set of axis units that is not contiguous, because one window cannot span a
  gap and the fit cuts one;
- two scenarios of one source sharing an axis unit, or sitting closer than the
  declared guard band — the band is **strictly greater than** the declared
  minimum, so with two guard bands the first admissible pair is unit `i` and
  unit `i+3`, and two units two apart are refused;
- one set holding scenarios at two observation intervals, because a figure at
  one interval is not a figure at another and such a set cannot be summarised;
- a scenario offered to the held-out set that sits on an axis unit which
  supplied fitting data — read from the committed fit records' own barred list,
  never re-derived;
- a tuning set **widened** after the held-out set is allocated, and one
  **narrowed** below the units the committed fits read at any time, because a
  range fitted over those units is a measurement of them;
- an identical demand series in two sets, refused outright with no threshold
  consulted. A merely *similar* pair is reported `UNDECIDABLE`: the metric is
  declared and threshold-free, and its threshold is provisional;
- a provisional threshold that names the statistic it awaits but states no
  **relationship** between the metric and that statistic — such a row is
  unfinished rather than provisional;
- a comparison between an axis unit index and the barred list when the two are
  not in the same numbering, reported `UNDECIDABLE` rather than as a pass,
  because a comparison that cannot fire must never read as one;
- the held-out set reached without being named, and any set name outside the
  three the schema declares;
- a freeze over a scenario whose own content makes it provisional, and a freeze
  over a corpus that does not exist. An empty corpus is never an empty success.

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
| `scenario_schema.py` | declares the scenario file's shape, validates one, recomputes its series from the chain it carries, and derives whether it is provisional from its own content. Module API plus CLI (`--check`, `--validate`, `--stamp`, `--audit`). **Is** run by `make verify`, for the same reason the two above are |
| `scenario-schema.json` | the registered declaration — the schema and its document, one hash. The hash Stories that write or read a scenario record alongside the version |
| `SCHEMA.md` | the generated document. Regenerate it; never edit it |
| `golden/*.json` | the golden vectors: accepted scenarios and one file per refusal. Inputs, not expectations |
| `golden/expected.json` | the **hand-written** manifest: every vector's expected outcome with the arithmetic beside it. No tool in this repository writes it |
| `test_scenario_schema.py` | the schema half of `check-profiles` — the reconstruction arithmetic against hand-computed series, every refusal by key against the manifest, that the vector set discriminates a lookup from a multiplication, the omission attack, and independence from the runner |
| `extract.py` | cuts one candidate window per axis unit per width, measures it with the conventions above, classifies it against the declared vocabulary, judges it against the registered criteria, computes the declared diversity coordinates, enforces the axis rule on every pair it would emit (it emits none today, so the checker is exercised through `--pair` and the suite rather than by the census), and assembles one scenario document to show what the validator says about it. Module API plus CLI (`--check`, `--report`, `--trace`, `--assemble`, `--pair`). **Not** run by `make verify`: it reads `Datasets/`, the same split `characterize.py` set |
| `extraction/<trace-key>.json` | one committed candidate record per selected trace — the gate's input, so every check over the census runs with no archive |
| `EXTRACTION.md` | the generated census report. Regenerate it with `--report`; never edit it |
| `test_extract.py` | the extraction half of `check-profiles` — the cutter's arithmetic against hand-computed synthetic series, the axis checker's admitted and refused pairs including the entity case, every declared path resolving in a record *and* in a measured window block, that no path can yield a named family or substitute 0 for an absent run length, the floor's undecidability conditioned on the axis rather than switched off, the assembly's refusal keys read out of the committed records, and the report equal to what the tool re-renders |
| `generate.py` | the synthetic shape generator: declares the tuning-only sub-range before any range is computed, re-measures the statistics each range is bracketed by over it, re-identifies the convention floor inside it, declares its own LCG, draws held levels from band interiors, and assembles a synthetic scenario to show what the validator says about it. Module API plus CLI (`--check`, `--fit`, `--shape`, `--assemble`). **Not** run by `make verify`: `--fit` reads `Datasets/`, the same split `characterize.py` and `extract.py` set |
| `fits/<shape>.json` | one committed fit record per declared family — the range, the two statistics it is bracketed by, the trace, the width and the convention. The gate's input, so it runs with no archive |
| `FITS.md` | the generated fit report. Regenerate it with `--fit`; never edit it |
| `test_generate.py` | the generator half of `check-profiles` — the floored convention and the floor identification against hand-computed synthetic series, every declared statistic path resolving in a committed fit record, the floored block proved to be the one read, the LCG pinned against `trace-replay/gen-trace.py` by reading both files, band interiors and the jitter bound derived per band from a table with unequal bands, each shape's content property with the insufficient `the count changes at least once` claim named as the gap it closes, the synthetic self-containment branch in both directions and a perturbed bucket refused by index, and that the re-stamped golden cascade still refuses a falsified hash |
| `compile.py` | the scenario-to-profile compiler: validates through `scenario_schema`, derives each bucket's absolute rate from the scenario's own anchor in exact rational arithmetic, checks every stage against the three pacing floors it loads from `trace-replay/gen-trace.py`, and emits one `stages:` profile. A pure function of the file; refuses a measurement-carrying stage below any floor, and a zero-demand bucket. **Is** run by `make verify`: it reads no archive |
| `golden/expected-profile-<scenario>.yaml` | the **hand-written** expected profile for one accepted vector. Generated by nothing, for the same reason `golden/expected.json` is: byte-identity has to be pinned against an independent artifact |
| `test_compile.py` | the compiler half of `check-profiles` — the arithmetic against hand-computed rates and against the window's own raw counts, the formatting rule by the cases that discriminate it, every declared refusal key with none left unraised, the floor suppression asserted as which alternative wins, the two hedges asserted to be two, the floors proved to be *called* rather than restated, the hand-written profile byte for byte, and that the emitted key set is a subset of the runner's json tags |
| `split.py` | the split assignment: declares CAP-6's four disjointness rules, the near-duplicate rule and CAP-6's three open completion conditions, assigns scenarios to the three sets and freezes one by content hash. Imports the axis-pair checker, the barred-unit list and the provisionality derivation rather than restating any of them. Module API plus CLI (`--check`, `--assign`, `--freeze`, `--held-out`). `--assign` runs every rule over whatever corpus is on disk and reports without freezing; `--held-out` is required to reach the held-out set from either command. **Is** run by `make verify`: it reads no archive |
| `split.json` | the registered artifact — the rules, the similarity metric and the freeze declaration, one hash. The file Story 9.12's freeze reads |
| `SPLIT.md` | the generated document. Regenerate it; never edit it |
| `classification.py` | the family classification boundaries: declares all ten families as CLAUSE SETS rather than one number each, routes every clause to a record it awaits, a declared gap, an enforcement upstream or a fit, applies the derived cut to the two sub-clauses that reduce to neither record, publishes a leave-one-out result beside any cut the rule resolves, and classifies one measured window. Module API plus CLI (`--check`, `--classify`). **Is** run by `make verify`: it reads no archive |
| `classification.json` | the registered artifact — the ten clause sets, the cut rule and the fitted clauses, one hash. The file the admission layer dispatches on, once a clause resolves |
| `CLASSIFICATION.md` | the generated document. Regenerate it; never edit it |
| `test_classification.py` | the classification half of `check-profiles` — the cut rule against hand-computed distributions including the pair that discriminates a relative gap from an absolute one, both guards proved to bite and the extreme-index guard proved to admit a break one position inward, every published figure recomputed from the committed records by an independent walk, every declared path asserted to resolve in a characterization record **and** in a measured window block, `classify` graded on all 1,449 committed measured blocks plus the multi-match refusal, the unsourced-number check exercised in three directions, the census taxonomy read from the records with a disagreement refused, and every declared refusal key proved raised by some case |
| `test_split.py` | the split half of `check-profiles` — every declared refusal key with none left unraised, the first admissible separation pinned off the committed vectors, the guard band proved to be *called* rather than restated, statistic disjointness in **four** directions (enforced, the leak, the known numbering mismatch and an unreadable axis row, which must not be reported as the mismatch), the exact/near duplicate split with `scale` proved load-bearing and two empty series proved not duplicates, the `[0, 1]` bound proved against the pairs that broke it, the resolved near-duplicate branch including which side of the boundary refuses, the freeze's **success** path — its hash over the members' own content hashes, unchanged by file order and changed by a swapped member — the threshold exemption proved scoped to a path rather than a key name, and CAP-6's three completion conditions read out of the committed artifact and the rendered document |

Run from `Benchmark/` as `make check-profiles`, which runs all ten suites
and fails if any of them failed, rather than stopping at the first. It
prints a notice and exits 0 when `python3` is absent, in the same wording the
four sibling targets use. All five targets skip for real; four of them printed
the notice and then failed with error 127 until that was fixed on 2026-12-20.
See the comment above the targets in `../Makefile`.

To regenerate the fitted ranges, from `Benchmark/profiles/`:

```
python3 -I generate.py --fit worldcup98 60
```

It reads one path — WorldCup's committed dense 1 s series — cuts the declared
sub-range through the extraction tool's own cutter, and writes nothing but the
fit records and `FITS.md`. Like the characterization, both are a function of
the input alone, so `git diff` after a run is the check.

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

## The scenario file schema and the golden vectors

`scenario-schema.json` is the fourth declaration this component carries, after
the role vocabulary, the family vocabulary and the admission criteria. It fixes
the scenario file's shape **before** the four stories that write or read one
exist, so none of them invents its own and the first frozen hash does not pin
whichever shape landed first. Like the two declarations before it, the artifact
and its generated `SCHEMA.md` register under one content hash, and a scenario
records that hash as well as the schema version — so a scenario paired with a
later schema is detectable by anyone holding both files.

Three properties are worth knowing before reading a scenario:

- **Both series are fixed-point integers at a scale the file declares**
  (milli-units unless it says otherwise). The scale is a *representation*
  choice and the artifact says so in those words: it is three decimal places of
  notation, not a claim that demand is known to a thousandth of a replica's
  capacity. A non-integer value in either series is refused, not rounded.
- **Units to replicas is a lookup, not a multiplication.** The band edges are
  rows of the measured capacity table and are not the integers; the interval
  convention is `[lower, upper)`, so a demand value exactly on an edge takes the
  *higher* replica count, and a closed-upper reading of the same table answers
  one replica less. A table whose edges are all whole capacity units is refused
  unless its own record says the measurement found them so — which no record can
  say today, because the capacity table is another effort's work and does not
  exist.
- **Provisionality is derived from the file's content, never read from its own
  dependency list.** The validator works out which records the file's fields
  structurally require, resolves each by *kind* against a closed registry, and
  then checks the carried list and the `provisional` flag against that
  derivation. A file that simply omits a required record from its list is
  refused naming the field that required it. Because the discriminability block
  — segment labels, band occupancy, longest static run — is mandatory, and it
  requires both the capacity table and a delay percentile, **no non-provisional
  scenario can be written today, not even by omission.** Any later tool that
  reads the carried list to decide whether a scenario is final has reintroduced
  the hole this closes.

**A path that opens is not a record that resolves.** Records resolve by kind,
not by pointing at a file. `calibration/thresholds/*.yaml` exists and opens;
`criteria.json` already records that those are warmed-judgement baselines
measured at one offered rate and not a capacity ceiling, so offering one as the
capacity table is refused with that reason quoted back.

### The golden vectors

`golden/` holds the vectors and `golden/expected.json` holds their expected
outcomes. The manifest is **hand-written** and nothing in this repository
produces it: a manifest regenerated by the validator has exactly the shape of a
test that asserts self-consistency, and the point of a golden vector is that a
*second* implementation can be graded against it. Every expected derived
quantity carries the arithmetic it came from; the one value that is transcribed
rather than hand-computed is each accepted vector's SHA-256, and the manifest
says so and states the recipe instead.

Covering every refusal is not enough on its own. If every vector's demand sat
where a band lookup and a `ceil(units)` multiplication agree, both
implementations would pass the whole set and the check meant to prove a lookup
happened would be an existence test. So the vectors carry demand in the gap
between a band edge and the integer, demand exactly on an edge, and demand whose
anchoring quotient is inexact — and the manifest records what the wrong
implementation would have answered beside the right answer.

The capacity table inside the vectors is a **declared fixture**: invented
numbers, flagged `fixture: true` with a reason stating what they are not,
chosen so that a lookup and a multiplication disagree. A fixture is not a
record, so it resolves nothing and every accepted vector is itself provisional.
Its non-whole-unit edges appear in no benchmark-facing surface of this
component: `check-profiles` asserts that this README, `SCHEMA.md` and
`scenario-schema.json` carry none of them. That is the scope of the check, and
deliberately not wider — the story record that designed the fixture quotes the
edge list, as a planning artifact may.

Regenerate the declaration with `python3 -I profiles/scenario_schema.py` from
`Benchmark/`, or check without writing with `--check`. Validate a file with
`--validate <file>`. Revising the schema moves its hash, so every vector's
recorded schema hash has to move with it: `--stamp <file>` rewrites a scenario
file's own registration hashes in place, and the transcribed digests in
`expected.json` are then updated by hand in the same change. `--stamp` never
touches the manifest.

**This story commits no scenario file except the golden vectors.** The corpus is
a later story's output.

## The compiler, and the floors it refuses to cross

`compile.py` turns one validated scenario file into one `stages:` profile the
runner already accepts, unchanged. It is the only place the two
representations meet, and it is a **pure function of the scenario file**: one
stage per demand bucket, each held for the observation interval, in series
order, with

```
rate[i] = demand.values[i] * numerator / (demand.scale * denominator * target_bucket_seconds)
```

computed in exact integer/rational arithmetic and formatted only at the end.
The numerator and denominator are the scenario's own
`anchoring.source_counts_per_capacity_unit`, so the capacity table's
contribution is already inside the file and compiling the same bytes twice —
under any filename, in any directory — produces the same profile.

**The compiled profile is generated output. Never hand-edit one, and never
hand-author one.** It carries the scenario's id and content hash in its header,
not its path, so a reader can tell which scenario produced it and `compile.py`
can reproduce it. `golden/expected-profile-worldcup98-day10360.yaml` is the one
exception to "generated": it is **hand-written**, committed, and produced by no
tool, for the same reason `golden/expected.json` is — byte-identity pinned
against a second call to the same code is not pinned at all.

That file nonetheless **opens with the generated banner, and must**: the banner
is part of the bytes being pinned, so a copy without it would pin nothing. Read
the banner there as a statement about profiles in general, not about that
file — it is the one copy in the repository that the banner does not govern.
Maintain it **by hand**; regenerating it with `compile.py` would replace the
independent artifact with the compiler's own output and destroy the pin.

**No suite can catch that after the fact**, and it is worth being exact about
why: `test_the_compiled_profile_equals_the_hand_written_one` compares the
committed file against compiled output, so a regenerated file matches *by
construction* and the case passes while pinning nothing. What protects the pin
is therefore prevention, not detection — `compile.py` **refuses** to write over
an existing output file (`the_output_file_already_exists`), so regenerating
this one takes a deliberate deletion first, and any commit that changes both
`compile.py` and this file is a commit to read closely.

**The decimal rule is declared, because byte-identity depends on it.** The rate
is an exact rational; what is emitted is the **shortest decimal string that
round-trips to the same IEEE-754 double**, written positionally. An integral
rate is `18`, not `18.0`; a rate with no terminating decimal form is accepted
and written at full round-trip precision (`50/3` becomes
`16.666666666666668`), never truncated to six significant figures and never at
some chosen fixed precision, which would be an invented constant. The runner
stores a `float64` regardless, so nothing downstream carries more precision
than this. In Go the same string is `strconv.FormatFloat(f, 'f', -1, 64)`
alone: at precision −1 that already returns `18` for 18.0, so there is nothing
to trim — the trailing `.0` trim in `compile.py` is a Python-side artifact of
`repr`, not a step the rule itself has. The `'f'` verb rather than `'g'`,
because `'g'` at precision −1 switches to exponent form at 1e+06 while Python's
`repr` does not switch until 1e+16, and two implementations that disagree about
which form to write do not produce the same bytes even when they agree about
the digits.

**Every compiled stage carries measurement, so a stage below a pacing floor is
refused rather than warned about.** The three floors are the ones
`trace-replay/gen-trace.py` already pins — one request interval (`1/rate`), the
100 ms wake period, and the interval plus the *preceding* stage's wake period —
and `compile.py` loads that file and **calls** them rather than restating them,
so it cannot drift from the runner's own predicate. The composed floor is
reported only where neither documented floor fired, the same suppression the
runner applies; two predicates that differ there are answering different
questions. Two hedges stay distinct and are not collapsed into one: the
composed floor is always a *may*, because whether anything fires depends on
where the wake-up lands, and the **first** stage adds a second, independent
hedge, because the rate in effect before a run is not knowable to the runner at
all and the worst case is assumed. Which of the three can fire from a validated
scenario today: the request interval yes, the composed floor yes but narrowly,
and the wake period **no** — the
observation interval is a whole number of seconds, so every compiled stage
clears 100 ms ten times over. The check is kept and graded directly, and this
says so rather than implying it guards something.

The composed floor's band **moves with the preceding stage's rate**, so a
single figure quoted without naming that predecessor is wrong for every other
one. At an interval of *D* seconds it fires for a rate in
`[1/D, 1/(D − prev_wake))`, where `prev_wake` is the predecessor's own wake
period — its request interval clamped into `[1 ms, 100 ms]`. At a 1 s interval
that is `[1, 1/(1 − prev_wake))`: **`[1, 1.0526)`** against the 20 req/s
predecessor the suite's fixture uses (`prev_wake` 0.05 s), and `[1, 1.111)`
only for the **first** stage, whose predecessor is unknowable and therefore
assumed to be the worst case (`prev_wake` 0.1 s).

**Which floor a validated file can reach turns on the anchor, not on the
observation resolution.** The schema pins `reaggregation.target_bucket_seconds`
to `observation_interval_seconds`, so a stage's rate times its duration reduces
to that bucket's own source count — and the request-interval floor therefore
fires exactly where the *anchoring* floor has already rounded a bucket down
below one count. That needs an anchor whose numerator does not divide
`demand.scale * denominator`: a 300-count anchor at a scale of 1000 floors one
source count to 3 milli-units, which is 0.18 req/s over a 5 s stage against a
5.56 s request interval, while a 200-count anchor at the same scale divides
exactly, loses nothing, and cannot put any non-zero bucket below the floor. So
an anchored-down quiet stretch is where this refuses, and it is the rounding
loss that puts it there.

**CAP-7's labelled-control-stage clause is unexercised, and this story does not
claim it.** CAP-7 permits a stage *explicitly labelled a control stage* to sit
below a floor. The schema declares no such field and no committed scenario
carries one, so the clause has no input: the refusal here is unconditional. A
future control stage needs a declared schema field first, and that is the named
prerequisite.

**One of the three accepted vectors is uncompilable, and that is the honest
result rather than a defect.** `accept-worldcup98-day10362-on-the-edge.json`
opens on ten genuinely zero source counts, so its first bucket carries zero
demand — and the runner's own rule is `rate > 0`, with no lower bound beneath
it, so it cannot express a quiet stage at all. Compiling it would mean
inventing a floor rate, which this component forbids, or dropping the bucket,
which would silently shorten the window and change what was measured. So it is
refused `bucket_carries_no_demand` and the gap is reported upward for the
runner's own spec: a runner that cannot carry a compiled scenario is a finding
about the runner. A missing observation is never an observed zero, and an
observed zero is not a rate the runner can hold. Expect roughly a third of real
quiet-stretch windows to hit this once a corpus exists; that frequency is
itself worth reporting.

Every refusal the compiler can raise, by key — a refusal a reader cannot look
up is a refusal nobody can act on, which is the standard `SCHEMA.md` is already
held to:

| Key | When |
|---|---|
| `bucket_carries_no_demand` | a demand bucket is zero or negative. The runner's rule is `rate > 0` with no lower bound beneath it, so it can express neither a quiet stage nor a negative one |
| `measurement_stage_below_the_request_interval_floor` | a stage is held for less than one request interval (`1/rate`), so it fires no requests at all |
| `measurement_stage_below_the_wake_period_floor` | a stage is shorter than the generator's wake period, so its rate may never take effect and the preceding stage's may run instead. Not reachable from a validated scenario today, as above |
| `measurement_stage_below_the_composed_floor` | a stage clears one request interval but not that plus the *preceding* stage's wake period, so it may fire nothing. Reported only where neither documented floor already fired |
| `a_demand_bucket_is_not_a_whole_number_at_the_declared_scale` | a demand value is not an integer at the series' own fixed-point scale, so the conversion is not integer arithmetic |
| `a_declared_scenario_field_does_not_resolve` | a field the compiler declares it reads is absent. Named, never defaulted |
| `the_floor_definitions_are_not_readable` | the file the three floors are defined in could not be loaded — absent, or present and broken — so no stage can be checked against them. Compiling without the floor check is what this refuses |
| `the_observation_interval_is_not_a_positive_whole_number_of_seconds` | the interval each stage is held for is fractional, zero or negative. A fractional one would be truncated into the profile while the floor check ran at the true value |
| `the_target_bucket_width_is_not_the_observation_interval` | the width one bucket covers is not the width one stage is held for. Their equality is what makes `rate × duration` the bucket's own source count |
| `the_demand_series_is_not_a_non_empty_list` | `demand.values` is not a non-empty list, so there is no series to compile. Refused by shape rather than discovered by iterating it |
| `the_rate_is_not_computable_from_the_declared_fields` | the exact rational could not be formed or converted — a zero or non-integer anchor term, or a magnitude no float can hold |
| `the_output_file_already_exists` | the profile would overwrite a file already there. See the hand-written pin above |

A file the *schema* refuses keeps the schema's own key and is not re-reported
under one of these; the two key sets are disjoint and the suite asserts it.

Compile one, from `Benchmark/`:

```
python3 -I profiles/compile.py profiles/golden/accept-worldcup98-day10360-lookup-gap.json -o /tmp/p.yaml
```

With no `-o` it writes the profile to standard output. A refused scenario
writes no file at all: the profile is rendered whole before anything is opened.

## The split, and what may be quoted from a set

A scenario belongs to exactly one of three sets — `tuning`, `selection` and
`held-out` — and the set is a property of where the file is filed, so a
scenario that has not been assigned one has nowhere to sit. `split.py`
declares the rules an assignment is refused by, performs the assignment, and
freezes a set by taking one content hash over its members' content hashes.

Four rules come from the component's own requirement and one closes a gap the
others cannot see:

- **Temporal** and **event-structure** disjointness are one check, because the
  registered axis *is* the event structure for a source that has one, and the
  guard band is expressed in units of that axis rather than in hours — a source
  with no wall clock has no hours to express a band in. Both are delegated to
  the one checker that owns them, so the band is enforced in a single place.
- **Statistic** disjointness bars every axis unit that supplied fitting data
  from the held-out set, permanently, whether or not the tuning set is later
  widened. The bar is a property of what was *read*, not of what a set is
  called, and it is read from the committed fit records rather than re-derived.
- **Source** disjointness is required *where it is available*. Where only one
  source qualifies, the tool records a stated limitation rather than pretending
  the property holds — and a source whose axis is the service entity carries no
  temporal claim at all, which is recorded verbatim from the registered
  vocabulary rather than paraphrased.
- **Near-duplicate** refusal exists because an axis cannot see it: two windows
  from different days, or two generated draws from different seeds, can be
  statistically near-identical while every hash and every seed differs.
  Distinct bytes are not independence.

**What may be quoted.** A set hash may be cited only once the set is frozen,
and no set is frozen today. Until then the only quotable facts about the split
are the rules themselves and the refusals they produce — not a membership list,
not a count of windows per set, and not a claim that any corpus is free of
near-duplicates. The near-duplicate threshold is provisional, so every merely
similar pair is `UNDECIDABLE`; a corpus cannot be shown free of near-duplicates
while that is true, and the freeze is blocked on it in addition to the
calibration records. **Nor may a set be reported free of tuning leakage**: for
`worldcup98` the statistic-disjointness rule cannot run at all, because the
barred-unit list is in the vocabulary's provider-day numbering (units 6..19 of
92) while a scenario's `unit_index` is the schema's UTC `epoch // 86400`, and
both are labelled `day`. The tool refuses
`statistic_disjointness_is_undecidable_the_numberings_differ` rather than
reporting the pass. Settling that is Story 9.14's, as a blocking prerequisite
**before admission** and not merely before emission: a WorldCup file that the
straddle fix lets through still may not be admitted to any set while the rule
that would catch a leak cannot fire. An *unreadable* axis row is a different
thing again and carries its own key,
`statistic_disjointness_numbering_cannot_be_identified`, so a broken input is
never attributed to that known question.

**The resolved branch exists before it is reachable.** `near_duplicate_result`
decides `ADMITTED` or refuses `near_duplicate_across_sets` once the threshold
carries a value, with the boundary on the refusal side — a distance *at* the
threshold is too similar. None of that is reachable today, and it is written
and graded now so that resolving the threshold is a data change rather than a
code change written later under time pressure.

**The similarity metric is declared; its threshold is not set.** The metric is
half the L1 distance between two scenarios' band-occupancy distributions, which
places it in `[0, 1]`, and it is computed only from quantities a scenario
already carries. The bound is *enforced*, not asserted: a block whose counts do
not sum to its stated total, or that carries a negative or fractional count, is
refused — counts summing to three times the total measured 3.0 and a single
negative count measured 1.5, both numbers the declaration says cannot occur. It is two-sided on purpose: a distance near zero means the two
windows ask for the same thing and one is redundant, while a distance near one
means they share no replica band at all and measure extrapolation rather than
generalisation. What the threshold awaits, and **why that statistic bounds this
metric**, are declared beside it in `split.json` — naming a source is not
justifying one, and a row that names a source without the relationship is
refused as unfinished rather than accepted as provisional. The relationship is
derived from the observation convention rather than fitted, so establishing it
read no scenario of any set.

## The family boundaries, and why none of them resolves

A window's family is a property of its measured content, and the boundary that
assigns it is `classification.json`. It declares all ten families as **clause
sets** rather than one number each: the census already splits `burst` into a
duration clause and a magnitude clause, which one number cannot express, and a
clause set is also what makes the two-sidedness `vocabulary.json` declares in
each family's `degenerate_when` representable — each side is a clause, and a
family with one side open is honestly undecidable rather than partly admitted.
**A family resolves only when every clause of it resolves.**

**Not one of the ten resolves today, and the artifact says so plainly rather
than leaving it to be counted.** The reasons differ and the document gives one
per clause:

- **Seven families' clauses await a record.** Every hold length, settle time
  and segment length is a percentile of the actuation-delay distribution; every
  statement about whether the *required replica count* moves is the capacity
  ladder. Neither record exists. Each clause names the record, the field and
  the statistic, and carries no value — the same resolved-or-provisional model
  `criteria.py` owns, imported rather than restated.
- **Two are the vocabulary's own declared gaps.** `saturation` and `mixed-real`
  name no field at all, and nothing here narrows them.
- **Two sub-clauses reduce to neither record and were fitted.** Neither was
  adopted. This is the part to read before quoting anything from this
  declaration.

**What may be quoted.** The clause sets, what each clause awaits, the cut rule
and its guards, and the figures the fit published — each labelled as a computed
cut that was *not* adopted. **A family boundary may not be quoted, because
there is none.** No window may be reported as belonging to a family: `classify`
returns `undecidable` for every one of the 1,449 measured windows the census
committed, and names the open clauses for each.

**The cut is derived, never chosen.** The boundary is the smallest value above
the distribution's largest gap, measured **relatively** for a ratio statistic
and **absolutely** for a bounded one, with the scale read from the statistic's
own declared entry rather than picked per case. Two guards refuse rather than
break: a **tie** between two largest gaps, and a break at an **extreme index**
— between the single lowest or highest value and all the rest — because that
separates an outlier rather than a population. **Both guards post-date the
first look at the distribution** and the artifact records that: they were
introduced after the bare rule had been run against the tuning sub-range and
seen to put `periodic`'s cut between one outlier and the other thirteen. The
data examined was tuning-only and each guard restates a constraint this
component already held, which bounds the damage without removing it.

**`periodic`'s strength clause is refused at both widths** by the extreme-index
guard: at `1s` and `60s` alike the largest absolute gap in the sub-range's
autocorrelation distribution sits between the single lowest value and the other
thirteen, so the cut would call 13 of 14 windows periodic. It is **not** forced
to a threshold and the sub-range is **not** widened to rescue it — widening
would read held-out units, which the split's statistic-disjointness rule
refuses.

**`burst`'s magnitude clause computes a cut at both widths and is held
provisional on the leave-one-out evidence published beside it.** At `1s` the
largest gap is only slightly larger than the next and a single deletion moves
the boundary by more than half. At `60s` the *value* is robust — no deletion
moves it — but its *existence* rests on exactly two of fourteen windows, and
removing either leaves the guard refusing. A boundary that exists only while
both of its two supporting observations are present is an estimate with a
source but not with standing. The `60s` case is the arguable one and the
figures are published so it can be revisited rather than silently re-derived.

A fitted clause is fitted at **one** bucket width. The declared tuning
sub-range carries 14 measured windows at `1s` and 14 at `60s` and **none at
`3600s`**, so a clause asked for at the third width refuses
`clause_is_not_fitted_at_this_bucket_width` rather than borrowing another
width's figure — the same one-width-at-a-time rule `FITS.md` records for the
generator ranges.

**The census is not rewritten.** This declaration classifies; it does not
re-run the extraction. `extraction/*.json` and `EXTRACTION.md` are untouched
and no existing content hash moves, which is what keeps `make verify` runnable
on a checkout with no archive. The census keeps reporting `undecidable` until
the emission story re-emits it.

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
- **The sign of a transition is a separate statistic from its magnitude, and
  both are divided by the reference bucket.** `relative_change` reports
  `|value − previous| / previous` and discards the sign; `signed_change`
  (added 2026-12-23) reports the direction under *identical* exclusion rules,
  so the two are comparable. The sign is that of `value − previous`, the later
  bucket minus the earlier, and the magnitude divides by the **reference**
  bucket — the earlier one — exactly as the unsigned statistic does. The floor
  likewise applies to the reference bucket, the side the ratio divides by:
  flooring the later bucket would admit a transition out of a bucket too small
  to divide by, which is what the floor is for. `rise` and `fall` are a
  **partition** of the unsigned histogram, which the suite grades against the
  unsigned statistic rather than assuming. A transition of exactly zero is
  counted **flat** and folded into neither side, and a **directional run** — a
  maximal run of consecutive transitions sharing one sign — is broken both by
  a flat transition and by an excluded one, because a run claimed across a
  transition nothing measured would be a claim about buckets the statistic
  cannot see.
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
