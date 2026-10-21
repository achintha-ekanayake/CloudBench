---
title: 'Prometheus limits, allowlist, retention and scrape interval'
type: 'feature'
created: '2026-10-21'
status: 'done'
route: 'dispatch'
baseline_commit: '7686cbe37957321ab84616e2666264b8932949f1'
review_loop_iteration: 0
context:
  - '{project-root}/_bmad-output/specs/spec-autoscaler-readiness/SPEC.md'
  - '{project-root}/_bmad-output/planning-artifacts/architecture/architecture-CloudBench-2026-09-15/ARCHITECTURE-SPINE.md'
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** Prometheus runs unbounded on the same single machine as the application it measures: no CPU or memory requests and limits, no retention bound, every series each pod emits ingested when only three are ever read, and `scrape_interval` hard-coded at `5s` in the ConfigMap. On a shared machine that contention is neither bounded nor recorded.

**Approach:** Move Prometheus's resources, retention, series allowlist and scrape interval into `values.yaml`, keeping today's behaviour as the default, and guard the one invariant an operator can now break — the scrape interval must stay at or under half of `metricsquery`'s 10s window so `rate()` and `histogram_quantile` still see two samples.

## Boundaries & Constraints

**Always:** AD-4 metric names and semantics, AD-15 units and the 10s window, and `get_metrics`'s response shape stay unchanged. The allowlist keeps every series `metricsquery` reads — `cloudbench_requests_offered_total`, `cloudbench_requests_served_total`, `cloudbench_request_duration_seconds_bucket` — with the `service`, `le` and `pod` labels intact, and keeps `up{job=~"frontend|catalog|checkout|orders"}` reading 1 per pod. Defaults reproduce today's behaviour: `scrape_interval` renders `5s` and the allowlist is the only new ingestion filter. Run `go build`, `go vet`, `gofmt -l .` and `go test ./...` from `Benchmark/`.

**Decisions (human, 2026-10-21):** Resource defaults are a marked placeholder — 500m CPU and 512Mi memory, request equal to limit, commented "replace after the first capacity run", following Story 2's pattern for the domain services. Retention is bounded by time only (`--storage.tsdb.retention.time`, default 1h); no size cap, per this chart's AD-11 minimalism. The scrape interval is spelled `scrapeIntervalSeconds` as an integer and the render fails above the ceiling rather than clamping.

**Never:** No change to the Standard, the Locked Definition or the five interfaces' response shapes. No edit to `metricsquery`'s queries or the `window` constant. No `resources` on the datastores, the control plane, metrics-server or the fault daemon (chart-wide pass stays deferred). No Prometheus self-scrape job, no persistent volume for the TSDB, no Grafana. **Monitoring's own CPU and memory read is out of scope** — split out at planning time into its own CLI-subcommand story, logged in `deferred-work.md`; CAP-7 is therefore only partly covered here.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| Default render | no overrides | `scrape_interval: 5s`; Prometheus has 500m/512Mi requests and limits and `retention.time=1h`; allowlist keeps the 3 read series | N/A |
| Override interval | `prometheus.scrapeIntervalSeconds=3` | renders `3s`; still ≥2 samples per 10s window | N/A |
| Interval too coarse | `prometheus.scrapeIntervalSeconds=15` | render fails naming the 10s window | Helm `fail`, no release |
| Interval not positive | `prometheus.scrapeIntervalSeconds=0` | render fails | Helm `fail`, no release |
| Override resources | `prometheus.resources.limits.cpu=1` | only Prometheus changes; domain services untouched | N/A |
| Allowlist applied | live scrape | the 3 read series present; `go_*`, `process_*`, `promhttp_*`, histogram `_sum`/`_count` absent | N/A |
| Config changed | `helm upgrade` altering only the scrape config | Prometheus pod rolls so the new config takes effect | N/A |

</frozen-after-approval>

## Code Map

- `Benchmark/deploy/helm/cloudbench-benchmark/values.yaml` -- `prometheus:` block (image, port only) gains `resources`, `retentionTime`, `scrapeIntervalSeconds` and the allowlist. Its block comment is stale twice over: says "static-scrape" (now pod discovery, Story 1) and "No metrics-server here" while `metricsServer:` sits below it. Story 2's per-service `resources` blocks are the shape to copy.
- `Benchmark/deploy/helm/cloudbench-benchmark/templates/prometheus-config.yaml` -- `global.scrape_interval` hard-coded `5s` (reasoning in its comment); four near-identical jobs, each with three `keep` rules and the `pod` relabel. The allowlist goes in as `metric_relabel_configs` per job; the render-time guard belongs at the top of this file.
- `Benchmark/deploy/helm/cloudbench-benchmark/templates/prometheus-deployment.yaml` -- container has `args` (`--config.file` only) and no `resources`. Add the retention flag and `resources`, plus the `checksum/config` pod annotation. Its comment claims "not durable retention", which this story changes.
- `Benchmark/internal/controlplane/metricsquery/metricsquery.go` -- `window = "10s"` at ~:40 and its doc comment at ~:32 cite the chart's literal `5s`; reword to name the guarded relationship instead. Do not touch the queries. This is the only package reading Prometheus, and the three series above are its complete read set (`_bucket` only, never `_sum`/`_count`).
- `Benchmark/internal/controlplane/metricsquery/metricsquery_test.go` -- `TestWindow_Is10Seconds` (~:181) comment says the interval is "currently 5s, pinned separately in chart_test.go"; same reword.
- `Benchmark/internal/controlplane/k8sclient/chart_test.go` -- `TestLoadEmbeddedChart_PrometheusScrapeConfig` (~:1000) pins `scrape_interval == "5s"` and asserts exactly 3 keep rules per job; `prometheusScrapeConfig` (~:969) needs a `metric_relabel_configs` field. `renderChartWithValues` (~:27) is the override helper, `TestLoadEmbeddedChart_DomainServiceResourcesOverride` (~:637) the override-test pattern, `TestLoadEmbeddedChart_MetricsServerFlags` (~:1225) the args-pinning pattern.
- `_bmad-output/implementation-artifacts/deferred-work.md` -- the Prometheus-`resources` entry (:54) and the `checksum/config` entry (:58) are both closed by this story; mark them resolved. The self-scrape entry (:62) stays open and is explicitly not in scope.
- `_bmad-output/specs/spec-autoscaler-readiness/stories.yaml` -- story 3's `description`/`invoke_dev_with` still promise the monitoring-usage read; narrow them to match the split.

## Tasks & Acceptance

**Execution:**
- [x] `values.yaml` -- add `resources`, `retentionTime`, `scrapeIntervalSeconds` and the allowlist under `prometheus:`; fix the two stale claims in its block comment -- one visible, overridable place for every bound.
- [x] `templates/prometheus-config.yaml` -- render `scrape_interval` from values behind a guard that fails the render outside 1..5 seconds; add `metric_relabel_configs` keeping the allowlisted series -- bounded ingestion that cannot silently break `get_metrics`.
- [x] `templates/prometheus-deployment.yaml` -- render `resources` and the retention flag from values; add the `checksum/config` annotation -- without it a config-only `helm upgrade` never rolls the pod and the new values never take effect.
- [x] `metricsquery.go`, `metricsquery_test.go` -- reword the two comments citing the chart's literal `5s` -- the relationship is now guarded, not coincidental.
- [x] `chart_test.go` -- tests for the I/O matrix: default render pins `5s`, the retention flag, both resource figures and the allowlist; an override changes only Prometheus; `scrapeIntervalSeconds` of 15 and of 0 both fail to render; the allowlist contains every series `metricsquery` reads; the `checksum/config` annotation is present and derived from the ConfigMap.
- [x] Live check on a kind cluster -- after `helm upgrade`, confirm the Prometheus pod rolled, `up{job=~"frontend|catalog|checkout|orders"}` still reads 1 per pod, the three read series are present and `go_goroutines` is gone, and `get_metrics` is unchanged at 3 replicas -- record the result in Implementation Notes.
- [x] `deferred-work.md`, `stories.yaml` -- mark the two closed entries resolved; narrow story 3's text to the split scope -- stop the directing artifact asserting something false.

**Acceptance Criteria:**
- Given the chart is rendered with defaults, when Prometheus's manifests are inspected, then CPU and memory requests and limits, a retention bound, a `5s` interval and the series allowlist are all present and all sourced from `values.yaml`.
- Given a live cluster with a domain service at 3 replicas under load, when `get_metrics` is compared before and after this change, then every field is unchanged and `up` still reads 1 per pod.

## Implementation Notes

Named `prometheus.metricAllowlist` (a list of metric names, joined into one anchored `keep` regex) and `prometheus.retentionTime` (a duration string, passed straight to the flag); `scrapeIntervalSeconds` is the integer the Decisions section specified. All render-time validation lives in one block at the top of `prometheus-config.yaml`, including `retentionTime`'s, whose flag is rendered in `prometheus-deployment.yaml` -- an unparseable duration's only other symptom is a CrashLoopBackOff after a successful rollout. The guards reject: a `scrapeIntervalSeconds` that is not a whole number (`"5s"` is the likely mistake, since every neighbouring knob is a duration) or is outside 1..5; an allowlist that is empty, that omits any series `metricsquery` reads, or whose entries are not literal metric names (`.*` would restore the unbounded ingestion this story exists to stop, and an empty entry makes the anchored regex match nothing); and a `retentionTime` that is not a Prometheus duration. Each message names `templates/prometheus-config.yaml`, because Helm attributes a `fail` to whichever template was rendering when it fired -- usually `prometheus-deployment.yaml`'s `checksum/config` include, a file with no guard in it.

Tests, all in `chart_test.go`: a new `renderChartExpectingError` helper (the counterpart to `renderChartWithValues`, returning the render error instead of failing), `TestLoadEmbeddedChart_PrometheusBoundsFromValues` (default 500m/512Mi and `--storage.tsdb.retention.time=1h`, exact arg list so a `retention.size` flag is also a failure, plus an override proving nothing is hard-coded), `..._PrometheusResourcesOverrideIsIsolated`, `..._PrometheusScrapeIntervalOverride`, `..._PrometheusScrapeIntervalGuard` (15, 6, 0, -1), `..._PrometheusAllowlistOverride`, `..._PrometheusAllowlistGuard` (empty list, empty entry, two pattern entries, two kinds of missing read series), `..._PrometheusRetentionGuard`, `..._PrometheusAllowlistCoversMetricsquery`, and `..._PrometheusConfigChecksumAnnotation`; the existing `..._PrometheusScrapeConfig` gained the per-job allowlist assertions. Every guard test also asserts the error names the file holding the guard, since that is the one thing a substring match on the explanation would not catch.

The allowlist test deliberately does not trust a hard-coded list: it scans `internal/controlplane/metricsquery`'s non-test sources for `cloudbench_*` names and requires the chart to keep each one and nothing more, so adding a query there fails the chart test until the series is allowlisted. It strips `//` comment text first, so naming a series in prose in that package (which `window`'s own doc comment does) cannot fail a chart test in another package; verified both ways -- a prose mention passes, a real added query fails with the series named.

Mutation-checked: replacing the interval range condition with `if false` fails all four interval sub-cases; deleting the allowlist guard block fails all six allowlist sub-cases; writing the three names into `regex:` as a literal fails `..._PrometheusAllowlistOverride` on all four jobs.

Verification: `go build`, `go vet`, `gofmt -l .` and `go test ./...` all clean from `Benchmark/`. The spec's `helm template` check could not be run as written -- no `helm` CLI exists on this machine; the chart is only ever rendered through the embedded Helm SDK, which is what `..._PrometheusScrapeIntervalGuard` drives, so the guard is covered by the test rather than the command. The rendered `prometheus.yml` was additionally validated with the real parser: `promtool check config` inside `prom/prometheus:v3.14.0` reports SUCCESS.

Live check (kind `cloudbench`, 2026-10-21), full, no reinstall needed this time -- `lifecycle deploy` upgraded in place:

- Before: `frontend` scaled to 3, workload at 200 req/s (achieved 199.6-199.9). `get_metrics("frontend")` read p50 2.5 / p95 4.75 / p99 4.95 ms, error_rate ~0, offered and served oscillating 151-237 around 200 (rate() over a 10s window against 5s scrapes across 3 pods is noisy; this is the pre-existing character, not a change). `up{job=~"frontend|catalog|checkout|orders"}` = 6 series, all 1. TSDB head: 398 series. `go_goroutines` present on all 6 pods, `promhttp_metric_handler_requests_total` 18, `process_cpu_seconds_total` 6, histogram `_sum`/`_count` 10.
- After the upgrade: the Prometheus pod rolled (`prometheus-8c95dd6c4-bmnjg` -> `prometheus-746c467c97-mp7jn`, age 12s) -- the `checksum/config` annotation worked, and its live value is byte-identical to the sha256 the chart test computes. The Deployment carries `--storage.tsdb.retention.time=1h` and 500m/512Mi requests and limits; `frontend` stayed at 3 replicas across the upgrade. `/api/v1/status/config` shows `scrape_interval: 5s` and 4 `metric_relabel_configs` blocks with the anchored three-name regex.
- After, series: `up{job=~...}` still 6, all 1, and `scrape_duration_seconds` still 6 -- this is the live confirmation the Design Notes asked for, that `metric_relabel_configs` does not touch the synthetic per-target series, which no documentation stated either way. The three read series are all present per pod (36 `_bucket` series for frontend = 12 buckets x 3 pods). `go_goroutines`, `process_cpu_seconds_total`, `promhttp_*` and the histogram's `_sum`/`_count` are all gone (0 series each). TSDB head fell from 398 to 100 series.
- After, `get_metrics("frontend")` over five readings 10s apart at the same 200 req/s: p50 2.5 / p95 4.75 / p99 4.95 ms unchanged, error_rate 0 to 0.001, offered and served 155-209 around 200 -- same fields, same values, same spread as before. `get_resource_usage` still read 125 millicores / 23 MiB / 3 desired / 3 ready (AD-17's separate path, untouched). Prometheus's own usage under this load was 4m CPU / 31Mi, well inside the new placeholder bound -- a data point, not a capacity run.
- Cleanup: workload stopped, `frontend` scaled back to 1, port-forwards closed. The cluster is back to its pre-check state with the new chart installed.

Scope note: `deferred-work.md`'s self-scrape entry stays open and gained one line, because this story created an interaction with it -- a self-scrape job copied from an existing one would inherit the allowlist and ingest nothing, so it needs its own `metric_relabel_configs` or none.

## Spec Change Log

## Review Triage Log

Review round 1 (2026-10-22). Reviewers: Blind Hunter (14 findings), Edge Case Hunter (12), Verification Gap (2 pre-verified + 2 other) — 30 filed, grouped into the 19 entries below: 13 patched, 3 deferred (4 ledger entries, counting the `ephemeral-storage` bound folded into the retention row), 1 rejected, 2 refuted. No `intent_gap` or `bad_spec`, so no loopback and `review_loop_iteration` stays 0. Every structural claim was re-verified in the reviewing session with render probes against an isolated copy of the module, and re-probed after the patches: all 15 cases (5 allowlist, 3 retention, 3 interval, 4 valid renders) behave as the table says, and every guard names `prometheus-config.yaml`.

- **Guards too weak (3).** The allowlist guard checked only emptiness, so `["",""]`, `[".*"]` and `["cloudbench_.*|go_.*"]` all rendered -- the first dropping every series, the others restoring unbounded ingestion. `retentionTime` had no validation at all (`30`, `""`, `bogus` all rendered into a flag Prometheus exits on). A non-integer `scrapeIntervalSeconds` was mis-reported: `"5s"` failed as `= 0` and `2.7` silently truncated. Fixed by requiring literal metric names and metricsquery's full read set, validating `retentionTime` against a Prometheus duration, and rejecting a non-whole interval while quoting the raw value as given. All three were re-probed after the fix.
- **Error attribution (1).** Helm reported every `fail` at `prometheus-deployment.yaml:42:28`, the `checksum/config` include site. Each message now names `templates/prometheus-config.yaml`, and each guard test asserts it does.
- **Test gaps (3).** The allowlist had no override test (a hard-coded `regex:` passed the whole suite) and its guard was never exercised (deleting it left the suite green); the interval guard did not check which file the error named; the metricsquery scan matched comments as well as code. All closed, and the first two mutation-checked.
- **Stale or one-sided comments (5).** `values.yaml` claimed nothing had measured Prometheus (this story's own live check recorded 4m CPU / 31Mi at 200 req/s), read as though `1h` retention were exact (Prometheus's 2h block floor puts effective retention nearer 2-3h), justified the 1s interval floor without the `scrape_timeout` collapse that makes 1s risky against 6+ pods, and documented the allowlist only in metricsquery's direction while DRAKE AD-22 states the rule as the series the benchmark and its consumers need -- it is a floor, not a ceiling, and a DRAKE-needed series belongs in both the list and the test's expectation. In `prometheus-config.yaml` the allowlist explanation sat only on the `frontend` job; the other three now carry a back-reference.
- **Duplication (1).** `..._PrometheusScrapeConfig` still inlined the ConfigMap-to-`prometheus.yml` unmarshal that `promConfigYAML` had replaced; it now uses the helper. The per-job `len(...) != 1` assertions were left as-is, as the compensating control.
- **Directing artifact (1).** `SPEC.md` CAP-7 still asserted the monitoring-usage read that the planning-time split removed; it now carries a one-line pointer to the deferred-work item beneath the unchanged intent and success text.

Note on the live check: it was run against the pre-review render. The guard round changed only render-time validation and comments, so the installed ConfigMap differs from the current template by comment text alone (which does move `checksum/config`, so the next `deploy` will roll Prometheus once more). The rendered config was re-validated with `promtool check config` after the changes: SUCCESS.

Reviewers: Blind Hunter (14 findings), Edge Case Hunter (12), Verification Gap (2 + 2 other). All structural claims re-verified in this session with render probes against an isolated copy of the module; the project tree was not used as a probe target.

| Finding | Verdict | Route / evidence |
|---|---|---|
| Allowlist guard checks emptiness, not the invariant: `["",""]` renders `regex: "\|"` (all series dropped), `[".*"]` restores unbounded ingestion -- both pass the guard (BH4, EC1, EC2, EC11) | medium | patch: verified by probe; require the three read names present and each entry to be a literal metric name |
| `retentionTime` has no validation: `30`, `""` and `"bogus"` all render, Prometheus then exits on flag parse with no render-time signal (BH6, EC5, VG-other-1) | medium | patch: verified by probe; add a Prometheus-duration format guard |
| Allowlist regex never proven to come from `metricAllowlist` -- a template with the three names hard-coded passes the whole suite (VG1, BH5, EC12) | medium | patch: pre-verified by the layer's own mutation (all four `regex:` lines replaced by a literal, suite still green) |
| Empty-allowlist guard has no test -- deleting the guard block leaves the suite green (VG2, BH5) | medium | patch: pre-verified by the layer's own mutation; the Implementation Notes' mutation check covered the interval guard only |
| Both guards report `prometheus-deployment.yaml:42` -- the `checksum/config` include site -- not the template that contains the guard (BH1) | medium | patch: verified by probe; an operator is sent to a file with no guard in it |
| A non-integer interval is reported as `= 0` (`"5s"`, `"abc"`), and `2.7`/`5.9` truncate silently to `2s`/`5s` with no error (BH2, BH3, EC3) | low | patch: verified by probe; fails safe and any value <=5 still satisfies the 2-sample invariant, but the message names a value the operator never typed. Likely to be met, since every neighbouring knob is a duration |
| The metricsquery source scan matches `cloudbench_*` in comments too, so a documentation-only edit there fails a chart test in another package (BH8, EC9) | low | patch: confirmed the scan reads whole file bytes; smallest fix is stripping `//` comments, not a go/parser rewrite |
| `values.yaml` says "nothing has yet measured what Prometheus actually needs" while this story's own live check recorded 4m CPU / 31Mi (BH9) | low | patch (comment only): the 500m/512Mi figures are a human decision (2026-10-21) and are not changed; the over-reservation question is surfaced to the human instead |
| Retention comment overclaims: 1h is below Prometheus's 2h block floor, and no `ephemeral-storage` bound exists although the TSDB sits on the container filesystem (BH10) | low | patch for the 2h note; the `ephemeral-storage` bound is new scope -> deferred |
| `SPEC.md` CAP-7 still asserts the monitoring-usage read that the split removed, while `stories.yaml` and `deferred-work.md` were narrowed (BH11) | medium | patch: confirmed at `SPEC.md:41-43`; exactly the AGENTS.md directing-artifact pitfall, fixed in the siblings but not the top artifact |
| The 1s lower bound is unexamined and no explicit `scrape_timeout` is set, so Prometheus collapses the timeout to the interval (BH12, EC4) | low | patch (documentation): the new knob's lower bound is this story's to explain; default 5s is unchanged |
| The allowlist test forbids anything beyond metricsquery's read set, while the DRAKE spine states the rule as "the benchmark and DRAKE" (VG-other-2) | low | patch (one line): record that a DRAKE-needed series must be added here too |
| `promConfigYAML` was extracted but `..._PrometheusScrapeConfig` still inlines the same unmarshal; the allowlist comment sits only on the `frontend` job (BH14) | low | patch: direct correction; the per-job `len(...) != 1` assertions are the compensating control and stay |
| The `5` ceiling is coupled to `metricsquery.window` only by prose (BH7) | false | `TestWindow_Is10Seconds` pins `window == "10s"` exactly and runs under `go test ./...`, so the window cannot change without a test failure |
| The old "comfortably above 2x" margin was lost; the guard now sanctions `interval == window/2` (EC10) | false | 10s against 5s was already exactly 2x before this story -- 5s is the value the chart has shipped since Story 4.2, so no margin was removed |
| `prometheus.resources` set to a non-map renders an invalid manifest the apiserver rejects mid-deploy (EC6) | low | rejected: an operator passing a scalar where the values document a map is unlikely in everyday use, and the fix adds a `kindIs` branch rather than correcting anything |
| A config-changing deploy discards the TSDB, so `get_metrics` reads zeros for ~2 intervals afterwards, indistinguishable from idle (BH13, EC7) | medium | deferred: real and caused by the checksum roll, but the fix is a new capability (the control plane reporting that Prometheus restarted), beyond this story |
| An OOMKill against the new 512Mi limit is invisible, since metricsquery maps absent series to 0 rather than an error (EC8) | medium | deferred: the fix is the already-open self-scrape job or new error semantics in metricsquery, both out of this story's scope |
| `Benchmark/README.md` and `ARCHITECTURE.md` document none of the four new operator-facing knobs (BH closing note) | low | deferred: matches the profile-runner documentation precedent already in the ledger |


## Design Notes

The guard is the point of this story, not the values. `metricsquery.window` is `10s` and `rate()`/`histogram_quantile` need two samples inside it, so the interval's ceiling is `5s` — exactly today's value, which is why the default is "no change" and the guard is "no regression". Expressing the value as `scrapeIntervalSeconds: 5` (an integer, rendered as `{{ ... }}s`) rather than a duration string is deliberate: Helm has no duration parser, so an integer is the only form a template can compare against the ceiling. Failing the render rather than clamping is deliberate too — a silently clamped interval is how the original under-sampling bug would come back.

The allowlist is a per-job `metric_relabel_configs` `keep` on the three read metric names. Prometheus applies `metric_relabel_configs` to scraped samples only, so the synthetic `up` and `scrape_*` series are expected to survive it — but the Prometheus configuration docs do not state this either way and no authoritative source was found, so it is verified on the live cluster rather than assumed; `up{job=~...}` is a documented contract surface in both `prometheus-config.yaml`'s comment and Story 1's spec. Dropping `go_*` and `process_*` removes the only per-pod Go runtime visibility from Prometheus, which nothing reads today and which AD-17 serves from metrics-server anyway.

With no persistent volume, rolling the pod on a config change discards the TSDB, so retention bounds growth within a pod's life, not across restarts — the right trade, since a config value that never takes effect is worse than a gap in a local-cluster TSDB.

## Verification

**Commands:**
- `cd Benchmark && go build ./... && go vet ./... && gofmt -l . && go test ./...` -- expected: all pass, `gofmt -l` prints nothing.
- `helm template Benchmark/deploy/helm/cloudbench-benchmark --set prometheus.scrapeIntervalSeconds=15` -- expected: fails with the window message.

**Manual checks (if no CLI):**
- On a kind cluster: `helm upgrade --install`, confirm the Prometheus pod restarted, then query Prometheus for the three kept series, for `up{job=~"frontend|catalog|checkout|orders"}`, and for a dropped series such as `go_goroutines`. No live cluster is available in every session; record if skipped.
