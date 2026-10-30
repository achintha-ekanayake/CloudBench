# trace-replay — CAP-9's check

**What this is.** CAP-9 asks one question: *can `cmd/profile-runner` and
`set_rate` replay a trace of thousands of short stages in real time?* The
pieces already existed and nothing had ever run a long trace end to end,
while two floors were already documented as biting exactly this case. This
directory is the check, not a feature: a trace generator, an analysis tool,
the tests that pin both, and one retained live run. Nothing under
`Benchmark/cmd/` or `Benchmark/internal/` was changed by it.

**The check reports; the human judges.** No pass threshold for CAP-9 is
invented here. The run reports CAP-9's three figures with the conditions and
the resolution each was measured at, and pass or fail is a human call
afterwards — the same handling Story 8.7's figures got, and the only one
consistent with "no invented numbers". The one threshold present is the
served-load floor, which is not a judgement about CAP-9 but a statement that
the run measured a live request path at all, and it is carried over from the
data that set it (`calibration/check-run.py` rule 6) rather than chosen here.

## The two floors (and a third thing the run found)

`cmd/profile-runner`'s `warnShortStages` already documents two floors the
generator imposes on how briefly a rate can be held. They come from
`internal/controlplane/workloadgen`, and both were found by the epic-7
retrospective (`A9`, `A48`) and documented rather than fixed, with Story 10
named as the forcing function.

**Floor A — one request interval.** Every `set_rate` restarts the pacer's
epoch and issued count, so a stage's first request is not due until a full
`1/rate` has elapsed. **A stage shorter than `1/rate` fires zero requests.**
It is a function of the stage's own rate, so it has no single duration: 1
req/s held for 500ms is below it; 150 req/s held for 10ms is not.
*Consequence:* such a stage is never a rate the generator "failed to reach"
— nothing was due. The analysis counts it as *fired nothing* and keeps that
count separate from *fired and missed*.

**Floor B — the 100ms wake period.** The pacing loop polls `g.interval` on
its ticker, whose period is `wakePeriod(interval)` clamped into
`[1ms, 100ms]`. A stage shorter than the current wake period can end before
the loop ever notices its rate, so **the previous stage's rate runs while
the artifact records this stage's**. *Consequence:* no figure from such a
stage is sound, in either direction. The analysis marks every sub-wake stage
unreliable and reports, as the control's evidence, how many of them had an
`achieved_rate` closer to the *previous* stage's configured rate than to
their own — and how many did not, because *which* rate actually ran is not
recoverable per stage.

**A third interaction, measured by this story and not previously
documented.** `SetRate` resets `windowStart` and `firedCount` immediately,
under the mutex. `run()`'s pacing loop only restarts its *epoch* on its next
wake-up — and until then its ticker is still running at the **previous**
rate's wake period. So the achieved-rate window opens up to
`wakePeriod(previous rate)` **before** the pacing epoch does, and a stage's
`achieved_rate` under-reports by about

    rate × wakePeriod(previous rate)   requests

which is up to `rate × 100ms` when the previous stage was slow. No requests
are lost — they were never due — and the offset decays to nothing as a stage
lengthens. It is a **reporting** offset on short stages, and it is the reason
a raw per-stage `achieved_rate` on a mixed trace must not be read as the
generator missing its rate. `analyse-run.py` reports it as a hypothesis with
a predicted magnitude, and reports the raw series as the figure of record
beside the offset-corrected one. See *The run of record* below for what it
measured, and *What was deliberately not changed* for why nothing was fixed.

## Generating a trace

```sh
python3 gen-trace.py --out-dir runs/<stamp> --seed 20261030 --stages 2000 --markers 12
```

Writes `trace.yaml` (a load profile `cmd/profile-runner` accepts unchanged)
and `manifest.json` (one row per stage: index, configured rate, configured
duration, its position in the configured schedule, the two floor flags, and
how many requests the schedule is actually *due*).

The same `--seed` emits byte-identical files on any Python build — the
sequence comes from a small LCG in the script, not from `random`, and
`test_trace_replay.py` pins it. That is what makes the retained run
repeatable.

**The trace is mixed, with deliberate sub-floor controls.** A uniform grid
of stages at or above both floors would test throughput only and leave the
floors invisible in the data. So stage durations and rates span the plausible
range and a minority of stages sit below each floor *on purpose*:

| band | what it is | floor A | floor B |
|---|---|---|---|
| `above-both` | 120–700ms at 10–150 req/s; the bulk of the trace | no | no |
| `sub-wake` | 10–90ms at 120–150 req/s | no | **yes** |
| `sub-interval` | 110ms–(1/rate) at 0.5–2.0 req/s | **yes** | no |
| `sub-both` | 20–90ms at 1–5 req/s | **yes** | **yes** |
| `marker-step` | a 4s hold at each of two rates, bracketing one large change | no | no |

Each control isolates one floor (or both), so the analysis's reporting rules
are exercised by data with a known answer rather than asserted in prose.
`test_trace_replay.py` checks every generated stage is actually in its own
band — the `sub-interval` band's duration ceiling is derived from its drawn
rate, so drifting above its own floor is a real risk.

**Why there are marker steps.** Rate-change latency is measured from the
recorder's per-pod `request_count` differences, so its resolution is the
scrape interval. A stage shorter than that interval has no interval of its
own in the series, so timing its rate change would mean reading a number the
instrument cannot produce. The marker steps hold a low rate and then a high
one, each for several scrape intervals, bracketing a large change — that is
where the figure is measurable. Their direction alternates, so the figure is
not only ever measured on a rate increase, and they are spread evenly through
the trace so a figure that degrades as the run goes on would be visible.

## Taking a run

```sh
# once: the benchmark deployed, images loaded, the control-plane reachable
kubectl -n cloudbench port-forward svc/control-plane 18080:8080

./run-replay.sh                       # defaults: seed 20261030, 2000 stages, 12 markers, 250ms
./run-replay.sh --stages 400 --markers 4 --interval 500ms --run-id trial
```

`run-replay.sh` is one command for the reason `calibration/run-calibration.sh`
is: a run reproduced from a remembered sequence of steps stops being
reproducible. It generates the trace, builds both binaries **before anything
is timed** (a cold `go run` compile inside the window would land inside a
timing measurement), starts the recorder, waits out a pre-roll, replays the
trace, waits for the recorder's post-roll, writes `run.json`, and runs the
analysis. Everything lands in `runs/<stamp>/`.

**Why the replay and the recorder run concurrently.** Two of CAP-9's three
figures come out of `cmd/profile-runner`'s own results artifact: stage timing
error from `start_time`/`end_time`, and the achieved-rate series from
`achieved_rate`. The third has no source there. `achieved_rate` is
`firedCount / (now − windowStart)` with `windowStart` reset on every
`SetRate`, so it is a **cumulative average since the change** — noisy at
first, converging with stage length — which cannot separate an instant switch
from a 90ms one. This epic has already withdrawn one claim to exactly that
error (Story 8.7's "cleanest run"). The signal is instead
`cmd/scaleout-recorder` sampling *while the replay runs*: its sample rows
carry the **raw** `request_count` per pod per tick, so consecutive rows
difference into a served rate at the scrape interval's resolution without
trusting the windowed `served_rate`. The two artifacts describe one run or
they describe nothing — hence concurrent.

**No new sampler and no generator change.** That is what keeps this a check.
AD-24's reasoning and Story 8.9's precedent both say reuse
`internal/scaleout`; a second scrape path would be a second definition of
"what the pod served", and this spec allows exactly one.

**The recorder's warmed judgement is inert here.** CAP-9 is about pacing, not
about whether a pod is warm, but the recorder refuses to start without a
thresholds artifact and `internal/warmjudge` makes `warmBaseline` mandatory
with no default (AD-24). `thresholds-inert.yaml` therefore supplies a
baseline nothing can match, exactly as `calibration/thresholds/bootstrap.yaml`
does, so every verdict is `ready-warming` under `supplied-baseline` and
meaningless by construction. `analyse-run.py` reads only `pod`, `ts`,
`seconds_since_start`, `request_count` and `error` from the sample rows —
never the stage column, never the derived rates, and never the events file.

**The service recorded is `frontend`,** because that is the one the generator
sends to (`workloadgen` posts `/orders` at frontend, AD-2), so frontend's
`cloudbench_requests_served_total` is the generator's own traffic arriving.
It counts 2xx/3xx only and excludes `/healthz`, `/readyz` and `/metrics`
(`internal/metricsmw`), so it is the generator's load and nothing else.

## Reading a run

```sh
python3 analyse-run.py runs/<stamp> [--json]
```

Each line is `[LEVEL] name: detail`, as `calibration/check-run.py` prints.
`--json` also writes `report.json` beside the artifacts. A `FAIL` means
either an unreadable run or the served-load rule saying the request path did
not carry the trace — never a CAP-9 verdict.

**Figure 1 — stage timing error.** Three series, because they answer
different questions: the per-stage **held error** (`end − start` minus
configured), the **inter-stage gap** (the next stage's start minus this
stage's end, which is what the `set_rate` and status round trips cost), and
the cumulative **drift** against the configured schedule. Drift is reported
*per stage* at ten checkpoints through the run: flat means a constant
per-stage cost, rising means a compounding one. Resolution:
`cmd/profile-runner`'s own `time.Now()` reads, written as RFC3339Nano — no
cluster signal and no second clock. Every stage is included, sub-floor ones
too, deliberately: a floor governs whether the generator *fires* during a
stage, not how long the runner held it.

**Figure 2 — the achieved-rate series.** The generator's **self-report**, not
a measurement of the request path. Quoted only over the `above-both` and
`marker-step` bands; every sub-floor band is reported separately and labelled
with the floor it sits below. Reported four ways, because the raw ratio alone
is misleading on short stages: the ratio itself, how many stages read within
**one whole request** of their configured rate (which is this figure's
resolution at that stage's window length), the shortfall counted in **whole
requests** per stage, and the epoch/window offset above with the
offset-corrected ratio beside the raw one. Resolution: a ~`d`-long window and
one whole request, i.e. ±`1/d` req/s.

**Figure 3 — rate-change latency.** From consecutive per-pod `request_count`
differences, summed across pods per tick, **never** from `achieved_rate`. For
each marker step the tool measures the settled level before and after
(median of the intervals fully inside each half, discarding the first second
so the transition is not folded into its own reference), takes the midpoint
between the two measured levels as the crossing threshold, and reports the
first interval after the change that crosses it — as a **bracket**
`[t_from − change, t_to − change]` with the midpoint as the point estimate,
because an interval is an average over its own window. A step whose measured
swing does not exceed the plateaus' own spread is reported **unresolved**
rather than given a number. The artifact's `achieved_rate` for the same
stages is printed beside it, as the generator's self-report and never as the
measurement. Resolution: one scrape interval (the *measured* median tick gap,
which exceeds the configured `--interval` because a scrape takes time) plus
the clock-alignment uncertainty below.

**The clock alignment.** `internal/scaleout`'s `rfc3339` formats a sample
row's `ts` with `time.RFC3339`, which **truncates to whole seconds**, while
its `seconds_since_start` is exact — and both describe the same instant. The
results artifact, by contrast, carries full precision. So every sample row
bounds the recorder's start to `[ts − sss, ts − sss + 1)`, and intersecting
those intervals over every row narrows it to whatever width the fractional
parts leave uncovered. The remaining half-width is reported as the alignment
uncertainty and **added to figure 3's resolution**, because a figure joined
across two clocks cannot be quoted more precisely than the join. If the
intervals do not intersect (the wall clock moved relative to the recorder's
elapsed time) the tool says so and widens the uncertainty to the full second
rather than reporting a precision the data does not support.

**The served-load rule.** `achieved_rate` is the generator's open-loop *send*
rate, not successful responses: in Story 8.7's collapsed run it read
199.96/200 while the service served 0.2 req/s. So every figure that reads the
artifact needs a rule beside it saying whether the path carried the load at
all. This is `check-run.py` rule 6 applied to a replay — each pod's own
served rate from the raw counters, summed, against what the schedule asked
for — with the same **0.5 floor** and the same two limits carried over
verbatim: *it separates a dead request path from a live one and has no
calibrated behaviour between 0.5 and 1.0*, and *the sum skips unscrapable
ticks, so a partially unreadable service is measured only over the ticks it
answered*. What the schedule "asked for" comes from the manifest's own
`expected_requests`, which is **zero for a sub-interval stage** — the pacer
had nothing due there, so counting `rate × duration` would measure the run
against demand that never existed.

**Partial runs are valid.** If the replay is interrupted or the control plane
refuses mid-trace, the stages that did execute are still reported and the
stopping point is named. The join is on the artifact's `source_entry`, not on
position, so a short artifact lines up instead of silently shifting.

## Tests

```sh
python3 test_trace_replay.py          # or: make check-trace-replay, from Benchmark/
```

Wired into `make verify`. The tools decide what the run *means*, so they are
the part that must be tested — Story 8.7 shipped its analysis tools outside
the gate and a late review found a crash on 16 of 48 retained runs plus two
tools disagreeing by 535s about the same run.

The fixtures are **synthetic and built in code**, not committed as a run
directory: a hand-written run directory sitting beside `runs/` would be
indistinguishable from a measurement. They model the two floors and one known
rate-change lag, so each reporting rule is exercised against a known answer.
The sharpest of them: the fixture's artifact reports every stage's
`achieved_rate` as **exactly** its configured rate while the sample series
carries a 0.6s lag, so a latency computed from `achieved_rate` would come out
at zero — and the test asserts the measured figure is the lag. The fixture
also fills the derived `served_rate` column with `-999` everywhere, so a tool
that read it could not produce the right numbers. The retained run under
`runs/` is tested too, for what a real run can pin: that it still parses,
that no rule crashes on it, and that all three figures are present.

## The run of record

See `runs/`. One run is retained, with its profile, manifest, results
artifact, sample JSONL, `run.json` and `report.json` together, the way
`calibration/runs/` retains a run. `run.json` carries the conditions; the
figures and their resolutions are in `report.json` and summarised below.

<!-- RUN-OF-RECORD -->

## What was deliberately not changed

- **`set_rate`'s accepted range and open-loop pacing** stay exactly as they
  are (AD-23). Only `rate <= 0` is rejected; there is no upper bound and no
  cap.
- **No new tunable.** Nothing in this directory adds a knob to the generator,
  the chart or the API.
- **No second definition of achieved rate.** There is one, in `workloadgen`,
  and this check reads it rather than restating it. The epoch/window offset
  above is reported as a measured property of that one definition, with the
  raw series kept as the figure of record — not replaced by a corrected one.
- **No change to the 10s metrics window (AD-15) or to any metric name, label
  or unit (AD-4).**
- **No seeded arrival process** — out of scope for this spec.
- **Nothing in `Benchmark/cmd/` or `Benchmark/internal/`.** The one
  production-tree change is the `check-trace-replay` target in
  `Benchmark/Makefile`, which puts these tools inside `make verify`.

Fixing the epoch/window offset would mean changing either `AchievedRate`'s
window or the pacer's epoch reset, and both touch the single definition this
spec's constraints protect — so it is recorded as a measured finding for a
human to decide on, not fixed here. The polling-not-signalling design it
comes from was a deliberate choice (Story 5.2) made to avoid a
`Stop()`/`SetRate()` race on an unbuffered channel.
