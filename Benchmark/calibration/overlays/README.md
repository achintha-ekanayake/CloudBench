# Warm-up overlay artifacts

One JSON per runtime per mode, written by `../overlay.py`. They exist
because of AD-24: the dial's `warm` is a **declared** marker and
measurement is the sole authority, so a report has to show the dial's
claim *beside* the measured verdict rather than in place of it.

**Nothing renders these yet.** This file used to say they are what Story
8.12's HTML timeline renders; that is no longer true. Story 8.12 shipped
`cmd/scaleout-report` with the four views `_bmad-output/specs/spec-autoscaler-readiness/epics.md` assigns it (that file, not the
six-epic `planning-artifacts/epics.md`, which stops at Epic 6) — the
per-pod series, latency and CPU against time, the per-pod timeline, and
the Ready-to-warmed gap as a sensitivity curve over the warmed thresholds
— and the **dial-overlay view was split out at that story's scope gate
(2026-10-31, human decision)** and logged as its own entry in
`_bmad-output/implementation-artifacts/deferred-work.md`. That entry is
where the renderer for these artifacts is tracked, and it names the
honesty fields below that whoever picks it up must carry through. The
shipped report reads the two JSONL files only; it never reads an overlay
artifact, and it says so on the page.

Until then `check-run.py` and the shipped report are what read a dialled
run: the report shows the dial's declared `warmed` marker beside the
measured verdict, selected on `source`, but draws no configured curve.

```sh
python3 -I ../overlay.py java                      # derived mode
python3 -I ../overlay.py go --mode dial-on \
        --runs ../runs/<run-id> --label "go-like applied"
```

## The two modes, and why the distinction is the point

| mode | compares | what agreement proves |
|---|---|---|
| `derived` | a preset against the runs it was derived from | **nothing about the dial.** Deviations are near zero by construction. It is a consistency check: it catches a preset that has drifted from its own provenance. |
| `dial-on` | a configured curve against fresh runs recorded with it applied | a real result. The configured curve is an *input* to the run, so agreement is evidence and disagreement is a failure. |

Every `derived` artifact carries `"circular": true` so a reader — or a
renderer — cannot mistake one for the other.

## Containment vs equality

`comparison` says which test was applied, and it is not a free choice:

- **`equality`** — used where the measured gap exceeds the runtime's own
  measurement window, so the figure is a quantity. The dial must
  *reproduce* the delay: `|measured - declared| <= tolerance`.
- **`containment`** — used where the measured gap is *below* the window, so
  it is an upper bound rather than a figure, and so is the preset's figure
  derived from one. Two bounds cannot be differenced. The test is
  `measured - declared <= tolerance`.

Python against `go-like` is the live case: 7.5s measured against 26s
declared fails an equality test at Python's ±15s and is perfectly
consistent as a bound, since 7.5s ≤ 26s. Reporting that as a failure would
assert a difference this instrument cannot resolve — so it is reported as
`within-bound`, with a caveat saying plainly that a researcher dialling
Python with `go-like` gets a warm-up **slower than the real one**. That is
the cost of one preset serving the whole fast class, stated rather than
hidden by a verdict.

## Tolerance

`max(20% of the mean gap, half the window, half the observed range)`.

The third term exists because the first two were set against a three-repeat
spread, and five repeats widened Node's spread 5.7-fold — leaving the
tolerance tighter than the measurement's own reproducibility. A tolerance a
measurement cannot itself hit is not a tolerance. Each artifact records all
three terms under `tolerance.terms_seconds`, so which one binds is visible
rather than inferred.

## Reading one honestly

Every artifact carries `caveats`, and they are not boilerplate — they state
which figures are bounds, that the ramp table is the **monotonic envelope**
of a curve that is not monotonic, that only the `cpu` knob is encoded
because no request-time curve was measured (AD-4), and that a preset
calibrated at 250m describes only 250m. The repeat count is also flagged
against the literature: Barrett et al., *Virtual Machine Warmup Blows Hot
and Cold* (OOPSLA 2017, doi:10.1145/3133876) used 30 fresh process
executions per configuration and found no VM warms up consistently. Five
bounds a spread; it does not characterise one.

## The dial-on results, 2026-10-29

Seven artifacts exist: **four `derived`** (one per runtime, `circular: true`,
no evidence about the dial) and **three `dial-on`**. Only one supports a
conclusion about the dial, and saying which is the point of this section.

| configuration | mode | reps | gap | worst dev | verdict |
|---|---|---|---|---|---|
| dial off (`go-derived`) | `derived` | 3 | 26.20s, **range 16.32s** | 0.034 | `within-bound` |
| `go-like`, 1 dial (`go-dial-on-catalog-only`) | `dial-on` | 1 | 48.74s | 0.195 | `within-bound` |
| `go-like`, 3 dials (`go-dial-on`) | `dial-on` | 1 | 56.93s | 0.113 | `exceeds-bound` |
| **`jvm-like`, 1 dial** (`go-dial-on-jvm-like`) | `dial-on` | 1 | **400.73s** | 0.183 | **`within-tolerance`** |

A `capacity at t=0` column stood here and is gone: a ramp's `at: 0s` falls
**before** the pod's Ready instant (the two clocks differ by the dial
offset), so nothing is measured there. `dp.at` used to fall back to the
nearest reading, which is where a "delivered 0.723 where 0.97 was
configured" came from — and that invented point *was* the 0.247 worst
deviation this table used to show. Out-of-range points are now `null`.

**The three `go-like` rows are not distinguishable.** 48.74s and 56.93s
differ by less than the dial-off three-rep spread of 16.32s, and their
capacity curves run in opposite directions — the three-dial run climbs
(0.723 → 0.867 → 0.887), the one-dial run falls (0.981 → 0.842 → 0.805).
Go's gap is a bound below its own 60s window by construction, so at one rep
per dialled configuration this instrument separates none of them.
**`go-like` dial-on is unresolvable and supports no conclusion about the
dial in either direction** — which is exactly what its ±30s window-floor
tolerance already asserts.

**Each `dial-on` artifact's premise is now verified, not asserted.** The mode
stamps `circular: false` and the note "agreement here is a real result", and
it used to accept a **dial-off** run without complaint — pointed at a citable
run it emitted a `within-bound` verdict at exit 0, so the one artifact relied
on to rule out circularity could not tell a non-circular run from the most
circular one available. `overlay.py` now requires a `dial-started` event in
every run it is given.

**One result is robust rather than marginal:** `jvm-like` applied to all
three services at `capacity: 0.11` **kills the request path** — 85 requests
served in 25 minutes, 308 failed scrapes, every pod at ~100 rate-per-CPU
against ~3200, reference spread 429.6%, `served load` 0.001. Three orders of
magnitude is not a spread. The same curve on `catalog` alone ran clean, so
the compounding is the cause; `internal/warmup`'s `observe` comment calls a
multi-hop dialled path "not two independent treatments."

Two details from that collapse outlive it. A starved pod's **declared**
marker is **late, not absent** (Ready+693.82s for a 377s ramp), because
`checkWarm` runs on the request path by design. And `run.json`'s
`achieved_rate` read 199.96/200 while the service served 0.2 req/s, because
it is the generator's **open-loop send rate** — which is why `check-run.py`
now has a `served load` rule (floor 0.5, from citable runs at 1.053–1.116
against that run's 0.001).

## The validated result: `jvm-like` on the Go catalog, one dial

`go-dial-on-jvm-like.json` (`cross_runtime: true`) is the story's one piece
of positive, non-circular evidence, from **one run**: reference spread
**7.4% windowed** over 1498 ticks, post-latch hold at >= 0.92 (uncapped
median 1.01) over **1033** samples, served load 1.015, 2 failed scrapes in
4436.

Two cleanliness claims about this run are withdrawn. It was called "the
cleanest run recorded" on a **6.2%** spread computed from *cumulative*
counters, which converges mechanically with run length and cannot rank runs
of different durations; windowed it is level with another run's 7.7%, and
one citable run reaches 5.5%. And its "median 1.00" was a capping artifact —
each ratio was clamped at 1.0 before the median, so any pod at or above the
reference contributed exactly 1.00, and 13 of the 16 citable runs read
1.00. Only the **minimum** is a quality signal. Neither correction touches
the verdict.

**`WITHIN-TOLERANCE`: 400.73s measured against 371.5s declared, +29.27s
(7.9%) at ±80.1s** — and under the **equality** test, not containment,
because the gap exceeds the window. The dial had to reproduce the delay
rather than stay under a bound, and it did.

The per-point shape is a systematic **flattening**, not noise:

| ramp t | t since Ready | configured | measured | deviation |
|---|---|---|---|---|
| 0s | −5.54s | 0.11 | *not measured* | — |
| 47s | 41.5s | 0.21 | 0.299 | +0.089 |
| 141s | 135.5s | 0.26 | 0.443 | **+0.183** |
| 283s | 277.5s | 0.55 | 0.650 | +0.100 |
| 330s | 324.5s | 0.80 | 0.771 | −0.029 |
| 377s | 371.5s | 1.00 | 0.906 | −0.094 |

The delivered curve does not go as low early and does not reach 1.0 as
fast. A mechanism fits and is recorded as a hypothesis rather than a cause:
`extraCost(f, s) = (1/f − 1)·s` sizes the burn from the **inner handler's**
EWMA, while served-rate-per-CPU is set by the pod's **total** per-request
CPU — which predicts both the sign and the convergence as `f → 1`. Solving
`capacity = 1/(1 + k(1/f − 1))` for `k = s/T` per point gives a median
0.547, six of eight points in 0.44–0.66. So it explains most but not all of
the magnitude; the residue is the non-stationary EWMA `observe` warns about.

**Read a preset's `capacity` as a control input, not a promise about
measured capacity.** Its *gap* is what was validated.

## What the three runs establish, separately

Three different statements, and only the first is about fidelity:

1. **The dial reproduces a declared curve within tolerance** when one
   service is dialled and the curve is large enough to resolve.
2. **It is unresolvable** for a near-no-op curve — not broken, just below
   the floor the tolerance rule already encodes.
3. **It is destructive** when three services are dialled at a low capacity.

`node-like`'s 0.53 has still not been tested as an input in isolation. The
three-service configuration remains unvalidated and is for that reason no
longer what the presets ship (2026-10-29): each measured preset now dials
`catalog` alone, which is statement 1's configuration, and reaching
statement 3's takes uncommenting two lines.

## Two clocks, and `dial_clock_offset_seconds`

A ramp's `at` counts from the instant the **dial** started; the measured
curve counts from **Ready**. Readiness is never gated on warm-up (AD-24), so
the dial starts first. In `go-dial-on.json` (run `20261028T124100Z`) that is
5.35s against a **26s** ramp, so a fifth of the declared curve elapsed before
the measurement could begin; in `go-dial-on-jvm-like.json` it is 5.54s
against a **377s** ramp, which is 1.5%. The offset matters in proportion to
the ramp, so it is quoted per run rather than once.
`dial-on` artifacts record the offset and both readings of the declared
figure (`declared_warm_seconds`, aligned to Ready, and
`declared_warm_seconds_on_ramp_clock`). Dial-off runs have no `dial-started`
row and get an offset of 0.

Related: a dialled run is also the first run whose events file carries two
kinds of `warmed` row — the measured verdict and the dial's own
`source: "declared"` marker. Both `overlay.py` and `check-run.py` select on
`source == "measured"`; reading the declared row instead silently turns a
`dial-on` check back into a circular one.
