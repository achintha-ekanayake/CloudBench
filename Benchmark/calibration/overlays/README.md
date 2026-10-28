# Warm-up overlay artifacts

One JSON per runtime per mode, written by `../overlay.py`. These are what
Story 8.12's HTML timeline renders, and they exist because of AD-24: the
dial's `warm` is a **declared** marker and measurement is the sole
authority, so a report has to show the dial's claim *beside* the measured
verdict rather than in place of it.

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
