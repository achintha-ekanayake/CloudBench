# Workload trace provenance

Retrieval date: 2026-10-24. Roles follow PPRS Section 2.6 (`sec:dataset-review`) and Appendix E.

## WorldCup98 — selected, real-trace window candidate

- Source: https://ita.ee.lbl.gov/html/contrib/WorldCup.html (Internet Traffic Archive, LBL)
- Files: `WorldCup/wc_dayX_Y.gz`, 249 files, days 1-92 (days 1-4 are 20-byte empty files)
- Format: fixed-size **binary**, not Common Log Format. Decode with `WorldCup_tools.tar.gz` (`read`, `checklog`, `recreate`).
- Readme / day-to-date mapping: https://ita.ee.lbl.gov/html/contrib/worldcup-readme.txt
- Licence: free use and redistribution with copyright and disclaimer unmodified; **non-commercial only**.
  Attribution required: M. Arlitt and T. Jin, "1998 World Cup Web Site Access Logs", August 1998.
  The ITA asks for a copy of any publication using the logs.

## Wikipedia page views — selected, real-trace window candidate

- Per-project hourly series via the Wikimedia REST API (matches Appendix E "one project's view-count series"):
  https://wikimedia.org/api/rest_v1/metrics/pageviews/aggregate/en.wikipedia/all-access/user/hourly/{start}/{end}
- File: `Wikipedia/pageviews_en.wikipedia_hourly_2026-07_2026-09.csv` (2208 hourly buckets, Jul-Sep 2026)
- Per-article series (daily granularity only through the API):
  https://wikimedia.org/api/rest_v1/metrics/pageviews/per-article/en.wikipedia/all-access/user/{article}/daily/{start}/{end}
- Raw bulk dumps, all pages per hour (~62 MB gz per hour, ~45 GB per month):
  https://dumps.wikimedia.org/other/pageviews/{YYYY}/{YYYY-MM}/pageviews-{YYYYMMDD}-{HHMMSS}.gz
- Licence: CC0, no restriction.

## ClarkNet-HTTP — context only

- Source: https://ita.ee.lbl.gov/html/contrib/ClarkNet-HTTP.html
- Files: `ClarkNet/clarknet_access_log_Aug28.gz`, `ClarkNet/clarknet_access_log_Sep4.gz`. Plain ASCII Common Log Format.
- Licence: freely redistributable. Requested: no analysis beyond general traffic patterns.

## Azure Functions 2019 — context only

- Source: https://github.com/Azure/AzurePublicDataset/blob/master/AzureFunctionsDataset2019.md
- File: `AzureFunctions2019/azurefunctions_dataset2019_azurefunctions-dataset2019.tar.xz` (40 CSVs:
  14 x invocations_per_function_md, 14 x function_durations_percentiles, 12 x app_memory_percentiles)
- Licence: CC-BY. Cite Shahrad et al., "Serverless in the Wild", USENIX ATC 2020.

## Bitbrains GWA-T-12 — context only (retrieved)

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

## Alibaba cluster trace, microservices-v2021 — retrieved

- Source: https://github.com/alibaba/clusterdata/tree/master/cluster-trace-microservices-v2021
  Download endpoint: http://aliopentrace.oss-cn-beijing.aliyuncs.com/v2021MicroservicesTraces
  **No application form.** Only the v2017 and v2018 releases are form-gated; the microservices
  releases are fetched directly with the repo's `fetchData.sh`.
- Retrieved: `MSRTQps_0..24.tar.gz` (25 files, 18.89 GiB, per-instance call rate and response time)
  and `Node_0.tar.gz` (1.07 GiB, node utilisation) under `Alibaba-microservices-v2021/raw/`.
  `MSResource` (16 GiB, per-container CPU/memory) and `MSCallGraph` (25 GiB, 0.5%-sampled call
  graphs) were **not** retrieved: replica counts are already derivable from MSRTQps, and call
  dependency graphs are outside the single-service scope DRAKE is evaluated at.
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
  the production autoscaler actually held, sampled every 60 s.
- Licence: no formal open licence. Research or study use only. Cite the trace and the
  accompanying SoCC 2021 analysis paper; notify alibaba-clusterdata@list.alibaba-inc.com
  on publication.

## Not retrieved — context only in the PPRS, not used as evaluation data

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
- Google Borg: https://github.com/google/cluster-data — **CC-BY 4.0**. Access is gated on joining
  https://groups.google.com/g/googleclusterdata-discuss with the "reason" field completed.
  ClusterData2019 is BigQuery-only; ClusterData2011_2 is ~41 GB from `gs://clusterdata-2011-2`.
