# Workload trace provenance

Retrieval date: 2026-10-24.

Every **held** trace below -- the seven with their own section -- carries an explicit **Role**
and a **Trace key**. The closing "Not retrieved" section carries neither, by design: nothing
there is held, so nothing there has a role.

The role is one of the values declared in `../Benchmark/profiles/README.md` under "Declared role vocabulary", which
is the only place the vocabulary is defined; a role spelled any other way fails
`make check-profiles`. `disputed` means this document and `raw_data_dictionary.md` do not
agree on the trace's role, and the disagreement is recorded in that README's table rather
than resolved here. The trace key is what makes the two documents comparable entry by entry:
several `raw_data_dictionary.md` entries may share one key where a trace was retrieved as
more than one release.

## WorldCup98

**Role:** selected — real-trace window candidate. **Trace key:** `worldcup98`.

- Source: https://ita.ee.lbl.gov/html/contrib/WorldCup.html (Internet Traffic Archive, LBL)
- Files: `WorldCup/wc_dayX_Y.gz`, 249 files, days 1-92 (days 1-4 are 20-byte empty files)
- **Integrity: 249/249 present, 0 failing integrity** (every file arrived at the byte count the
  server declared, and every file is `gzip -t` clean), from the retrieval run of 2026-10-24.
  Not byte-exact *against published digests*: the ITA publishes none for these logs, so no
  content hash was checked and none can be. What is established is arrival and decompressibility,
  and nothing stronger is available for this trace.
  What the committed evidence supports, and what it does not:
  - The **file count** is corroborated by the provider: `WorldCup/worldcup-readme.txt`, in git,
    states "In total there are 249 binary log files for the 92 days", and `urls.txt` and
    `_all_files.txt` each carry 249 entries agreeing on the same names.
  - The **integrity result** above is quoted from the retrieval log, which is *not* in git,
    because it records absolute paths from the retrieval machine. So that line is a quoted
    result, not a pointer to evidence a reader can open. `_integrity_failures.txt` is in git
    and is empty, which restates the same claim rather than independently confirming it:
    an empty file cannot distinguish "nothing failed" from "the check never ran".
  - The **record count** -- decoding all 249 files yields 1,352,804,107 records
    (`raw_data_dictionary.md`, dated 2026-10-30) -- is a local observation of the held files,
    recorded with its date and method. It is *not* independently checkable from this
    repository: the decoded output is not committed, and no committed file carries a provider
    record count to compare it against. Treat it as this project's own measurement, not as
    agreement with the provider.
- Format: fixed-size **binary**, not Common Log Format. Decode with `WorldCup_tools.tar.gz` (`read`, `checklog`, `recreate`).
- Readme / day-to-date mapping: https://ita.ee.lbl.gov/html/contrib/worldcup-readme.txt (held as `WorldCup/worldcup-readme.txt`)
- Licence: free use and redistribution with copyright and disclaimer unmodified; **non-commercial only**.
  Attribution required: M. Arlitt and T. Jin, "1998 World Cup Web Site Access Logs", August 1998.
  The ITA asks for a copy of any publication using the logs.

## Wikipedia page views

**Role:** selected — real-trace window candidate. **Trace key:** `wikipedia-pageviews`.

- Per-project hourly series via the Wikimedia REST API — one project's view-count series, which is
  the granularity this component needs; the survey that originally specified it is not held here:
  https://wikimedia.org/api/rest_v1/metrics/pageviews/aggregate/en.wikipedia/all-access/user/hourly/{start}/{end}
- File: `Wikipedia/pageviews_en.wikipedia_hourly_2026-07_2026-09.csv` (2208 hourly buckets, Jul-Sep 2026)
- Per-article series (daily granularity only through the API):
  https://wikimedia.org/api/rest_v1/metrics/pageviews/per-article/en.wikipedia/all-access/user/{article}/daily/{start}/{end}
- Raw bulk dumps, all pages per hour (~62 MB gz per hour, ~45 GB per month):
  https://dumps.wikimedia.org/other/pageviews/{YYYY}/{YYYY-MM}/pageviews-{YYYYMMDD}-{HHMMSS}.gz
- Licence: CC0, no restriction.

## ClarkNet-HTTP

**Role:** context only. **Trace key:** `clarknet-http`.

- Source: https://ita.ee.lbl.gov/html/contrib/ClarkNet-HTTP.html
- Files: `ClarkNet/clarknet_access_log_Aug28.gz`, `ClarkNet/clarknet_access_log_Sep4.gz`. Plain ASCII Common Log Format.
- Licence: freely redistributable. Requested: no analysis beyond general traffic patterns.

## Azure Functions 2019

**Role:** selected — real-trace window candidate. **Trace key:** `azure-functions-2019`.

**Role assigned from measurement**, 2026-12-20, by
`../Benchmark/profiles/characterize.py`; the figures and the role sentence are in
`../Benchmark/profiles/CHARACTERIZATION.md` and in
`../Benchmark/profiles/characterization/azure-functions-2019.json`. The basis is the
**`http` trigger group alone**: `Trigger` is a trigger *group*, and only `http` is offered
request load in this benchmark's sense, so a total-invocations series would measure
something else. Measured over the 14 day files, `http` is 2,812,026,070 of 12,495,810,846
invocations — a share of 0.225 — and gives a 60 s series of 20,160 buckets. An earlier
record here treated the archive as undecodable; it is not, and `tarfile` plus the standard
library read it without extracting anything to disk.

- Source: https://github.com/Azure/AzurePublicDataset/blob/master/AzureFunctionsDataset2019.md
- File: `AzureFunctions2019/azurefunctions_dataset2019_azurefunctions-dataset2019.tar.xz` (40 CSVs:
  14 x invocations_per_function_md, 14 x function_durations_percentiles, 12 x app_memory_percentiles)
- Licence: CC-BY. Cite Shahrad et al., "Serverless in the Wild", USENIX ATC 2020.

## Bitbrains GWA-T-12

**Role:** context only. **Trace key:** `bitbrains-gwa-t-12`. Retrieved in full.

- Source: https://atlarge-research.com/gwa-traces/ (TU Delft AtLarge; the URL cited across the
  literature, `gwa.ewi.tudelft.nl`, no longer resolves). Landing page: https://atlarge-research.com/gwa-t-12/
- Files: `Bitbrains/gwa_t_12_fastStorage.zip` (134,047,207 B, 1250 VM CSVs, month 2013-8),
  `Bitbrains/gwa_t_12_rnd.zip` (163,099,172 B, 1500 VM CSVs, months 2013-7 .. 2013-9).
  Both verified with `unzip -t`.
- Format: one semicolon-delimited CSV per VM, five-minute samples. Columns:
  `Timestamp [ms]`, `CPU cores`, `CPU capacity provisioned [MHZ]`, `CPU usage [MHZ]`, `CPU usage [%]`,
  `Memory capacity provisioned [KB]`, `Memory usage [KB]`, `Disk read throughput [KB/s]`,
  `Disk write throughput [KB/s]`, `Network received throughput [KB/s]`, `Network transmitted throughput [KB/s]`.
- Licence: no formal open licence. Acknowledge Bitbrains IT Services Inc.; cite Shen, van Beek and
  Iosup, CCGrid 2015; the host also asks that the Grid Workloads Archive be referenced.

## Alibaba cluster trace, microservices-v2021

**Role:** selected — real-trace window candidate. **Trace key:** `alibaba-microservices-v2021`. Retrieved, see below.

**Role assigned from measurement**, 2026-12-20, closing the disagreement this document and
`raw_data_dictionary.md` both recorded as `disputed`. Measured by
`../Benchmark/profiles/characterize.py`; the figures and the role sentence are in
`../Benchmark/profiles/CHARACTERIZATION.md` and in
`../Benchmark/profiles/characterization/alibaba-microservices-v2021.json`. The evidence both
documents cited against `context only` holds up: `aggregated/msrtqps_by_service.csv` is a
per-service call-rate series at 60 s over 721 buckets, carrying 1,303 services and, beside
each, the replica count that platform was **observed** to hold. The observed count stays
context and a plausibility check only — it reflects that platform's own policy, not a
required or a correct count — and is never the reference anything is scored against. Two
measured corrections to this document follow from the same pass: the trace holds **1,303**
distinct `msname` values, not the 1,302 stated below, and for the `consumerMQ` and `HTTP`
families the `_MCR` and `_RT` rows carry identical values in every one of the 721 buckets,
so for those two one of the pair is not an independent measurement.

- Source: https://github.com/alibaba/clusterdata/tree/master/cluster-trace-microservices-v2021
  Download endpoint: http://aliopentrace.oss-cn-beijing.aliyuncs.com/v2021MicroservicesTraces
  **No application form.** Only the v2017 and v2018 releases are form-gated; the microservices
  releases are fetched directly with the repo's `fetchData.sh`.
- Retrieved: `MSRTQps_0..24.tar.gz` (25 files, 18.89 GiB, per-instance call rate and response time)
  and `Node_0.tar.gz` (1.07 GiB, node utilisation) under `Alibaba-microservices-v2021/raw/`.
  `MSResource` (16 GiB, per-container CPU/memory) and `MSCallGraph` (25 GiB, 0.5%-sampled call
  graphs) were **not** retrieved: replica counts are already derivable from MSRTQps, and call
  dependency graphs are outside the single-service scope these load profiles declare demand
  for.
- Trace length: 12 hours, timestamps 0 .. 43,200,000 ms. 1,302 microservices, 96,337 instances.
- Format: one CSV per archive, comma-delimited, with a leading unnamed row-index column.
  `MSRTQps_{i}.csv` columns: `,timestamp,msname,msinstanceid,metric,value` — **long format**, one
  row per metric per instance per bucket. 60,000 ms (60 s) buckets. ~15.8 M rows per archive.
  `metric` takes 8 values: `{consumerRPC,providerRPC,consumerMQ,HTTP}_{MCR,RT}`, where MCR is the
  call rate and RT the response time in ms.
  `Node_0.csv` columns: `,timestamp,nodeid,node_cpu_usage,node_memory_usage`, 30 s buckets.
- **Sharded by time, not by service.** Archive `i` covers roughly a 29-minute window
  (`MSRTQps_0` spans 0 .. 1,740,000 ms), so the full 12 h of any one service requires all 25.
- **Values are raw, not normalised.** This differs from microservices-v2022, whose README states
  that utilisation and MCR are normalised. v2021 MCR is therefore usable as an absolute call rate
  without a rescaling assumption, which is why it was preferred over the longer v2022 release.
- `msname`, `msinstanceid` and `nodeid` are opaque SHA-256-style hashes; no personal data, and no
  de-anonymisation is attempted.
- Derived: `Alibaba-microservices-v2021/aggregated/msrtqps_by_service.csv`, columns
  `timestamp,msname,metric,sum_value,instance_count`, produced by streaming each archive through
  `tar -xzO` without extracting to disk (the CSVs expand to well over the available 95 GiB).
  For MCR metrics `sum_value` is the service's total call rate across instances, and
  `instance_count` is the number of reporting instances in that bucket — i.e. the replica count
  the production platform actually held, sampled every 60 s.
- Licence: no formal open licence. Research or study use only. Cite the trace and the
  accompanying SoCC 2021 analysis paper; notify alibaba-clusterdata@list.alibaba-inc.com
  on publication.

## Google Borg — ClusterData2011_2 and ClusterData2019

**Role:** context only. **Trace key:** `google-borg`. Retrieved, both releases below.

- Source: https://github.com/google/cluster-data — **CC-BY 4.0**. Access is gated on joining
  https://groups.google.com/g/googleclusterdata-discuss with the "reason" field completed;
  that was done, and both subsets below are on disk.
- Retrieved, `GoogleBorg/clusterdata-2011-2/` (85 MiB): `job_events` (500 parts),
  `machine_events` (1 part), `schema.csv`, `README`, and the provider's `MD5SUM` / `SHA1SUM`
  / `SHA256SUM` manifests — 506 items in all. **503 of the 506 are SHA-256 verified; the
  three manifests are the reference and are not themselves verified.** The proof is
  `clusterdata-2011-2/_verify.txt`, one `OK` line per file (500 + 1 + `schema.csv` +
  `README` = 503), checked against `_expected.sha256`, the 503-line subset cut from the
  provider's `SHA256SUM` (2004 entries, the whole trace). All three are in git, so the
  claim can be re-checked. `task_usage` alone is 39.23 GiB of the 41.10 GiB total
  and was deliberately skipped, as were `task_events`, `task_constraints` and
  `machine_attributes`.
- Retrieved, `GoogleBorg/clusterdata_2019_a/` (792 MiB in the directory, of which
  `collection_events` is 784 MiB): cell `a`'s `collection_events` (25 `.parquet.gz` objects)
  plus `machine_events` and `machine_attributes`. **Integrity unverified, unlike the 2011
  release above: ClusterData2019 ships no checksum manifest, so there is nothing to check
  against.** What is known is that every object arrived at the byte count the server
  declared -- `_download.log` records downloaded/content-length per object, all matching --
  which detects a truncated transfer but not a corrupted one. ClusterData2019 is served
  both through BigQuery and as objects under `gs://clusterdata_2019_a`; the objects were
  taken. Cell `a` in full is 1,374 GiB and all eight cells roughly 11 TB, so only
  `collection_events` was fetched.
- Retrieval log: `GoogleBorg/_download.log` (537 lines), in git.
- Field layouts for both releases are in `raw_data_dictionary.md`, which documents them as
  two entries sharing this trace key.

## Not retrieved — not held, and given no role

- Alibaba cluster trace v2017 and v2018 (machine- and job-level; the microservices-v2021
  release *was* retrieved, see above): https://github.com/alibaba/clusterdata
  v2017 (the release cited as `lu2017`) needs a form:
  https://docs.google.com/forms/d/e/1FAIpQLSdrgmAIu_4oAyuKatRzpry4oDTB-QTy2qDS2HHro1k-ELz2_w/viewform
  v2018 form: http://alibabadeveloper.mikecrm.com/BdJtacN . Later releases need no form.
  Neither is needed for workload characterisation now that microservices-v2021 is held: both
  report machine, job and container records rather than per-service request rates. Retrieve
  v2017 only if the machine- and job-level statistics reported by the surveyed papers that cite
  `lu2017` have to be reproduced directly.
  Research or study use only; notify alibaba-clusterdata@list.alibaba-inc.com on publication.
