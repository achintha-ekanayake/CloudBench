---
review: version-check
target: ARCHITECTURE-SPINE.md (CloudBench Reference Benchmark) — the 2026-10-26 changes
scope: >
  AD-24, AD-25, AD-26; AD-3's new "Explicit connection creation rate limit" bullet;
  AD-23's new "in-flight bound is generator-wide" bullet; the amended
  "State & cross-cutting" Consistency Conventions row; the four new Capability Map
  rows plus the unmapped-capabilities note; the two new Deferred entries
  (memory cost knob, per-request spread).
lens: >
  Verify every committed decision was web-researched or reality-checked rather than
  asserted from training data. Every factual claim about this codebase checked against
  the real files and line numbers; every arithmetic claim recomputed; every claim that
  depends on current external behaviour (Kubernetes probe semantics, Go GC, Linux
  ephemeral ports) checked against current upstream sources; every external contract
  (DRAKE AD-9) read in its own document.
date: 2026-10-26
method: >
  Direct reads of Benchmark/internal/{httpclient,controlplane/workloadgen,controlplane/metricsquery,controlplane/k8sclient},
  cmd/{frontend,control-plane,profile-runner}, deploy/helm/cloudbench-benchmark/{values.yaml,templates/*};
  go.mod; _bmad-output/implementation-artifacts/{deferred-work.md,epic-7-retro-2026-10-22.md,epic-2-retro,epic-3-retro};
  docs/drake/ARCHITECTURE-SPINE.md; one real test run (`go test -run
  TestLoadEmbeddedChart_PrometheusScrapeIntervalGuard`); upstream: kubernetes.io probe docs,
  kubernetes/kubelet prober/worker.go source, tip.golang.org/doc/gc-guide.
---

# Review: Version / Reality-Check Lens — the 2026-10-26 spine changes

## Overall verdict

The in-repo citations are unusually good: **every single probe field, constant and
line-number reference I checked resolves to real code with the stated value**, and one
claim I expected to be hand-waved (Helm attributing a `fail` to whichever template was
rendering) turns out to be pinned by a passing test in this repo. The failures are all
in the layer above that: **four claims that look measured or externally grounded are
not**. In descending order: a load-bearing "measured per-pod sustainable dial rate" that
is arithmetic, not a measurement, and is attributed to the wrong side of the connection;
a probe-budget formula that takes the generous end of a one-period-wide range and
contradicts the chart comment it derives from, in the unsafe direction for a crash-loop
guard; and a Go-GC rationale that the current Go GC guide refutes outright. Three ADs
were written on the same day without noticing that AD-3's new cap degrades the exact
per-pod signal AD-24 makes authoritative.

Nothing here invalidates the five decisions' *direction*. Three of the four serious
findings are wrong-evidence-for-a-right-conclusion, which is precisely this lens's
failure mode: the decision survives, the justification does not, and the next story
inherits a number it cannot reproduce.

---

## Part 1 — Every factual claim about this codebase, checked against the files

| Spine claim | Real file / line | Verdict |
| --- | --- | --- |
| `MaxIdleConnsPerHost` set equal to `maxInFlightRequests` (1000), `workloadgen.go:182` | `internal/controlplane/workloadgen/workloadgen.go:182` is the **doc comment** `// are pooled (MaxIdleConnsPerHost = maxInFlightRequests, since that is the`. The code is `:209` `MaxIdleConnsPerHost: inFlightCap`, with `inFlightCap := inFlightCapacity()` at `:205` and `var maxInFlightRequests = 1000` at `:74` | **CONFIRMED** (value and equality), cite is to the comment not the code |
| `DefaultConnLifetime` is 1s | `internal/httpclient/httpclient.go:36` `DefaultConnLifetime = 1 * time.Second`; pinned by `httpclient_test.go:498 TestDefaultConnLifetime_IsTheMeasuredSecond` | **CONFIRMED** |
| `httpclient.go:35` claims ~470/s per pod | `:35` reads `// second -- far below the ~470/s a pod can sustain.` — verbatim | **CONFIRMED** (as text; see F1/F2 for what the figure actually is) |
| `inFlightCapacity()` read once in `New`, per-generation semaphore, `workloadgen.go:102-105, 205` | `:87` defines it, `:205` is New's single read, `:102-112` is the `inFlightCap` field comment explaining why it must not be read twice. The **per-generation allocation is `:273`** (`inFlight := make(chan struct{}, g.inFlightCap)`), with its rationale at `:260-272` | **CONFIRMED**, but the cite omits the line the finding is actually about (`:273`) |
| `frontend` renders `initialDelaySeconds: 5` / `periodSeconds: 10` / default `failureThreshold: 3` | `templates/frontend-deployment.yaml:50-55` — `livenessProbe` with those two fields and **no** `failureThreshold` (so the API default 3 applies) | **CONFIRMED** |
| `catalog` and `checkout` render `initialDelaySeconds: 65` with `failureThreshold: 3` | `templates/catalog-deployment.yaml:94-100` and `templates/checkout-deployment.yaml:64-70` — both also render `periodSeconds: 10` explicitly | **CONFIRMED** |
| "sized past their **Postgres** prepare-and-seed retry chain" | True for `catalog` (`catalog-deployment.yaml:85-93`: prepare schema, then seed). **False for `checkout`**, which owns no datastore (AD-6/AD-8); `checkout-deployment.yaml:57-63` says "connect to nats, then ensure jetstream stream" | **REFUTED for `checkout`** → F9 |
| AD-26: guards must name their file; "Helm attributes a `fail` to whichever template was rendering" | Already the repo's practice: all six existing guards in `templates/prometheus-config.yaml:38-66` prefix `$cfgFile`, and `internal/controlplane/k8sclient/chart_test.go:1450-1457` documents and asserts exactly this behaviour. I ran it: `ok cloudbench/internal/controlplane/k8sclient 0.028s` | **CONFIRMED empirically** |
| AD-26: a chart test can pin a guard's bound to the probe fields the same chart renders | Feasible with the existing harness — `chart_test.go` renders the embedded chart through `helm.sh/helm/v4/pkg/engine` (`renderChart`/`renderChartExpectingError`) and already has guard tests | **CONFIRMED (feasible)** |
| AD-26's starvation premise (a CPU limit throttles the health handler) | Real: `values.yaml:21-22, 34-35, 47-48, 60-61` set `requests == limits` at `cpu: 250m` on all four domain services, so a startup burn competes inside a 250m quota with `/healthz` in the same binary | **CONFIRMED** |
| AD-26: "the third instance of the startup-step-versus-liveness-probe race (Epic 2 Finding A, Epic 3 Finding A)" | `epic-2-retro-2026-09-17.md:88` (liveness-probe-before-ready in catalog/checkout/orders) and `epic-3-retro-2026-09-17.md:27` ("Epic 2's Finding A, reintroduced in a new place") — both are that race | **CONFIRMED** |
| Consistency row: "environment variables carry secrets only" | All four `os.Getenv` sites in non-test Go code are secrets: `cmd/fault-daemon/main.go:137`, `cmd/catalog/main.go:135`, `cmd/orders/main.go:206`, `internal/controlplane/faultinject/faultinject.go:139`. Chart env blocks are `secretKeyRef` only — **except** `postgres-catalog-statefulset.yaml:52-55` (`POSTGRES_DB`, `PGDATA`) and its orders twin | **CONFIRMED for CloudBench binaries, REFUTED for the bundled Postgres image** → F8 |
| Consistency row: config is "flags plus **mounted** YAML selected by those flags — the static Metadata YAML (AD-12) ... rendered or mounted by the Helm chart" | **Not how it works.** Metadata is read from the Kubernetes API as a ConfigMap by `k8sclient.LoadMetadata` (`ConfigMaps().Get`, per `metadata_test.go:38-95` and `cmd/control-plane/main.go:127-136`'s `metadataLoadTimeout` comment). `control-plane-deployment.yaml` has **no** `volumeMounts` and **no** metadata flag — its args are only `serve --addr --prometheus-addr` (`:45-50`) | **REFUTED** → F8 |
| Capability Map CAP-3 row: "`internal/controlplane/metricsquery`'s per-pod series" | Per-pod **rates** exist (`metricsquery.go:138-192`, `PodRates` → `sum by (pod) (rate(...))`, landed in commit `1743486`). Per-pod **p95 latency** does not exist, and per-pod **CPU** does not: `k8sclient/resourceusage.go:124-133` sums CPU and memory across all of a service's pods | **PARTIALLY REFUTED** → F7 |
| Stack: `prometheus/client_golang v1.24.1` | `go.mod` has `v1.24.0` | **drift** → F12 |
| Stack: every container image version | `values.yaml` matches exactly: postgres `18.6`, redis `8.10`, nats `2.14.6`, `prom/prometheus v3.14.0`, `metrics-server v0.9.0`. `go.mod`: `go 1.27.1`, `helm.sh/helm/v4 v4.3.0`, `k8s.io/client-go v0.37.0`, `pgx/v5 v5.11.0`, `nats.go v1.53.1`, `go-redis/v9 v9.22.0` | **CONFIRMED** |

---

## Part 2 — Findings

### F1 — CRITICAL — "the measured per-pod sustainable dial rate this AD already records (~470/s)" is neither measured nor per-pod

AD-3's new bullet makes ~470/s the operative safety figure and requires the cap be
"carried in config and **derived from that measurement**, never a constant typed into
the client." There is no such measurement. The figure's only derivation in this
repository is arithmetic:

> `deferred-work.md:165` — "exhausting each client pod's ephemeral-port pool (28,232
> ports, `TIME_WAIT` 60s, `tcp_tw_reuse=2` = loopback only, so roughly **470 new
> connections/s sustainable per destination**)."

28,232 / 60 = 470.5 — the Linux default ephemeral range (32768–60999 = 28,232 ports)
divided by the fixed 60s TIME_WAIT. It is a **client-side** budget, **per destination**,
computed from two sysctl defaults. `httpclient.go:35` restates it as "the ~470/s a pod
can sustain" with no provenance, and the spine has now promoted that restatement to "the
measured per-pod sustainable dial rate."

The project's own retrospective says this is unsettled, in as many words:

> `epic-7-retro-2026-10-22.md:293` — "**Is the ~470/s per-pod dial budget a real
> constraint or a measured observation?** ... neither says whether exceeding it degrades
> gracefully or collapses the path ... Settling it needs a live run at a saturating rate
> against a fast target — which is also **the one regime the epic never measured**."

And `epic-7-retro-2026-10-22.md:194` lists "the ~470/s per-pod budget" explicitly among
"claims in the epic's new comments and docs that no test pins."

So the new Rule mandates deriving a production config value from a measurement that the
retrospective it cites says was never taken. That is the exact failure this lens exists
to catch, and it is now a MUST rather than a comment.

**Fix.** Either (a) state the figure honestly as a derived port-headroom budget and give
its formula — `ip_local_port_range size / TIME_WAIT seconds`, readable at runtime from
the pod's own sysctls, which is a genuinely non-invented source for the config value the
Rule demands — or (b) take the live measurement the retro asked for (saturating rate,
fast target) before making ~470/s a bound anything else is derived from. Option (a) is
cheap, needs no cluster, and is strictly better than a hard-coded 470.

### F2 — HIGH — the "3+ replicas" relief is a category error; the breach does not shrink as `frontend` scales

The bullet says 1000 dials/s "is below ~470/s only once those dials spread across 3 or
more `frontend` replicas (1000/R per pod); it is breached at 1 or 2 replicas." The
`1000/R` arithmetic is internally fine (1000/2 = 500 > 470; 1000/3 = 333 < 470), but
dividing by replica count presumes ~470/s is a **server pod's** capacity to accept
connections. Per F1 it is the **client's** ephemeral-port budget against one destination
— and the generator always dials the single `frontend` ClusterIP, with DNAT to a backend
pod happening after the local port has already been allocated. Scaling `frontend` does
not create a second destination for the client's port allocator.

This repo's own measurement supports that reading rather than the spine's:

> `deferred-work.md:165 evidence` — "frontend pod TIME_WAIT climbs to **56.4k = 2 ×
> 28,232 (its two destinations, catalog and checkout)**"

Destinations are counted **per Service**, not per backend pod. External sources agree
TIME_WAIT blocks reuse only of an exact 4-tuple and that the Linux default range plus a
60s TIME_WAIT caps a *single destination* at roughly 500 connections/s, though one
netdev report shows the per-tuple assumption does not always hold in practice — i.e. the
external picture is "same or worse," never "divided by R."

**Consequences the spine currently states backwards:** the ~470/s breach applies at
every replica count, not only R ≤ 2; the required cap is more binding than stated, not
less; and the "~2.1s turnover instead of 1s" consequence is the permanent regime, not an
R=1 corner. The one piece of good news is that the Rule's conclusion (cap the dial rate
explicitly, do not rely on `concurrency / lifetime`) gets *stronger*.

**Fix.** Drop the per-replica division, or demote it to an explicitly unverified
hypothesis with the alternative (client-side, per-ClusterIP) named — and record which
one the required measurement is supposed to settle.

### F3 — HIGH — `frontend`'s own client is omitted from the arithmetic, and it is 2× worse

The bullet derives everything from `workloadgen` (1 host × 1000) but binds "**every**
client this Rule binds," which includes `frontend`'s downstream client:
`cmd/frontend/main.go:110` `const downstreamMaxIdleConnsPerHost = 1000`, applied to two
hosts (`catalog`, `checkout`). At a 1s lifetime that is up to **2000 dials/s** from one
`frontend` pod, against the same ~470/s-per-destination budget — which is exactly the
pod that actually collapsed in the Story 7 measurement (TIME_WAIT 56.4k). The epic-7
retro already said so (`:161`, "`frontend` is worse — 1000 per host × 2 hosts"), and the
spine's new bullet does not carry it over.

The stated consequence is wrong for this client by 2×: a ~470/s cap over 2 × 1000 pooled
connections stretches full turnover to **~4.3s**, not ~2.1s — which lands on AD-3's own
≤5s ceiling and blows past the Rule's ≈2s window far harder than the bullet admits.
Whether the cap is per-destination or per-client across destinations is also undecided by
the current wording, and the two readings differ by 2× for this client.

**Fix.** State the cap's scope (per client per destination, or per client total) and give
`frontend`'s figures alongside the generator's.

### F4 — HIGH — AD-26's probe-budget formula takes the generous end of a one-period range, contradicts the chart it derives from, and errs unsafely

AD-26 requires guards be bounded by `initialDelaySeconds + failureThreshold ×
periodSeconds`, and commits to **~35s** for `frontend` and **~95s** for
`catalog`/`checkout`.

That expression *is* the one current Kubernetes documentation uses — verbatim: "If your
container usually starts in more than `initialDelaySeconds + failureThreshold ×
periodSeconds`, you should specify a startup probe." But the docs use it as a heuristic
for *deciding whether to add a startup probe*, not as a restart deadline, and as a
deadline it is the top of a range one full period wide. From the kubelet prober worker:

- `probeTicker` is created with `periodSeconds` and runs **independently of the initial
  delay**; `doProbe` returns early while `time.Since(c.State.Running.StartedAt) <
  InitialDelaySeconds`. So the first real probe lands on the **first tick at or after**
  the delay — up to one period later than `initialDelaySeconds`.
- `resultsManager.Set(..., results.Failure, ...)` runs only once `resultRun` reaches
  `FailureThreshold`, i.e. on the **failureThreshold-th consecutive failure**, not one
  period after it.

So the kill deadline is between `initialDelay + (failureThreshold − 1) × period` and
`initialDelay + failureThreshold × period`: **25–35s for `frontend`, 85–95s for
`catalog`/`checkout`**. The chart's own comment commits to the lower end —
`catalog-deployment.yaml:92-93`: "**65s + 2*10s = 85s of runway**, 25s of margin past
that 60s worst case" — so AD-26 contradicts the artifact it says it derives from, and the
same AD ends with "the bound is computed from the chart, not asserted."

For a guard whose stated purpose is preventing a crash loop, the lower bound is the only
safe one. AD-26's figure permits a `frontend` burn of up to 35s against a real deadline
that can be 25s — a 40% overrun, in the direction that produces the exact crash loop this
is the project's **third** encounter with. Two further wrinkles push the real number
down, not up: the worker sleeps a random fraction of one period when the kubelet has
just started (so the tick grid is unpredictable), and `timeoutSeconds` is unset
everywhere in this chart, so each starved probe fails after the default 1s.

**Fix.** Use `initialDelaySeconds + (failureThreshold − 1) × periodSeconds` (optionally
− `timeoutSeconds`, and with a stated safety margin) as the guard bound: 25s / 85s. Keep
the docs' formula only where the docs use it — deciding that a startup probe is needed.

### F5 — HIGH — the Deferred memory entry's Go-GC rationale is refuted by the current Go GC guide

The new Deferred entry justifies excluding a memory knob partly on: "holding extra live
memory adds CPU through Go's garbage collector and so contaminates the very curve CAP-8
calibrates."

Current Go GC behaviour says the opposite for *live* memory. The Go GC guide's appendix
gives total cost as:

> `Total GC CPU cost = (Allocation rate) / (GOGC / 100) * (Cost per byte) * T`

A larger live heap raises the per-cycle mark cost **and** the new-heap budget between
cycles (`(Live heap + GC roots) * GOGC / 100`) in the same proportion, so for a large
heap the live-heap term cancels and total GC CPU is governed by **allocation rate**, not
residency. A bigger live heap makes GC *less* frequent — which is the entire basis of the
well-known live-allocation ballast technique. The claim only becomes true under a memory
limit: the guide notes that when `GOMEMLIMIT` is below the GOGC-determined peak "the GC
runs more frequently to keep the peak memory within the limit," with thrashing if it sits
near the live heap. This chart sets **no** `GOMEMLIMIT` (the only env vars in the whole
chart are `secretKeyRef`s plus the Postgres image's own), and Go does not read cgroup
limits on its own.

The conclusion — defer the memory knob — still stands on the entry's other two reasons
(nothing reads memory as a warm-up signal; an OOM kill has no probe-style budget to
compute a safe bound from, so the guard would be invented). Only this middle reason is
wrong, and it is wrong in a way that would mislead whoever revisits the entry: they would
"know" a memory knob perturbs CPU when, as deployed today, holding resident bytes does
not, and a *churn*-based knob (high allocation rate) would.

**Fix.** Replace with the accurate version: "GC CPU tracks allocation **rate**, not
residency (Go GC guide), so a residency knob would move memory without moving the CPU
curve at all — and a churn-based one would move the CPU curve for a reason unrelated to
warm-up. Under a `GOMEMLIMIT` near the live heap it would also cause GC thrashing." Note
also that the companion claim in AD-25 — extra CPU **per request** lowers served rate
while raising CPU — **is** sound, and holds in both regimes: CPU-saturated (CPU pinned at
the 250m limit, served rate falls) and demand-limited (served rate tracks offered load,
CPU rises). Either way served-rate-per-CPU falls, as AD-25 claims.

### F6 — MEDIUM — AD-26 never mentions `startupProbe`, which is the current upstream answer and would silently void its bound

Current Kubernetes documentation treats the startup probe as the mechanism for exactly
AD-26's situation: "If a startup probe is configured, Kubernetes does not execute
liveness or readiness probes until the startup probe succeeds"; "Rather than set a long
liveness interval, you can configure a separate configuration for probing the container
as it starts up." AD-26 reaches instead for `initialDelaySeconds`, the pre-1.20 pattern,
and never says why — the kind of unexamined default this lens flags.

The concrete hazard is not style. I confirmed there is **no** `startupProbe` anywhere in
`templates/` today, so AD-26's bound is currently well-defined. But if any later story
adds one to a dialled service — the idiomatic fix for a slow start, and plausible for
`catalog`/`checkout`, whose `initialDelaySeconds: 65` exists for that reason — liveness
probes stop running until it succeeds, AD-26's computed bound becomes meaningless, and
the guard keeps passing. The AD requires the guard be derived "from the chart," so it
should derive from whichever probe actually gates restarts.

**Fix.** Either have the guard template `fail` when a dialled service renders a
`startupProbe` (cheap, and provable with the existing `renderChartExpectingError`
harness), or define the bound over the gating probe and say which that is. Recording *why*
`initialDelaySeconds` was kept over a startup probe would also close the gap.

### F7 — MEDIUM — AD-24 makes a measured judgement authoritative over two series that do not exist, and the Capability Map implies they do

AD-24: "`ready-warming` versus `warm` is decided by CAP-3's measured judgement — the
pod's own **p95 latency** and **served-rate-per-CPU** against the median warm pod." This
matches SPEC-autoscaler-readiness CAP-3's own success criterion exactly (good — no drift
there). What does not match is the state of the code the Capability Map points at:

- `metricsquery.PodRates` (`metricsquery.go:138-192`) returns **only** per-pod offered
  and served rates. There is no per-pod latency-quantile query anywhere in the package.
- `k8sclient.ResourceUsage` (`resourceusage.go:108-140`) **sums** `PodMetricses` CPU and
  memory across a service's pods, so per-pod CPU is discarded before it reaches any
  caller. `served-rate-per-CPU` is therefore not computable per pod today.

The CAP-3 row ("`internal/controlplane/metricsquery`'s per-pod series", governed by AD-4,
AD-15, AD-17) reads as though both halves are in place; one half is, one is not, and the
missing half sits in a *different* adapter (AD-17's `k8sclient`) from the one the row
names.

A second, subtler mismatch in the same row: AD-15 fixes a rolling **10s** window, while
CAP-3 wants per-second rows and the dial's capacity curve. A `rate(...[10s])` series
smooths precisely the ramp being measured; DRAKE's own spine lists "a defined way to read
fine-resolution series" as a required change. Citing AD-15 unchanged as governing CAP-3
hides that.

**Fix.** Name the per-pod CPU gap and the resolution question in the row (or in AD-24),
so a CAP-3 story discovers them from the spine instead of from a failing report.

### F8 — MEDIUM — the amended Consistency row misdescribes the one existing mechanism it cites

"Configuration comes from command-line flags plus **mounted YAML selected by those
flags** — the static Metadata YAML (AD-12), a warm-up table (AD-25), a load profile
(`cmd/profile-runner`) — all of it **rendered or mounted by the Helm chart**; environment
variables carry secrets only ... and **no component reads configuration from any other
source**."

Three of those clauses do not survive contact with the code:

1. **The Metadata YAML is not mounted and not selected by a flag.** It is fetched from the
   Kubernetes API as a ConfigMap by `k8sclient.LoadMetadata` (`ConfigMaps().Get`; see
   `metadata_test.go:38-95` and `cmd/control-plane/main.go:127-136`). The control-plane
   Deployment has no `volumeMounts` and no metadata flag (`args:` are `serve --addr
   --prometheus-addr`, `:45-50`). AD-12's own text says "shipped as a ConfigMap ... read
   once at startup" — it never claimed a mount. So the new row's "no other source" clause
   **excludes the actual source** of the only config file that exists today.
2. **The load profile is not chart-rendered or mounted.** `cmd/profile-runner` is operator-
   side: a `flag.NewFlagSet` plus `os.ReadFile(path)` (`main.go:150, 403`) on a local file.
   Flag-selects-a-file is right; "rendered or mounted by the Helm chart" is not.
3. **Env-vars-for-secrets-only** holds for all five CloudBench binaries (verified: the only
   non-test `os.Getenv` calls are `FAULT_DAEMON_TOKEN` ×2 and `POSTGRES_PASSWORD` ×2) but
   not for the bundled datastores: `postgres-catalog-statefulset.yaml:52-55` passes
   `POSTGRES_DB` and `PGDATA` as plain env, because the upstream Postgres image has no
   other interface.

Taken literally, the row is already violated by shipped code on the day it was written.

**Fix.** "Configuration comes from command-line flags, plus YAML the chart supplies —
mounted, or read as a ConfigMap through the Kubernetes API (AD-12's Metadata) — and, for
operator-side tools, a file named on the command line. Environment variables carry
secrets only; third-party images configured solely by env (Postgres) are the exception."

### F9 — MEDIUM — `checkout` has no Postgres, and a CPU limit is per container

Two small factual slips in AD-26's own prose:

- "`catalog` and `checkout` render `initialDelaySeconds: 65` ... sized past **their
  Postgres prepare-and-seed retry chain**." `checkout` owns no datastore at all (AD-6,
  AD-8). Its chart comment (`checkout-deployment.yaml:57-63`) says the budget covers
  "connect to nats, then ensure jetstream stream — 2 steps, StepTimeout=30s each."
  Same 65s, entirely different dependency — and a story trusting the spine would look for
  a Postgres chain that does not exist.
- "the container's CPU limit throttles **every thread in the pod**." A CPU limit is a
  per-container cgroup quota; it throttles every thread **in that container**. The
  mechanism still holds here (the burn and `/healthz` are the same Go binary, under a
  250m limit), but the stated reason is wrong and would mislead for a multi-container pod.

### F10 — MEDIUM — AD-3's new cap degrades the exact signal AD-24 makes authoritative, on the same day

AD-3's new bullet accepts slower pool turnover (~2.1s instead of 1s at R=1 — arithmetic
confirmed, 1000/470 = 2.13) as the price of dial-rate headroom. Story 8's measurements say
slower rotation is precisely what makes per-pod traffic uneven:

> `stories/8-bound-connection-lifetime-instead-of-idle-count.md:106` — worst per-pod
> imbalance after a 1→3 scale at 1200 req/s: **6.9× at a 5s lifetime, 2.3× at 1s**;
> "reliably under 1.3 would need a lifetime near 0.2s."

AD-24, written the same day, makes "measurement the sole authority" on warm vs
ready-warming, with per-pod served-rate-per-CPU against the median warm pod as a primary
input — a per-pod rate whose evenness AD-3 has just traded away. The ratio form cancels
some of this (CPU scales with traffic), but not the fixed idle-CPU component, and the
pods being judged are the *new* ones, i.e. the ones the imbalance hits hardest.
DRAKE's own spine records the caveat ("Connection-level balancing makes per-pod rate
uneven after a scale-up, so per-pod capacity and the warmed threshold are measured over a
window and compared with the median warm pod"); the CloudBench spine inherits the
median-comparison mitigation without recording the noise it mitigates, or that the same
day's AD-3 change increases it.

**Fix.** One sentence in AD-24 naming the AD-3 interaction and the window/median
mitigation, so a CAP-3 story sets its thresholds knowing the floor on per-pod noise.

### F11 — MEDIUM — AD-23's new MUST overturns a documented invariant without naming it, and is ambiguous about scope

"The bound MUST be one limit shared across every `start()`/`stop()` generation **for the
life of the process**, not a fresh allowance allocated per generation."

The per-generation allocation it overturns is not an oversight — `workloadgen.go:260-272`
argues for it explicitly: `Stop()` never waits for outstanding `fireRequest` goroutines,
so a hung target's requests from a prior generation can still hold slots for up to
`requestTimeout`; "reusing a single `g.inFlight` channel across generations would let a
fresh `Start()` inherit a partially (or fully) occupied semaphore from the just-stopped
generation."

A shared limit is arguably right — those goroutines *are* still consuming the resource
the bound exists to protect — but the new bullet neither acknowledges the invariant it
breaks nor says what happens when a new `start()` finds the shared semaphore fully
occupied by a dead generation (start with zero capacity? have `Stop()` drain? release on
generation end?). This is the project's own pitfall verbatim: "Before changing a
state-transition method's semantics, check whether existing white-box tests depend on its
current behaviour."

"For the life of the process" is also ambiguous between *per-Generator, shared across its
generations* (implementable; tests override `maxInFlightRequests` before `New`, per
`workloadgen_test.go:652-657`) and *package/process-global* (would couple independent
Generators and break per-test isolation).

**Fix.** Say "one limit per `Generator`, shared across all of its generations," and state
the drain/release rule for slots held by a stopped generation.

### F12 — LOW — DRAKE AD-9 is cited accurately for the vocabulary, inaccurately for the signal, and its own text about CloudBench is now stale

Checked against `docs/drake/ARCHITECTURE-SPINE.md:102-106`:

- **Stage vocabulary: accurate.** DRAKE AD-9's observable stages are "pending (not
  scheduled), starting (scheduled, not Ready), ready-warming (Ready, but per-pod served
  rate below the warm pods' rate ...) and warm" — the same four names with the same
  meanings AD-24 gives. The "no fifth stage" commitment is consistent with it.
- **Signal: inaccurate.** AD-25 says extra per-request CPU cost lowers served-rate-per-CPU,
  "which is what AD-24's judgement **and DRAKE AD-9** both read." DRAKE AD-9 reads bare
  **per-pod served rate** ("with the fraction taken from G3"), not served-rate-per-CPU.
  The argument survives (extra CPU per request lowers bare served rate too) but the cited
  contract does not say what it is quoted as saying — and AD-25's "Prevents" clause leans
  on it ("DRAKE AD-9's per-pod-served-rate detection", which is correct two paragraphs
  earlier and wrong in the Rule).
- **AD-24's "defined by meaning only, never by detection mechanism"** is true of AD-24's
  own text, but not of the DRAKE AD-9 it claims to share a vocabulary with: DRAKE bakes
  the mechanism (per-pod served rate, G3 fraction) into the stage definition. A shared
  vocabulary with two different warm criteria is the thing AD-24 exists to prevent.
- **DRAKE's own text about CloudBench is stale.** `docs/drake/ARCHITECTURE-SPINE.md:190`
  still says "Prometheus currently scrapes one static ClusterIP target per service, so
  Metrics under-reads any service above one replica (CloudBench commit 1137163), and this
  **blocks AD-6, AD-9, AD-17, AD-25 and G3** until it is fixed." That was fixed by
  commit `1743486` (pod-role discovery in `prometheus-config.yaml:88-105` plus
  `metricsquery.PodRates`). AD-24 binds "every consumer ... including DRAKE" without
  recording that the blocker it names is cleared.

### F13 — LOW — citation precision, and three shipped capabilities absent from a map that lists four unbuilt ones

- `workloadgen.go:182` is the doc comment, not the assignment (`:209`); and the value is
  `inFlightCapacity()`, which clamps ≤0 to 1, so "equal to `maxInFlightRequests`" holds
  only for positive overrides.
- `workloadgen.go:102-105, 205` cites New's single read but not `:273`, the per-generation
  `make(chan struct{}, g.inFlightCap)` that F11 is actually about.
- AD-23's adjacent 2026-10-25 bullet cites `workloadgen.go:571-574` for the cap-and-drop;
  that code is now at `:592-594` (plus `issued += due` at `:607`). `:571-574` is the
  ticker/`SetRate` read. Code moved under the citation.
- The Capability Map gained rows for CAP-2, CAP-3, CAP-4, CAP-8 — **none of which is
  built** — while CAP-1, CAP-6 and CAP-7 (**all three shipped**: commits `1743486`,
  `a15b76b`, `938784a`, with concrete homes in `templates/prometheus-config.yaml`,
  `metricsquery.PodRates`, `values.yaml`'s resource blocks and Prometheus guards) are
  listed as "not yet mapped." The note's "Absence from this table means unmapped, not
  ungoverned" is honest, but the map now documents the future and omits the present —
  the opposite of what a reader uses it for.
- Minor spec/AD tension: CAP-2's success criterion names "a table of points ... **plus an
  optional startup CPU burn**," while AD-25 makes per-request CPU cost the **mandatory
  primary** mechanism. A story satisfying CAP-2 to the letter could ship a startup burn
  plus the extra-time knob and never implement AD-25's mandatory mechanism. CAP-2 also says
  "at minimum `frontend`," while AD-26 asserts "the three dialled services."
- `prometheus/client_golang`: Stack says `v1.24.1`, `go.mod` has `v1.24.0`. Every other
  pinned version and image tag matches exactly.

---

## Summary table

| # | Severity | Claim | Status |
| --- | --- | --- | --- |
| F1 | CRITICAL | "~470/s" is the measured per-pod sustainable dial rate, and config must be derived from it | Refuted — arithmetic (28,232 ports / 60s TIME_WAIT), explicitly unmeasured per the retro it cites |
| F2 | HIGH | Breached only at 1–2 `frontend` replicas; safe at 3+ (1000/R per pod) | Refuted — client-side per-destination budget; one ClusterIP, so no division by R |
| F3 | HIGH | Consequence is ~2.1s turnover | Incomplete — `frontend`'s client is 2 hosts × 1000 = 2000 dials/s → ~4.3s |
| F4 | HIGH | Liveness budget = `initialDelay + failureThreshold × period` (~35s / ~95s) | Partly refuted — real deadline 25–35s / 85–95s; chart's own comment says 85s; unsafe direction for a guard |
| F5 | HIGH | Holding extra live memory adds CPU through Go's GC | Refuted — Go GC guide: cost tracks allocation rate; live heap cancels (ballast); true only under `GOMEMLIMIT`, which is unset |
| F6 | MEDIUM | (omission) no mention of `startupProbe` | Gap — upstream's prescribed mechanism; adding one later silently voids AD-26's bound |
| F7 | MEDIUM | CAP-3 reads "metricsquery's per-pod series" | Partly refuted — per-pod rates exist; per-pod p95 and per-pod CPU do not (`resourceusage.go` sums) |
| F8 | MEDIUM | Config is flags + chart-mounted YAML, no other source | Refuted — Metadata is a ConfigMap API read, no mount, no flag; profile is operator-side |
| F9 | MEDIUM | `checkout`'s 65s covers a Postgres chain; CPU limit throttles the pod | Refuted — `checkout` has no DB (NATS/JetStream chain); limits are per container |
| F10 | MEDIUM | (interaction) AD-3's cap vs AD-24's authority | Unrecorded — slower turnover worsens the per-pod imbalance AD-24 judges on (6.9× @5s vs 2.3× @1s) |
| F11 | MEDIUM | Bound MUST be shared "for the life of the process" | Under-specified — overturns `workloadgen.go:260-272`'s documented invariant without naming it; scope ambiguous |
| F12 | LOW | DRAKE AD-9 cited | Vocabulary accurate; "reads served-rate-per-CPU" inaccurate; DRAKE's own CloudBench blocker text now stale |
| F13 | LOW | line numbers, Capability Map, Stack | Cites resolve but drift (`:182` comment, `:273` missing, `:571-574` moved); 3 shipped CAPs unmapped; client_golang v1.24.1 vs v1.24.0 |

## Confirmed, not merely trusted

Every probe field (`frontend` 5/10/default-3; `catalog`/`checkout` 65/10/3), the 1000
in-flight bound, `MaxIdleConnsPerHost = inFlightCapacity()`, `DefaultConnLifetime = 1s`,
`httpclient.go:35`'s exact wording, the CPU requests/limits that make AD-26's starvation
premise real, the "third instance" claim (Epic 2 Finding A, Epic 3 Finding A), and all
three pieces of arithmetic (1000/1s = 1000/s; 1000/2 = 500 > 470 and 1000/3 = 333 < 470;
1000/470 = 2.13s) check out exactly as written. AD-26's Helm parenthetical ("Helm
attributes a `fail` to whichever template was rendering") is **empirically** confirmed —
`chart_test.go:1450-1457` documents and asserts it, and the test passes. Every Stack
image tag matches the chart; every `go.mod` pin matches the Stack except
`client_golang`'s patch digit.

## Sources

- [Kubernetes — Liveness, Readiness and Startup Probes](https://kubernetes.io/docs/concepts/configuration/liveness-readiness-startup-probes/)
- [Kubernetes — Pod Lifecycle (container probes)](https://kubernetes.io/docs/concepts/workloads/pods/pod-lifecycle/)
- [kubernetes/kubernetes — `pkg/kubelet/prober/worker.go`](https://raw.githubusercontent.com/kubernetes/kubernetes/master/pkg/kubelet/prober/worker.go)
- [A Guide to the Go Garbage Collector](https://tip.golang.org/doc/gc-guide)
- [NANOG — TCP TIME_WAIT and port exhaustion for servers](https://community.nanog.org/t/tcp-time-wait-and-port-exhaustion-for-servers/43752)
- [netdev — ephemeral port exhaustion with many source IPs (contrary data point)](https://lists.openwall.net/netdev/2011/07/13/39)
- [learnk8s — probe defaults](https://learnk8s.io/t/58a1c906-10dc-47e6-bd56-886c2c4eb25f?s=17)
- [gurubase — failureThreshold / periodSeconds worked example](https://gurubase.io/g/kubernetes/role-of-failureThreshold-and-periodSeconds-in-kubernetes-probe-spec)
