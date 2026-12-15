# The E1 conformance run, and table T1

Paper 1 section 5.1 claims that all five CloudBench interfaces are
exercised end to end on a live cluster. This directory is the evidence for
that sentence and nothing else. It does not rank anything, it does not
compare implementations, and no figure here belongs in section 6.

Two files do the work, and the split between them is the point:

| file | what it does |
|---|---|
| `run-e1.sh` | drives a live cluster and **records**; judges nothing |
| `analyse-e1.py` | **judges** a recorded run and emits T1; touches no cluster |
| `test_e1.py` | holds the judge to fixtures; in `make verify` via `check-conformance` |

A harness that both produced the numbers and graded them could not be
trusted to report its own failures. Section 6's probe is built the same
way, and that separation is what caught two real defects there.

## The five rows

| interface | the claim T1 records | how it is shown |
|---|---|---|
| Metadata | the declaration is internally consistent **and the cluster agrees with it** | every domain service declares an SLO and resources; `list_services()` returns exactly the declared domain services in declaration order; every dependency names a declared service; the served `resources` match both the live ConfigMap and the Deployments' actual limits |
| Workload | `set_rate` moves the offered rate | three settings (low, high, back to low); `target_rate` must follow each request exactly and `achieved_rate` must land within the project's own 0.05 tolerance |
| Metrics | offered and served are **distinct values from separate counters** | the two must be seen to *part company*; see the limit below |
| Lifecycle | `scale()` moves the replica count | `replicas_desired` rises by one and `replicas_ready` reaches it |
| Fault | `inject`/`clear` is observable and reversible | the fault port reports the type and at least one pod; the observed p95 rises by at least 2x; after `clear` the port is empty and p95 falls back within 1.5x of the healthy value |

A row is `PASS` only with positive evidence. A row with no evidence is
`UNPROVEN`, which is **not** a pass, and one undecided row is enough to
make the whole run `is_measurement: false`.

## Limits to carry into the paper

**The Metrics row cannot be carried by agreement.** At a healthy steady
state with a zero error rate, `offered_rate` and `served_throughput`
legitimately coincide — `metricsquery.Metrics` says so in its own comment:
"they only coincide when the error rate is exactly 0". So two equal numbers
are *consistent with* separate counters and also consistent with one
counter reported twice; they distinguish nothing. What carries the row is
the faulted phase, where the two part company, which only separate
counters can do. `analyse-e1.py` enforces this: a run in which they never
diverge is `UNPROVEN`, not `PASS`.

**Nor by jitter.** Divergence alone is not enough either. The two counters
differ by up to 0.80 req/s with no fault at all — scraping them a little
apart contributes about `rate x misalignment / window` to their rate
difference — so a strict inequality passes `offered 49.98 / served 50.01`
exactly as it passes a real separation. The faulted mean must therefore
clear `METRICS_DEFICIT_FLOOR_RPS`, stated by value in `analyse-e1.py` with
its derivation, and the deficit is averaged over five inject/clear cycles
because the noise is zero-mean while the queue the fault forms is not.
Below the floor the row is `UNPROVEN`. Raising the offered rate does **not**
sharpen this: it scales signal and noise together (measured —
`fault-magnitude/runs/20261215T114806Z-catalog-100ms` moved SNR only from
1.36 to 1.62 for a 3x rate).

**And the evidence it does carry is bounded.** A windowed deficit is equally
consistent with ONE counter sampled with lag. What a passing row shows is a
pipeline filling, not that two counters exist independently. The
three-counter identity that would settle it needs
`cloudbench_requests_failed_total`, which `deferred-work.md` names and which
is out of scope. `analyse-e1.py` prints this on every run, passing or not.

**A network fault silences the port that would measure it.** Measured
2026-12-14 (`runs/20261214T152323Z-e1`): with `latency` injected on
`catalog` at ~220 req/s, every RED value read `0.0` while the generator was
still achieving 199.99 req/s, because `replicas_ready` went to **0 of 3**
and Prometheus does not scrape unready endpoints. At the time of that run `fault-daemon` put a
fixed **250 ms** netem delay on every egress packet, a constant compiled
into `cmd/fault-daemon/main.go`, and `catalog`'s readiness probe allows
`timeoutSeconds: 1` with `failureThreshold: 3`; the budget goes three times
running and the pods leave the Service. The magnitude's own comment said it
was "chosen to be unambiguously visible in get_metrics's p95/error-rate
output" -- it was never held against the probe budget, and the probe wins.

**Which packets pay the delay, corrected.** An earlier version of this
paragraph said a fresh connection pays the delay on SYN, SYN-ACK, request
and response. That is wrong in a way that matters for sizing: netem is
applied as an **egress** root qdisc inside the pod's own namespace
(`cmd/fault-daemon/faultexec.go`), so only packets *leaving* the pod are
delayed -- the SYN-ACK and the response, not the kubelet's SYN or request.
The 4x cost at `catalog` comes from somewhere else: its `/readyz` pings
Postgres **and** Redis, and each of those is an egress round trip that pays
the delay too. A service whose readiness probe makes no dependency calls
(`frontend`'s is a static `/healthz`) pays about 2x.

**The magnitude is no longer compiled in.** It is
`faultDaemon.latencyDelay`, held at render time against every faultable
service's probe timeout
(`deploy/helm/cloudbench-benchmark/templates/_fault.tpl`), which refuses the
250 ms this section describes. The shipped value is a placeholder until a
recorded run produces one (spec-observable-latency-fault Story 2); this
section's figures describe the run above, not the chart's current default. This is section 5.3's F3 mechanism arriving
from the fault side. `analyse-e1.py` will not report it as a failed Fault
interface: it reads the effect through the readiness series instead, names
which channel carried the row, and refuses to claim the latency itself was
measured. That made the default fault type **`cpu-stress`** for a time.

**And `cpu-stress` does not perturb its target.** Measured 2026-12-14
(`runs/20261214T153539Z-e1`): injected on `catalog` at 50 req/s it was
correctly reported on all three pods and correctly cleared, but `p95_ms`
did not move (4.75 -> 4.75 -> 4.75) and `catalog`'s own `cpu_millicores`
**fell from 52 to 26**. The ephemeral container runs stress-ng with two
workers and no CPU limit of its own, so on a multi-core node it competes
with the node, not with the targeted container's share. Together with the
finding above, that meant for a time that **neither** fault type was
observable through the RED metrics on this cluster: `latency` disconnected
the channel, and `cpu-stress` never reached the target. Both are recorded
in `deferred-work.md` as decisions, not patches.

**That is resolved for `latency`, and the default is `latency` again.** The
250ms those runs used was compiled into fault-daemon; it is now
`faultDaemon.latencyDelay`, refused at render time above a probe-derived
ceiling, and measured. `fault-magnitude/README.md` holds the ladder: at the
shipped 100ms, `catalog`'s `replicas_ready` never leaves `replicas_desired`
and reported p95 rises from 4.75ms to 242.5ms, so the channel stays
connected and the fault is visible in it. Run
`runs/20261215T120027Z-e1` is the first with five PASS rows.
`cpu-stress` stays reachable with `--fault-type` and stays unobservable;
nothing here claims otherwise.

**The fault phase runs at a reduced rate (50 req/s), and that is a scoping
decision with a measured reason.** At 200 req/s a fault on `catalog` slows
its responses, `frontend` bounds nothing in flight, and its working set
passes the 64 Mi limit in seconds: on 2026-12-14 `frontend` was OOMKilled
(exit 137) **eight seconds into a life, four times**, inside the latency
run's fault window. E1's claim is only that inject/clear is observable and
reversible, which needs no particular rate. The queue amplification is a
finding in its own right, recorded in `deferred-work.md`; E1 is not where
it gets measured, and lowering this rate hides nothing. The analyser reads
the faulted p95 against a baseline taken at the **same reduced rate**, so a
rate change is never added to the fault's effect and reported as the fault.

**The Fault row inherits the first-bucket limitation.** At these rates a
warm pod's p95 sits inside `internal/metricsmw`'s first histogram bucket
(5 ms boundary), so a healthy p95 of `0.0` means "below the first bucket",
not "instant". When that happens the analyser says so and falls back to
reading the effect as a rise from zero, which is weaker evidence than a
ratio. The same limitation is stated under section 6's figure 1.

**`replicas_ready` is read through the Metrics port, not the API server.**
The row therefore shows that the interface *reports* the new replica
count, which is what section 5.1 claims; a direct `kubectl` read is in the
run directory beside it for anyone who wants the stronger statement.

**One run, one cluster, one node.** T1 is a conformance table, not a
distribution. Nothing here repeats, and nothing here should be quoted with
a mean or a range.

## What it refuses, and why each refusal exists

Every precondition was paid for by a real failure in this project.

1. **The served Metadata must match the live ConfigMap.** The control
   plane loads Metadata *once*, at startup, and a ConfigMap volume update
   does not reload it. On 2026-12-14 the live API served
   `frontend.memory_mib: 128` for hours after the chart, the ConfigMap and
   the Deployment had all moved to 64, because the control-plane pod
   predated the change by six weeks. A T1 row reading "Metadata internally
   consistent" off a stale in-process copy measures nothing. The fix is to
   roll the control-plane Deployment before the run; `analyse-e1.py` names
   the staleness as a stale copy rather than a chart error, so the finding
   is not misfiled as a packaging bug.
2. **No HPA may exist in the namespace.** `scale()` moving the replica
   count cannot be read while a second controller also owns `replicas`.
   Note that `helm upgrade` with no `-f`/`--set` implies `--reuse-values`,
   so a bare upgrade *keeps* a previously applied HPA — clearing it needs
   `--reset-values`.
3. **The autoscaler-owned marker must be clear.** With it set, `scale()`
   is refused `409 autoscaler_owned` **by design** — section 6's probe
   rests on exactly that refusal — so a T1 row would record correct
   behaviour as a failed interface. The analyser recognises the refusal
   text and says so rather than just failing the row.
4. **Every domain service Running with no restarts.** Section 6 lost two
   pilots to a crash-looping `frontend` one hop upstream of the service
   under test: a crash loop upstream presents downstream as a saturated
   request path, and nothing in the figures says so.

## Running it

```sh
# the cluster must be in the shipped default state: no HPA, marker clear
helm upgrade --install cloudbench-benchmark deploy/helm/cloudbench-benchmark \
        -n cloudbench --reset-values
kubectl -n cloudbench rollout restart deploy/control-plane   # see refusal 1
control-plane lifecycle autoscaler-owned clear               # see refusal 3
kubectl -n cloudbench port-forward svc/control-plane 18080:8080 &

cd conformance
./run-e1.sh                        # ~10 minutes; writes runs/<ts>-e1/
./run-e1.sh --fault-type latency --fault-rate 200   # reproduces the findings above
python3 -I analyse-e1.py runs/<ts>-e1 --out t1.json --t1 T1.md
```

`run-e1.sh` restores what it changed on the way out: the workload is
stopped, the service is scaled back to the replica count it started at, and
any fault is cleared. Pass `--no-restore` to leave the cluster as the run
left it.
