# Rubric Walker Review — ARCHITECTURE-SPINE 2026-10-26 changes

- **Lens:** rubric walker (good-spine checklist), BMad Reviewer Gate
- **Target:** `_bmad-output/planning-artifacts/architecture/architecture-CloudBench-2026-09-15/ARCHITECTURE-SPINE.md`
- **Scope judged:** the 2026-10-26 changes only — AD-24, AD-25, AD-26; the new AD-3 bullet (connection creation rate limit) and AD-23 bullet (generator-wide in-flight bound); the amended "State & cross-cutting" Consistency Conventions row; four new SPEC-autoscaler-readiness Capability Map rows plus the scope note; two new Deferred entries (memory knob, per-request spread).
- **Level below:** Epic 8's 10 stories (`_bmad-output/specs/spec-autoscaler-readiness/epics.md`), of which 8.1–8.3 are **done** and 8.4–8.10 are backlog (`sprint-status.yaml:88-97`).
- **Verdict:** **PASS WITH FINDINGS** — the three new ADs each fix a real divergence point and are well above the "intention, no condition" bar in most of their text, but one safety bound is arithmetically wrong against the chart it says to compute from, one mandated knob is undefined, the measured-warm judgement has no data path, and the AD-23 bullet reverses a deliberate, documented code decision without stating its cost.

---

## 1. Does each new AD fix a real divergence point for Epic 8?

Yes, all three do, and they are the right three:

- **AD-24** closes the single worst divergence in the epic: Story 8.4 (dial) and Story 8.5 (tool) would each have produced a definition of "warm", and Story 8.9's reset precondition a third. Making measurement the sole authority and the dial's transition a *declared marker the report overlays* is the correct shape — it is also the only form that survives the dial being off during real autoscaler runs, which the AD says explicitly.
- **AD-25** closes a genuinely subtle one: a slowdown knob chosen independently per story could have moved latency only, which would read as *warm* to both AD-24's served-rate-per-CPU test and DRAKE AD-9. Mandating per-request CPU as the primary mechanism, forbidding request-time-alone, and deriving the cost from the pod's own EWMA rather than a configured throughput constant are all real, checkable constraints.
- **AD-26** closes a cross-story constant: a single shared startup-burn guard across three services with budgets of ~25s and ~85s. The "compute from the chart, not assert" instruction and the one-named-template rule are the right enforcement shape, and the third-instance cross-reference to Epic 2 Finding A / Epic 3 Finding A is exactly the AGENTS.md pitfall being honoured.

### Real divergence points missed

**M1 — The CAP-3 tool's own location and layering (high).** Every other Capability Map row names a package. The CAP-3 row says only "the scale-out delay tool". AD-1 states that *only the control-plane binary* may call the Kubernetes API, and this tool's whole job is reading per-pod created/scheduled/started/Ready events from that API plus per-pod CPU. Nothing in the 2026-10-26 set says whether the tool is a control-plane subcommand, a `cmd/` client of the control-plane, or a separate binary with its own client-go — so AD-1 is left either violated or silently amended. Stories 8.5, 8.7 and 8.9 all consume this tool and will each assume an answer.

**M2 — No per-pod CPU read exists, and AD-17 is cited as if it supplied one (high).** AD-24's judgement is "the pod's own p95 latency and served-rate-per-CPU against the median warm pod". p95 per pod is now available (8.1 added a `pod` label via Prometheus pod discovery). Per-pod CPU is not: `GetResourceUsage` **sums** CPU and memory across every pod backing a service (`Benchmark/internal/controlplane/k8sclient/resourceusage.go:124-134`) and reports one `CPUMillicores` figure per service. The Capability Map governs CAP-3 with AD-17, which is that summed path. No new AD adds a per-pod resource read, so the denominator of the epic's central judgement has no owner.

**M3 — The stage machine's dynamics (high).** AD-24 fixes the vocabulary and the authority, but is silent on:
- *Monotonicity / hysteresis.* May a measured `warm` pod return to `ready-warming`? It will: p95 spikes under AD-14 `cpu-stress`, a Redis flush, or a noisy neighbour. The dial side is explicitly monotone ("emitting one transition to `warm`"); the measured side has no rule, so 8.5's tool and 8.9's reset wait-step will flap differently.
- *No reference pod.* "The median warm pod" is undefined at N=1, at a scale from 0, and when every pod is warming at once — which is precisely CAP-4's episode reset from a dirty state and precisely CAP-8's single-pod calibration runs ("the same tool measures a single pod of any runtime").
- *No `terminating` stage,* while "No component introduces a fifth stage" forbids adding one; CAP-4's reset scales down from a dirty state.

**M4 — The warm-up log schema (medium).** AD-24 fixes the stage *names*; the Conventions row fixes the *payload* loosely ("the stage, the capacity factor and the pod name"). Not fixed: the JSON key names, and what counts as a state change. SPEC CAP-2 requires "each warm-up state change is logged" and calls the field **phase**; the spine calls it **stage**. Since AD-24 declares the dial's whole life to be one stage with one transition, CAP-2's "each state change" has no referent in the spine's own vocabulary — the table-point crossings are demoted to "sub-detail" with no schema. Any consumer parsing these logs is left guessing.

**M5 — CAP-4's mechanics (medium).** CAP-4 is mapped and bound by AD-24, but only on what "warm" means. Unaddressed: whether reset is HTTP or CLI (AD-2 plus its `scale()` exception), whether it takes AD-10's per-release in-process lock, what status code "a reset requested while a run is active" returns (AD-13 gives the envelope but not the choice), and where the episode id lives — Story 8.8's autoscaler-owned flag is explicitly a *cluster-stored marker so it survives a control-plane restart*, and the episode id has the same requirement with no decision recorded. Stories 8.8 and 8.9 will diverge.

**M6 — CAP-8's calibration subjects (medium).** The spine claims CAP-8 is covered ("preset tables + CAP-3's dial-versus-measured overlay"), but that is only the second half. Story 8.6 ports `catalog` to Java Spring Boot, Node and Python. Three inherited ADs bear directly on that and none is amended or excepted:
- AD-6: "No service is added or removed without a new AD."
- AD-4: "Every domain service **imports the shared `metricsmw` middleware**" with exactly those three metric names and the `service`/`route` labels — a Java/Node/Python service cannot import a Go package, so AD-4's *mechanism* cannot hold for the calibration subjects even though CAP-8's whole method depends on their metric names and label meaning matching.
- AD-21: a fixed 5-Go-binary image scheme (`cloudbench/<service>:dev`).
- 8.1's Prometheus discovery additionally keeps pods on `app.kubernetes.io/name` + a container port named `http` + phase Running (`prometheus-config.yaml:97-110`), which the ported pods must satisfy to be scraped at all.
The only record of any of this is the epic-8 context's "outside the production path" line. CAP-8 should be marked partly covered, as CAP-7 already honestly is.

---

## 2. Is every new Rule enforceable, and does it prevent its stated divergence?

### AD-24 — mostly yes
"Measurement is the sole authority", the closed four-stage list, "no fifth stage", "no health classification from a stage" are all checkable. The gaps are M2 (no data path for the judgement), M3 (no dynamics) and M4 (no schema). One further boundary is missing: AD-16 forbids a *derived state label* in Metadata/Metrics responses, and a warmed judgement is exactly that. The epic-8 context draws the line ("the warmed judgement belongs in the tool's output, not an interface response"); AD-24 does not, even though it binds CAP-4, whose success criterion is "the application reports N ready and **warmed** replicas". Where a stage may appear is the decision AD-24 should own.

### AD-25 — enforceable where it speaks, but one mandated knob is missing
- Checkable: last table point must be `1`; factor is the lower of the two axes; CPU cost derived from an EWMA of the inner handler's duration excluding the dial's burn; request-time knob never configured alone; never changes a status code; every value from Helm; dial-off renders byte-for-byte today's manifests.
- **F-A (high) — the startup CPU burn is never defined.** AD-25's Rule admits exactly two knobs (per-request CPU, mandatory; request-time, optional), and the new Deferred memory entry restates "AD-25 admits CPU and request-time costs only". But SPEC CAP-2 requires "plus an optional startup CPU burn", Story 8.4 implements one, and **AD-26 exists entirely to bound it** ("Any warm-up setting that can consume CPU **before** or during serving"). The spine therefore guards a knob it never admits. Likewise the **startup delay**, which CAP-2 names as a first-class control, appears in the spine only as AD-24's parenthetical "sub-detail": its semantics (is the factor clamped to the table's first point and the ramp clock deferred, as Story 8.4 chose? or does the ramp clock run through it?) are a cross-story decision, because Story 8.7's overlay must reconstruct the same curve from the same table.
- **F-B (medium) — "the dial sits inside `metricsmw`" plus "probe and scrape routes never pass through it" is not one checkable condition, because the three wirings differ.** `cmd/frontend/main.go:90-94` wraps the *whole* mux (`metricsmw.New("frontend")(mux)`), so `/healthz` and `/metrics` are inside that boundary and a dial placed there sees them; `catalog`/`checkout` register probes on `withProbes`' own mux outside the wrapped handler. `metricsmw.excludedRoutes` (`internal/metricsmw/metricsmw.go:31-35`) already names `/healthz`, `/readyz`, `/metrics` and documents exactly this asymmetry. The spine should name the boundary (reuse `excludedRoutes`, or wrap only domain routes — Story 8.4 chose the latter for frontend by factoring out `newMux`); as written, two implementers place the dial in two places with different probe exposure.
- **F-C (low) — the AD-25/DRAKE tension is unrecorded.** AD-25's Prevents optimises for "DRAKE AD-9's per-pod-served-rate detection", while SPEC-autoscaler-readiness' own Constraints say "Per-pod rate alone is not a warmed signal (CB AD-3)" and AD-3's measured imbalance (2.3× worst at 1s lifetime) is why. The CPU-cost mechanism happens to move latency too, so the outcome is fine — but the spine honours a detection mechanism its companion spec declares unreliable without saying so.

### AD-26 — the Rule is enforceable but its bound is wrong
- **F-D (high, factual) — the formula overestimates the probe budget by one period, and contradicts the chart it mandates computing from.** AD-26 prescribes `initialDelaySeconds + failureThreshold × periodSeconds` and states ~35s for `frontend` and ~95s for `catalog`/`checkout`. The kubelet begins probing at `initialDelaySeconds` and restarts on the *n*-th consecutive failure, so the real runway is `initialDelaySeconds + (failureThreshold − 1) × periodSeconds` = **25s** and **85s**. The chart's own comment says so: `catalog-deployment.yaml:92-93` — "65s + 2*10s = 85s of runway, 25s of margin past that 60s worst case" (same in `orders-deployment.yaml:84-85`). A guard derived from the spine's formula permits a burn 10s past the real budget — i.e. it admits exactly the crash loop AD-26 was written to prevent, on the service with the least headroom (`frontend`, 25s real vs 35s asserted).
- **F-E (high) — the bound is time-shaped while the mandated mechanism is load-shaped.** AD-25's primary knob is *per-request* CPU cost, alive for the whole ramp. AD-26 bounds only settings "before or during serving" against a *startup* probe budget, which is a single `initialDelaySeconds` window. A per-request burn at 1000 req/s against a 250m CPU limit (`values.yaml` defaults request == limit from `metadata.yaml`) can starve probes at t=200s of a 600s ramp, with every AD-26 guard satisfied. The hazard is CPU *share*, not elapsed time, and nothing in the Rule bounds share.
- **F-F (medium) — readiness is unguarded.** AD-26 names only the liveness probe. `catalog`/`checkout` readiness checks real dependencies on `/readyz` with `initialDelaySeconds: 2, periodSeconds: 5`; a burn that starves that flaps the pod out of the Service's endpoints. AD-24 asserts "a dialled pod is Ready from its first instant" — a readiness flap falsifies that and corrupts the Ready→warmed gap CAP-3 exists to measure.
- **F-G (medium) — "never a figure typed into the guard" is unsatisfiable for `frontend` as the chart stands.** `frontend-deployment.yaml:50-55` renders no `failureThreshold`; AD-26 itself has to say "the default `failureThreshold: 3`". A guard that "computes from the chart" cannot read a field the chart does not render, so it must carry the literal 3 — which its own Rule forbids. Fix by rendering `failureThreshold` explicitly on frontend's liveness probe (making all three services symmetric) and then forbidding constants.
- Positive: "all guards in one named template", "every guard message names the file holding it", and "a chart test pins each guard's bound to the probe fields the same chart renders" are all enforceable and have precedent — `prometheus-config.yaml`'s guard style and `internal/controlplane/k8sclient/chart_test.go`'s rendering harness (e.g. `TestLoadEmbeddedChart_PrometheusScrapeIntervalGuard:1428`).

### AD-3's new bullet — the weakest of the set
- **F-H (high) — the Rule rests on a number that is not what it says it is.** The bullet requires the cap be "at or below the measured per-pod sustainable dial rate this AD already records (~470/s) … derived from that measurement, never a constant typed into the client". Provenance: `deferred-work.md:165` derives ~470 arithmetically from the *client's* ephemeral-port budget — 28,232 ports, 60s `TIME_WAIT`, `tcp_tw_reuse=2` (loopback only) — "roughly 470 new connections/s sustainable **per destination**". `httpclient.go:35` repeats it as what "a pod can sustain". The epic-7 retrospective lists it among "claims no test pins" (A38) and its open question #1 is literally "Is the ~470/s per-pod dial budget a real constraint or a measured observation?… Settling it needs a live run at a saturating rate against a fast target — which is also the one regime the epic never measured." Calling it "the measured per-pod sustainable dial rate" and then mandating derivation from it launders an unverified arithmetic figure into a MUST.
- **F-I (high) — no behaviour on cap, which is where the real divergence is.** The Rule says a cap MUST exist but not what happens when it binds. The three plausible choices have incompatible consequences for other ADs: *block the dial* adds latency, which contaminates AD-24's p95-based warm judgement and AD-25's latency curve; *fail the request* raises error rate, which AD-25 forbids as a warm-up signal and AD-4 counts as not-served; *reuse an over-age connection* weakens AD-3's own lifetime bound and its scale-out purpose. This is precisely a "states an intention, gives no checkable condition" Rule for the half that matters.
- **F-J (high) — scope ambiguity, and `frontend`'s own client is omitted.** "Total new connections per second" is ambiguous between per-client and per-destination, while the underlying budget is per destination. The bullet binds "every client this Rule binds" but analyses only `workloadgen`. `cmd/frontend/main.go:110` sets `downstreamMaxIdleConnsPerHost = 1000` against **two** hosts (catalog and checkout) → up to ~2000 dials/s from one frontend pod, the larger breach and the one the original collapse actually measured (~56.4k `TIME_WAIT` on frontend's two destinations). The bullet's "MUST hold at R=1" indexes `frontend`'s replica count, which is meaningless for `frontend`'s own client; the relevant R there is catalog's/checkout's.
- **F-K (medium) — cap and pool size are not tied together.** The cap must be "carried in config"; the pool that produces the dials (`MaxIdleConnsPerHost = inFlightCap`, `workloadgen.go:205-209`) is a package `var` with no flag (AD-23 records this as retro item 50, still open). An operator can therefore configure a cap inconsistent with a pool they cannot change, and nothing says which wins or that they are validated together.
- Positive: the "Consequence, stated rather than hidden" paragraph is exemplary — it names the trade (turnover ~2.1s rather than 1s) instead of letting AD-3's `lifetime + IdleConnTimeout` claim quietly become false, and requires the achieved window be measured.

### AD-23's new bullet — enforceable, but it reverses a documented decision silently
- **F-L (high).** "The bound MUST be one limit shared across every `start()`/`stop()` generation for the life of the process" is perfectly checkable, and the amplification it fixes is real (N × 1000 live `fireRequest` goroutines on an unauthenticated endpoint). But a per-generation semaphore is not an oversight — `Start`'s own comment (`workloadgen.go:265-277`) explains the choice: "Reusing a single `g.inFlight` channel across generations would let a fresh `Start()` inherit a partially (or fully) occupied semaphore from the just-stopped generation", because `Stop()` deliberately does not wait for in-flight requests (`Stop`'s doc comment, `:279-290`). The consequence of the mandated change is therefore: after a hung target, a fresh `start()` begins with little or no capacity and the new generation's achieved rate collapses toward zero for up to `requestTimeout` (5s) — and `AchievedRate()`, AD-23's own answer to observability, would read that as *target slowness* rather than generator state. The Rule needs the missing condition (drain or reclaim on `Stop`, a timeout-scoped release, or an explicit, logged statement of the degradation), or it trades an amplification bug for a measurement artefact in the one path that must stay measurement-clean. AGENTS.md's pitfall about changing a state-transition method's semantics without checking the white-box tests that depend on them applies directly here (`workloadgen` is the package that pitfall was written about).
- The bullet also does not say whether the shared limit must become configurable, leaving retro item 50 in force alongside a now-process-wide ceiling.

---

## 3. Could anything under the two new Deferred entries let two units diverge?

**Memory knob — no.** AD-25's knob list is closed, the entry's reasoning is sound and self-consistent (no reader for the signal; GC CPU contaminates CAP-8's curve; no probe budget to compute a safe bound against, so a guard would be an invented figure the spec's constraints forbid), and it names a revisit trigger. Nothing to diverge on.

**Per-request spread — yes, two ways (medium).**
1. *Schema reservation is asserted, not secured.* The entry says "Reserved as a second column on AD-25's existing table (`at → capacity, spread`) so the data model does not change when it lands." But AD-25 mandates values come from Helm config and the house loader pattern is `UnmarshalStrict` (Story 8.4's Code Map copies `k8sclient/metadata.go`'s strict loader deliberately, so an unknown key is rejected). A Story 8.7 preset table carrying a `spread` column would be rejected outright by today's loader, and the data model *would* change. Either AD-25 says today's parser accepts-and-ignores the reserved column, or the entry should not claim the model is stable.
2. *"Mean-preserving" has no checkable definition.* Over what sample count, what window, what tolerance? Two implementers (a per-request jitter vs a sampled multiplier) will both claim it. Fine as a constraint on future work, but it should name CAP-8's overlay tolerance as the test, since the entry itself says that overlay is what breaks.

---

## 4. Do the new ADs contradict or weaken AD-1..AD-23?

| Inherited AD | Verdict |
| --- | --- |
| **AD-1** control/data split | **Weakened in two places, neither acknowledged.** (a) AD-1 admits exactly two things in a domain service: business logic and *passive* metrics instrumentation. The warm-up dial is a third category — active behaviour modification — and AD-25 does not amend AD-1 to admit it (the epic-8 context asserts "the dial is service behaviour, not control logic"; the spine does not). (b) M1: the CAP-3 tool reads the Kubernetes API with no stated location. |
| **AD-2** HTTP+JSON | No contradiction, but CAP-4's reset is a new operation with no HTTP-vs-CLI decision (M5). |
| **AD-3** connection lifecycle | Purpose preserved; the new bullet honestly states that it weakens the `lifetime + IdleConnTimeout` turnover claim under saturation. Problems are F-H/F-I/F-J/F-K, not contradiction. |
| **AD-4** metrics instrumentation | Explicitly preserved ("metric names, labels and counter semantics are unchanged"), and the dial-inside-metricsmw placement is the right call so the cost is measured. Two unratified realities: 8.1 added a `pod` label via Prometheus relabelling and 8.3 added an ingestion allowlist that keeps only `offered_total`, `served_total`, `duration_seconds_bucket` and drops `_sum`/`_count` (`prometheus-config.yaml:45,112-118`) — AD-4 still describes the pre-8.1 model. Also F-B (probe/scrape exclusion mechanism). |
| **AD-13** error semantics | Untouched; M5 leaves one new refusal unassigned. |
| **AD-15** units/windows | Preserved. AD-25's table axes (seconds, request counts, a dimensionless fraction) introduce no new unit, and the 10s window is untouched. Good. |
| **AD-16** no self-classification | Not contradicted on its face — AD-24 restates it. But the boundary question it raises (may a *stage* appear in a Metadata/Metrics/Lifecycle response, given CAP-4 must report "N ready and warmed replicas"?) is left open; see §2/AD-24. |
| **AD-17** resource-usage path | Cited as governing CAP-3 but does not supply per-pod CPU (M2). |
| **AD-23** workload semantics | `set_rate`'s unbounded acceptance and open-loop pacing preserved. The new bullet is correct in direction but reverses a deliberate, commented design decision without stating the cost (F-L). |
| **AD-6 / AD-21** domain scope, image scheme | Not contradicted in text, but CAP-8's ported runtimes cannot satisfy AD-6's "no service without a new AD", AD-4's import requirement, or AD-21's 5-Go-binary scheme (M6). |
| **Conventions row** | The rewrite is an improvement and factually right about env vars — the only env reads in the tree are `POSTGRES_PASSWORD` (`cmd/catalog/main.go:135`, `cmd/orders/main.go:206`) and `FAULT_DAEMON_TOKEN` (`cmd/fault-daemon/main.go:137`, `faultinject.go:139`), both secrets. It also correctly folds in `cmd/profile-runner`'s profile files, which were stale since epic 7. **But** its absolutism collides with AD-24's own requirement to log the pod name: the idiomatic source is a downward-API `fieldRef` env var, which the row forbids (a pod name is neither a secret nor a tuning value). Nothing points implementers at `os.Hostname()` instead. (Medium.) |

---

## 5. Does the spine ratify the real codebase? — factual check

Verified against the tree at this commit:

| Spine claim | Code | Verdict |
| --- | --- | --- |
| `frontend` liveness `initialDelaySeconds: 5`, `periodSeconds: 10`, default `failureThreshold: 3` | `templates/frontend-deployment.yaml:50-55` (no explicit `failureThreshold`) | **Correct** (but see F-G) |
| `catalog`/`checkout` liveness `initialDelaySeconds: 65`, `failureThreshold: 3` | `catalog-deployment.yaml:94-100`, `checkout-deployment.yaml:64-70` (both `periodSeconds: 10`) | **Correct** |
| "~35s" / "~95s" probe budgets | kubelet semantics and the chart's own comment give 25s / 85s (`catalog-deployment.yaml:92-93`) | **Wrong — F-D** |
| `maxInFlightRequests = 1000` at `workloadgen.go:74` | `var maxInFlightRequests = 1000` on line 74 | **Correct** |
| `MaxIdleConnsPerHost` = `maxInFlightRequests` at `workloadgen.go:182` | line 182 is the *doc comment* asserting it; the assignment is `MaxIdleConnsPerHost: inFlightCap` at **:209**, from `inFlightCap := inFlightCapacity()` at :205 | **Imprecise citation (low)** |
| `inFlightCapacity()` read once in `New`, semaphore per generation, `workloadgen.go:102-105, 205` | struct comment at :102-108, read at :205, `make(chan struct{}, g.inFlightCap)` in `Start` at :274 | **Correct** |
| pacer drops the remainder, `workloadgen.go:571-574` | the drop/open-loop behaviour is documented at :541-553 and implemented in `run`'s wake-up body around :565-600 | **Approximately correct** (pre-existing citation, unchanged this run) |
| `DefaultConnLifetime` 1s, `DefaultIdleConnTimeout` 1s | `httpclient.go:36, 63` | **Correct** |
| `httpclient.go:35` asserts "far below the ~470/s a pod can sustain" | line 35 verbatim | **Correct quote**; the figure's status is F-H |
| "~470/s" = "the measured per-pod sustainable dial rate this AD already records" | `deferred-work.md:165` derives it as a *client-side, per-destination* ephemeral-port budget; `epic-7-retro-2026-10-22.md:194, 293` records it as unpinned and an open question | **Mischaracterised — F-H** |
| `internal/warmup` "new, neutral like `internal/metricsmw`" | does not exist yet (Story 8.4 is backlog) | **Correct as a forward statement** |
| CAP-1/5/6/7/9 "not yet mapped … the 2026-10-26 run scoped itself to the warm-up dial" | Stories 8.1, 8.2, 8.3 are **done** (`sprint-status.yaml:88-90`) | **Honest but understated — F-M** |

**F-M (low/medium).** The scope note is honest ("absence from this table means unmapped, not ungoverned"), but three of the unmapped capabilities are already *shipped*, and two of them are now load-bearing for the ADs this run added: per-pod discovery with a `pod` label is what makes AD-24's per-pod p95 possible at all, and 8.3's allowlist is a standing way to silently break it (the guard at `prometheus-config.yaml:56-60` protects only `metricsquery`'s current read set). An AD-4 reader still sees the pre-8.1 single-ClusterIP model. Worth one dated amendment to AD-4/AD-17 rather than leaving shipped behaviour unratified — this is also the AGENTS.md pitfall about reading the architecture docs directly instead of trusting a prior story's summary, in the other direction.

---

## 6. Claimed capability coverage (CAP-2, CAP-3, CAP-4, CAP-8)

- **CAP-2 — mostly covered.** Dial mechanism, cost model, convergence guarantee, dial-off equivalence, logs and safety bounds are all present. Missing: the startup CPU burn and startup delay semantics (F-A), the probe/scrape exclusion mechanism (F-B), the log schema (M4).
- **CAP-3 — partly covered.** The warmed definition and authority are settled (AD-24's real contribution). Not covered: per-pod CPU (M2), the tool's location and AD-1 standing (M1), the JSONL row schema and the self-contained HTML report — note Stories 8.5 (writer) and 8.7 (overlay consumer) share that file format, and the analogous artefact for SPEC-load-profile-driver CAP-5 *was* governed (AD-2/AD-13). Also uncovered: the sensitivity-curve-over-thresholds requirement and the "raw per-pod series retained so thresholds re-apply offline" storage location, which AD-24 states as a property but assigns to no component.
- **CAP-4 — thinly covered.** Only the warm precondition's meaning. Idempotence ("two consecutive resets leave the same observable state"), the NATS backlog clear (which touches AD-19's durable JetStream consumer — purging a stream is a real decision with no AD), the episode id's storage, the refusal, and HTTP-vs-CLI are all unaddressed (M5).
- **CAP-8 — half covered.** Preset table shape, convergence, "no preset ships before the runs that produced it are recorded", and the overlay are governed. The three ported runtimes are not (M6). CAP-7 is already marked "only partly covered" in the SPEC; CAP-8 deserves the same honesty here.

---

## 7. Dimensions these changes own but leave silent

1. **Where a stage may be published** (tool output only, a Metrics/Lifecycle response, a Prometheus series?) — AD-24 binds "every consumer … including DRAKE" but defines no transport, while AD-4's metric set is frozen and AD-16 bars derived labels from responses.
2. **The warm-up config's own failure mode at runtime.** AD-25 says every value comes from Helm and AD-26 catches what render-time guards can see; Story 8.4 adds fail-fast-at-startup for what they cannot. The spine never states the fail-fast rule, though AD-22 sets exactly that precedent for Metadata.
3. **Behaviour on dial-rate cap** (F-I) and **behaviour on shared-semaphore exhaustion after a hung generation** (F-L) — the two new bullets' operative edges.
4. **Warm-up under a fault.** AD-14 `cpu-stress` on a warming pod, or `latency` injected mid-ramp, makes the measured judgement and the declared marker disagree by construction. Nothing says the two are not comparable under an active fault; CAP-3's "named conditions" implies they will be run together.
5. **The dial and AD-3's connection pool.** AD-23's new bullet notes the request-time knob holds requests open; the same slowdown lengthens `frontend`'s own downstream request durations, which is exactly the regime where the 2026-10-25 bullet says a busy connection outlives `lifetime + IdleConnTimeout` (worst case ~6s). A dialled `catalog`/`checkout` makes that degradation routine rather than exceptional, which is worth one sentence in AD-3 or AD-25.
6. **`orders` carries no dial.** Recorded only implicitly by the Capability Map's `cmd/{frontend,catalog,checkout}`. Story 8.4's Never clause says to "record that in the directing artifacts rather than wiring a no-op", and AD-26 binds "every service that can carry a dial" — the spine should state that `orders` has no inbound HTTP domain route and so cannot carry a request-driven dial, per this project's own pitfall about updating directing artifacts.

---

## Findings, ranked

| # | Sev | Finding |
| --- | --- | --- |
| F-D | **high** | AD-26's probe-budget formula is one period too generous (25s/85s real vs 35s/95s asserted) and contradicts `catalog-deployment.yaml:92-93`'s own arithmetic; a guard built from it admits the crash loop AD-26 prevents. |
| F-A | **high** | AD-25 never admits the startup CPU burn or defines startup-delay semantics, yet CAP-2 requires both and AD-26 exists to bound the burn. |
| M2+M1 | **high** | AD-24's measured judgement has no data path (per-pod CPU does not exist; `resourceusage.go:124-134` sums) and the CAP-3 tool has no location, leaving AD-1 unresolved. |
| F-L | **high** | AD-23's process-wide semaphore reverses `Start`'s documented per-generation choice (`workloadgen.go:265-277`) without stating the cost: a fresh `start()` after a hung target inherits an occupied semaphore and achieved rate collapses for up to 5s. |
| F-H/F-I/F-J | **high** | AD-3's new cap mislabels an unverified client-side port-budget figure as a "measured per-pod sustainable dial rate", specifies no behaviour when the cap binds, and omits `frontend`'s own 1000-per-host × 2-host client (~2000 dials/s). |
| M3 | **high** | No monotonicity/hysteresis rule and no "median warm pod" at N=1 or during a whole-release cold start — exactly CAP-4's and CAP-8's cases. |
| F-E/F-F | **medium** | AD-26 bounds elapsed time, not CPU share, and ignores readiness probes; the mandated per-request burn is load-shaped and lives the whole ramp. |
| M6 | **medium** | CAP-8 claimed covered, but Story 8.6's non-Go `catalog` ports collide with AD-6, AD-4's import requirement and AD-21 with no AD or exception. |
| F-B | **medium** | "Inside `metricsmw`" + "probes never pass through" is not one condition across three different mux wirings; `excludedRoutes` should be named as the boundary. |
| M4/M5 | **medium** | Warm-up log schema and CAP-4's reset mechanics (lock, refusal code, episode-id storage, HTTP-vs-CLI, NATS purge vs AD-19) unassigned. |
| Deferred-spread | **medium** | The reserved `spread` column is not secured against the mandated strict loader, and "mean-preserving" has no checkable definition. |
| Conventions/pod-name | **medium** | "Env vars carry secrets only" forbids the idiomatic downward-API source for the pod name AD-24 requires logging; `os.Hostname()` is unstated. |
| F-K | **medium** | The configurable dial-rate cap is untied from the non-configurable pool size that generates the dials. |
| F-M | **low/med** | Stories 8.1–8.3 are done but unratified; AD-4/AD-17 still describe the pre-per-pod-discovery model. |
| F-G | **medium** | "Never a figure typed into the guard" is unsatisfiable for `frontend`, whose chart renders no `failureThreshold`. |
| Citation | **low** | `workloadgen.go:182` is a doc-comment line; the assignment is at :209. |
| `orders` | **low** | The `orders` exclusion from the dial is nowhere stated in the spine. |
| F-C | **low** | AD-25 optimises for a DRAKE detection signal the companion SPEC declares unreliable, without noting the tension. |

## Recommended minimum before Story 8.4 starts

1. Fix AD-26's formula to `initialDelaySeconds + (failureThreshold − 1) × periodSeconds` (25s / 85s), reconcile with the chart's comments, render `failureThreshold` explicitly on `frontend`, and add a CPU-share bound alongside the time bound plus the readiness probe.
2. Add the startup CPU burn and the startup-delay semantics to AD-25's Rule, and name the probe/scrape exclusion mechanism.
3. Give AD-24 a hysteresis rule, an N=1 / no-reference-pod rule, and a per-pod CPU data path (extend AD-17 or add an AD), and state where the CAP-3 tool lives relative to AD-1.
4. Give AD-3's cap a defined behaviour when it binds, a per-destination scope, `frontend`'s client in the arithmetic, and an honest status for ~470/s ("an unverified arithmetic budget; the cap's operative figure comes from a live measurement that has not yet been run").
5. Give AD-23's shared bound a reclaim/drain condition or state the degradation it accepts.
