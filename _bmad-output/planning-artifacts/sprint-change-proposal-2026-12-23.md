# Sprint change proposal — Story 10.4's steadiness thresholds

**Date:** 2026-12-23 · **Epic:** 10 (`spec-calibration-records`) · **Trigger story:** 10.4
**Scope classification:** Moderate — backlog unchanged, one story's measurement phase redesigned
**Status:** approved incrementally by the researcher across proposals 1–4

## 1. Issue

Story 10.4 reached the point of registering a steadiness band from eight corrected
single-pod tuning runs. Review of that evidence found the band was about to be
registered on a design that could not support it.

Issue type: **technical limitation discovered during implementation.**

Evidence, all measured:

- **The gate is blind to amplitude.** A monotone walk of exactly the band per step
  passes all 96 window transitions. Java's selected windows range **39.52%** and
  **48.56%** of their own mean and pass the band comfortably.
- **n = 2 supports no claim.** Under exchangeability the probability that the next
  valid run exceeds the **unscaled** maximum of two runs is 1/(n+1) = **33%**. The
  exceedance rate of the ×1.5 *band* is not quantifiable without distributional
  assumptions — which is why the margin is a design decision, not a confidence bound.
- **Java's run-to-run spread (1.811×) exceeds the ×1.5 margin.** A band fitted on
  r1 alone would have been violated by r2.
- **No true-positive evidence existed.** The eight runs contain no instance of the
  instability the gate exists to catch, so nothing showed the gate fires when it should.
- **Two implementation defects** on the registration path, both verified:
  `fit_band` measured 95 transitions where the gate reads 96 (java's band 1.43× too
  tight, clearing its own tuning run by 4.9%), and `discover_tuning_runs` returned
  exclusions in the runtime namespace, which `register_band` iterated as a phantom
  runtime (live `TypeError`).

## 2. Impact

- **Epic 10:** completable as planned. No epic added, removed or resequenced.
- **Story 10.4:** measurement phase redesigned — validated before registered.
  Stories 10.5–10.11 stay in backlog behind it, unchanged.
- **Epic 9:** unchanged. Story 9.14 still waits on the capacity ladder (10.8).
- **Artifacts:** `records.json`/`RECORDS.md` regenerated (second gate declared,
  unresolved); new `validation-plan.json`/`VALIDATION-PLAN.md`; Story 10.4's spec and
  `AGENTS.md`'s Epic 10 entry amended.
- **Technical:** `records.py`, `internal/warmjudge/evidence.go`, two new calibration
  tools, three test suites. `make verify` green.

## 3. Recommended approach

**Direct adjustment.** No rollback: the eight tuning runs are sound evidence and are
retained as the fitting corpus. No MVP review: nothing in the epic's scope changes.

Effort: low for the code (done), ~20 h of machine time for the campaign.
Risk: low — the design cannot be weakened by the campaign's outcome, only rejected.
Timeline: registration, baselines and CAP-4 stay blocked until the campaign accepts.

## 4. Changes

**Two mandatory gates.** The maximum-transition band plus `window_range_ratio`
= `(max − min) / mean` over the selected window. Both must pass, independently;
neither may move the window; a zero-mean window is `UNDECIDABLE` and refused, never a
pass. Drift is reported as a diagnostic and carries no claim.

**Neither threshold is registered.** Both are frozen as *candidates* in
`validation-plan.json`. `records.json` carries no value for either gate, so the gate
stays `UNDECIDABLE`, no baseline can be stamped valid, and **CAP-4's episode reset
stays refused for every runtime**. Freezing a candidate and registering a threshold
are deliberately different acts.

**The amplitude tolerance is a researcher selection, not a derivation.** DRAKE AD-25
requires a baseline-derived threshold but leaves the normal-range method an explicitly
deferred decision whose own input is the measured baseline — the baseline this gate
decides the validity of. Deriving the tolerance from it would be circular, so 10% is
ratified provisionally as an engineering tolerance with **no derivation claimed**. It
is fixed, not fitted: a gate run verifies it against the frozen plan.

**Validation campaign.** 29 clean runs per runtime (exact one-sided 95%
Clopper–Pearson upper bound at zero exceedances: **9.81%**), round-robin interleaved
across runtimes and sessions, environment recorded per run, every attempt preserved.
Acceptance: zero joint-gate failures. Rejection: thresholds return to design and are
**not re-fitted**; early termination pre-declared; retrospective widening prohibited
and refused by the guard.

**Controlled instability arm.** Three magnitudes × two repeats × two intervention
types plus two negative controls per runtime. Each intervention is verified
**independently of p95** — the offered-rate step from the generator's achieved rate
and served counter, CPU competition from AD-17's resource usage. Verified-and-fired is
a true positive; verified-and-silent defines the published detection floor;
unverified runs are ineffective interventions or confounded, re-run and never read as
evidence about the gates.

**Run-class separation.** `tuning-run`, `validation-run` and `baseline-run` are
mutually exclusive, refused in both verifiers, with regression tests.

**Post-observation amendment register.** Eight entries in the plan, each naming what
was observed and what changed, so the pre-registration cannot be read as if the whole
design predated the evidence. It includes the withdrawal of an analyst claim that a
monotone fraction near 0.5 rules out drift — java r1 refutes it directly, drifting
−12.78% net at a monotone fraction of 0.42.

## 5. Handoff

**Moderate scope — Developer.** Code and artifacts are complete and committed;
`make verify` is green. The remaining work is the campaign itself, which is
researcher-gated and not launched.

Success criteria: 29 admissible clean runs per runtime with zero joint-gate failures,
and a verified instability ladder establishing each runtime's detection floor. Only
then may a threshold be registered, a baseline measured, or CAP-4's reset restored.

Findings are reported conditional on the declared protocol, the 4-minute duration, the
40% window rule and this single-node kind cluster. No claim is made that any runtime
lacks a steady state.
