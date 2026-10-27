# Epic 8 Context: Autoscaler Readiness

<!-- Compiled from planning artifacts. Edit freely. Regenerate with compile-epic-context if planning docs change. -->

## Goal

Make the Reference Benchmark measurable and controllable enough to serve as a Kubernetes RL autoscaler's test application. Today Prometheus scrapes one static ClusterIP per service, so Metrics under-reads any service above one replica; services reach full speed the instant they start, so there is no scale-out delay to measure and nothing records when a new pod becomes usable capacity; a run cannot start from a known warm baseline, and nothing stops a stray `scale` mid-run; the domain Deployments carry no CPU requests, so a CPU-based baseline such as an HPA cannot work; and monitoring has no resource bounds on a shared machine. This epic adds per-pod metrics, CPU requests and limits, bounded monitoring, a warm-up dial, a scale-out delay instrument with an HTML timeline, calibration subjects and measured presets, an autoscaler-owned flag, episode reset, and a trace replay check. It is a follow-up spec continuing the Reference Benchmark's original six epics; the Standard and Locked Definition v3 are not touched.

## Stories

Spec story `N` is sprint-status story `8.N`; commit subjects for this spec read `(Story N, spec-autoscaler-readiness)`.

- Story 8.1: Per-pod scrape discovery and per-pod rates
- Story 8.2: CPU requests and limits on domain Deployments
- Story 8.3: Prometheus limits, allowlist, retention, scrape interval
- Story 8.4: Warm-up dial with logs
- Story 8.11: Startup CPU burn with probe-derived bounds -- split out of 8.4 at that story's token gate (2026-10-27). 8.4 ships the per-request knobs, their ramps and the stage logs; 8.11 ships the dial's optional startup CPU burn, the move of the three dialled services' six probe fields into `values.yaml`, and AD-26's render-time guard bounding the burn against those fields. It does NOT own the per-request CPU cost's missing numeric ceiling, which was split off again and is tracked in `deferred-work.md` with no story.
- Story 8.5: G3 scale-out delay recorder -- narrowed 2026-10-27 at its own scope gate: it ships the per-pod event recorder, the JSONL series and `internal/warmjudge` (AD-24's one shared warmed judgement, which Story 8.9 also calls). It does NOT ship the HTML report.
- Story 8.12: G3 HTML timeline report -- split out of 8.5 (2026-10-27), the same gate that split 8.11 out of 8.4. Renders 8.5's JSONL into one self-contained HTML page; its dial-overlay view needs Story 8.7's configured curve and cannot be finished alone.
- Story 8.6: Port catalog to Java Spring Boot, Node and Python
- Story 8.7: Calibration runs, presets and dial overlay
- Story 8.8: Autoscaler-owned flag
- Story 8.9: Episode reset to a warm baseline
- Story 8.10: Trace replay check

## Requirements & Constraints

- **Per-pod truth.** Rates must be readable per pod and per service summed across pods, so no replica's traffic goes unread. Proven live: scale a service to 3 under known load and compare the summed served rate with the generator's achieved rate, tolerance set from a measured baseline, not guessed.
- **Everything new defaults off** or to today's behaviour. With the warm-up dial off, behaviour and metrics match today's exactly.
- **No invented numbers.** No tuning value (warm-up delay and ramp, warmed thresholds, CPU requests and limits, Prometheus bounds) is hard-coded; each comes from Helm config or a recorded measurement. Presets name the runs that produced them, and none ships before it is measured. CPU/memory defaults come from the metadata declaration's figures as a visible Helm default until a capacity run measures better ones.
- **Monitoring stays honest.** The scrape interval must keep at least 2 samples inside the 10s window (5s today, set for that reason), and the allowlist must never drop a series the per-pod rates or the metrics query path read — verify by diffing the series set before and after.
- **Warmed is a comparison**, judged from a pod's own p95 latency and served-rate-per-CPU against the median warm pod, with epsilon and window as configuration and no defaults. Per-pod rate alone is not a warmed signal, since connection balancing decides how traffic splits. Raw per-pod series (seconds since start and request count) are kept so thresholds re-apply offline. Pod-level events only; node provisioning delay is out of scope.
- **Reset is idempotent and guarded.** From a dirty state it leaves N ready and warmed replicas, an empty backlog and a new episode id; two consecutive resets leave the same observable state; a reset during an active run is refused.
- **Partial capability.** Reading the monitoring pods' own CPU and memory was split out of Story 8.3 into its own CLI-subcommand item in the deferred-work ledger — do not add it there.
- **Out of scope:** a seeded arrival process, the phase-2 benchmark layer, any autoscaler-specific code inside CloudBench, a Grafana dashboard or server for the report, and narrowing what `set_rate` accepts.

## Technical Decisions

- **Control-plane / data-plane split holds (AD-1).** Only the control-plane binary talks to the Kubernetes API, Helm, Prometheus's query API or tc/netem. The warm-up dial is service behaviour plus structured logs, not control logic.
- **Metric contract frozen (AD-4, AD-15, AD-16).** Names, labels, counter semantics, units (ms, req/s, millicores, MiB) and the rolling 10s window are preserved, and the existing metrics response shape is unchanged; latency stays a Histogram so quantiles compute across replicas. The dial changes how services behave, never what a metric means. No response may carry a derived health label — the warmed judgement belongs in the tool's output, not an interface response.
- **Connection recycling stays as amended (AD-3).** High-rate clients pool connections but retire each at ~1s age with a short idle timeout, implemented once in the shared HTTP client package; do not reintroduce an idle-count bound. This is why per-pod rate imbalance is expected.
- **Workload semantics stay open (AD-23).** `set_rate` keeps no upper bound and open-loop pacing is preserved; only `rate <= 0` is rejected. Each `set_rate` resets the achieved-rate measurement window — the trace replay check must account for that.
- **`scale()` is CLI-only for now (AD-2 exception).** The autoscaler-owned guard belongs in the CLI and the k8s scale path, not an HTTP handler, and reuses the existing 409 envelope (AD-13: matching status plus `{"error":{"code":...,"message":...}}`). The flag is a cluster-stored marker so it survives a control-plane restart, and its state is readable from lifecycle status. **Shipped in Story 8.8 exactly as decided, so CAP-5 is met:** the marker is the ConfigMap `k8sclient.AutoscalerOwnedConfigMapName` (`cloudbench-autoscaler-owned`) in `k8sclient.Namespace`, carrying `setAt` (RFC3339 UTC) and an optional `note`; its *presence* is the signal, so a marker whose `setAt` is missing or unparseable still reads as owned and still denies the scale. The guard sits in `k8sclient.ScaleWith` after its 404/400 validations and before `AcquireLock`, so it covers every caller of the scale path (the CLI and `cmd/scaleout-recorder --scale-to`) and a refused scale neither patches `replicas` nor churns the Lease. Set and clear are CLI-only (`control-plane lifecycle autoscaler-owned <set|clear|status>`) and idempotent; reading is unrestricted, via `StatusResult.AutoscalerOwned`/`AutoscalerOwnedSince` on both `lifecycle status` and `GET /api/lifecycle/status`. There is no `--force` override and the flag is not a transactional barrier: a scale already past the guard completes. **Boundary, carried from the 2026-10-26 adversarial review's F15:** the flag guards `scale` only. `lifecycle deploy` (or a bare `helm upgrade`) still applies whatever replica counts the chart carries, and `lifecycle teardown` removes the namespace and the marker along with it — both remain permitted while the flag is set. Stories 8.9 and 8.12 must therefore treat a deploy or a teardown during a run as a replica-mutating event this flag does not stop.
- **Helm is the only deploy path (AD-10, AD-20).** New tunables are values on the single chart; Service names stay literal and unprefixed; `replicas` stays omitted on the four domain Deployments so an autoscaler owns that field.
- **Local kind cluster, pinned node image (AD-11, AD-21), no registry.** Calibration must hold load, image-cache state and node conditions constant across runtimes.
- **Ported `catalog` runtimes live outside the production path** — a calibration directory, not in the chart's default install, reusing the Go catalog's endpoints, payloads and metric names so the generator and per-pod discovery work unchanged. Python is the no-JIT control.
- **Conventions.** Structured JSON logs to stdout, RFC3339 UTC timestamps; each warm-up state change logs pod, **`stage`** and capacity factor. Corrected 2026-10-26 during Story 8.4: the field is `stage`, from AD-24's single four-stage vocabulary (`pending`, `starting`, `ready-warming`, `warm`) shared with DRAKE AD-9 -- the earlier wording `phase` is withdrawn and no component may introduce a second set of names. Tuning configuration comes from **command-line flags plus YAML mounted into the pod and selected by one of those flags** (a warm-up table per AD-25, a load profile for `cmd/profile-runner`) and from the static Metadata ConfigMap; environment variables carry secrets only, never tuning values, so the earlier "config from environment variables" is wrong for anything this epic adds. Cite decisions as `CB AD-n` and `DRAKE AD-n`.
- **Verification.** No CI exists: run build, vet, gofmt and tests yourself from the Go module root, with `go test -race` on anything touching goroutines, channels or mutexes (the dial and the delay recorder both qualify). Build and load images before any live-cluster step.

## UX & Interaction Patterns

The scale-out delay report is one self-contained HTML page generated from the JSONL files, no server and no dashboard dependency. It is **Story 8.12's**, not 8.5's (split 2026-10-27); Story 8.5 ends at the JSONL files. It shows the capacity curve against time since start, latency and CPU against time, the per-pod created/scheduled/started/Ready/warmed timeline, the Ready-to-warmed gap as a sensitivity curve over the warmed thresholds, and (from Story 8.7) the dial's configured curve overlaid on each runtime's measured curve.

## Cross-Story Dependencies

- Story 8.1 is the foundation and blocks 8.3, 8.4 and 8.5 — per-pod rates are how everything downstream is verified.
- Story 8.4 depends on 8.1 for per-pod verification and ships the per-request dial mechanism only -- no preset values, and (corrected 2026-10-27) not the startup CPU burn or AD-26's probe-derived guard, which are Story 8.11's. Story 8.11 depends on 8.4, since it adds a key and a guard to the dial 8.4 shipped.
- Story 8.5 depends on 8.1 and 8.4, and must work against a single pod of any runtime, since 8.7 uses it as the calibration instrument. Story 8.12 depends on 8.5 for its input files and on 8.7 for its overlay view only.
- Story 8.7 depends on 8.4, 8.5 and 8.6; needs a live cluster, a pilot run to set the repeat count from observed spread, and human review of the curves before anything relies on the presets.
- Story 8.9 depends on 8.5 (its warmed judgement drives the wait step) and 8.8 (the flag detects "a run is active"). As shipped, that detection is `k8sclient.ReadAutoscalerOwnership(ctx, kubeconfigPath)` — or `ReadAutoscalerOwnershipWith(ctx, client)` against an existing client, which is the seam the fake clientset tests use. It returns an `AutoscalerOwnership{Owned, SetAt, Note}` read fresh from the cluster on every call and never cached in process; `SetAtKnown()` distinguishes a real timestamp from a marker that carries none. A read failure is returned as an error and must never be flattened into "not owned" — 8.9 should fail closed the same way the scale guard does.
- Stories 8.2, 8.8 and 8.10 are independent. Story 8.10 is a check: build nothing if the profile runner and `set_rate` hold, fix only what fails.
