# Raw data dictionary

Field-level documentation for every workload trace held in `Datasets/`. Each entry describes
the raw records as they arrive from the provider, before any conversion to a demand series.
Compiled 2026-10-24 by inspecting the retrieved files directly, not from provider documentation
alone. Source URLs, licence terms and attribution requirements are in `PROVENANCE.md`.

Every entry below carries an explicit **Role** and a **Trace key**. The role is one of the
values declared in `../Benchmark/profiles/README.md` under "Declared role vocabulary", which is
the only place the vocabulary is defined; a role spelled any other way fails
`make check-profiles`. `disputed` means this document and `PROVENANCE.md` do not agree, and the
disagreement is recorded in that README's table rather than resolved here. The trace key is what
makes the two documents comparable entry by entry; the two Google Borg releases below are one
trace in `PROVENANCE.md` and share its key.

## Contents

- [Alibaba microservices v2021](#alibaba-microservices-v2021)
- [Azure Functions 2019](#azure-functions-2019)
- [Bitbrains GWA-T-12](#bitbrains-gwa-t-12)
- [ClarkNet-HTTP](#clarknet-http)
- [Google Borg ClusterData2011_2](#google-borg-clusterdata2011_2)
- [Google Borg ClusterData2019](#google-borg-clusterdata2019)
- [Wikipedia page views](#wikipedia-page-views)
- [WorldCup98](#worldcup98)

Derived per-second and per-minute demand series for WorldCup98 and ClarkNet are documented inside
those two entries, under `<trace>/derived/`.

---

## Alibaba microservices v2021

**Role:** selected — real-trace window candidate. **Trace key:** `alibaba-microservices-v2021`.
**Location:** `Datasets/Alibaba-microservices-v2021/`. **Size:** 22 GB.

**Role assigned from measurement**, 2026-12-20, closing the disagreement this document and
`PROVENANCE.md` both recorded as `disputed`. The aggregate is a per-service call-rate series at
60 s over 721 buckets, with the replica count that platform was *observed* to hold beside each
value; the observed count is context and a plausibility check only. Figures and the role sentence
are in `../Benchmark/profiles/CHARACTERIZATION.md` and in
`../Benchmark/profiles/characterization/alibaba-microservices-v2021.json`. The same pass found
**1,303** distinct `msname` values rather than the 1,302 stated below, and found that for the
`consumerMQ` and `HTTP` families the `_MCR` and `_RT` rows carry identical values in all 721
buckets — so for those two, one of the pair is not an independent measurement and the `_RT`
column must not be read as a response time.

Microservice runtime metrics (`MSRTQps`) from a production cluster, 12 hours. Held in three
subdirectories: `raw/` (26 `MSRTQps_*.tar.gz`, each containing one CSV), `aggregated/` (26
`agg_*.csv` derived locally), and `scripts/` (the fetch and aggregation shell scripts plus
`msrtqps_urls.txt`).

### `raw/MSRTQps_<n>.tar.gz` → `MSRTQps_<n>.csv`

Header present. The first column is an unnamed pandas index.

| # | Field | Type | Description |
|---|---|---|---|
| 1 | *(unnamed)* | integer | Row index artefact of the provider's export; not meaningful |
| 2 | `timestamp` | integer | Milliseconds from the start of the trace window, not a wall-clock epoch |
| 3 | `msname` | string (hashed) | Anonymised microservice identifier |
| 4 | `msinstanceid` | string (hashed) | Anonymised instance identifier within that microservice |
| 5 | `metric` | string | Metric name, e.g. `consumerRPC_MCR`, `providerRPC_MCR`, `consumerMQ_MCR` |
| 6 | `value` | float | Metric value for that instance at that timestamp |

The `metric` column makes this a long-format table: one row per (instance, metric, timestamp),
so a single instance contributes several rows per timestamp.

### `aggregated/agg_<n>.csv`

No header. Produced locally by `scripts/aggregate_msrtqps.sh`, grouping the raw rows by
timestamp, service and metric.

| # | Field | Type | Description |
|---|---|---|---|
| 1 | timestamp | integer | Milliseconds from trace start |
| 2 | msname | string (hashed) | Anonymised microservice identifier |
| 3 | metric | string | Metric name |
| 4 | value | float | Aggregated value across that service's instances |
| 5 | count | integer | Number of instances contributing to the aggregate |

**Caution:** `timestamp` is a relative offset in milliseconds, not a Unix epoch. Treating it as
an epoch places the trace in January 1970.

---

## Azure Functions 2019

**Role:** selected — real-trace window candidate. **Trace key:** `azure-functions-2019`.
**Location:** `Datasets/AzureFunctions2019/`.
**Archive:** `azurefunctions_dataset2019_azurefunctions-dataset2019.tar.xz`, 40 CSVs, 137 MB.

Per-function invocation counts from a production serverless platform, 14 days of July 2019.
All identifiers are SHA-256 hashes. All three file families carry a header row.

**Role assigned from measurement**, 2026-12-20, on the **`http` trigger group alone**: only
`http` is offered request load in this benchmark's sense, so a total-invocations series would
measure something else. Measured across the 14 day files, `http` is 2,812,026,070 of
12,495,810,846 invocations, a share of 0.225, giving a 60 s series of 20,160 buckets. Figures
and the role sentence are in `../Benchmark/profiles/CHARACTERIZATION.md` and in
`../Benchmark/profiles/characterization/azure-functions-2019.json`. The archive is decodable
with the standard library alone — `tarfile` reads the xz stream — and is read without
extracting anything to disk.

### `invocations_per_function_md.anon.d[01-14].csv` — 14 files

| # | Field | Type | Description |
|---|---|---|---|
| 1 | `HashOwner` | string (hashed) | Anonymised subscription or owner |
| 2 | `HashApp` | string (hashed) | Anonymised application |
| 3 | `HashFunction` | string (hashed) | Anonymised function |
| 4 | `Trigger` | string | Trigger group. Seven values present across the 14 day files, measured 2026-12-20: `http`, `timer`, `queue`, `event`, `orchestration`, `storage`, `others`. The first five are the ones this entry originally listed; `storage` and `others` were found by measurement |
| 5–1444 | `1` … `1440` | integer | Invocation count in each **one-minute bucket** of the day; 1440 columns |

This is wide format: one row per function, one column per minute. A demand series for a single
function is that row transposed.

### `function_durations_percentiles.anon.d[01-14].csv` — 14 files

| # | Field | Type | Description |
|---|---|---|---|
| 1–3 | `HashOwner`, `HashApp`, `HashFunction` | string (hashed) | As above |
| 4 | `Average` | float | Mean execution duration, milliseconds |
| 5 | `Count` | integer | Number of executions sampled that day |
| 6 | `Minimum` | float | Minimum duration, milliseconds |
| 7 | `Maximum` | float | Maximum duration, milliseconds |
| 8–14 | `percentile_Average_{0,1,25,50,75,99,100}` | float | Duration percentiles, milliseconds |

### `app_memory_percentiles.anon.d[01-12].csv` — 12 files

Days 13 and 14 do not exist upstream.

| # | Field | Type | Description |
|---|---|---|---|
| 1–2 | `HashOwner`, `HashApp` | string (hashed) | As above |
| 3 | `SampleCount` | integer | Number of memory samples that day |
| 4 | `AverageAllocatedMb` | integer | Mean allocated memory, MB |
| 5–11 | `AverageAllocatedMb_pct{1,5,25,50,75,95,99,100}` | integer | Allocated-memory percentiles, MB |

**Note:** memory is reported per *application*, not per function, so it cannot be joined to the
invocation table on `HashFunction` — only on `HashOwner` + `HashApp`.

---

## Bitbrains GWA-T-12

**Role:** context only. **Trace key:** `bitbrains-gwa-t-12`.
**Location:** `Datasets/Bitbrains/`.
**Archives:** `gwa_t_12_fastStorage.zip` (1,250 VMs, month `2013-8`),
`gwa_t_12_rnd.zip` (1,500 VMs, months `2013-7` … `2013-9`). 284 MB total.

Business-critical production VM utilisation. One CSV per VM, named `<n>.csv`, under
`fastStorage/<month>/` or `rnd/<month>/`. Header row present. **Delimiter is a semicolon
followed by a tab** (`;\t`). Samples are five minutes apart.

| # | Field | Unit | Description |
|---|---|---|---|
| 1 | `Timestamp [ms]` | **seconds** | Unix timestamp. Despite the column name this is in seconds, not milliseconds |
| 2 | `CPU cores` | count | Virtual cores provisioned to the VM |
| 3 | `CPU capacity provisioned [MHZ]` | MHz | Total provisioned CPU capacity |
| 4 | `CPU usage [MHZ]` | MHz | CPU actually consumed |
| 5 | `CPU usage [%]` | percent | CPU consumed as a fraction of provisioned capacity |
| 6 | `Memory capacity provisioned [KB]` | KB | Provisioned memory |
| 7 | `Memory usage [KB]` | KB | Memory actually consumed |
| 8 | `Disk read throughput [KB/s]` | KB/s | Disk read rate |
| 9 | `Disk write throughput [KB/s]` | KB/s | Disk write rate |
| 10 | `Network received throughput [KB/s]` | KB/s | Inbound network rate |
| 11 | `Network transmitted throughput [KB/s]` | KB/s | Outbound network rate |

**Two traps.** The `;\t` delimiter leaves leading whitespace on every field if parsed with
`sep=';'` alone. And `Timestamp [ms]` is seconds — `1376314846` is 12 August 2013, not 1970.

Every column here is a resource measurement — CPU, memory, disk, network — sampled every five
minutes. There is no count of requests per bucket, so there is no demand series to cut a window
from, which is why this trace is context only rather than a replay candidate. Recorded as an
undecoded row in `../Benchmark/profiles/CHARACTERIZATION.md`, with what decoding would take.

---

## ClarkNet-HTTP

**Role:** context only. **Trace key:** `clarknet-http`.
**Location:** `Datasets/ClarkNet/`.
**Files:** `clarknet_access_log_Aug28.gz` (24 Aug – 3 Sep 1995),
`clarknet_access_log_Sep4.gz` (4 – 10 Sep 1995). 41 MB total.

Plain ASCII **Common Log Format**, one HTTP request per line, no header. Unlike WorldCup98 this
needs no binary decoding. Hosts are **not** anonymised.

```
204.249.225.59 - - [28/Aug/1995:00:00:34 -0400] "GET /pub/rmharris/catalogs/dawsocat/intro.html HTTP/1.0" 200 3542
```

| # | Field | Type | Description |
|---|---|---|---|
| 1 | host | string | Originating hostname or IP address, in the clear |
| 2 | ident | literal `-` | RFC 1413 identity; never populated |
| 3 | authuser | literal `-` | HTTP authenticated user; never populated |
| 4 | timestamp | `[dd/Mon/yyyy:HH:MM:SS -0400]` | Request time with UTC offset; second resolution |
| 5 | request | quoted string | Method, path and protocol, e.g. `"GET /path HTTP/1.0"` |
| 6 | status | integer | HTTP response status code |
| 7 | bytes | integer or `-` | Response size in bytes; `-` where unknown |

Only the timestamp is needed to build a per-second request-count series. The provider asks that
analysis stay at the level of general traffic patterns, since hosts are identifiable.

### Derived demand series — `ClarkNet/derived/`

Produced 2026-10-30 by decoding every retrieved file; the raw archives are unchanged. Two
resolutions of the same series, both **dense**: every bucket between the first and last record
is present, and a bucket with no requests is written as a real `0` rather than omitted, so a
reader never has to decide whether a missing row means no traffic or no record.

| File | Buckets | Rows | Size |
|---|---|---|---|
| `clarknet_requests_1s.csv` | 1 second | 1,209,511 | 14.5 MB |
| `clarknet_requests_60s.csv` | 60 seconds | 20,160 | 0.3 MB |

| # | Field | Type | Description |
|---|---|---|---|
| 1 | `epoch_utc` | integer | Start of the bucket, seconds since the Unix epoch, UTC |
| 2 | `requests` | integer | Requests counted in that bucket |

Both resolutions sum to **3,328,632** requests, equal to the raw record count.
Span 809,582,434 .. 810,791,944 (1995-08-28 04:00:34 .. 1995-09-11 03:59:04 UTC), 14.0 days. All 3,328,632 log lines parsed; none rejected.

---

## Google Borg ClusterData2011_2

**Role:** context only. **Trace key:** `google-borg`.
**Location:** `Datasets/GoogleBorg/clusterdata-2011-2/`.
**Retrieved subset:** `job_events` (500 parts, 84 MB), `machine_events`, `schema.csv`, `README`,
and the `MD5SUM` / `SHA1SUM` / `SHA256SUM` manifests — 506 items. 503 of the 506 are SHA-256
verified; the three manifests are the reference and are not themselves verified. See
`PROVENANCE.md` for the verification record and the digests it was checked against.

One 12.5k-machine Borg cell, 29 days from May 2011. Gzipped CSV, **no header row** — field
order is defined by `schema.csv`. `STRING_HASH` fields are base64 SHA-256 digests. All times are
microseconds since 600 seconds before the trace start.

The full trace has six tables; only the two below were retrieved. `task_usage` alone is 39.23 GiB
of the 41.10 GiB total and was deliberately skipped.

### `job_events/part-?????-of-00500.csv.gz`

| # | Field | Format | Mandatory | Description |
|---|---|---|---|---|
| 1 | time | INTEGER | yes | Microseconds since trace epoch |
| 2 | missing info | INTEGER | no | Set when the record was synthesised to repair a gap |
| 3 | job ID | INTEGER | yes | Unique job identifier |
| 4 | event type | INTEGER | yes | Lifecycle transition: submit, schedule, evict, fail, finish, kill, lost, update |
| 5 | user | STRING_HASH | no | Anonymised submitting user |
| 6 | scheduling class | INTEGER | no | Latency sensitivity, 0 (least) to 3 (most) |
| 7 | job name | STRING_HASH | no | Anonymised job name |
| 8 | logical job name | STRING_HASH | no | Anonymised name stable across job restarts |

Filtering on the submit `event type` yields a job-arrival series — the quantity §2.4.1 refers to
as job arrivals.

### `machine_events/part-00000-of-00001.csv.gz`

| # | Field | Format | Mandatory | Description |
|---|---|---|---|---|
| 1 | time | INTEGER | yes | Microseconds since trace epoch |
| 2 | machine ID | INTEGER | yes | Unique machine identifier |
| 3 | event type | INTEGER | yes | Add, remove or update |
| 4 | platform ID | STRING_HASH | no | Anonymised microarchitecture or chipset |
| 5 | CPUs | FLOAT | no | CPU capacity, normalised to the largest machine in the cell |
| 6 | Memory | FLOAT | no | Memory capacity, normalised the same way |

CPU and memory are **normalised to [0, 1]** against the cell's largest machine, not absolute
cores or bytes.

### Tables not retrieved

`task_events` (13 fields), `task_usage` (20 fields), `task_constraints` (6 fields) and
`machine_attributes` (5 fields). Their field definitions are in the retrieved `schema.csv`.

---

## Google Borg ClusterData2019

**Role:** context only. **Trace key:** `google-borg`.
**Location:** `Datasets/GoogleBorg/clusterdata_2019_a/`.
**Retrieved subset:** `collection_events` (25 `.parquet.gz` objects, 784 MiB), plus
`machine_events` and `machine_attributes`; 792 MiB in the directory. Integrity is unverified —
this release ships no checksum manifest. See `PROVENANCE.md`.

Cell `a` of eight Borg cells, May 2019. Cell `a` in full is 1,374 GiB and all eight are roughly
11 TB, so only `collection_events` was taken.

**Format trap:** objects are named `*.parquet.gz` but are **plain Apache Parquet**, not gzipped.
`gunzip` fails on them; the `.gz` refers to internal page compression. Reading them needs
`pyarrow` or `pandas`. Each object is also published as `*.json.gz`, which is genuinely gzipped
newline-delimited JSON and roughly twice the size.

In the 2019 schema a *collection* is a job and an *instance* is a task. All numeric fields are
serialised as JSON strings. Times are microseconds since trace start.

### `collection_events-0000000000NN.parquet.gz`

| Field | Type | Description |
|---|---|---|
| `time` | integer (as string) | Microseconds since trace epoch |
| `type` | integer (as string) | Lifecycle transition for the collection |
| `collection_id` | integer (as string) | Unique collection (job) identifier |
| `collection_type` | integer (as string) | Job or alloc-set |
| `collection_name` | string (hashed) | Anonymised collection name |
| `collection_logical_name` | string (hashed) | Anonymised name stable across restarts |
| `priority` | integer (as string) | Scheduling priority, 0–450 |
| `scheduling_class` | integer (as string) | Latency sensitivity, 0–3 |
| `scheduler` | integer (as string) | Which scheduler handled the collection |
| `user` | string (hashed) | Anonymised submitting user |
| `start_after_collection_ids` | list | Collections that must finish first |
| `vertical_scaling` | integer (as string) | Whether Autopilot vertical scaling was enabled |

`collection_events` is the 2019 equivalent of 2011's `job_events`, so the same submit-event
filter produces a job-arrival series.

---

## Wikipedia page views

**Role:** selected — real-trace window candidate. **Trace key:** `wikipedia-pageviews`.
**Location:** `Datasets/Wikipedia/`.
**File:** `pageviews_en.wikipedia_hourly_2026-07_2026-09.csv`, 2,208 rows, 42 KB.

Per-project hourly view counts for `en.wikipedia`, July–September 2026, retrieved from the
Wikimedia REST aggregate endpoint (`all-access`, `user` agent filter, so automated traffic is
excluded). Header row present. CC0, no restriction.

| # | Field | Type | Description |
|---|---|---|---|
| 1 | `timestamp_utc` | string `YYYYMMDDHH` | Start of the one-hour bucket, UTC |
| 2 | `views` | integer | Page views in that hour across the whole project |

### Related endpoints not retrieved

- **Per-article series:** `/metrics/pageviews/per-article/{project}/{access}/{agent}/{article}/daily/{start}/{end}` — fields `project`, `article`, `granularity`, `timestamp`, `access`, `agent`, `views`. **Daily granularity only** through the API.
- **Raw bulk dumps:** `pageviews-YYYYMMDD-HHMMSS.gz`, space-separated, no header, fields `domain_code`, `page_title`, `count_views`, `total_response_size` (the last deprecated and zero in current releases). All pages for one hour, ~62 MB gzipped per hour.

**Resolution caveat.** One hour is far coarser than the per-second series this benchmark's load
generator can replay, and per-article hourly data exists only in the bulk dumps, not the API. No
finer source is held, so a window cut from this trace carries a **stated interpolation limit of
3600 s** and nothing is interpolated; the limit, not the flatness, is what keeps it off the
short-timescale path. WorldCup98 carries genuine per-request timing and this trace does not.
Measured peak-to-mean at 3600 s is 1.60 — see `../Benchmark/profiles/CHARACTERIZATION.md`.

---

## WorldCup98

**Role:** selected — real-trace window candidate. **Trace key:** `worldcup98`.
**Location:** `Datasets/WorldCup/`.
**Files:** 249 gzipped logs `wc_day<D>_<S>.gz`, days 1–92, 8.2 GB. All arrived at the byte count
the server declared and all are `gzip -t` clean; the ITA publishes no digests for these logs, so
no content hash was checked and none can be. The file count is corroborated by the provider's
own readme, held as `WorldCup/worldcup-readme.txt`. See `PROVENANCE.md` for what the committed
evidence does and does not support.

Every request to the 1998 FIFA World Cup site, 30 April – 26 July 1998, about 1.35 billion
records. **Days 1–4 are 20-byte empty files and day 5 is 1,980 bytes** — correct, not failed
downloads. Days are split into subintervals `_1` … `_11`; busy days have more parts.

### Record layout

**Not Common Log Format.** Each record is a fixed-size **20-byte** big-endian binary struct --
four `uint32` followed by four `uint8` -- decoded with the `read` tool in
`WorldCup_tools.tar.gz`, or directly. From `src/request.h`:

```c
struct request {
  uint32_t timestamp;
  uint32_t clientID;
  uint32_t objectID;
  uint32_t size;
  uint8_t  method;
  uint8_t  status;
  uint8_t  type;
  uint8_t  server;
};
```

**Record size is 20 bytes, not 16.** The four `uint32` fields account for 16 bytes and the four
`uint8` fields for a further 4. Every retrieved file's decompressed length is an exact multiple
of 20. Reading at a 16-byte stride does not fail: it silently yields misaligned values that look
like plausible records, so a decoder written against the wrong size produces garbage without
raising an error. Verified 2026-10-30 by decoding all 249 files, which gives exactly
1,352,804,107 records. That is this project's own measurement of the held files, consistent with
the trace being described in the literature as about 1.35 billion requests; no committed file
carries a provider record count to check it against, and the decoded output is not committed,
so it is not independently verifiable from this repository.

| Field | Width | Description |
|---|---|---|
| `timestamp` | uint32 | Seconds since the Unix epoch, **converted to GMT**. Site local time is GMT+0200 |
| `clientID` | uint32 | Anonymised client identifier. Stable across the whole trace: one clientID is one IP address on every day. The ID-to-IP mapping is not released |
| `objectID` | uint32 | Anonymised identifier for the requested URL. `recreate` maps these back to URLs via `file_mappings` |
| `size` | uint32 | Response size in bytes; `0xffffffff` (`NO_SIZE`) where unknown |
| `method` | uint8 | HTTP method code |
| `status` | uint8 | **Packed.** Upper 2 bits = HTTP version, lower 6 bits = status-code index |
| `type` | uint8 | Requested file type code |
| `server` | uint8 | **Packed.** Upper 3 bits = region, lower 5 bits = server within that region |

### Code mappings

From `src/definitions.h` in the tools archive.

- **`method`:** 0 `GET`, 1 `HEAD`, 2 `POST`, 3 `PUT`, 4 `DELETE`, 5 `TRACE`, 6 `OPTIONS`, 7 `CONNECT`, 8 other
- **`status` upper 2 bits (HTTP version):** 0 `HTTP/0.9`, 1 `HTTP/1.0`, 2 `HTTP/1.1`, 3 unknown
- **`status` lower 6 bits (status code index):** 0–8 → 100, 101, 200, 201, 202, 203, 204, 205, 206; 9–14 → 300–305; 15–30 → 400–415; 31–36 → 500–505; 37 other
- **`type`:** 0 `HTML`, 1 `IMAGE`, 2 `AUDIO`, 3 `VIDEO`, 4 `JAVA`, 5 `FORMATTED`, 6 `DYNAMIC`, 7 `TEXT`, 8 `COMPRESSED`, 9 `PROGRAMS`, 10 `DIRECTORY`, 11 `ICL`, 12 other
- **`server` upper 3 bits (region):** 0 `SANTA_CLARA`, 1 `PLANO`, 2 `HERNDON`, 3 `PARIS`

### Tools

`WorldCup_tools.tar.gz` unpacks to `ita_public_tools/`:

- `read` — prints records as text; does not convert objectIDs or timestamps, so it is the fastest path to a request-count series
- `checklog` — summary statistics; also serves as a transfer integrity check
- `recreate` — reconstructs Common Log Format, converting objectIDs to URLs and timestamps to dates; slower than `read`

Only `timestamp` is needed for a per-second request-count series. Note that the HP licence on the
tools permits non-commercial use only.

### Derived demand series — `WorldCup/derived/`

Produced 2026-10-30 by decoding every retrieved file; the raw archives are unchanged. Two
resolutions of the same series, both **dense**: every bucket between the first and last record
is present, and a bucket with no requests is written as a real `0` rather than omitted, so a
reader never has to decide whether a missing row means no traffic or no record.

| File | Buckets | Rows | Size |
|---|---|---|---|
| `worldcup98_requests_1s.csv` | 1 second | 7,518,579 | 100.7 MB |
| `worldcup98_requests_60s.csv` | 60 seconds | 125,310 | 1.9 MB |

| # | Field | Type | Description |
|---|---|---|---|
| 1 | `epoch_utc` | integer | Start of the bucket, seconds since the Unix epoch, UTC |
| 2 | `requests` | integer | Requests counted in that bucket |

Both resolutions sum to **1,352,804,107** requests, equal to the raw record count.
Span 893,971,817 .. 901,490,395 (1998-04-30 21:30:17 .. 1998-07-26 21:59:55 UTC), 87.0 days. 99.7% of one-second buckets are non-zero.
