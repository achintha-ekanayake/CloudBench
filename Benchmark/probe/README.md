# The section 6 discriminating probe

One short study, for one claim: **a consumer of the benchmark behaves
measurably differently when the benchmark declares different startup
dynamics** -- therefore a benchmark that cannot declare or vary startup
delay cannot support a fair comparison of the things that react to it.

The consumer is the stock Kubernetes HPA on CPU, pointed at `catalog` and
offered one identical declared load profile under two warm-up presets:
`off` and `jvm-like`. Everything else is held. The arms differ by exactly
one file.

## The HPA is an instrument, not a subject

Read this before writing a sentence about a probe run.

CloudBench does not autoscale itself and does not evaluate autoscalers
(`docs/00-locked-definition-v3.md` section 1, unchanged at v3 by this
work). There is **one** autoscaler in the whole experiment and it is stood
up as a measuring instrument, because a benchmark-side property -- the
Ready-to-warmed gap the warm-up dial controls -- is only observable through
something that reacts to it. Nothing here ranks autoscalers, no second
autoscaler appears, no control-plane code reads an HPA object, no endpoint
changed shape and no metric was renamed (AD-1, AD-4, AD-16). The chart's
HPA support stays **off by default**; this directory applies it as an
overlay.

A three-autoscaler comparison -- HPA, KEDA, and a predictive scaler, with a
ranking claim -- is a different paper and a different design (`paper/
OUTLINE.md`, Decision B3). If a sentence about this probe starts to read as
HPA-vs-anything, it is the wrong sentence.

## What a probe run is

`./run-probe.sh <off|jvm-like>` is one arm, one repeat. It:

1. applies **chart defaults + the arm's preset + `values/probe-apparatus.yaml`**
   with `helm upgrade` -- **phase one of two**, everything that touches the
   pod template and nothing else (never `--reuse-values`: an arm's
   configuration has to be exactly those three things, or two repeats can
   differ by whatever a previous command left in the release);
2. scales `catalog` to the HPA's floor **operator-side, before the marker**,
   and rolls **the whole request path** -- `catalog`, `frontend`, `checkout`,
   `orders` -- so every arm starts from freshly created pods, then refuses if
   any of them is not Running or has restarted since that roll, or if a
   datastore is not Ready (the datastores hold the seeded schema and are
   checked rather than rolled). The same check runs again at the recorder's
   start, because the ladder is 510s of real load. **Two `jvm-like` pilots
   were lost to the absence of this**, 25 minutes each, against a `frontend`
   pod that had been up 46 days with 69 restarts: a crash loop one hop
   upstream presents downstream as a saturated request path, and the harness
   rolled and judged `catalog` alone;
3. refuses before any load if the three values files do not **render** an
   HPA, if its floor is below two, or if the pre-measurement *minus the
   recorder's pre-roll* does not clear the arm's own declared climb with
   the tolerance that preset states;
4. sets the **autoscaler-owned marker** -- for every run, not as a courtesy:
   for the duration of a run the autoscaler is the only legitimate writer
   of `replicas`;
5. drives `profiles/discriminating-probe.yaml` through `cmd/profile-runner`
   and records `catalog` with `cmd/scaleout-recorder` **concurrently** --
   the two artifacts describe one run or they describe nothing. No
   `--scale-to`: the HPA owns `replicas`. `--seed-prewindow-warm true`: the
   two pods already Ready are the reference;
6. at the measurement step, **phase two**: a second `helm upgrade` adding
   `values/hpa-catalog.yaml` attaches the HPA, then verifies the live
   object against the figures read out of that file beforehand and refuses
   the run if the pod set changed across the upgrade;
7. refuses the run if the generator did not achieve the rate, if an
   operator `scale()` was *not* refused `409 autoscaler_owned`, if a pod
   restarted inside the window, or if either process exited non-zero;
8. writes `run.json` -- everything a figure must be able to cite -- and
   resets the episode so the next repeat starts from a declared baseline;
9. runs `analyse-probe.py` over the run and propagates its verdict.

`analyse-probe.py <run-dir> [...]` reports the three figures per run and,
given several, partitions them by arm, aggregates the ones it admits, and
**names every run it excluded and why**. It also checks that the arms were
comparable, which is the only thing that makes a difference between them
attributable to the preset.

```sh
# the pilot: one cell, no reset, answers "is 400 req/s achievable at all"
./run-probe.sh off --repeat 0 --no-reset

# the matrix: serialised, one at a time, never in parallel
./run-matrix.sh --repeats 3

# the figure
python3 -I analyse-probe.py runs/*-off-r[123] runs/*-jvm-like-r[123] --out runs/matrix.json

# re-read a run recorded before run.json carried thresholds_window_seconds
python3 -I analyse-probe.py --settled-from 60 runs/<run-id>
```

## The settings it was read under

| | |
|---|---|
| Service dialled, service autoscaled | `catalog` only |
| Offered rate | 400 req/s through the Workload API (frontend's `POST /orders`, AD-2) |
| Warm-up ladder | 100, 200 req/s at 60s a rung, then 300 req/s for 480s (600s of pre-measurement, a 510s lead before the recorder starts) |
| Reference window (recorder pre-roll) | 90s at 300 req/s |
| Measurement | 400 req/s held 13m, then a 30s drain |
| HPA | CPU at **35%** of the **100m request**, bounds **2-3**, `behavior` set explicitly |
| When the HPA is attached | **at the measurement step**, not before the ladder |
| Scale-up / scale-down stabilisation | 0s / 1800s |
| CPU request **!=** limit | request **100m**, limit **250m** (memory 256Mi both sides) |
| QoS class | **Burstable** (request != limit), not Guaranteed -- see below |
| Liveness runway | `initialDelaySeconds` 180, `periodSeconds` 10, `failureThreshold` 30 = 470s |
| Thresholds artifact | `calibration/thresholds/go.yaml` (window 60s, `warmSustainedFor` 30s) |
| Conditions | single node, nothing else scheduled, images pre-loaded, runs serialised, autoscaler-owned marker set |

**Why 400 req/s at 35% of a 100m request (Decision 1a).** A warm `catalog` pod at the
calibrated 200 req/s uses ~22-28m of its 250m request -- 9-11% -- so an HPA on CPU has no
operating point there at all. 400 req/s was the first attempt at one, and **the first pilot
measured it as still not firing**: two warm pods drew **42-47m**, which is 17-19% of a 250m
request against a 20% target, and the HPA's own status recorded `desiredReplicas: 2`,
"recommended size matches current size", for the whole 781-round window.

The offered rate did not move, because the pilot proved the request path carries it (served
load **1.000** of 400 req/s offered). **The denominator moved.** An HPA's CPU utilisation is
a percentage *of the request*, so `values/probe-apparatus.yaml` sets
`catalog.resources.requests.cpu: 100m` and leaves `limits.cpu: 250m` alone. The same measured
42-47m is then **42-47% utilisation** against a **35% target**: two pods sit ~10 points above
it and fire, three land near 28-31% and settle. The chart expresses requests and limits
independently and says requests drive an HPA's utilisation, so this needs no chart change.

**Why the limit stays at 250m.** Every shipped preset was calibrated at a 250m CPU *limit*,
and the throttling ceiling that calibration measured under is what the dial's curve
describes. The limit sets the CFS quota, so the pod's ceiling -- and therefore the saturation
behaviour the presets encode -- is identical to the calibration runs'. Only the request, which
is what the autoscaler divides by, is different.

**The two consequences of request != limit, stated rather than discovered.**

1. **QoS: Guaranteed -> Burstable.** Guaranteed requires request == limit for *every*
   resource, so a 100m request against a 250m limit drops the pod to Burstable. Under node
   memory pressure a Burstable pod is evicted before a Guaranteed one. The probe runs
   serialised on an idle single node with nothing else scheduled, so the eviction ordering has
   nothing to act on -- and a restart or a vanished pod is refused as a measurement anyway,
   with the artifacts kept as evidence.
2. **CPU shares scale with the request**, so on a *busy* node this pod would get a smaller
   slice than a 250m request would. Same answer: idle single node, runs serialised. The
   quota, which is what bounds the pod, comes from the limit and is unchanged.

No calibration run used a 100m request, so Decision 1a required **one short confirming pilot
showing served rate and per-pod CPU unchanged** against `runs/20261122T101811Z-off-pilot`
before the matrix runs. That pilot has been run -- `runs/20261122T120651Z-off-confirm` -- and
it holds: per-pod CPU 42m against the 42m `metrics-server` read under the 250m request, served
rate 400.0 at share 1.0000 of offered. Only the denominator moved, which is the whole claim.
Under the 35% target the HPA fired, scaling 2 -> 3 sixteen seconds after the step, and the
run's Ready-to-warmed gap is 3.37s. It used `--no-reset`, so `analyse-probe.py` marks it
`is_measurement: false` and no figure may pool it -- a go/no-go cell is evidence about the
apparatus, not a data point in F4.

**Why the HPA is attached at the measurement step, not before the ladder (Decision 1b).** The
chart applies a preset to the whole `catalog` Deployment, so in the `jvm-like` arm the two
*reference* pods are dialled too -- and the dial's `cpu` knob is a per-request CPU **burn**
(`internal/warmup`: "the only mechanism that lowers served rate while raising CPU use"). An
HPA present during the ladder would see those pods well above any workable target and scale
out before the measurement step, leaving three pods and nothing to scale out from. So the
apparatus is split in two: `values/probe-apparatus.yaml` carries everything that touches the
pod template and goes on before the pods exist, and `values/hpa-catalog.yaml` carries the HPA
alone and is applied by a second `helm upgrade` at the step. That upgrade renders a
byte-identical Deployment, so Helm has nothing to patch on the pod template -- and
`run-probe.sh` **checks** that by comparing the pod identities across it, refusing the run if
the pod set changed, because a rollout there would swap the two warm reference pods for cold
ones while every other rule still passed.

**Why the pre-measurement is 600s in both arms, and why the figure that matters is the
510s lead (Decision 1b, corrected 2026-12-14).** `jvm-like` declares a **377.1s** climb, so a
pre-measurement shorter than that leaves its reference pods still ramping at the step:
seeding them `warm-at-start` would make the reference a *cold* pod's capacity, which is the
`AuthorityBaseline` confound in a different costume.

**60+60+270 = 390s clears 377.1s and was still wrong**, which the first live `jvm-like` pilot
showed (`runs/20261214T062602Z-jvm-like-r0`). The recorder opens its reference window
`--pre-roll` seconds *before* the step, so at 390s that window ran t=300-390s -- the steepest
stretch of the S-curve, capacity 0.55 -> 1.0 -- and the median it exists to hold still inside
a 0.05 epsilon was climbing through it. The pilot refused at that same instant, reading
**205 of the ladder's 300 req/s**: 0.68 is the dial's own declared capacity at t=300s, not a
saturated request path, and the same path serves 400 req/s at share 1.0000 in
`runs/20261122T120651Z-off-confirm`. The gate was reading the treatment.

So the rule is on the **lead** -- pre-measurement minus pre-roll -- and it carries the
tolerance the preset states: `max(20% of the measured gap, half the window, half the observed
range)`, whose relative term binds at 75.4s. 60+60+480 = 600s leaves a **510s** lead against
a 453s requirement, covering the slowest of the preset's five calibration reps (421.15s). A
lead of exactly the climb would refuse the slow half of runs.

The `off` arm gets the same longer ladder harmlessly -- it is one identical profile file,
which is the only form of "both arms were offered the same load" an artifact can carry.
`run-probe.sh` reads the climb off the arm's own preset and refuses a lead that does not
clear it, so a preset with a longer ramp fails the run rather than quietly spoiling it.

**Why bounds 2-3.** `warmjudge.MinWarmPodsForMedian` is 2. Below it the
newcomer is judged against the single-pod `warmBaseline`, which Story 8.7's
Finding 5 measured as up to 15.8% too high for a pod that shares the
offered rate -- so `warm` latches on a noise excursion rather than on the
pod warming. A floor of 2 guarantees the two warm reference pods the median
authority needs, and a ceiling of 3 keeps the run in the same 2 -> 3 regime
the calibration method was changed to.

**Why `behavior` is set at all.** Left unset, Kubernetes applies a 300s
scale-*down* stabilisation window, which on a run of this length silently
dominates the result. Section 6 reads the scale-*up* path. The scale-down
window is pinned longer than a whole run so the series carries exactly one
scale event rather than a flap -- a condition of the measurement, recorded
with it, and **not** a claim about how an HPA should be configured.

## What the matrix measured (2026-12-14)

`run-matrix.sh --repeats 3` ran two arms x three repeats, strictly serialised,
~25 minutes a cell. All six cells came back `is_measurement: true`, nothing was
excluded, and the analyser PASSed comparability: profile, offered rate, HPA
settings, image digest, probe runway and thresholds identical across every
admitted run, only the preset differing. Data:
`runs/matrix-20261214T142353Z.json`.

| figure | `off` (n=3) | `jvm-like` (n=3) |
|---|---|---|
| Ready-to-warmed gap | mean **6.30s**, median 6.60, min 5.68, max 6.61, range 0.93 | mean **384.36s**, median 386.69, min 376.62, max 389.76, range 13.14 |
| declared-SLO violation | mean 0.00s (all three 0.00) | mean 2.00s, median 0.00, max 6.00 |
| served-rate shortfall | mean 0.00s (0 requests unserved) | mean 0.00s (0 requests unserved) |

Every cell offered and served 400.0 of 400 req/s at share 1.000, seeded two warm
reference pods before the first scale, judged under `median-warm-pod`, and had an
operator `scale()` refused `409 autoscaler_owned` mid-window.

**Only the gap separates the arms, and the other two figures must be reported as
null results rather than left out.** Served-rate shortfall is 0.00s on both
sides. The `jvm-like` SLO mean of 2.00s comes entirely from one cell (`r3`,
6.00s, worst pod p95 164.05ms); the other two read 0.00s at p95 90.96 and
86.91ms, so with the range equal to the max the mean sits inside its own noise
band -- which is exactly the first-bucket limitation stated under figure 1 below,
showing up in the data. What section 6 may say is that a dialled service at this
operating point costs warm-up time, not throughput and not -- reliably -- latency.

The gap, by contrast, separates cleanly: the arms' ranges do not touch (376.62s
min against 6.61s max) and the separation clears the dialled arm's own tolerance
band (20% of 384.36s = 76.9s) about five times over. The dial declared warm
15.10, 4.62 and 12.66s early across the three repeats, all inside the preset's
+/-75s.

### Rendering the figure

```sh
python3 render-f4.py \
  --matrix runs/matrix-20261214T142353Z.json \
  --out ../../paper/figures/F4-discrimination.svg \
  --caption ../../paper/figures/F4-discrimination.md
```

`render-f4.py` draws F4 from the matrix artifact, never from numbers retyped out
of this README, and writes the caption from the same artifact -- so the figure,
its caption and the measurement cannot drift apart. Three panels, because the
measurement produced one result and two null results and both have to be shown:
**A** the Ready-to-warmed gap (the result, with the declared dial marked),
**B** declared-SLO violation and **C** served-rate shortfall, each labelled *does
not separate the arms*. Every run is drawn as its own point; no error bar is
drawn, because n=3 does not support one.

It inherits the analyser's refusals rather than re-deciding them: it will not
draw a figure from a matrix that is not `comparable`, one with any excluded run,
any cell that is not a measurement, or an arm with fewer than the three
repetitions section 6 states. `test_render_f4.py` (in `make check-probe`) pins
those refusals, pins that the committed SVG is exactly what the committed matrix
renders to -- so a hand-edited or stale figure fails the gate -- and pins that
nothing is drawn outside the frame or on top of a data point.

The output is a standalone SVG with no script, no external reference and no
embedded font, in the spirit of `cmd/scaleout-report`'s self-contained HTML. For
a pdflatex submission convert it once at the end (`rsvg-convert -f pdf`, or
inkscape); **neither converter was installed in the environment the figure was
rendered in, so the PDF path is unverified.**

## The three figures, and what each is worth

1. **`declared_slo_violation_seconds` -- the headline.** Seconds of the
   measurement window in which at least one pod's windowed p95 exceeded the
   latency the **application itself declares** through the Metadata
   interface: `files/metadata.yaml` gives `catalog` `latency_p99_ms: 150`
   and `error_rate_max: 0.01`. The threshold comes from the contract, so
   section 6 stays a claim about the contract.

   It is a **lower bound** twice over. The recorder keeps a per-pod p95,
   not a service-wide p99: p95 <= p99 over the same window, so a p95 above
   the threshold implies a p99 above it, and the step from one pod to the
   service holds while the pods carry roughly equal shares (at <= 5
   replicas, one pod's 5% is at least 1% of the whole). And **at this rate
   a warm pod's p95 is ~4.75ms, inside `internal/metricsmw`'s first
   histogram bucket** (first boundary 5ms), so latency carries signal only
   while something is actually throttling the request path. A reported zero
   means "no pod's p95 left the first bucket", not "the SLO was met
   comfortably". Finer buckets would be an AD-4 change.

   **AMENDED 2026-12-22 (Story 10.2, `spec-calibration-records`). The AD-4
   change landed as Story 10.1 and this paragraph's premise no longer holds
   for new runs, but the figures recorded in `runs/` are unchanged and still
   have to be read under it.** The boundaries now reach 0.05ms and a warm Go
   pod's measured p95 at the ratified 200 req/s is 0.4617ms. For the retained
   matrix that means a clean split, and the split is the useful part:
   `worst_pod_p95_ms` values sitting at ~4.75 (the matrix carries
   4.750000000000001, 4.750678765361531 and 4.750000000000001) are the
   **interpolation artifact and carry no latency information**, while a value
   materially above 5ms — such as the 164.05ms arm quoted earlier in this
   document — was **always a real measurement**, because it left the first
   bucket. That rule is general: across every record in this repository, a
   figure at or near 4.75 is an artifact and a figure well above 5ms is not.
   The three artifact values are **not** re-stamped here: the probe stored
   only the derived p95, so a real figure needs a fresh run under the new
   boundaries, and that run is not this story's.

   The declared `error_rate_max` has **no counterpart here**: the recorder
   scrapes `cloudbench_requests_served_total` and not the offered counter,
   so a per-pod error rate is not derivable from the retained series. The
   served-rate shortfall below is the quantity that stands in for it, and
   it is reported separately rather than dressed up as an error rate.

   **Where the figure window starts, and why it is not the step.** The
   recorder derives `served_rate`, `cpu_cores` and `p95_latency_ms` over a
   **trailing window** -- the thresholds artifact's own `window`, 60s with
   the shipped file -- so for the first window after the step to the
   measurement rate every one of those figures still has part of the
   ladder's top rung inside it. Measured on the first pilot: the aggregate
   windowed served rate read exactly 300.0 req/s at the step and climbed
   smoothly from there. So the sample-derived figures begin **one window
   after the step**, when the whole derivation window lies inside the
   measurement stage; `run.json` records `thresholds_window_seconds` and
   the analyser reports where it started. Started at the step instead, a
   shortfall detector flags the whole first window in every run of every
   arm alike -- a constant offset dressed up as a measurement. The gap
   figure is unaffected: it comes from event rows, which are instants.

2. **`served_rate_shortfall_seconds` -- immune to the bucket limitation.**
   Seconds in which the pods' aggregate served rate was more than
   `SHORTFALL_EPSILON` (0.05, the figure this project already uses for an
   achieved rate) below the offered rate, plus the integral of the
   shortfall in requests. Built from raw per-pod `served_rate` -- the
   recorder's own windowed first difference of the served counter -- and
   **never** from `achieved_rate`, which is the generator's open-loop send
   rate and read 199.96/200 while a service served 0.2 req/s (Finding 24b).

   It is **conservative by a measured amount**: the generator drives
   frontend, which fans out to `catalog`, so catalog serves slightly more
   than one request per offered request (the sixteen citable calibration
   runs land at 1.053-1.116 on the same ratio). Each run's own ratio is
   reported as `fanout_ratio`. The consequence is that this detector flags
   only rounds where the service failed to carry even the offered rate and
   under-reports a small shortfall.

3. **`ready_to_warmed_gap_seconds` -- the Standard's own measurable, and
   the quantity the scaler was blind to.** The newcomer's Ready instant to
   its measured `warmed` instant, computed and attributed to a pod by the
   same rules `calibration/check-run.py` uses, so the two tools cannot
   disagree about a run. On the dialled arm the dial's own **declared**
   marker is reported beside it, never instead of it (AD-24: the
   measurement is the sole authority).

## What is refused, and what is merely recorded

| State | Treatment |
|---|---|
| Generator did not achieve the rate | refused -- at the ladder's top rung before any recording is spent, and again at the settle, where it aborts the run and keeps the artifacts |
| Fewer than two warm pods at the first scale | refused, naming the `AuthorityBaseline` confound |
| HPA absent, mis-targeted, or floor below 2 | refused before load: the instrument is missing |
| A restart inside the window | refused as a measurement; artifacts kept as evidence |
| Latch under `supplied-baseline`, or a latch that did not hold | refused (Findings 6, 10) |
| An operator `scale()` that was not refused `409 autoscaler_owned` | refused: the replica series is not the autoscaler's alone |
| Reset refused because the marker was left set | the marker is cleared, the reset re-run, the marker re-set; a reset that still refuses stops the matrix |
| `--no-reset` was passed | excluded from any aggregate: that run is a pilot |
| **The HPA never scaled** | **recorded and flagged -- a datum about the arm, not an error.** It loses only the figure that needs a newcomer |

A refused run keeps every artifact it produced. `run.json` carries the
refusal by name and `analyse-probe.py` excludes the run by name. A quietly
dropped repeat is how a figure stops being reproducible -- the mistake
`calibration/runs/citable.txt` exists to prevent.

## Limitations to carry into the paper

- **The arms' reference pods are dialled too, and that is what sizes the ladder.** The chart
  applies a preset to the whole `catalog` Deployment, so in the `jvm-like` arm the two
  pre-window *reference* pods are themselves ramping. It is handled rather than ignored --
  600s of pre-measurement leaves a 510s lead that clears the declared 377.1s climb with its
  stated tolerance in both arms, the liveness runway is widened to 470s so a burning pod is
  not killed mid-climb, and the HPA is attached at the measurement step so those pods cannot
  fire it early (Decision 1b) -- but it is the reason a repeat costs ~25 minutes, and it is a
  property of the chart's per-service dial that any future arm with a slower preset inherits.
  The 2026-12-14 correction is the cautionary case: the first version of this rule cleared
  the climb against the pre-measurement total and left the reference window inside the climb,
  which passed every check in the suite.
- **The operating point is outside the presets' calibrated rate.** The
  presets were measured at 200 req/s on `catalog` alone; this probe runs at
  400. The dial's ramp is a function of time, not of load, so the
  *declared* curve is unaffected -- but the warm *baseline* a pod is judged
  against is load-dependent (Finding 5), and the thresholds artifact's
  figures were recorded at a different per-pod rate. Here that baseline is
  only a fallback: with two seeded reference pods the live median governs.
- **The reference's trailing window straddles the scale.** At the scale
  instant the two reference pods are carrying ~200 req/s each; afterwards
  ~133 each. The recorder's reference is a trailing 60s median, so for the
  first window after the scale it mixes the two per-pod loads. This is a
  property of the calibration method too (`run-calibration.sh` holds the
  scale for one window at the final rate and the per-pod rate still steps
  at the scale instant), and it matters most for a *fast* arm whose gap is
  of the same order as the window -- so the `off` arm's gap should be read
  as **a bound within one window**, exactly as `go-like`'s 26.2s is.
- **One cluster, one node, kind.** No node autoscaler, no node-provisioning
  delay, no cloud. `maxReplicas` is 3 because a higher ceiling on one node
  buys Pending pods.
- **No seeded arrival process.** The profile is a step schedule of constant
  rates, and the generator is open-loop.
- **A dialled newcomer burns CPU it does not serve with.** That is what the
  dial is (AD-25) and it is the treatment, but it means the arm's CPU
  utilisation series is not comparable to the control's pod-for-pod -- only
  the replica decisions and the three figures above are.

## Files

| | |
|---|---|
| `run-probe.sh` | one arm, one repeat, with every refusal above |
| `run-matrix.sh` | both arms x N repeats, strictly serialised. A loop and nothing else: it owns the order, never a rule |
| `profiles/discriminating-probe.yaml` | the one declared load profile both arms are offered |
| `values/probe-apparatus.yaml` | everything that touches the pod template and must be in place before the pods exist: the 100m CPU request against the untouched 250m limit, and the widened liveness runway. Applied to both arms |
| `values/hpa-catalog.yaml` | the HPA and nothing else -- bounds, control law, behaviour. Applied to both arms by a second `helm upgrade` **at the measurement step** |
| `analyse-probe.py` | the three figures per run; per arm, the aggregate F4 quotes |
| `test_probe.py` | golden tests: one boundary case per refusal, the floors, the comparability rules, and the profile-to-script agreement |
| `runs/<run-id>/` | `run.json`, the two JSONL files, `profile-result-*.json`, `report.json`, and both processes' logs |

`make check-probe` from `Benchmark/` runs the golden tests, and `make
verify` includes it. The fixtures are synthesised in a tempdir, so the
suite needs no cluster and takes under a second -- which is the point:
`check-calibration` and `check-trace-replay` both exist because the tools
they cover shipped untested and were found wrong later.
