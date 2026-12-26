---
story_id: '4'
spec: spec-calibration-records
title: The latency baseline at the reference load
created: '2026-12-22'
status: 'in-progress'
route: 'dispatch'
---

# Story 10.4 — The latency baseline at the reference load

**Two phases. The declarative phase is DONE (delivered with Story 10.3, 2026-12-22);
the measurement phase is open** and is ledger entry 138.

## Why it is split

The rule that decides which samples a baseline is computed from had to be fixed
*before* the numbers arrived, or the window could be chosen to suit them. That is
now the case: `calibration/records.json` registers the reference load and the
selection rule together under one content hash, with a `fixed_before` clause
saying so, and `make verify` holds the committed artifact and its generated
document to what the tool renders.

## What the declarative phase delivered

- **The selection rule is registered as-is** — the last 40% of each run's
  comparable samples, the convention `calibration/runs/README.md` already
  described — so the re-measurement stays a like-for-like re-reading of the
  2026-10-27 condition at finer resolution. Its own weakness is recorded beside
  it: 40% is a fraction, not a detection of steadiness.
- **A steadiness gate on baseline validity**, which by researcher decision gates
  rather than merely reports. It **cannot move the window**: selection is the
  rule's job and validity is the gate's, and `test_records.py` pins that with a
  case where the steady suffix and the selected window differ and the window still
  wins. A failure is a refusal, not a correction — the run is re-run, nothing is
  re-selected.
- **Validity is verified, not asserted.** `p95LatencyMsValid: true` now requires a
  `validity` block whose every claim is checked by resolving a record or
  recomputing a figure: run ids resolve to real records, the rate agrees in three
  places, `cpu_limit`/`mode`/image digest match the named runs, the sample count is
  recomputed from the runs' own series, and the recorded histogram boundary hash
  equals the one the binary exports — refused in **either** direction.
- **The tuning-run bar is declared before any tuning run exists**, so the bar
  predates the runs it bars.

## What the measurement phase must do

Order matters and the first step is forced by Story 10.2's enforcement: every
shipped threshold file declares itself invalid, so `warmjudge` answers
`AuthorityRefused` and *waiting for pods to go warm does not work*.

1. **Bootstrap per runtime** under the new boundaries with `thresholds/bootstrap.yaml`,
   whose baseline is an unmatchable sentinel that also declares itself invalid — so
   every verdict is refused and the output is the raw series, which is what a
   bootstrap is for. Two independent runs per runtime, pooled, per the existing
   convention.
2. **A declared tuning run per runtime**, fixed before the measurements, from which
   the steadiness band is fitted — and then written into
   `records.json`'s `barred_run_ids`, which permanently bars it from contributing to
   any published baseline. A band fitted on a run that also feeds a baseline is
   circular and is refused.

   **Amended 2026-12-23 (sprint change proposal).** Fitting is no longer enough to
   register. Two gates now decide validity, not one: the maximum-transition band and
   a `window_range_ratio` amplitude bound, both mandatory and independent, neither
   able to move the window. **Neither threshold is registered**, and both are instead
   *frozen as candidates* in `calibration/validation-plan.json` pending an
   independent validation campaign — 29 clean runs per runtime with exact one-sided
   Clopper–Pearson bounds, plus a controlled instability ladder. `records.json`
   therefore still carries no value for either gate, the gate stays `UNDECIDABLE`,
   and CAP-4 stays refused for every runtime. The eight corrected tuning runs are
   retained as the fitting corpus; the sixteen exploratory runs and the pilot stay
   permanently excluded. Post-observation amendments are registered in the plan's own
   amendment table rather than folded in silently.
3. **Derive each baseline** from the selected window, and write it with the full
   `validity` block. The verification will refuse anything that does not resolve.
4. **Scale runs 2 → 3** thereafter, which reach `AuthorityMedian` and do not depend
   on the baseline at all.

**Per runtime, independently.** Four runtimes, no figure copied from or inferred
from another. The three calibration runtime images are not built on this machine —
only `cloudbench/{catalog,checkout,frontend,control-plane}:dev` exist — so
`make build-calibration-images` and `make load-images-kind` precede any run.

## The four binding conditions from the ratification

A baseline without them is incomplete however good its distribution looks:
aggregate throughput verified (achieved rate and served share reported, never
assumed from the request), per-pod distribution verified wherever more than one pod
is present, absence of harness saturation shown by evidence for the generator,
the request path and the node, and **the estimated knee stays provisional until
measured** -- the condition guarding the extrapolated ~875 req/s ceiling that a
sweep's upper bound is the most likely thing in this story to reach for. All four
are in `records.json` and `RECORDS.md`, so a reader of the record finds them
without consulting the spec.

Three of the four are honoured **by review, not by the gate**: `evidence` and
`measuredUnder` carry no field for achieved rate, served share, per-pod split or
any saturation signal, so `verify_baseline` and `VerifyEvidence` cannot check
them. That is stated here rather than implied, because a binding condition no
tool can see is exactly the prose-in-a-hashed-artifact this epic exists to stop,
and this story is where the fields to carry them would be added if it adds any.
The fourth is checkable today: the knee is registered provisional and the record
carries no value for it.

## What this story does NOT close

**CAP-4's episode reset stays refused for every runtime**, and will until a
baseline is stamped valid — which requires the steadiness band to resolve first.
That consequence is published in `RECORDS.md` rather than engineered around, and it
needs **no code change to reverse**: `episode.Reset`'s refusal is keyed on
`p95LatencyMsValid`, so a runtime whose baseline becomes valid restores its own
reset. **Verify that per runtime rather than assuming it.**

**AD-25's threshold (Story 10.5) stays blocked** until the ranges exist.
